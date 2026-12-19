// Package craftgate, Craftgate ödeme orkestrasyon platformu sürücüsünü
// sunar.
//
// Craftgate bir bankanın sanal POS'u değil, birden çok POS'u tek API
// arkasında toplayan bir platformdur. Bu yüzden akış paketteki banka
// sürücülerinden iki noktada ayrılır.
//
//   - Müşteri bir banka geçidine form POST edilmez. 3ds-init ucu hazır
//     bir HTML sayfası (base64) döner ve sayfa doğrudan tarayıcıya
//     basılır. Bkz. [anadolupay.PaymentResponse.HTMLContent].
//   - Tutarlar kuruş değil ondalık sayı olarak gönderilir (price).
//
// # İmzalar
//
// Üç ayrı imza vardır ve üçünün de anahtarı farklıdır.
//
//	x-signature = base64(sha256(
//	    baseURL + path + apiKey + secretKey + rndKey + gövde
//	))
//
// API imzası gövdenin **gönderilen baytları** üzerinden hesaplanır. Bu
// yüzden gövde bir kez kodlanır ve aynı dizgi hem imzalanıp hem
// gönderilir.
//
// 3D dönüş imzası panelden alınan 3D Secure Callback Key ile ve farklı
// bir şemayla hesaplanır. sha256 onaltılık ve "###" ayracı.
//
// Webhook imzası ise Merchant Hook Key ile hmac-sha256 üretir ve
// gövdenin tamamı değil dört alanın birleşimi üzerinden hesaplanır.
package craftgate

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
	"github.com/Voxyfy/anadolupay-go/internal/transport"
)

// Sürücünün uyduğu sözleşmeler derleme zamanında denetlenir.
var (
	_ anadolupay.Gateway             = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.BinQuerier          = (*Gateway)(nil)
	_ anadolupay.InstallmentQuerier  = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
)

const (
	driverName = "craftgate"

	// statusSuccess, ödemenin başarıyla tamamlandığını bildirir.
	statusSuccess = "SUCCESS"

	// completeStatusWaiting, 3D dönüşünde ödemenin hâlâ tamamlanmayı
	// beklediğini bildirir.
	//
	// Craftgate bazı kurulumlarda provizyonu kendisi kapatıyor. Yalnızca
	// bu değer geldiğinde 3ds-complete isteği gönderilmelidir, aksi
	// hâlde çift çekim olur.
	completeStatusWaiting = "WAITING"

	// randomKeyLength, her isteğe eklenen rastgele anahtarın
	// uzunluğudur.
	randomKeyLength = 32
)

// callbackHashFields, 3D dönüş imzasına giren alanların sırasıdır.
var callbackHashFields = []string{
	"status", "completeStatus", "paymentId",
	"conversationData", "conversationId", "callbackStatus",
}

// webhookHashFields, webhook imzasına giren alanların sırasıdır.
var webhookHashFields = []string{"eventType", "eventTimestamp", "status", "payloadId"}

// numericPattern, değerin Craftgate paymentId'si olup olmadığını
// denetler.
var numericPattern = regexp.MustCompile(`^\d+$`)

