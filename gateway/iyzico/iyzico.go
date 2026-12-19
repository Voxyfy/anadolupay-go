// Package iyzico, iyzico ödeme geçidi sürücüsünü sunar.
//
// Bankaların aksine iyzico 3D Secure adımında form alanları değil,
// base64 kodlanmış hazır bir HTML sayfası döner. Sürücü onu çözer ve
// [anadolupay.PaymentResponse.HTMLContent] alanında verir.
//
// Her yanıt ve geri dönüş imzayla doğrulanır. İmza eşleşmezse
// [anadolupay.ErrInvalidSignature] sınıfında hata döner.
package iyzico

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/transport"
)

// Sürücünün uyduğu sözleşmeler derleme zamanında denetlenir.
//
// iyzico iptal (Canceller) sunmaz. İptal ile iade ayrı işlemlerdir ve
// iyzico yalnızca iade ucu verir.
var (
	_ anadolupay.Gateway            = (*Gateway)(nil)
	_ anadolupay.StatusQuerier      = (*Gateway)(nil)
	_ anadolupay.BinQuerier         = (*Gateway)(nil)
	_ anadolupay.InstallmentQuerier = (*Gateway)(nil)
)

// statusSuccess, iyzico'nun başarılı yanıt işaretidir.
const statusSuccess = "success"

// Config, [New] için yapılandırmadır.
type Config struct {
	// BaseURL, API kök adresidir (sandbox ya da üretim). Zorunlu.
	BaseURL string

	// APIKey ve SecretKey, iyzico panelinden alınır. Zorunlu.
	APIKey    string
	SecretKey string

	// Timeout, istek zaman aşımıdır. Verilmezse 30 saniye.
	Timeout time.Duration

	// HTTPClient verilirse istekler bu istemciyle atılır. Testlerde
	// httptest sunucusuna yönlendirmek ve üretimde bağlantı havuzunu
	// paylaşmak için kullanılır.
	HTTPClient *http.Client

	// Logger verilirse istek ve yanıt gövdeleri hassas veri
	// temizlendikten sonra Debug seviyesinde kaydedilir.
	Logger *slog.Logger

	// DisableSignatureValidation, imza doğrulamasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	// Yalnızca imzayı taklit edemeyen bir test kurulumunda açılmalı.
	// Kapatıldığında sahte bir geri dönüş bildirimini gerçeğinden
	// ayırmanın yolu kalmaz.
	DisableSignatureValidation bool

	// WebhookSignatureHeader, webhook imzasının okunacağı başlıktır.
	// Verilmezse x-iyz-signature-v3.
	WebhookSignatureHeader string

	// DefaultCallbackURL, CreatePaymentData.SuccessURL verilmediğinde
	// kullanılacak 3DS dönüş adresidir. Paketin diğer sürücüleri bu
	// adresi SuccessURL olarak alır. iyzico onu callbackUrl adıyla
	// bekler.
	DefaultCallbackURL string
}

// Gateway, iyzico ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	client             *client
	validator          *signatureValidator
	defaultCallbackURL string
}

// New, yapılandırmadan bir iyzico geçidi üretir. Zorunlu alanlardan
// biri eksikse hata döner. Eksik kimlik bilgisiyle kurulan bir geçit
// ilk ödemede anlaşılmaz bir yetkilendirme hatasıyla başarısız olur.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 3)

	if strings.TrimSpace(config.BaseURL) == "" {
		missing = append(missing, "BaseURL")
	}

	if strings.TrimSpace(config.APIKey) == "" {
		missing = append(missing, "APIKey")
	}

	if strings.TrimSpace(config.SecretKey) == "" {
		missing = append(missing, "SecretKey")
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"iyzico yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	return &Gateway{
		client: &client{
			apiKey:    config.APIKey,
			secretKey: config.SecretKey,
			transport: &transport.Client{
				Driver:     driverName,
				BaseURL:    config.BaseURL,
				Timeout:    config.Timeout,
				HTTPClient: config.HTTPClient,
				Logger:     config.Logger,
			},
		},
		validator: newSignatureValidator(
			config.SecretKey,
			config.WebhookSignatureHeader,
			!config.DisableSignatureValidation,
		),
		defaultCallbackURL: config.DefaultCallbackURL,
	}, nil
}

