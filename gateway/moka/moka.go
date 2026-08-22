// Package moka, Moka United ödeme geçidi sürücüsünü sunar.
//
// # Kimlik doğrulama
//
// Her istek kimlik bilgilerini bir PaymentDealerAuthentication bloğunda
// taşır. Bloktaki CheckKey isteğe göre değişmez; sabit bir kimlik
// anahtarıdır, istek imzası değil.
//
// # 3D dönüşünün tuhaflığı
//
// Moka ödemenin başarılı olup olmadığını ayrı bir alanda bildirmez.
// Ödeme başlatıldığında dönen CodeForHash değerinin sonuna T (başarılı)
// veya F (başarısız) eklenip sha256'sı alınır ve sonuç dönüşte hashValue
// olarak gönderilir. Dönüşteki resultCode başarılı işlemlerde boş gelir.
//
// Bunun pratik sonucu şu: CodeForHash ödeme başlatılırken saklanmalı ve
// doğrulama sırasında geri verilmelidir.
//
//	response, err := gateway.CreatePayment(ctx, data)
//	codeForHash := anadolupay.MapString(response.Raw, "code_for_hash")
//	// codeForHash'i siparişle birlikte saklayın
//
//	verification, err := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
//		Payload: callbackBody,
//		Order:   map[string]any{"code_for_hash": codeForHash},
//	})
//
// Tutarlar ondalık sayı olarak gönderilir, para birimi ISO kodu değil
// Moka'nın kendi kısaltmasıdır (TL).
package moka

import (
	"context"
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
	_ anadolupay.Gateway             = (*Gateway)(nil)
	_ anadolupay.Canceller           = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.BinQuerier          = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
	_ anadolupay.WebhookAcknowledger = (*Gateway)(nil)
)

// reasonExternal, API üzerinden yapılan iptal/iade sebebidir.
const reasonExternal = 2

