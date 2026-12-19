// Package paycell, Paycell (Turkcell) ödeme geçidi sürücüsünü sunar.
//
// # Kart verisi ödeme ucuna gitmez
//
// Paycell'i diğer sürücülerden ayıran şey bu. Kart bilgisi önce ayrı bir
// uçta bir token'a çevrilir, ödeme o token ile yapılır. Bu yüzden iki
// taban adres vardır. Token ucu ve provizyon ucu.
//
// # İmza
//
// İmza iki aşamalıdır ve her iki aşamada da girdi büyük harfe çevrilir.
//
//	securityData = base64(sha256(UPPER(applicationPwd + applicationName)))
//	hashData     = base64(sha256(UPPER(applicationName + transactionId +
//	               transactionDateTime + [responseCode] + [cardToken] +
//	               secretKey + securityData)))
//
// İstek imzasında responseCode ve cardToken yoktur. Yanıt imzasında
// ikisi de araya girer. Büyük harfe çevirme atlanırsa imza hiçbir zaman
// tutmaz.
//
// # 3D akışı üç adımlıdır
//
// Kart token'a çevrilir, token ile bir doğrulama oturumu açılır, müşteri
// o oturumla Paycell'e POST edilir. Dönüşte oturum sonucu sorgulanır ve
// başarılıysa ödeme ayrı bir provizyon isteğiyle finansallaştırılır.
//
// Tutarlar kuruş cinsindendir, başarı kodu "0"dır.
package paycell

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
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
	// successCode, Paycell'in başarılı işlem kodudur.
	successCode = "0"

	// 3D oturumu açarken kullanılan sabitler.
	targetMerchant  = "MERCHANT"
	transactionAuth = "AUTH"
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// ApplicationName, ApplicationPassword ve SecretKey imzayı kurar.
	// Üçü de zorunludur.
	ApplicationName     string
	ApplicationPassword string
	SecretKey           string

	// MerchantCode, üye işyeri kodudur. Zorunlu.
	MerchantCode string

	// TokenAPIURL, kart token ucunun tam adresidir. Zorunlu.
	TokenAPIURL string

	// PaymentAPIURL, provizyon uçlarının kök adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, müşterinin doğrulama için POST edileceği adrestir.
	// 3D modelleri için zorunlu.
	Gateway3DURL string

	// MSISDN, Paycell'in her istekte beklediği abone numarasıdır. Kart
	// ödemelerinde üye işyerine tanımlı numara kullanılır. Ödeme
	// verisinde müşteri numarası varsa o öncelenir.
	MSISDN string

	// ClientIP, isteklere yazılan istemci adresidir. Verilmezse
	// 127.0.0.1.
	ClientIP string

	// DisableHashVerification, kart token yanıtının imza doğrulamasını
	// kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Paycell ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	applicationName     string
	applicationPassword string
	secretKey           string
	merchantCode        string
	gateway3DURL        string
	msisdn              string
	clientIP            string
	verifyHash          bool

	payment *transport.Client
	token   *transport.Client

	// now, zaman damgasının kaynağıdır. Testlerin damgayı
	// sabitleyebilmesi için alan olarak tutulur.
	now func() time.Time
}

