package payflex

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

const (
	testMerchantID = "000100000013506"
	testPassword   = "123456"
	testTerminalNo = "VP000579"
)

type capture struct {
	path   string
	fields url.Values
	// request, prmstr alanındaki XML'in çözülmüş hâli (varsa).
	request map[string]any
}

type recorder struct {
	mu       sync.Mutex
	captured []capture
}

func (r *recorder) add(item capture) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.captured = append(r.captured, item)
}

func (r *recorder) all() []capture {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := make([]capture, len(r.captured))
	copy(snapshot, r.captured)

	return snapshot
}

const (
	enrollPath  = "/enroll"
	paymentPath = "/vpos"
	queryPath   = "/search"
)

func stub(t *testing.T, handler func(path string, fields url.Values) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fields, _ := url.ParseQuery(string(raw))

		item := capture{path: r.URL.Path, fields: fields}

		if document := fields.Get("prmstr"); document != "" {
			item.request, _ = bankxml.Decode([]byte(document), charset.UTF8)
		}

		records.add(item)

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(handler(r.URL.Path, fields)))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		Bank:          "vakifbank",
		MerchantID:    testMerchantID,
		Password:      testPassword,
		TerminalNo:    testTerminalNo,
		PaymentAPIURL: server.URL + paymentPath,
		EnrollmentURL: server.URL + enrollPath,
		QueryAPIURL:   server.URL + queryPath,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(175, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer:   map[string]any{"email": "test@example.com"},
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4938460158754205",
			ExpireMonth: "11",
			ExpireYear:  "2024",
			CVV:         "290",
			Type:        "visa",
		},
	}
}

func veresResponse(status, paReq string) string {
	return `<VposResponse>
	<Message>
		<VERes>
			<Status>` + status + `</Status>
			<PaReq>` + paReq + `</PaReq>
			<ACSUrl>https://acs.example/verify</ACSUrl>
			<TermUrl>https://magaza.example/basarili</TermUrl>
			<MD>MD-DEGER</MD>
		</VERes>
	</Message>
</VposResponse>`
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchantID,
		Password:      testPassword,
		TerminalNo:    testTerminalNo,
		PaymentAPIURL: "https://payflex.example",
	}

	fields := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"Password":      func(c *Config) { c.Password = "" },
		"TerminalNo":    func(c *Config) { c.TerminalNo = "" },
		"PaymentAPIURL": func(c *Config) { c.PaymentAPIURL = "" },
	}

	for field, clear := range fields {
		config := full
		clear(&config)

		if _, err := New(config); err == nil {
			t.Errorf("%s eksikken yapılandırma kabul edildi", field)
		}
	}
}

// MPI kayıt isteği düz form alanları bekler, prmstr içinde XML değil.
// XML gönderildiğinde banka alanları hiç okumuyor ve yanıltıcı bir
// "2030 Invalid expire date" döndürüyor.
func TestKayitIstegiDuzFormAlanlariGonderir(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", "PAREQ-DEGERI")
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	item := captured.all()[0]

	if item.path != enrollPath {
		t.Errorf("kayıt isteği yolu = %q", item.path)
	}

	// Kritik: prmstr alanı bulunmamalı.
	if item.fields.Get("prmstr") != "" {
		t.Error("kayıt isteği prmstr içinde XML gönderdi")
	}

	expected := map[string]string{
		"MerchantId":       testMerchantID,
		"MerchantPassword": testPassword,
		"PurchaseAmount":   "1.75",
		"Currency":         "949",
		"SuccessUrl":       "https://magaza.example/basarili",
		"FailureUrl":       "https://magaza.example/basarisiz",
		"Pan":              "4938460158754205",
		"ExpiryDate":       "2411",
		"BrandName":        "100",
		"IsRecurring":      "false",
	}

	for key, want := range expected {
		if item.fields.Get(key) != want {
			t.Errorf("%s = %q, beklenen %q", key, item.fields.Get(key), want)
		}
	}

	if len(item.fields.Get("VerifyEnrollmentRequestId")) != randomLength {
		t.Errorf("kayıt kimliği uzunluğu = %d", len(item.fields.Get("VerifyEnrollmentRequestId")))
	}

	// 3D formu kartı çıkaran bankanın ACS adresine gider.
	if response.FormAction != "https://acs.example/verify" {
		t.Errorf("form adresi = %q", response.FormAction)
	}

	if response.FormFields["PaReq"] != "PAREQ-DEGERI" || response.FormFields["MD"] != "MD-DEGER" {
		t.Errorf("form alanları eksik: %v", response.FormFields)
	}
}

