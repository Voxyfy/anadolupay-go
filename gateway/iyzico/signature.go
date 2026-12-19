package iyzico

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
)

// İmzalanan alanlar ve sıraları. Sıra uca göre değişir ve sabittir.
// Bir alanın yerini değiştirmek imzayı sessizce bozar.
var (
	// callbackFields, 3DS dönüşünde imzalanan alanlardır.
	callbackFields = []string{"conversationData", "conversationId", "mdStatus", "paymentId", "status"}

	// initializeFields, /payment/3dsecure/initialize yanıtında
	// imzalanan alanlardır.
	initializeFields = []string{"paymentId", "conversationId"}

	// authFields, /payment/3dsecure/auth ve /payment/auth yanıtlarında
	// imzalanan alanlardır.
	authFields = []string{"paymentId", "currency", "basketId", "conversationId", "paidPrice", "price"}

	// refundFields, /payment/refund yanıtında imzalanan alanlardır.
	refundFields = []string{"paymentId", "price", "currency", "conversationId"}
)

// priceFields, tutar biçiminde olan ve imzaya girmeden önce
// normalleştirilmesi gereken alanlardır.
var priceFields = map[string]bool{"price": true, "paidPrice": true}

// defaultWebhookSignatureHeader, webhook imzasının taşındığı başlıktır.
const defaultWebhookSignatureHeader = "x-iyz-signature-v3"

// signatureValidator, iyzico'nun iki imza şemasını doğrular.
//
// İkisi de HMAC-SHA256 üretip sonucu onaltılık kodlar, ama imzalanan
// dizgiyi farklı kurar.
//
//  1. Yanıt ve callback imzası. İlgili alanlar iki nokta (":") ile
//     birleştirilir ve gizli anahtar yalnızca HMAC anahtarı olarak
//     kullanılır, veriye eklenmez.
//
//  2. Webhook imzası. Gizli anahtar hem HMAC anahtarıdır hem de
//     imzalanan dizginin başına eklenir. Alanlar ayraçsız birleştirilir.
//
// Tutar alanlarındaki sondaki sıfırlar imzadan önce atılır. iyzico
// "10.50" değerini "10.5" olarak imzalar.
type signatureValidator struct {
	secretKey string
	enabled   bool
	header    string
	param     string
}

func newSignatureValidator(secretKey, header string, enabled bool) *signatureValidator {
	if header == "" {
		header = defaultWebhookSignatureHeader
	}

	return &signatureValidator{
		secretKey: secretKey,
		enabled:   enabled,
		header:    strings.ToLower(header),
		param:     "signature",
	}
}

// sign, alan değerlerini iki nokta ile birleştirip HMAC-SHA256 (hex)
// üretir.
func (v *signatureValidator) sign(values []string) string {
	return hmacHex(v.secretKey, strings.Join(values, ":"))
}

func (v *signatureValidator) validateCallback(payload map[string]any) error {
	return v.assertMatches(
		v.sign(collect(payload, callbackFields)),
		v.payloadSignature(payload),
		map[string]any{"scope": "callback"},
	)
}

func (v *signatureValidator) validateInitializeResponse(response map[string]any) error {
	return v.assertMatches(
		v.sign(collect(response, initializeFields)),
		v.payloadSignature(response),
		map[string]any{"scope": "initialize"},
	)
}

func (v *signatureValidator) validateAuthResponse(response map[string]any) error {
	return v.assertMatches(
		v.sign(collect(response, authFields)),
		v.payloadSignature(response),
		map[string]any{"scope": "auth"},
	)
}

func (v *signatureValidator) validateRefundResponse(response map[string]any) error {
	return v.assertMatches(
		v.sign(collect(response, refundFields)),
		v.payloadSignature(response),
		map[string]any{"scope": "refund"},
	)
}

// validateWebhook, bildirimi imza başlığıyla doğrular.
//
// iyzico bildirim biçimine göre iki farklı alan dizisi kullanır. Ödeme
// bildirimlerinde paymentId, ortak ödeme sayfası (HPP) bildirimlerinde
// ayrıca token yer alır.
func (v *signatureValidator) validateWebhook(payload map[string]any, headers map[string]any) error {
	if !v.enabled {
		return nil
	}

	incoming := headerValue(headers, v.header)
	if incoming == "" {
		return anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason": "missing_signature",
			"header": v.header,
		})
	}

	eventType := anadolupay.MapString(payload, "iyziEventType")
	status := anadolupay.MapString(payload, "status")
	conversationID := anadolupay.MapString(payload, "paymentConversationId")
	token := anadolupay.MapString(payload, "token")

	var message string

	if token != "" {
		// HPP bildirimlerinde token alanı bulunur ve imzaya dâhildir.
		message = v.secretKey + eventType +
			anadolupay.MapString(payload, "iyziPaymentId") + token + conversationID + status
	} else {
		message = v.secretKey + eventType +
			anadolupay.MapString(payload, "paymentId") + conversationID + status
	}

	return v.assertMatches(
		hmacHex(v.secretKey, message),
		incoming,
		map[string]any{"scope": "webhook", "eventType": eventType},
	)
}

func (v *signatureValidator) assertMatches(expected, incoming string, context map[string]any) error {
	if !v.enabled {
		return nil
	}

	if incoming == "" {
		context["reason"] = "missing_signature"

		return anadolupay.InvalidSignatureError(driverName, context)
	}

	// Sabit süreli karşılaştırma. İmzayı bayt bayt sızdıran bir
	// karşılaştırma, saldırganın doğru imzayı deneyerek bulmasına
	// olanak verir.
	if subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) != 1 {
		context["reason"] = "signature_mismatch"

		return anadolupay.InvalidSignatureError(driverName, context)
	}

	return nil
}

func (v *signatureValidator) payloadSignature(payload map[string]any) string {
	return anadolupay.MapString(payload, v.param)
}

// collect, imzaya girecek alan değerlerini sırasıyla toplar. Eksik
// alanlar boş dizgi olur. iyzico da eksik alanı böyle değerlendirir.
func collect(payload map[string]any, fields []string) []string {
	values := make([]string, len(fields))

	for index, field := range fields {
		value := anadolupay.MapString(payload, field)

		if priceFields[field] {
			value = normalizePrice(value)
		}

		values[index] = value
	}

	return values
}

// normalizePrice, tutarı iyzico'nun imzada kullandığı biçime getirir.
// Sondaki sıfırlar atılır ama en az bir ondalık hane korunur.
// "10.50" => "10.5", "10.00" => "10.0", "10" => "10".
func normalizePrice(price string) string {
	if !strings.Contains(price, ".") {
		return price
	}

	trimmed := strings.TrimRight(price, "0")

	if strings.HasSuffix(trimmed, ".") {
		return trimmed + "0"
	}

	return trimmed
}

// headerValue, başlığı ada duyarsız okur. Değer dizi olabilir. HTTP
// başlıkları çok değerlidir ve çağıran taraf http.Header'ı olduğu gibi
// geçirebilir.
func headerValue(headers map[string]any, name string) string {
	for key, value := range headers {
		if !strings.EqualFold(key, name) {
			continue
		}

		switch typed := value.(type) {
		case []string:
			if len(typed) > 0 {
				return typed[0]
			}

		case []any:
			if len(typed) > 0 {
				return anadolupay.StringValue(typed[0])
			}

		default:
			return anadolupay.StringValue(value)
		}
	}

	return ""
}

func hmacHex(key, message string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(message))

	return hex.EncodeToString(mac.Sum(nil))
}
