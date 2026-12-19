// Package kuveytpos, Kuveyt Türk sanal POS (BOA / TDV2.0) sürücüsünü
// sunar.
//
// Akış iki noktada standart akıştan ayrılır.
//
//  1. 3D adımında bankaya XML gönderilir ve banka POST edilecek form
//     alanları yerine doğrudan tarayıcıya basılacak bir HTML sayfası
//     döner.
//  2. Dönüşte gelen AuthenticationResponse alanı URL kodlanmış bir XML
//     belgesidir. Önce çözülür, sonra provizyon isteği yapılır.
//
// # İmza
//
//	HashData = sha1_b64(MerchantId + MerchantOrderId + Amount + OkUrl +
//	           FailUrl + UserName + sha1_b64(şifre))
//
// Şifrenin önce tek başına özetlenip sonucun ikinci özete girmesi kolay
// atlanıyor. Atlandığında her istek imza hatası verir.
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
package kuveytpos

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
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
//
// Ön provizyon sunulmaz. Kuveyt Türk'ün TDV2.0 akışında bu paketin
// karşılayabileceği bir ön provizyon ucu yok.
var (
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.Canceller     = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
)

const (
	driverName = "kuveytturk"

	// successCode, bankanın başarılı işlem kodudur.
	successCode = "00"

	// apiVersion, BOA API sürümüdür.
	apiVersion = "TDV2.0.0"

	// encoding, istek ve yanıt gövdelerinin kodlamasıdır.
	encoding = charset.Latin1
)

// currencies, Kuveyt Türk'ün beklediği dört haneli para birimi
// kodlarıdır.
var currencies = map[string]string{
	"TRY": "0949",
	"USD": "0840",
	"EUR": "0978",
}

// cardTypes, kart markası adlarıdır.
var cardTypes = map[string]string{
	"visa":       "Visa",
	"mastercard": "MasterCard",
	"troy":       "Troy",
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, CustomerID, Username ve Password üye işyeri
	// bilgileridir. Password, imzaya giren değerdir. Dördü de
	// zorunludur.
	MerchantID string
	CustomerID string
	Username   string
	Password   string

	// PaymentAPIURL, ödeme uçlarının kök adresidir. İşlem adı adrese
	// eklenir. Zorunlu.
	PaymentAPIURL string

	// QueryAPIURL, durum sorgusu, iade ve iptal servisinin kök
	// adresidir. Bu işlemler için zorunlu.
	QueryAPIURL string

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Kuveyt Türk sanal POS geçididir. Eşzamanlı kullanıma
// uygundur.
type Gateway struct {
	merchantID string
	customerID string
	username   string
	password   string

	payment *transport.Client
	query   *transport.Client
}

// New, yapılandırmadan bir Kuveyt Türk geçidi üretir.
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
			"Kuveyt Türk yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	newClient := func(baseURL string) *transport.Client {
		return &transport.Client{
			Driver:     driverName,
			BaseURL:    baseURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   encoding,
		}
	}

	return &Gateway{
		merchantID: config.MerchantID,
		customerID: config.CustomerID,
		username:   config.Username,
		password:   config.Password,
		payment:    newClient(config.PaymentAPIURL),
		query:      newClient(config.QueryAPIURL),
	}, nil
}

