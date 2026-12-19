// Package asseco, Asseco/Payten NestPay (eski adıyla EST) sanal POS
// sürücüsünü sunar.
//
// Türkiye'de en yaygın sanal POS altyapısıdır. Akbank, İş Bankası,
// Ziraat Bankası, Halkbank, QNB Finansbank, TEB, Şekerbank, Anadolubank
// ve ING aynı protokolü kullanır. Bu yüzden sürücü jeneriktir. Banka
// adı yapılandırmada verilir ve yalnızca günlüklerle hata bağlamlarında
// görünür.
//
// # İmza
//
// 3D formu hashAlgorithm=ver3 ile imzalanır. Alanlar adlarına göre
// büyük/küçük harf duyarsız sıralanır, hash/encoding/nationalidno
// çıkarılır, sona gizli anahtar eklenir, değerler "|" ile birleştirilir
// ve sonucun sha512 özeti base64 kodlanır.
//
// # Kodlama
//
// Provizyon, iade ve sorgu istekleri CC5Request kök elemanlı XML'dir ve
// ISO-8859-9 ile kodlanır. Gövde gerçek baytlarla gönderilir. Dizgi
// olarak taşınıp ağ katmanında yeniden kodlanması Türkçe karakterleri
// bozar ve tutar/ad alanları imzaya girdiği için işlem reddedilir.
//
// Başarı ölçütü ProcReturnCode alanının "00" olmasıdır.
package asseco

import (
	"context"
	"log/slog"
	"net/http"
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
	_ anadolupay.RecurringPayer      = (*Gateway)(nil)
)

const (
	// successCode, bankanın başarılı işlem için döndürdüğü kodudur.
	successCode = "00"

	// encoding, istek ve yanıt gövdelerinin kodlamasıdır.
	encoding = charset.Latin5

	// randomLength, imzaya giren rnd alanının uzunluğudur.
	randomLength = 24
)

// recurringFrequencies, NestPay'in tekrar frekansı kodlarıdır.
var recurringFrequencies = map[anadolupay.RecurringFrequency]string{
	anadolupay.FrequencyDay:   "D",
	anadolupay.FrequencyWeek:  "W",
	anadolupay.FrequencyMonth: "M",
	anadolupay.FrequencyYear:  "Y",
}

