// Package akbankpos, Akbank'ın yeni JSON tabanlı sanal POS sürücüsünü
// sunar.
//
// Akbank'ın Asseco tabanlı eski sanal POS'unun yerini alan REST/JSON
// API'sidir. Eski kurulum NestPay ailesinde yaşar (bkz. gateway/asseco).
//
// # İmzalar
//
// İki imza vardır ve ikisi de hmac-sha512 + base64 üretir.
//
//   - Her API isteği, gövdenin **tamamı** üzerinden hesaplanan auth-hash
//     başlığıyla imzalanır. Gövde bir kez kodlanır ve aynı baytlar hem
//     imzada hem istekte kullanılır.
//   - 3D formu ayrı bir imza kullanır. 22 alan sabit bir sırada,
//     ayraçsız birleştirilir. Kullanılmayan alanlar boş dizgi olarak
//     imzaya girer, atlanmaz.
//
// # Durum sorgusu yok
//
// Akbank'ın yeni API'si tekil sipariş durumu sorgusu sunmuyor. Bunun
// yerine hareket dökümü döndürüyor. Bu yüzden sürücü StatusQuerier
// uygulamaz ve siparişin son durumu dökümden okunur.
//
// Başarı ölçütü responseCode alanının "VPS-0000" olmasıdır.
package akbankpos

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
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
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
	_ anadolupay.RecurringPayer      = (*Gateway)(nil)
)

const (
	driverName = "akbank-pos"

	// successCode, bankanın başarılı işlem kodudur.
	successCode = "VPS-0000"

	// apiVersion, API sürümüdür.
	apiVersion = "1.00"

	// İşlem kodları.
	txnCode3D               = "3000"
	txnCodeNonSecure        = "1000"
	txnCode3DPreAuth        = "3004"
	txnCodeNonSecurePreAuth = "1004"
	txnCodeCapture          = "1005"
	txnCodeRefund           = "1002"
	txnCodeCancel           = "1003"
	txnCodeOrderHistory     = "1010"

	// randomLength, imzaya giren rastgele değerin uzunluğudur.
	randomLength = 128
)

// recurringFrequencies, Akbank'ın tekrar frekansı kodlarıdır.
var recurringFrequencies = map[anadolupay.RecurringFrequency]string{
	anadolupay.FrequencyDay:   "D",
	anadolupay.FrequencyWeek:  "W",
	anadolupay.FrequencyMonth: "M",
	anadolupay.FrequencyYear:  "Y",
}

// hashFieldOrder, 3D form imzasının alan sırasıdır. Sıra bankaca
// sabitlenmiştir ve kullanılmayan alanlar boş dizgi olarak imzaya girer.
var hashFieldOrder = []string{
	"paymentModel", "txnCode", "merchantSafeId", "terminalSafeId", "orderId",
	"lang", "amount", "ccbRewardAmount", "pcbRewardAmount", "xcbRewardAmount",
	"currencyCode", "installCount", "okUrl", "failUrl", "emailAddress",
	"subMerchantId", "creditCard", "expiredDate", "cvv", "randomNumber",
	"requestDateTime", "b2bIdentityNumber",
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantSafeID, TerminalSafeID ve SecretKey Akbank panelinden
	// alınır. Üçü de zorunludur.
	MerchantSafeID string
	TerminalSafeID string
	SecretKey      string

	// PaymentAPIURL, API kök adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// Lang, ödeme verisinde dil belirtilmediğinde kullanılır. Verilmezse
	// "TR".
	Lang string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Akbank POS geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantSafeID string
	terminalSafeID string
	secretKey      string
	gateway3DURL   string
	lang           string
	verifyHash     bool
	transport      *transport.Client

	// now, zaman damgasının kaynağıdır. Testlerin damgayı
	// sabitleyebilmesi için alan olarak tutulur.
	now func() time.Time
}

