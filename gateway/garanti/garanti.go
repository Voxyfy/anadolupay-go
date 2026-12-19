// Package garanti, Garanti BBVA sanal POS (GVPS) sürücüsünü sunar.
//
// # Tutarlar
//
// Garanti tutarları kuruş cinsinden tam sayı olarak bekler. 1,99 TL
// için 199 gönderilir.
//
// # İmzalar
//
// Üç ayrı imza vardır ve üçü de onaltılık BÜYÜK harfli özet üretir.
//
//   - 3D form imzası. Sabit sıralı alanlar + gizli anahtar + securityData,
//     sha512.
//   - XML istek imzası (Terminal.HashData). Sipariş numarası, terminal,
//     kart numarası, tutar, para birimi ve securityData, sha512.
//   - Dönüş imzası. Alan adları dönüşün hashparams alanında bildirilir.
//
// securityData'nın kendisi sha1(şifre + terminal numarasının dokuz
// haneye sıfır dolgulusu) biçimindedir ve iptal/iade işlemlerinde normal
// şifre yerine iade şifresi kullanılır.
package garanti

import (
	"context"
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
	_ anadolupay.BinQuerier          = (*Gateway)(nil)
	_ anadolupay.OrderHistoryQuerier = (*Gateway)(nil)
	_ anadolupay.RecurringPayer      = (*Gateway)(nil)
)

const (
	// successCode, bankanın başarılı işlem için döndürdüğü kodudur.
	successCode = "00"

	// apiVersion, Garanti API sürümüdür.
	apiVersion = "512"

	// binAPIVersion, BIN sorgusunun beklediği sürüm alanıdır. Diğer
	// uçlardan farklıdır.
	binAPIVersion = "v0.1"

	// motoInd, işlemin türünü bildirir. N e-ticaret, Y mail order.
	motoInd = "N"

	// cardholderPresent3D, 3D Secure ile doğrulanmış işlemi bildirir.
	cardholderPresent3D = "13"

	// cardholderPresentDefault, doğrulama içermeyen işlemlerde
	// kullanılır.
	cardholderPresentDefault = "0"

	// İşlem tipleri.
	typeSales    = "sales"
	typePreAuth  = "preauth"
	typePostAuth = "postauth"
	typeRefund   = "refund"
	typeVoid     = "void"
	typeOrderInq = "orderinq"
	typeHistory  = "orderhistoryinq"
	typeBinInq   = "bininq"
)

// recurringFrequencies, Garanti'nin tekrar frekansı kodlarıdır. Yıllık
// tekrar desteklenmez.
var recurringFrequencies = map[anadolupay.RecurringFrequency]string{
	anadolupay.FrequencyDay:   "D",
	anadolupay.FrequencyWeek:  "W",
	anadolupay.FrequencyMonth: "M",
}

// SubMerchantPlacement, bayi (alt üye işyeri) kodunun isteğe yazılacağı
// düğümü belirler.
type SubMerchantPlacement string

const (
	// SubMerchantInTerminal, alanı Terminal düğümünün içine yazar.
	// Garanti'nin bayi (B2B) dokümanı yerini böyle tanımlıyor ve bu
	// varsayılandır.
	SubMerchantInTerminal SubMerchantPlacement = "Terminal.SubMerchantID"

	// SubMerchantAtRoot, alanı isteğin kökene yazar. Bazı bayi
	// tanımlarında bu yerleşimin beklendiği bildirildi. Doğrulanmadı.
	SubMerchantAtRoot SubMerchantPlacement = "SubMerchantID"
)

