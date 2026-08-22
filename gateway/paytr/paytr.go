// Package paytr, PayTR ödeme kuruluşu sürücüsünü sunar.
//
// PayTR bir banka değil ödeme kuruluşudur: tüm bankaların kartlarını
// tek entegrasyonla kabul eder. Protokolü form kodlu istekler ve JSON
// yanıtlar üzerine kuruludur.
//
// # İmza
//
// Her istek paytr_token alanıyla imzalanır:
//
//	paytr_token = base64(hmac_sha256(ilgili alanlar + merchant_salt, merchant_key))
//
// İmzaya giren alanlar ve sıraları uca göre değişir ve sabittir. Bu
// sürücüde imzalanan dizgi her uç için alan alan, adlarıyla kurulur;
// alanların bir haritadan sırasıyla okunmasına dayanmaz. Go'da harita
// gezinme sırası rastgeledir ve buna dayanan bir imza çağrıdan çağrıya
// değişerek işlemleri rastgele reddettirirdi.
package paytr

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
// PayTR iptal (void) işlemi sunmaz: gün sonu öncesi bile olsa tek
// seçenek iadedir. Bu yüzden Canceller uygulanmaz.
var (
	_ anadolupay.Gateway             = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.BinQuerier          = (*Gateway)(nil)
	_ anadolupay.InstallmentQuerier  = (*Gateway)(nil)
	_ anadolupay.WebhookAcknowledger = (*Gateway)(nil)
)

// DefaultBaseURL, PayTR'nin ödeme API kökü.
const DefaultBaseURL = "https://www.paytr.com"

const driverName = "paytr"

// Config, [New] için yapılandırmadır. Alan adları PayTR'nin kendi
// adlandırmasını izler.
type Config struct {
	// MerchantID, MerchantKey ve MerchantSalt PayTR panelinden alınır.
	// Üçü de zorunludur.
	MerchantID   string
	MerchantKey  string
	MerchantSalt string

	// BaseURL verilmezse [DefaultBaseURL] kullanılır.
	BaseURL string

	// Gateway3DURL, 3D akışında müşteri tarayıcısının formu POST
	// edeceği adrestir. Verilmezse BaseURL + "/odeme" kullanılır.
	Gateway3DURL string

	// TestMode, isteklere test ve hata ayıklama işaretlerini ekler.
	TestMode bool

	// DisableHashVerification, geri dönüş imzasının doğrulanmasını
	// kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	// Kapatıldığında sahte bir bildirimi gerçeğinden ayırmanın yolu
	// kalmaz; yalnızca imzayı taklit edemeyen test kurulumlarında
	// açılmalıdır.
	DisableHashVerification bool

	// Lang, PayTR'ye bildirilen arayüz dilidir ("tr" ya da "en").
	// Ödeme verisinde dil belirtilmişse o öncelenir.
	Lang string

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, PayTR ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantID   string
	merchantKey  string
	merchantSalt string
	gateway3DURL string
	testMode     bool
	verifyHash   bool
	lang         string
	transport    *transport.Client
}

// New, yapılandırmadan bir PayTR geçidi üretir. Zorunlu alanlardan biri
// eksikse hata döner: eksik kimlik bilgisiyle kurulan bir geçit ilk
// ödemede anlaşılmaz bir imza hatasıyla başarısız olur.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 3)

	if strings.TrimSpace(config.MerchantID) == "" {
		missing = append(missing, "MerchantID")
	}

	if strings.TrimSpace(config.MerchantKey) == "" {
		missing = append(missing, "MerchantKey")
	}

	if strings.TrimSpace(config.MerchantSalt) == "" {
		missing = append(missing, "MerchantSalt")
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"PayTR yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	baseURL := strings.TrimRight(config.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	gateway3DURL := config.Gateway3DURL
	if gateway3DURL == "" {
		gateway3DURL = baseURL + "/odeme"
	}

	lang := strings.ToLower(config.Lang)
	if lang != "en" {
		lang = "tr"
	}

	return &Gateway{
		merchantID:   config.MerchantID,
		merchantKey:  config.MerchantKey,
		merchantSalt: config.MerchantSalt,
		gateway3DURL: gateway3DURL,
		testMode:     config.TestMode,
		verifyHash:   !config.DisableHashVerification,
		lang:         lang,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    baseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde müşteri tarayıcısının PayTR'ye POST edeceği imzalı
// form alanları döner; kart alanları da bu forma dâhildir, yani kart
// verisi satıcı sunucusundan geçer. 3D'siz modelde (ModelNonSecure)
// istek doğrudan sunucudan atılır ve sonuç eş zamanlı döner.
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

	fields, err := g.paymentFields(normalized, true)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	successURL, err := requireURL(normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	failURL := normalized.FailURL
	if failURL == "" {
		failURL = successURL
	}

	fields["merchant_ok_url"] = successURL
	fields["merchant_fail_url"] = failURL
	fields["paytr_token"] = g.paymentToken(fields)

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: fields,
		Raw:        map[string]any{"formFields": fields},
	}, nil
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
// Sahtecilik sorumluluğu bu modelde satıcıda kalır.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	fields, err := g.paymentFields(data, false)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	fields["paytr_token"] = g.paymentToken(fields)

	response, err := g.transport.PostForm(ctx, "/odeme", fields)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	approved := pick(response, "status") == "success"

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: data.OrderID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = pick(response, "reason", "err_msg")
		result.ErrorCode = pick(response, "err_no")
	}

	return result, nil
}