// Config, [New] için yapılandırmadır.
type Config struct {
	// Bank, günlüklerde ve hata bağlamlarında görünen banka adıdır
	// (örn. "isbank"). Zorunlu değil. Verilmezse "nestpay".
	Bank string

	// ClientID, üye işyeri numarasıdır. Username ve Password API
	// kullanıcısının bilgileridir. SecretKey 3D imzasının anahtarıdır.
	// Dördü de zorunludur.
	ClientID  string
	Username  string
	Password  string
	SecretKey string

	// PaymentAPIURL, XML uçlarının adresidir. Zorunlu.
	PaymentAPIURL string

	// Gateway3DURL, 3D formunun POST edileceği adrestir. 3D modelleri
	// için zorunlu.
	Gateway3DURL string

	// Gateway3DHostURL verilirse 3D Host modelinde bu adres kullanılır.
	// NestPay tek bir geçit kullandığı için genellikle gerekmez.
	Gateway3DHostURL string

	// TestMode, isteklere T modunu yazar. İşlem bankaya ulaşır ama
	// finansal kayda geçmez.
	TestMode bool

	// Lang, ödeme verisinde dil belirtilmediğinde kullanılır. Verilmezse
	// "tr".
	Lang string

	// DisableHashVerification, dönüş imzasının doğrulanmasını kapatır.
	//
	// Sıfır değeri (false) doğrulamanın açık olduğu güvenli durumdur.
	DisableHashVerification bool

	Timeout    time.Duration
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Gateway, NestPay ailesinin sanal POS geçididir. Eşzamanlı kullanıma
// uygundur.
type Gateway struct {
	bank             string
	clientID         string
	username         string
	password         string
	secretKey        string
	gateway3DURL     string
	gateway3DHostURL string
	testMode         bool
	lang             string
	verifyHash       bool
	transport        *transport.Client
}

// New, yapılandırmadan bir NestPay geçidi üretir.
func New(config Config) (*Gateway, error) {
	missing := make([]string, 0, 5)

	for _, required := range []struct {
		name  string
		value string
	}{
		{"ClientID", config.ClientID},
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
			"NestPay yapılandırması eksik: "+strings.Join(missing, ", "),
			map[string]any{"missing": missing},
		)
	}

	bank := config.Bank
	if bank == "" {
		bank = "nestpay"
	}

	lang := config.Lang
	if lang == "" {
		lang = "tr"
	}

	return &Gateway{
		bank:             bank,
		clientID:         config.ClientID,
		username:         config.Username,
		password:         config.Password,
		secretKey:        config.SecretKey,
		gateway3DURL:     config.Gateway3DURL,
		gateway3DHostURL: config.Gateway3DHostURL,
		testMode:         config.TestMode,
		lang:             lang,
		verifyHash:       !config.DisableHashVerification,
		transport: &transport.Client{
			Driver:     bank,
			BaseURL:    config.PaymentAPIURL,
			Timeout:    config.Timeout,
			HTTPClient: config.HTTPClient,
			Logger:     config.Logger,
			Encoding:   encoding,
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

	fields, err := g.formFields(normalized)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	action := g.gateway3DURL
	if normalized.Model == anadolupay.Model3DHost && g.gateway3DHostURL != "" {
		action = g.gateway3DHostURL
	}

	if action == "" {
		return anadolupay.PaymentResponse{}, anadolupay.PaymentFailedError(
			"NestPay 3D modeli için Gateway3DURL tanımlanmalıdır",
			map[string]any{"bank": g.bank, "orderId": normalized.OrderID},
		)
	}

	return anadolupay.PaymentResponse{
		Success:    true,
		PaymentID:  normalized.OrderID,
		FormAction: action,
		FormFields: fields,
		Raw:        map[string]any{"formFields": fields},
	}, nil
}

// PreAuthorize, tutarı bloke eder ama tahsil etmez.
func (g *Gateway) PreAuthorize(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	return g.CreatePayment(ctx, data.AsPreAuthorization())
}

// formFields, 3D formunun imzalı alanlarını kurar.
func (g *Gateway) formFields(data anadolupay.CreatePaymentData) (map[string]string, error) {
	currency, err := data.Amount.NumericCurrency()
	if err != nil {
		return nil, err
	}

	successURL, err := driver.RequireURL(g.bank, data.SuccessURL, "SuccessURL")
	if err != nil {
		return nil, err
	}

	failURL := data.FailURL
	if failURL == "" {
		failURL = successURL
	}

	random, err := driver.RandomHex(g.bank, randomLength)
	if err != nil {
		return nil, err
	}

	language := data.Lang
	if language == "" {
		language = g.lang
	}

	inputs := map[string]any{
		"hashAlgorithm": "ver3",
		"clientid":      g.clientID,
		"storetype":     storeType(data.Model),
		"amount":        data.Amount.NaturalString(),
		"oid":           data.OrderID,
		"okUrl":         successURL,
		"failUrl":       failURL,
		"rnd":           random,
		"lang":          language,
		"currency":      currency,
		"taksit":        installmentField(data),
		"TranType":      transactionType(data),
	}

	// 3D Host modelinde kart bilgileri banka sayfasında toplanır ve
	// satıcı sunucusuna hiç uğramaz.
	if data.Model != anadolupay.Model3DHost {
		card, err := driver.RequireCard(g.bank, data)
		if err != nil {
			return nil, err
		}

		inputs["pan"] = card.Number
		inputs["Ecom_Payment_Card_ExpDate_Month"] = card.ExpireMonth
		inputs["Ecom_Payment_Card_ExpDate_Year"] = card.ExpireYearShort()
		inputs["cv2"] = card.CVV
	}

	// Tekrarlayan ödeme planı 3D formunda değil provizyon isteğinde
	// taşınır. Burada yalnızca tutarlılığı denetlenir.
	if _, err := recurringPlanOf(data); err != nil {
		return nil, err
	}

	inputs["hash"] = createHash(inputs, g.secretKey)

	fields := make(map[string]string, len(inputs))
	for key, value := range inputs {
		fields[key] = anadolupay.StringValue(value)
	}

	return fields, nil
}

// Verify, bankanın 3D dönüşünü doğrular.
//
// 3D Secure modelinde doğrulamadan sonra ayrı bir provizyon isteği
// gerekir. 3D Pay ve 3D Host modellerinde banka provizyonu kendisi
// yapar ve sonuç dönüşte gelir. Model, bankanın dönüşte geri gönderdiği
// storetype alanından okunur.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := driver.RejectDuplicateKeys(g.bank, data.Payload); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	if g.verifyHash && !g.checkCallbackHash(data.Payload) {
		return anadolupay.VerificationResponse{}, anadolupay.InvalidSignatureError(g.bank, map[string]any{
			"reason":  "hash_mismatch",
			"orderId": orderIDOf(data.Payload),
		})
	}

	// NestPay'de yalnızca mdStatus 1 tam 3D doğrulaması sayılır. 2, 3, 4
	// gibi değerler doğrulamanın atlandığı akışlardır ve sahtecilik
	// sorumluluğu satıcıya geçer.
	if driver.Pick(data.Payload, "mdStatus") != "1" {
		return anadolupay.VerificationResponse{
			Success:   false,
			PaymentID: orderIDOf(data.Payload),
			Status:    anadolupay.VerificationFailed,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	if !requiresProvision(data.Payload) {
		approved := driver.Pick(data.Payload, "ProcReturnCode") == successCode

		status := anadolupay.VerificationFailed
		if approved {
			status = anadolupay.VerificationSuccess
		}

		paymentID := driver.Pick(data.Payload, "TransId")
		if paymentID == "" {
			paymentID = orderIDOf(data.Payload)
		}

		return anadolupay.VerificationResponse{
			Success:   approved,
			PaymentID: paymentID,
			Status:    status,
			Raw:       map[string]any{"callback": data.Payload},
		}, nil
	}

	provision, err := g.provision(ctx, data.Payload)
	if err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	approved := driver.Pick(provision, "ProcReturnCode") == successCode

	status := anadolupay.VerificationFailed
	if approved {
		status = anadolupay.VerificationSuccess
	}

	paymentID := driver.Pick(provision, "TransId")
	if paymentID == "" {
		paymentID = orderIDOf(data.Payload)
	}

	return anadolupay.VerificationResponse{
		Success:   approved,
		PaymentID: paymentID,
		Status:    status,
		Raw:       map[string]any{"callback": data.Payload, "provision": provision},
	}, nil
}

// checkCallbackHash, dönüş imzasını doğrular. Banka imzayı gönderdiği
// alanların tamamı üzerinden hesaplar. İmza alanının kendisi hesaptan
// çıkarılır.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "HASH")
	if incoming == "" {
		return false
	}

	return secureEqual(createHash(payload, g.secretKey), incoming)
}

// provision, 3D doğrulaması sonrası provizyon isteğini gönderir.
func (g *Gateway) provision(ctx context.Context, payload map[string]any) (map[string]any, error) {
	return g.post(ctx, provisionRequest{
		Name:                    g.username,
		Password:                g.password,
		ClientID:                g.clientID,
		Type:                    "Auth",
		IPAddress:               driver.Pick(payload, "clientIp", "ip"),
		OrderID:                 orderIDOf(payload),
		Total:                   driver.Pick(payload, "amount"),
		Currency:                driver.Pick(payload, "currency"),
		Taksit:                  driver.Pick(payload, "taksit"),
		Number:                  driver.Pick(payload, "md"),
		PayerTxnID:              driver.Pick(payload, "xid"),
		PayerSecurityLevel:      driver.Pick(payload, "eci"),
		PayerAuthenticationCode: driver.Pick(payload, "cavv"),
		Mode:                    g.mode(),
	})
}

// nonSecurePayment, 3D doğrulaması olmadan doğrudan provizyon yapar.
func (g *Gateway) nonSecurePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	card, err := driver.RequireCard(g.bank, data)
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

	request := authRequest{
		Name:      g.username,
		Password:  g.password,
		ClientID:  g.clientID,
		Type:      transactionType(data),
		IPAddress: data.ClientIP(),
		OrderID:   data.OrderID,
		Total:     data.Amount.NaturalString(),
		Currency:  currency,
		Taksit:    installmentField(data),
		Number:    card.Number,
		Expires:   card.Expiry("m/y"),
		Cvv2Val:   card.CVV,
		Mode:      g.mode(),
	}

	if plan != nil {
		block, err := recurringBlock(*plan)
		if err != nil {
			return anadolupay.PaymentResponse{}, err
		}

		request.PbOrder = block
	}

	response, err := g.post(ctx, request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// Refund, tam veya kısmi iade yapar. Tutar verilmezse banka tam iade
// uygular.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	request := reversalRequest{
		Name:     g.username,
		Password: g.password,
		ClientID: g.clientID,
		Type:     "Credit",
		OrderID:  data.PaymentID,
	}

	if data.Amount != nil {
		total := data.Amount.NaturalString()
		request.Total = &total
	}

	response, err := g.post(ctx, request)
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Cancel, gün sonu kapanmadan önce işlemi iptal eder.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	response, err := g.post(ctx, reversalRequest{
		Name:     g.username,
		Password: g.password,
		ClientID: g.clientID,
		Type:     "Void",
		OrderID:  data.PaymentID,
	})
	if err != nil {
		return anadolupay.RefundResponse{}, err
	}

	return g.mapReversal(response), nil
}