// Kart 3D programına dâhil değilse (N) ya da işlem yapılamıyorsa (U)
// anlamlı hata dönmeli.
func TestKayitDurumlari(t *testing.T) {
	tests := map[string]string{
		"N": "3-D Secure programına dâhil değil",
		"U": "gerçekleştirilemiyor",
	}

	for status, fragment := range tests {
		gateway, _ := stub(t, func(path string, fields url.Values) string {
			return veresResponse(status, "")
		})

		_, err := gateway.CreatePayment(context.Background(), payment())
		if err == nil {
			t.Errorf("%s durumunda hata beklendi", status)

			continue
		}

		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("%s hatası açıklayıcı değil: %v", status, err)
		}
	}
}

func TestKayitBeklenmeyenYanit(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ErrorMessage>2030 Invalid expire date</ErrorMessage></VposResponse>`
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err == nil {
		t.Fatal("VERes düğümü yokken hata beklendi")
	}
}

// Bazı kurulumlarda PaReq klasik bir 3DS bloğu değil, kendi kendini
// gönderen bir HTML sayfasının base64'ü. O durumda doğrulama sayfası
// ACSUrl'de değil, sayfanın içindeki form hedefinde.
func TestGomuluAcsFormu(t *testing.T) {
	html := `<html><body onload="document.forms[0].submit()">
		<form action="https://bkm.example/go?a=1&amp;b=2" method="post">
			<input type="hidden" name="rid" value="R-123">
			<input type="hidden" name="token" value="T&amp;456">
		</form>
	</body></html>`

	paReq := base64.StdEncoding.EncodeToString([]byte(html))

	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", paReq)
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	// ACSUrl değil, gömülü formun hedefi kullanılmalı.
	if response.FormAction != "https://bkm.example/go?a=1&b=2" {
		t.Errorf("form adresi = %q", response.FormAction)
	}

	if response.FormFields["rid"] != "R-123" {
		t.Errorf("gömülü alan okunmadı: %v", response.FormFields)
	}

	// HTML varlıkları çözülmeli.
	if response.FormFields["token"] != "T&456" {
		t.Errorf("varlık çözümlenmedi: %q", response.FormFields["token"])
	}
}

// PaReq base64 HTML değilse klasik ACS yolu kullanılmalı.
func TestGomuluFormOlmayanPaReq(t *testing.T) {
	action, inputs := embeddedForm("bu base64 degil !!!")

	if action != "" || inputs != nil {
		t.Errorf("geçersiz base64 gömülü form sanıldı: %q %v", action, inputs)
	}

	// Geçerli base64 ama form içermiyor.
	action, _ = embeddedForm(base64.StdEncoding.EncodeToString([]byte("<html>yok</html>")))

	if action != "" {
		t.Errorf("formsuz HTML gömülü form sanıldı: %q", action)
	}
}

func TestKayitTaksitVeAltBayi(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fields, _ := url.ParseQuery(string(raw))

		if fields.Get("InstallmentCount") != "6" {
			t.Errorf("taksit = %q", fields.Get("InstallmentCount"))
		}

		if fields.Get("MerchantType") != "2" || fields.Get("SubMerchantId") != "ALT001" {
			t.Errorf("alt bayi alanları eksik: %v", fields)
		}

		_, _ = w.Write([]byte(veresResponse("Y", "PAREQ")))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		Password:      testPassword,
		TerminalNo:    testTerminalNo,
		PaymentAPIURL: server.URL,
		EnrollmentURL: server.URL,
		HTTPClient:    server.Client(),
		MerchantType:  2,
		SubMerchantID: "ALT001",
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	data := payment()
	data.Installment = 6

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
}

// Alt bayi tanımlı değilse alanlar hiç gönderilmez.
func TestAltBayiTanimsizsaGonderilmez(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", "PAREQ")
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	fields := captured.all()[0].fields

	if fields.Has("MerchantType") || fields.Has("SubMerchantId") {
		t.Errorf("alt bayi alanları gereksiz gönderildi: %v", fields)
	}
}

// PayFlex dönüşü imza taşımaz; doğrulama MPI'nın bildirdiği Status
// alanına dayanır.
func TestVerifyStatusY(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode><TransactionId>TRX9</TransactionId></VposResponse>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"Status":                    "Y",
			"Eci":                       "05",
			"Cavv":                      "CAVV-DEGER",
			"VerifyEnrollmentRequestId": "MPI-1",
			"OrderId":                   "ODMTEST1",
		},
		Order: map[string]any{"id": "ODMTEST1", "amount": "1.75", "currency": "TRY", "ip": "10.0.0.1"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX9" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != paymentPath {
		t.Errorf("provizyon yolu = %q", item.path)
	}

	// Provizyon isteği prmstr içinde XML olarak gider.
	if item.fields.Get("prmstr") == "" {
		t.Fatal("provizyon isteği prmstr taşımıyor")
	}

	// Bildirim taşımamalı: PayFlex bildirimle gelen alanı okumuyor.
	if strings.Contains(item.fields.Get("prmstr"), "<?xml") {
		t.Errorf("prmstr XML bildirimi taşıyor: %s", item.fields.Get("prmstr"))
	}

	request := item.request

	if request["MpiTransactionId"] != "MPI-1" || request["CAVV"] != "CAVV-DEGER" || request["ECI"] != "05" {
		t.Errorf("3D alanları eksik: %v", request)
	}

	if request["CurrencyAmount"] != "1.75" || request["CurrencyCode"] != "949" {
		t.Errorf("tutar alanları yanlış: %v", request)
	}

	// Kart verilmediyse kart alanları gönderilmemeli: bazı kurulumlar
	// kart gönderilmesini 1127 ile reddediyor.
	for _, field := range []string{"Pan", "Cvv", "Expiry"} {
		if _, ok := request[field]; ok {
			t.Errorf("kart alanı gereksiz gönderildi: %s", field)
		}
	}
}

func TestVerifyStatusBasarisiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return ""
	})

	for _, status := range []string{"N", "A", "E", ""} {
		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"Status": status, "OrderId": "ODMTEST1"},
		})
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", status, err)
		}

		if response.Success {
			t.Errorf("%q durumu başarılı sayıldı", status)
		}
	}

	if len(captured.all()) != 0 {
		t.Error("başarısız doğrulamada provizyon istendi")
	}
}

// Kart verildiyse alanlar iletilir.
func TestVerifyKartVerilirse(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode></VposResponse>`
	})

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"Status": "Y"},
		Order: map[string]any{
			"id": "ODMTEST1",
			"card": map[string]any{
				"number": "4938460158754205",
				"month":  "11",
				"year":   "2024",
				"cvv":    "290",
			},
		},
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0].request

	if request["Pan"] != "4938460158754205" || request["Cvv"] != "290" {
		t.Errorf("kart alanları iletilmedi: %v", request)
	}

	// PayFlex bu uçta yıl-ay sırasını dört haneli yılla bekler.
	if request["Expiry"] != "202411" {
		t.Errorf("son kullanma = %v, beklenen 202411", request["Expiry"])
	}
}

func TestVerifySiparisBaglamiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return ""
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"Status": "Y"},
	})

	if err == nil {
		t.Fatal("sipariş bağlamı olmadan hata beklendi")
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode><TransactionId>TRX1</TransactionId></VposResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	if request["TransactionType"] != "Sale" {
		t.Errorf("işlem tipi = %v", request["TransactionType"])
	}

	// PayFlex tutarı ondalıklı bekler.
	if request["CurrencyAmount"] != "1.75" {
		t.Errorf("tutar = %v, beklenen 1.75", request["CurrencyAmount"])
	}

	if request["TerminalNo"] != testTerminalNo {
		t.Errorf("terminal = %v", request["TerminalNo"])
	}
}

func TestNonSecureOnProvizyon(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode></VposResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.PreAuthorization = true

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if captured.all()[0].request["TransactionType"] != "Auth" {
		t.Errorf("ön provizyonda işlem tipi = %v", captured.all()[0].request["TransactionType"])
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>2001</ResultCode><ResultDetail>Yetersiz bakiye</ResultDetail></VposResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success || response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "2001" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func TestRefundVeCancel(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode><TransactionId>REV1</TransactionId></VposResponse>`
	})

	amount := anadolupay.FromMinorUnits(100, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Metadata:  map[string]any{"transaction_id": "TRX-ORIJINAL", "ip": "10.0.0.2"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "REV1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	if _, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Metadata:  map[string]any{"transaction_id": "TRX-ORIJINAL"},
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	requests := captured.all()

	if requests[0].request["TransactionType"] != "Refund" {
		t.Errorf("iade tipi = %v", requests[0].request["TransactionType"])
	}

	if requests[1].request["TransactionType"] != "Cancel" {
		t.Errorf("iptal tipi = %v", requests[1].request["TransactionType"])
	}

	if requests[0].request["ReferenceTransactionId"] != "TRX-ORIJINAL" {
		t.Errorf("referans = %v", requests[0].request["ReferenceTransactionId"])
	}

	if requests[0].request["ClientIp"] != "10.0.0.2" {
		t.Errorf("IP = %v", requests[0].request["ClientIp"])
	}

	// Tutarsız iptalde tutar gönderilmez.
	if _, ok := requests[1].request["CurrencyAmount"]; ok {
		t.Error("iptalde tutar gönderildi")
	}
}

// İşlem numarası verilmezse ödeme numarasına düşülür.
func TestRefundReferansYedegi(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode></VposResponse>`
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if captured.all()[0].request["ReferenceTransactionId"] != "ODMTEST1" {
		t.Errorf("referans yedeği uygulanmadı: %v", captured.all()[0].request)
	}
}

func TestCaptureReferansZorunlu(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return ""
	})

	_, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{OrderID: "ODMTEST1"})
	if err == nil {
		t.Fatal("referans olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "transaction_id") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("referans yokken istek atıldı")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return `<VposResponse><ResultCode>0000</ResultCode><TransactionId>CAP1</TransactionId></VposResponse>`
	})

	amount := anadolupay.FromMinorUnits(150, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODMTEST1",
		Amount:   &amount,
		Metadata: map[string]any{"transaction_id": "TRX-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	if request["TransactionType"] != "Capture" || request["CurrencyAmount"] != "1.50" {
		t.Errorf("kapama alanları yanlış: %v", request)
	}
}

