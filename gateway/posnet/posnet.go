// Package posnet, Yapı Kredi PosNet sanal POS sürücüsünü sunar.
//
// # Üç istekli 3D akışı
//
// PosNet'in 3D akışı paketteki diğer bankalardan farklıdır ve üç sunucu
// isteği içerir.
//
//  1. oosRequestData. Kart ve sipariş bilgisi bankaya gönderilir, banka
//     data1, data2 ve sign paketlerini döner.
//  2. Bu paketler 3D geçidine POST edilir, müşteri doğrulamayı yapar.
//  3. Dönüşte gelen MerchantPacket/BankPacket/Sign üçlüsü
//     oosResolveMerchantData ile çözülür, mac doğrulanır ve oosTranData
//     ile provizyon tamamlanır.
//
// # Kodlama ve taşıma
//
// Tüm istekler posnetRequest kök elemanlı XML'in xmldata form alanı
// içinde ISO-8859-9 olarak gönderilir. Alan değeri bayt güvenli
// yüzde-kodlanır. Dizgi olarak kodlamak Latin-5 baytlarını UTF-8'e
// çevirir ve bozar.
//
// İmza sha256 + base64, alan ayracı noktalı virgül. Tutarlar kuruş
// cinsinden tam sayıdır ve onaylı işlem kodu "1"dir.
package posnet

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.Canceller     = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
	_ anadolupay.PreAuthorizer = (*Gateway)(nil)
)