// Config, [New] için yapılandırmadır.
type Config struct {
	// APIKey ve SecretKey, API imzasının anahtarlarıdır. İkisi de
	// zorunludur.
	APIKey    string
	SecretKey string

	// BaseURL, API kök adresidir. İmzaya girdiği için yapılandırmadaki
	// hâli neyse istekte de o kullanılır. Zorunlu.
	BaseURL string

	// CallbackKey, panelden alınan 3D Secure Callback Key'dir. Dönüş
	// imzası doğrulanacaksa zorunludur.
	CallbackKey string

	// MerchantHookKey, panelden alınan webhook anahtarıdır. Bkz.
	// [Gateway.VerifyWebhookSignature].
	MerchantHookKey string

	// PaymentGroup, Craftgate'in ödeme grubudur. Verilmezse "PRODUCT".
	PaymentGroup string

	// Lang, isteklere eklenen dil başlığıdır. Verilmezse "tr".
	Lang string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Craftgate geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	apiKey       string
	secretKey    string
	baseURL      string
	callbackKey  string
	hookKey      string
	paymentGroup string
	lang         string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir Craftgate geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 3)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"APIKey", config.APIKey},
		{"SecretKey", config.SecretKey},
		{"BaseURL", config.BaseURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Craftgate yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	paymentGroup := config.PaymentGroup
	if paymentGroup == "" {
		paymentGroup = "PRODUCT"
	}

	lang := config.Lang
	if lang == "" {
		lang = "tr"
	}

	baseURL := strings.TrimRight(config.BaseURL, "/")

	return &Gateway{
		apiKey:       config.APIKey,
		secretKey:    config.SecretKey,
		baseURL:      baseURL,
		callbackKey:  config.CallbackKey,
		hookKey:      config.MerchantHookKey,
		paymentGroup: paymentGroup,
		lang:         lang,
		verifyHash:   !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    baseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D akışında Craftgate hazır bir HTML sayfası döndürür. Yanıt bu yüzden
// form alanı değil sayfa taşır.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request, err := g.paymentRequest(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if normalized.Model == anadolupay.ModelNonSecure {
		response, err := g.post(ctx, "/payment/v1/card-payments", request)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		return mapPaymentResponse(response, normalized.OrderID), nil
	}

	successURL, err := driver.RequireURL(driverName, normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request["callbackUrl"] = successURL

	response, err := g.post(ctx, "/payment/v1/card-payments/3ds-init", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	html := driver.Pick(response, "htmlContent")
	redirect := driver.Pick(response, "redirectUrl")

	if html == "" && redirect == "" {
		message := errorMessage(response)
		if message == "" {
			message = "Craftgate 3D oturumu açılamadı"
		}

		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(message, map[string]any{
			"driver":  driverName,
			"orderId": normalized.OrderID,
		})
	}

	paymentID := driver.Pick(response, "paymentId")
	if paymentID == "" {
		paymentID = normalized.OrderID
	}

	return anadolupay.PaymentResponse{
		Success:     true,
		PaymentID:   paymentID,
		RedirectURL: redirect,
		HTMLContent: decodeBase64(html),
		Raw:         response,
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// paymentRequest, ödeme isteğinin ortak gövdesini kurar.
func (g *Gateway) paymentRequest(data anadolupay.CreatePaymentData) (map[string]any, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return nil, err
	}

	phase := "AUTH"
	if data.PreAuthorization {
		phase = "PRE_AUTH"
	}

	amount := decimalNumber(data.Amount)

	return map[string]any{
		"price":          amount,
		"paidPrice":      amount,
		"currency":       strings.ToUpper(data.Amount.Currency()),
		"installment":    data.Installments(),
		"conversationId": data.OrderID,
		"externalId":     data.OrderID,
		"clientIp":       data.ClientIP(),
		"paymentGroup":   g.paymentGroup,
		"paymentPhase":   phase,
		"card": map[string]any{
			"cardHolderName": card.HolderName,
			"cardNumber":     card.Number,
			"expireMonth":    card.ExpireMonth,
			"expireYear":     card.ExpireYearLong(),
			"cvc":            card.CVV,
		},
	}, nil
}

// Verify, Craftgate'in 3D dönüşünü doğrular.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if g.verifyHash && !g.checkCallbackHash(data.Payload) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": driver.Pick(data.Payload, "conversationId"),
		})
	}

	if driver.Pick(data.Payload, "status") != statusSuccess {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: driver.Pick(data.Payload, "paymentId"),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	// İkinci adıma ihtiyaç olup olmadığını Craftgate bildirir. Beklemede
	// değilse provizyon çoktan kapanmıştır.
	if driver.Pick(data.Payload, "completeStatus") != completeStatusWaiting {
		return anadolupay.VerificationResponse{
			Success:   true,
			PaymentID: driver.Pick(data.Payload, "paymentId"),
			Status:    anadolupay.VerificationSuccess,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	paymentID, _ := strconv.ParseInt(driver.Pick(data.Payload, "paymentId"), 10, 64)

	provision, err := g.post(ctx, "/payment/v1/card-payments/3ds-complete", map[string]any{
		"paymentId": paymentID,
	})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	settled := driver.Pick(provision, "paymentStatus") == statusSuccess

	status := anadolupay.VerificationFailed
	if settled {
		status = anadolupay.VerificationSuccess
	}

	completed := driver.Pick(provision, "id")
	if completed == "" {
		completed = driver.Pick(data.Payload, "paymentId")
	}

	return anadolupay.VerificationResponse{
		Success:   settled,
		PaymentID: completed,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// checkCallbackHash, 3D dönüş imzasını doğrular.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "hash")
	if incoming == "" || g.callbackKey == "" {
		return false
	}

	var builder strings.Builder
	builder.WriteString(g.callbackKey)

	for _, field := range callbackHashFields {
		builder.WriteString("###")
		builder.WriteString(driver.Pick(payload, field))
	}

	sum := sha256.Sum256([]byte(builder.String()))
	expected := hex.EncodeToString(sum[:])

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// VerifyWebhookSignature, Craftgate webhook imzasını doğrular.
//
// İmza gövdenin tamamı üzerinden değil dört alanın birleşimi üzerinden
// hesaplanır ve anahtarı API imzasınınkinden farklıdır (Merchant Hook
// Key).
func (g *Gateway) VerifyWebhookSignature(incoming string, payload map[string]any) bool {
	if g.hookKey == "" || incoming == "" {
		return false
	}

	var builder strings.Builder

	for _, field := range webhookHashFields {
		builder.WriteString(driver.Pick(payload, field))
	}

	mac := hmac.New(sha256.New, []byte(g.hookKey))
	mac.Write([]byte(builder.String()))

	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// Refund, iade yapar.
//
// Craftgate'te iki ayrı uç vardır. /refunds ödemenin tamamını iade
// eder, kısmi iade ise işlem (transaction) bazındadır. Kısmi iade için
// metadata["payment_transaction_id"] verilmelidir. Craftgate bir ödemeyi
// birden çok satıcı işlemine bölebildiği için hangi işlemin iade
// edileceğini paket kendi başına seçemez.
//
// Gün içi iptal ayrı bir uç değildir. Craftgate henüz mutabakata
// girmemiş işlemi kendisi iptal olarak geçer. Bu yüzden sürücü
// [anadolupay.Canceller] uygulamaz.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	transactionID := data.MetaString("payment_transaction_id")

	var (
		path    string
		request map[string]any
	)

	switch {
	case data.Amount != nil && transactionID != "":
		reference, err := strconv.ParseInt(transactionID, 10, 64)
		if err != nil {
			return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
				"Craftgate işlem numarası sayısal olmalıdır: "+transactionID,
				map[string]any{"driver": driverName, "paymentId": data.PaymentID},
			)
		}

		path = "/payment/v1/refund-transactions"
		request = map[string]any{
			"paymentTransactionId":  reference,
			"refundPrice":           decimalNumber(*data.Amount),
			"refundDestinationType": "PROVIDER",
		}

	case data.Amount != nil:
		return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
			"Craftgate'te kısmi iade için metadata[\"payment_transaction_id\"] zorunludur",
			map[string]any{"driver": driverName, "paymentId": data.PaymentID},
		)

	default:
		paymentID, err := strconv.ParseInt(data.PaymentID, 10, 64)
		if err != nil {
			return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
				"Craftgate ödeme numarası sayısal olmalıdır: "+data.PaymentID,
				map[string]any{"driver": driverName, "paymentId": data.PaymentID},
			)
		}

		path = "/payment/v1/refunds"
		request = map[string]any{
			"paymentId":             paymentID,
			"refundDestinationType": "PROVIDER",
		}
	}

	if conversation := data.MetaString("conversation_id"); conversation != "" {
		request["conversationId"] = conversation
	}

	response, err := g.post(ctx, path, request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	settled := driver.Pick(response, "status") == statusSuccess

	result := anadolupay.RefundResponse{Success: settled, Raw: response}

	if settled {
		result.RefundID = driver.Pick(response, "id")
	} else {
		result.ErrorMessage = errorMessage(response)
		if result.ErrorMessage == "" {
			result.ErrorMessage = "İade reddedildi"
		}
	}

	return result, nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// Buradaki OrderID, Craftgate'in sayısal paymentId değeridir. Ön
// provizyon yanıtındaki id alanından gelir.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	request := map[string]any{}

	if data.Amount != nil {
		request["paidPrice"] = decimalNumber(*data.Amount)
	}

	path := "/payment/v1/card-payments/" + url.PathEscape(data.OrderID) + "/post-auth"

	response, err := g.post(ctx, path, request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, ödeme durumunu sorgular.
//
// Sayısal bir değer Craftgate paymentId'si sayılır ve doğrudan okunur.
// Aksi hâlde conversationId ile raporlama ucunda aranır.
// options["payment_id"] verilirse doğrudan o kullanılır.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	paymentID := anadolupay.MapString(options, "payment_id")
	if paymentID == "" && numericPattern.MatchString(orderID) {
		paymentID = orderID
	}

	var (
		payment map[string]any
		err     error
	)

	if paymentID != "" {
		payment, err = g.get(ctx, "/payment-reporting/v1/payments/"+url.PathEscape(paymentID), nil)
		if err != nil {
			return anadolupay.StatusResponse{}, err
		}
	} else {
		found, err := g.get(ctx, "/payment-reporting/v1/payments", map[string]string{
			"conversationId": orderID,
			"page":           "0",
			"size":           "1",
		})
		if err != nil {
			return anadolupay.StatusResponse{}, err
		}

		payment = firstItem(found)
	}

	code := driver.Pick(payment, "paymentStatus")
	if code == "" {
		return anadolupay.StatusNotFound(orderID, payment), nil
	}

	resolved := driver.Pick(payment, "conversationId")
	if resolved == "" {
		resolved = orderID
	}

	currency := driver.Pick(payment, "currency")
	if currency == "" {
		currency = "TRY"
	}

	installment, _ := strconv.Atoi(driver.Pick(payment, "installment"))

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           anadolupay.MapCraftgateStatus(code),
		OrderID:          resolved,
		PaymentID:        driver.Pick(payment, "id"),
		Installment:      installment,
		TransactionTime:  driver.Pick(payment, "createdDate"),
		MaskedCardNumber: maskedCard(payment),
		ErrorMessage:     errorMessage(payment),
		Raw:              payment,
	}

	if amount, err := anadolupay.ParseDecimal(driver.Pick(payment, "paidPrice", "price"), currency); err == nil {
		result.Amount = &amount
	}

	return result, nil
}

// OrderHistory, bir ödemenin işlem dökümünü döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.get(ctx, "/payment-reporting/v1/payments/"+url.PathEscape(orderID)+"/transactions", nil)
}

// BinLookup, kartın ilk hanelerinden bankasını ve tipini sorgular.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	_ map[string]any,
) (anadolupay.BinResponse, error) {
	response, err := g.get(ctx, "/installment/v1/bins/"+url.PathEscape(bin), nil)
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	bankName := driver.Pick(response, "bankName")
	if bankName == "" {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: bankName,
		Brand:    driver.Pick(response, "cardAssociation", "cardBrand"),
		Raw:      response,
	}

	// Craftgate CREDIT_CARD / DEBIT_CARD / PREPAID_CARD döner.
	if cardType := driver.Pick(response, "cardType"); cardType != "" {
		result.Type = strings.ToLower(strings.ReplaceAll(cardType, "_CARD", ""))
	}

	if value, ok := response["commercial"]; ok {
		commercial := anadolupay.StringValue(value) == "true"
		result.Commercial = &commercial
	}

	return result, nil
}