// Capture, ön provizyonu tahsile dönüştürür.
//
// Kapama tutarı ön provizyondan küçükse NestPay farkı Extra.PREAMT
// alanında ister. Bu tutar metadata["pre_auth_amount"] ile bildirilir.
func (g *Gateway) Capture(
	ctx context.Context,
	data anadolupay.CapturePaymentData,
) (anadolupay.PaymentResponse, error) {
	request := captureRequest{
		Name:     g.username,
		Password: g.password,
		ClientID: g.clientID,
		Type:     "PostAuth",
		OrderID:  data.OrderID,
	}

	if data.Amount != nil {
		total := data.Amount.NaturalString()
		request.Total = &total

		if preAuth := data.MetaString("pre_auth_amount"); preAuth != "" {
			amount, err := anadolupay.ParseDecimal(preAuth, data.Amount.Currency())
			if err != nil {
				return anadolupay.PaymentResponse{}, err
			}

			request.Extra = &extra{PreAmt: amount.NaturalString()}
		}
	}

	response, err := g.post(ctx, request)
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	return g.mapPaymentResponse(response, data.OrderID), nil
}

// OrderHistory, siparişin hareket dökümünü döndürür.
func (g *Gateway) OrderHistory(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (map[string]any, error) {
	return g.post(ctx, queryRequest{
		Name:     g.username,
		Password: g.password,
		ClientID: g.clientID,
		OrderID:  orderID,
		Extra:    &extra{OrderHistory: "QUERY"},
	})
}

// SupportedRecurringFrequencies, NestPay'in desteklediği tekrar
// frekanslarını döndürür.
func (g *Gateway) SupportedRecurringFrequencies() []anadolupay.RecurringFrequency {
	frequencies := make([]anadolupay.RecurringFrequency, 0, len(recurringFrequencies))

	for _, frequency := range anadolupay.RecurringFrequencies() {
		if _, ok := recurringFrequencies[frequency]; ok {
			frequencies = append(frequencies, frequency)
		}
	}

	return frequencies
}

// post, isteği ISO-8859-9 kodlu XML olarak gönderir.
func (g *Gateway) post(ctx context.Context, request any) (map[string]any, error) {
	body, err := bankxml.Encode(request, encoding, true)
	if err != nil {
		return nil, err
	}

	return g.transport.PostXML(ctx, "", body, nil)
}

func (g *Gateway) mapPaymentResponse(
	response map[string]any,
	orderID string,
) anadolupay.PaymentResponse {
	approved := driver.Pick(response, "ProcReturnCode") == successCode

	paymentID := driver.Pick(response, "TransId")
	if paymentID == "" {
		paymentID = orderID
	}

	result := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: paymentID,
		Raw:       response,
	}

	if !approved {
		result.ErrorMessage = driver.Pick(response, "ErrMsg")
		result.ErrorCode = driver.Pick(response, "ProcReturnCode")
	}

	return result
}