// Config, [New] için yapılandırmadır.
type Config struct {
	// DealerCode, Username ve Password Moka panelinden alınır. Üçü de
	// zorunludur.
	DealerCode string
	Username   string
	Password   string

	// BaseURL, API kök adresidir. Zorunlu.
	BaseURL string

	// RedirectType, 3D dönüşünün biçimini belirler (Moka'nın kendi
	// numaralandırması). Sıfır değeri Moka'nın varsayılanıdır.
	RedirectType int

	// PoolPayment, havuz ödemesi kullanılıp kullanılmayacağını bildirir.
	PoolPayment bool

	// Software, Moka'ya bildirilen yazılım adıdır; verilmezse
	// "anadolupay".
	Software string

	// DisableHashVerification, dönüş hash'inin doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	// Moka'da bu doğrulamayı kapatmak ayrıca ödeme sonucunu okumayı da
	// anlamsızlaştırır: sonuç yalnızca hash'ten okunabiliyor.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Moka ödeme geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	dealerCode   string
	username     string
	password     string
	redirectType int
	poolPayment  bool
	software     string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir Moka geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"DealerCode", config.DealerCode},
		{"Username", config.Username},
		{"Password", config.Password},
		{"BaseURL", config.BaseURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Moka yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	software := config.Software
	if software == "" {
		software = "anadolupay"
	}

	return &Gateway{
		dealerCode:   config.DealerCode,
		username:     config.Username,
		password:     config.Password,
		redirectType: config.RedirectType,
		poolPayment:  config.PoolPayment,
		software:     software,
		verifyHash:   !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.BaseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde Moka bir yönlendirme adresi döner; form POST edilmez.
// Yanıtın Raw alanındaki code_for_hash değeri saklanmalıdır — dönüş
// sonucunu okumanın tek yolu odur.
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

	request, err := g.paymentRequest(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	redirectURL, err := driver.RequireURL(driverName, normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	request["ReturnHash"] = 1
	request["RedirectUrl"] = redirectURL
	request["RedirectType"] = g.redirectType

	response, err := g.post(ctx, "/PaymentDealer/DoDirectPaymentThreeD", request, defaultWrapper)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	url := driver.Pick(response, "Url")
	codeForHash := driver.Pick(response, "CodeForHash")

	if url == "" || codeForHash == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Moka 3D ödeme bağlantısı alınamadı",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	raw := make(map[string]any, len(response)+1)
	for key, value := range response {
		raw[key] = value
	}

	// CodeForHash saklanmalıdır; dönüş sonucunu doğrulamanın tek yolu.
	raw["code_for_hash"] = codeForHash

	return anadolupay.PaymentResponse{
		Success:     true,
		PaymentID:   normalized.OrderID,
		RedirectURL: url,
		Raw:         raw,
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan çekim yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	request, err := g.paymentRequest(data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	response, err := g.post(ctx, "/PaymentDealer/DoDirectPayment", request, defaultWrapper)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// paymentRequest, ortak ödeme isteği gövdesini kurar.
func (g *Gateway) paymentRequest(data anadolupay.CreatePaymentData) (map[string]any, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return nil, err
	}

	installment := 0
	if data.Installments() > 1 {
		installment = data.Installments()
	}

	request := map[string]any{
		"CardHolderFullName": card.HolderName,
		"CardNumber":         card.Number,
		"ExpMonth":           card.ExpireMonth,
		"ExpYear":            card.ExpireYearLong(),
		"CvcNumber":          card.CVV,
		"Amount":             amountValue(data.Amount),
		"Currency":           mokaCurrency(data.Amount.Currency()),
		// Peşin satışta 0 gönderilir; taksit 2-12 arasındadır.
		"InstallmentNumber": installment,
		"ClientIP":          data.ClientIP(),
		"OtherTrxCode":      data.OrderID,
		"IsPoolPayment":     driver.Flag(g.poolPayment),
		"IsPreAuth":         driver.Flag(data.PreAuthorization),
		"IsTokenized":       "0",
		"Software":          g.software,
	}

	if buyer := buyerInformation(data.Customer); len(buyer) > 0 {
		request["BuyerInformation"] = buyer
	}

	return request, nil
}

// buyerInformation, alıcı bilgisini kurar. Moka bunu zorunlu tutmaz ama
// ihtilaf hâlinde ister; boş alanlar hiç gönderilmez.
func buyerInformation(customer map[string]any) map[string]string {
	fields := map[string]string{
		"BuyerFullName":  anadolupay.MapString(customer, "name"),
		"BuyerEmail":     anadolupay.MapString(customer, "email"),
		"BuyerGsmNumber": anadolupay.MapString(customer, "phone"),
		"BuyerAddress":   anadolupay.MapString(customer, "address"),
	}

	buyer := make(map[string]string, len(fields))

	for key, value := range fields {
		if value != "" {
			buyer[key] = value
		}
	}

	return buyer
}

// Verify, 3D dönüşünü doğrular.
//
// CodeForHash dönüşte gelmediği için sipariş bağlamından alınır; onsuz
// ödeme sonucu okunamaz.
func (g *Gateway) Verify(
	_ context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	codeForHash := data.OrderString("code_for_hash")
	if codeForHash == "" {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"Moka dönüşü için Order[\"code_for_hash\"] zorunludur; ödeme sonucu yalnızca bu değerden üretilen hash ile okunabilir",
			map[string]any{"driver": driverName},
		)
	}

	incoming := driver.Pick(data.Payload, "hashValue")

	approved := incoming != "" && secureEqual(resultHash(codeForHash, "T"), incoming)
	declined := incoming != "" && secureEqual(resultHash(codeForHash, "F"), incoming)

	// Hash iki geçerli değerden birine uymuyorsa yük değiştirilmiştir.
	if g.verifyHash && !approved && !declined {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": driver.Pick(data.Payload, "OtherTrxCode"),
		})
	}

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	// trxCode, iptal ve iade işlemlerinde kullanılacak numaradır.
	paymentID := driver.Pick(data.Payload, "trxCode")
	if paymentID == "" {
		paymentID = driver.Pick(data.Payload, "OtherTrxCode")
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload},
	}, nil
}

// Refund, iade talebi oluşturur.
//
// Dikkat: bu bir iade talebidir, iadeyi anında gerçekleştirmez. Moka
// yanıtta RefundRequestId döner ve ödemenin durumu hemen değişmez.
// Aynı gün içinde parayı geri vermek için [Gateway.Cancel] kullanılmalı.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := reference(data.PaymentID, virtualPosOrderID(data.Metadata))

	if data.Amount != nil {
		request["Amount"] = amountValue(*data.Amount)
	}

	response, err := g.post(ctx, "/PaymentDealer/DoCreateRefundRequest", request, defaultWrapper)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Cancel, aynı gün yapılabilen iptaldir ve işlemi anında geri alır.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := reference(data.PaymentID, virtualPosOrderID(data.Metadata))

	ip := data.MetaString("ip")
	if ip == "" {
		ip = "127.0.0.1"
	}

	request["ClientIP"] = ip
	request["VoidRefundReason"] = reasonExternal

	response, err := g.post(ctx, "/PaymentDealer/DoVoid", request, defaultWrapper)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Capture, ön provizyonu satışa dönüştürür.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	request := reference(data.OrderID, virtualPosOrderID(data.Metadata))
	request["ClientIP"] = data.ClientIP()

	if data.Amount != nil {
		request["Amount"] = amountValue(*data.Amount)
	}

	response, err := g.post(ctx, "/PaymentDealer/DoCapture", request, defaultWrapper)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Status, ödeme durumunu sorgular.
//
// Moka'da durum iki alanın birleşimidir: PaymentStatus işlemin ne
// olduğunu (ön provizyon, ödeme, iptal, iade), TrxStatus ise başarılı
// olup olmadığını söyler. İkisi ayrı okunursa başarısız bir ödeme
// "ödendi" görünür.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.post(
		ctx,
		"/PaymentDealer/GetDealerPaymentTrxDetailList",
		reference(orderID, ""),
		defaultWrapper,
	)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	detail, ok := response["PaymentDetail"].(map[string]any)
	if !ok || len(detail) == 0 {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	currency := isoCurrency(driver.Pick(detail, "CurrencyCode"))

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           mapStatus(detail),
		OrderID:          orderID,
		PaymentID:        driver.Pick(detail, "DealerPaymentId"),
		TransactionTime:  driver.Pick(detail, "PaymentDate"),
		MaskedCardNumber: maskedCard(detail),
		ErrorMessage:     driver.Pick(detail, "ResultMessage"),
		Raw:              response,
	}

	if code := driver.Pick(detail, "OtherTrxCode"); code != "" {
		result.OrderID = code
	}

	if amount, err := anadolupay.ParseDecimal(driver.Pick(detail, "Amount"), currency); err == nil {
		result.Amount = &amount
	}

	if refunded, err := anadolupay.ParseDecimal(driver.Pick(detail, "RefAmount"), currency); err == nil {
		result.RefundedAmount = &refunded
	}

	if count, err := strconv.Atoi(driver.Pick(detail, "InstallmentNumber")); err == nil {
		result.Installment = count
	}

	return result, nil
}