// New, yapılandırmadan bir Paycell geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 6)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"ApplicationName", config.ApplicationName},
		{"ApplicationPassword", config.ApplicationPassword},
		{"SecretKey", config.SecretKey},
		{"MerchantCode", config.MerchantCode},
		{"TokenAPIURL", config.TokenAPIURL},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Paycell yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	clientIP := config.ClientIP
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}

	return &Gateway{
		applicationName:     config.ApplicationName,
		applicationPassword: config.ApplicationPassword,
		secretKey:           config.SecretKey,
		merchantCode:        config.MerchantCode,
		gateway3DURL:        config.Gateway3DURL,
		msisdn:              config.MSISDN,
		clientIP:            clientIP,
		verifyHash:          !config.DisableHashVerification,
		now:                 time.Now,
		payment: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
		token: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.TokenAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde kart token'a çevrilir, bir doğrulama oturumu açılır ve
// müşterinin POST edeceği form döner. Oturum kimliği ve abone numarası
// dönüş adresinin sorgu dizgisine yazılır. Paycell dönüşte bunları
// gövdede taşımaz ve onlar olmadan doğrulama hangi işlemi
// sorgulayacağını bilemez.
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
			"Paycell 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	cardToken, err := g.createCardToken(ctx, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	sessionID, err := g.openSession(ctx, normalized, cardToken)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	callbackURL, err := g.callbackURL(normalized, sessionID)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: map[string]string{
			"threeDSessionId": sessionID,
			"callbackurl":     callbackURL,
			"isPost3DResult":  "true",
		},
		Raw: map[string]any{
			"card_token":         cardToken,
			"three_d_session_id": sessionID,
		},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// callbackURL, dönüş adresini oturum kimliği ve abone numarasıyla
// zenginleştirir.
func (g *Gateway) callbackURL(data anadolupay.CreatePaymentData, sessionID string) (string, error) {
	base, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return "", err
	}

	query := url.Values{}
	query.Set("threeDSessionId", sessionID)
	query.Set("msisdn", g.subscriberNumber(data.Customer, ""))

	separator := "?"
	if strings.Contains(base, "?") {
		separator = "&"
	}

	return base + separator + query.Encode(), nil
}

// createCardToken, kart bilgisini token'a çevirir.
//
// Bu istek provizyon ucuna değil ayrı bir token ucuna gider ve yanıtın
// imzası doğrulanır.
func (g *Gateway) createCardToken(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (string, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return "", err
	}

	transactionID, dateTime, err := g.stamp()
	if err != nil {
		return "", err
	}

	body, err := json.Marshal(map[string]any{
		"header": map[string]any{
			"applicationName":     g.applicationName,
			"transactionId":       transactionID,
			"transactionDateTime": dateTime,
		},
		"hashData":        g.requestHash(transactionID, dateTime),
		"creditCardNo":    card.Number,
		"expireDateMonth": card.Expiry("m"),
		"expireDateYear":  card.Expiry("Y"),
		"cvcNo":           card.CVV,
	})
	if err != nil {
		return "", encodeError()
	}

	response, err := g.token.PostJSON(ctx, "", body, nil)
	if err != nil {
		return "", err
	}

	cardToken := driver.Pick(response, "cardToken")
	if cardToken == "" {
		return "", anadolupay.PaymentFailedError(
			descriptionOf(response, "Paycell kart token isteği başarısız oldu"),
			map[string]any{"driver": driverName, "transactionId": transactionID},
		)
	}

	if g.verifyHash && !g.checkTokenHash(response, cardToken, transactionID) {
		return "", anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":        "card_token_hash_mismatch",
			"transactionId": transactionID,
		})
	}

	return cardToken, nil
}

// checkTokenHash, token yanıtının imzasını doğrular.
//
// hashData yanıtın kökünde gelir, header içinde değil. İmzalanan alanlar
// ise header altındadır. İmza istekte gönderilen değerlerle değil,
// yanıtta gelenlerle hesaplanır.
func (g *Gateway) checkTokenHash(response map[string]any, cardToken, sent string) bool {
	incoming := driver.Pick(response, "hashData")
	if incoming == "" {
		return false
	}

	header, _ := response["header"].(map[string]any)

	transactionID := driver.Pick(header, "transactionId")
	if transactionID == "" {
		transactionID = sent
	}

	expected := g.responseHash(
		transactionID,
		driver.Pick(header, "responseDateTime"),
		driver.Pick(header, "responseCode"),
		cardToken,
	)

	return secureEqual(expected, incoming)
}