// CreatePayment, 3DS ödemeyi başlatır. Dönen yanıtın HTMLContent alanı
// doğrudan tarayıcıya basılabilir. [anadolupay.PaymentResponse.HTMLForm]
// bunu yapar.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	callbackURL := normalized.SuccessURL
	if callbackURL == "" {
		callbackURL = g.defaultCallbackURL
	}

	if callbackURL == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"iyzico için dönüş adresi gerekli: CreatePaymentData.SuccessURL ya da Config.DefaultCallbackURL tanımlayın",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	payload, err := initializePayload(normalized, callbackURL)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	response, err := g.client.post(ctx, "/payment/3dsecure/initialize", payload)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	if statusOf(response) != statusSuccess {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			errorMessageOf(response, "iyzico 3DS başlatma başarısız"),
			map[string]any{
				"driver":    driverName,
				"orderId":   normalized.OrderID,
				"errorCode": anadolupay.MapString(response, "errorCode"),
			},
		)
	}

	if err := g.validator.validateInitializeResponse(response); err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:     true,
		PaymentID:   anadolupay.MapString(response, "paymentId"),
		Raw:         response,
		HTMLContent: decode3DSHTML(response),
	}, nil
}

// Verify, 3DS dönüşünü veya webhook bildirimini doğrular.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if isWebhook(data.Payload) {
		return g.verifyWebhook(data)
	}

	return g.verifyCallback(ctx, data.Payload)
}

// verifyCallback, 3DS yönlendirme dönüşünü doğrular ve provizyonu
// tamamlar.
//
// İki adım da gereklidir. Doğrulamanın geçmesi paranın çekildiği
// anlamına gelmez, provizyon ayrıca reddedilebilir.
func (g *Gateway) verifyCallback(
	ctx context.Context,
	payload map[string]any,
) (anadolupay.VerificationResponse, error) {
	if err := g.validator.validateCallback(payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	normalized := normalizeCallbackStatus(payload)

	if !normalized.Success {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: normalized.PaymentID,
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": payload},
		}, nil
	}

	auth, err := g.client.post(
		ctx,
		"/payment/3dsecure/auth",
		authPayload(normalized.PaymentID, normalized.ConversationData),
	)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	raw := map[string]any{"callback": payload, "auth": auth}

	if statusOf(auth) != statusSuccess {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: normalized.PaymentID,
			Status:    anadolupay.VerificationFailed,
			Raw:       raw,
		}, nil
	}

	if err := g.validator.validateAuthResponse(auth); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	return anadolupay.VerificationResponse{
		Success:   true,
		PaymentID: normalized.PaymentID,
		Status:    anadolupay.VerificationSuccess,
		Raw:       raw,
	}, nil
}

// verifyWebhook, bildirimi imzasıyla doğrular.
func (g *Gateway) verifyWebhook(
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := g.validator.validateWebhook(data.Payload, data.Headers); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := strings.EqualFold(anadolupay.MapString(data.Payload, "status"), "SUCCESS")

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: anadolupay.MapString(data.Payload, "paymentId"),
		Status:    status,
		Raw:       data.Payload,
	}, nil
}

// Refund, tam veya kısmi iade yapar.
//
// iyzico'da tutar her zaman zorunludur. Paketin diğer sürücülerinde
// tutarı boş bırakmak "tamamını iade et" demektir. iyzico'da böyle bir
// uç yoktur ve price gönderilmezse istek reddedilir. Sözleşmeyi
// bozmamak için tutar verilmediğinde ödemenin tahsil edilen tutarı
// sorgulanıp o gönderilir.
//
// Kısmi iade yapılmış bir ödemede bu tutar kalan bakiyeden büyük
// olabilir ve iyzico işlemi reddeder. Bu bilinçli bir tercih. Fazla
// iade etmektense hata vermek doğrudur. Böyle bir ödemede tutarı açıkça
// verin.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	price, currency := "", ""

	if data.Amount != nil {
		price = data.Amount.DecimalString()
		currency = data.Amount.Currency()
	} else {
		var err error

		price, currency, err = g.paidPriceOf(ctx, data.PaymentID)
		if err != nil {
			return anadolupay.RefundResponse{}, err
		}
	}

	if override := data.MetaString("currency"); override != "" {
		currency = override
	}

	if currency == "" {
		currency = "TRY"
	}

	payload := compact(map[string]any{
		"locale":         pick(data.Metadata, "locale", "tr"),
		"conversationId": pick(data.Metadata, "conversation_id", data.PaymentID),
		"paymentId":      data.PaymentID,
		"price":          price,
		"currency":       strings.ToUpper(currency),
		"ip":             pick(data.Metadata, "ip", "127.0.0.1"),
		"reason":         data.Reason,
	})

	response, err := g.client.post(ctx, "/v2/payment/refund", payload)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	if statusOf(response) != statusSuccess {
		return anadolupay.RefundResponse{
			Success:      false,
			ErrorMessage: errorMessageOf(response, "iyzico iade işlemi başarısız"),
			Raw:          response,
		}, nil
	}

	if err := g.validator.validateRefundResponse(response); err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return anadolupay.RefundResponse{
		Success:  true,
		RefundID: anadolupay.MapString(response, "paymentId"),
		Raw:      response,
	}, nil
}