// InstallmentOptions, taksit seçeneklerini sorgular.
func (g *Gateway) InstallmentOptions(
	ctx context.Context,
	amount anadolupay.Money,
	bin string,
) ([]anadolupay.InstallmentOption, error) {
	query := map[string]string{
		"price":    amount.DecimalString(),
		"currency": strings.ToUpper(amount.Currency()),
	}

	if bin != "" {
		query["binNumber"] = bin
	}

	response, err := g.get(ctx, "/installment/v1/installments", query)
	if err != nil {
		return nil, err
	}

	items, _ := response["items"].([]any)
	options := make([]anadolupay.InstallmentOption, 0, len(items))

	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}

		prices, _ := item["installmentPrices"].([]any)

		for _, rawPrice := range prices {
			price, ok := rawPrice.(map[string]any)
			if !ok {
				continue
			}

			count, err := strconv.Atoi(driver.Pick(price, "installmentNumber"))
			if err != nil || count < 1 {
				continue
			}

			option := anadolupay.InstallmentOption{
				Count:    count,
				BankName: driver.Pick(item, "bankName"),
				Raw:      price,
			}

			if total, err := anadolupay.ParseDecimal(driver.Pick(price, "totalPrice"), amount.Currency()); err == nil {
				option.TotalPrice = &total
			}

			if monthly, err := anadolupay.ParseDecimal(driver.Pick(price, "installmentPrice"), amount.Currency()); err == nil {
				option.MonthlyPrice = &monthly
			}

			options = append(options, option)
		}
	}

	return options, nil
}