// openSession, 3D doğrulama oturumu açar.
func (g *Gateway) openSession(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
	cardToken string,
) (string, error) {
	request, err := g.accountData()
	if err != nil {
		return "", err
	}

	request["merchantCode"] = g.merchantCode
	request["msisdn"] = g.subscriberNumber(data.Customer, "")
	request["cardToken"] = cardToken
	request["amount"] = data.Amount.MinorUnitsString()
	request["target"] = targetMerchant
	request["transactionType"] = transactionAuth

	if data.Installments() > 1 {
		request["installmentCount"] = data.Installments()
	}

	response, err := g.post(ctx, "getThreeDSession", request)
	if err != nil {
		return "", err
	}

	sessionID := driver.Pick(response, "threeDSessionId")
	if sessionID == "" {
		return "", anadolupay.PaymentFailedError(
			descriptionOf(response, "Paycell 3D oturumu açılamadı"),
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	return sessionID, nil
}

// nonSecurePayment, 3D doğrulaması olmadan ödeme yapar. Kart token'a
// çevrilir ve hemen finansallaştırılır.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	cardToken, err := g.createCardToken(ctx, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	reference, err := referenceNumber(data.OrderID)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request, err := g.accountData()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	paymentType := "SALE"
	if data.PreAuthorization {
		paymentType = "PREAUTH"
	}

	installment := 0
	if data.Installments() > 1 {
		installment = data.Installments()
	}

	request["msisdn"] = g.subscriberNumber(data.Customer, "")
	request["merchantCode"] = g.merchantCode
	request["referenceNumber"] = reference
	request["cardToken"] = cardToken
	request["amount"] = data.Amount.MinorUnitsString()
	request["currency"] = data.Amount.Currency()
	request["paymentType"] = paymentType
	request["installmentCount"] = installment

	response, err := g.post(ctx, "provision", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Verify, 3D dönüşünü doğrular ve ödemeyi finansallaştırır.
//
// Paycell dönüşte imza taşımaz. Doğrulama oturum sonucunun sorgulanması
// ile yapılır. Bu yüzden dönüşün kendisine güvenilmez. Sonuç Paycell'e
// sorulur.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	sessionID := driver.Pick(data.Payload, "threeDSessionId")
	if sessionID == "" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw: map[string]any{
				"callback":     data.Payload,
				"errorMessage": "Paycell dönüşünde threeDSessionId yok",
			},
		}, nil
	}

	msisdn := g.subscriberNumber(nil, data.OrderString("msisdn"))

	sessionRequest, err := g.accountData()
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	sessionRequest["msisdn"] = msisdn
	sessionRequest["threeDSessionId"] = sessionID

	session, err := g.post(ctx, "getThreeDSessionResult", sessionRequest)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if !is3DSuccess(session) {
		message := driver.Pick(session, "mdErrorMessage")
		if message == "" {
			message = descriptionOf(session, "")
		}

		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw: map[string]any{
				"callback":     data.Payload,
				"session":      session,
				"errorMessage": message,
			},
		}, nil
	}

	orderID := data.OrderString("order_id")
	if orderID == "" {
		orderID = orderIDOf(data.Payload)
	}

	reference, err := referenceNumber(orderID)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	callbackAmount := driver.Pick(data.Payload, "amount")
	amount := callbackAmount

	if rawAmount, ok := data.OrderField("amount"); ok && rawAmount != nil {
		var expectedAmount string

		switch typed := rawAmount.(type) {
		case anadolupay.Money:
			expectedAmount = typed.MinorUnitsString()
		case *anadolupay.Money:
			if typed != nil {
				expectedAmount = typed.MinorUnitsString()
			}
		default:
			expectedAmount = data.OrderString("amount")
		}

		if expectedAmount != "" {
			if err := driver.AssertOrderFieldMatches(driverName, "amount", expectedAmount, callbackAmount); err != nil {
				return anadolupay.VerificationResponse{}, err
			}

			amount = expectedAmount
		}
	}

	callbackCurrency := driver.Pick(data.Payload, "currency")
	currency := callbackCurrency

	if orderCurrency := strings.ToUpper(strings.TrimSpace(data.OrderString("currency"))); orderCurrency != "" {
		if err := driver.AssertOrderFieldMatches(driverName, "currency", orderCurrency, strings.ToUpper(callbackCurrency)); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		currency = orderCurrency
	}

	if currency == "" {
		currency = "TRY"
	}

	provisionRequest, err := g.accountData()
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	provisionRequest["msisdn"] = msisdn
	provisionRequest["merchantCode"] = g.merchantCode
	provisionRequest["referenceNumber"] = reference
	provisionRequest["amount"] = amount
	provisionRequest["currency"] = currency
	provisionRequest["paymentType"] = "SALE"
	provisionRequest["threeDSessionId"] = sessionID

	provision, err := g.post(ctx, "provision", provisionRequest)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := isApproved(provision)

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "orderId")
	if paymentID == "" {
		paymentID = orderIDOf(data.Payload)
	}

	raw := map[string]any{"callback": data.Payload, "provision": provision}
	if !approved {
		raw["errorMessage"] = descriptionOf(provision, "")
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       raw,
	}, nil
}

