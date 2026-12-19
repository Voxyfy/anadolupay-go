// Package tami, Tami ödeme kuruluşu sürücüsünü sunar.
//
// Tami düz JSON tabanlı modern bir sanal POS API'sidir. Satış ve 3D
// başlatma aynı uca gider (/payment/auth). 3D doğrulaması
// tamamlandığında Tami dönüş adresine POST eder ve parayı fiilen çekmek
// için ayrı bir /payment/complete-3ds isteği gerekir.
//
// # Kimlik doğrulama iki katmanlıdır
//
//  1. PG-Auth-Token başlığı "merchantNumber:terminalNumber:hash".
//  2. Gövdedeki securityHash alanı. HS512 ile imzalanmış bir JWT.
//
// # Doğrulanmamış varsayımlar
//
// Bu sürücü PHP ve Node sürümleriyle birebir aynı varsayımları taşır ve
// hiçbiri gerçek bir Tami ortamına karşı ölçülmedi.
//
//   - securityHash'in JWT olduğu yorumu dokümandaki kod örneğine
//     dayanır. Ama başka sayfalardaki örnek değerler nokta içermiyor,
//     yani düz bir HMAC özeti gibi görünüyor. Doküman kendi içinde
//     çelişkili.
//   - Ön provizyon kapama ucu (/payment/post-auth) doğrulanmadı.
//     /payment/pre-auth adlandırma kalıbından çıkarıldı.
//   - 3D dönüş imzasının formülü dokümanda yok. Bağımsız bir kaynaktan
//     çıkarıldı. Şüphe hâlinde [Config.DisableHashVerification] ile
//     kapatılabilir.
//   - İptal ve iade dokümanda aynı uca (/payment/reverse) gidiyor. İkisi
//     arasında protokol seviyesinde bir fark bulunamadı.
package tami

import (
	"context"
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

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantNumber, TerminalNumber ve SecretKey PG-Auth-Token
	// başlığını kurar. Üçü de zorunludur.
	MerchantNumber string
	TerminalNumber string
	SecretKey      string

	// JWKKeyID, securityHash JWT'sinin başlığındaki kid değeridir.
	// JWKKey ise imzada kullanılan JWK "k" değeridir (base64url).
	// İkisi de zorunludur.
	JWKKeyID string
	JWKKey   string

	// BaseURL, API kök adresidir. Zorunlu.
	BaseURL string

	// PaymentGroup verilmezse "PRODUCT" kullanılır.
	PaymentGroup string

	// DisableHashVerification, 3D dönüş imzasının doğrulanmasını
	// kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	// Bu sürücüde imza formülü Tami tarafından belgelenmediği için
	// doğrulama yanlış negatif üretebilir. Kapatmak bilinçli bir tercih
	// olmalı.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Tami ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantNumber string
	terminalNumber string
	secretKey      string
	jwkKeyID       string
	jwkKey         string
	paymentGroup   string
	verifyHash     bool
	transport      *transport.Client
}

// New, yapılandırmadan bir Tami geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 6)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantNumber", config.MerchantNumber},
		{"TerminalNumber", config.TerminalNumber},
		{"SecretKey", config.SecretKey},
		{"JWKKeyID", config.JWKKeyID},
		{"JWKKey", config.JWKKey},
		{"BaseURL", config.BaseURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Tami yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	paymentGroup := config.PaymentGroup
	if paymentGroup == "" {
		paymentGroup = "PRODUCT"
	}

	return &Gateway{
		merchantNumber: config.MerchantNumber,
		terminalNumber: config.TerminalNumber,
		secretKey:      config.SecretKey,
		jwkKeyID:       config.JWKKeyID,
		jwkKey:         config.JWKKey,
		paymentGroup:   paymentGroup,
		verifyHash:     !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.BaseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır. 3D modellerinde Tami hazır bir HTML
// sayfası döner. Sürücü onu çözer ve HTMLContent alanında verir.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	secure := normalized.Model != anadolupay.ModelNonSecure

	request, err := g.paymentRequest(normalized, secure)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	response, err := g.post(ctx, "/payment/auth", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if !secure {
		return g.mapPaymentResponse(response, normalized.OrderID), nil
	}

	if !isSuccessful(response) {
		return anadolupay.PaymentResponse{
			Success:      false,
			PaymentID:    normalized.OrderID,
			ErrorMessage: messageOf(response, "Tami 3D başlatma isteği başarısız oldu"),
			ErrorCode:    driver.Pick(response, "errorCode"),
			Raw:          response,
		}, nil
	}

	html := driver.Pick(response, "threeDSHtmlContent")
	if html == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Tami 3D başlatma isteği HTML içerik döndürmedi",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	paymentID := driver.Pick(response, "orderId")
	if paymentID == "" {
		paymentID = normalized.OrderID
	}

	return anadolupay.PaymentResponse{
		Success:     true,
		PaymentID:   paymentID,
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

// paymentRequest, satış ve 3D başlatma isteğinin ortak gövdesini kurar.
func (g *Gateway) paymentRequest(
	data anadolupay.CreatePaymentData,
	secure bool,
) (map[string]any, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return nil, err
	}

	expireMonth, err := strconv.Atoi(card.ExpireMonth)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Tami son kullanma ayını sayı olarak bekler: "+card.ExpireMonth,
			map[string]any{"driver": driverName},
		)
	}

	expireYear, err := strconv.Atoi(card.ExpireYearLong())
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Tami son kullanma yılını sayı olarak bekler: "+card.ExpireYearLong(),
			map[string]any{"driver": driverName},
		)
	}

	request := map[string]any{
		"orderId":          data.OrderID,
		"amount":           data.Amount.DecimalString(),
		"currency":         strings.ToUpper(data.Amount.Currency()),
		"installmentCount": data.Installments(),
		"paymentGroup":     g.paymentGroup,
		"card": map[string]any{
			"number":      card.Number,
			"holderName":  card.HolderName,
			"expireMonth": expireMonth,
			"expireYear":  expireYear,
			"cvv":         card.CVV,
		},
		"buyer": buyerFields(data),
	}

	if secure {
		callbackURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
		if err != nil {
			return nil, err
		}

		request["callbackUrl"] = callbackURL
	}

	return request, nil
}