// post, imzalanmış bir JSON isteği gönderir.
//
// İmza gövdenin gönderilen baytları üzerinden hesaplandığı için gövde
// burada bir kez kodlanır ve aynı baytlar hem imzalanır hem gönderilir.
func (g *Gateway) post(
	ctx context.Context,
	path string,
	request map[string]any,
) (map[string]any, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Craftgate isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName, "path": path},
		)
	}

	header, err := g.headers(path, string(encoded))
	if err != nil {
		return nil, err
	}

	response, err := g.transport.PostJSON(ctx, path, encoded, header)
	if err != nil {
		return nil, err
	}

	return unwrap(response), nil
}

// get, imzalanmış bir okuma isteği gönderir.
func (g *Gateway) get(
	ctx context.Context,
	path string,
	query map[string]string,
) (map[string]any, error) {
	full := path

	if len(query) > 0 {
		values := url.Values{}
		for key, value := range query {
			values.Set(key, value)
		}

		// Craftgate sorgu dizgisinde boşluğu artı değil %20 bekliyor.
		full += "?" + strings.ReplaceAll(values.Encode(), "+", "%20")
	}

	header, err := g.headers(full, "")
	if err != nil {
		return nil, err
	}

	response, err := g.transport.GetJSON(ctx, full, header)
	if err != nil {
		return nil, err
	}

	return unwrap(response), nil
}

