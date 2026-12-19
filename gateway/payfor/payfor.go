// Package payfor, PayFor (QNB Finansbank, Enpara, Ziraat Katılım) sanal
// POS sürücüsünü sunar.
//
// Banka adı yapılandırmada verilir. Protokol bankadan bankaya değişmez.
//
// # İmzalar
//
// İki imza vardır ve ikisi de sha1 + base64 üretir, alanlar ayraçsız
// birleştirilir.
//
//   - 3D form imzası MbrId + OrderId + PurchAmount + OkUrl + FailUrl +
//     TxnType + InstallmentCount + Rnd + gizli anahtar.
//   - Dönüş imzası farklı bir alan sırası kullanır. MerchantId + gizli
//     anahtar + OrderId + AuthCode + ProcReturnCode + 3DStatus +
//     ResponseRnd + UserCode.
//
// İki sıranın karıştırılması kolay ve karıştırıldığında yalnızca dönüş
// doğrulaması bozulur. Ödeme başlatma sorunsuz çalışmaya devam eder.
//
// Provizyon istekleri PayforRequest kök elemanlı XML'dir. Tutarlar doğal
// gösterimle gider ve başarı ölçütü ProcReturnCode alanının "00"
// olmasıdır.
package payfor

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
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
	"github.com/Voxyfy/anadolupay-go/internal/transport"
)

// Sürücünün uyduğu sözleşmeler derleme zamanında denetlenir.
var (
	_ anadolupay.Gateway             = (*Gateway)(nil)
	_ anadolupay.Canceller           = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
)

