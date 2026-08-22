package anadolupay

import (
	"html"
	"sort"
	"strings"
)

// PaymentModel, ödemenin hangi güvenlik akışıyla yürütüleceğini belirler.
type PaymentModel string

const (
	// Model3DSecure: kimlik doğrulama sonrası ayrı bir provizyon isteği
	// atılır. Doğrulama başarılı olsa bile provizyon reddedilebilir, bu
	// yüzden iki adımın ikisi de izlenmelidir.
	Model3DSecure PaymentModel = "3d"

	// Model3DPay: kimlik doğrulama ve provizyon tek adımda banka
	// tarafında yapılır.
	Model3DPay PaymentModel = "3d_pay"

	// Model3DHost: kart bilgileri de dahil tüm form banka tarafında
	// toplanır; kart verisi satıcı sunucusuna hiç uğramaz.
	Model3DHost PaymentModel = "3d_host"

	// ModelNonSecure: 3D doğrulaması olmadan doğrudan provizyon. Sahtecilik
	// sorumluluğu satıcıda kalır.
	ModelNonSecure PaymentModel = "regular"
)

// CreatePaymentData, yeni bir ödeme başlatmak için gereken verileri
// taşır.
//
// Yapı doğrudan alan atamasıyla kurulur; varsayılanlar
// [CreatePaymentData.WithDefaults] ile uygulanır ve sürücüler işe
// başlamadan önce onu çağırır.
type CreatePaymentData struct {
	// Amount, ödeme tutarıdır. Para birimi tutarın kendisinde taşınır.
	Amount Money

	// OrderID, satıcı sistemindeki benzersiz sipariş referansıdır. Boş
	// bırakılırsa WithDefaults tarafından üretilir.
	OrderID string

	Customer map[string]any

	SuccessURL string
	FailURL    string

	// Metadata, sürücüye özel ek alanları taşır (bankaya göre değişen
	// referans numaraları, kampanya kodları, tekrarlayan ödeme planı).
	Metadata map[string]any

	Card *CardData

	// Installment, taksit sayısıdır; 0 veya 1 tek çekim demektir.
	Installment int

	Model PaymentModel

	IP string

	Lang string

	// PreAuthorization true ise tutar bloke edilir ama tahsil edilmez;
	// tahsilat sonradan [PreAuthorizer.Capture] ile yapılır.
	PreAuthorization bool
}

// WithDefaults, eksik alanları varsayılanlarıyla doldurmuş bir kopya
// döndürür: sipariş numarası boşsa üretilir, ödeme modeli 3D Secure,
// dil "tr", taksit en az 1 olur.
//
// Üretimin okuma anında değil burada yapılmasının nedeni,
// idempotentliktir: sipariş numarasını her okuyuşta yeniden üretmek,
// ödeme ile geri dönüş adresine yazılan numaranın farklı olmasına yol
// açar ve işlem eşlenemez hâle gelir.
func (d CreatePaymentData) WithDefaults(options ...OrderNumberOption) (CreatePaymentData, error) {
	normalized := d

	if normalized.OrderID == "" {
		orderID, err := MakeOrderNumber(options...)
		if err != nil {
			return CreatePaymentData{}, err
		}

		normalized.OrderID = orderID
	}

	if normalized.Model == "" {
		normalized.Model = Model3DSecure
	}

	if normalized.Lang == "" {
		normalized.Lang = "tr"
	}

	if normalized.Installment < 1 {
		normalized.Installment = 1
	}

	return normalized, nil
}

// AsPreAuthorization, aynı veriden ön provizyon isteği üretir.
func (d CreatePaymentData) AsPreAuthorization() CreatePaymentData {
	d.PreAuthorization = true

	return d
}

// Installments, taksit sayısını normalize eder; tek çekimde 1 döner.
func (d CreatePaymentData) Installments() int {
	if d.Installment > 1 {
		return d.Installment
	}

	return 1
}

// ClientIP, müşteri IP'sini döndürür; alan boşsa Customer["ip"]'ye,
// o da yoksa 127.0.0.1'e düşer.
//
// Yedeğin var olmasının nedeni bazı bankaların IP alanını zorunlu
// tutması ve boş gönderildiğinde isteği reddetmesidir.
func (d CreatePaymentData) ClientIP() string {
	if d.IP != "" {
		return d.IP
	}

	if ip := lookupString(d.Customer, "ip"); ip != "" {
		return ip
	}

	return "127.0.0.1"
}

// ResolvedCard, kart bilgisini döndürür; alan boşsa Customer["card"]
// kaydından üretmeyi dener. Kart hiç verilmemişse (nil, nil) döner —
// 3D Host akışında kart satıcıya hiç uğramaz, bu beklenen durumdur.
func (d CreatePaymentData) ResolvedCard() (*CardData, error) {
	if d.Card != nil {
		return d.Card, nil
	}

	raw, ok := lookupMap(d.Customer, "card")
	if !ok {
		return nil, nil
	}

	return CardFromMap(raw)
}