// CreatePayment, ödemeyi başlatır.
//
// 3D modellerinde banka form alanları değil hazır bir HTML sayfası
// döner. Yanıtın HTMLContent alanı doğrudan tarayıcıya yazılabilir.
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

	request, err := g.enrollRequest(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	html, err := g.payment.PostXMLRaw(ctx, "/ThreeDModelPayGate", document, nil)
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

func (g *Gateway) enrollRequest(data anadolupay.CreatePaymentData) (enrollRequest, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return enrollRequest{}, err
	}

	currency, err := currencyCode(data.Amount.Currency())
	if err != nil {
		return enrollRequest{}, err
	}

	successURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return enrollRequest{}, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	billing, _ := anadolupay.MapRecord(data.Customer, "billing_address")
	amount := data.Amount.MinorUnitsString()

	channel := anadolupay.MapString(data.Customer, "payment_channel")
	if channel == "" {
		channel = "03"
	}

	countryCode := anadolupay.MapString(data.Customer, "gsm_number_cc")
	if countryCode == "" {
		countryCode = "90"
	}

	request := enrollRequest{
		MerchantID:          g.merchantID,
		CustomerID:          g.customerID,
		UserName:            g.username,
		APIVersion:          apiVersion,
		TransactionType:     "Sale",
		TransactionSecurity: "3",
		InstallmentCount:    installmentField(data),
		Amount:              amount,
		// DisplayAmount, Amount ile aynı olmalıdır.
		DisplayAmount:   amount,
		CurrencyCode:    currency,
		MerchantOrderID: data.OrderID,
		OkURL:           successURL,
		FailURL:         failURL,
		DeviceData: deviceData{
			ClientIP:      data.ClientIP(),
			DeviceChannel: channel,
		},
		CardHolderData: cardHolderData{
			BillAddrCity:     pickAddress(billing, data.Customer, "city", "city"),
			BillAddrCountry:  pickAddress(billing, data.Customer, "country", "country"),
			BillAddrLine1:    pickAddress(billing, data.Customer, "address", "address"),
			BillAddrPostCode: pickAddress(billing, data.Customer, "zip_code", "zipCode"),
			BillAddrState:    anadolupay.MapString(billing, "state"),
			Email:            anadolupay.MapString(data.Customer, "email"),
			MobilePhone: mobilePhone{
				CountryCode: countryCode,
				Subscriber:  driver.PickFrom(data.Customer, "gsm_number", "phone"),
			},
		},
		CardHolderName:      card.HolderName,
		CardType:            cardTypes[strings.ToLower(card.Type)],
		CardNumber:          card.Number,
		CardExpireDateYear:  card.ExpireYearShort(),
		CardExpireDateMonth: card.ExpireMonth,
		CardCVV2:            card.CVV,
	}

	request.HashData = g.hashData(g.merchantID, data.OrderID, amount, successURL, failURL)

	return request, nil
}

// Verify, banka dönüşünü çözer ve provizyonu tamamlar.
//
// Dönüşteki AuthenticationResponse alanı URL kodlanmış bir XML
// belgesidir. Form gövdesi zaten kodluyken içeriği bir kez daha
// kodlanmış hâlde gelir.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	encoded := driver.Pick(data.Payload, "AuthenticationResponse")
	if encoded == "" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	decoded, err := url.QueryUnescape(encoded)
	if err != nil {
		return anadolupay.VerificationResponse{}, anadolupay.PaymentFailedError(
			"Kuveyt Türk dönüşündeki AuthenticationResponse çözümlenemedi",
			map[string]any{"driver": driverName},
		)
	}

	authentication, err := bankxml.Decode([]byte(decoded), charset.UTF8)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if driver.Pick(authentication, "ResponseCode") != successCode {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(authentication),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": authentication},
		}, nil
	}

	provision, err := g.provision(ctx, authentication, data)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "ResponseCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := orderIDOf(provision)
	if paymentID == "" {
		paymentID = orderIDOf(authentication)
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": authentication, "provision": provision},
	}, nil
}