// Verify, PayTR bildirimini doğrular.
//
// PayTR provizyonu kendisi tamamlar; bu yüzden 3D dönüşünden sonra ayrı
// bir provizyon isteği yoktur. Doğrulama imza kontrolünden ve durum
// okumasından oluşur.
func (g *Gateway) Verify(
	_ context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if g.verifyHash && !g.checkCallbackHash(data.Payload) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": pick(data.Payload, "merchant_oid"),
		})
	}

	approved := pick(data.Payload, "status") == "success"

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: pick(data.Payload, "merchant_oid"),
		Status:    status,
		Raw:       data.Payload,
	}, nil
}

// checkCallbackHash, bildirim imzasını doğrular.
//
// İmzalanan dizgi ödeme isteğindekinden farklıdır:
//
//	merchant_oid + merchant_salt + status + total_amount
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := pick(payload, "hash")
	if incoming == "" {
		return false
	}

	expected := g.sign(
		pick(payload, "merchant_oid") +
			g.merchantSalt +
			pick(payload, "status") +
			pick(payload, "total_amount"),
	)

	// Sabit süreli karşılaştırma: imzayı bayt bayt sızdıran bir
	// karşılaştırma, saldırganın doğru imzayı deneyerek bulmasına
	// olanak verir.
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

// Refund, tam veya kısmi iade yapar.
//
// Tutar verilmezse sıfır gönderilir; PayTR bunu tam iade olarak
// değerlendirir.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	amount := "0.00"
	if data.Amount != nil {
		amount = data.Amount.DecimalString()
	}

	fields := map[string]string{
		"merchant_id":   g.merchantID,
		"merchant_oid":  data.PaymentID,
		"return_amount": amount,
	}

	fields["paytr_token"] = g.sign(g.merchantID + data.PaymentID + amount + g.merchantSalt)

	response, err := g.transport.PostForm(ctx, "/odeme/iade", fields)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	approved := pick(response, "status") == "success"

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = pick(response, "merchant_oid")
	} else {
		result.ErrorMessage = pick(response, "err_msg")
	}

	return result, nil
}

// Status, sipariş durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	fields := map[string]string{
		"merchant_id":  g.merchantID,
		"merchant_oid": orderID,
	}

	fields["paytr_token"] = g.sign(g.merchantID + orderID + g.merchantSalt)

	response, err := g.transport.PostForm(ctx, "/odeme/durum", fields)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if pick(response, "status") != "success" {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:           true,
		OrderID:         orderID,
		TransactionTime: pick(response, "payment_date"),
		Raw:             response,
	}

	// PayTR sorgu yanıtlarında tutarları kuruş cinsinden bildirir.
	refunded := minorUnits(pick(response, "returned_amount"))
	if refunded > 0 {
		amount := anadolupay.FromMinorUnits(refunded, "TRY")
		result.RefundedAmount = &amount
	}

	if total := minorUnits(pick(response, "total_amount", "payment_amount")); total != 0 {
		amount := anadolupay.FromMinorUnits(total, "TRY")
		result.Amount = &amount
	}

	// Eşleme saf bir kod aramasından fazlası: iade edilmiş bir sipariş
	// PayTR tarafında hâlâ "success" bildirir, iade yalnızca
	// returned_amount alanından anlaşılır. Bu yüzden sözlük yerine
	// burada, bir arada değerlendiriliyor.
	switch pick(response, "payment_status") {
	case "success":
		if result.RefundedAmount != nil {
			result.Status = anadolupay.StatusRefunded
		} else {
			result.Status = anadolupay.StatusPaid
		}
	case "failed":
		result.Status = anadolupay.StatusFailed
	case "waiting":
		result.Status = anadolupay.StatusPending
	default:
		result.Status = anadolupay.StatusUnknown
	}

	return result, nil
}

