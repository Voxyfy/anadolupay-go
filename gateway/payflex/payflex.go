// Package payflex, VakıfBank PayFlex V4 (MPI VPOS) sanal POS sürücüsünü
// sunar.
//
// VakıfBank, Ziraat Bankası ve İş Bankası'nın PayFlex kurulumları aynı
// protokolü kullanır. Banka adı yapılandırmada verilir.
//
// # Akış diğer bankalardan iki noktada ayrılır
//
// Birincisi, kart bilgisi önce MPI'ya gönderilir. Banka kartın 3D
// programına dâhil olup olmadığını ve doğrudan kartı çıkaran bankanın
// ACS adresini döner. Yani 3D formu PayFlex'e değil, kartı çıkaran
// bankaya POST edilir.
//
// İkincisi, provizyon isteği işlemi MpiTransactionId üzerinden bulur,
// kart bilgisi zorunlu değildir. Kart yine de gönderilebilir ama bazı
// kurulumlar bunu 1127 ile reddediyor.
//
// # Taşıma
//
// Provizyon ve sorgu istekleri XML'in prmstr form alanı içinde gider.
// MPI kayıt isteği ise düz form alanları bekler. XML gönderildiğinde
// alanları hiç okumaz ve yanıltıcı bir "2030 Invalid expire date"
// döndürür.
//
// İmza kullanılmaz. Kimlik doğrulama üye işyeri numarası ve şifresiyle
// yapılır. Başarı ölçütü ResultCode alanının "0000" olmasıdır.
package payflex

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"regexp"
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
	_ anadolupay.Gateway        = (*Gateway)(nil)
	_ anadolupay.Canceller      = (*Gateway)(nil)
	_ anadolupay.StatusQuerier  = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer  = (*Gateway)(nil)
	_ anadolupay.RecurringPayer = (*Gateway)(nil)
)

const (
	// successCode, PayFlex'in başarılı işlem kodudur.
	successCode = "0000"

	// randomLength, MPI kayıt isteğinin tekil kimliğinin uzunluğudur.
	randomLength = 24
)

// recurringFrequencies, PayFlex'in tekrar frekansı kodlarıdır. Haftalık
// tekrar desteklenmez.
var recurringFrequencies = map[anadolupay.RecurringFrequency]string{
	anadolupay.FrequencyDay:   "Day",
	anadolupay.FrequencyMonth: "Month",
	anadolupay.FrequencyYear:  "Year",
}

// cardBrands, kart markası kodlarıdır.
var cardBrands = map[string]string{
	"visa":       "100",
	"mastercard": "200",
	"troy":       "300",
	"amex":       "400",
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// Bank, günlüklerde ve hata bağlamlarında görünen banka adıdır
	// (örn. "vakifbank"). Verilmezse "payflex".
	Bank string

	// MerchantID, Password ve TerminalNo üye işyeri bilgileridir. Üçü de
	// zorunludur.
	MerchantID string
	Password   string
	TerminalNo string

	// PaymentAPIURL, provizyon uçlarının adresidir. Zorunlu.
	PaymentAPIURL string

	// EnrollmentURL, MPI kayıt sorgusunun adresidir. 3D modelleri için
	// zorunlu.
	EnrollmentURL string

	// QueryAPIURL, durum sorgusunun adresidir. PayFlex sorguyu ayrı bir
	// uçtan yürütür.
	QueryAPIURL string

	// MerchantType, alt bayi senaryosunda gönderilir. Sıfır bırakılırsa
	// alan hiç gönderilmez. Banka yalnızca 1 (ana bayi) ve 2 (alt bayi)
	// tanır.
	MerchantType int

	// SubMerchantID, MerchantType verildiğinde birlikte gönderilir.
	SubMerchantID string

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, PayFlex sanal POS geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	bank          string
	merchantID    string
	password      string
	terminalNo    string
	merchantType  int
	subMerchantID string

	payment    *transport.Client
	enrollment *transport.Client
	query      *transport.Client
}

