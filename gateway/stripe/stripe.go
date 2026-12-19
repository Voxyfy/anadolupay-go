// Package stripe, Stripe ödeme geçidi sürücüsünü sunar.
//
// Stripe Checkout Sessions ve PaymentIntents uçlarıyla çalışır.
// Yalnızca barındırılan ödeme sayfası (3d_host) modeli desteklenir.
// Ham kart verisiyle doğrudan ödeme bilinçli olarak kapsam dışındadır.
//
// Tüm API istekleri Bearer kimlik doğrulaması, form kodlu gövde ve
// sabitlenmiş Stripe-Version başlığıyla gönderilir. Yazan istekler
// tekrar gönderimde çift işlem oluşmaması için Idempotency-Key taşır.
package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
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
	_ anadolupay.PreAuthorizer = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
)

const (
	driverName              = "stripe"
	DefaultBaseURL          = "https://api.stripe.com"
	DefaultAPIVersion       = "2024-06-20"
	DefaultWebhookTolerance = 300 * time.Second
)

// zeroDecimalCurrencies, Stripe sıfır ondalıklı para birimleridir.
var zeroDecimalCurrencies = map[string]bool{
	"BIF": true, "CLP": true, "DJF": true, "GNF": true,
	"JPY": true, "KMF": true, "KRW": true, "MGA": true,
	"PYG": true, "RWF": true, "UGX": true, "VND": true,
	"VUV": true, "XAF": true, "XOF": true, "XPF": true,
}

// threeDecimalCurrencies, Stripe üç ondalıklı para birimleridir.
var threeDecimalCurrencies = map[string]bool{
	"BHD": true, "JOD": true, "KWD": true, "OMR": true, "TND": true,
}

// paymentIntentStatusMap, Stripe PaymentIntent durumlarının paket
// durumlarına eşlemesidir. Ortak veri dosyasına dokunulmaması için
// sürücü içinde tutulur.
var paymentIntentStatusMap = map[string]anadolupay.OrderStatus{
	"succeeded":               anadolupay.StatusPaid,
	"requires_capture":        anadolupay.StatusPreAuthorized,
	"canceled":                anadolupay.StatusCancelled,
	"processing":              anadolupay.StatusPending,
	"requires_payment_method": anadolupay.StatusPending,
	"requires_confirmation":   anadolupay.StatusPending,
	"requires_action":         anadolupay.StatusPending,
}

// allowedRefundReasons, Stripe tarafından kabul edilen iade nedenleridir.
var allowedRefundReasons = map[string]bool{
	"duplicate":             true,
	"fraudulent":            true,
	"requested_by_customer": true,
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// SecretKey, Stripe gizli anahtarıdır ve zorunludur.
	SecretKey string

	// WebhookSecret, Stripe-Signature doğrulaması için kullanılan
	// uç nokta gizli anahtarıdır.
	WebhookSecret string

	// APIVersion, Stripe-Version başlığında gönderilen API sürümüdür.
	// Boş bırakılırsa [DefaultAPIVersion] kullanılır.
	APIVersion string

	// BaseURL, Stripe API kök adresidir. Boş bırakılırsa
	// [DefaultBaseURL] kullanılır.
	BaseURL string

	// WebhookTolerance, webhook zaman damgası için kabul edilen en
	// fazla sapmadır. Sıfır veya negatifse [DefaultWebhookTolerance]
	// kullanılır.
	WebhookTolerance time.Duration

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Stripe ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	secretKey        string
	webhookSecret    string
	apiVersion       string
	webhookTolerance time.Duration
	transport        *transport.Client
	now              func() time.Time
}