// New, yapılandırmadan bir Akbank POS geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantSafeID", config.MerchantSafeID},
		{"TerminalSafeID", config.TerminalSafeID},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Akbank POS yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	lang := config.Lang
	if lang == "" {
		lang = "TR"
	}

	return &Gateway{
		merchantSafeID: config.MerchantSafeID,
		terminalSafeID: config.TerminalSafeID,
		secretKey:      config.SecretKey,
		gateway3DURL:   config.Gateway3DURL,
		lang:           lang,
		verifyHash:     !config.DisableHashVerification,
		now:            time.Now,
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

	if g.gateway3DURL == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Akbank POS 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	fields, err := g.formFields(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: fields,
		Raw:        map[string]any{"formFields": fields},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

func (g *Gateway) formFields(data anadolupay.CreatePaymentData) (map[string]string, error) {
	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return nil, err
	}

	successURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return nil, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	random, err := driver.RandomHex(driverName, randomLength)
	if err != nil {
		return nil, err
	}

	txnCode := txnCode3D
	if data.PreAuthorization {
		txnCode = txnCode3DPreAuth
	}

	fields := map[string]string{
		"paymentModel":    paymentModelCode(data.Model),
		"txnCode":         txnCode,
		"merchantSafeId":  g.merchantSafeID,
		"terminalSafeId":  g.terminalSafeID,
		"orderId":         data.OrderID,
		"lang":            g.language(data.Lang),
		"amount":          data.Amount.DecimalString(),
		"currencyCode":    currency,
		"installCount":    strconv.Itoa(data.Installments()),
		"okUrl":           successURL,
		"failUrl":         failURL,
		"randomNumber":    random,
		"requestDateTime": g.requestDateTime(),
	}

	// 3D Host modelinde kart bilgileri Akbank'ın sayfasında toplanır.
	if data.Model != anadolupay.Model3DHost {
		card, err := driver.RequireCard(driverName, data)
		if err != nil {
			return nil, err
		}

		fields["creditCard"] = card.Number
		fields["expiredDate"] = card.Expiry("my")
		fields["cvv"] = card.CVV
	}

	fields["hash"] = g.create3DHash(fields)

	return fields, nil
}

// create3DHash, 3D formunun imzasını üretir.
//
// Alanlar sabit sırada, ayraçsız birleştirilir. Formda bulunmayan
// alanlar boş dizgi olarak imzaya girer. Atlanırsa imza tutmaz.
func (g *Gateway) create3DHash(fields map[string]string) string {
	var builder strings.Builder

	for _, field := range hashFieldOrder {
		builder.WriteString(fields[field])
	}

	return g.hmac(builder.String())
}

// Verify, bankanın 3D dönüşünü doğrular.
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
			"orderId": orderIDOf(data.Payload),
		})
	}

	if driver.Pick(data.Payload, "responseCode") != successCode {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	// 3D Pay ve 3D Host modellerinde provizyon banka tarafında
	// tamamlanır. Sonuç dönüşte gelir.
	if !requiresProvision(data) {
		return anadolupay.VerificationResponse{
			Success:   true,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationSuccess,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	amount := driver.Pick(data.Payload, "amount")
	currencyRaw := driver.Pick(data.Payload, "currencyCode")
	installmentRaw := driver.Pick(data.Payload, "installCount")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return anadolupay.VerificationResponse{}, err
	} else if ok {
		expectedAmount := orderMoney.DecimalString()
		if err := driver.AssertOrderFieldMatches(driverName, "amount", expectedAmount, amount); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		amount = expectedAmount
	}

	if orderCurrency := data.OrderString("currency"); orderCurrency != "" {
		expectedCurrency, err := anadolupay.CurrencyNumeric(orderCurrency)
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		if err := driver.AssertOrderFieldMatches(driverName, "currencyCode", expectedCurrency, currencyRaw); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		currencyRaw = expectedCurrency
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		if orderInstallment < 1 {
			orderInstallment = 1
		}

		expectedInstallment := strconv.Itoa(orderInstallment)
		if err := driver.AssertOrderFieldMatches(driverName, "installCount", expectedInstallment, installmentRaw); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		installmentRaw = expectedInstallment
	}

	currency, _ := strconv.Atoi(currencyRaw)
	if currency == 0 {
		currency = 949
	}

	installment, _ := strconv.Atoi(installmentRaw)
	if installment < 1 {
		installment = 1
	}

	clientIP := driver.Pick(data.Payload, "ipAddress")
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}

	motoInd := 0

	body, err := g.newRequest(txnCodeNonSecure, orderIDOf(data.Payload))
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	body.Transaction = &transactionDetails{
		Amount:       amount,
		CurrencyCode: currency,
		MotoInd:      &motoInd,
		InstallCount: &installment,
	}
	body.SecureTxn = &secureTransaction{
		SecureID:      driver.Pick(data.Payload, "secureId"),
		SecureEcomInd: driver.Pick(data.Payload, "secureEcomInd"),
		SecureData:    driver.Pick(data.Payload, "secureData"),
		SecureMd:      driver.Pick(data.Payload, "secureMd"),
	}
	body.Customer = &customer{IPAddress: clientIP}

	provision, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "responseCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: orderIDOf(data.Payload),
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular.
//
// İmzaya giren alanların adları hashParams alanında **artı** ile
// ayrılarak bildirilir. Diğer bankaların iki noktalı biçiminden farklı.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "hash")
	parameters := driver.Pick(payload, "hashParams")

	if incoming == "" || parameters == "" {
		return false
	}

	// Zorunlu alan kümesi Akbank POS banka dönüş şemasına dayanır.
	fields, ok := driver.ParseSignedFields(
		parameters,
		"+",
		[][]string{{"orderid"}, {"mdstatus"}, {"responsecode"}, {"amount"}},
		[]string{"hash", "hashparams"},
	)
	if !ok {
		return false
	}

	var values strings.Builder

	for _, field := range fields {
		values.WriteString(driver.Pick(payload, field))
	}

	expected := g.hmac(values.String())

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	cardData, err := driver.RequireCard(driverName, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := numericCurrency(data.Amount)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	plan, err := recurringPlanOf(data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	txnCode := txnCodeNonSecure
	if data.PreAuthorization {
		txnCode = txnCodeNonSecurePreAuth
	}

	body, err := g.newRequest(txnCode, data.OrderID)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	motoInd := 0
	installment := data.Installments()

	body.Card = &card{
		CardNumber: cardData.Number,
		CVV2:       cardData.CVV,
		ExpireDate: cardData.Expiry("my"),
	}
	body.Transaction = &transactionDetails{
		Amount:       data.Amount.DecimalString(),
		CurrencyCode: currency,
		MotoInd:      &motoInd,
		InstallCount: &installment,
	}
	body.Customer = &customer{IPAddress: data.ClientIP()}

	if plan != nil {
		cycle, err := plan.FrequencyCode(recurringFrequencies)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		body.Recurring = &recurring{
			FrequencyInterval: plan.Interval,
			FrequencyCycle:    cycle,
			NumberOfPayments:  plan.PaymentCount,
		}
	}

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, tam veya kısmi iade yapar.
//
// Akbank tutarsız iade kabul etmez. Tutar verilmezse sipariş üzerinde
// işlem yapılabilecek kalan tutar hareket dökümünden hesaplanır.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	orderID := reversalOrderID(data)

	amount := ""
	currency := 949

	if data.Amount != nil {
		amount = data.Amount.DecimalString()

		code, err := numericCurrency(*data.Amount)
		if err != nil {
			return anadolupay.RefundResponse{}, err
		}

		currency = code
	} else {
		remaining, err := g.remainingAmount(ctx, orderID)
		if err != nil {
			return anadolupay.RefundResponse{}, err
		}

		amount = remaining.DecimalString()
	}

	ip := data.MetaString("ip")
	if ip == "" {
		ip = "127.0.0.1"
	}

	body, err := g.newRequest(txnCodeRefund, orderID)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	body.Transaction = &transactionDetails{Amount: amount, CurrencyCode: currency}
	body.Customer = &customer{IPAddress: ip}

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Cancel, gün sonu kapanmadan önce işlemi iptal eder.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	body, err := g.newRequest(txnCodeCancel, reversalOrderID(data))
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Capture, ön provizyonu tahsile dönüştürür. Tutar verilmezse ön
// provizyonun tamamı kapatılır.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	amount := ""
	currency := 949

	if data.Amount != nil {
		amount = data.Amount.DecimalString()

		code, err := numericCurrency(*data.Amount)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		currency = code
	} else {
		remaining, err := g.remainingAmount(ctx, data.OrderID)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		amount = remaining.DecimalString()
	}

	body, err := g.newRequest(txnCodeCapture, data.OrderID)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	body.Transaction = &transactionDetails{Amount: amount, CurrencyCode: currency}
	body.Customer = &customer{IPAddress: data.ClientIP()}

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
//
// Akbank tekil durum sorgusu sunmadığı için siparişin son durumu da bu
// dökümden okunur.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	body, err := g.newRequest(txnCodeOrderHistory, orderID)
	if err != nil {
		return nil, err
	}

	return g.post(ctx, body)
}

// SupportedRecurringFrequencies, Akbank'ın desteklediği tekrar
// frekanslarını döndürür.
func (g *Gateway) SupportedRecurringFrequencies() []anadolupay.RecurringFrequency {
	frequencies := make([]anadolupay.RecurringFrequency, 0, len(recurringFrequencies))

	for _, frequency := range anadolupay.RecurringFrequencies() {
		if _, ok := recurringFrequencies[frequency]; ok {
			frequencies = append(frequencies, frequency)
		}
	}

	return frequencies
}

// remainingAmount, sipariş üzerinde işlem yapılabilecek kalan tutarı
// hareket dökümünden hesaplar.
//
// Satış ve ön provizyon kayıtları eklenir, iade ve iptaller düşülür.
// Akbank tutarsız iade kabul etmediği için bu hesap gerekiyor. Alan
// sıfır gittiğinde banka "Hatalı Tutar" döndürüyor.
func (g *Gateway) remainingAmount(ctx context.Context, orderID string) (anadolupay.Money, error) {
	history, err := g.OrderHistory(ctx, orderID, nil)
	if err != nil {
		return anadolupay.Money{}, err
	}

	rows, _ := history["txnDetailList"].([]any)

	var total int64

	for _, row := range rows {
		record, ok := row.(map[string]any)
		if !ok {
			continue
		}

		if driver.Pick(record, "responseCode") != successCode {
			continue
		}

		amount, err := anadolupay.ParseDecimal(driver.Pick(record, "amount"), "TRY")
		if err != nil {
			continue
		}

		switch driver.Pick(record, "txnCode") {
		case txnCodeNonSecure, txnCode3D, txnCodeNonSecurePreAuth, txnCode3DPreAuth:
			total += amount.MinorUnits()

		case txnCodeRefund, txnCodeCancel:
			total -= amount.MinorUnits()
		}
	}

	if total <= 0 {
		return anadolupay.Money{}, anadolupay.PaymentFailedError(
			"Akbank siparişinde işlem yapılabilecek tutar bulunamadı; tutarı açıkça verin",
			map[string]any{"driver": driverName, "orderId": orderID},
		)
	}

	return anadolupay.FromMinorUnits(total, "TRY"), nil
}

// newRequest, her isteğin taşıdığı ortak alanları kurar.
func (g *Gateway) newRequest(txnCode, orderID string) (request, error) {
	random, err := driver.RandomHex(driverName, randomLength)
	if err != nil {
		return request{}, err
	}

	return request{
		Terminal: terminal{
			MerchantSafeID: g.merchantSafeID,
			TerminalSafeID: g.terminalSafeID,
		},
		Version:         apiVersion,
		TxnCode:         txnCode,
		RequestDateTime: g.requestDateTime(),
		RandomNumber:    random,
		Order:           order{OrderID: orderID},
	}, nil
}

// post, isteği auth-hash başlığıyla imzalayıp gönderir.
//
// İmza gövdenin tam olarak gönderilen hâli üzerinden hesaplanır. Gövde
// bir kez kodlanır ve aynı baytlar hem imzada hem istekte kullanılır.
func (g *Gateway) post(ctx context.Context, body request) (map[string]any, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Akbank POS isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName},
		)
	}

	header := http.Header{}
	header.Set("auth-hash", g.hmac(string(encoded)))

	return g.transport.PostJSON(ctx, "/transaction/process", encoded, header)
}