// headers, istek başlıklarını ve imzayı üretir.
func (g *Gateway) headers(path, body string) (http.Header, error) {
	randomKey, err := driver.RandomHex(driverName, randomKeyLength)
	if err != nil {
		return nil, err
	}

	header := http.Header{}
	header.Set("x-api-key", g.apiKey)
	header.Set("x-rnd-key", randomKey)
	header.Set("x-auth-version", "v1")
	header.Set("x-signature", g.signature(path, randomKey, body))
	header.Set("Accept", "application/json")
	header.Set("lang", g.lang)

	return header, nil
}

// signature, API imzasını üretir.
//
// İmzaya giren yol **kodlanmamış** hâlidir. Sorgu dizgisindeki %20 gibi
// kaçışlar çözülmeden imzalanırsa banka imzayı reddediyor.
func (g *Gateway) signature(path, randomKey, body string) string {
	decoded := path

	if unescaped, err := url.PathUnescape(path); err == nil {
		decoded = unescaped
	}

	sum := sha256.Sum256([]byte(strings.Join([]string{
		g.baseURL,
		decoded,
		g.apiKey,
		g.secretKey,
		randomKey,
		body,
	}, "")))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// unwrap, Craftgate zarfını açar.
//
// Yanıtlar data zarfı içinde döner. Hatalar errors altında gelir ve data
// hiç bulunmaz.
func unwrap(response map[string]any) map[string]any {
	if errors, ok := response["errors"].([]any); ok {
		return map[string]any{"errors": errors}
	}

	if data, ok := response["data"].(map[string]any); ok {
		return data
	}

	return response
}

// firstItem, raporlama yanıtındaki ilk kaydı döndürür.
func firstItem(response map[string]any) map[string]any {
	items, _ := response["items"].([]any)

	for _, item := range items {
		if record, ok := item.(map[string]any); ok {
			return record
		}
	}

	return map[string]any{}
}

// decodeBase64, hazır 3D sayfasını çözer. Çözülemeyen değer olduğu gibi
// döndürülür. Bozuk bir sayfayı hiç göstermemekten iyidir.
func decodeBase64(value string) string {
	if value == "" {
		return ""
	}

	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return value
	}

	return string(decoded)
}

// decimalNumber, tutarı Craftgate'in beklediği ondalık sayıya çevirir.
//
// Değer kuruş cinsinden tam sayıdan üretilir. Ödeme yolunda float
// aritmetiği yapılmaz. json.Number ham geçtiği için 199.90 sayı olarak
// gider, dizgi olarak değil.
func decimalNumber(amount anadolupay.Money) json.Number {
	return json.Number(amount.DecimalString())
}

func maskedCard(payment map[string]any) string {
	bin := driver.Pick(payment, "binNumber")
	last := driver.Pick(payment, "lastFourDigits")

	if bin == "" || last == "" {
		return ""
	}

	return bin + "******" + last
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	settled := driver.Pick(response, "paymentStatus") == statusSuccess

	paymentID := driver.Pick(response, "id")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   settled,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !settled {
		result.ErrorMessage = errorMessage(response)
		if result.ErrorMessage == "" {
			result.ErrorMessage = "Ödeme reddedildi"
		}

		result.ErrorCode = errorCode(response)
	}

	return result
}

func errorMessage(response map[string]any) string {
	if message := driver.Pick(response, "errorDescription", "errorMessage"); message != "" {
		return message
	}

	nested, _ := response["paymentError"].(map[string]any)

	return driver.Pick(nested, "errorDescription", "errorMessage")
}

func errorCode(response map[string]any) string {
	if code := driver.Pick(response, "errorCode"); code != "" {
		return code
	}

	nested, _ := response["paymentError"].(map[string]any)

	return driver.Pick(nested, "errorCode")
}