// New, yapılandırmadan bir Stripe geçidi üretir.
func New(config Config) (*Gateway, error) {
	if strings.TrimSpace(config.SecretKey) == "" {
		return nil, anadolupay.PaymentFailedError(
			"Stripe yapılandırması eksik. SecretKey zorunludur",
			map[string]any{"driver": driverName, "missing": []string{"SecretKey"}},
		)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	apiVersion := strings.TrimSpace(config.APIVersion)
	if apiVersion == "" {
		apiVersion = DefaultAPIVersion
	}

	tolerance := config.WebhookTolerance
	if tolerance <= 0 {
		tolerance = DefaultWebhookTolerance
	}

	return &Gateway{
		secretKey:        strings.TrimSpace(config.SecretKey),
		webhookSecret:    strings.TrimSpace(config.WebhookSecret),
		apiVersion:       apiVersion,
		webhookTolerance: tolerance,
		now:              time.Now,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    baseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, Stripe Checkout oturumu oluşturur ve yönlendirme
// adresini döndürür. Yalnızca 3d_host modeli desteklenir.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if normalized.Model != anadolupay.Model3DHost {
		return anadolupay.PaymentResponse{}, anadolupay.UnsupportedOperationError(
			fmt.Sprintf(
				"payment_model '%s' (Stripe yalnızca '%s' modelini destekler)",
				normalized.Model,
				anadolupay.Model3DHost,
			),
			driverName,
		)
	}

	fields, err := g.buildCheckoutFields(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	prefix := "checkout"
	if normalized.PreAuthorization {
		prefix = "preauth"
	}

	response, err := g.post(
		ctx,
		"/v1/checkout/sessions",
		fields,
		fmt.Sprintf("anadolupay-%s-%s", prefix, normalized.OrderID),
	)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	sessionID := driver.Pick(response, "id")
	redirectURL := driver.Pick(response, "url")
	if sessionID == "" || redirectURL == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Stripe ödeme oturumu oluşturulamadı",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	return anadolupay.PaymentResponse{
		Success:     true,
		PaymentID:   sessionID,
		RedirectURL: redirectURL,
		Raw:         response,
	}, nil
}

// PreAuthorize, ön provizyon için manuel yakalamalı Checkout oturumu açar.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// Verify, ödeme dönüşünü veya webhook isteğini doğrular.
//
// İstek Stripe-Signature başlığı taşıyorsa önce ham gövde üzerinden
// webhook imzası doğrulanır. Oturum kimliği her durumda Stripe
// sunucusundan yeniden okunarak teyit edilir.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if sigHeader := headerValue(data.Headers, "stripe-signature"); sigHeader != "" {
		if err := g.VerifyWebhookSignature(data.RawBody, sigHeader); err != nil {
			return anadolupay.VerificationResponse{}, err
		}
	}

	sessionID := extractSessionID(data)
	if sessionID == "" {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"Stripe doğrulaması için oturum kimliği (session_id) bulunamadı",
			map[string]any{"driver": driverName},
		)
	}

	session, err := g.get(ctx, "/v1/checkout/sessions/"+url.PathEscape(sessionID))
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	return g.verifySession(ctx, session, data)
}

// VerifyWebhookSignature, ham webhook gövdesinin Stripe-Signature
// başlığını mevcut zamanı kullanarak doğrular.
func (g *Gateway) VerifyWebhookSignature(rawBody, signatureHeader string) error {
	return g.VerifyWebhookSignatureAt(rawBody, signatureHeader, g.now())
}

// VerifyWebhookSignatureAt, ham webhook gövdesinin Stripe-Signature
// başlığını verilen referans zamanıyla doğrular.
func (g *Gateway) VerifyWebhookSignatureAt(rawBody, signatureHeader string, now time.Time) error {
	if g.webhookSecret == "" {
		return anadolupay.PaymentFailedError(
			"Stripe webhook doğrulaması için WebhookSecret zorunludur",
			map[string]any{"driver": driverName},
		)
	}

	if rawBody == "" {
		return anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason": "missing_raw_body",
		})
	}

	timestamp, signatures := parseSignatureHeader(signatureHeader)
	if timestamp == 0 || len(signatures) == 0 {
		return anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason": "malformed_signature",
		})
	}

	diff := now.Unix() - timestamp
	if diff < 0 {
		diff = -diff
	}

	if g.webhookTolerance > 0 && time.Duration(diff)*time.Second > g.webhookTolerance {
		return anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason": "timestamp_expired",
		})
	}

	mac := hmac.New(sha256.New, []byte(g.webhookSecret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10) + "." + rawBody))
	expected := hex.EncodeToString(mac.Sum(nil))

	for _, candidate := range signatures {
		if subtle.ConstantTimeCompare([]byte(expected), []byte(candidate)) == 1 {
			return nil
		}
	}

	return anadolupay.InvalidSignatureError(driverName, map[string]any{
		"reason": "signature_mismatch",
	})
}

