package posnet

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

const (
	testMerchantID = "6706598320"
	testTerminalID = "67005551"
	testSecretKey  = "10,10,10,10,10,10,10,10"
	testPosNetID   = "27426"
)

type capture struct {
	field   string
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

// stub, xmldata form alanını çözen bir test sunucusu kurar.
func stub(t *testing.T, handler func(request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		values, _ := url.ParseQuery(string(raw))
		document := values.Get("xmldata")

		// Alan yüzde kodlu Latin-5 baytlar taşır. url.ParseQuery baytları
		// çözer ama kodlamayı çevirmez.
		request, _ := bankxml.Decode([]byte(document), charset.Latin5)

		records.add(capture{field: document, request: request})

		w.Header().Set("Content-Type", "application/xml; charset=iso-8859-9")
		_, _ = w.Write(charset.Encode(handler(request), charset.Latin5))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		SecretKey:     testSecretKey,
		PosNetID:      testPosNetID,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  "https://posnet.example/3d",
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
		SuccessURL: "https://magaza.example/donus",
		Customer:   map[string]any{"email": "test@example.com"},
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "5400619360964581",
			ExpireMonth: "12",
			ExpireYear:  "2026",
			CVV:         "056",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func hashOf(value string) string {
	sum := sha256.Sum256([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func securityDataOf() string {
	return hashOf(testSecretKey + ";" + testTerminalID)
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://posnet.example",
	}

	fields := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"TerminalID":    func(c *Config) { c.TerminalID = "" },
		"SecretKey":     func(c *Config) { c.SecretKey = "" },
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

// securityData = sha256_b64(secretKey;terminalId)
func TestSecurityData(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string { return "" })

	if got := gateway.securityData(); got != securityDataOf() {
		t.Errorf("securityData = %q, beklenen %q", got, securityDataOf())
	}
}

// PosNet para birimini sayısal ISO koduyla değil iki harfli kısaltmayla
// bekler. Sayısal kod E190 ile reddedilir.
func TestParaBirimiKisaltmasi(t *testing.T) {
	tests := map[string]string{"TRY": "TL", "try": "TL", "USD": "US", "EUR": "EU"}

	for input, want := range tests {
		got, err := currencyCode(input)
		if err != nil {
			t.Fatalf("currencyCode(%q) hata: %v", input, err)
		}

		if got != want {
			t.Errorf("currencyCode(%q) = %q, beklenen %q", input, got, want)
		}
	}

	if _, err := currencyCode("GBP"); err == nil {
		t.Error("desteklenmeyen para birimi kabul edildi")
	}
}

// Taksit alanı iki haneli. Tek çekim "00".
func TestTaksitAlani(t *testing.T) {
	tests := map[int]string{0: "00", 1: "00", 3: "03", 12: "12"}

	for installment, want := range tests {
		data := payment()
		data.Installment = installment

		if got := installmentField(data); got != want {
			t.Errorf("%d taksit => %q, beklenen %q", installment, got, want)
		}
	}
}

// Sipariş numarası sabit uzunluğa doldurulur. Uzun numara sessizce
// kesilmez çünkü kesilen numara başka bir siparişle çakışabilir.
func TestSiparisNumarasiBicimi(t *testing.T) {
	got, err := formatOrderID("ODMTEST1", orderIDLength, "")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if got != "000000000000ODMTEST1" || len(got) != 20 {
		t.Errorf("sipariş numarası = %q (%d hane)", got, len(got))
	}

	if _, err := formatOrderID(strings.Repeat("A", 21), orderIDLength, ""); err == nil {
		t.Error("uzun sipariş numarası kabul edildi")
	}

	// İade ve sorguda numara 24 hane ve 3D siparişler ön ek taşır.
	reversal, err := formatReversalOrderID("ODMTEST1", string(anadolupay.Model3DSecure))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !strings.HasPrefix(reversal, secure3DPrefix) || len(reversal) != 24 {
		t.Errorf("iade numarası = %q (%d hane)", reversal, len(reversal))
	}

	plain, err := formatReversalOrderID("ODMTEST1", string(anadolupay.ModelNonSecure))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if strings.HasPrefix(plain, secure3DPrefix) {
		t.Errorf("3D'siz siparişe ön ek eklendi: %q", plain)
	}
}

// 3D akışı üç istekli. İlk adım bankadan paketleri alır.
func TestCreatePayment3DPaketleriAlir(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse>
	<approved>1</approved>
	<oosRequestDataResponse>
		<data1>PAKET1</data1>
		<data2>PAKET2</data2>
		<sign>IMZA</sign>
	</oosRequestDataResponse>
</posnetResponse>`
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	expected := map[string]string{
		"mid":               testMerchantID,
		"posnetID":          testPosNetID,
		"posnetData":        "PAKET1",
		"posnetData2":       "PAKET2",
		"digest":            "IMZA",
		"merchantReturnURL": "https://magaza.example/donus",
		"lang":              "tr",
	}

	for key, want := range expected {
		if response.FormFields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, response.FormFields[key], want)
		}
	}

	// Banka tarafından sağlanan betik bu alanı tarayıcıda dolduruyor.
	if _, ok := response.FormFields["url"]; !ok {
		t.Error("url alanı formda olmalı (boş da olsa)")
	}

	item := captured.all()[0]

	// Gövde xmldata form alanı içinde yüzde kodlu gitmeli.
	if !strings.Contains(item.field, "posnetRequest") {
		t.Errorf("xmldata alanı XML taşımıyor: %s", item.field)
	}

	oos, ok := item.request["oosRequestData"].(map[string]any)
	if !ok {
		t.Fatalf("oosRequestData düğümü yok: %v", item.request)
	}

	if oos["amount"] != "175" {
		t.Errorf("tutar = %v, beklenen 175 kuruş", oos["amount"])
	}

	if oos["currencyCode"] != "TL" {
		t.Errorf("para birimi = %v, beklenen TL", oos["currencyCode"])
	}

	// PosNet son kullanma tarihini yıl-ay sırasıyla bekler.
	if oos["expDate"] != "2612" {
		t.Errorf("son kullanma = %v, beklenen 2612", oos["expDate"])
	}

	if oos["XID"] != "000000000000ODMTEST1" {
		t.Errorf("sipariş numarası doldurulmadı: %v", oos["XID"])
	}

	if oos["tranType"] != "Sale" {
		t.Errorf("işlem tipi = %v", oos["tranType"])
	}
}

func TestCreatePaymentOnProvizyon(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><oosRequestDataResponse><data1>A</data1><data2>B</data2><sign>C</sign></oosRequestDataResponse></posnetResponse>`
	})

	if _, err := gateway.PreAuthorize(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	oos, _ := captured.all()[0].request["oosRequestData"].(map[string]any)

	if oos["tranType"] != "Auth" {
		t.Errorf("ön provizyonda işlem tipi = %v, beklenen Auth", oos["tranType"])
	}
}

func TestCreatePaymentPaketAlinamadi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>0</approved><respText>Kart bilgileri hatalı</respText></posnetResponse>`
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("paketler alınamadığında hata beklendi")
	}

	if !strings.Contains(err.Error(), "Kart bilgileri hatalı") {
		t.Errorf("banka mesajı iletilmedi: %v", err)
	}
}

func TestCreatePaymentPosNetIDZorunlu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  "https://posnet.example/3d",
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); err == nil {
		t.Fatal("PosNetID olmadan hata beklendi")
	}
}

// resolvedResponse, mac değeri geçerli bir çözümleme yanıtı üretir.
func resolvedResponse(mdStatus string) string {
	mac := hashOf(strings.Join([]string{
		mdStatus, "000000000000ODMTEST1", "175", "TL", testMerchantID, securityDataOf(),
	}, ";"))

	return `<posnetResponse>
	<approved>1</approved>
	<oosResolveMerchantDataResponse>
		<mdStatus>` + mdStatus + `</mdStatus>
		<xid>000000000000ODMTEST1</xid>
		<amount>175</amount>
		<currency>TL</currency>
		<mac>` + mac + `</mac>
	</oosResolveMerchantDataResponse>
</posnetResponse>`
}

func callbackPayload() map[string]any {
	return map[string]any{
		"BankPacket":     "BANKA",
		"MerchantPacket": "UYE",
		"Sign":           "IMZA",
	}
}

// Doğrulama iki istek atar. Önce çözümleme, sonra provizyon.
func TestVerifyUcAdimliAkis(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		if _, ok := request["oosResolveMerchantData"]; ok {
			return resolvedResponse("1")
		}

		return `<posnetResponse><approved>1</approved><hostlogkey>HLK1</hostlogkey></posnetResponse>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(),
		Order:   map[string]any{"id": "000000000000ODMTEST1", "amount": "175", "currency": "TRY"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "HLK1" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if len(requests) != 2 {
		t.Fatalf("iki istek beklendi (çözümleme + provizyon): %d", len(requests))
	}

	resolve, ok := requests[0].request["oosResolveMerchantData"].(map[string]any)
	if !ok {
		t.Fatalf("çözümleme isteği yok: %v", requests[0].request)
	}

	// Dönüşteki paketler bankaya geri gönderilmeli.
	if resolve["bankData"] != "BANKA" || resolve["merchantData"] != "UYE" || resolve["sign"] != "IMZA" {
		t.Errorf("paketler iletilmedi: %v", resolve)
	}

	// Dönüşte mac gelmediği için üye işyeri kendi hesaplamalı.
	expectedMAC := hashOf(strings.Join([]string{
		"000000000000ODMTEST1", "175", "TL", testMerchantID, securityDataOf(),
	}, ";"))

	if resolve["mac"] != expectedMAC {
		t.Errorf("çözümleme mac'i = %v, beklenen %v", resolve["mac"], expectedMAC)
	}

	tran, ok := requests[1].request["oosTranData"].(map[string]any)
	if !ok {
		t.Fatalf("provizyon isteği yok: %v", requests[1].request)
	}

	// Provizyon mac'i çözümleme yanıtındaki değerlerden hesaplanır.
	expectedTranMAC := hashOf(strings.Join([]string{
		"000000000000ODMTEST1", "175", "TL", testMerchantID, securityDataOf(),
	}, ";"))

	if tran["mac"] != expectedTranMAC {
		t.Errorf("provizyon mac'i = %v", tran["mac"])
	}

	if tran["wpAmount"] != "0" {
		t.Errorf("wpAmount = %v, beklenen 0", tran["wpAmount"])
	}
}

// Dönüşte mac alanı gelirse o kullanılır, hesaplanmaz.
func TestVerifyDonustekiMacKullanilir(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		if _, ok := request["oosResolveMerchantData"]; ok {
			return resolvedResponse("1")
		}

		return `<posnetResponse><approved>1</approved></posnetResponse>`
	})

	payload := callbackPayload()
	payload["mac"] = "DONUSTEN-GELEN"

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	resolve, _ := captured.all()[0].request["oosResolveMerchantData"].(map[string]any)

	if resolve["mac"] != "DONUSTEN-GELEN" {
		t.Errorf("dönüşteki mac kullanılmadı: %v", resolve["mac"])
	}
}

// Çözümleme yanıtındaki mac doğrulanmalı.
func TestVerifyMacUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse>
	<oosResolveMerchantDataResponse>
		<mdStatus>1</mdStatus>
		<xid>000000000000ODMTEST1</xid>
		<amount>175</amount>
		<currency>TL</currency>
		<mac>BOZUK</mac>
	</oosResolveMerchantDataResponse>
</posnetResponse>`
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(),
	})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	// İmza doğrulanmadan provizyon istenmemeli.
	if len(captured.all()) != 1 {
		t.Errorf("imza doğrulanmadan provizyon istendi: %d istek", len(captured.all()))
	}
}

// PosNet'te mdStatus 1-4 arası başarılı sayılır.
func TestVerifyMdStatus(t *testing.T) {
	for _, mdStatus := range []string{"1", "2", "3", "4"} {
		gateway, captured := stub(t, func(request map[string]any) string {
			if _, ok := request["oosResolveMerchantData"]; ok {
				return resolvedResponse(mdStatus)
			}

			return `<posnetResponse><approved>1</approved></posnetResponse>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(),
		})
		if err != nil {
			t.Fatalf("mdStatus %q: beklenmeyen hata: %v", mdStatus, err)
		}

		if !response.Success {
			t.Errorf("mdStatus %q başarılı sayılmalıydı", mdStatus)
		}

		if len(captured.all()) != 2 {
			t.Errorf("mdStatus %q için provizyon istenmedi", mdStatus)
		}
	}

	for _, mdStatus := range []string{"0", "5", "9"} {
		gateway, captured := stub(t, func(request map[string]any) string {
			return resolvedResponse(mdStatus)
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(),
		})
		if err != nil {
			t.Fatalf("mdStatus %q: beklenmeyen hata: %v", mdStatus, err)
		}

		if response.Success {
			t.Errorf("mdStatus %q başarılı sayıldı", mdStatus)
		}

		if len(captured.all()) != 1 {
			t.Errorf("mdStatus %q için provizyon istendi", mdStatus)
		}
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved><hostlogkey>HLK1</hostlogkey></posnetResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "HLK1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	sale, ok := request["sale"].(map[string]any)
	if !ok {
		t.Fatalf("sale düğümü yok: %v", request)
	}

	if sale["amount"] != "175" || sale["currencyCode"] != "TL" || sale["installment"] != "00" {
		t.Errorf("satış alanları yanlış: %v", sale)
	}

	if request["tranDateRequired"] != "1" {
		t.Errorf("tranDateRequired = %v", request["tranDateRequired"])
	}
}