// OrderHistory, ödemeye ait işlem kayıtlarını döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.post(
		ctx,
		"/PaymentDealer/GetDealerPaymentTrxDetailList",
		reference(orderID, ""),
		defaultWrapper,
	)
}

// BinLookup, kartın ilk hanelerinden bankasını ve tipini sorgular. Moka
// kartın ilk sekiz hanesini bekler.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	_ map[string]any,
) (anadolupay.BinResponse, error) {
	response, err := g.post(
		ctx,
		"/PaymentDealer/GetBankCardInformation",
		map[string]any{"BinNumber": bin},
		binWrapper,
	)
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	bankName := driver.Pick(response, "BankName")
	if bankName == "" {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: bankName,
		Brand:    driver.Pick(response, "CardType"),
		Raw:      response,
	}

	// Moka CreditCard / DebitCard döner; paketin karşılığı credit/debit.
	if creditType := driver.Pick(response, "CreditType"); creditType != "" {
		result.Type = strings.ToLower(strings.ReplaceAll(strings.ToLower(creditType), "card", ""))
	}

	if category := driver.Pick(response, "ProductCategory"); category != "" {
		commercial := strings.EqualFold(category, "ticari")
		result.Commercial = &commercial
	}

	return result, nil
}

// WebhookAcknowledgement, Moka'nın bildirimi kapatmak için beklediği
// gövdeyi döndürür. Başka bir gövde gelirse bildirimi iki kez daha
// tekrarlar.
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