// Refund, tam veya kısmi iade yapar.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request, err := g.reversalRequest(data.PaymentID)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	if data.Amount != nil {
		request["amount"] = data.Amount.MinorUnitsString()
	}

	response, err := g.post(ctx, "refund", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Cancel, gün içi işlem iptalidir. Paycell iptali yalnızca aynı gün
// kabul eder. Sonraki günlerde iade kullanılmalıdır.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request, err := g.reversalRequest(data.PaymentID)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.post(ctx, "reverse", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Capture, ön provizyonu tahsile dönüştürür.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	request, err := g.reversalRequest(data.OrderID)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request["paymentType"] = "POSTAUTH"

	if data.Amount != nil {
		request["amount"] = data.Amount.MinorUnitsString()
		request["currency"] = data.Amount.Currency()
	} else {
		request["currency"] = "TRY"
	}

	response, err := g.post(ctx, "provision", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Status, işlem durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	request, err := g.reversalRequest(orderID)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	response, err := g.post(ctx, "inquire", request)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if !isApproved(response) {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:           true,
		OrderID:         orderID,
		PaymentID:       driver.Pick(response, "orderId"),
		TransactionTime: driver.Pick(response, "provisionDate", "responseDateTime"),
		Raw:             response,
	}

	// Paycell tutarları kuruş cinsinden bildirir.
	if amount, ok := minorUnits(driver.Pick(response, "amount")); ok {
		money := anadolupay.FromMinorUnits(amount, "TRY")
		result.Amount = &money
	}

	refunded, hasRefund := minorUnits(driver.Pick(response, "refundedAmount"))
	if hasRefund && refunded > 0 {
		money := anadolupay.FromMinorUnits(refunded, "TRY")
		result.RefundedAmount = &money
	}

	reversed, hasReversal := minorUnits(driver.Pick(response, "reversedAmount"))

	// Durum ayrı bir kod alanından değil, tutarların birleşiminden
	// okunur. İptal edilmiş bir işlemde reversedAmount, iade
	// edilmişte refundedAmount dolu gelir.
	switch {
	case hasReversal && reversed > 0:
		result.Status = anadolupay.StatusCancelled
	case result.RefundedAmount != nil:
		result.Status = anadolupay.StatusRefunded
	default:
		result.Status = anadolupay.StatusPaid
	}

	return result, nil
}

// reversalRequest, mevcut bir işleme atıfta bulunan isteklerin ortak
// gövdesini kurar.
func (g *Gateway) reversalRequest(originalReference string) (map[string]any, error) {
	request, err := g.accountData()
	if err != nil {
		return nil, err
	}

	reference, err := referenceNumber("")
	if err != nil {
		return nil, err
	}

	request["msisdn"] = g.subscriberNumber(nil, "")
	request["merchantCode"] = g.merchantCode
	request["referenceNumber"] = reference
	request["originalReferenceNumber"] = originalReference

	return request, nil
}

// accountData, her isteğe eklenen kimlik ve imza başlığını kurar.
func (g *Gateway) accountData() (map[string]any, error) {
	transactionID, dateTime, err := g.stamp()
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"requestHeader": map[string]any{
			"applicationName":     g.applicationName,
			"applicationPwd":      g.applicationPassword,
			"clientIPAddress":     g.clientIP,
			"transactionId":       transactionID,
			"transactionDateTime": dateTime,
		},
		"hashData": g.requestHash(transactionID, dateTime),
	}, nil
}