func (g *Gateway) mapReversal(response map[string]any) anadolupay.RefundResponse {
	approved := driver.Pick(response, "ProcReturnCode") == successCode

	result := anadolupay.RefundResponse{
		Success: approved,
		Raw:     response,
	}

	if approved {
		result.RefundID = driver.Pick(response, "TransId")
	} else {
		result.ErrorMessage = driver.Pick(response, "ErrMsg")
	}

	return result
}

// mode, NestPay işlem modunu döndürür. P canlı, T test. T
// gönderildiğinde işlem bankaya ulaşır ama finansal kayda geçmez.
func (g *Gateway) mode() string {
	if g.testMode {
		return "T"
	}

	return "P"
}

// requiresProvision, dönüşten sonra ayrı bir provizyon isteği gerekip
// gerekmediğini bildirir.
//
// Model bankanın dönüşte geri gönderdiği storetype alanından okunur.
// Alan gelmezse en güvenli varsayım klasik 3D Secure'dur. Fazladan bir
// provizyon isteği banka tarafından reddedilir, atlanmış bir provizyon
// ise ödemeyi sessizce tamamlanmamış bırakır.
func requiresProvision(payload map[string]any) bool {
	switch driver.Pick(payload, "storetype") {
	case "3d_pay", "3d_pay_hosting", "3d_host":
		return false
	default:
		return true
	}
}