const (
	driverName = "yapikredi"

	// successCode, PosNet'in onaylı işlem kodudur.
	successCode = "1"

	// encoding, istek ve yanıt gövdelerinin kodlamasıdır.
	encoding = charset.Latin5

	// orderIDLength, ödeme isteklerinde sipariş numarasının sabit
	// uzunluğudur.
	orderIDLength = 20

	// reversalOrderIDLength, iade, iptal ve sorgu isteklerinde sipariş
	// numarasının uzunluğudur.
	reversalOrderIDLength = 24

	// secure3DPrefix, 3D Secure ile alınan siparişlerin iade ve sorgu
	// isteklerinde taşıdığı ön ektir.
	secure3DPrefix = "TDSC"
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, TerminalID ve SecretKey üye işyeri bilgileridir. Üçü
	// de zorunludur.
	MerchantID string
	TerminalID string
	SecretKey  string

	// PosNetID, üye işyerinin 3D geçidi kimliğidir. 3D modelleri için
	// zorunlu.
	PosNetID string

	// PaymentAPIURL, XML uçlarının adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// Lang, ödeme verisinde dil belirtilmediğinde kullanılır. Verilmezse
	// "tr".
	Lang string

	// DisableHashVerification, çözümleme yanıtındaki mac doğrulamasını
	// kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Yapı Kredi PosNet geçididir. Eşzamanlı kullanıma uygundur.
type Gateway struct {
	merchantID   string
	terminalID   string
	secretKey    string
	posNetID     string
	gateway3DURL string
	lang         string
	verifyHash   bool
	transport    *transport.Client
}

// New, yapılandırmadan bir PosNet geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 4)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"TerminalID", config.TerminalID},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"PosNet yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	lang := config.Lang
	if lang == "" {
		lang = "tr"
	}

	return &Gateway{
		merchantID:   config.MerchantID,
		terminalID:   config.TerminalID,
		secretKey:    config.SecretKey,
		posNetID:     config.PosNetID,
		gateway3DURL: config.Gateway3DURL,
		lang:         lang,
		verifyHash:   !config.DisableHashVerification,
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
// 3D modellerinde önce bankadan paketler alınır. Dönen form bu paketleri
// taşır. Yani CreatePayment ağa çıkar ve ardından yine bir form döner.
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
			"PosNet 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	if g.posNetID == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"PosNet 3D modeli için PosNetID zorunludur",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	card, err := driver.RequireCard(driverName, normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := currencyCode(normalized.Amount.Currency())
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	orderID, err := formatOrderID(normalized.OrderID, orderIDLength, "")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	successURL, err := driver.RequireURL(driverName, normalized.SuccessURL, "SuccessURL")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	tranType := "Sale"
	if normalized.PreAuthorization {
		tranType = "Auth"
	}

	response, err := g.post(ctx, oosRequest{
		MID: g.merchantID,
		TID: g.terminalID,
		OOSRequestData: oosRequestData{
			PosNetID:       g.posNetID,
			CardNumber:     card.Number,
			ExpireDate:     card.Expiry("ym"),
			CVC:            card.CVV,
			Amount:         normalized.Amount.MinorUnitsString(),
			CurrencyCode:   currency,
			Installment:    installmentField(normalized),
			XID:            orderID,
			CardHolderName: card.HolderName,
			TranType:       tranType,
		},
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	packets, _ := response["oosRequestDataResponse"].(map[string]any)

	data1 := driver.Pick(packets, "data1")
	data2 := driver.Pick(packets, "data2")
	sign := driver.Pick(packets, "sign")

	if data1 == "" || data2 == "" || sign == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			messageOf(response, "PosNet 3D başlatma isteği başarısız oldu"),
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	language := normalized.Lang
	if language == "" {
		language = g.lang
	}

	fields := map[string]string{
		"mid":               g.merchantID,
		"posnetID":          g.posNetID,
		"posnetData":        data1,
		"posnetData2":       data2,
		"digest":            sign,
		"merchantReturnURL": successURL,
		// Banka tarafından sağlanan posnet.js bu alanı tarayıcıda
		// doldurur. Boş gönderilmesi beklenen davranış.
		"url":  "",
		"lang": language,
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: fields,
		Raw:        response,
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// Verify, 3D dönüşünü çözer, imzayı doğrular ve provizyonu tamamlar.
//
// Dönüş doğrudan doğrulanamaz. Gelen paketler bankaya geri gönderilip
// çözülmeli, çözüm yanıtındaki mac denetlenmeli ve ardından ayrı bir
// provizyon isteği atılmalıdır.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(driverName, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	bankPacket := driver.Pick(data.Payload, "BankPacket")
	merchantPacket := driver.Pick(data.Payload, "MerchantPacket")
	sign := driver.Pick(data.Payload, "Sign")

	mac := driver.Pick(data.Payload, "mac")
	if mac == "" {
		computed, err := g.callbackMAC(data)
		if err != nil {
			return anadolupay.VerificationResponse{}, err
		}

		mac = computed
	}

	resolveResponse, err := g.post(ctx, resolveRequest{
		MID: g.merchantID,
		TID: g.terminalID,
		Resolve: resolveData{
			BankData:     bankPacket,
			MerchantData: merchantPacket,
			Sign:         sign,
			MAC:          mac,
		},
	})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	resolved, ok := resolveResponse["oosResolveMerchantDataResponse"].(map[string]any)
	if !ok {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload, "resolve": resolveResponse},
		}, nil
	}

	if g.verifyHash && !g.checkResolveMAC(resolved) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(driverName, map[string]any{
			"reason":  "mac_mismatch",
			"orderId": driver.Pick(resolved, "xid"),
		})
	}

	if !is3DSuccess(resolved) {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: driver.Pick(resolved, "xid"),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload, "resolve": resolveResponse},
		}, nil
	}

	provision, err := g.post(ctx, tranRequest{
		MID: g.merchantID,
		TID: g.terminalID,
		TranData: tranData{
			BankData:     bankPacket,
			MerchantData: merchantPacket,
			Sign:         sign,
			WPAmount:     "0",
			MAC: g.hash(strings.Join([]string{
				driver.Pick(resolved, "xid"),
				driver.Pick(resolved, "amount"),
				driver.Pick(resolved, "currency"),
				g.merchantID,
				g.securityData(),
			}, ";")),
		},
	})
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "approved") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := hostLogKey(provision)
	if paymentID == "" {
		paymentID = driver.Pick(resolved, "xid")
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw: map[string]any{
			"callback":  data.Payload,
			"resolve":   resolveResponse,
			"provision": provision,
		},
	}, nil
}