// New, yapılandırmadan bir PayFlex geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"Password", config.Password},
		{"TerminalNo", config.TerminalNo},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"PayFlex yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"missing": missing},
		)
	}

	bank := config.Bank
	if bank == "" {
		bank = "payflex"
	}

	newClient := func(baseURL string) *transport.Client {
		return &transport.Client{
			Driver:     bank,
			BaseURL:    baseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   charset.UTF8,
		}
	}

	return &Gateway{
		bank:          bank,
		merchantID:    config.MerchantID,
		password:      config.Password,
		terminalNo:    config.TerminalNo,
		merchantType:  config.MerchantType,
		subMerchantID: config.SubMerchantID,
		payment:       newClient(config.PaymentAPIURL),
		enrollment:    newClient(config.EnrollmentURL),
		query:         newClient(config.QueryAPIURL),
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde MPI kayıt sorgusu yapılır ve dönen form kartı çıkaran
// bankanın ACS adresine POST edilir.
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

	if g.enrollment.BaseURL == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"PayFlex 3D modeli için EnrollmentURL tanımlanmalıdır",
			map[string]any{"bank": g.bank, "orderId": normalized.OrderID},
		)
	}

	action, inputs, raw, err := g.enroll(ctx, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: action,
		FormFields: inputs,
		Raw:        raw,
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// enroll, MPI kayıt sorgusunu yapar ve 3D formunu üretir.
func (g *Gateway) enroll(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (string, map[string]string, map[string]any, error) {
	card, err := driver.RequireCard(g.bank, data)
	if err != nil {
		return "", nil, nil, err
	}

	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return "", nil, nil, err
	}

	successURL, err := driver.RequireURL(g.bank, data.SuccessURL, "SuccessURL")
	if err != nil {
		return "", nil, nil, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	requestID, err := driver.RandomHex(g.bank, randomLength)
	if err != nil {
		return "", nil, nil, err
	}

	fields := map[string]string{
		"MerchantId":                g.merchantID,
		"MerchantPassword":          g.password,
		"PurchaseAmount":            data.Amount.DecimalString(),
		"VerifyEnrollmentRequestId": requestID,
		"Currency":                  currency,
		"SuccessUrl":                successURL,
		"FailureUrl":                failURL,
		"Pan":                       card.Number,
		"ExpiryDate":                card.Expiry("ym"),
		"BrandName":                 cardBrands[strings.ToLower(card.Type)],
		"IsRecurring":               "false",
	}

	if data.Installments() > 1 {
		fields["InstallmentCount"] = strconv.Itoa(data.Installments())
	}

	// Alt bayi senaryosu. Tanımlı değilse alan hiç gönderilmez.
	if g.merchantType != 0 {
		fields["MerchantType"] = strconv.Itoa(g.merchantType)

		if g.subMerchantID != "" {
			fields["SubMerchantId"] = g.subMerchantID
		}
	}

	if err := g.applyRecurring(data, fields); err != nil {
		return "", nil, nil, err
	}

	response, err := g.enrollment.PostFormXML(ctx, "", fields)
	if err != nil {
		return "", nil, nil, err
	}

	message, _ := response["Message"].(map[string]any)

	veres, ok := message["VERes"].(map[string]any)
	if !ok {
		return "", nil, nil, anadolupay.PaymentFailedError(
			"PayFlex MPI kayıt sorgusu beklenen yanıtı döndürmedi",
			map[string]any{"bank": g.bank, "orderId": data.OrderID},
		)
	}

	status := driver.Pick(veres, "Status")
	if status == "" {
		status = "E"
	}

	if status != "Y" {
		return "", nil, nil, anadolupay.PaymentFailedError(
			enrollmentMessage(status, response),
			map[string]any{
				"bank":      g.bank,
				"orderId":   data.OrderID,
				"status":    status,
				"errorCode": driver.Pick(response, "MessageErrorCode"),
			},
		)
	}

	paReq := driver.Pick(veres, "PaReq")

	// Bazı kurulumlarda PaReq klasik bir 3DS bloğu değil, kendi kendini
	// gönderen bir HTML sayfasının base64'üdür. O durumda doğrulama
	// sayfası ACSUrl'de değil, sayfanın içindeki form hedefindedir.
	// ACSUrl'e POST edildiğinde banka 400 döner.
	if action, inputs := embeddedForm(paReq); action != "" {
		return action, inputs, response, nil
	}

	return driver.Pick(veres, "ACSUrl"), map[string]string{
		"PaReq":   paReq,
		"TermUrl": driver.Pick(veres, "TermUrl"),
		"MD":      driver.Pick(veres, "MD"),
	}, response, nil
}

// enrollmentMessage, kayıt sorgusunun başarısız durumunu açıklar.
func enrollmentMessage(status string, response map[string]any) string {
	switch status {
	case "N":
		return "Kart 3-D Secure programına dâhil değil"
	case "U":
		return "İşlem şu anda gerçekleştirilemiyor"
	}

	if message := driver.Pick(response, "ErrorMessage"); message != "" {
		return message
	}

	return "PayFlex MPI kayıt sorgusu başarısız"
}

var (
	formActionPattern = regexp.MustCompile(`(?i)<form[^>]*\baction=["']([^"']+)["']`)
	formInputPattern  = regexp.MustCompile(`(?i)<input[^>]*\bname=["']([^"']+)["'][^>]*\bvalue=["']([^"']*)["']`)
)

// embeddedForm, PaReq bir HTML yönlendirme sayfası ise içindeki formu
// çıkarır. Değilse boş adres döner.
func embeddedForm(paReq string) (string, map[string]string) {
	decoded, err := base64.StdEncoding.DecodeString(paReq)
	if err != nil {
		return "", nil
	}

	html := string(decoded)

	if !strings.Contains(strings.ToLower(html), "<form") {
		return "", nil
	}

	action := formActionPattern.FindStringSubmatch(html)
	if action == nil {
		return "", nil
	}

	inputs := map[string]string{}

	for _, match := range formInputPattern.FindAllStringSubmatch(html, -1) {
		inputs[decodeEntities(match[1])] = decodeEntities(match[2])
	}

	if len(inputs) == 0 {
		return "", nil
	}

	return decodeEntities(action[1]), inputs
}

var entityReplacer = strings.NewReplacer(
	"&amp;", "&",
	"&lt;", "<",
	"&gt;", ">",
	"&quot;", `"`,
	"&#39;", "'",
	"&#039;", "'",
)

func decodeEntities(value string) string {
	return entityReplacer.Replace(value)
}

// Verify, ACS dönüşünü doğrular ve provizyonu tamamlar.
//
// Provizyon isteği sipariş bağlamına ihtiyaç duyar. Banka işlemi
// MpiTransactionId ile bulur ama sipariş numarası ve tutar dönüşte
// gelmez.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(g.bank, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	// PayFlex dönüşü imza taşımaz. Doğrulama MPI'nın bildirdiği Status
	// alanına dayanır. "Y" tam doğrulama, diğerleri başarısızdır.
	if driver.Pick(data.Payload, "Status") != "Y" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	orderID := data.OrderString("id")
	if orderID == "" {
		orderID = orderIDOf(data.Payload)
	}

	if orderID == "" {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"PayFlex provizyonu için sipariş bağlamı (Order[\"id\"]) zorunludur",
			map[string]any{"bank": g.bank},
		)
	}

	clientIP := data.OrderString("ip")
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}

	request := provisionRequest{
		MerchantID:              g.merchantID,
		Password:                g.password,
		TerminalNo:              g.terminalNo,
		TransactionType:         "Sale",
		TransactionID:           orderID,
		ECI:                     driver.Pick(data.Payload, "Eci"),
		CAVV:                    driver.Pick(data.Payload, "Cavv"),
		MpiTransactionID:        driver.Pick(data.Payload, "VerifyEnrollmentRequestId"),
		OrderID:                 orderID,
		ClientIP:                clientIP,
		TransactionDeviceSource: "0",
	}

	// Tutar da MPI kaydından gelir. Yalnızca çağıran verdiyse iletilir.
	if amount := data.OrderString("amount"); amount != "" {
		currencyName := data.OrderString("currency")
		if currencyName == "" {
			currencyName = "TRY"
		}

		money, err := anadolupay.ParseDecimal(amount, currencyName)
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		currency, err := money.NumericCurrency()
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		request.CurrencyAmount = money.DecimalString()
		request.CurrencyCode = currency
	}

	// Kart zorunlu değildir. Banka işlemi MpiTransactionId üzerinden
	// bulur ve bazı kurulumlar kart gönderilmesini 1127 ile reddeder.
	if card, err := cardFromOrder(data); err != nil {
		return anadolupay.VerificationResponse{}, err
	} else if card != nil {
		request.CardHoldersName = card.HolderName
		request.CVV = card.CVV
		request.Pan = card.Number
		request.Expiry = card.Expiry("Ym")
	}

	if installment, err := strconv.Atoi(data.OrderString("installment")); err == nil && installment > 1 {
		request.NumberOfInstallments = strconv.Itoa(installment)
	}

	provision, err := g.postXML(ctx, g.payment, request)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := resultCode(provision) == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "TransactionId")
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

