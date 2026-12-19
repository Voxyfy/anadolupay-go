// Package paratika, Paratika (Payten) sanal POS sürücüsünü sunar.
//
// # Kimlik doğrulama
//
// Paratika form kodlu POST ile çalışır ve **istek imzası kullanmaz**.
// kimlik her isteğe eklenen üç alanla doğrulanır. MERCHANT,
// MERCHANTUSER, MERCHANTPASSWORD. İmza yalnızca 3D dönüşünde vardır.
//
// # Oturum anahtarı
//
// Akış her modelde bir oturum anahtarıyla başlar.
//
//  1. ACTION=SESSIONTOKEN ile sepet ve müşteri bilgisi bildirilir,
//     karşılığında sessionToken alınır.
//  2. Ödeme modeline göre.
//     - 3D Pay. Tarayıcı sale3d ucuna POST eder. Paratika hem 3D
//     doğrulamayı hem satışı yapar.
//     - 3D Secure. Tarayıcı auth3d ucuna POST eder. Yalnızca kimlik
//     doğrulanır, satış dönüşte ACTION=SALE ile aynı oturum üzerinden
//     tamamlanır.
//     - 3D Host. Müşteri Paratika'nın ödeme sayfasına yönlendirilir.
//     - NonSecure. Kart bilgisiyle doğrudan ACTION=SALE.
//
// # Dönüş imzasındaki tuzak
//
// Dönüşte iki imza alanı gelir ve biri tuzaktır. SD_SHA512 dokümanda
// "Deprecated / Legacy - Do not use!" olarak işaretlidir ama örnek
// yanıtlarda önce göründüğü için yaygın biçimde yanlışlıkla
// kullanılıyor. Bu sürücü güncel olanı, sdSha512'yi doğrular.
//
//	sdSha512 = sha512_hex(
//	    merchantPaymentId|customerId|sessionToken|responseCode|random|secretKey
//	)
//
// Tutarlar ondalık, para birimi ISO alfabetik koddur (TRY). Başarı
// ölçütü responseCode alanının "00" olmasıdır.
package paratika

import (
	"context"
	"crypto/sha512"
	"crypto/subtle"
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
	_ anadolupay.Canceller           = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.BinQuerier          = (*Gateway)(nil)
	_ anadolupay.InstallmentQuerier  = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
)

const (
	driverName = "paratika"

	// approved, Paratika'nın onay kodudur.
	approved = "00"
)

// primaryTypes, siparişin ana (satış) işlem tipleridir. İade ve iptal
// kayıtları ana işlem sayılmaz.
var primaryTypes = map[string]bool{
	"SALE":     true,
	"PREAUTH":  true,
	"POSTAUTH": true,
}