// mapStatus, PaymentStatus ve TrxStatus alanlarını tek bir duruma
// indirger.
func mapStatus(detail map[string]any) anadolupay.OrderStatus {
	// Başarısız bir işlem, tipi ne olursa olsun başarısızdır.
	if driver.Pick(detail, "TrxStatus") == "2" {
		return anadolupay.StatusFailed
	}

	return anadolupay.MapMokaStatus(driver.Pick(detail, "PaymentStatus"))
}

// reference, işlem referansını kurar.
//
// Moka'nın kendi numarası (VirtualPosOrderId) varsa o kullanılır, yoksa
// satıcının sipariş numarası. Biçime bakıp tahmin edilmez: verilen değer
// satıcının numarası sayılır, Moka'nın kodu ayrıca
// metadata["virtual_pos_order_id"] ile bildirilir.
func reference(id, virtualPosOrderID string) map[string]any {
	if virtualPosOrderID != "" {
		return map[string]any{"VirtualPosOrderId": virtualPosOrderID, "OtherTrxCode": ""}
	}

	return map[string]any{"VirtualPosOrderId": "", "OtherTrxCode": id}
}

func virtualPosOrderID(metadata map[string]any) string {
	return anadolupay.MapString(metadata, "virtual_pos_order_id")
}

func (g *Gateway) mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := isApproved(response)

	paymentID := driver.Pick(response, "VirtualPosOrderId")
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
		result.ErrorCode = driver.Pick(response, "ResultCode")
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
		result.RefundID = driver.Pick(response, "VirtualPosOrderId", "RefundRequestId")
	} else {
		result.ErrorMessage = errorMessage(response)
	}

	return result
}

// isApproved, bankanın işlemi onaylayıp onaylamadığını bildirir.
func isApproved(response map[string]any) bool {
	approved, _ := response["IsSuccessful"].(bool)

	return approved
}

func errorMessage(response map[string]any) string {
	return driver.Pick(response, "ResultMessage", "ResultCode")
}

func maskedCard(detail map[string]any) string {
	first := driver.Pick(detail, "CardNumberFirstSix")
	last := driver.Pick(detail, "CardNumberLastFour")

	if first == "" || last == "" {
		return ""
	}

	return first + "******" + last
}

// amountValue, tutarı Moka'nın beklediği ondalık sayı olarak kodlar.
//
// json.Number kullanılır, float64 değil: kayan noktaya çevirmek tutarı
// ikili gösterim artıklarına açar ve büyük tutarlarda bilimsel gösterime
// kayma riski taşır. json.Number değeri gövdeye olduğu gibi, tırnaksız
// yazar.
func amountValue(money anadolupay.Money) json.Number {
	return json.Number(money.NaturalString())
}

// mokaCurrency, para birimini Moka'nın kısaltmasına çevirir.
func mokaCurrency(currency string) string {
	code := upper(currency)

	if code == "TRY" {
		return "TL"
	}

	return code
}

// isoCurrency, Moka'nın kısaltmasını ISO koduna çevirir.
func isoCurrency(currency string) string {
	code := upper(currency)

	switch code {
	case "TL", "":
		return "TRY"
	default:
		return code
	}
}

func upper(value string) string { return strings.ToUpper(value) }