const (
	// successCode, bankanın başarılı işlem kodudur.
	successCode = "00"

	// moto, işlemin türünü bildirir. 0 e-ticaret.
	moto = "0"

	// defaultMbrID, üye işyeri grup numarasıdır ve PayFor
	// kurulumlarında sabittir.
	defaultMbrID = "5"

	// randomLength, imzaya giren Rnd alanının uzunluğudur.
	randomLength = 24
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// Bank, günlüklerde görünen banka adıdır (örn. "qnbfinansbank").
	// Verilmezse "payfor".
	Bank string

	// MerchantID, Username, Password ve SecretKey üye işyeri
	// bilgileridir. Dördü de zorunludur.
	MerchantID string
	Username   string
	Password   string
	SecretKey  string

	// MbrID, üye işyeri grup numarasıdır. Verilmezse "5".
	MbrID string

	// PaymentAPIURL, XML uçlarının adresidir. Zorunlu.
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

// Gateway, PayFor sanal POS geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	bank         string
	merchantID   string
	username     string
	password     string
	secretKey    string
	mbrID        string
	gateway3DURL string
	lang         string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir PayFor geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 5)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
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
			"PayFor yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"missing": missing},
		)
	}

	bank := config.Bank
	if bank == "" {
		bank = "payfor"
	}

	mbrID := config.MbrID
	if mbrID == "" {
		mbrID = defaultMbrID
	}

	lang := config.Lang
	if lang == "" {
		lang = "TR"
	}

	return &Gateway{
		bank:         bank,
		merchantID:   config.MerchantID,
		username:     config.Username,
		password:     config.Password,
		secretKey:    config.SecretKey,
		mbrID:        mbrID,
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
			"PayFor 3D modeli için Gateway3DURL tanımlanmalıdır",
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
		"MbrId":            g.mbrID,
		"MerchantID":       g.merchantID,
		"UserCode":         g.username,
		"OrderId":          normalized.OrderID,
		"Lang":             g.language(normalized.Lang),
		"SecureType":       secureType(normalized.Model),
		"TxnType":          transactionType(normalized),
		"PurchAmount":      normalized.Amount.NaturalString(),
		"InstallmentCount": installmentField(normalized),
		"Currency":         currency,
		"OkUrl":            successURL,
		"FailUrl":          failURL,
		"Rnd":              random,
	}

	// 3D Host modelinde kart bilgileri banka sayfasında toplanır.
	if normalized.Model != anadolupay.Model3DHost {
		card, err := driver.RequireCard(g.bank, normalized)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		fields["CardHolderName"] = card.HolderName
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

// create3DHash, 3D formunun imzasını üretir.
func (g *Gateway) create3DHash(fields map[string]string) string {
	return g.hash(strings.Join([]string{
		fields["MbrId"],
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
//
// 3D Secure modelinde doğrulamadan sonra ayrı bir provizyon isteği
// gerekir. 3D Pay ve 3D Host modellerinde banka provizyonu kendisi
// yapar. Model dönüşteki SecureType alanından okunur.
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

		paymentID := driver.Pick(data.Payload, "TransId", "AuthCode")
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

	// Provizyon 3D dönüşünde gelen RequestGuid ile tamamlanır. Kart ve
	// tutar yeniden gönderilmez.
	provision, err := g.post(ctx, provisionRequest{
		RequestGuid: driver.Pick(data.Payload, "RequestGuid"),
		UserCode:    g.username,
		UserPass:    g.password,
		OrderID:     orderIDOf(data.Payload),
		SecureType:  "3DModelPayment",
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
// Alan sırası 3D form imzasından farklıdır. İkisini karıştırmak yalnızca
// dönüş doğrulamasını bozar ve ödeme başlatma çalışmaya devam eder.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "ResponseHash")
	if incoming == "" {
		return false
	}

	expected := g.hash(strings.Join([]string{
		g.merchantID,
		g.secretKey,
		driver.Pick(payload, "OrderId"),
		driver.Pick(payload, "AuthCode"),
		driver.Pick(payload, "ProcReturnCode"),
		driver.Pick(payload, "3DStatus"),
		driver.Pick(payload, "ResponseRnd"),
		g.username,
	}, ""))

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

	response, err := g.post(ctx, saleRequest{
		MerchantID:       g.merchantID,
		UserCode:         g.username,
		UserPass:         g.password,
		MbrID:            g.mbrID,
		MOTO:             moto,
		OrderID:          data.OrderID,
		SecureType:       "NonSecure",
		TxnType:          transactionType(data),
		PurchAmount:      data.Amount.NaturalString(),
		Currency:         currency,
		InstallmentCount: installmentField(data),
		Lang:             g.language(data.Lang),
		CardHolderName:   card.HolderName,
		Pan:              card.Number,
		Expiry:           card.Expiry("my"),
		CVV2:             card.CVV,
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
	currency, err := g.currencyOf(data.Amount)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	request := reversalRequest{
		MerchantID: g.merchantID,
		UserCode:   g.username,
		UserPass:   g.password,
		MbrID:      g.mbrID,
		SecureType: "NonSecure",
		Lang:       g.lang,
		OrgOrderID: data.PaymentID,
		TxnType:    "Refund",
		Currency:   currency,
	}

	if data.Amount != nil {
		request.PurchAmount = data.Amount.NaturalString()
	}

	response, err := g.post(ctx, request)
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
	currency, err := g.currencyOf(data.Amount)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.post(ctx, reversalRequest{
		MerchantID: g.merchantID,
		UserCode:   g.username,
		UserPass:   g.password,
		MbrID:      g.mbrID,
		SecureType: "NonSecure",
		Lang:       g.lang,
		OrgOrderID: data.PaymentID,
		TxnType:    "Void",
		Currency:   currency,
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
	currency, err := g.currencyOf(data.Amount)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := "0"
	if data.Amount != nil {
		amount = data.Amount.NaturalString()
	}

	response, err := g.post(ctx, reversalRequest{
		MerchantID:  g.merchantID,
		UserCode:    g.username,
		UserPass:    g.password,
		MbrID:       g.mbrID,
		OrgOrderID:  data.OrderID,
		SecureType:  "NonSecure",
		TxnType:     "PostAuth",
		PurchAmount: amount,
		Currency:    currency,
		Lang:        g.lang,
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
	response, err := g.post(ctx, inquiryRequest{
		MerchantID: g.merchantID,
		UserCode:   g.username,
		UserPass:   g.password,
		MbrID:      g.mbrID,
		OrgOrderID: orderID,
		SecureType: "Inquiry",
		Lang:       g.lang,
		TxnType:    "OrderInquiry",
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if driver.Pick(response, "ProcReturnCode") != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:            true,
		OrderID:          orderID,
		PaymentID:        driver.Pick(response, "TransId", "AuthCode"),
		TransactionTime:  driver.Pick(response, "TxnDateTime", "InsertDatetime"),
		MaskedCardNumber: driver.Pick(response, "CardMask"),
		Raw:              response,
	}

	// PayFor iade edilmiş tutarı ayrı bir alanda bildirir. Sıfırdan
	// büyükse işlem en azından kısmen iade edilmiş demektir.
	if refunded := driver.Pick(response, "RefundedAmount", "ReturnedAmount"); refunded != "" {
		if money, err := anadolupay.ParseDecimal(refunded, "TRY"); err == nil && !money.IsZero() {
			result.RefundedAmount = &money
		}
	}

	if amount := driver.Pick(response, "PurchAmount", "TxnAmount"); amount != "" {
		if money, err := anadolupay.ParseDecimal(amount, "TRY"); err == nil {
			result.Amount = &money
		}
	}

	// Durum tek bir alandan değil, iptal tarihi ve iade tutarının
	// varlığından türetilir.
	switch {
	case driver.Pick(response, "VoidDate") != "":
		result.Status = anadolupay.StatusCancelled
	case result.RefundedAmount != nil:
		result.Status = anadolupay.StatusRefunded
	default:
		result.Status = anadolupay.StatusPaid
	}

	return result, nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.post(ctx, reportRequest{
		MerchantID: g.merchantID,
		UserCode:   g.username,
		UserPass:   g.password,
		MbrID:      g.mbrID,
		SecureType: "Report",
		OrderID:    orderID,
		TxnType:    "TxnHistory",
		Lang:       g.lang,
	})
}

func (g *Gateway) currencyOf(amount *anadolupay.Money) (string, error) {
	code := "TRY"
	if amount != nil {
		code = amount.Currency()
	}

	return anadolupay.CurrencyNumeric(code)
}

func (g *Gateway) post(ctx context.Context, request any) (map[string]any, error) {
	document, err := bankxml.Encode(request, charset.UTF8, true)
	if err != nil {
		return nil, err
	}

	return g.transport.PostXML(ctx, "", document, nil)
}

func (g *Gateway) hash(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func (g *Gateway) language(lang string) string {
	if strings.EqualFold(lang, "EN") {
		return "EN"
	}

	if lang != "" {
		return "TR"
	}

	if strings.EqualFold(g.lang, "EN") {
		return "EN"
	}

	return "TR"
}

// requiresProvision, dönüşten sonra ayrı bir provizyon isteği gerekip
// gerekmediğini bildirir. PayFor'da SecureType imzaya dâhil olmadığı
// için model yalnızca sipariş bağlamından okunur. Verilmemişse güvenli
// varsayım klasik 3D Secure'dur.
func requiresProvision(data anadolupay.VerifyPaymentData) bool {
	if orderModel := driver.OrderPaymentModel(data); orderModel != "" {
		return orderModel == anadolupay.Model3DSecure
	}

	return true
}

// is3DSuccess, 3D doğrulamasının başarılı olup olmadığını bildirir.
// PayFor'da 1-4 arası değerler başarılı sayılır.
func is3DSuccess(payload map[string]any) bool {
	switch driver.Pick(payload, "3DStatus") {
	case "1", "2", "3", "4":
		return true
	default:
		return false
	}
}

// secureType, ödeme modelini bankanın SecureType değerine çevirir.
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

// transactionType, işlem tipini döndürür. Satış Auth, ön provizyon
// PreAuth.
func transactionType(data anadolupay.CreatePaymentData) string {
	if data.PreAuthorization {
		return "PreAuth"
	}

	return "Auth"
}

// installmentField, taksit alanını döndürür. PayFor tek çekimde "0"
// bekler.
func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return strconv.Itoa(data.Installments())
	}

	return "0"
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
		result.ErrorMessage = driver.Pick(response, "ErrMsg")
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
		result.ErrorMessage = driver.Pick(response, "ErrMsg")
	}

	return result
}