// digitsOnly, taksit adedinin sayısal olup olmadığını denetler.
// Paratika tek çekimi NOT_ON_US gibi sayısal olmayan değerlerle de
// bildiriyor.
var digitsOnly = regexp.MustCompile(`^\d+$`)

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, Username ve Password her isteğe eklenen kimlik
	// alanlarıdır. Üçü de zorunludur.
	MerchantID string
	Username   string
	Password   string

	// SecretKey, yalnızca 3D dönüş imzasının doğrulanmasında kullanılır.
	SecretKey string

	// PaymentAPIURL, form kodlu isteklerin gittiği adrestir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL (sale3d), Gateway3DAuthURL (auth3d) ve
	// Gateway3DHostURL, tarayıcının yönlendirileceği uçların kökleridir.
	// Oturum anahtarı adresin sonuna eklenir. İlgili model kullanılacaksa
	// zorunludur.
	Gateway3DURL     string
	Gateway3DAuthURL string
	Gateway3DHostURL string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Paratika geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantID   string
	username     string
	password     string
	secretKey    string
	gateway3D    string
	gateway3DAut string
	gateway3DHst string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir Paratika geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"Username", config.Username},
		{"Password", config.Password},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Paratika yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	return &Gateway{
		merchantID:   config.MerchantID,
		username:     config.Username,
		password:     config.Password,
		secretKey:    config.SecretKey,
		gateway3D:    config.Gateway3DURL,
		gateway3DAut: config.Gateway3DAuthURL,
		gateway3DHst: config.Gateway3DHostURL,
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

// CreatePayment, ödemeyi başlatır. Her model oturum anahtarıyla başlar.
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

	base, err := g.redirectBase(normalized.Model)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	// 3D Host'ta kart bilgisi de Paratika'da toplandığı için oturum
	// anahtarı alınmadan kart istenmemeli. Sırayı bozmamak adına kart
	// denetimi oturumdan önce yapılır.
	var card *anadolupay.CardData

	if normalized.Model != anadolupay.Model3DHost {
		card, err = driver.RequireCard(driverName, normalized)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}
	}

	sessionToken, response, err := g.createSession(ctx, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if normalized.Model == anadolupay.Model3DHost {
		return anadolupay.PaymentResponse{
			Success:     true,
			PaymentID:   normalized.OrderID,
			RedirectURL: tokenURL(base, sessionToken),
			Raw:         map[string]any{"session_token": sessionToken, "session": response},
		}, nil
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: tokenURL(base, sessionToken),
		FormFields: map[string]string{
			"cardOwner":        card.HolderName,
			"pan":              card.Number,
			"expiryMonth":      card.ExpireMonth,
			"expiryYear":       card.ExpireYearLong(),
			"cvv":              card.CVV,
			"installmentCount": strconv.Itoa(normalized.Installments()),
			"callbackUrl":      normalized.SuccessURL,
		},
		Raw: map[string]any{"session_token": sessionToken, "session": response},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// redirectBase, ödeme modeline karşılık gelen yönlendirme adresini
// döndürür.
//
// 3D Pay tek adımda satışı da tamamlar. Klasik 3D yalnızca kimlik
// doğrular ve satış dönüşte yapılır. Bu yüzden iki farklı uç vardır.
func (g *Gateway) redirectBase(model anadolupay.PaymentModel) (string, error) {
	var (
		base  string
		field string
	)

	switch model {
	case anadolupay.Model3DPay:
		base, field = g.gateway3D, "Gateway3DURL"
	case anadolupay.Model3DHost:
		base, field = g.gateway3DHst, "Gateway3DHostURL"
	default:
		base, field = g.gateway3DAut, "Gateway3DAuthURL"
	}

	if base == "" {
		return "", anadolupay.PaymentFailedError(
			"Paratika "+string(model)+" modeli için "+field+" tanımlanmalıdır",
			map[string]any{"driver": driverName, "model": string(model)},
		)
	}

	return base, nil
}

// createSession, oturum anahtarı üretir.
func (g *Gateway) createSession(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (string, map[string]any, error) {
	items, err := orderItems(data)
	if err != nil {
		return "", nil, err
	}

	fields := map[string]string{
		"ACTION":            "SESSIONTOKEN",
		"SESSIONTYPE":       "PAYMENTSESSION",
		"MERCHANTPAYMENTID": data.OrderID,
		"AMOUNT":            data.Amount.DecimalString(),
		"CURRENCY":          strings.ToUpper(data.Amount.Currency()),
		"RETURNURL":         data.SuccessURL,
		"CUSTOMER":          customerID(data),
		"CUSTOMERIP":        data.ClientIP(),
		"ORDERITEMS":        items,
	}

	for field, key := range map[string]string{
		"CUSTOMERNAME":  "name",
		"CUSTOMEREMAIL": "email",
		"CUSTOMERPHONE": "phone",
	} {
		if value := anadolupay.MapString(data.Customer, key); value != "" {
			fields[field] = value
		}
	}

	response, err := g.post(ctx, fields)
	if err != nil {
		return "", nil, err
	}

	sessionToken := driver.Pick(response, "sessionToken")
	if sessionToken == "" {
		message := errorMessage(response)
		if message == "" {
			message = "Paratika oturum anahtarı alınamadı"
		}

		return "", nil, anadolupay.PaymentFailedError(message, map[string]any{
			"driver":  driverName,
			"orderId": data.OrderID,
		})
	}

	return sessionToken, response, nil
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan satış yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	sessionToken, _, err := g.createSession(ctx, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	action := "SALE"
	if data.PreAuthorization {
		action = "PREAUTH"
	}

	response, err := g.post(ctx, map[string]string{
		"ACTION":       action,
		"SESSIONTOKEN": sessionToken,
		"CARDPAN":      card.Number,
		"CARDEXPIRY":   card.Expiry("m.Y"),
		"CARDCVV":      card.CVV,
		"NAMEONCARD":   card.HolderName,
		"INSTALLMENTS": strconv.Itoa(data.Installments()),
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	result := mapPaymentResponse(response, data.OrderID)
	result.Raw["session_token"] = sessionToken

	return result, nil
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
			"orderId": driver.Pick(data.Payload, "merchantPaymentId"),
		})
	}

	if driver.Pick(data.Payload, "responseCode") != approved {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: paymentIDOf(data.Payload, ""),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	// auth3DToken yokluğu tek başına 3D Pay kanıtı değildir (alan imzasızdır).
	// Model sipariş bağlamında 3D Pay/3D Host olarak belirtilmemişse güvenli
	// varsayım klasik 3D'dir ve satış provizyonuna gidilir.
	if orderModel := driver.OrderPaymentModel(data); orderModel != "" && orderModel != anadolupay.Model3DSecure {
		return anadolupay.VerificationResponse{
			Success:   true,
			PaymentID: paymentIDOf(data.Payload, ""),
			Status:    anadolupay.VerificationSuccess,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	sessionToken := driver.Pick(data.Payload, "sessionToken")
	if sessionToken == "" {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"Paratika satışı için dönüşte sessionToken bekleniyordu",
			map[string]any{"driver": driverName},
		)
	}

	provision, err := g.post(ctx, map[string]string{
		"ACTION":       "SALE",
		"SESSIONTOKEN": sessionToken,
	})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	settled := driver.Pick(provision, "responseCode") == approved

	status := anadolupay.VerificationFailed
	if settled {
		status = anadolupay.VerificationSuccess
	}

	return anadolupay.VerificationResponse{
		Success:   settled,
		PaymentID: paymentIDOf(provision, driver.Pick(data.Payload, "merchantPaymentId")),
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "sdSha512")
	if incoming == "" || g.secretKey == "" {
		return false
	}

	sum := sha512.Sum512([]byte(strings.Join([]string{
		driver.Pick(payload, "merchantPaymentId"),
		driver.Pick(payload, "customerId"),
		driver.Pick(payload, "sessionToken"),
		driver.Pick(payload, "responseCode"),
		driver.Pick(payload, "random"),
		g.secretKey,
	}, "|")))

	expected := hex.EncodeToString(sum[:])

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// Refund, tam veya kısmi iade yapar. Paratika kısmi iadeyi kendi
// tarafında PTREFUND işlemi olarak kaydeder.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	fields := map[string]string{
		"ACTION":            "REFUND",
		"MERCHANTPAYMENTID": data.PaymentID,
	}

	if data.Amount != nil {
		fields["AMOUNT"] = data.Amount.DecimalString()
		fields["CURRENCY"] = strings.ToUpper(data.Amount.Currency())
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
		"ACTION":            "VOID",
		"MERCHANTPAYMENTID": data.PaymentID,
	})
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// Paratika kapamayı sanal POS işlem numarasıyla (pgTranId) da yapabilir.
// O numara metadata["pg_tran_id"] ile bildirilir. Bildirilmezse sipariş
// numarası kullanılır.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	reference := data.MetaString("pg_tran_id")
	if reference == "" {
		reference = data.OrderID
	}

	fields := map[string]string{
		"ACTION":            "POSTAUTH",
		"MERCHANTPAYMENTID": reference,
	}

	if data.Amount != nil {
		fields["AMOUNT"] = data.Amount.DecimalString()
	}

	response, err := g.post(ctx, fields)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, siparişin güncel durumunu sorgular.
//
// Paratika bir sipariş numarasına ait **tüm** işlemleri döndürür. Satış,
// iade, iptal. Bu yüzden tek bir kayda bakmak yanıltıcıdır. İade
// edilmiş bir satışın kendi kaydı hâlâ AP (onaylandı) görünür.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.OrderHistory(ctx, orderID, nil)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	transactions, _ := response["transactionList"].([]any)
	if len(transactions) == 0 {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	var (
		primary  map[string]any
		refunded int64
		voided   bool
	)

	for _, raw := range transactions {
		transaction, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		transactionType := strings.ToUpper(driver.Pick(transaction, "transactionType"))
		settled := driver.Pick(transaction, "transactionStatus") == "AP"

		if primaryTypes[transactionType] {
			// Aynı sipariş için birden çok satış kaydı olabilir (başarısız
			// denemeler). Onaylananı yeğ tutuyoruz.
			if primary == nil || (settled && driver.Pick(primary, "transactionStatus") != "AP") {
				primary = transaction
			}

			continue
		}

		if !settled {
			continue
		}

		switch transactionType {
		case "VOID":
			voided = true

		case "REFUND", "PTREFUND":
			if amount, err := anadolupay.ParseDecimal(driver.Pick(transaction, "amount"), "TRY"); err == nil {
				refunded += amount.MinorUnits()
			}
		}
	}

	if primary == nil {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	currency := strings.ToUpper(driver.Pick(primary, "currency"))
	if currency == "" {
		currency = "TRY"
	}

	var paid *anadolupay.Money

	if amount, err := anadolupay.ParseDecimal(driver.Pick(primary, "amount"), currency); err == nil {
		paid = &amount
	}

	var refundedAmount *anadolupay.Money

	if refunded > 0 {
		total := anadolupay.FromMinorUnits(refunded, currency)
		refundedAmount = &total
	}

	installment, _ := strconv.Atoi(driver.Pick(primary, "installmentCount"))

	return anadolupay.StatusResponse{
		Found:            true,
		Status:           resolveStatus(primary, voided, refunded, paid),
		OrderID:          orderID,
		PaymentID:        driver.Pick(primary, "pgTranId"),
		Amount:           paid,
		RefundedAmount:   refundedAmount,
		Installment:      installment,
		TransactionTime:  driver.Pick(primary, "timeCreated"),
		MaskedCardNumber: maskedCard(primary),
		ErrorMessage:     driver.Pick(primary, "pgTranErrorText", "errorMsg"),
		Raw:              response,
	}, nil
}

// resolveStatus, ana işlemin durumunu iade ve iptal kayıtlarıyla
// birlikte yorumlar.
func resolveStatus(
	primary map[string]any,
	voided bool,
	refunded int64,
	paid *anadolupay.Money,
) anadolupay.OrderStatus {
	status := anadolupay.MapParatikaStatus(driver.Pick(primary, "transactionStatus"))

	if status != anadolupay.StatusPaid && status != anadolupay.StatusPreAuthorized {
		return status
	}

	if voided {
		return anadolupay.StatusCancelled
	}

	// Kısmi iade siparişi "iade edildi" yapmaz. Ödeme ayakta kalır.
	if refunded > 0 && paid != nil && refunded >= paid.MinorUnits() {
		return anadolupay.StatusRefunded
	}

	// Ön provizyon henüz tahsil edilmemiştir.
	if strings.ToUpper(driver.Pick(primary, "transactionType")) == "PREAUTH" {
		return anadolupay.StatusPreAuthorized
	}

	return status
}

// OrderHistory, siparişe ait tüm işlem kayıtlarını döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.post(ctx, map[string]string{
		"ACTION":            "QUERYTRANSACTION",
		"MERCHANTPAYMENTID": orderID,
	})
}

// BinLookup, kartın ilk hanelerinden bankasını ve tipini sorgular.
// Paratika ilk 6 veya 8 haneyi kabul eder.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	_ map[string]any,
) (anadolupay.BinResponse, error) {
	response, err := g.post(ctx, map[string]string{"ACTION": "QUERYBIN", "BIN": bin})
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	details, _ := response["bin"].(map[string]any)
	if len(details) == 0 {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: driver.Pick(details, "issuer"),
		Brand:    driver.Pick(details, "cardBrand"),
		// Paratika CREDIT / DEBIT / PREPAID döner.
		Type: strings.ToLower(driver.Pick(details, "cardType")),
		Raw:  response,
	}

	if level := driver.Pick(details, "cardLevel"); level != "" {
		commercial := strings.EqualFold(level, "BUSINESS")
		result.Commercial = &commercial
	}

	if country := driver.Pick(details, "countryIsoA3"); country != "" {
		domestic := strings.EqualFold(country, "TUR")
		result.Domestic = &domestic
	}

	return result, nil
}

// InstallmentOptions, taksit seçeneklerini sorgular.
//
// Paratika taksitleri üye işyerinin tanımlı sanal POS'ları bazında
// döndürür. Aynı taksit sayısı birden çok POS'ta bulunabildiği için
// liste POS adıyla birlikte düzleştirilir.
func (g *Gateway) InstallmentOptions(
	ctx context.Context,
	amount anadolupay.Money,
	bin string,
) ([]anadolupay.InstallmentOption, error) {
	fields := map[string]string{
		"ACTION": "QUERYINSTALLMENT",
		"AMOUNT": amount.DecimalString(),
	}

	if bin != "" {
		fields["BIN"] = bin
	}

	response, err := g.post(ctx, fields)
	if err != nil {
		return nil, err
	}

	systems, _ := response["paymentSystemList"].([]any)
	options := make([]anadolupay.InstallmentOption, 0, len(systems))

	for _, rawSystem := range systems {
		system, ok := rawSystem.(map[string]any)
		if !ok {
			continue
		}

		rows, _ := system["installmentList"].([]any)

		for _, rawRow := range rows {
			row, ok := rawRow.(map[string]any)
			if !ok {
				continue
			}

			count := driver.Pick(row, "count")

			// Tek çekim NOT_ON_US gibi sayısal olmayan değerlerle de
			// bildiriliyor. Taksit seçeneği olarak anlamsızdır.
			if !digitsOnly.MatchString(count) {
				continue
			}

			number, err := strconv.Atoi(count)
			if err != nil {
				continue
			}

			option := anadolupay.InstallmentOption{
				Count:    number,
				BankName: driver.Pick(system, "name"),
				Raw:      row,
			}

			if rate, err := strconv.ParseFloat(driver.Pick(row, "customerCostCommissionRate"), 64); err == nil {
				option.CommissionRate = &rate
			}

			options = append(options, option)
		}
	}

	return options, nil
}

// post, kimlik alanlarını ekleyip form kodlu istek gönderir.
func (g *Gateway) post(ctx context.Context, fields map[string]string) (map[string]any, error) {
	request := make(map[string]string, len(fields)+3)
	for key, value := range fields {
		request[key] = value
	}

	request["MERCHANT"] = g.merchantID
	request["MERCHANTUSER"] = g.username
	request["MERCHANTPASSWORD"] = g.password

	return g.transport.PostForm(ctx, "", request)
}

// orderItems, sepet satırlarını üretir.
//
// Paratika JSON taşıyan alanları **URL kodlanmış** bekler. Form gövdesi
// zaten kodlandığı için değer iki kez kodlanmış olur. Bu, resmî Java
// örneğindeki davranıştır ve EXTRA alanının dokümantasyonunda açıkça
// belirtilir.
func orderItems(data anadolupay.CreatePaymentData) (string, error) {
	items := data.Metadata["items"]

	if list, ok := items.([]any); !ok || len(list) == 0 {
		items = []any{map[string]any{
			"productCode": data.OrderID,
			"name":        itemName(data),
			"quantity":    1,
			// Tutar sayı olarak gider. Ondalık dizgiyi json.Number ile
			// taşımak kayan nokta gösterimini (199.9000000001) engeller.
			"amount": json.Number(data.Amount.DecimalString()),
		}}
	}

	encoded, err := json.Marshal(items)
	if err != nil {
		return "", anadolupay.PaymentFailedError(
			"Paratika sepet satırları kodlanamadı",
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	return percentEncode(string(encoded)), nil
}

func itemName(data anadolupay.CreatePaymentData) string {
	if description := anadolupay.MapString(data.Metadata, "description"); description != "" {
		return description
	}

	return data.OrderID
}

// percentEncode, değeri JavaScript'in encodeURIComponent'ine denk
// biçimde kodlar.
//
// url.QueryEscape boşluğu artı işaretine çeviriyor. Paratika değeri
// sorgu dizgisi olarak değil gövde alanı olarak çözdüğü için artı
// boşluğa dönüşmez ve sepet adlarında bozulmaya yol açar.
func percentEncode(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// tokenURL, oturum anahtarını uç noktaya ekler.
func tokenURL(base, sessionToken string) string {
	return strings.TrimRight(base, "/") + "/" + url.PathEscape(sessionToken)
}

// customerID, müşteri referansını döndürür. Paratika bunu tekil bir
// değer olarak ister.
func customerID(data anadolupay.CreatePaymentData) string {
	if id := anadolupay.MapString(data.Customer, "id"); id != "" {
		return id
	}

	if email := anadolupay.MapString(data.Customer, "email"); email != "" {
		return email
	}

	return data.OrderID
}

func maskedCard(transaction map[string]any) string {
	bin := driver.Pick(transaction, "bin")
	last := driver.Pick(transaction, "panLast4")

	if bin == "" || last == "" {
		return ""
	}

	return bin + "******" + last
}

func paymentIDOf(payload map[string]any, fallback string) string {
	if paymentID := driver.Pick(payload, "pgTranId"); paymentID != "" {
		return paymentID
	}

	if orderID := driver.Pick(payload, "merchantPaymentId"); orderID != "" {
		return orderID
	}

	return fallback
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	settled := driver.Pick(response, "responseCode") == approved

	raw := make(map[string]any, len(response)+1)
	for key, value := range response {
		raw[key] = value
	}

	result := anadolupay.PaymentResponse{
		Success:   settled,
		PaymentID: paymentIDOf(response, orderID),
		Raw:       raw,
	}

	if !settled {
		result.ErrorMessage = errorMessage(response)
		if result.ErrorMessage == "" {
			result.ErrorMessage = "Ödeme reddedildi"
		}

		result.ErrorCode = driver.Pick(
			response,
			"errorCode", "ERRORCODE", "pgTranErrorCode", "responseCode",
		)
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	settled := driver.Pick(response, "responseCode") == approved

	result := anadolupay.RefundResponse{Success: settled, Raw: response}

	if settled {
		result.RefundID = driver.Pick(response, "pgTranId")
	} else {
		result.ErrorMessage = errorMessage(response)
		if result.ErrorMessage == "" {
			result.ErrorMessage = "İade reddedildi"
		}
	}

	return result
}

func errorMessage(response map[string]any) string {
	return driver.Pick(response, "errorMsg", "ERROR", "pgTranErrorText", "responseMsg")
}