// buyerFields, alıcı bilgisini kurar.
//
// Tami adı ve soyadı ayrı alanlar olarak ister. Müşteri kaydında ayrı
// verilmemişse tek bir ad alanı ilk boşluktan bölünür. Soyad yoksa "-"
// gönderilir çünkü Tami alanı boş bırakmaya izin vermez.
func buyerFields(data anadolupay.CreatePaymentData) map[string]any {
	customer := data.Customer

	fullName := strings.TrimSpace(anadolupay.MapString(customer, "name"))
	if fullName == "" {
		fullName = "Musteri"
	}

	first, last := fullName, ""
	if index := strings.Index(fullName, " "); index != -1 {
		first, last = fullName[:index], strings.TrimSpace(fullName[index+1:])
	}

	if given := anadolupay.MapString(customer, "first_name"); given != "" {
		first = given
	}

	if family := anadolupay.MapString(customer, "last_name"); family != "" {
		last = family
	}

	if last == "" {
		last = "-"
	}

	buyerID := anadolupay.MapString(customer, "id")
	if buyerID == "" {
		buyerID = data.OrderID
	}

	buyer := map[string]any{
		"buyerId":     buyerID,
		"name":        first,
		"surName":     last,
		"ipAddress":   data.ClientIP(),
		"phoneNumber": driver.PickFrom(customer, "phone", "gsm_number"),
	}

	optional := map[string]string{
		"emailAddress":   anadolupay.MapString(customer, "email"),
		"identityNumber": anadolupay.MapString(customer, "identity_number"),
		"city":           anadolupay.MapString(customer, "city"),
		"country":        anadolupay.MapString(customer, "country"),
		"zipCode":        anadolupay.MapString(customer, "zip_code"),
	}

	for key, value := range optional {
		if value != "" {
			buyer[key] = value
		}
	}

	// Boş kalan zorunlu olmayan alanlar hiç gönderilmez.
	if buyer["phoneNumber"] == "" {
		delete(buyer, "phoneNumber")
	}

	return buyer
}

// Verify, 3D dönüşünü doğrular ve parayı çeker.
//
// Doğrulamanın geçmesi paranın çekildiği anlamına gelmez. Tami'de
// provizyon ayrı bir istekle (/payment/complete-3ds) tamamlanır ve o
// istek de reddedilebilir.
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
			"orderId": driver.Pick(data.Payload, "orderId"),
		})
	}

	if !is3DSuccess(data.Payload) {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: driver.Pick(data.Payload, "orderId"),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	orderID := driver.Pick(data.Payload, "orderId")
	if orderID == "" {
		orderID = data.OrderString("id")
	}

	if orderID == "" {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"Tami dönüşünde orderId bulunamadı",
			map[string]any{"driver": driverName},
		)
	}

	complete, err := g.post(ctx, "/payment/complete-3ds", map[string]any{"orderId": orderID})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := isSuccessful(complete)

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(complete, "bankReferenceNumber")
	if paymentID == "" {
		paymentID = orderID
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "complete": complete},
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular.
//
// Formül Tami tarafından belgelenmemiştir. Alan sırası bağımsız bir
// kaynaktan çıkarıldı ve gerçek ortama karşı ölçülmedi.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "hashedData")
	if incoming == "" {
		return false
	}

	fields := []string{
		driver.Pick(payload, "cardOrg", "cardOrganization"),
		driver.Pick(payload, "cardBrand"),
		driver.Pick(payload, "cardType"),
		driver.Pick(payload, "maskedNumber"),
		driver.Pick(payload, "installmentCount"),
		driver.Pick(payload, "currency", "currencyCode"),
		driver.Pick(payload, "originalAmount", "txnAmount", "amount"),
		driver.Pick(payload, "orderId", "orderID"),
		driver.Pick(payload, "systemTime"),
		driver.Pick(payload, "success", "status"),
	}

	return secureEqual(callbackHash(g.secretKey, fields), incoming)
}