func searchResponse(fields string) string {
	return `<SearchResponse>
	<TransactionSearchResultInfo>
		<TransactionSearchResultInfo>` + fields + `</TransactionSearchResultInfo>
	</TransactionSearchResultInfo>
</SearchResponse>`
}

// Durum sorgusu ayrı bir uca gider.
func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return searchResponse(`
			<ResultCode>0000</ResultCode>
			<TransactionId>TRX1</TransactionId>
			<CurrencyAmount>1.75</CurrencyAmount>
			<TransactionType>Sale</TransactionType>
			<IsCanceled>false</IsCanceled>
			<IsRefunded>false</IsRefunded>
			<HostDate>2026-08-22 13:45:30</HostDate>
			<PanMasked>493846****4205</PanMasked>`)
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 175 {
		t.Errorf("tutar = %v, beklenen 175 kuruş", response.Amount)
	}

	if response.MaskedCardNumber != "493846****4205" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}

	if captured.all()[0].path != queryPath {
		t.Errorf("sorgu yolu = %q, beklenen %q", captured.all()[0].path, queryPath)
	}
}

// Durum tek bir alandan değil, bayrakların birleşiminden türetiliyor.
func TestStatusBayraklardanTuretilir(t *testing.T) {
	tests := []struct {
		name   string
		fields string
		want   anadolupay.OrderStatus
	}{
		{
			"iptal edilmiş",
			`<ResultCode>0000</ResultCode><IsCanceled>true</IsCanceled>`,
			anadolupay.StatusCancelled,
		},
		{
			"ters çevrilmiş",
			`<ResultCode>0000</ResultCode><IsReversed>1</IsReversed>`,
			anadolupay.StatusCancelled,
		},
		{
			"tamamı iade edilmiş",
			`<ResultCode>0000</ResultCode><IsRefunded>true</IsRefunded>
			 <CurrencyAmount>1.75</CurrencyAmount><TotalRefundAmount>1.75</TotalRefundAmount>`,
			anadolupay.StatusRefunded,
		},
		{
			// Kısmî iade edilmiş bir işlem hâlâ tahsil edilmiş sayılır.
			"kısmî iade edilmiş",
			`<ResultCode>0000</ResultCode><IsRefunded>true</IsRefunded>
			 <CurrencyAmount>1.75</CurrencyAmount><TotalRefundAmount>1.00</TotalRefundAmount>`,
			anadolupay.StatusPaid,
		},
		{
			"başarısız",
			`<ResultCode>2001</ResultCode>`,
			anadolupay.StatusFailed,
		},
		{
			"kapatılmamış ön provizyon",
			`<ResultCode>0000</ResultCode><TransactionType>Auth</TransactionType><IsCaptured>false</IsCaptured>`,
			anadolupay.StatusPreAuthorized,
		},
		{
			"kapatılmış ön provizyon",
			`<ResultCode>0000</ResultCode><TransactionType>Auth</TransactionType><IsCaptured>true</IsCaptured>`,
			anadolupay.StatusPaid,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway, _ := stub(t, func(path string, fields url.Values) string {
				return searchResponse(test.fields)
			})

			response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}

			if response.Status != test.want {
				t.Errorf("durum = %q, beklenen %q", response.Status, test.want)
			}
		})
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return `<SearchResponse><ErrorMessage>Kayıt bulunamadı</ErrorMessage></SearchResponse>`
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