// cardFromOrder, sipariş bağlamındaki kartı okur. Verilmemişse nil.
func cardFromOrder(data anadolupay.VerifyPaymentData) (*anadolupay.CardData, error) {
	value, ok := data.Order["card"]
	if !ok || value == nil {
		return nil, nil
	}

	if card, ok := value.(*anadolupay.CardData); ok {
		return card, nil
	}

	if card, ok := value.(anadolupay.CardData); ok {
		return &card, nil
	}

	record, ok := value.(map[string]any)
	if !ok {
		return nil, nil
	}

	return anadolupay.CardFromMap(record)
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

	transactionType := "Sale"
	if data.PreAuthorization {
		transactionType = "Auth"
	}

	response, err := g.postXML(ctx, g.payment, saleRequest{
		MerchantID:              g.merchantID,
		Password:                g.password,
		TerminalNo:              g.terminalNo,
		TransactionType:         transactionType,
		OrderID:                 data.OrderID,
		CurrencyAmount:          data.Amount.DecimalString(),
		CurrencyCode:            currency,
		ClientIP:                data.ClientIP(),
		TransactionDeviceSource: "0",
		Pan:                     card.Number,
		Expiry:                  card.Expiry("Ym"),
		CVV:                     card.CVV,
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, iade yapar.
//
// PayFlex iadeyi orijinal işlemin TransactionId değeriyle eşler. Bu
// değer metadata["transaction_id"] ile verilir. Verilmezse ödeme
// numarasına düşülür. Sipariş numarası ile işlem numarası aynı olan
// kurulumlarda bu çalışır.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := reversalRequest{
		MerchantID:             g.merchantID,
		Password:               g.password,
		TransactionType:        "Refund",
		ReferenceTransactionID: referenceTransactionID(data),
		ClientIP:               metaIP(data),
	}

	if data.Amount != nil {
		request.CurrencyAmount = data.Amount.DecimalString()
	}

	response, err := g.postXML(ctx, g.payment, request)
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
	response, err := g.postXML(ctx, g.payment, reversalRequest{
		MerchantID:             g.merchantID,
		Password:               g.password,
		TransactionType:        "Cancel",
		ReferenceTransactionID: referenceTransactionID(data),
		ClientIP:               metaIP(data),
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
	reference := data.MetaString("transaction_id")
	if reference == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"PayFlex provizyon kapama için metadata[\"transaction_id\"] zorunludur",
			map[string]any{"bank": g.bank, "orderId": data.OrderID},
		)
	}

	currencyName := "TRY"
	if data.Amount != nil {
		currencyName = data.Amount.Currency()
	}

	currency, err := anadolupay.CurrencyNumeric(currencyName)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := "0.00"
	if data.Amount != nil {
		amount = data.Amount.DecimalString()
	}

	response, err := g.postXML(ctx, g.payment, captureRequest{
		MerchantID:             g.merchantID,
		Password:               g.password,
		TerminalNo:             g.terminalNo,
		TransactionType:        "Capture",
		ReferenceTransactionID: reference,
		CurrencyAmount:         amount,
		CurrencyCode:           currency,
		ClientIP:               data.ClientIP(),
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular. PayFlex sorguyu ayrı bir uçtan
// yürütür.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	if g.query.BaseURL == "" {
		return anadolupay.StatusResponse{}, anadolupay.PaymentFailedError(
			"PayFlex durum sorgusu için QueryAPIURL tanımlanmalıdır",
			map[string]any{"bank": g.bank},
		)
	}

	response, err := g.postXML(ctx, g.query, searchRequest{
		MerchantCriteria: merchantCriteria{
			HostMerchantID:   g.merchantID,
			MerchantPassword: g.password,
		},
		TransactionCriteria: transactionCriteria{
			TransactionID: driver.Pick(options, "transaction_id"),
			OrderID:       orderID,
		},
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	outer, _ := response["TransactionSearchResultInfo"].(map[string]any)

	record, ok := outer["TransactionSearchResultInfo"].(map[string]any)
	if !ok {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	amount := driver.Pick(record, "CurrencyAmount", "Amount")

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           searchStatus(record, amount),
		OrderID:          orderID,
		PaymentID:        driver.Pick(record, "TransactionId"),
		TransactionTime:  driver.Pick(record, "HostDate", "TransactionDate"),
		MaskedCardNumber: driver.Pick(record, "PanMasked", "CardNumber", "Pan"),
		Raw:              response,
	}

	if amount != "" {
		if money, err := anadolupay.ParseDecimal(amount, "TRY"); err == nil {
			result.Amount = &money
		}
	}

	return result, nil
}

// searchStatus, sorgu yanıtındaki durumu türetir.
//
// Servis tek bir durum alanı döndürmez. Durum IsCanceled, IsRefunded
// gibi bayrakların birleşiminden okunur. Kısmî iade edilmiş bir işlem
// hâlâ tahsil edilmiş sayılır. Yalnızca tamamı iade edildiğinde iade
// olur.
func searchStatus(record map[string]any, amount string) anadolupay.OrderStatus {
	if flag(record, "IsCanceled") || flag(record, "IsReversed") {
		return anadolupay.StatusCancelled
	}

	if refunded := driver.Pick(record, "TotalRefundAmount"); flag(record, "IsRefunded") && refunded != "" && amount != "" {
		refundedMoney, refundErr := anadolupay.ParseDecimal(refunded, "TRY")
		total, totalErr := anadolupay.ParseDecimal(amount, "TRY")

		if refundErr == nil && totalErr == nil && refundedMoney.MinorUnits() >= total.MinorUnits() {
			return anadolupay.StatusRefunded
		}
	}

	if driver.Pick(record, "ResultCode") != successCode {
		return anadolupay.StatusFailed
	}

	// Kapatılmamış ön provizyon henüz tahsil edilmemiştir.
	if driver.Pick(record, "TransactionType") == "Auth" && !flag(record, "IsCaptured") {
		return anadolupay.StatusPreAuthorized
	}

	return anadolupay.StatusPaid
}

// flag, bankanın mantıksal alanlarını okur. Servis aynı alanı "true",
// "1" ya da "on" olarak döndürebiliyor.
func flag(record map[string]any, key string) bool {
	switch strings.ToLower(driver.Pick(record, key)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// SupportedRecurringFrequencies, PayFlex'in desteklediği tekrar
// frekanslarını döndürür. Haftalık tekrar desteklenmez.
func (g *Gateway) SupportedRecurringFrequencies() []anadolupay.RecurringFrequency {
	frequencies := make([]anadolupay.RecurringFrequency, 0, len(recurringFrequencies))

	for _, frequency := range anadolupay.RecurringFrequencies() {
		if _, ok := recurringFrequencies[frequency]; ok {
			frequencies = append(frequencies, frequency)
		}
	}

	return frequencies
}

// applyRecurring, tekrarlayan ödeme alanlarını kayıt isteğine ekler.
//
// PayFlex plan bitiş tarihini zorunlu tutar. Onsuz istek reddedilir.
func (g *Gateway) applyRecurring(data anadolupay.CreatePaymentData, fields map[string]string) error {
	value, ok := data.Metadata["recurring"]
	if !ok {
		return nil
	}

	plan, ok := value.(anadolupay.RecurringPlan)
	if !ok {
		pointer, ok := value.(*anadolupay.RecurringPlan)
		if !ok || pointer == nil {
			return anadolupay.PaymentFailedError(
				"metadata[\"recurring\"] bir anadolupay.RecurringPlan olmalıdır",
				map[string]any{"bank": g.bank},
			)
		}

		plan = *pointer
	}

	if err := plan.Validate(); err != nil {
		return err
	}

	if plan.EndDate == nil {
		return anadolupay.PaymentFailedError(
			"PayFlex tekrarlayan ödemede plan bitiş tarihi (EndDate) zorunludur",
			map[string]any{"bank": g.bank},
		)
	}

	cycle, err := plan.FrequencyCode(recurringFrequencies)
	if err != nil {
		return err
	}

	fields["IsRecurring"] = "true"
	fields["RecurringFrequency"] = strconv.Itoa(plan.Interval)
	fields["RecurringFrequencyType"] = cycle
	fields["RecurringInstallmentCount"] = strconv.Itoa(plan.PaymentCount)
	fields["RecurringEndDate"] = plan.EndDate.Format("20060102")

	fields["TriggerDate"] = ""
	if plan.StartDate != nil {
		fields["TriggerDate"] = plan.StartDate.Format("20060102")
	}

	return nil
}

// postXML, isteği prmstr form alanı içinde XML olarak gönderir.
//
// Belge XML bildirimi taşımaz. PayFlex alanı bildirimle birlikte
// gönderildiğinde okumuyor.
func (g *Gateway) postXML(
	ctx context.Context,
	client *transport.Client,
	request any,
) (map[string]any, error) {
	document, err := bankxml.Encode(request, charset.UTF8, false)
	if err != nil {
		return nil, err
	}

	return client.PostFormXML(ctx, "", map[string]string{"prmstr": string(document)})
}

func resultCode(response map[string]any) string {
	return driver.Pick(response, "ResultCode", "ResponseCode")
}

func errorMessage(response map[string]any) string {
	return driver.Pick(response, "ResultDetail", "ErrorMessage")
}

func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "OrderId", "TransactionId", "MD")
}

func referenceTransactionID(data anadolupay.RefundPaymentData) string {
	if reference := data.MetaString("transaction_id"); reference != "" {
		return reference
	}

	return data.PaymentID
}

func metaIP(data anadolupay.RefundPaymentData) string {
	if ip := data.MetaString("ip"); ip != "" {
		return ip
	}

	return "127.0.0.1"
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := resultCode(response) == successCode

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
		result.ErrorMessage = errorMessage(response)
		result.ErrorCode = resultCode(response)
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := resultCode(response) == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "TransactionId")
	} else {
		result.ErrorMessage = errorMessage(response)
	}

	return result
}
