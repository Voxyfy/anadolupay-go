package kuveytpos

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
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
	testMerchantID = "496"
	testCustomerID = "400235"
	testUsername   = "apitest"
	testPassword   = "api123"
)

type capture struct {
	path    string
	raw     []byte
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

const queryPrefix = "/query"

func stub(t *testing.T, handler func(path string, request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		item := capture{path: r.URL.Path, raw: raw}

		if strings.HasPrefix(r.URL.Path, queryPrefix) {
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			item.request, _ = body["request"].(map[string]any)
		} else {
			item.request, _ = bankxml.Decode(raw, charset.Latin1)
		}

		records.add(item)

		body := handler(r.URL.Path, item.request)

		// Sorgu servisi JSON konuşuyor (UTF-8), ödeme uçları Latin-1.
		if strings.HasPrefix(r.URL.Path, queryPrefix) {
			_, _ = w.Write([]byte(body))

			return
		}

		_, _ = w.Write(charset.Encode(body, charset.Latin1))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		CustomerID:    testCustomerID,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: server.URL,
		QueryAPIURL:   server.URL + queryPrefix,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(100, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer: map[string]any{
			"email":      "test@example.com",
			"city":       "İstanbul",
			"country":    "TR",
			"gsm_number": "5551112233",
		},
		IP: "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4155650100416111",
			ExpireMonth: "12",
			ExpireYear:  "2029",
			CVV:         "123",
			Type:        "visa",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func hashOf(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchantID,
		CustomerID:    testCustomerID,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: "https://boa.example",
	}

	fields := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"CustomerID":    func(c *Config) { c.CustomerID = "" },
		"Username":      func(c *Config) { c.Username = "" },
		"Password":      func(c *Config) { c.Password = "" },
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

// İmza iki aşamalı: şifre önce tek başına özetlenir, sonucu ikinci
// özete girer. Atlanırsa her istek imza hatası verir.
func TestIkiAsamaliImza(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string { return "" })

	hashedPassword := hashOf(testPassword)
	expected := hashOf(testMerchantID + "ODMTEST1" + "100" + "OK" + "FAIL" + testUsername + hashedPassword)

	if got := gateway.hashData(testMerchantID, "ODMTEST1", "100", "OK", "FAIL"); got != expected {
		t.Errorf("imza uyuşmuyor:\n alınan:   %s\n beklenen: %s", got, expected)
	}

	// Şifre tek aşamalı kullanılsa imza farklı olurdu.
	single := hashOf(testMerchantID + "ODMTEST1" + "100" + "OK" + "FAIL" + testUsername + testPassword)

	if expected == single {
		t.Error("iki aşamalı imza tek aşamalıyla aynı sonucu veriyor")
	}
}

// Para birimi dört haneli kodla gider.
func TestParaBirimiKodu(t *testing.T) {
	tests := map[string]string{"TRY": "0949", "USD": "0840", "EUR": "0978"}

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

// 3D adımında banka form alanları değil hazır HTML döner.
func TestCreatePaymentHazirHTML(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<html><body>3D dogrulama</body></html>`
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı olmalıydı: %+v", response)
	}

	if response.HTMLContent != `<html><body>3D dogrulama</body></html>` {
		t.Errorf("HTMLContent = %q", response.HTMLContent)
	}

	// Hazır HTML taşıyan yanıt form gerektirir olarak işaretlenmeli.
	if !response.RequiresForm() {
		t.Error("hazır HTML form gerektirir sayılmalı")
	}

	item := captured.all()[0]

	if item.path != "/ThreeDModelPayGate" {
		t.Errorf("istek yolu = %q", item.path)
	}

	// Gövde ISO-8859-1 bildirimi taşımalı.
	if !strings.Contains(string(item.raw), `encoding="ISO-8859-1"`) {
		t.Errorf("bildirimde kodlama yok: %s", item.raw)
	}

	request := item.request

	if request["Amount"] != "100" || request["DisplayAmount"] != "100" {
		t.Errorf("tutar alanları yanlış: %v", request)
	}

	if request["CurrencyCode"] != "0949" {
		t.Errorf("para birimi = %v, beklenen 0949", request["CurrencyCode"])
	}

	if request["TransactionSecurity"] != "3" {
		t.Errorf("işlem güvenliği = %v", request["TransactionSecurity"])
	}

	if request["CardType"] != "Visa" {
		t.Errorf("kart markası = %v, beklenen Visa", request["CardType"])
	}

	device, ok := request["DeviceData"].(map[string]any)
	if !ok {
		t.Fatalf("DeviceData düğümü yok: %v", request)
	}

	if device["ClientIP"] != "10.0.0.1" || device["DeviceChannel"] != "03" {
		t.Errorf("cihaz bilgisi yanlış: %v", device)
	}

	holder, ok := request["CardHolderData"].(map[string]any)
	if !ok {
		t.Fatalf("CardHolderData düğümü yok: %v", request)
	}

	if holder["Email"] != "test@example.com" {
		t.Errorf("e-posta = %v", holder["Email"])
	}

	phone, _ := holder["MobilePhone"].(map[string]any)

	if phone["Cc"] != "90" || phone["Subscriber"] != "5551112233" {
		t.Errorf("telefon bilgisi yanlış: %v", phone)
	}

	// İmza dönüş adreslerini de kapsıyor.
	expected := hashOf(testMerchantID + "ODMTEST1" + "100" +
		"https://magaza.example/basarili" + "https://magaza.example/basarisiz" +
		testUsername + hashOf(testPassword))

	if request["HashData"] != expected {
		t.Errorf("imza uyuşmuyor: %v", request["HashData"])
	}
}

// Fatura adresi verilmişse müşteri kaydına tercih edilir.
func TestFaturaAdresiOncelikli(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return "<html/>"
	})

	data := payment()
	data.Customer["billing_address"] = map[string]any{
		"city":    "Ankara",
		"address": "Ataturk Bulvari",
		"state":   "06",
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	holder, _ := captured.all()[0].request["CardHolderData"].(map[string]any)

	if holder["BillAddrCity"] != "Ankara" || holder["BillAddrLine1"] != "Ataturk Bulvari" {
		t.Errorf("fatura adresi öncelenmedi: %v", holder)
	}

	if holder["BillAddrState"] != "06" {
		t.Errorf("il kodu = %v", holder["BillAddrState"])
	}
}

// authenticationResponse, dönüşte gelen URL kodlanmış XML belgesini
// üretir.
func authenticationResponse(responseCode string) string {
	document := `<VPosTransactionResponseContract>
	<ResponseCode>` + responseCode + `</ResponseCode>
	<MD>MD-DEGER</MD>
	<VPosMessage>
		<MerchantOrderId>ODMTEST1</MerchantOrderId>
		<Amount>100</Amount>
		<CurrencyCode>0949</CurrencyCode>
		<InstallmentCount>0</InstallmentCount>
		<CustomerIPAddress>10.0.0.1</CustomerIPAddress>
		<TransactionSecurity>3</TransactionSecurity>
	</VPosMessage>
</VPosTransactionResponseContract>`

	return url.QueryEscape(document)
}

// Dönüşteki alan URL kodlanmış bir XML belgesi; çözülüp provizyon
// yapılmalı.
func TestVerifyAuthenticationResponseCozulur(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><VPosMessage><OrderId>ORD9</OrderId></VPosMessage></VPosTransactionResponseContract>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"AuthenticationResponse": authenticationResponse("00")},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "ORD9" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/ThreeDModelProvisionGate" {
		t.Errorf("provizyon yolu = %q", item.path)
	}

	request := item.request

	// Provizyon isteği çözülen dönüşten beslenir.
	if request["MerchantOrderId"] != "ODMTEST1" || request["Amount"] != "100" {
		t.Errorf("provizyon alanları yanlış: %v", request)
	}

	additional, ok := request["KuveytTurkVPosAdditionalData"].(map[string]any)
	if !ok {
		t.Fatalf("ek veri düğümü yok: %v", request)
	}

	item2, _ := additional["AdditionalData"].(map[string]any)

	if item2["Key"] != "MD" || item2["Data"] != "MD-DEGER" {
		t.Errorf("MD alanı iletilmedi: %v", item2)
	}
}

func TestVerifyDonusBasarisiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string { return "" })

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"AuthenticationResponse": authenticationResponse("99")},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("başarısız dönüş başarılı sayıldı")
	}

	if len(captured.all()) != 0 {
		t.Error("başarısız dönüşte provizyon istendi")
	}
}

func TestVerifyAuthenticationResponseYok(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string { return "" })

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"MerchantOrderId": "ODMTEST1"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("alan yokken doğrulama başarılı sayıldı")
	}

	if len(captured.all()) != 0 {
		t.Error("alan yokken istek atıldı")
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><OrderId>ORD1</OrderId></VPosTransactionResponseContract>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "ORD1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	if request["TransactionSecurity"] != "1" {
		t.Errorf("3D'siz akışta işlem güvenliği = %v, beklenen 1", request["TransactionSecurity"])
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>99</ResponseCode><ResponseMessage>Kart limiti yetersiz</ResponseMessage></VPosTransactionResponseContract>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success || response.ErrorMessage != "Kart limiti yetersiz" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

// Sorgu, iade ve iptal ayrı bir servise JSON zarfla gider.
func TestStatusJSONZarfi(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `{"Value":{"OrderContract":{"LastOrderStatus":"1","OrderId":"ORD1","FEC":"100","InstallmentCount":"0","MaskedPAN":"415565****6111"}}}`
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 100 {
		t.Errorf("tutar = %v, beklenen 100 kuruş", response.Amount)
	}

	if response.MaskedCardNumber != "415565****6111" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}

	item := captured.all()[0]

	if item.path != queryPrefix+"/GetMerchantOrderDetail" {
		t.Errorf("sorgu yolu = %q", item.path)
	}

	// Gövde bir zarfın içine sarılıyor.
	message, ok := item.request["VPosMessage"].(map[string]any)
	if !ok {
		t.Fatalf("VPosMessage bloğu yok: %v", item.request)
	}

	if message["TransactionType"] != "GetMerchantOrderDetail" {
		t.Errorf("işlem tipi = %v", message["TransactionType"])
	}

	if item.request["MerchantOrderId"] != "ODMTEST1" {
		t.Errorf("sipariş numarası = %v", item.request["MerchantOrderId"])
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string {
		return `{"ResponseCode":"99","ResponseMessage":"Kayıt yok"}`
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"1": anadolupay.StatusPaid,
		"4": anadolupay.StatusRefunded,
		"5": anadolupay.StatusRefunded,
		"6": anadolupay.StatusCancelled,
		"9": anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, func(path string, request map[string]any) string {
			return `{"Value":{"OrderContract":{"LastOrderStatus":"` + code + `"}}}`
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("durum %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

// İade ve iptal bankanın kendi referanslarıyla eşlenir.
func TestRefundVeCancelReferanslar(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `{"Value":{"ResponseCode":"00"},"OrderId":"ORD1"}`
	})

	amount := anadolupay.FromMinorUnits(50, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Metadata: map[string]any{
			"remote_order_id": "ORD-BANKA",
			"ref_ret_num":     "RRN1",
			"transaction_id":  "STAN1",
			"auth_code":       "AUTH1",
		},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "ORD1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	if _, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Metadata:  map[string]any{"remote_order_id": "ORD-BANKA"},
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	requests := captured.all()

	// Tutar verilirse kısmi iade ucu kullanılır.
	if requests[0].path != queryPrefix+"/PartialDrawback" {
		t.Errorf("kısmi iade yolu = %q", requests[0].path)
	}

	if requests[1].path != queryPrefix+"/SaleReversal" {
		t.Errorf("iptal yolu = %q", requests[1].path)
	}

	if requests[0].request["RRN"] != "RRN1" || requests[0].request["Stan"] != "STAN1" ||
		requests[0].request["ProvisionNumber"] != "AUTH1" {
		t.Errorf("banka referansları iletilmedi: %v", requests[0].request)
	}

	if requests[0].request["OrderId"] != "ORD-BANKA" {
		t.Errorf("banka sipariş numarası = %v", requests[0].request["OrderId"])
	}
}

// Tutar verilmezse tam iade ucu kullanılır.
func TestRefundTamIadeUcu(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `{"Value":{"ResponseCode":"00"}}`
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if captured.all()[0].path != queryPrefix+"/DrawBack" {
		t.Errorf("tam iade yolu = %q", captured.all()[0].path)
	}
}

// Sorgu servisi adresi tanımsızsa net bir hata verilmeli.
func TestSorguUcuTanimsiz(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		CustomerID:    testCustomerID,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.Status(context.Background(), "ODMTEST1", nil)
	if err == nil {
		t.Fatal("QueryAPIURL olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "QueryAPIURL") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}
}

// BOA gövdeyi ISO-8859-1 ile istiyor ve bu kodlama Türkçe ı, İ, ş, Ş,
// ğ, Ğ harflerini taşıyamaz — o karakterler soru işaretine dönüşür.
//
// Kodlama PHP ve Node sürümlerinden birebir taşındı. Türkçe bir banka
// için bu seçim şüpheli görünüyor; doğrusunun ISO-8859-9 olup olmadığı
// gerçek terminale karşı ölçülmedi. Test mevcut davranışı sabitliyor ki
// kodlama değiştirilirse fark görünür olsun.
func TestLatin1TurkceHarfleriTasiyamaz(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return "<html/>"
	})

	data := payment()
	data.Card.HolderName = "Işık Şahin"

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	holder := anadolupay.StringValue(captured.all()[0].request["CardHolderName"])

	if !strings.Contains(holder, "?") {
		t.Errorf("Latin-1 dışı harfler ikame edilmedi: %q", holder)
	}

	// Latin-1'in taşıyabildiği harfler korunmalı.
	if !strings.Contains(holder, "k") || !strings.Contains(holder, "ahin") {
		t.Errorf("taşınabilir harfler bozuldu: %q", holder)
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		CustomerID:    testCustomerID,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
