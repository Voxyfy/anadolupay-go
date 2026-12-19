// Package tosla, Tosla (AkÖde A.Ş.) ödeme geçidi sürücüsünü sunar.
//
// # Akış
//
// Tosla'nın 3D akışı iki adımlıdır ve bu onu paketteki diğer
// sürücülerden ayırır. Önce sunucudan sunucuya bir ödeme oturumu açılır
// (ThreeDSessionId alınır), sonra kart bilgileri o oturum kimliğiyle
// birlikte müşteri tarayıcısından Tosla'ya POST edilir. Yani
// CreatePayment ağa çıkar, ardından yine bir form döner.
//
// # İmza
//
//	hash = base64(sha512(secretKey + clientId + apiUser + rnd + timeSpan))
//
// Dönüş imzası farklı kurulur. Tosla imzaya giren alanların adlarını
// yanıtın HashParameters alanında virgülle bildirir ve imza o alanların
// değerlerinden hesaplanır.
//
// Tutarlar kuruş cinsindendir, başarı kodu "00"dır.
package tosla

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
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
	_ anadolupay.Canceller           = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.InstallmentQuerier  = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
)

const (
	driverName = "tosla"

	// successCode, Tosla'nın başarılı işlem kodudur.
	successCode = "00"

	// randomLength, imzaya giren rnd alanının uzunluğudur.
	randomLength = 24
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// ClientID, APIUser ve SecretKey Tosla panelinden alınır. Üçü de
	// zorunludur.
	ClientID  string
	APIUser   string
	SecretKey string

	// PaymentAPIURL, sunucudan sunucuya çağrıların kök adresidir.
	// Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, kart bilgileriyle birlikte oturum kimliğinin POST
	// edileceği adrestir. 3D Secure ve 3D Pay modelleri için zorunlu.
	Gateway3DURL string

	// Gateway3DHostURL, müşterinin Tosla'nın kendi ödeme sayfasına
	// yönlendirileceği adrestir. Oturum kimliği sonuna eklenir. 3D Host
	// modeli için zorunlu.
	Gateway3DHostURL string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	// Kapatıldığında sahte bir dönüş bildirimini gerçeğinden ayırmanın
	// yolu kalmaz.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Tosla ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	clientID         string
	apiUser          string
	secretKey        string
	gateway3DURL     string
	gateway3DHostURL string
	verifyHash       bool
	transport        *transport.Client

	// now, zaman damgasının kaynağıdır. Testlerin damgayı
	// sabitleyebilmesi için alan olarak tutulur.
	now func() time.Time
}