// provision, 3D doğrulaması sonrası provizyon isteğini gönderir.
func (g *Gateway) provision(
	ctx context.Context,
	payload map[string]any,
	data anadolupay.VerifyPaymentData,
) (map[string]any, error) {
	message, _ := payload["VPosMessage"].(map[string]any)

	clientIP := driver.Pick(message, "CustomerIPAddress")
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}

	installment := driver.Pick(message, "InstallmentCount")
	amount := driver.Pick(message, "Amount")
	currency := driver.Pick(message, "CurrencyCode")
	orderID := driver.Pick(message, "MerchantOrderId")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return nil, err
	} else if ok {
		expectedAmount := orderMoney.MinorUnitsString()
		if err := driver.AssertOrderFieldMatches(driverName, "Amount", expectedAmount, amount); err != nil {
			return nil, err
		}

		amount = expectedAmount
	}

	if orderCurrency := data.OrderString("currency"); orderCurrency != "" {
		expectedCurrency, err := currencyCode(orderCurrency)
		if err != nil {
			return nil, err
		}

		if err := driver.AssertOrderFieldMatches(driverName, "CurrencyCode", expectedCurrency, currency); err != nil {
			return nil, err
		}

		currency = expectedCurrency
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		expectedInstallment := installmentField(anadolupay.CreatePaymentData{Installment: orderInstallment})
		if err := driver.AssertOrderFieldMatches(driverName, "InstallmentCount", expectedInstallment, installment); err != nil {
			return nil, err
		}

		installment = expectedInstallment
	}

	if installment == "" {
		installment = "0"
	}

	security := driver.Pick(message, "TransactionSecurity")
	if security == "" {
		security = "3"
	}

	request := provisionRequest{
		MerchantID:        g.merchantID,
		CustomerID:        g.customerID,
		UserName:          g.username,
		APIVersion:        apiVersion,
		CustomerIPAddress: clientIP,
		AdditionalData: additionalData{
			Data: additionalDataItem{Key: "MD", Data: driver.Pick(payload, "MD")},
		},
		TransactionType:     "Sale",
		InstallmentCount:    installment,
		Amount:              amount,
		DisplayAmount:       amount,
		CurrencyCode:        currency,
		MerchantOrderID:     orderID,
		TransactionSecurity: security,
	}

	// Provizyon imzasında dönüş adresleri yer almaz.
	request.HashData = g.hashData(g.merchantID, orderID, amount, "", "")

	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return nil, err
	}

	return g.payment.PostXML(ctx, "/ThreeDModelProvisionGate", document, nil)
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

	currency, err := currencyCode(data.Amount.Currency())
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := data.Amount.MinorUnitsString()

	request := saleRequest{
		MerchantID:          g.merchantID,
		CustomerID:          g.customerID,
		UserName:            g.username,
		APIVersion:          apiVersion,
		TransactionType:     "Sale",
		TransactionSecurity: "1",
		MerchantOrderID:     data.OrderID,
		Amount:              amount,
		DisplayAmount:       amount,
		CurrencyCode:        currency,
		InstallmentCount:    installmentField(data),
		CardHolderName:      card.HolderName,
		CardNumber:          card.Number,
		CardExpireDateYear:  card.ExpireYearShort(),
		CardExpireDateMonth: card.ExpireMonth,
		CardCVV2:            card.CVV,
	}

	request.HashData = g.hashData(g.merchantID, data.OrderID, amount, "", "")

	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	response, err := g.payment.PostXML(ctx, "/ThreeDModelProvisionGate", document, nil)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	approved := driver.Pick(response, "ResponseCode") == successCode

	paymentID := driver.Pick(response, "OrderId", "MerchantOrderId")
	if paymentID == "" {
		paymentID = data.OrderID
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

	return result, nil
}

// Refund, tam veya kısmi iade yapar.
//
// Tutar verilirse kısmi iade ucu, verilmezse tam iade ucu kullanılır.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	operation := "DrawBack"
	if data.Amount != nil {
		operation = "PartialDrawback"
	}

	response, err := g.postQuery(ctx, operation, g.reversalEnvelope(operation, data))
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Cancel, gün sonu kapanmadan önce işlemi iptal eder.
//
// Kuveyt Türk iptali sipariş numarasıyla değil kendi referanslarıyla
// eşler. Bunlar ödeme yanıtından saklanıp metadata ile verilmelidir.
// remote_order_id, ref_ret_num, transaction_id, auth_code.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	response, err := g.postQuery(ctx, "SaleReversal", g.reversalEnvelope("SaleReversal", data))
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// Status, sipariş durumunu sorgular.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	currencyName := driver.Pick(options, "currency")
	if currencyName == "" {
		currencyName = "TRY"
	}

	currency, err := currencyCode(currencyName)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	message := vposMessage{
		MerchantID:      g.merchantID,
		CustomerID:      g.customerID,
		UserName:        g.username,
		APIVersion:      apiVersion,
		TransactionType: "GetMerchantOrderDetail",
		Amount:          "0",
		DisplayAmount:   "0",
		CancelAmount:    "0",
		MerchantOrderID: orderID,
		CurrencyCode:    currency,

		TransactionSecurity: 1,
	}

	message.HashData = g.hashData(g.merchantID, orderID, "0", "", "")

	body := envelope{
		IsFromExternalNetwork: true,
		CustomerID:            g.customerID,
		MailOrTelephoneOrder:  true,
		Amount:                "0",
		MerchantID:            g.merchantID,
		MerchantOrderID:       orderID,
		OrderID:               driver.Pick(options, "remote_order_id"),
		VPosMessage:           message,
	}

	response, err := g.postQuery(ctx, "GetMerchantOrderDetail", body)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	order := orderContract(response)
	if order == nil {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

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

// reversalEnvelope, iade ve iptal isteğinin zarfını kurar.
func (g *Gateway) reversalEnvelope(operation string, data anadolupay.RefundPaymentData) envelope {
	amount := "0"
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	currency := "0949"
	if data.Amount != nil {
		if code, err := currencyCode(data.Amount.Currency()); err == nil {
			currency = code
		}
	}

	message := vposMessage{
		MerchantID:          g.merchantID,
		CustomerID:          g.customerID,
		UserName:            g.username,
		APIVersion:          apiVersion,
		TransactionType:     operation,
		Amount:              amount,
		DisplayAmount:       amount,
		CancelAmount:        amount,
		MerchantOrderID:     data.PaymentID,
		CurrencyCode:        currency,
		TransactionSecurity: 1,
	}

	message.HashData = g.hashData(g.merchantID, data.PaymentID, amount, "", "")

	return envelope{
		IsFromExternalNetwork: true,
		CustomerID:            g.customerID,
		MailOrTelephoneOrder:  true,
		Amount:                amount,
		MerchantID:            g.merchantID,
		OrderID:               data.MetaString("remote_order_id"),
		RRN:                   data.MetaString("ref_ret_num"),
		Stan:                  data.MetaString("transaction_id"),
		ProvisionNumber:       data.MetaString("auth_code"),
		VPosMessage:           message,
	}
}

// postQuery, BOA sorgu servisine JSON istek gönderir.
//
// Bilinen sınır. Bu uç bir WCF basicHttpBinding servisi olarak ölçüldü ve
// JSON gövdeyi "415 Unsupported Media Type" ile reddettiği doğrulandı.
// Servisin metadata yayını kapalı olduğu için SOAP sözleşmesi uzaktan
// çıkarılamadı. Doğru zarfı bankanın entegrasyon dokümanından almak
// gerekir. Ödeme ve provizyon akışı bundan etkilenmez. Yalnızca durum
// sorgusu, iade ve iptal bu servisi kullanır.
func (g *Gateway) postQuery(ctx context.Context, operation string, body envelope) (map[string]any, error) {
	if g.query.BaseURL == "" {
		return nil, anadolupay.PaymentFailedError(
			"Kuveyt Türk sorgu, iade ve iptal işlemleri için QueryAPIURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "operation": operation},
		)
	}

	encoded, err := json.Marshal(map[string]any{"request": body})
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Kuveyt Türk isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName},
		)
	}

	return g.query.PostJSON(ctx, "/"+operation, encoded, nil)
}