// Meta, sürücüye özel bir ek alanı okur.
func (d CreatePaymentData) Meta(key string) (any, bool) {
	value, ok := d.Metadata[key]

	return value, ok
}

// MetaString, sürücüye özel bir ek alanı dizgi olarak okur.
func (d CreatePaymentData) MetaString(key string) string {
	return lookupString(d.Metadata, key)
}

// defaultFormID, üretilen 3D formunun varsayılan HTML kimliğidir.
const defaultFormID = "anadolupay-3d-form"

// PaymentResponse, ödeme başlatma isteğinin sonucudur.
//
// Türk banka sanal POS'larında 3D Secure akışı bir GET yönlendirmesi
// değil, bankanın 3D geçidine yapılan bir HTML form POST'udur — bu
// yüzden yanıt RedirectURL yerine FormAction ve FormFields taşıyabilir.
type PaymentResponse struct {
	Success bool

	PaymentID string

	RedirectURL string

	ErrorMessage string
	ErrorCode    string

	// Raw, sağlayıcının ham yanıtıdır. Loglanmadan önce [Scrub] ile
	// temizlenmelidir.
	Raw map[string]any

	// FormAction, 3D formunun POST edileceği banka adresidir.
	FormAction string

	// FormFields, 3D formunun gizli alanlarıdır.
	FormFields map[string]string

	// FormMethod boş bırakılırsa POST kabul edilir.
	FormMethod string

	// HTMLContent, bankanın hazır döndürdüğü tam 3D sayfasıdır (Kuveyt
	// Türk ve iyzico gibi sağlayıcılar form alanları yerine sayfanın
	// kendisini döner).
	HTMLContent string
}

// Method, form gönderim yöntemini döndürür; belirtilmemişse POST.
func (r PaymentResponse) Method() string {
	if r.FormMethod == "" {
		return "POST"
	}

	return r.FormMethod
}

// RequiresForm, müşterinin bankaya POST edilmesi gereken bir 3D formu
// olup olmadığını bildirir.
func (r PaymentResponse) RequiresForm() bool {
	return r.HTMLContent != "" || (r.FormAction != "" && len(r.FormFields) > 0)
}

// HTMLForm, 3D Secure formunu kendini gönderen bir HTML belgesi olarak
// üretir. Dönen HTML doğrudan yanıt gövdesine yazılabilir.
//
// formID boş verilirse varsayılan kimlik kullanılır. Form gerekmiyorsa
// boş dizgi döner.
func (r PaymentResponse) HTMLForm(formID string) string {
	if r.HTMLContent != "" {
		return r.HTMLContent
	}

	if !r.RequiresForm() {
		return ""
	}

	if formID == "" {
		formID = defaultFormID
	}

	// Alanlar ada göre sıralanır. Go'da map gezinme sırası rastgeledir;
	// sıralamadan üretilen HTML her çağrıda farklı çıkar ve bu hem
	// testleri kırılgan yapar hem de hata ayıklamada iki çıktıyı
	// karşılaştırmayı imkânsız hâle getirir. Form alanlarının sırası
	// bankaya gönderim açısından anlamsızdır.
	names := make([]string, 0, len(r.FormFields))
	for name := range r.FormFields {
		names = append(names, name)
	}

	sort.Strings(names)

	var inputs strings.Builder
	for _, name := range names {
		inputs.WriteString(`<input type="hidden" name="`)
		inputs.WriteString(html.EscapeString(name))
		inputs.WriteString(`" value="`)
		inputs.WriteString(html.EscapeString(r.FormFields[name]))
		inputs.WriteString(`">`)
	}

	escapedID := html.EscapeString(formID)

	var document strings.Builder
	document.WriteString(`<!DOCTYPE html><html lang="tr"><head><meta charset="UTF-8">`)
	document.WriteString(`<title>Yönlendiriliyorsunuz…</title></head>`)
	document.WriteString(`<body onload="document.getElementById('` + escapedID + `').submit();">`)
	document.WriteString(`<form id="` + escapedID + `" method="` + html.EscapeString(r.Method()) +
		`" action="` + html.EscapeString(r.FormAction) + `">`)
	document.WriteString(inputs.String())
	// Betik çalışmazsa müşteri elle devam edebilsin: 3D formu
	// gönderilmezse ödeme sessizce yarıda kalır.
	document.WriteString(`<noscript><button type="submit">Ödemeye devam et</button></noscript>`)
	document.WriteString(`</form></body></html>`)

	return document.String()
}
