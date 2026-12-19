// Package interpos, Denizbank InterPos (Intertech VPOS) sanal POS
// sürücüsünü sunar.
//
// Paketteki tek sürücü ki hem 3D formu hem sunucu istekleri düz form
// alanlarından oluşuyor. XML hiç kullanılmıyor.
//
// # İmzalar
//
// İkisi de sha1 + base64 üretir ve alanlar ayraçsız birleştirilir.
//
//   - 3D form imzası ShopCode + OrderId + PurchAmount + OkUrl + FailUrl +
//     TxnType + InstallmentCount + Rnd + gizli anahtar.
//   - Dönüş imzası, bankanın HASHPARAMS alanında iki nokta ile bildirdiği
//     alanların değerleri + gizli anahtar.
//
// Tutarlar doğal gösterimle gider ve başarı ölçütü ProcReturnCode
// alanının "00" olmasıdır.
package interpos

import (
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
	"github.com/Voxyfy/anadolupay-go/internal/transport"
)

// Sürücünün uyduğu sözleşmeler derleme zamanında denetlenir.
var (
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.Canceller     = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer = (*Gateway)(nil)
)

const (
	// successCode, bankanın başarılı işlem kodudur.
	successCode = "00"

	// moto, işlemin türünü bildirir. 0 e-ticaret.
	moto = "0"

	// randomLength, imzaya giren Rnd alanının uzunluğudur.
	randomLength = 24

	// emptyVoidDate, bankanın "iptal edilmedi" anlamında döndürdüğü
	// tarih değeridir. Boş dizgi yerine bu değeri döndürmesi, alanın
	// dolu olup olmadığına bakan bir denetimi yanıltır.
	emptyVoidDate = "1.1.0001 00:00:00"
)