// hashData, isteklerin imzasını üretir.
//
// Şifre önce tek başına özetlenir, sonucu ikinci özete girer. Bu iki
// aşama kolay atlanıyor ve atlandığında her istek imza hatası verir.
func (g *Gateway) hashData(merchantID, orderID, amount, okURL, failURL string) string {
	return sha1Base64(merchantID + orderID + amount + okURL + failURL +
		g.username + sha1Base64(g.password))
}

func sha1Base64(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// currencyCode, para birimini Kuveyt Türk'ün dört haneli koduna çevirir.
func currencyCode(currency string) (string, error) {
	code, ok := currencies[strings.ToUpper(strings.TrimSpace(currency))]
	if !ok {
		return "", anadolupay.PaymentFailedError(
			"Kuveyt Türk "+currency+" para birimini desteklemiyor",
			map[string]any{"driver": driverName, "supported": []string{"TRY", "USD", "EUR"}},
		)
	}

	return code, nil
}

func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return strconv.Itoa(data.Installments())
	}

	return "0"
}

// pickAddress, adresi önce fatura adresinden, yoksa müşteri kaydından
// okur.
func pickAddress(billing, customer map[string]any, billingKey, customerKey string) string {
	if value := anadolupay.MapString(billing, billingKey); value != "" {
		return value
	}

	return anadolupay.MapString(customer, customerKey)
}

// orderContract, sorgu yanıtından sipariş kaydını çıkarır. Kayıt bir
// zarfın içinde de kökte de gelebiliyor.
func orderContract(response map[string]any) map[string]any {
	if value, ok := response["Value"].(map[string]any); ok {
		if order, ok := value["OrderContract"].(map[string]any); ok {
			return order
		}
	}

	if order, ok := response["OrderContract"].(map[string]any); ok {
		return order
	}

	return nil
}

// orderIDOf, sipariş numarasını okur. Numara işlem bloğunun içinde de
// kökte de bulunabiliyor.
func orderIDOf(payload map[string]any) string {
	if message, ok := payload["VPosMessage"].(map[string]any); ok {
		if orderID := driver.Pick(message, "MerchantOrderId", "OrderId"); orderID != "" {
			return orderID
		}
	}

	return driver.Pick(payload, "MerchantOrderId", "OrderId")
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	value, _ := response["Value"].(map[string]any)

	approved := driver.Pick(response, "ResponseCode") == successCode ||
		driver.Pick(value, "ResponseCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "OrderId", "ProvisionNumber")
	} else {
		result.ErrorMessage = driver.Pick(response, "ResponseMessage", "ErrorMessage")
	}

	return result
}