// BinLookup, kartın ilk hanelerinden bankasını, markasını ve tipini
// sorgular.
//
// Bu uç farklı bir imza şeması kullanır: BIN öne, üye işyeri numarası
// arkaya gelir.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	_ map[string]any,
) (anadolupay.BinResponse, error) {
	fields := map[string]string{
		"merchant_id": g.merchantID,
		"bin_number":  bin,
	}

	fields["paytr_token"] = g.sign(bin + g.merchantID + g.merchantSalt)

	response, err := g.transport.PostForm(ctx, "/odeme/api/bin-detail", fields)
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	if pick(response, "status") != "success" {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: pick(response, "bankName", "bank_name"),
		Brand:    strings.ToLower(pick(response, "brand", "schema")),
		Type:     strings.ToLower(pick(response, "cardType", "card_type")),
		Raw:      response,
	}

	if commercial := pick(response, "businessCard"); commercial != "" {
		value := commercial == "1"
		result.Commercial = &value
	}

	return result, nil
}

// InstallmentOptions, taksit oranlarını sorgular ve müşterinin ödeyeceği
// tutarları hesaplar.
//
// PayTR tutar değil komisyon oranı döner; toplam tutar oran uygulanarak
// bulunur. bin dikkate alınmaz: bu uç tüm kartlar için geçerli oran
// tablosunu döndürür.
func (g *Gateway) InstallmentOptions(
	ctx context.Context,
	amount anadolupay.Money,
	_ string,
) ([]anadolupay.InstallmentOption, error) {
	requestID, err := randomString(16)
	if err != nil {
		return nil, err
	}

	fields := map[string]string{
		"merchant_id": g.merchantID,
		"request_id":  requestID,
	}

	fields["paytr_token"] = g.sign(g.merchantID + requestID + g.merchantSalt)

	response, err := g.transport.PostForm(ctx, "/odeme/taksit-oranlari", fields)
	if err != nil {
		return nil, err
	}

	rates, ok := response["oranlar"].(map[string]any)
	if !ok {
		return nil, nil
	}

	options := make([]anadolupay.InstallmentOption, 0, len(rates))

	for rawCount, rawRate := range rates {
		count, err := strconv.Atoi(rawCount)
		if err != nil || count < 1 {
			continue
		}

		commission, err := strconv.ParseFloat(anadolupay.StringValue(rawRate), 64)
		if err != nil {
			continue
		}

		total := roundHalfUp(float64(amount.MinorUnits()) * (1 + commission/100))
		monthly := roundHalfUp(float64(total) / float64(count))

		totalPrice := amount.WithAmount(total)
		monthlyPrice := amount.WithAmount(monthly)
		rate := commission

		options = append(options, anadolupay.InstallmentOption{
			Count:          count,
			TotalPrice:     &totalPrice,
			MonthlyPrice:   &monthlyPrice,
			CommissionRate: &rate,
			Raw:            map[string]any{"rate": rawRate},
		})
	}

	return options, nil
}

// WebhookAcknowledgement, PayTR'nin bildirimi kapatmak için beklediği
// gövdeyi döndürür.
//
// PayTR bildirimin işlendiğini yalnızca düz metin "OK" yanıtıyla kabul
// eder; başka bir gövde dönerse bildirimi saatlerce yeniden gönderir.
func (g *Gateway) WebhookAcknowledgement(handled bool) string {
	if handled {
		return "OK"
	}

	return ""
}

// WebhookAcknowledgementContentType, onay gövdesinin içerik tipidir.
func (g *Gateway) WebhookAcknowledgementContentType() string {
	return "text/plain"
}

// paymentFields, ödeme isteğinin ortak alanlarını kurar.
func (g *Gateway) paymentFields(
	data anadolupay.CreatePaymentData,
	secure bool,
) (map[string]string, error) {
	card, err := data.ResolvedCard()
	if err != nil {
		return nil, err
	}

	if card == nil {
		return nil, anadolupay.PaymentFailedError(
			"PayTR ödemeleri için kart bilgisi zorunludur",
			map[string]any{"driver": driverName, "orderId": data.OrderID, "model": string(data.Model)},
		)
	}

	installment := 0
	if data.Installments() > 1 {
		installment = data.Installments()
	}

	basket, err := g.basket(data)
	if err != nil {
		return nil, err
	}

	lang := g.lang
	if strings.EqualFold(data.Lang, "en") {
		lang = "en"
	} else if data.Lang != "" {
		lang = "tr"
	}

	return map[string]string{
		"merchant_id":       g.merchantID,
		"user_ip":           data.ClientIP(),
		"merchant_oid":      data.OrderID,
		"email":             anadolupay.MapString(data.Customer, "email"),
		"payment_amount":    data.Amount.DecimalString(),
		"installment_count": strconv.Itoa(installment),
		"currency":          payTRCurrency(data.Amount.Currency()),
		"non_3d":            boolFlag(!secure),
		"sync_mode":         boolFlag(!secure),
		"user_name":         anadolupay.MapString(data.Customer, "name"),
		"user_address":      anadolupay.MapString(data.Customer, "address"),
		"user_phone":        pickMap(data.Customer, "phone", "gsm_number"),
		"test_mode":         boolFlag(g.testMode),
		"debug_on":          boolFlag(g.testMode),
		"client_lang":       lang,
		"user_basket":       basket,
		"payment_type":      "card",
		"cc_owner":          card.HolderName,
		"card_number":       card.Number,
		"expiry_month":      card.ExpireMonth,
		"expiry_year":       card.ExpireYearShort(),
		"cvv":               card.CVV,
	}, nil
}