// storeType, ödeme modelini bankanın storetype değerine çevirir.
func storeType(model anadolupay.PaymentModel) string {
	switch model {
	case anadolupay.Model3DPay:
		return "3d_pay"
	case anadolupay.Model3DHost:
		return "3d_host"
	case anadolupay.ModelNonSecure:
		return "regular"
	default:
		return "3d"
	}
}

// transactionType, işlem tipini döndürür. Satış Auth, ön provizyon
// PreAuth.
func transactionType(data anadolupay.CreatePaymentData) string {
	if data.PreAuthorization {
		return "PreAuth"
	}

	return "Auth"
}

// installmentField, taksit alanını döndürür. NestPay tek çekimde alanı
// boş bekler.
func installmentField(data anadolupay.CreatePaymentData) string {
	if data.Installments() > 1 {
		return anadolupay.StringValue(data.Installments())
	}

	return ""
}

// recurringPlanOf, ödeme verisindeki tekrarlayan ödeme planını okur ve
// tutarlılığını denetler.
func recurringPlanOf(data anadolupay.CreatePaymentData) (*anadolupay.RecurringPlan, error) {
	value, ok := data.Metadata["recurring"]
	if !ok {
		return nil, nil
	}

	plan, ok := value.(anadolupay.RecurringPlan)
	if !ok {
		if pointer, ok := value.(*anadolupay.RecurringPlan); ok && pointer != nil {
			plan = *pointer
		} else {
			return nil, anadolupay.PaymentFailedError(
				"metadata[\"recurring\"] bir anadolupay.RecurringPlan olmalıdır",
				nil,
			)
		}
	}

	if err := plan.Validate(); err != nil {
		return nil, err
	}

	return &plan, nil
}

// recurringBlock, tekrarlayan ödeme planını bankanın beklediği bloğa
// çevirir.
func recurringBlock(plan anadolupay.RecurringPlan) (*pbOrder, error) {
	cycle, err := plan.FrequencyCode(recurringFrequencies)
	if err != nil {
		return nil, err
	}

	return &pbOrder{
		OrderType:              "0",
		OrderFrequencyInterval: anadolupay.StringValue(plan.Interval),
		OrderFrequencyCycle:    cycle,
		TotalNumberPayments:    anadolupay.StringValue(plan.PaymentCount),
	}, nil
}

// orderIDOf, dönüşten sipariş numarasını okur.
func orderIDOf(payload map[string]any) string {
	return driver.Pick(payload, "oid", "OrderId", "ReturnOid")
}