func (g *Gateway) hmac(value string) string {
	mac := hmac.New(sha512.New, []byte(g.secretKey))
	mac.Write([]byte(value))

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// requestDateTime, isteğin zaman damgasını bankanın beklediği biçimde
// üretir.
func (g *Gateway) requestDateTime() string {
	return g.now().Format("2006-01-02T15:04:05.000")
}

func (g *Gateway) language(lang string) string {
	if strings.EqualFold(lang, "EN") {
		return "EN"
	}

	if lang != "" {
		return "TR"
	}

	return g.lang
}

// requiresProvision, dönüşten sonra ayrı bir provizyon isteği gerekip
// gerekmediğini bildirir.
func requiresProvision(data anadolupay.VerifyPaymentData) bool {
	if orderModel := driver.OrderPaymentModel(data); orderModel != "" {
		return orderModel == anadolupay.Model3DSecure
	}

	// İmzasız eklenmiş bir model alanıyla provizyonun atlanmasını önlemek için
	// alan yalnızca imzalı listede yer alıyorsa dikkate alınır.
	if !driver.IsFieldSigned(data.Payload, "hashParams", "+", "paymentModel") {
		return true
	}

	switch driver.Pick(data.Payload, "paymentModel") {
	case "3D_PAY", "3D_PAY_HOSTING":
		return false
	default:
		return true
	}
}

// paymentModelCode, ödeme modelini bankanın kodlamasına çevirir.
func paymentModelCode(model anadolupay.PaymentModel) string {
	switch model {
	case anadolupay.Model3DPay:
		return "3D_PAY"
	case anadolupay.Model3DHost:
		return "3D_PAY_HOSTING"
	case anadolupay.ModelNonSecure:
		return "PAY_HOSTING"
	default:
		return "3D"
	}
}

func numericCurrency(amount anadolupay.Money) (int, error) {
	code, err := amount.NumericCurrency()
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(strings.TrimLeft(code, "0"))
}

// reversalOrderID, iade ve iptalin dayandığı sipariş numarasını
// döndürür.
//
// Akbank bu işlemleri banka referansıyla (rrn) değil sipariş
// numarasıyla eşler. Yanlışı gönderildiğinde "VPS-1007 Orjinal İşlem
// bulunamadı" döner.
func reversalOrderID(data anadolupay.RefundPaymentData) string {
	if orderID := data.MetaString("order_id"); orderID != "" {
		return orderID
	}

	return data.PaymentID
}

// orderIDOf, dönüşten sipariş numarasını okur. Numara order bloğunun
// içinde de kökte de bulunabiliyor.
func orderIDOf(payload map[string]any) string {
	if block, ok := payload["order"].(map[string]any); ok {
		if orderID := driver.Pick(block, "orderId"); orderID != "" {
			return orderID
		}
	}

	return driver.Pick(payload, "orderId")
}

func recurringPlanOf(data anadolupay.CreatePaymentData) (*anadolupay.RecurringPlan, error) {
	value, ok := data.Metadata["recurring"]
	if !ok {
		return nil, nil
	}

	plan, ok := value.(anadolupay.RecurringPlan)
	if !ok {
		pointer, ok := value.(*anadolupay.RecurringPlan)
		if !ok || pointer == nil {
			return nil, anadolupay.PaymentFailedError(
				"metadata[\"recurring\"] bir anadolupay.RecurringPlan olmalıdır",
				map[string]any{"driver": driverName},
			)
		}

		plan = *pointer
	}

	if err := plan.Validate(); err != nil {
		return nil, err
	}

	return &plan, nil
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "responseCode") == successCode

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: orderID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "hostMessage", "responseMessage")
		result.ErrorCode = driver.Pick(response, "responseCode")
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "responseCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		if block, ok := response["transaction"].(map[string]any); ok {
			if rrn := driver.Pick(block, "rrn"); rrn != "" && rrn != "0" {
				result.RefundID = rrn
			}
		}
	} else {
		result.ErrorMessage = driver.Pick(response, "hostMessage", "responseMessage")
	}

	return result
}