// paymentTokenFields, ödeme imzasına giren alanların sırasıdır. Sıra
// PayTR tarafından sabitlenmiştir; değiştirmek imzayı bozar.
var paymentTokenFields = []string{
	"merchant_id",
	"user_ip",
	"merchant_oid",
	"email",
	"payment_amount",
	"payment_type",
	"installment_count",
	"currency",
	"test_mode",
	"non_3d",
}

// paymentToken, ödeme isteğinin paytr_token imzasını üretir.
func (g *Gateway) paymentToken(fields map[string]string) string {
	var builder strings.Builder

	for _, field := range paymentTokenFields {
		builder.WriteString(fields[field])
	}

	builder.WriteString(g.merchantSalt)

	return g.sign(builder.String())
}

// basket, sepet içeriğini PayTR'nin beklediği base64 JSON biçimine
// çevirir. Metadata'da sepet verilmemişse tek satırlık bir sepet
// üretilir; PayTR alanı boş bırakılmasına izin vermez.
func (g *Gateway) basket(data anadolupay.CreatePaymentData) (string, error) {
	items, ok := data.Metadata["basket"].([]any)

	if !ok || len(items) == 0 {
		items = []any{
			[]any{"Sipariş " + data.OrderID, data.Amount.DecimalString(), 1},
		}
	}

	encoded, err := json.Marshal(items)
	if err != nil {
		return "", anadolupay.PaymentFailedError(
			"PayTR sepeti kodlanamadı",
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	return base64.StdEncoding.EncodeToString(encoded), nil
}

// sign, PayTR imzasını üretir: base64(hmac_sha256(value, merchant_key)).
func (g *Gateway) sign(value string) string {
	mac := hmac.New(sha256.New, []byte(g.merchantKey))
	mac.Write([]byte(value))

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// payTRCurrency, para birimini PayTR'nin adlandırmasına çevirir: TRY
// yerine TL bekler.
func payTRCurrency(currency string) string {
	code := strings.ToUpper(currency)

	if code == "TRY" {
		return "TL"
	}

	return code
}

func boolFlag(value bool) string {
	if value {
		return "1"
	}

	return "0"
}

// minorUnits, PayTR'nin kuruş cinsinden bildirdiği tutarı okur.
func minorUnits(value string) int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}

	return parsed
}

// roundHalfUp, komisyon hesabında yarım yukarı yuvarlar. Kesme
// kullanılsa taksitli tutar müşteri lehine bir kuruş eksik çıkar ve
// toplam taksitler ile genel toplam ayrışır.
func roundHalfUp(value float64) int64 {
	if value < 0 {
		return int64(value - 0.5)
	}

	return int64(value + 0.5)
}

// pick, yanıt kaydından alanı harf büyüklüğüne duyarsız okur.
// Sağlayıcılar dönüş alan adlarının harf düzenini belgeledikleriyle
// tutarlı kullanmayabiliyor.
func pick(payload map[string]any, keys ...string) string {
	lowered := make(map[string]string, len(payload))

	for key, value := range payload {
		if value == nil {
			continue
		}

		switch value.(type) {
		case map[string]any, []any:
			continue
		}

		lowered[strings.ToLower(key)] = anadolupay.StringValue(value)
	}

	for _, key := range keys {
		if value := lowered[strings.ToLower(key)]; value != "" {
			return value
		}
	}

	return ""
}

// pickMap, müşteri kaydından sırayla denenen alanlardan ilk dolu olanı
// döndürür.
func pickMap(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := anadolupay.MapString(record, key); value != "" {
			return value
		}
	}

	return ""
}

func requireURL(value, field string) (string, error) {
	if value == "" {
		return "", anadolupay.PaymentFailedError(
			"PayTR ödemeleri için "+field+" zorunludur",
			map[string]any{"driver": driverName, "field": field},
		)
	}

	return value, nil
}

// randomString, imzaya girmeyen ama istek başına tekil olması gereken
// değerler için rastgele dizgi üretir.
func randomString(length int) (string, error) {
	buffer := make([]byte, (length+1)/2)

	if _, err := rand.Read(buffer); err != nil {
		return "", anadolupay.PaymentFailedError(
			"PayTR isteği için rastgele değer üretilemedi",
			map[string]any{"driver": driverName},
		)
	}

	return strings.ToUpper(hex.EncodeToString(buffer))[:length], nil
}