// Config, [New] için yapılandırmadır.
type Config struct {
	// MerchantID, TerminalID, Username ve Password üye işyeri
	// bilgileridir. SecretKey 3D imzasının anahtarıdır. Beşi de
	// zorunludur.
	MerchantID string
	TerminalID string
	Username   string
	Password   string
	SecretKey  string

	// RefundPassword, iptal ve iade isteklerinde kullanılır. Verilmezse
	// Password kullanılır. Bankanın ayrı bir iade şifresi tanımladığı
	// kurulumlarda bu alan doldurulmalı, yoksa yalnızca iade ve iptal
	// istekleri imza hatası verir.
	RefundPassword string

	// RefundUsername, iptal ve iade isteklerinde terminal kullanıcısı
	// olarak yazılır. Verilmezse Username kullanılır.
	RefundUsername string

	// PaymentAPIURL, XML uçlarının adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// SubMerchantID, bayi kodudur. Boş bırakıldığında istekler alanı
	// hiç taşımaz ve bayi kullanmayan kurulumlar için hiçbir şey
	// değişmez.
	//
	// Bayi tanımı kart bazlıdır. Her bayinin kullanacağı kart numaraları
	// banka panelinde tanımlanır ve gönderilen kart o bayi altında
	// kayıtlı değilse işlem reddedilir.
	SubMerchantID string

	// SubMerchantPlacement, bayi kodunun yazılacağı düğümü belirler.
	// Verilmezse [SubMerchantInTerminal].
	SubMerchantPlacement SubMerchantPlacement

	// TestMode, isteklere TEST modunu yazar.
	TestMode bool

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, Garanti BBVA sanal POS geçididir. Eşzamanlı kullanıma
// uygundur.
type Gateway struct {
	merchantID     string
	terminalID     string
	username       string
	password       string
	secretKey      string
	refundPassword string
	refundUsername string
	gateway3DURL   string
	subMerchantID  string
	placement      SubMerchantPlacement
	testMode       bool
	verifyHash     bool
	transport      *transport.Client
}

// New, yapılandırmadan bir Garanti geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 6)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"MerchantID", config.MerchantID},
		{"TerminalID", config.TerminalID},
		{"Username", config.Username},
		{"Password", config.Password},
		{"SecretKey", config.SecretKey},
		{"PaymentAPIURL", config.PaymentAPIURL},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}

	if len(missing) > 0 {
		return nil, anadolupay.PaymentFailedError(
			"Garanti yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"driver": driverName, "missing": missing},
		)
	}

	placement := config.SubMerchantPlacement
	if placement == "" {
		placement = SubMerchantInTerminal
	}

	// Yerleşim adı doğrulanır. PHP ve Node sürümleri burada serbest bir
	// nokta ayrılmış yol kabul ediyor. Yazım hatası olan bir yol sessizce
	// yanlış bir düğüm yaratıyor ve işlem 0809 ile reddediliyor.
	// Hatanın nedeni de görünmüyor. Tanınmayan yerleşimi baştan
	// reddetmek doğru davranış.
	if placement != SubMerchantInTerminal && placement != SubMerchantAtRoot {
		return nil, anadolupay.PaymentFailedError(
			"Garanti bayi kodu yerleşimi tanınmadı: "+string(placement),
			map[string]any{
				"driver":    driverName,
				"supported": []string{string(SubMerchantInTerminal), string(SubMerchantAtRoot)},
			},
		)
	}

	refundPassword := config.RefundPassword
	if refundPassword == "" {
		refundPassword = config.Password
	}

	refundUsername := config.RefundUsername
	if refundUsername == "" {
		refundUsername = config.Username
	}

	return &Gateway{
		merchantID:     config.MerchantID,
		terminalID:     config.TerminalID,
		username:       config.Username,
		password:       config.Password,
		secretKey:      config.SecretKey,
		refundPassword: refundPassword,
		refundUsername: refundUsername,
		gateway3DURL:   config.Gateway3DURL,
		subMerchantID:  config.SubMerchantID,
		placement:      placement,
		testMode:       config.TestMode,
		verifyHash:     !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     driverName,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   charset.UTF8,
		},
	}, nil
}

