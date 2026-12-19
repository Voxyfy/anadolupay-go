// Package posnetv1, Albaraka Türk PosNet V1 (JSON API) sürücüsünü
// sunar.
//
// PosNet'in JSON tabanlı yeni sürümüdür. Yapı Kredi'nin XML tabanlı
// PosNet'inden (bkz. gateway/posnet) farklı olarak paket
// (data1/data2/sign) mekanizması yoktur. Akış Garanti ve NestPay
// sürücülerinin akışına benzer.
//
// # Protokol
//
//   - Her istek MACParams alanında MAC hesabına giren alan adlarını iki
//     nokta ile ayırarak bildirir. Adlar iç içe bloklarda da aranır.
//   - MAC = base64(sha256(ilgili alan değerleri + secretKey)), ayraçsız.
//   - Tutarlar kuruş cinsinden tam sayıdır.
//   - Para birimi alfabetik kısaltmayla gönderilir (TRY -> TL).
//   - İşlem tipi hem gövdede hem de API yolunun son parçasında
//     kullanılır (.../Sale, .../Return).
//
// # Sipariş numarası
//
// Banka sabit uzunlukta sipariş numarası bekler. Ödemede 20, iade,
// iptal ve durum sorgusunda 24 karakter. Kısa numaralar soldan sıfırla
// doldurulur. 3D Secure ile alınan siparişler sorgulanırken numara
// TDS_ önekiyle gönderilir. Önek olmadan banka siparişi tanımaz.
package posnetv1

import (
	"context"
	"crypto/sha256"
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
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.Canceller     = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer = (*Gateway)(nil)
)

const (
	driverName = "albaraka"

	// successCode, bankanın onay kodudur.
	successCode = "00"

	// apiVersion, JSON API sürümüdür.
	apiVersion = "V100"

	// orderIDLength, ödeme isteklerindeki sipariş numarası uzunluğudur.
	orderIDLength = 20

	// orderIDTotalLength, iade, iptal ve durum sorgusundaki uzunluktur.
	orderIDTotalLength = 24

	// orderID3DPrefix, 3D Secure ile alınan siparişlerin önekidir.
	orderID3DPrefix = "TDS_"
)

// currencyCodes, PosNet V1'in beklediği alfabetik para birimi
// kısaltmalarıdır.
var currencyCodes = map[string]string{
	"TRY": "TL",
	"USD": "US",
	"EUR": "EU",
	"GBP": "GB",
	"JPY": "JP",
	"RUB": "RU",
}