// callbackMAC, çözümleme isteğinin mac değerini hesaplar.
//
// Banka dönüşünde mac alanı bulunmaz. Doküman bu değerin üye işyerinin
// kendi sipariş bilgilerinden hesaplanmasını ister. Boş gönderildiğinde
// banka "E216 Mac Doğrulama hatalı" döndürür.
//
//	mac = sha256_b64(xid;amount;currency;mid;securityData)
func (g *Gateway) callbackMAC(data anadolupay.VerifyPaymentData) (string, error) {
	orderID := data.OrderString("id")
	if orderID == "" {
		orderID = driver.Pick(data.Payload, "Xid")
	}

	amount := data.OrderString("amount")
	if amount == "" {
		amount = driver.Pick(data.Payload, "Amount")
	}

	currencyName := data.OrderString("currency")
	if currencyName == "" {
		currencyName = "TRY"
	}

	currency, err := currencyCode(currencyName)
	if err != nil {
		return "", err
	}

	return g.hash(strings.Join([]string{
		orderID,
		amount,
		currency,
		g.merchantID,
		g.securityData(),
	}, ";")), nil
}

// checkResolveMAC, çözümleme yanıtındaki mac değerini doğrular.
//
//	mac = sha256_b64(mdStatus;xid;amount;currency;mid;securityData)
func (g *Gateway) checkResolveMAC(resolved map[string]any) bool {
	incoming := driver.Pick(resolved, "mac")
	if incoming == "" {
		return false
	}

	expected := g.hash(strings.Join([]string{
		driver.Pick(resolved, "mdStatus"),
		driver.Pick(resolved, "xid"),
		driver.Pick(resolved, "amount"),
		driver.Pick(resolved, "currency"),
		g.merchantID,
		g.securityData(),
	}, ";"))

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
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

	orderID, err := formatOrderID(data.OrderID, orderIDLength, "")
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	body := transaction{
		OrderID:      orderID,
		Installment:  installmentField(data),
		Amount:       data.Amount.MinorUnitsString(),
		CurrencyCode: currency,
		CardNumber:   card.Number,
		ExpireDate:   card.Expiry("ym"),
		CVC:          card.CVV,
	}

	var request any = saleRequest{
		MID:              g.merchantID,
		TID:              g.terminalID,
		TranDateRequired: "1",
		Sale:             body,
	}

	if data.PreAuthorization {
		request = authRequest{
			MID:              g.merchantID,
			TID:              g.terminalID,
			TranDateRequired: "1",
			Auth:             body,
		}
	}

	response, err := g.post(ctx, request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, iade yapar.
//
// PosNet iadeyi tercihen banka referansıyla (hostLogKey) eşler. Verilmezse
// sipariş numarası kullanılır ve 3D siparişlerde ön ek eklenir.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	if data.Amount == nil {
		return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
			"PosNet iade işlemi için tutar zorunludur",
			map[string]any{"driver": driverName, "orderId": data.PaymentID},
		)
	}

	currency, err := currencyCode(data.Amount.Currency())
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	amount := data.Amount.MinorUnitsString()

	reference, orderID, err := g.reversalReference(data)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.post(ctx, returnRequest{
		MID:              g.merchantID,
		TID:              g.terminalID,
		TranDateRequired: "1",
		Return: returnData{
			Amount:       amount,
			CurrencyCode: currency,
			HostLogKey:   reference,
			OrderID:      orderID,
		},
	})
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
	reference, orderID, err := g.reversalReference(data)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	response, err := g.post(ctx, reverseRequest{
		MID:              g.merchantID,
		TID:              g.terminalID,
		TranDateRequired: "1",
		Reverse: reverseData{
			Transaction: "sale",
			HostLogKey:  reference,
			OrderID:     orderID,
			AuthCode:    data.MetaString("auth_code"),
		},
	})
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return mapReversal(response), nil
}