// Refund, tam veya kısmi iade yapar.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	fields := map[string]string{}
	if strings.HasPrefix(data.PaymentID, "ch_") {
		fields["charge"] = data.PaymentID
	} else {
		fields["payment_intent"] = data.PaymentID
	}

	amountKey := "full"
	if data.Amount != nil {
		stripeAmount, err := toStripeAmount(*data.Amount)
		if err != nil {
			return anadolupay.RefundResponse{}, err
		}

		amountKey = strconv.FormatInt(stripeAmount, 10)
		fields["amount"] = amountKey
	}

	if reason := data.MetaString("reason"); allowedRefundReasons[reason] {
		fields["reason"] = reason
	}

	response, err := g.post(
		ctx,
		"/v1/refunds",
		fields,
		fmt.Sprintf("anadolupay-refund-%s-%s", data.PaymentID, amountKey),
	)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	status := driver.Pick(response, "status")
	approved := status == "succeeded" || status == "pending"

	errMsg := ""
	if !approved {
		errMsg = driver.Pick(response, "failure_reason")
		if errMsg == "" {
			errMsg = "Stripe iadesi başarısız oldu"
		}
	}

	return anadolupay.RefundResponse{
		Success:      approved,
		RefundID:     driver.Pick(response, "id"),
		ErrorMessage: errMsg,
		Raw:          response,
	}, nil
}

// Cancel, yakalanmamış bir PaymentIntent kaydını iptal eder.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	response, err := g.post(
		ctx,
		"/v1/payment_intents/"+url.PathEscape(data.PaymentID)+"/cancel",
		map[string]string{},
		fmt.Sprintf("anadolupay-cancel-%s", data.PaymentID),
	)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	approved := driver.Pick(response, "status") == "canceled"

	errMsg := ""
	if !approved {
		errMsg = "Stripe iptal işlemi onaylanmadı"
	}

	return anadolupay.RefundResponse{
		Success:      approved,
		RefundID:     driver.Pick(response, "id"),
		ErrorMessage: errMsg,
		Raw:          response,
	}, nil
}

// Capture, ön provizyonla bekletilen bir PaymentIntent tutarını yakalar.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	intentID := data.MetaString("payment_intent")
	if intentID == "" {
		intentID = data.OrderID
	}

	fields := map[string]string{}
	amountKey := "full"

	if data.Amount != nil {
		stripeAmount, err := toStripeAmount(*data.Amount)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		amountKey = strconv.FormatInt(stripeAmount, 10)
		fields["amount_to_capture"] = amountKey
	}

	response, err := g.post(
		ctx,
		"/v1/payment_intents/"+url.PathEscape(intentID)+"/capture",
		fields,
		fmt.Sprintf("anadolupay-capture-%s-%s", intentID, amountKey),
	)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	approved := driver.Pick(response, "status") == "succeeded"

	paymentID := driver.Pick(response, "id")
	if paymentID == "" {
		paymentID = intentID
	}

	errMsg := ""
	if !approved {
		errMsg = "Stripe ön provizyon kapaması onaylanmadı"
	}

	return anadolupay.PaymentResponse{
		Success:      approved,
		PaymentID:    paymentID,
		ErrorMessage: errMsg,
		Raw:          response,
	}, nil
}

// Status, PaymentIntent veya Checkout Session durumunu sorgular.
// Kimlik cs_ ile başlıyorsa Checkout Session ucu sorgulanır.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	if strings.HasPrefix(orderID, "cs_") {
		return g.sessionStatus(ctx, orderID)
	}

	return g.paymentIntentStatus(ctx, orderID)
}