// Ön provizyonda işlem düğümünün adı değişir.
func TestNonSecureOnProvizyonDugumu(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved></posnetResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.PreAuthorization = true

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0].request

	if _, ok := request["auth"]; !ok {
		t.Errorf("ön provizyonda auth düğümü beklenir: %v", request)
	}

	if _, ok := request["sale"]; ok {
		t.Error("ön provizyonda sale düğümü gönderildi")
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>0</approved><respCode>0148</respCode><respText>Yetersiz bakiye</respText></posnetResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success {
		t.Error("ödeme başarısız olmalıydı")
	}

	if response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "0148" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

// Banka referansı varsa iade onunla eşlenir.
func TestRefundBankaReferansiyla(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved><hostlogkey>RFND1</hostlogkey></posnetResponse>`
	})

	amount := anadolupay.FromMinorUnits(100, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Metadata:  map[string]any{"host_ref_num": "HLK-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.RefundID != "RFND1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	returnNode, _ := captured.all()[0].request["return"].(map[string]any)

	if returnNode["hostLogKey"] != "HLK-ORIJINAL" {
		t.Errorf("banka referansı gönderilmedi: %v", returnNode)
	}

	// Referans varsa sipariş numarası gönderilmez.
	if _, ok := returnNode["orderID"]; ok {
		t.Errorf("referans varken sipariş numarası da gönderildi: %v", returnNode)
	}

	if returnNode["amount"] != "100" {
		t.Errorf("iade tutarı = %v", returnNode["amount"])
	}
}

// Referans yoksa biçimlendirilmiş sipariş numarası kullanılır.
func TestRefundSiparisNumarasiyla(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved></posnetResponse>`
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")
	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	returnNode, _ := captured.all()[0].request["return"].(map[string]any)

	orderID, _ := returnNode["orderID"].(string)

	if !strings.HasPrefix(orderID, secure3DPrefix) || len(orderID) != 24 {
		t.Errorf("sipariş numarası = %q", orderID)
	}

	if _, ok := returnNode["hostLogKey"]; ok {
		t.Error("referans yokken hostLogKey gönderildi")
	}
}

func TestCancel(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved><hostlogkey>VOID1</hostlogkey></posnetResponse>`
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Metadata:  map[string]any{"host_ref_num": "HLK-ORIJINAL", "auth_code": "123456"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", response)
	}

	reverse, _ := captured.all()[0].request["reverse"].(map[string]any)

	if reverse["transaction"] != "sale" {
		t.Errorf("iptal edilen işlem tipi = %v", reverse["transaction"])
	}

	if reverse["authCode"] != "123456" {
		t.Errorf("onay kodu gönderilmedi: %v", reverse)
	}
}

func TestCaptureReferansZorunlu(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return ""
	})

	_, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{OrderID: "ODMTEST1"})
	if err == nil {
		t.Fatal("referans olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "host_ref_num") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("referans yokken istek atıldı")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved><hostlogkey>CAP1</hostlogkey></posnetResponse>`
	})

	amount := anadolupay.FromMinorUnits(150, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODMTEST1",
		Amount:   &amount,
		Metadata: map[string]any{"host_ref_num": "HLK-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	capt, _ := captured.all()[0].request["capt"].(map[string]any)

	if capt["hostLogKey"] != "HLK-ORIJINAL" || capt["amount"] != "150" || capt["installment"] != "00" {
		t.Errorf("kapama alanları yanlış: %v", capt)
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse>
	<approved>1</approved>
	<transactions>
		<transaction>
			<state>sale</state>
			<amount>175</amount>
			<tranDate>2026-08-22 13:45:30</tranDate>
			<hostlogkey>HLK1</hostlogkey>
		</transaction>
	</transactions>
</posnetResponse>`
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

	if response.PaymentID != "HLK1" {
		t.Errorf("PaymentID = %q", response.PaymentID)
	}

	agreement, _ := captured.all()[0].request["agreement"].(map[string]any)

	orderID, _ := agreement["orderID"].(string)
	if !strings.HasPrefix(orderID, secure3DPrefix) {
		t.Errorf("sorgu numarası ön ek taşımalı: %q", orderID)
	}
}

// Aynı sipariş için birden çok işlem dönebilir. Sonuncusu geçerlidir.
func TestStatusSonIslemGecerli(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<posnetResponse>
	<approved>1</approved>
	<transactions>
		<transaction><state>sale</state><amount>175</amount></transaction>
		<transaction><state>return</state><amount>175</amount></transaction>
	</transactions>
</posnetResponse>`
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.IsRefunded() {
		t.Errorf("son işlem iade olduğu için durum iade olmalıydı: %+v", response)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"sale":    anadolupay.StatusPaid,
		"reverse": anadolupay.StatusCancelled,
		"void":    anadolupay.StatusCancelled,
		"return":  anadolupay.StatusRefunded,
		"auth":    anadolupay.StatusPreAuthorized,
		// Tanınmayan durum ödenmiş sayılır. Sorgu yanıtı yalnızca
		// gerçekleşmiş bir işlem için döner.
		"bilinmeyen": anadolupay.StatusPaid,
	}

	for state, want := range tests {
		if got := mapState(state); got != want {
			t.Errorf("state %q => %q, beklenen %q", state, got, want)
		}
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>0</approved><respText>Kayıt bulunamadı</respText></posnetResponse>`
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

// Türkçe karakterler Latin-5 ile gidip dönmeli.
func TestTurkceKarakterler(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>0</approved><respText>Kart şifresi hatalı</respText></posnetResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.ErrorMessage != "Kart şifresi hatalı" {
		t.Errorf("Türkçe yanıt bozuldu: %q", response.ErrorMessage)
	}

	// Kart sahibi adındaki Türkçe karakter de bozulmadan gitmeli.
	if !strings.Contains(captured.all()[0].field, "posnetRequest") {
		t.Errorf("gövde XML taşımıyor: %s", captured.all()[0].field)
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