// paidPriceOf, ödemenin tahsil edilen tutarını ve para birimini
// /payment/detail ucundan okur.
func (g *Gateway) paidPriceOf(ctx context.Context, paymentID string) (string, string, error) {
	response, err := g.client.post(ctx, "/payment/detail", map[string]any{
		"locale":         "tr",
		"conversationId": paymentID,
		"paymentId":      paymentID,
	})
	if err != nil {
		return "", "", err
	}

	paid := anadolupay.MapString(response, "paidPrice")
	if paid == "" {
		paid = anadolupay.MapString(response, "price")
	}

	if statusOf(response) != statusSuccess || paid == "" {
		return "", "", anadolupay.PaymentFailedError(
			"iyzico iadesi tutar ister ve ödemenin tutarı okunamadı; RefundPaymentData.Amount alanını açıkça verin",
			map[string]any{"driver": driverName, "paymentId": paymentID},
		)
	}

	currency := anadolupay.MapString(response, "currency")
	if currency == "" {
		currency = "TRY"
	}

	amount, err := anadolupay.ParseDecimal(paid, currency)
	if err != nil {
		return "", "", err
	}

	return amount.DecimalString(), currency, nil
}

// Status, ödeme durumunu sorgular.
//
// iyzico sorguyu sipariş numarasıyla ya da kendi ödeme numarasıyla
// yapabilir. İkincisi için options["paymentId"] geçilir.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	payload := compact(map[string]any{
		"locale":                pick(options, "locale", "tr"),
		"conversationId":        orderID,
		"paymentConversationId": orderID,
		"paymentId":             anadolupay.MapString(options, "paymentId"),
	})

	response, err := g.client.post(ctx, "/payment/detail", payload)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if statusOf(response) != statusSuccess {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	status := anadolupay.StatusResponse{
		Found:           true,
		Status:          anadolupay.MapIyzicoStatus(anadolupay.MapString(response, "paymentStatus")),
		OrderID:         orderID,
		PaymentID:       anadolupay.MapString(response, "paymentId"),
		TransactionTime: anadolupay.MapString(response, "createdDate"),
		Raw:             response,
	}

	currency := anadolupay.MapString(response, "currency")
	if currency == "" {
		currency = "TRY"
	}

	if paid := anadolupay.MapString(response, "paidPrice"); paid != "" {
		if amount, err := anadolupay.ParseDecimal(paid, currency); err == nil {
			status.Amount = &amount
		}
	}

	if installment := anadolupay.MapString(response, "installment"); installment != "" {
		if count, err := strconv.Atoi(installment); err == nil {
			status.Installment = count
		}
	}

	if bin := anadolupay.MapString(response, "binNumber"); bin != "" {
		status.MaskedCardNumber = bin + "******"
	}

	return status, nil
}