func TestStatusUcuTanimsiz(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		Password:      testPassword,
		TerminalNo:    testTerminalNo,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); err == nil {
		t.Fatal("QueryAPIURL olmadan hata beklendi")
	}
}

// PayFlex tekrarlayan ödemede plan bitiş tarihini zorunlu tutuyor.
func TestTekrarlayanOdemeBitisTarihiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", "PAREQ")
	})

	data := payment()
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     1,
			Frequency:    anadolupay.FrequencyMonth,
			PaymentCount: 12,
		},
	}

	_, err := gateway.CreatePayment(context.Background(), data)
	if err == nil {
		t.Fatal("bitiş tarihi olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "EndDate") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}
}

func TestTekrarlayanOdeme(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", "PAREQ")
	})

	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 9, 1, 0, 0, 0, 0, time.UTC)

	data := payment()
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     1,
			Frequency:    anadolupay.FrequencyMonth,
			PaymentCount: 12,
			StartDate:    &start,
			EndDate:      &end,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	fields := captured.all()[0].fields

	expected := map[string]string{
		"IsRecurring":               "true",
		"RecurringFrequency":        "1",
		"RecurringFrequencyType":    "Month",
		"RecurringInstallmentCount": "12",
		"RecurringEndDate":          "20270901",
		"TriggerDate":               "20260901",
	}

	for key, want := range expected {
		if fields.Get(key) != want {
			t.Errorf("%s = %q, beklenen %q", key, fields.Get(key), want)
		}
	}
}

// PayFlex haftalık tekrar desteklemiyor.
func TestHaftalikTekrarDesteklenmiyor(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) string {
		return veresResponse("Y", "PAREQ")
	})

	frequencies := gateway.SupportedRecurringFrequencies()

	for _, frequency := range frequencies {
		if frequency == anadolupay.FrequencyWeek {
			t.Error("haftalık tekrar desteklenir olarak bildirildi")
		}
	}

	if len(frequencies) != 3 {
		t.Errorf("frekans sayısı = %d, beklenen 3: %v", len(frequencies), frequencies)
	}

	end := time.Date(2027, 9, 1, 0, 0, 0, 0, time.UTC)

	data := payment()
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     1,
			Frequency:    anadolupay.FrequencyWeek,
			PaymentCount: 4,
			EndDate:      &end,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("haftalık tekrar için hata beklendi")
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		Password:      testPassword,
		TerminalNo:    testTerminalNo,
		PaymentAPIURL: server.URL,
		QueryAPIURL:   server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