// New, yapılandırmadan bir Tosla geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"ClientID", config.ClientID},
		{"APIUser", config.APIUser},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Tosla yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	return &Gateway{
		clientID:         config.ClientID,
		apiUser:          config.APIUser,
		secretKey:        config.SecretKey,
		gateway3DURL:     config.Gateway3DURL,
		gateway3DHostURL: strings.TrimRight(config.Gateway3DHostURL, "/"),
		verifyHash:       !config.DisableHashVerification,
		now:              time.Now,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde önce sunucudan sunucuya bir ödeme oturumu açılır.
// Dönen yanıt 3D Host modelinde bir yönlendirme adresi, diğer
// modellerde kart alanlarını taşıyan bir form olur.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if normalized.Model == anadolupay.ModelNonSecure {
		return g.nonSecurePayment(ctx, normalized)
	}

	sessionID, err := g.openSession(ctx, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	raw := map[string]any{"threeDSessionId": sessionID}

	// 3D Host. Kart bilgileri Tosla'nın kendi sayfasında toplanır, satıcı
	// sunucusuna hiç uğramaz. Müşteri GET ile yönlendirilir.
	if normalized.Model == anadolupay.Model3DHost {
		if g.gateway3DHostURL == "" {
			return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
				"Tosla 3D Host modeli için Gateway3DHostURL tanımlanmalıdır",
				map[string]any{"driver": driverName, "orderId": normalized.OrderID},
			)
		}

		return anadolupay.PaymentResponse{
			Success:     true,
			PaymentID:   normalized.OrderID,
			RedirectURL: g.gateway3DHostURL + "/" + sessionID,
			Raw:         raw,
		}, nil
	}

	if g.gateway3DURL == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Tosla 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	card, err := driver.RequireCard(driverName, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: map[string]string{
			"ThreeDSessionId": sessionID,
			"CardHolderName":  card.HolderName,
			"CardNo":          card.Number,
			"ExpireDate":      card.Expiry("m/y"),
			"Cvv":             card.CVV,
		},
		Raw: raw,
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez. Akış normal ödemeyle
// aynıdır. Yalnızca açılan oturumun türü değişir.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// openSession, 3D ödeme oturumu açar ve oturum kimliğini döndürür.
func (g *Gateway) openSession(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (string, error) {
	callbackURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return "", err
	}

	currency, err := g.currencyOf(data.Amount)
	if err != nil {
		return "", err
	}

	request := g.baseRequest()
	request["callbackUrl"] = callbackURL
	request["orderId"] = data.OrderID
	request["amount"] = data.Amount.MinorUnits()
	request["currency"] = currency
	request["installmentCount"] = installmentCount(data)

	operation := "/threeDPayment"
	if data.PreAuthorization {
		operation = "/threeDPreAuth"
	}

	response, err := g.post(ctx, operation, request)
	if err != nil {
		return "", err
	}

	sessionID := driver.Pick(response, "ThreeDSessionId")
	if sessionID == "" {
		return "", anadolupay.PaymentFailedError(
			messageOf(response, "Tosla 3D oturumu açılamadı"),
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	return sessionID, nil
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := g.currencyOf(data.Amount)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request := g.baseRequest()
	request["orderId"] = data.OrderID
	request["amount"] = data.Amount.MinorUnits()
	request["currency"] = currency
	request["installmentCount"] = installmentCount(data)
	request["cardHolderName"] = card.HolderName
	request["cardNo"] = card.Number
	request["expireDate"] = card.Expiry("my")
	request["cvv"] = card.CVV

	response, err := g.post(ctx, "/Payment", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Verify, Tosla'nın 3D dönüşünü doğrular.
//
// Tosla 3D Pay ve 3D Host modellerinde provizyonu kendisi tamamlar. Bu
// yüzden dönüşten sonra ayrı bir provizyon isteği yoktur.
func (g *Gateway) Verify(
	_ context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if g.verifyHash && !g.checkCallbackHash(data.Payload) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": driver.Pick(data.Payload, "OrderId"),
		})
	}

	approved := driver.Pick(data.Payload, "BankResponseCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(data.Payload, "TransactionId")
	if paymentID == "" {
		paymentID = driver.Pick(data.Payload, "OrderId")
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       data.Payload,
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular.
//
// İmzaya giren alanların adları sabit değil. Tosla onları yanıtın
// HashParameters alanında virgülle bildirir ve imza o alanların
// değerlerinin sırayla birleştirilmesiyle hesaplanır. ClientId ve
// ApiUser dönüşte gelmediği için yapılandırmadan tamamlanır.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "Hash")
	parameters := driver.Pick(payload, "HashParameters")

	if incoming == "" || parameters == "" {
		return false
	}

	// Zorunlu alan kümesi Tosla banka dönüş şemasına dayanır.
	fields, ok := driver.ParseSignedFields(
		parameters,
		",",
		[][]string{{"orderid"}, {"mdstatus"}, {"bankresponsecode"}, {"requeststatus"}},
		[]string{"hash", "hashparameters"},
	)
	if !ok {
		return false
	}

	enriched := make(map[string]any, len(payload)+2)
	for key, value := range payload {
		enriched[key] = value
	}

	enriched["ClientId"] = g.clientID
	enriched["ApiUser"] = g.apiUser

	var values strings.Builder

	for _, field := range fields {
		values.WriteString(driver.Pick(enriched, field))
	}

	return secureEqual(hashBase64(g.secretKey+values.String()), incoming)
}

// Refund, tam veya kısmi iade yapar.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := g.baseRequest()
	request["orderId"] = data.PaymentID

	if data.Amount != nil {
		request["amount"] = data.Amount.MinorUnits()
	}

	response, err := g.post(ctx, "/refund", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Cancel, gün sonu kapanmadan önce işlemi iptal eder. İptal işlemi hiç
// olmamış gibi siler. İadeden farkı budur.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := g.baseRequest()
	request["orderId"] = data.PaymentID

	response, err := g.post(ctx, "/void", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Capture, ön provizyonu tahsile dönüştürür.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	amount := int64(0)
	if data.Amount != nil {
		amount = data.Amount.MinorUnits()
	}

	request := g.baseRequest()
	request["orderId"] = data.OrderID
	request["amount"] = amount

	response, err := g.post(ctx, "/postAuth", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	request := g.baseRequest()
	request["orderId"] = orderID

	response, err := g.post(ctx, "/inquiry", request)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	code := driver.Pick(response, "RequestStatus", "OrderStatus")
	if code == "" {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           anadolupay.MapToslaStatus(code),
		OrderID:          orderID,
		PaymentID:        driver.Pick(response, "TransactionId"),
		TransactionTime:  driver.Pick(response, "CreateDate", "TransactionDate"),
		MaskedCardNumber: driver.Pick(response, "MaskedPan"),
		ErrorMessage:     driver.Pick(response, "BankResponseMessage", "Message"),
		Raw:              response,
	}

	// Tosla tutarları kuruş cinsinden bildirir.
	if amount, err := strconv.ParseInt(driver.Pick(response, "Amount"), 10, 64); err == nil {
		money := anadolupay.FromMinorUnits(amount, "TRY")
		result.Amount = &money
	}

	return result, nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
//
// Durum sorgusu siparişin güncel hâlini verir. Hareket dökümü o sipariş
// üzerindeki tüm işlemleri sırasıyla listeler. Yanıt sağlayıcıya özel
// olduğu için ham hâliyle iletilir.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	request := g.baseRequest()
	request["orderId"] = orderID

	return g.post(ctx, "/history", request)
}

// baseRequest, her isteğin taşıdığı kimlik ve imza alanlarını kurar.
//
// İmza rnd ve timeSpan alanlarını da kapsadığı için burada hesaplanır.
// Alanlar eklendikten sonra imzayı yeniden hesaplamak gerekmez, çünkü
// Tosla imzaya yalnızca bu beş değeri katar.
func (g *Gateway) baseRequest() map[string]any {
	random, err := driver.RandomHex(driverName, randomLength)
	if err != nil {
		// RandomHex yalnızca sistemin rastgelelik kaynağı çalışmazsa
		// hata verir. O durumda imzasız istek atmak yerine boş bir
		// değerle devam edip sağlayıcının reddetmesini beklemek yanlış
		// olurdu. Bu yüzden çağıran taraf hatayı post() üzerinden alır.
		random = ""
	}

	stamp := timeSpan(g.now())

	return map[string]any{
		"clientId": g.clientID,
		"apiUser":  g.apiUser,
		"rnd":      random,
		"timeSpan": stamp,
		"hash":     sign(g.secretKey, g.clientID, g.apiUser, random, stamp),
	}
}

func (g *Gateway) post(
	ctx context.Context,
	operation string,
	request map[string]any,
) (map[string]any, error) {
	if request["rnd"] == "" {
		return nil, anadolupay.PaymentFailedError(
			"Tosla isteği için rastgele değer üretilemedi",
			map[string]any{"driver": driverName},
		)
	}

	body, err := json.Marshal(request)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Tosla isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName},
		)
	}

	return g.transport.PostJSON(ctx, operation, body, nil)
}

func (g *Gateway) currencyOf(amount anadolupay.Money) (int, error) {
	code, err := amount.NumericCurrency()
	if err != nil {
		return 0, err
	}

	return numericCurrency(code)
}

// mapPaymentResponse, ödeme ve provizyon kapama yanıtlarını eşler.
func (g *Gateway) mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "BankResponseCode") == successCode

	paymentID := driver.Pick(response, "TransactionId")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "BankResponseMessage", "Message")
		result.ErrorCode = driver.Pick(response, "BankResponseCode", "Code")
	}

	return result
}

// mapReversal, iade ve iptal yanıtlarını eşler.
func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "BankResponseCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "TransactionId")
	} else {
		result.ErrorMessage = driver.Pick(response, "BankResponseMessage", "Message")
	}

	return result
}

// installmentCount, taksit sayısını Tosla'nın beklediği biçime çevirir.
// Tek çekim sıfırdır.
func installmentCount(data anadolupay.CreatePaymentData) int {
	if data.Installments() > 1 {
		return data.Installments()
	}

	return 0
}

func messageOf(response map[string]any, fallback string) string {
	if message := driver.Pick(response, "Message", "BankResponseMessage"); message != "" {
		return message
	}

	return fallback
}