// cardTypes, kart tipi kodlarıdır.
var cardTypes = map[string]string{
	"visa":       "0",
	"mastercard": "1",
	"amex":       "2",
	"troy":       "3",
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// Bank, günlüklerde görünen banka adıdır. Verilmezse "denizbank".
	Bank string

	// ShopCode, Username, Password ve SecretKey üye işyeri
	// bilgileridir. Dördü de zorunludur.
	ShopCode  string
	Username  string
	Password  string
	SecretKey string

	// PaymentAPIURL, sunucu isteklerinin adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// Lang, ödeme verisinde dil belirtilmediğinde kullanılır. Verilmezse
	// "tr".
	Lang string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, InterPos sanal POS geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	bank         string
	shopCode     string
	username     string
	password     string
	secretKey    string
	gateway3DURL string
	lang         string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir InterPos geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 5)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"ShopCode", config.ShopCode},
		{"Username", config.Username},
		{"Password", config.Password},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"InterPos yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"missing": missing},
		)
	}

	bank := config.Bank
	if bank == "" {
		bank = "denizbank"
	}

	lang := config.Lang
	if lang == "" {
		lang = "tr"
	}

	return &Gateway{
		bank:         bank,
		shopCode:     config.ShopCode,
		username:     config.Username,
		password:     config.Password,
		secretKey:    config.SecretKey,
		gateway3DURL: config.Gateway3DURL,
		lang:         lang,
		verifyHash:   !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     bank,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   charset.UTF8,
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
			"InterPos 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"bank": g.bank, "orderId": normalized.OrderID},
		)
	}

	currency, err := normalized.Amount.NumericCurrency()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	successURL, err := driver.RequireURL(g.bank, normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	failURL := normalized.FailURL
	if failURL == "" {
		failURL = successURL
	}

	random, err := driver.RandomHex(g.bank, randomLength)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	fields := map[string]string{
		"ShopCode":         g.shopCode,
		"TxnType":          transactionType(normalized),
		"SecureType":       secureType(normalized.Model),
		"PurchAmount":      normalized.Amount.NaturalString(),
		"OrderId":          normalized.OrderID,
		"OkUrl":            successURL,
		"FailUrl":          failURL,
		"Rnd":              random,
		"Lang":             g.language(normalized.Lang),
		"Currency":         currency,
		"InstallmentCount": installmentField(normalized),
	}

	// 3D Host modelinde kart bilgileri banka sayfasında toplanır.
	if normalized.Model != anadolupay.Model3DHost {
		card, err := driver.RequireCard(g.bank, normalized)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		fields["CardType"] = cardTypes[strings.ToLower(card.Type)]
		fields["Pan"] = card.Number
		fields["Expiry"] = card.Expiry("my")
		fields["Cvv2"] = card.CVV
	}

	fields["Hash"] = g.create3DHash(fields)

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

func (g *Gateway) create3DHash(fields map[string]string) string {
	return g.hash(strings.Join([]string{
		fields["ShopCode"],
		fields["OrderId"],
		fields["PurchAmount"],
		fields["OkUrl"],
		fields["FailUrl"],
		fields["TxnType"],
		fields["InstallmentCount"],
		fields["Rnd"],
		g.secretKey,
	}, ""))
}

// Verify, bankanın 3D dönüşünü doğrular.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(g.bank, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if g.verifyHash && !g.checkCallbackHash(data.Payload) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(g.bank, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": orderIDOf(data.Payload),
		})
	}

	if !is3DSuccess(data.Payload) {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	if !requiresProvision(data) {
		approved := driver.Pick(data.Payload, "ProcReturnCode") == successCode

		status := anadolupay.VerificationFailed
		if approved {
			status = anadolupay.VerificationSuccess
		}

		paymentID := driver.Pick(data.Payload, "TransId", "HostRefNum")
		if paymentID == "" {
			paymentID = orderIDOf(data.Payload)
		}

		return anadolupay.VerificationResponse{
			Success:   approved,
			PaymentID: paymentID,
			Status:    status,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	amount := driver.Pick(data.Payload, "PurchAmount")
	currency := driver.Pick(data.Payload, "Currency")
	installment := driver.Pick(data.Payload, "InstallmentCount")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return anadolupay.VerificationResponse{}, err
	} else if ok {
		expectedAmount := orderMoney.NaturalString()
		if err := driver.AssertOrderFieldMatches(g.bank, "PurchAmount", expectedAmount, amount); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		amount = expectedAmount
	}

	if orderCurrency := data.OrderString("currency"); orderCurrency != "" {
		expectedCurrency, err := anadolupay.CurrencyNumeric(orderCurrency)
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		if err := driver.AssertOrderFieldMatches(g.bank, "Currency", expectedCurrency, currency); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		currency = expectedCurrency
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		expectedInstallment := installmentField(anadolupay.CreatePaymentData{Installment: orderInstallment})
		if err := driver.AssertOrderFieldMatches(g.bank, "InstallmentCount", expectedInstallment, installment); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		installment = expectedInstallment
	}

	provision, err := g.post(ctx, map[string]string{
		"UserCode":                g.username,
		"UserPass":                g.password,
		"ShopCode":                g.shopCode,
		"TxnType":                 "Auth",
		"SecureType":              "NonSecure",
		"OrderId":                 orderIDOf(data.Payload),
		"PurchAmount":             amount,
		"Currency":                currency,
		"InstallmentCount":        installment,
		"MD":                      driver.Pick(data.Payload, "MD"),
		"PayerTxnId":              driver.Pick(data.Payload, "PayerTxnId"),
		"Eci":                     driver.Pick(data.Payload, "Eci"),
		"PayerAuthenticationCode": driver.Pick(data.Payload, "PayerAuthenticationCode"),
		"MOTO":                    moto,
		"Lang":                    g.lang,
	})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "ProcReturnCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "TransId")
	if paymentID == "" {
		paymentID = orderIDOf(data.Payload)
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular.
//
// İmzaya giren alanların adları sabit değil. Banka onları HASHPARAMS
// alanında iki nokta ile bildirir.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "HASH")
	parameters := driver.Pick(payload, "HASHPARAMS")

	if incoming == "" || parameters == "" {
		return false
	}

	// Zorunlu alan kümesi InterPos banka dönüş şemasına dayanır.
	fields, ok := driver.ParseSignedFields(
		parameters,
		":",
		[][]string{{"orderid"}, {"3dstatus", "mdstatus"}, {"procreturncode"}},
		[]string{"hash", "hashparams"},
	)
	if !ok {
		return false
	}

	var values strings.Builder

	for _, field := range fields {
		values.WriteString(driver.Pick(payload, field))
	}

	expected := g.hash(values.String() + g.secretKey)

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	card, err := driver.RequireCard(g.bank, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	response, err := g.post(ctx, map[string]string{
		"UserCode":         g.username,
		"UserPass":         g.password,
		"ShopCode":         g.shopCode,
		"TxnType":          transactionType(data),
		"SecureType":       "NonSecure",
		"OrderId":          data.OrderID,
		"PurchAmount":      data.Amount.NaturalString(),
		"Currency":         currency,
		"InstallmentCount": installmentField(data),
		"MOTO":             moto,
		"Lang":             g.language(data.Lang),
		"CardType":         cardTypes[strings.ToLower(card.Type)],
		"Pan":              card.Number,
		"Expiry":           card.Expiry("my"),
		"Cvv2":             card.CVV,
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, tam veya kısmi iade yapar.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	fields := map[string]string{
		"UserCode":   g.username,
		"UserPass":   g.password,
		"ShopCode":   g.shopCode,
		"orgOrderId": data.PaymentID,
		"TxnType":    "Refund",
		"SecureType": "NonSecure",
		"Lang":       g.lang,
		"MOTO":       moto,
	}

	if data.Amount != nil {
		fields["PurchAmount"] = data.Amount.NaturalString()
	}

	response, err := g.post(ctx, fields)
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
	response, err := g.post(ctx, map[string]string{
		"UserCode":   g.username,
		"UserPass":   g.password,
		"ShopCode":   g.shopCode,
		"orgOrderId": data.PaymentID,
		"TxnType":    "Void",
		"SecureType": "NonSecure",
		"Lang":       g.lang,
	})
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
	currencyCode := "TRY"
	if data.Amount != nil {
		currencyCode = data.Amount.Currency()
	}

	currency, err := anadolupay.CurrencyNumeric(currencyCode)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := "0"
	if data.Amount != nil {
		amount = data.Amount.NaturalString()
	}

	response, err := g.post(ctx, map[string]string{
		"UserCode":    g.username,
		"UserPass":    g.password,
		"ShopCode":    g.shopCode,
		"TxnType":     "PostAuth",
		"SecureType":  "NonSecure",
		"OrderId":     "",
		"orgOrderId":  data.OrderID,
		"PurchAmount": amount,
		"Currency":    currency,
		"MOTO":        moto,
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.post(ctx, map[string]string{
		"UserCode":   g.username,
		"UserPass":   g.password,
		"ShopCode":   g.shopCode,
		"OrderId":    "",
		"orgOrderId": orderID,
		"TxnType":    "StatusHistory",
		"SecureType": "NonSecure",
		"Lang":       g.lang,
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if driver.Pick(response, "ProcReturnCode") != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:           true,
		OrderID:         orderID,
		PaymentID:       driver.Pick(response, "TransId"),
		TransactionTime: driver.Pick(response, "TransactionDate", "TrxDate"),
		ErrorMessage:    driver.Pick(response, "ErrorMessage"),
		Raw:             response,
	}

	if returned := driver.Pick(response, "OrderId"); returned != "" {
		result.OrderID = returned
	}

	if refunded := driver.Pick(response, "RefundedAmount"); refunded != "" {
		if money, err := anadolupay.ParseDecimal(refunded, "TRY"); err == nil && !money.IsZero() {
			result.RefundedAmount = &money
		}
	}

	if amount := driver.Pick(response, "PurchAmount"); amount != "" {
		if money, err := anadolupay.ParseDecimal(amount, "TRY"); err == nil {
			result.Amount = &money
		}
	}

	// İptal, iptal tarihinin varlığından anlaşılır. Banka "iptal
	// edilmedi" durumunda boş dizgi değil sabit bir tarih döndürüyor.
	// Yalnızca alanın dolu olmasına bakmak yanlış sonuç verir.
	voidDate := driver.Pick(response, "VoidDate")

	switch {
	case voidDate != "" && voidDate != emptyVoidDate:
		result.Status = anadolupay.StatusCancelled
	case result.RefundedAmount != nil:
		result.Status = anadolupay.StatusRefunded
	default:
		result.Status = anadolupay.StatusPaid
	}

	return result, nil
}

// post, isteği form alanları olarak gönderir ve yanıtı biçimine göre
// çözer.
func (g *Gateway) post(ctx context.Context, fields map[string]string) (map[string]any, error) {
	return g.transport.PostFormAuto(ctx, "", fields)
}

func (g *Gateway) hash(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func (g *Gateway) language(lang string) string {
	if strings.EqualFold(lang, "en") {
		return "en"
	}

	if lang != "" {
		return "tr"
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
	if !driver.IsFieldSigned(data.Payload, "HASHPARAMS", ":", "SecureType") {
		return true
	}

	switch driver.Pick(data.Payload, "SecureType") {
	case "3DPay", "3DHost":
		return false
	default:
		return true
	}
}

// is3DSuccess, 3D doğrulamasının başarılı olup olmadığını bildirir.
// InterPos'ta 1-4 arası değerler başarılı sayılır.
func is3DSuccess(payload map[string]any) bool {
	switch driver.Pick(payload, "3DStatus", "mdStatus") {
	case "1", "2", "3", "4":
		return true
	default:
		return false
	}
}

func secureType(model anadolupay.PaymentModel) string {
	switch model {
	case anadolupay.Model3DPay:
		return "3DPay"
	case anadolupay.Model3DHost:
		return "3DHost"
	case anadolupay.ModelNonSecure:
		return "NonSecure"
	default:
		return "3DModel"
	}
}

func transactionType(data anadolupay.CreatePaymentData) string {
	if data.PreAuthorization {
		return "PreAuth"
	}

	return "Auth"
}

// installmentField, taksit alanını döndürür. InterPos tek çekimde alanı
// boş bekler.
func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return strconv.Itoa(data.Installments())
	}

	return ""
}

func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "OrderId", "TransId")
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "ProcReturnCode") == successCode

	paymentID := driver.Pick(response, "TransId")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "ErrorMessage", "ErrorCode")
		result.ErrorCode = driver.Pick(response, "ProcReturnCode")
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "ProcReturnCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "TransId")
	} else {
		result.ErrorMessage = driver.Pick(response, "ErrorMessage", "ErrorCode")
	}

	return result
}