func (g *Gateway) buildCheckoutFields(data anadolupay.CreatePaymentData) (map[string]string, error) {
	successURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return nil, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	stripeAmount, err := toStripeAmount(data.Amount)
	if err != nil {
		return nil, err
	}

	itemName := anadolupay.MapString(data.Metadata, "product_name")
	if itemName == "" {
		itemName = "Sipariş " + data.OrderID
	}

	fields := map[string]string{
		"mode":                                   "payment",
		"client_reference_id":                    data.OrderID,
		"metadata[order_id]":                     data.OrderID,
		"success_url":                            successURL,
		"cancel_url":                             failURL,
		"line_items[0][price_data][currency]":    strings.ToLower(data.Amount.Currency()),
		"line_items[0][price_data][unit_amount]": strconv.FormatInt(stripeAmount, 10),
		"line_items[0][price_data][product_data][name]": itemName,
		"line_items[0][quantity]":                       "1",
		"payment_intent_data[metadata][order_id]":       data.OrderID,
	}

	if data.PreAuthorization {
		fields["payment_intent_data[capture_method]"] = "manual"
	}

	if email := anadolupay.MapString(data.Customer, "email"); email != "" {
		fields["customer_email"] = email
	}

	return fields, nil
}

func (g *Gateway) verifySession(
	ctx context.Context,
	session map[string]any,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	sessionID := driver.Pick(session, "id")
	paymentIntentID := extractPaymentIntentID(session)
	paymentID := paymentIntentID
	if paymentID == "" {
		paymentID = sessionID
	}

	paymentStatus := driver.Pick(session, "payment_status")
	if paymentStatus == "paid" {
		actualAmount, hasAmount := int64Field(session, "amount_total")

		return g.verifySessionFields(
			session,
			data,
			paymentID,
			actualAmount,
			hasAmount,
			driver.Pick(session, "currency"),
			session,
		)
	}

	// Ön provizyonda Checkout oturumu tamamlanıp unpaid kalır ve PaymentIntent requires_capture olur.
	if paymentStatus != "unpaid" || driver.Pick(session, "status") != "complete" || paymentIntentID == "" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: paymentID,
			Status:    anadolupay.VerificationFailed,
			Raw:       session,
		}, nil
	}

	intent, err := g.get(ctx, "/v1/payment_intents/"+url.PathEscape(paymentIntentID))
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	raw := map[string]any{"session": session, "payment_intent": intent}

	if driver.Pick(intent, "status") != "requires_capture" || driver.Pick(intent, "capture_method") != "manual" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: paymentID,
			Status:    anadolupay.VerificationFailed,
			Raw:       raw,
		}, nil
	}

	actualAmount, hasAmount := int64Field(intent, "amount_capturable")
	if !hasAmount {
		actualAmount, hasAmount = int64Field(intent, "amount")
	}

	actualCurrency := driver.Pick(intent, "currency")
	if actualCurrency == "" {
		actualCurrency = driver.Pick(session, "currency")
	}

	return g.verifySessionFields(session, data, paymentID, actualAmount, hasAmount, actualCurrency, raw)
}

func (g *Gateway) verifySessionFields(
	session map[string]any,
	data anadolupay.VerifyPaymentData,
	paymentID string,
	actualAmount int64,
	hasAmount bool,
	actualCurrency string,
	raw map[string]any,
) (anadolupay.VerificationResponse, error) {
	failed := anadolupay.VerificationResponse{
		Success:   false,
		PaymentID: paymentID,
		Status:    anadolupay.VerificationFailed,
		Raw:       raw,
	}

	expectedOrderID := data.OrderString("id")
	if expectedOrderID == "" {
		expectedOrderID = data.OrderString("order_id")
	}

	if expectedOrderID != "" && driver.Pick(session, "client_reference_id") != expectedOrderID {
		return failed, nil
	}

	if expectedMoney, ok, err := driver.OrderMoney(data); err != nil {
		return anadolupay.VerificationResponse{}, err
	} else if ok {
		expectedAmount, err := toStripeAmount(expectedMoney)
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		if !hasAmount || actualAmount != expectedAmount {
			return failed, nil
		}
	}

	if expectedCurrency := data.OrderString("currency"); expectedCurrency != "" {
		if actualCurrency == "" || !strings.EqualFold(actualCurrency, expectedCurrency) {
			return failed, nil
		}
	}

	return anadolupay.VerificationResponse{
		Success:   true,
		PaymentID: paymentID,
		Status:    anadolupay.VerificationSuccess,
		Raw:       raw,
	}, nil
}