// Refund, iade yapar. Tami dokümanında iade ve iptal aynı uca gider.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.reverse(ctx, data)
}

// Cancel, gün sonu öncesi iptal yapar. Tami dokümanında iade ile aynı
// uca gider. İkisi arasında protokol seviyesinde bir fark bulunamadı.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.reverse(ctx, data)
}

func (g *Gateway) reverse(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := map[string]any{"orderId": data.PaymentID}

	if data.Amount != nil {
		request["amount"] = data.Amount.DecimalString()
	}

	if data.Reason != "" {
		request["reason"] = data.Reason
	}

	response, err := g.post(ctx, "/payment/reverse", request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	approved := isSuccessful(response)

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "bankReferenceNumber")
	} else {
		result.ErrorMessage = messageOf(response, "")
	}

	return result, nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// Uç doğrulanmadı. /payment/pre-auth adlandırma kalıbından çıkarıldı.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	request := map[string]any{"orderId": data.OrderID}

	if data.Amount != nil {
		request["amount"] = data.Amount.DecimalString()
	}

	response, err := g.post(ctx, "/payment/post-auth", request)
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
	response, err := g.post(ctx, "/payment/query", map[string]any{
		"orderId":             orderID,
		"isTransactionDetail": true,
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if !isSuccessful(response) {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	currency := driver.Pick(response, "currency")
	if currency == "" {
		currency = "TRY"
	}

	result := anadolupay.StatusResponse{
		Found: true,
		Status: mapOrderStatus(
			driver.Pick(response, "orderStatus"),
			driver.Pick(response, "paymentStatus"),
		),
		OrderID:         orderID,
		PaymentID:       driver.Pick(response, "correlationId"),
		TransactionTime: driver.Pick(response, "orderDate"),
		Raw:             response,
	}

	if result.PaymentID == "" {
		result.PaymentID = orderID
	}

	if amount, err := anadolupay.ParseDecimal(driver.Pick(response, "amount"), currency); err == nil {
		result.Amount = &amount
	}

	if count, err := strconv.Atoi(driver.Pick(response, "installmentCount")); err == nil {
		result.Installment = count
	}

	return result, nil
}

// mapOrderStatus, Tami'nin orderStatus ve paymentStatus çiftini tek bir
// duruma indirger.
//
// Ödeme durumu başarısızlık bildiriyorsa sipariş durumu ne olursa olsun
// işlem başarısızdır.
func mapOrderStatus(orderStatus, paymentStatus string) anadolupay.OrderStatus {
	switch strings.ToUpper(paymentStatus) {
	case "FAIL", "TIME_OUT":
		return anadolupay.StatusFailed
	}

	switch strings.ToUpper(orderStatus) {
	case "REVERSE":
		return anadolupay.StatusCancelled
	case "REFUND", "PARTIAL_REFUND":
		return anadolupay.StatusRefunded
	case "PRE_AUTH":
		return anadolupay.StatusPreAuthorized
	case "AUTH", "POST_AUTH":
		return anadolupay.StatusPaid
	default:
		return anadolupay.StatusUnknown
	}
}

func (g *Gateway) mapPaymentResponse(
	response map[string]any,
	orderID string,
) anadolupay.PaymentResponse {
	approved := isSuccessful(response)

	paymentID := driver.Pick(response, "bankReferenceNumber")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = messageOf(response, "")
		result.ErrorCode = driver.Pick(response, "errorCode")
	}

	return result
}

// post, imzayı ekleyip isteği gönderir.
func (g *Gateway) post(
	ctx context.Context,
	path string,
	request map[string]any,
) (map[string]any, error) {
	hash, err := g.securityHash(request)
	if err != nil {
		return nil, err
	}

	body := make(map[string]any, len(request)+1)
	for key, value := range request {
		body[key] = value
	}

	body["securityHash"] = hash

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, encodeError()
	}

	correlation, err := driver.RandomHex(driverName, 12)
	if err != nil {
		return nil, err
	}

	header := http.Header{}
	header.Set("PG-Auth-Token", g.authToken())
	header.Set("CorrelationId", "Correlation"+correlation)

	return g.transport.PostJSON(ctx, path, encoded, header)
}

// isSuccessful, Tami'nin success alanını okur. Alan mantıksal gelir.
func isSuccessful(response map[string]any) bool {
	approved, _ := response["success"].(bool)

	return approved
}

// is3DSuccess, 3D dönüşünün başarılı olup olmadığını bildirir. Dönüşte
// success alanı dizgi olarak gelir.
func is3DSuccess(payload map[string]any) bool {
	return driver.Pick(payload, "success") == "true" ||
		driver.Pick(payload, "mdStatus") == "1"
}

func messageOf(response map[string]any, fallback string) string {
	if message := driver.Pick(response, "errorMessage"); message != "" {
		return message
	}

	return fallback
}

// decodeBase64, base64 kodlu içeriği çözer. Çözülemezse girdiyi olduğu
// gibi döndürür. Ham yanıt Raw içinde korunduğu için veri kaybolmaz.
func decodeBase64(value string) string {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return value
	}

	return string(decoded)
}