// BinLookup, kartın ilk hanelerinden bankasını, markasını ve tipini
// sorgular.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	options map[string]any,
) (anadolupay.BinResponse, error) {
	response, err := g.client.post(ctx, "/payment/bin/check", map[string]any{
		"locale":         pick(options, "locale", "tr"),
		"conversationId": bin,
		"binNumber":      bin,
	})
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	if statusOf(response) != statusSuccess {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: anadolupay.MapString(response, "bankName"),
		Type:     cardTypeOf(anadolupay.MapString(response, "cardType")),
		Raw:      response,
	}

	if association := anadolupay.MapString(response, "cardAssociation"); association != "" {
		// "MASTER CARD" gibi değerler boşluksuz küçük harfe indirilir ki
		// marka adı sürücüler arasında tek biçimde taşınsın.
		result.Brand = strings.Join(strings.Fields(strings.ToLower(association)), "")
	}

	if commercial := anadolupay.MapString(response, "commercial"); commercial != "" {
		value := commercial == "1"
		result.Commercial = &value
	}

	return result, nil
}

// InstallmentOptions, taksit seçeneklerini sorgular. bin boş
// bırakılabilir. Verildiğinde iyzico karta özel oranları döndürür.
func (g *Gateway) InstallmentOptions(
	ctx context.Context,
	amount anadolupay.Money,
	bin string,
) ([]anadolupay.InstallmentOption, error) {
	conversationID := bin
	if conversationID == "" {
		conversationID = "installment"
	}

	payload := compact(map[string]any{
		"locale":         "tr",
		"conversationId": conversationID,
		"price":          amount.DecimalString(),
		"binNumber":      bin,
	})

	response, err := g.client.post(ctx, "/payment/iyzipos/installment", payload)
	if err != nil {
		return nil, err
	}

	if statusOf(response) != statusSuccess {
		return nil, nil
	}

	details, _ := response["installmentDetails"].([]any)

	options := make([]anadolupay.InstallmentOption, 0, len(details))

	for _, detail := range details {
		record, ok := detail.(map[string]any)
		if !ok {
			continue
		}

		bankName := anadolupay.MapString(record, "bankName")
		prices, _ := record["installmentPrices"].([]any)

		for _, price := range prices {
			priceRecord, ok := price.(map[string]any)
			if !ok {
				continue
			}

			count, err := strconv.Atoi(anadolupay.MapString(priceRecord, "installmentNumber"))
			if err != nil || count < 1 {
				continue
			}

			option := anadolupay.InstallmentOption{
				Count:    count,
				BankName: bankName,
				Raw:      priceRecord,
			}

			if total := anadolupay.MapString(priceRecord, "totalPrice"); total != "" {
				if money, err := anadolupay.ParseDecimal(total, amount.Currency()); err == nil {
					option.TotalPrice = &money
				}
			}

			if monthly := anadolupay.MapString(priceRecord, "installmentPrice"); monthly != "" {
				if money, err := anadolupay.ParseDecimal(monthly, amount.Currency()); err == nil {
					option.MonthlyPrice = &money
				}
			}

			options = append(options, option)
		}
	}

	return options, nil
}

// isWebhook, gelen verinin webhook bildirimi mi 3DS dönüşü mü olduğunu
// belirler. İkisi aynı uca gelebilir ve imza şemaları farklıdır.
func isWebhook(payload map[string]any) bool {
	_, hasEventType := payload["iyziEventType"]
	_, hasReference := payload["iyziReferenceCode"]

	return hasEventType || hasReference
}

func statusOf(response map[string]any) string {
	return strings.ToLower(anadolupay.MapString(response, "status"))
}

func errorMessageOf(response map[string]any, fallback string) string {
	if message := anadolupay.MapString(response, "errorMessage"); message != "" {
		return message
	}

	return fallback
}

// decode3DSHTML, threeDSHtmlContent alanını çözer. Alan base64
// kodlanmış bir HTML belgesidir. Çözülemezse boş dizgi döner ve ham
// yanıt Raw içinde korunduğu için veri kaybolmaz.
func decode3DSHTML(response map[string]any) string {
	encoded := anadolupay.MapString(response, "threeDSHtmlContent")
	if encoded == "" {
		return ""
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}

	return string(decoded)
}

// cardTypeOf, iyzico kart tipini paketin ortak karşılığına çevirir.
func cardTypeOf(cardType string) string {
	switch strings.ToUpper(cardType) {
	case "CREDIT_CARD":
		return anadolupay.CardTypeCredit
	case "DEBIT_CARD":
		return anadolupay.CardTypeDebit
	case "PREPAID_CARD":
		return anadolupay.CardTypePrepaid
	default:
		return ""
	}
}