func (g *Gateway) paymentIntentStatus(ctx context.Context, intentID string) (anadolupay.StatusResponse, error) {
	response, err := g.get(ctx, "/v1/payment_intents/"+url.PathEscape(intentID))
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	rawStatus := strings.ToLower(driver.Pick(response, "status"))
	mapped, ok := paymentIntentStatusMap[rawStatus]
	if !ok {
		mapped = anadolupay.StatusUnknown
	}

	currency := strings.ToUpper(driver.Pick(response, "currency"))
	if currency == "" {
		currency = "TRY"
	}

	var amount *anadolupay.Money
	if rawAmount, hasAmount := int64Field(response, "amount"); hasAmount {
		money := fromStripeAmount(rawAmount, currency)
		amount = &money
	}

	orderID := intentID
	if metadata, ok := response["metadata"].(map[string]any); ok {
		if metaOrder := driver.PickFrom(metadata, "order_id"); metaOrder != "" {
			orderID = metaOrder
		}
	}

	paymentID := driver.Pick(response, "id")
	if paymentID == "" {
		paymentID = intentID
	}

	return anadolupay.StatusResponse{
		Found:     true,
		Status:    mapped,
		OrderID:   orderID,
		PaymentID: paymentID,
		Amount:    amount,
		Raw:       response,
	}, nil
}

func (g *Gateway) sessionStatus(ctx context.Context, sessionID string) (anadolupay.StatusResponse, error) {
	response, err := g.get(ctx, "/v1/checkout/sessions/"+url.PathEscape(sessionID))
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	paymentStatus := driver.Pick(response, "payment_status")
	sessionStatus := driver.Pick(response, "status")

	mapped := anadolupay.StatusUnknown
	switch {
	case paymentStatus == "paid":
		mapped = anadolupay.StatusPaid
	case sessionStatus == "expired":
		mapped = anadolupay.StatusFailed
	case sessionStatus == "open":
		mapped = anadolupay.StatusPending
	}

	currency := strings.ToUpper(driver.Pick(response, "currency"))
	if currency == "" {
		currency = "TRY"
	}

	var amount *anadolupay.Money
	if rawAmount, hasAmount := int64Field(response, "amount_total"); hasAmount {
		money := fromStripeAmount(rawAmount, currency)
		amount = &money
	}

	orderID := driver.Pick(response, "client_reference_id")
	if orderID == "" {
		orderID = sessionID
	}

	paymentID := extractPaymentIntentID(response)
	if paymentID == "" {
		paymentID = sessionID
	}

	return anadolupay.StatusResponse{
		Found:     true,
		Status:    mapped,
		OrderID:   orderID,
		PaymentID: paymentID,
		Amount:    amount,
		Raw:       response,
	}, nil
}

func (g *Gateway) post(
	ctx context.Context,
	path string,
	fields map[string]string,
	idempotencyKey string,
) (map[string]any, error) {
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}

	header := g.apiHeaders()
	header.Set("Idempotency-Key", idempotencyKey)

	status, raw, err := g.transport.Send(
		ctx,
		path,
		[]byte(values.Encode()),
		"application/x-www-form-urlencoded",
		header,
	)
	if err != nil {
		return nil, err
	}

	return g.decodeResponse(path, status, raw)
}

func (g *Gateway) get(ctx context.Context, path string) (map[string]any, error) {
	status, raw, err := g.transport.Get(ctx, path, g.apiHeaders())
	if err != nil {
		return nil, err
	}

	return g.decodeResponse(path, status, raw)
}

func (g *Gateway) apiHeaders() http.Header {
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+g.secretKey)
	header.Set("Accept", "application/json")
	if g.apiVersion != "" {
		header.Set("Stripe-Version", g.apiVersion)
	}

	return header
}