// reversalReference, iade ve iptal isteğinin işlem referansını
// belirler. Banka referansı varsa o kullanılır, yoksa biçimlendirilmiş
// sipariş numarası.
func (g *Gateway) reversalReference(data anadolupay.RefundPaymentData) (string, string, error) {
	if reference := driver.PickFrom(data.Metadata, "host_ref_num", "host_log_key"); reference != "" {
		return reference, "", nil
	}

	model := data.MetaString("payment_model")
	if model == "" {
		model = string(anadolupay.Model3DSecure)
	}

	orderID, err := formatReversalOrderID(data.PaymentID, model)
	if err != nil {
		return "", "", err
	}

	return "", orderID, nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// PosNet kapamayı banka referansıyla eşler. Bu değer ödeme yanıtından
// saklanıp metadata["host_ref_num"] ile verilmelidir.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	reference := driver.PickFrom(data.Metadata, "host_ref_num", "host_log_key")
	if reference == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"PosNet provizyon kapama için metadata[\"host_ref_num\"] zorunludur",
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	currencyName := "TRY"
	if data.Amount != nil {
		currencyName = data.Amount.Currency()
	}

	currency, err := currencyCode(currencyName)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := "0"
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	response, err := g.post(ctx, captureRequest{
		MID:              g.merchantID,
		TID:              g.terminalID,
		TranDateRequired: "1",
		Capture: captureData{
			HostLogKey:   reference,
			Amount:       amount,
			CurrencyCode: currency,
			Installment:  "00",
		},
	})
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular.
//
// 3D Secure ile alınan siparişler sorguda ön ek taşır. Model
// options["payment_model"] ile bildirilebilir.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	model := driver.Pick(options, "payment_model")
	if model == "" {
		model = string(anadolupay.Model3DSecure)
	}

	formatted, err := formatReversalOrderID(orderID, model)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	response, err := g.post(ctx, agreementRequest{
		MID:       g.merchantID,
		TID:       g.terminalID,
		Agreement: agreementData{OrderID: formatted},
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if driver.Pick(response, "approved") != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	record := lastTransaction(response)

	result := anadolupay.StatusResponse{
		Found:           true,
		Status:          mapState(driver.Pick(record, "state")),
		OrderID:         orderID,
		TransactionTime: driver.Pick(record, "tranDate"),
		Raw:             response,
	}

	result.PaymentID = hostLogKey(record)
	if result.PaymentID == "" {
		result.PaymentID = hostLogKey(response)
	}

	// PosNet tutarları kuruş cinsinden bildirir.
	if minor, err := strconv.ParseInt(strings.TrimSpace(driver.Pick(record, "amount")), 10, 64); err == nil {
		amount := anadolupay.FromMinorUnits(minor, "TRY")
		result.Amount = &amount
	}

	return result, nil
}

// lastTransaction, sorgu yanıtından geçerli işlemi çıkarır.
//
// Aynı sipariş için birden çok işlem dönebilir (satış, sonra iade).
// Sonuncusu geçerli olandır.
func lastTransaction(response map[string]any) map[string]any {
	transactions, ok := response["transactions"].(map[string]any)
	if !ok {
		return nil
	}

	switch value := transactions["transaction"].(type) {
	case map[string]any:
		return value

	case []any:
		if len(value) == 0 {
			return nil
		}

		last, _ := value[len(value)-1].(map[string]any)

		return last

	default:
		return nil
	}
}

// mapState, işlem durumunu ortak duruma çevirir.
//
// Tanınmayan durum "paid" sayılır. Sorgu yanıtı yalnızca gerçekleşmiş
// bir işlem için döner ve PosNet burada belgelenmemiş durum adları
// kullanabiliyor. Bu, paketin genel "bilinmiyorsa unknown" kuralından
// bilinçli bir sapma. PHP ve Node sürümleri de böyle davranıyor.
func mapState(state string) anadolupay.OrderStatus {
	switch strings.ToLower(state) {
	case "sale":
		return anadolupay.StatusPaid
	case "reverse", "void":
		return anadolupay.StatusCancelled
	case "return":
		return anadolupay.StatusRefunded
	case "auth":
		return anadolupay.StatusPreAuthorized
	default:
		return anadolupay.StatusPaid
	}
}

// post, isteği xmldata form alanı içinde ISO-8859-9 olarak gönderir.
func (g *Gateway) post(ctx context.Context, request any) (map[string]any, error) {
	document, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return nil, err
	}

	return g.transport.PostXMLField(ctx, "", "xmldata", document, nil)
}

// securityData, imzaların ikinci bileşenidir.
//
//	sha256_b64(secretKey;terminalId)
func (g *Gateway) securityData() string {
	return g.hash(g.secretKey + ";" + g.terminalID)
}

func (g *Gateway) hash(value string) string {
	sum := sha256.Sum256([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// currencyCode, para birimini PosNet'in iki harfli kısaltmasına çevirir.
//
// Sayısal ISO kodu (949) gönderildiğinde banka "E190 CurrencyCode
// hatalı" döndürür. Bu yüzden paketin paylaşılan para birimi tablosu
// burada kullanılamaz.
func currencyCode(currency string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "TRY":
		return "TL", nil
	case "USD":
		return "US", nil
	case "EUR":
		return "EU", nil
	default:
		return "", anadolupay.PaymentFailedError(
			"PosNet "+currency+" para birimini desteklemiyor; yalnızca TRY, USD ve EUR kabul edilir",
			map[string]any{"driver": driverName, "supported": []string{"TRY", "USD", "EUR"}},
		)
	}
}

// installmentField, taksit alanını döndürür. PosNet alanı iki haneli
// bekler ve tek çekim "00"dır.
func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return leftPad(strconv.Itoa(data.Installments()), 2)
	}

	return "00"
}

// formatOrderID, sipariş numarasını sabit uzunluğa sıfırla soldan
// doldurur.
//
// Uzun numara sessizce kesilmez. Kesilen bir numara başka bir siparişle
// çakışabilir ve iade yanlış ödemeye gider.
func formatOrderID(orderID string, length int, prefix string) (string, error) {
	budget := length - len(prefix)

	if len(orderID) > budget {
		return "", anadolupay.PaymentFailedError(
			"PosNet sipariş numarası en fazla "+strconv.Itoa(budget)+" karakter olabilir; "+
				orderID+" "+strconv.Itoa(len(orderID))+" karakter",
			map[string]any{"driver": driverName, "orderId": orderID, "limit": budget},
		)
	}

	return prefix + leftPad(orderID, budget), nil
}

// formatReversalOrderID, iade, iptal ve sorgu isteklerinin sipariş
// numarasını biçimlendirir. 3D Secure ile alınan siparişler ön ek taşır.
func formatReversalOrderID(orderID, model string) (string, error) {
	prefix := ""
	if model == string(anadolupay.Model3DSecure) {
		prefix = secure3DPrefix
	}

	return formatOrderID(orderID, reversalOrderIDLength, prefix)
}

func leftPad(value string, length int) string {
	if len(value) >= length {
		return value
	}

	return strings.Repeat("0", length-len(value)) + value
}

// is3DSuccess, çözümleme yanıtındaki doğrulama sonucunu okur. PosNet'te
// mdStatus 1-4 arası değerler başarılı sayılır.
func is3DSuccess(resolved map[string]any) bool {
	switch driver.Pick(resolved, "mdStatus") {
	case "1", "2", "3", "4":
		return true
	default:
		return false
	}
}

func hostLogKey(response map[string]any) string {
	return driver.Pick(response, "hostlogkey", "hostLogKey")
}

func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "xid", "Xid", "orderID", "orderId")
}

func messageOf(response map[string]any, fallback string) string {
	if message := driver.Pick(response, "respText"); message != "" {
		return message
	}

	return fallback
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "approved") == successCode

	paymentID := hostLogKey(response)
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "respText")
		result.ErrorCode = driver.Pick(response, "respCode")
	}

	return result
}

func mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "approved") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = hostLogKey(response)
	} else {
		result.ErrorMessage = driver.Pick(response, "respText")
	}

	return result
}
