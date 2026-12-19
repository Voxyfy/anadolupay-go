// Package vakifkatilim, Vakıf Katılım sanal POS (BOA) sürücüsünü sunar.
//
// Kuveyt Türk ile aynı imza algoritmasını kullanır ama istek şeması ve
// uçları farklıdır. İşlem tipi gövdede değil URL'in son parçasındadır
// (.../ThreeDModelPayGate, .../DrawBack). PHP ve Node sürümlerinde de bu
// iki sürücü ortak taban sınıf olmadan ayrı tutuluyor. Şemalar
// birleştirilebilecek kadar yakın değil.
//
// # İmza
//
//	HashData = sha1_b64(MerchantId + MerchantOrderId + Amount + OkUrl +
//	           FailUrl + UserName + sha1_b64(şifre))
//
// Tutarlar kuruş cinsindendir, gövde ISO-8859-1 ile kodlanır ve başarı
// ölçütü ResponseCode alanının "00" olmasıdır.//
// # Kodlama sınırı
//
// Gövde ISO-8859-1 ile kodlanır ve bu kodlama Türkçe ı, İ, ş, Ş, ğ, Ğ
// harflerini taşımaz. O karakterler soru işaretine dönüşür. Kart sahibi
// adı ve adres alanlarında bu görünür.
//
// Kodlama PHP ve Node sürümlerinden birebir taşındı. Türkçe bir banka
// için bu seçim şüpheli duruyor. Doğrusunun ISO-8859-9 olup olmadığı
// gerçek terminale karşı ölçülmedi. Ölçüm yapıldığında değiştirilmesi
// gerekebilir.
package vakifkatilim

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"log/slog"
	"net/http"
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
	_ anadolupay.Gateway             = (*Gateway)(nil)
	_ anadolupay.Canceller           = (*Gateway)(nil)
	_ anadolupay.StatusQuerier       = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer       = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
)