func (g *Gateway) decodeResponse(path string, status int, raw []byte) (map[string]any, error) {
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err == nil && decoded != nil {
		if errObj, ok := decoded["error"].(map[string]any); ok {
			message := driver.PickFrom(errObj, "message")
			if message == "" {
				message = "Stripe isteği başarısız oldu"
			}

			return nil, anadolupay.PaymentFailedError(message, map[string]any{
				"driver":    driverName,
				"errorType": driver.PickFrom(errObj, "type"),
				"errorCode": driver.PickFrom(errObj, "code"),
			})
		}

		if status >= 200 && status <= 299 {
			return decoded, nil
		}
	}

	scrubbed := anadolupay.ScrubBody(string(raw))
	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(driverName, path, status, scrubbed, nil)
	}

	return nil, anadolupay.UnreadableBody(driverName, path, scrubbed, nil)
}

func toStripeAmount(money anadolupay.Money) (int64, error) {
	currency := strings.ToUpper(money.Currency())
	minor := money.MinorUnits()

	if zeroDecimalCurrencies[currency] {
		if minor%100 != 0 {
			return 0, anadolupay.PaymentFailedError(
				fmt.Sprintf("Sıfır ondalıklı '%s' para birimi küsuratlı tutar kabul etmez", currency),
				map[string]any{"driver": driverName, "currency": currency},
			)
		}

		return minor / 100, nil
	}

	if threeDecimalCurrencies[currency] {
		return minor * 10, nil
	}

	return minor, nil
}

func fromStripeAmount(amount int64, currency string) anadolupay.Money {
	normalized := strings.ToUpper(currency)

	if zeroDecimalCurrencies[normalized] {
		return anadolupay.FromMinorUnits(amount*100, normalized)
	}

	if threeDecimalCurrencies[normalized] {
		return anadolupay.FromMinorUnits(amount/10, normalized)
	}

	return anadolupay.FromMinorUnits(amount, normalized)
}

func parseSignatureHeader(header string) (int64, []string) {
	var timestamp int64
	var signatures []string

	for _, segment := range strings.Split(header, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(segment), "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)

		switch key {
		case "t":
			if parsed, err := strconv.ParseInt(value, 10, 64); err == nil && parsed > 0 {
				timestamp = parsed
			}
		case "v1":
			if value != "" {
				signatures = append(signatures, value)
			}
		}
	}

	return timestamp, signatures
}

func headerValue(headers map[string]any, name string) string {
	target := strings.ToLower(name)

	for key, value := range headers {
		if strings.ToLower(key) != target {
			continue
		}

		switch typed := value.(type) {
		case string:
			return typed
		case []string:
			if len(typed) > 0 {
				return typed[0]
			}
		case []any:
			if len(typed) > 0 {
				return anadolupay.StringValue(typed[0])
			}
		}
	}

	return ""
}

func extractSessionID(data anadolupay.VerifyPaymentData) string {
	if fromOrder := data.OrderString("session_id"); fromOrder != "" {
		return fromOrder
	}

	fromPayload := driver.Pick(data.Payload, "session_id", "id")
	if strings.HasPrefix(fromPayload, "cs_") {
		return fromPayload
	}

	// Webhook event yükünde oturum nesnesi data.object altında bulunur.
	if eventData, ok := data.Payload["data"].(map[string]any); ok {
		if eventObj, ok := eventData["object"].(map[string]any); ok {
			if objectID := driver.PickFrom(eventObj, "id"); strings.HasPrefix(objectID, "cs_") {
				return objectID
			}
		}
	}

	return fromPayload
}

func extractPaymentIntentID(session map[string]any) string {
	switch typed := session["payment_intent"].(type) {
	case string:
		return typed
	case map[string]any:
		return driver.PickFrom(typed, "id")
	default:
		return ""
	}
}

func int64Field(record map[string]any, key string) (int64, bool) {
	raw, ok := record[key]
	if !ok || raw == nil {
		return 0, false
	}

	switch typed := raw.(type) {
	case float64:
		if math.Trunc(typed) != typed {
			return 0, false
		}

		return int64(typed), true
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	default:
		return 0, false
	}
}