// CreatePayment, ödemeyi başlatır. 3D modellerinde bankanın 3D geçidine
// POST edilecek imzalı form döner.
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
			"Garanti 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"driver": driverName, "orderId": normalized.OrderID},
		)
	}

	fields, err := g.buildFormFields(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	form := fields.asMap(g.create3DHash(fields), g.subMerchantID)

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: g.gateway3DURL,
		FormFields: form,
		Raw:        map[string]any{"formFields": form},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

func (g *Gateway) buildFormFields(data anadolupay.CreatePaymentData) (formFields, error) {
	card, err := driver.RequireCard(driverName, data)
	if err != nil {
		return formFields{}, err
	}

	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return formFields{}, err
	}

	successURL, err := driver.RequireURL(driverName, data.SuccessURL, "SuccessURL")
	if err != nil {
		return formFields{}, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	securityLevel := "3D"
	if data.Model == anadolupay.Model3DPay {
		securityLevel = "3D_PAY"
	}

	return formFields{
		SecurityLevel:    securityLevel,
		Mode:             g.mode(),
		APIVersion:       apiVersion,
		ProvUserID:       g.username,
		UserID:           g.username,
		MerchantID:       g.merchantID,
		TerminalID:       g.terminalID,
		TransactionType:  transactionType(data),
		Amount:           data.Amount.MinorUnitsString(),
		CurrencyCode:     currency,
		InstallmentCount: installmentField(data),
		OrderID:          data.OrderID,
		SuccessURL:       successURL,
		ErrorURL:         failURL,
		CustomerIP:       data.ClientIP(),
		CardNumber:       card.Number,
		CardExpireMonth:  card.ExpireMonth,
		CardExpireYear:   card.ExpireYearShort(),
		CardCVV2:         card.CVV,
	}, nil
}

// Verify, bankanın 3D dönüşünü doğrular.
//
// 3D Secure modelinde doğrulamadan sonra ayrı bir provizyon isteği
// gerekir. 3D Pay modelinde banka provizyonu form gönderiminden
// tamamlar ve sonuç dönüşte gelir.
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
			"orderId": driver.Pick(data.Payload, "orderid"),
		})
	}

	if !is3DSuccess(data.Payload) {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: driver.Pick(data.Payload, "orderid"),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	// Ödeme modeli sipariş bağlamından okunur. Verilmemişse callback'teki
	// model alanı yalnızca imzalı listede yer alıyorsa dikkate alınır.
	is3DPay := false
	if orderModel := driver.OrderPaymentModel(data); orderModel != "" {
		is3DPay = orderModel != anadolupay.Model3DSecure
	} else if driver.IsFieldSigned(data.Payload, "hashparams", ":", "secure3dsecuritylevel") {
		is3DPay = driver.Pick(data.Payload, "secure3dsecuritylevel") == "3D_PAY"
	}

	// 3D Pay modelinde provizyon banka tarafında tamamlandı. Sonucu
	// dönüşten okumak yeterli.
	if is3DPay {
		approved := driver.Pick(data.Payload, "procreturncode", "response") == successCode ||
			strings.EqualFold(driver.Pick(data.Payload, "response"), "approved")

		status := anadolupay.VerificationFailed
		if approved {
			status = anadolupay.VerificationSuccess
		}

		paymentID := driver.Pick(data.Payload, "transid", "retrefnum")
		if paymentID == "" {
			paymentID = driver.Pick(data.Payload, "orderid")
		}

		return anadolupay.VerificationResponse{
			Success:   approved,
			PaymentID: paymentID,
			Status:    status,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	provision, err := g.provision(ctx, data)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := responseCode(provision) == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := refRetNum(provision)
	if paymentID == "" {
		paymentID = driver.Pick(data.Payload, "orderid")
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// provision, 3D doğrulaması sonrası provizyon isteğini gönderir.
func (g *Gateway) provision(ctx context.Context, data anadolupay.VerifyPaymentData) (map[string]any, error) {
	payload := data.Payload

	transactionType := driver.Pick(payload, "txntype")
	if transactionType == "" {
		transactionType = typeSales
	}

	orderID := driver.Pick(payload, "orderid")
	amount := driver.Pick(payload, "txnamount")
	currency := driver.Pick(payload, "txncurrencycode")
	installment := driver.Pick(payload, "txninstallmentcount")

	if orderMoney, ok, err := driver.OrderMoney(data); err != nil {
		return nil, err
	} else if ok {
		expectedAmount := orderMoney.MinorUnitsString()
		if err := driver.AssertOrderFieldMatches(driverName, "txnamount", expectedAmount, amount); err != nil {
			return nil, err
		}

		amount = expectedAmount
	}

	if orderCurrency := data.OrderString("currency"); orderCurrency != "" {
		expectedCurrency, err := anadolupay.CurrencyNumeric(orderCurrency)
		if err != nil {
			return nil, err
		}

		if err := driver.AssertOrderFieldMatches(driverName, "txncurrencycode", expectedCurrency, currency); err != nil {
			return nil, err
		}

		currency = expectedCurrency
	}

	if orderInstallment, ok := driver.OrderInstallment(data); ok {
		expectedInstallment := installmentField(anadolupay.CreatePaymentData{Installment: orderInstallment})
		if err := driver.AssertOrderFieldMatches(driverName, "txninstallmentcount", expectedInstallment, installment); err != nil {
			return nil, err
		}

		installment = expectedInstallment
	}

	body := request[secure3DTransaction]{
		Mode:     g.mode(),
		Version:  apiVersion,
		Terminal: g.terminalData(false, g.createRequestHash(orderID, "", amount, currency, transactionType)),
		Customer: customer{IPAddress: driver.Pick(payload, "customeripaddress")},
		Order:    order{OrderID: orderID},
		Transaction: secure3DTransaction{
			Type:                  transactionType,
			InstallmentCnt:        installment,
			Amount:                amount,
			CurrencyCode:          currency,
			CardholderPresentCode: cardholderPresent3D,
			MotoInd:               motoInd,
			Secure3D: secure3D{
				AuthenticationCode: driver.Pick(payload, "cavv"),
				SecurityLevel:      driver.Pick(payload, "eci"),
				TxnID:              driver.Pick(payload, "xid"),
				Md:                 driver.Pick(payload, "md"),
			},
		},
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	return g.post(ctx, body)
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	cardData, err := driver.RequireCard(driverName, data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	plan, err := recurringPlanOf(data)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := data.Amount.MinorUnitsString()
	transactionType := transactionType(data)

	body := request[saleTransaction]{
		Mode:     g.mode(),
		Version:  apiVersion,
		Terminal: g.terminalData(false, g.createRequestHash(data.OrderID, cardData.Number, amount, currency, transactionType)),
		Customer: customer{IPAddress: data.ClientIP()},
		Card: &card{
			Number:     cardData.Number,
			ExpireDate: cardData.Expiry("my"),
			CVV2:       cardData.CVV,
		},
		Order: order{OrderID: data.OrderID},
		Transaction: saleTransaction{
			Type:                  transactionType,
			InstallmentCnt:        installmentField(data),
			Amount:                amount,
			CurrencyCode:          currency,
			CardholderPresentCode: cardholderPresentDefault,
			MotoInd:               motoInd,
		},
	}

	if plan != nil {
		block, err := recurringBlock(*plan)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		body.Recurring = block
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Refund, iade yapar.
//
// Garanti iadeyi orijinal işlemin RetrefNum değeriyle eşler. Bu değer
// metadata["ref_ret_num"] ile verilmelidir.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.reversal(ctx, data, typeRefund)
}

// Cancel, gün sonu kapanmadan önce işlemi iptal eder.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.reversal(ctx, data, typeVoid)
}

// reversal, iade ve iptalin ortak gövdesidir. Yalnızca işlem tipi
// değişir.
func (g *Gateway) reversal(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
	transactionType string,
) (anadolupay.RefundResponse, error) {
	reference := data.MetaString("ref_ret_num")
	if reference == "" {
		return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
			"Garanti iade/iptal işlemi için metadata[\"ref_ret_num\"] zorunludur",
			map[string]any{"driver": driverName, "orderId": data.PaymentID},
		)
	}

	currencyCode := "TRY"
	if data.Amount != nil {
		currencyCode = data.Amount.Currency()
	}

	currency, err := anadolupay.CurrencyNumeric(currencyCode)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	// İade işleminde tutar zorunludur. 1 kuruş varsayımı yalnızca iptal
	// (void) dalında geçerlidir.
	if transactionType == typeRefund && data.Amount == nil {
		return anadolupay.RefundResponse{}, anadolupay.PaymentFailedError(
			"Garanti iade işlemi için tutar zorunludur",
			map[string]any{"driver": driverName, "orderId": data.PaymentID},
		)
	}

	// Garanti iptal (void) isteklerinde tutar alanını sabit bir kuruş bekler.
	amount := "1"
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	ip := data.MetaString("ip")
	if ip == "" {
		ip = "127.0.0.1"
	}

	body := request[reversalTransaction]{
		Mode:     g.mode(),
		Version:  apiVersion,
		Terminal: g.terminalData(true, g.createRequestHash(data.PaymentID, "", amount, currency, transactionType)),
		Customer: customer{IPAddress: ip},
		Order:    order{OrderID: data.PaymentID},
		Transaction: reversalTransaction{
			Type:                  transactionType,
			InstallmentCnt:        "",
			Amount:                amount,
			CurrencyCode:          currency,
			CardholderPresentCode: cardholderPresentDefault,
			MotoInd:               motoInd,
			OriginalRetrefNum:     reference,
		},
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	approved := responseCode(response) == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = refRetNum(response)
	} else {
		result.ErrorMessage = errorMessage(response)
	}

	return result, nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// Garanti kapamayı orijinal işlemin RetrefNum değeriyle eşler.
// metadata["ref_ret_num"] zorunludur.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	reference := data.MetaString("ref_ret_num")
	if reference == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"Garanti provizyon kapama için metadata[\"ref_ret_num\"] zorunludur",
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	currencyCode := "TRY"
	if data.Amount != nil {
		currencyCode = data.Amount.Currency()
	}

	currency, err := anadolupay.CurrencyNumeric(currencyCode)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	amount := "1"
	if data.Amount != nil {
		amount = data.Amount.MinorUnitsString()
	}

	body := request[captureTransaction]{
		Mode:     g.mode(),
		Version:  apiVersion,
		Terminal: g.terminalData(false, g.createRequestHash(data.OrderID, "", amount, currency, typePostAuth)),
		Customer: customer{IPAddress: data.ClientIP()},
		Order:    order{OrderID: data.OrderID},
		Transaction: captureTransaction{
			Type:              typePostAuth,
			Amount:            amount,
			CurrencyCode:      currency,
			OriginalRetrefNum: reference,
		},
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return mapPaymentResponse(response, data.OrderID), nil
}

// Status, sipariş durumunu sorgular.
//
// Garanti sorgu isteğinde de tutar alanını zorunlu tutar. Sabit bir
// kuruş gönderilir ve gerçek tutar yanıttan okunur.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.inquiry(ctx, orderID, options, typeOrderInq)
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	if responseCode(response) != successCode {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	inquiry := map[string]any{}

	if orderNode, ok := response["Order"].(map[string]any); ok {
		if result, ok := orderNode["OrderInqResult"].(map[string]any); ok {
			inquiry = result
		}
	}

	result := anadolupay.StatusResponse{
		Found:            true,
		Status:           anadolupay.MapGarantiStatus(driver.Pick(inquiry, "Status")),
		OrderID:          orderID,
		PaymentID:        driver.Pick(inquiry, "RetrefNum", "AuthCode"),
		TransactionTime:  driver.Pick(inquiry, "ProvDate", "PreAuthDate", "AuthDate"),
		MaskedCardNumber: driver.Pick(inquiry, "CardNumberMasked"),
		Raw:              response,
	}

	// Garanti tutarları kuruş cinsinden döndürür. Ön provizyonda tahsil
	// tutarı sıfır gelir ve gerçek tutar PreAuthAmount alanındadır.
	amount := driver.Pick(inquiry, "AuthAmount")
	if amount == "" || amount == "0" {
		amount = driver.Pick(inquiry, "PreAuthAmount")
	}

	if minor, err := strconv.ParseInt(strings.TrimSpace(amount), 10, 64); err == nil {
		money := anadolupay.FromMinorUnits(minor, "TRY")
		result.Amount = &money
	}

	if count, err := strconv.Atoi(driver.Pick(inquiry, "InstallmentCnt")); err == nil {
		result.Installment = count
	}

	return result, nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	options map[string]any,
) (map[string]any, error) {
	return g.inquiry(ctx, orderID, options, typeHistory)
}

// inquiry, durum sorgusu ve hareket dökümünün ortak gövdesidir.
func (g *Gateway) inquiry(
	ctx context.Context,
	orderID string,
	options map[string]any,
	transactionType string,
) (map[string]any, error) {
	currencyCode := driver.Pick(options, "currency")
	if currencyCode == "" {
		currencyCode = "TRY"
	}

	currency, err := anadolupay.CurrencyNumeric(currencyCode)
	if err != nil {
		return nil, err
	}

	ip := driver.Pick(options, "ip")
	if ip == "" {
		ip = "127.0.0.1"
	}

	const amount = "1"

	body := request[inquiryTransaction]{
		Mode:     g.mode(),
		Version:  apiVersion,
		Terminal: g.terminalData(false, g.createRequestHash(orderID, "", amount, currency, transactionType)),
		Customer: customer{IPAddress: ip},
		Order:    order{OrderID: orderID},
		Transaction: inquiryTransaction{
			Type:                  transactionType,
			InstallmentCnt:        "",
			Amount:                amount,
			CurrencyCode:          currency,
			CardholderPresentCode: cardholderPresentDefault,
			MotoInd:               motoInd,
		},
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	return g.post(ctx, body)
}

// BinLookup, kartın ilk hanelerinden bankasını ve tipini sorgular.
func (g *Gateway) BinLookup(
	ctx context.Context,
	bin string,
	options map[string]any,
) (anadolupay.BinResponse, error) {
	orderID, err := driver.RandomHex(driverName, 16)
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	ip := driver.Pick(options, "ip")
	if ip == "" {
		ip = "127.0.0.1"
	}

	const amount = "1"

	body := request[binTransaction]{
		Mode:     g.mode(),
		Version:  binAPIVersion,
		Terminal: g.terminalData(false, g.createRequestHash(orderID, "", amount, "", typeBinInq)),
		Customer: customer{IPAddress: ip},
		Order:    order{OrderID: orderID},
		Transaction: binTransaction{
			Type:   typeBinInq,
			Amount: amount,
			BINInq: binInq{Group: "A", CardType: "A", BINNum: bin},
		},
	}

	g.applySubMerchant(&body.Terminal, &body.SubMerchantID)

	response, err := g.post(ctx, body)
	if err != nil {
		return anadolupay.BinResponse{}, err
	}

	if responseCode(response) != successCode {
		return anadolupay.BinNotFound(response), nil
	}

	info := binInfoOf(response)
	if len(info) == 0 {
		return anadolupay.BinNotFound(response), nil
	}

	result := anadolupay.BinResponse{
		Found:    true,
		BankName: driver.Pick(info, "BankName", "Bank"),
		Type:     cardTypeOf(driver.Pick(info, "CardType")),
		Raw:      response,
	}

	if brand := driver.Pick(info, "CardBrand", "Brand"); brand != "" {
		result.Brand = strings.ToLower(brand)
	}

	return result, nil
}

// SupportedRecurringFrequencies, Garanti'nin desteklediği tekrar
// frekanslarını döndürür. Yıllık tekrar desteklenmez.
func (g *Gateway) SupportedRecurringFrequencies() []anadolupay.RecurringFrequency {
	frequencies := make([]anadolupay.RecurringFrequency, 0, len(recurringFrequencies))

	for _, frequency := range anadolupay.RecurringFrequencies() {
		if _, ok := recurringFrequencies[frequency]; ok {
			frequencies = append(frequencies, frequency)
		}
	}

	return frequencies
}

// terminalData, her istekte tekrar eden terminal düğümünü kurar.
//
// İade ve iptal isteklerinde terminal kullanıcısı ayrı olabilir.
func (g *Gateway) terminalData(refund bool, hash string) terminal {
	user := g.username
	if refund {
		user = g.refundUsername
	}

	return terminal{
		ProvUserID: user,
		UserID:     user,
		HashData:   hash,
		ID:         g.terminalID,
		MerchantID: g.merchantID,
	}
}

// applySubMerchant, bayi kodunu yapılandırılan düğüme yazar.
//
// Bayi terminallerinde Garanti her finansal istekte bayi kodunu zorunlu
// tutar. Alan gitmezse işlem 0809 ("SubMerchantID alanında bayii kodunun
// gönderilmesi zorunludur") ile reddedilir.
//
// Alan imza hesaplandıktan sonra ekleniyor ve bu güvenli. İstek imzası
// sabit beş alan üzerinden hesaplanıyor, bayi kodu o listede yok.
func (g *Gateway) applySubMerchant(node *terminal, root *string) {
	if g.subMerchantID == "" {
		return
	}

	switch g.placement {
	case SubMerchantAtRoot:
		*root = g.subMerchantID
	default:
		node.SubMerchantID = g.subMerchantID
	}
}

// post, isteği XML olarak gönderir.
func (g *Gateway) post(ctx context.Context, body any) (map[string]any, error) {
	document, err := bankxml.Encode(body, charset.UTF8, true)
	if err != nil {
		return nil, err
	}

	return g.transport.PostXML(ctx, "", document, nil)
}

func (g *Gateway) mode() string {
	if g.testMode {
		return "TEST"
	}

	return "PROD"
}

// is3DSuccess, 3D doğrulamasının başarılı olup olmadığını bildirir.
//
// Garanti'de mdstatus 1-4 arası değerler başarılı sayılır. 2, 3 ve 4
// kart sahibinin ya da bankanın 3D'ye katılmadığı yarı güvenli
// akışlardır ve sahtecilik sorumluluğu satıcıya geçer.
func is3DSuccess(payload map[string]any) bool {
	switch driver.Pick(payload, "mdstatus") {
	case "1", "2", "3", "4":
		return true
	default:
		return false
	}
}

// responseCode, yanıt kodunu Transaction.Response.Code alanından okur.
func responseCode(response map[string]any) string {
	transaction, ok := response["Transaction"].(map[string]any)
	if !ok {
		return ""
	}

	node, ok := transaction["Response"].(map[string]any)
	if !ok {
		return ""
	}

	return driver.Pick(node, "Code")
}

// refRetNum, işlemin banka referans numarasını okur. İade, iptal ve
// provizyon kapama bu numarayla eşlenir.
func refRetNum(response map[string]any) string {
	transaction, ok := response["Transaction"].(map[string]any)
	if !ok {
		return ""
	}

	return driver.Pick(transaction, "RetrefNum")
}

func errorMessage(response map[string]any) string {
	transaction, ok := response["Transaction"].(map[string]any)
	if !ok {
		return ""
	}

	node, ok := transaction["Response"].(map[string]any)
	if !ok {
		return ""
	}

	return driver.Pick(node, "ErrorMsg", "SysErrMsg", "Message")
}

// binInfoOf, BIN sorgusu yanıtından kart bilgisini çıkarır. Banka tek
// kayıt da liste de döndürebiliyor.
func binInfoOf(response map[string]any) map[string]any {
	transaction, ok := response["Transaction"].(map[string]any)
	if !ok {
		return nil
	}

	list, ok := transaction["BINList"].(map[string]any)
	if !ok {
		return nil
	}

	switch info := list["BINInfo"].(type) {
	case map[string]any:
		return info

	case []any:
		if len(info) == 0 {
			return nil
		}

		first, _ := info[0].(map[string]any)

		return first

	default:
		return nil
	}
}

// cardTypeOf, Garanti kart tipini paketin ortak karşılığına çevirir.
func cardTypeOf(cardType string) string {
	switch strings.ToUpper(cardType) {
	case "C", "CREDIT":
		return anadolupay.CardTypeCredit
	case "D", "DEBIT":
		return anadolupay.CardTypeDebit
	default:
		return ""
	}
}

func mapPaymentResponse(response map[string]any, orderID string) anadolupay.PaymentResponse {
	approved := responseCode(response) == successCode

	paymentID := refRetNum(response)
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
		result.ErrorCode = responseCode(response)
	}

	return result
}

// transactionType, işlem tipini döndürür. Satış sales, ön provizyon
// preauth.
func transactionType(data anadolupay.CreatePaymentData) string {
	if data.PreAuthorization {
		return typePreAuth
	}

	return typeSales
}

// installmentField, taksit alanını döndürür. Garanti tek çekimde alanı
// boş bekler.
func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return strconv.Itoa(data.Installments())
	}

	return ""
}

// recurringPlanOf, ödeme verisindeki tekrarlayan ödeme planını okur.
func recurringPlanOf(data anadolupay.CreatePaymentData) (*anadolupay.RecurringPlan, error) {
	value, ok := data.Metadata["recurring"]
	if !ok {
		return nil, nil
	}

	plan, ok := value.(anadolupay.RecurringPlan)
	if !ok {
		pointer, ok := value.(*anadolupay.RecurringPlan)
		if !ok || pointer == nil {
			return nil, anadolupay.PaymentFailedError(
				"metadata[\"recurring\"] bir anadolupay.RecurringPlan olmalıdır",
				map[string]any{"driver": driverName},
			)
		}

		plan = *pointer
	}

	if err := plan.Validate(); err != nil {
		return nil, err
	}

	return &plan, nil
}

// recurringBlock, planı bankanın beklediği bloğa çevirir.
func recurringBlock(plan anadolupay.RecurringPlan) (*recurring, error) {
	cycle, err := plan.FrequencyCode(recurringFrequencies)
	if err != nil {
		return nil, err
	}

	startDate := ""
	if plan.StartDate != nil {
		startDate = plan.StartDate.Format("20060102")
	}

	return &recurring{
		TotalPaymentNum:   strconv.Itoa(plan.PaymentCount),
		FrequencyType:     cycle,
		FrequencyInterval: strconv.Itoa(plan.Interval),
		Type:              "R",
		StartDate:         startDate,
	}, nil
}