const (
	driverName = "vakif-katilim"

	// successCode, bankanın başarılı işlem kodudur.
	successCode = "00"

	// apiVersion, BOA API sürümüdür.
	apiVersion = "1.0.0"

	// encoding, istek ve yanıt gövdelerinin kodlamasıdır.
	encoding = charset.Latin1
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, CustomerID, Username ve Password üye işyeri
	// bilgileridir. Dördü de zorunludur.
	MerchantID string
	CustomerID string
	Username   string
	Password   string

	// SubMerchantID, alt üye işyeri numarasıdır. Verilmezse "0".
	SubMerchantID string

	// PaymentAPIURL, uçların kök adresidir. İşlem adı adrese eklenir.
	// Zorunlu.
	PaymentAPIURL string

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Vakıf Katılım sanal POS geçididir. Eşzamanlı kullanıma
// uygundur.
type Gateway struct {
	merchantID    string
	customerID    string
	username      string
	password      string
	subMerchantID string
	transport     *transport.Client
}

// New, yapılandırmadan bir Vakıf Katılım geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 5)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"CustomerID", config.CustomerID},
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
			"Vakıf Katılım yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	subMerchantID := config.SubMerchantID
	if subMerchantID == "" {
		subMerchantID = "0"
	}

	return &Gateway{
		merchantID:    config.MerchantID,
		customerID:    config.CustomerID,
		username:      config.Username,
		password:      config.Password,
		subMerchantID: subMerchantID,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   encoding,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde banka form alanları değil hazır bir HTML sayfası
// döner.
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

	currency, err := normalized.Amount.NumericCurrency()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	successURL, err := driver.RequireURL(driverName, normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	failURL := normalized.FailURL
	if failURL == "" {
		failURL = successURL
	}

	amount := normalized.Amount.MinorUnitsString()

	request := enrollRequest{
		MerchantID:          g.merchantID,
		CustomerID:          g.customerID,
		UserName:            g.username,
		SubMerchantID:       g.subMerchantID,
		APIVersion:          apiVersion,
		HashPassword:        sha1Base64(g.password),
		TransactionSecurity: "3",
		InstallmentCount:    installmentField(normalized),
		Amount:              amount,
		DisplayAmount:       amount,
		FECCurrencyCode:     currency,
		MerchantOrderID:     normalized.OrderID,
		OkURL:               successURL,
		FailURL:             failURL,
	}

	// 3D Host modelinde kart bilgileri banka sayfasında toplanır.
	if normalized.Model != anadolupay.Model3DHost {
		card, err := driver.RequireCard(driverName, normalized)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		request.CardHolderName = card.HolderName
		request.CardNumber = card.Number
		request.CardExpireDateYear = card.ExpireYearShort()
		request.CardExpireDateMonth = card.ExpireMonth
		request.CardCVV2 = card.CVV
	}

	request.HashData = g.hashData(normalized.OrderID, amount, successURL, failURL)

	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	html, err := g.transport.PostXMLRaw(ctx, "/ThreeDModelPayGate", document, nil)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return anadolupay.PaymentResponse{
		Success:     html != "",
		PaymentID:   normalized.OrderID,
		HTMLContent: html,
		Raw:         map[string]any{"html_length": len(html)},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
//
// Vakıf Katılım ön provizyonu yalnızca 3D'siz modelde destekler.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// Verify, banka dönüşünü doğrular ve provizyonu tamamlar.
//
// Vakıf Katılım dönüşte doğrulanacak bir imza göndermez. Güvenlik
// dönüşün bankadan geldiğinin ayrı bir provizyon isteğiyle teyit
// edilmesine dayanır.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if driver.Pick(data.Payload, "ResponseCode") != successCode {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	orderID := orderIDOf(data.Payload)
	amount := driver.Pick(data.Payload, "Amount")
	installment := driver.Pick(data.Payload, "InstallmentCount")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return anadolupay.VerificationResponse{}, err
	} else if ok {
		expectedAmount := orderMoney.MinorUnitsString()
		if err := driver.AssertOrderFieldMatches(driverName, "Amount", expectedAmount, amount); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		amount = expectedAmount
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		expectedInstallment := installmentField(anadolupay.CreatePaymentData{Installment: orderInstallment})
		if err := driver.AssertOrderFieldMatches(driverName, "InstallmentCount", expectedInstallment, installment); err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		installment = expectedInstallment
	}

	if installment == "" {
		installment = "0"
	}

	okURL := driver.Pick(data.Payload, "OkUrl")
	failURL := driver.Pick(data.Payload, "FailUrl")

	request := provisionRequest{
		MerchantID:    g.merchantID,
		CustomerID:    g.customerID,
		UserName:      g.username,
		SubMerchantID: g.subMerchantID,
		OkURL:         okURL,
		FailURL:       failURL,
		APIVersion:    apiVersion,
		AdditionalData: additionalData{
			List: additionalDataList{
				Item: additionalDataItem{Key: "MD", Data: driver.Pick(data.Payload, "MD")},
			},
		},
		InstallmentCount:    installment,
		Amount:              amount,
		MerchantOrderID:     orderID,
		TransactionSecurity: "3",
	}

	request.HashData = g.hashData(orderID, amount, okURL, failURL)

	provision, err := g.post(ctx, "ThreeDModelProvisionGate", request)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "ResponseCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "OrderId")
	if paymentID == "" {
		paymentID = orderID
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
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

	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := data.Amount.MinorUnitsString()

	request := saleRequest{
		MerchantID:          g.merchantID,
		CustomerID:          g.customerID,
		UserName:            g.username,
		SubMerchantID:       g.subMerchantID,
		APIVersion:          apiVersion,
		HashPassword:        sha1Base64(g.password),
		MerchantOrderID:     data.OrderID,
		InstallmentCount:    installmentField(data),
		Amount:              amount,
		FECCurrencyCode:     currency,
		CurrencyCode:        currency,
		TransactionSecurity: "1",
		CardNumber:          card.Number,
		CardExpireDateYear:  card.ExpireYearShort(),
		CardExpireDateMonth: card.ExpireMonth,
		CardCVV2:            card.CVV,
		CardHolderName:      card.HolderName,
	}

	request.HashData = g.hashData(data.OrderID, amount, "", "")

	operation := "Non3DPayGate"
	if data.PreAuthorization {
		operation = "PreAuthorizaten"
	}

	response, err := g.post(ctx, operation, request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, tam veya kısmi iade yapar.
//
// Bankanın kendi işlem numarası metadata["remote_order_id"] ile
// verilmelidir.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	operation := "DrawBack"
	if data.Amount != nil {
		operation = "PartialDrawBack"
	}

	response, err := g.post(ctx, operation, g.reversalRequest(data))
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
	response, err := g.post(ctx, "SaleReversal", g.reversalRequest(data))
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

func (g *Gateway) reversalRequest(data anadolupay.RefundPaymentData) reversalRequest {
	amount := ""
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	request := reversalRequest{
		MerchantID:      g.merchantID,
		CustomerID:      g.customerID,
		UserName:        g.username,
		SubMerchantID:   g.subMerchantID,
		HashPassword:    sha1Base64(g.password),
		MerchantOrderID: data.PaymentID,
		OrderID:         data.MetaString("remote_order_id"),
		Amount:          amount,
	}

	request.HashData = g.hashData(data.PaymentID, amount, "", "")

	return request
}

// Capture, ön provizyonu tahsile dönüştürür.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	amount := "0"
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	request := captureRequest{
		MerchantID:        g.merchantID,
		CustomerID:        g.customerID,
		UserName:          g.username,
		SubMerchantID:     g.subMerchantID,
		HashPassword:      sha1Base64(g.password),
		MerchantOrderID:   data.OrderID,
		OrderID:           data.MetaString("remote_order_id"),
		CustomerIPAddress: data.ClientIP(),
		Amount:            amount,
	}

	request.HashData = g.hashData(data.OrderID, amount, "", "")

	response, err := g.post(ctx, "PreAuthorizatenClose", request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.post(ctx, "SelectOrderByMerchantOrderId", g.inquiryRequest(orderID))
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if driver.Pick(response, "ResponseCode") != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	order := orderContract(response)

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           anadolupay.MapBoaStatus(driver.Pick(order, "LastOrderStatus", "OrderStatus")),
		OrderID:          orderID,
		PaymentID:        driver.Pick(order, "OrderId", "ProvisionNumber"),
		TransactionTime:  driver.Pick(order, "OrderDate", "TransactionDate"),
		MaskedCardNumber: driver.Pick(order, "MaskedPAN", "MaskedCardNumber"),
		Raw:              response,
	}

	// BOA tutarları kuruş cinsinden bildirir.
	if minor, err := strconv.ParseInt(strings.TrimSpace(driver.Pick(order, "FEC", "Amount")), 10, 64); err == nil {
		amount := anadolupay.FromMinorUnits(minor, "TRY")
		result.Amount = &amount
	}

	if count, err := strconv.Atoi(driver.Pick(order, "InstallmentCount")); err == nil {
		result.Installment = count
	}

	return result, nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.post(ctx, "SelectOrder", g.inquiryRequest(orderID))
}

func (g *Gateway) inquiryRequest(orderID string) inquiryRequest {
	request := inquiryRequest{
		MerchantID:      g.merchantID,
		CustomerID:      g.customerID,
		UserName:        g.username,
		SubMerchantID:   g.subMerchantID,
		MerchantOrderID: orderID,
	}

	request.HashData = g.hashData(orderID, "", "", "")

	return request
}

// post, isteği işlem adının eklendiği uca gönderir.
//
// İşlem tipi gövdede değil adresin son parçasında taşınıyor. Taban
// adrese POST etmek bankadan işlemin bulunamadığı yanıtını aldırır.
func (g *Gateway) post(ctx context.Context, operation string, request any) (map[string]any, error) {
	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return nil, err
	}

	return g.transport.PostXML(ctx, "/"+operation, document, nil)
}

// hashData, isteklerin imzasını üretir. Şifre önce tek başına özetlenir,
// sonucu ikinci özete girer.
func (g *Gateway) hashData(orderID, amount, okURL, failURL string) string {
	return sha1Base64(g.merchantID + orderID + amount + okURL + failURL +
		g.username + sha1Base64(g.password))
}

func sha1Base64(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return strconv.Itoa(data.Installments())
	}

	return "0"
}

// orderContract, sorgu yanıtından sipariş kaydını çıkarır.
func orderContract(response map[string]any) map[string]any {
	data, ok := response["VPosOrderData"].(map[string]any)
	if !ok {
		return nil
	}

	order, _ := data["OrderContract"].(map[string]any)

	return order
}

func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "MerchantOrderId", "OrderId")
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "ResponseCode") == successCode

	paymentID := driver.Pick(response, "OrderId")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "ResponseMessage")
		result.ErrorCode = driver.Pick(response, "ResponseCode")
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "ResponseCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "OrderId")
	} else {
		result.ErrorMessage = driver.Pick(response, "ResponseMessage")
	}

	return result
}