// acceptedMdStatuses, provizyona geçilebilecek 3D doğrulama
// sonuçlarıdır.
//
// 2, 3 ve 4 tam doğrulama değildir (kart ya da banka 3D'ye kayıtlı
// değil) ama bankanın kabul ettiği sonuçlardır. Sorumluluk satıcıda
// kalır.
var acceptedMdStatuses = map[string]bool{"1": true, "2": true, "3": true, "4": true}

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, TerminalID, PosNetID ve SecretKey banka tarafından
	// verilir. Dördü de zorunludur.
	MerchantID string
	TerminalID string
	PosNetID   string
	SecretKey  string

	// PaymentAPIURL, JSON uçlarının kökü. İşlem tipi bu adresin sonuna
	// eklenir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// DisableHashVerification, dönüş MAC'inin doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Albaraka PosNet V1 geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantID   string
	terminalID   string
	posNetID     string
	secretKey    string
	gateway3DURL string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir PosNet V1 geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 5)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"TerminalID", config.TerminalID},
		{"PosNetID", config.PosNetID},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Albaraka PosNet V1 yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	return &Gateway{
		merchantID:   config.MerchantID,
		terminalID:   config.TerminalID,
		posNetID:     config.PosNetID,
		secretKey:    config.SecretKey,
		gateway3DURL: config.Gateway3DURL,
		verifyHash:   !config.DisableHashVerification,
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
			"Albaraka PosNet V1 3D modeli için Gateway3DURL tanımlanmalıdır",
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
	currency, err := currencyCode(data.Amount.Currency())
	if err != nil {
		return nil, err
	}

	orderID, err := formatOrderID(data.OrderID, orderIDLength, "")
	if err != nil {
		return nil, err
	}

	successURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return nil, err
	}

	transactionType := "Sale"
	if data.PreAuthorization {
		transactionType = "Auth"
	}

	language := "tr"
	if strings.EqualFold(data.Lang, "en") {
		language = "en"
	}

	fields := map[string]string{
		"MerchantNo":        g.merchantID,
		"TerminalNo":        g.terminalID,
		"PosnetID":          g.posNetID,
		"TransactionType":   transactionType,
		"OrderId":           orderID,
		"Amount":            data.Amount.MinorUnitsString(),
		"CurrencyCode":      currency,
		"MerchantReturnURL": successURL,
		"InstallmentCount":  formatInstallment(data.Installments()),
		"Language":          language,
		"TxnState":          "INITIAL",
		"OpenNewWindow":     "0",
	}

	if data.Model == anadolupay.Model3DHost {
		// UseOOS=1 kart bilgileri bankanın ortak ödeme sayfasında
		// toplanır.
		fields["UseOOS"] = "1"
		fields["MacParams"] = "MerchantNo:TerminalNo:Amount"
	} else {
		card, err := driver.RequireCard(driverName, data)
		if err != nil {
			return nil, err
		}

		fields["CardNo"] = card.Number
		// Bankanın dokümanı MacParams içinde "ExpireDate" derken istekte
		// alanın adı "ExpiredDate"tir.
		fields["ExpiredDate"] = card.Expiry("ym")
		fields["Cvv"] = card.CVV
		fields["CardHolderName"] = card.HolderName
		fields["UseOOS"] = "0"
		fields["MacParams"] = "MerchantNo:TerminalNo:CardNo:Cvc2:ExpireDate:Amount"
	}

	// Form MAC'i MacParams'ta bildirilen adlarla değil, bankanın
	// beklediği sabit sırayla hesaplanır. Alan adları (Cvc2/ExpireDate)
	// istek alan adlarıyla (Cvv/ExpiredDate) örtüşmüyor.
	fields["Mac"] = g.hash(strings.Join([]string{
		fields["MerchantNo"],
		fields["TerminalNo"],
		fields["CardNo"],
		fields["Cvv"],
		fields["ExpiredDate"],
		fields["Amount"],
		g.secretKey,
	}, ""))

	return fields, nil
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
			"reason":  "mac_mismatch",
			"orderId": driver.Pick(data.Payload, "OrderId"),
		})
	}

	if !acceptedMdStatuses[driver.Pick(data.Payload, "MdStatus")] {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: driver.Pick(data.Payload, "OrderId"),
			Status:    anadolupay.VerificationFailed,
			Raw:       data.Payload,
		}, nil
	}

	provision, err := g.provision(ctx, data)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	settled := responseCode(provision) == successCode

	status := anadolupay.VerificationFailed
	if settled {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "ReferenceCode", "AuthCode")
	if paymentID == "" {
		paymentID = driver.Pick(data.Payload, "OrderId")
	}

	return anadolupay.VerificationResponse{
		Success:   settled,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// provision, 3D doğrulamasından sonra satışı tamamlar.
func (g *Gateway) provision(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (map[string]any, error) {
	payload := data.Payload

	installmentRaw := driver.Pick(payload, "InstallmentCount")
	currency := driver.Pick(payload, "CurrencyCode")
	amountRaw := driver.Pick(payload, "Amount")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return nil, err
	} else if ok {
		expectedAmount := orderMoney.MinorUnitsString()
		if err := driver.AssertOrderFieldMatches(driverName, "Amount", expectedAmount, amountRaw); err != nil {
			return nil, err
		}

		amountRaw = expectedAmount
	}

	if orderCurrency := data.OrderString("currency"); orderCurrency != "" {
		expectedCurrency, err := currencyCode(orderCurrency)
		if err != nil {
			return nil, err
		}

		if err := driver.AssertOrderFieldMatches(driverName, "CurrencyCode", expectedCurrency, currency); err != nil {
			return nil, err
		}

		currency = expectedCurrency
	}

	if currency == "" {
		currency = "TL"
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		expectedInstallment := formatInstallment(orderInstallment)
		if err := driver.AssertOrderFieldMatches(driverName, "InstallmentCount", expectedInstallment, installmentRaw); err != nil {
			return nil, err
		}

		installmentRaw = expectedInstallment
	}

	installment, _ := strconv.Atoi(installmentRaw)
	amount, _ := strconv.ParseInt(amountRaw, 10, 64)
	mdStatus, _ := strconv.Atoi(driver.Pick(payload, "MdStatus"))

	secure := map[string]any{
		"SecureTransactionId": driver.Pick(payload, "SecureTransactionId"),
		"CavvData":            driver.Pick(payload, "CAVV"),
		"Eci":                 driver.Pick(payload, "ECI"),
		"MdStatus":            mdStatus,
		"MD":                  driver.Pick(payload, "MD"),
	}

	request := map[string]any{
		"ApiType":               "JSON",
		"ApiVersion":            apiVersion,
		"MerchantNo":            g.merchantID,
		"TerminalNo":            g.terminalID,
		"PaymentInstrumentType": "CARD",
		"IsEncrypted":           "N",
		"IsTDSecureMerchant":    "Y",
		"IsMailOrder":           "N",
		"ThreeDSecureData":      secure,
		"MACParams":             "MerchantNo:TerminalNo:SecureTransactionId:CavvData:Eci:MdStatus",
		"Amount":                amount,
		"CurrencyCode":          currency,
		"PointAmount":           0,
		"OrderId":               driver.Pick(payload, "OrderId"),
		"InstallmentCount":      formatInstallment(installment),
		"InstallmentType":       installmentType(installment),
	}

	request["MAC"] = g.macFromParams(request, request["MACParams"].(string))

	operation := "Sale"
	if driver.Pick(payload, "TransactionType") == "Auth" {
		operation = "Auth"
	}

	return g.postJSON(ctx, operation, request)
}

// checkCallbackHash, dönüş MAC'ini doğrular.
//
// MAC'e giren alan adları bankanın kendi bildirdiği MacParams alanından
// okunur. Sabit bir liste kullanmak modele göre değişen alan kümesinde
// tutmaz.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "Mac")
	parameters := driver.Pick(payload, "MacParams")

	if incoming == "" || parameters == "" {
		return false
	}

	// Zorunlu alan kümesi Albaraka PosNet v1 banka dönüş şemasına dayanır.
	// Gerçek MacParams OrderId içermez ve bu sürücü her zaman provizyona gider.
	fields, ok := driver.ParseSignedFields(
		parameters,
		":",
		[][]string{{"mdstatus"}},
		[]string{"mac", "macparams"},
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
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := currencyCode(data.Amount.Currency())
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	orderID, err := formatOrderID(data.OrderID, orderIDLength, "")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	installment := data.Installments()

	request := map[string]any{
		"ApiType":    "JSON",
		"ApiVersion": apiVersion,
		"MACParams":  "MerchantNo:TerminalNo:CardNo:Cvc2:ExpireDate:Amount",
		"MerchantNo": g.merchantID,
		"TerminalNo": g.terminalID,
		"CardInformationData": map[string]any{
			"CardNo":         card.Number,
			"ExpireDate":     card.Expiry("ym"),
			"Cvc2":           card.CVV,
			"CardHolderName": card.HolderName,
		},
		"IsMailOrder":           "N",
		"PaymentInstrumentType": "CARD",
		"Amount":                data.Amount.MinorUnits(),
		"CurrencyCode":          currency,
		"OrderId":               orderID,
		"InstallmentCount":      formatInstallment(installment),
		"InstallmentType":       installmentType(installment),
	}

	request["MAC"] = g.macFromParams(request, request["MACParams"].(string))

	response, err := g.postJSON(ctx, "Sale", request)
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
	request, err := g.reversalRequest(data)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.postJSON(ctx, "Return", request)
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
	request, err := g.reversalRequest(data)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.postJSON(ctx, "Reverse", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// reversalRequest, iade ve iptalin ortak gövdesini kurar.
//
// Banka işlemi ya kendi referans kodundan ya sipariş numarasından
// bulur. Referans kodu varsa o kullanılır. Yoksa sipariş numarası
// ödeme modeline göre biçimlendirilir.
func (g *Gateway) reversalRequest(data anadolupay.RefundPaymentData) (map[string]any, error) {
	model := data.MetaString("payment_model")
	if model == "" {
		model = string(anadolupay.Model3DSecure)
	}

	request := map[string]any{
		"ApiType":         "JSON",
		"ApiVersion":      apiVersion,
		"MerchantNo":      g.merchantID,
		"TerminalNo":      g.terminalID,
		"MACParams":       "MerchantNo:TerminalNo:ReferenceCode:OrderId",
		"ReferenceCode":   nil,
		"OrderId":         nil,
		"TransactionType": "Sale",
	}

	reference := data.MetaString("ref_ret_num")
	if reference == "" {
		reference = data.MetaString("reference_code")
	}

	if reference != "" {
		request["ReferenceCode"] = reference
	} else {
		orderID, err := g.reversalOrderID(data.PaymentID, model)
		if err != nil {
			return nil, err
		}

		request["OrderId"] = orderID
	}

	// Kısmi iade yalnızca 3D'siz işlemlerde tutar taşır. 3D akışında
	// banka tutarı kendi kaydından okur.
	if model == string(anadolupay.ModelNonSecure) && data.Amount != nil {
		currency, err := currencyCode(data.Amount.Currency())
		if err != nil {
			return nil, err
		}

		request["Amount"] = data.Amount.MinorUnits()
		request["CurrencyCode"] = currency
	}

	request["MAC"] = g.macFromParams(request, request["MACParams"].(string))

	return request, nil
}

// Capture, ön provizyonu tahsile dönüştürür.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	amount := anadolupay.FromMinorUnits(0, "TRY")
	if data.Amount != nil {
		amount = *data.Amount
	}

	currency, err := currencyCode(amount.Currency())
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request := map[string]any{
		"ApiType":       "JSON",
		"ApiVersion":    apiVersion,
		"MerchantNo":    g.merchantID,
		"TerminalNo":    g.terminalID,
		"MACParams":     "MerchantNo:TerminalNo:ReferenceCode:OrderId",
		"ReferenceCode": nil,
		"OrderId":       nil,
		"Amount":        amount.MinorUnits(),
		"CurrencyCode":  currency,
	}

	reference := data.MetaString("ref_ret_num")
	if reference == "" {
		reference = data.MetaString("reference_code")
	}

	if reference != "" {
		request["ReferenceCode"] = reference
	} else {
		orderID, err := formatOrderID(data.OrderID, orderIDLength, "")
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		request["OrderId"] = orderID
	}

	request["MAC"] = g.macFromParams(request, request["MACParams"].(string))

	response, err := g.postJSON(ctx, "Capture", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, siparişin güncel durumunu sorgular.
//
// options["payment_model"] verilmezse sipariş 3D Secure ile alınmış
// sayılır ve numara TDS_ önekiyle sorgulanır.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	model := anadolupay.MapString(options, "payment_model")
	if model == "" {
		model = string(anadolupay.Model3DSecure)
	}

	formatted, err := g.reversalOrderID(orderID, model)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	request := map[string]any{
		"ApiType":     "JSON",
		"ApiVersion":  apiVersion,
		"MerchantNo":  g.merchantID,
		"TerminalNo":  g.terminalID,
		"MACParams":   "MerchantNo:TerminalNo",
		"IsEncrypted": "N",
		"OrderId":     formatted,
	}

	request["MAC"] = g.macFromParams(request, request["MACParams"].(string))

	response, err := g.postJSON(ctx, "TransactionInquiry", request)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if responseCode(response) != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	transaction := lastTransaction(response["TransactionData"])

	// Siparişin son durumunu belirleyen, son işlemin tipidir. İade
	// edilmiş bir siparişin satış kaydı hâlâ yerinde durur.
	var status anadolupay.OrderStatus

	switch strings.ToLower(driver.Pick(transaction, "TransactionType")) {
	case "reverse", "void":
		status = anadolupay.StatusCancelled
	case "return":
		status = anadolupay.StatusRefunded
	case "auth":
		status = anadolupay.StatusPreAuthorized
	default:
		status = anadolupay.StatusPaid
	}

	result := anadolupay.StatusResponse{
		Found:           true,
		Status:          status,
		OrderID:         orderID,
		PaymentID:       driver.Pick(transaction, "ReferenceCode", "AuthCode"),
		TransactionTime: driver.Pick(transaction, "TransactionDate"),
		Raw:             response,
	}

	if minor, err := strconv.ParseInt(driver.Pick(transaction, "Amount"), 10, 64); err == nil {
		amount := anadolupay.FromMinorUnits(minor, "TRY")
		result.Amount = &amount
	}

	return result, nil
}

// lastTransaction, işlem kaydını döndürür.
//
// Banka tek işlemde nesne, birden çok işlemde dizi döndürüyor. Siparişin
// güncel durumunu belirleyen son kayıttır.
func lastTransaction(value any) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		return typed

	case []any:
		for index := len(typed) - 1; index >= 0; index-- {
			if record, ok := typed[index].(map[string]any); ok {
				return record
			}
		}
	}

	return map[string]any{}
}

// macFromParams, MACParams'ta bildirilen alanlardan MAC üretir.
func (g *Gateway) macFromParams(request map[string]any, parameters string) string {
	var values strings.Builder

	for _, field := range strings.Split(parameters, ":") {
		if field == "" {
			continue
		}

		values.WriteString(findNested(request, field))
	}

	return g.hash(values.String() + g.secretKey)
}

// findNested, iç içe istek gövdesinde bir alanı arar.
//
// Alan adları MACParams'ta düz bir listeyle bildiriliyor ama kimi
// alanlar (CavvData, Cvc2) iç bloklarda duruyor. Adı nerede geçiyorsa
// oradan okunur.
func findNested(request map[string]any, key string) string {
	if value, ok := request[key]; ok {
		if text := anadolupay.StringValue(value); text != "" {
			return text
		}
	}

	for _, value := range request {
		nested, ok := value.(map[string]any)
		if !ok {
			continue
		}

		if found := findNested(nested, key); found != "" {
			return found
		}
	}

	return ""
}

func (g *Gateway) hash(value string) string {
	sum := sha256.Sum256([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// postJSON, işlem tipini adresin son parçası olarak ekleyip gönderir.
func (g *Gateway) postJSON(
	ctx context.Context,
	operation string,
	request map[string]any,
) (map[string]any, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Albaraka PosNet V1 isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName, "operation": operation},
		)
	}

	return g.transport.PostJSON(ctx, "/"+operation, encoded, nil)
}

// reversalOrderID, iade, iptal ve durum sorgusundaki sipariş numarasını
// biçimlendirir.
func (g *Gateway) reversalOrderID(orderID, model string) (string, error) {
	prefix := ""
	if model == string(anadolupay.Model3DSecure) {
		prefix = orderID3DPrefix
	}

	return formatOrderID(orderID, orderIDTotalLength, prefix)
}

// formatOrderID, sipariş numarasını sabit uzunluğa getirir.
func formatOrderID(orderID string, length int, prefix string) (string, error) {
	limit := length - len(prefix)

	if len(orderID) > limit {
		return "", anadolupay.PaymentFailedError(
			"Albaraka PosNet V1 sipariş numarası en fazla "+strconv.Itoa(limit)+
				" karakter olabilir; "+orderID+" "+strconv.Itoa(len(orderID))+" karakter",
			map[string]any{"driver": driverName, "orderId": orderID, "limit": limit},
		)
	}

	return prefix + strings.Repeat("0", limit-len(orderID)) + orderID, nil
}

// formatInstallment, taksit adedini bankanın kodlamasına çevirir. Tek
// çekim "0" ile bildirilir.
func formatInstallment(installment int) string {
	if installment > 1 {
		return strconv.Itoa(installment)
	}

	return "0"
}

func installmentType(installment int) string {
	if installment > 1 {
		return "Y"
	}

	return "N"
}

// currencyCode, para birimini bankanın alfabetik kısaltmasına çevirir.
func currencyCode(currency string) (string, error) {
	code, ok := currencyCodes[strings.ToUpper(strings.TrimSpace(currency))]
	if !ok {
		supported := make([]string, 0, len(currencyCodes))
		for name := range currencyCodes {
			supported = append(supported, name)
		}

		return "", anadolupay.PaymentFailedError(
			"Albaraka PosNet V1 "+currency+" para birimini desteklemiyor",
			map[string]any{"driver": driverName, "supported": supported},
		)
	}

	return code, nil
}

// responseCode, yanıt kodunu okur. Kod her zaman ServiceResponseData
// bloğunun içindedir.
func responseCode(response map[string]any) string {
	block, _ := response["ServiceResponseData"].(map[string]any)

	return driver.Pick(block, "ResponseCode")
}

func responseDescription(response map[string]any) string {
	block, _ := response["ServiceResponseData"].(map[string]any)

	return driver.Pick(block, "ResponseDescription")
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	settled := responseCode(response) == successCode

	paymentID := driver.Pick(response, "ReferenceCode", "AuthCode")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   settled,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !settled {
		result.ErrorMessage = responseDescription(response)
		result.ErrorCode = responseCode(response)
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	settled := responseCode(response) == successCode

	result := anadolupay.RefundResponse{Success: settled, Raw: response}

	if settled {
		result.RefundID = driver.Pick(response, "ReferenceCode", "AuthCode")
	} else {
		result.ErrorMessage = responseDescription(response)
	}

	return result
}