// stamp, işlem numarası ve zaman damgasını birlikte üretir.
func (g *Gateway) stamp() (string, string, error) {
	id, err := transactionID()
	if err != nil {
		return "", "", err
	}

	dateTime, err := transactionDateTime(g.now())
	if err != nil {
		return "", "", err
	}

	return id, dateTime, nil
}

func (g *Gateway) post(
	ctx context.Context,
	operation string,
	request map[string]any,
) (map[string]any, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, encodeError()
	}

	return g.payment.PostJSON(ctx, "/"+operation+"/", body, nil)
}

// subscriberNumber, isteklere yazılacak abone numarasını belirler.
//
// Sıra. Açıkça verilen değer, müşteri kaydındaki numara, yapılandırmadaki
// üye işyeri numarası.
func (g *Gateway) subscriberNumber(customer map[string]any, override string) string {
	if override != "" {
		return override
	}

	if number := driver.PickFrom(customer, "msisdn", "phone"); number != "" {
		return number
	}

	return g.msisdn
}

func (g *Gateway) mapPaymentResponse(
	response map[string]any,
	orderID string,
) anadolupay.PaymentResponse {
	approved := isApproved(response)

	paymentID := driver.Pick(response, "orderId")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = descriptionOf(response, "")
		result.ErrorCode = responseCode(response)
	}

	return result
}

func (g *Gateway) mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := isApproved(response)

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "orderId", "approvalCode")
	} else {
		result.ErrorMessage = descriptionOf(response, "")
	}

	return result
}

// is3DSuccess, 3D oturum sonucunun başarılı olup olmadığını bildirir.
//
// mdStatus 1-4 arası değerler doğrulamanın geçtiğini gösterir, ama
// currentStep alanı ödemenin ayrıca düştüğünü bildiriyorsa işlem
// başarısızdır.
func is3DSuccess(session map[string]any) bool {
	switch driver.Pick(session, "mdStatus") {
	case "1", "2", "3", "4":
	default:
		return false
	}

	return driver.Pick(session, "currentStep") != "PAYMENT_FAILED"
}

func isApproved(response map[string]any) bool {
	return responseCode(response) == successCode
}

// responseHeader, yanıt başlığını bulur. Uca göre responseHeader ya da
// header altında gelir.
func responseHeader(response map[string]any) map[string]any {
	for _, key := range []string{"responseHeader", "header"} {
		if header, ok := response[key].(map[string]any); ok {
			return header
		}
	}

	return response
}

func responseCode(response map[string]any) string {
	return driver.Pick(responseHeader(response), "responseCode")
}

func descriptionOf(response map[string]any, fallback string) string {
	if description := driver.Pick(responseHeader(response), "responseDescription"); description != "" {
		return description
	}

	return fallback
}

func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "referenceNumber", "orderId", "threeDSessionId")
}

func encodeError() error {
	return anadolupay.PaymentFailedError(
		"Paycell isteği JSON olarak kodlanamadı",
		map[string]any{"driver": driverName},
	)
}
