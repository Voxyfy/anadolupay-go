package vakifkatilim

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

const (
	testMerchantID = "1"
	testCustomerID = "11111"
	testUsername   = "APIUSER"
	testPassword   = "kdsnfsnkifnid"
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

func stub(t *testing.T, handler func(path string, request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		request, _ := bankxml.Decode(raw, charset.Latin1)
		records.add(capture{path: r.URL.Path, raw: raw, request: request})

		_, _ = w.Write(charset.Encode(handler(r.URL.Path, request), charset.Latin1))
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

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(100, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer:   map[string]any{"email": "test@example.com"},
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4155650100416111",
			ExpireMonth: "12",
			ExpireYear:  "2029",
			CVV:         "123",
			HolderName:  "Test User",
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

// Kuveyt Türk ile aynı iki aşamalı imza.
func TestImza(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string { return "" })

	expected := hashOf(testMerchantID + "ODMTEST1" + "100" + "OK" + "FAIL" +
		testUsername + hashOf(testPassword))

	if got := gateway.hashData("ODMTEST1", "100", "OK", "FAIL"); got != expected {
		t.Errorf("imza uyuşmuyor:\n alınan:   %s\n beklenen: %s", got, expected)
	}
}

// İşlem tipi gövdede değil adresin son parçasında taşınıyor.
func TestCreatePaymentIslemAdresteTasinir(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<html><body>3D dogrulama</body></html>`
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.HTMLContent == "" {
		t.Fatalf("hazır HTML dönmeliydi: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/ThreeDModelPayGate" {
		t.Errorf("istek yolu = %q", item.path)
	}

	if !strings.Contains(string(item.raw), "VPosMessageContract") {
		t.Errorf("kök eleman yanlış: %s", item.raw)
	}

	if !strings.Contains(string(item.raw), `encoding="ISO-8859-1"`) {
		t.Errorf("bildirimde kodlama yok: %s", item.raw)
	}

	request := item.request

	if request["Amount"] != "100" || request["DisplayAmount"] != "100" {
		t.Errorf("tutar alanları yanlış: %v", request)
	}

	// Vakıf Katılım para birimini üç haneli ISO koduyla bekler.
	if request["FECCurrencyCode"] != "949" {
		t.Errorf("para birimi = %v, beklenen 949", request["FECCurrencyCode"])
	}

	if request["TransactionSecurity"] != "3" {
		t.Errorf("işlem güvenliği = %v", request["TransactionSecurity"])
	}

	if request["SubMerchantId"] != "0" {
		t.Errorf("alt üye işyeri = %v, beklenen 0", request["SubMerchantId"])
	}

	// HashPassword alanı ayrıca gönderiliyor.
	if request["HashPassword"] != hashOf(testPassword) {
		t.Errorf("HashPassword = %v", request["HashPassword"])
	}
}

// 3D Host modelinde kart banka sayfasında toplanır.
func TestCreatePayment3DHostKartsiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return "<html/>"
	})

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("3D Host kartsız çalışmalı: %v", err)
	}

	request := captured.all()[0].request

	for _, field := range []string{"CardNumber", "CardCVV2", "CardHolderName"} {
		if _, ok := request[field]; ok {
			t.Errorf("3D Host isteğinde kart alanı var: %s", field)
		}
	}
}

func TestVerifyProvizyon(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><OrderId>ORD9</OrderId></VPosTransactionResponseContract>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"ResponseCode":     "00",
			"MerchantOrderId":  "ODMTEST1",
			"Amount":           "100",
			"InstallmentCount": "0",
			"MD":               "MD-DEGER",
			"OkUrl":            "https://magaza.example/basarili",
			"FailUrl":          "https://magaza.example/basarisiz",
		},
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

	// MD alanı iç içe bir düğümde taşınıyor.
	additional, ok := item.request["AdditionalData"].(map[string]any)
	if !ok {
		t.Fatalf("AdditionalData düğümü yok: %v", item.request)
	}

	list, _ := additional["AdditionalDataList"].(map[string]any)
	data, _ := list["VPosAdditionalData"].(map[string]any)

	if data["Key"] != "MD" || data["Data"] != "MD-DEGER" {
		t.Errorf("MD alanı iletilmedi: %v", data)
	}
}

func TestVerifyDonusBasarisiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string { return "" })

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"ResponseCode": "99", "MerchantOrderId": "ODMTEST1"},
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

// 3D'siz satış ve ön provizyon farklı uçlara gider.
func TestNonSecureUcAdlari(t *testing.T) {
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

	data.PreAuthorization = true

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	requests := captured.all()

	if requests[0].path != "/Non3DPayGate" {
		t.Errorf("satış yolu = %q", requests[0].path)
	}

	if requests[1].path != "/PreAuthorizaten" {
		t.Errorf("ön provizyon yolu = %q", requests[1].path)
	}

	if requests[0].request["TransactionSecurity"] != "1" {
		t.Errorf("3D'siz akışta işlem güvenliği = %v", requests[0].request["TransactionSecurity"])
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>99</ResponseCode><ResponseMessage>Bakiye yetersiz</ResponseMessage></VPosTransactionResponseContract>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success || response.ErrorMessage != "Bakiye yetersiz" || response.ErrorCode != "99" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

// Tutar verilirse kısmi iade ucu kullanılır.
func TestRefundVeCancelUcAdlari(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><OrderId>REV1</OrderId></VPosTransactionResponseContract>`
	})

	amount := anadolupay.FromMinorUnits(50, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Metadata:  map[string]any{"remote_order_id": "ORD-BANKA"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "REV1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	requests := captured.all()

	if requests[0].path != "/PartialDrawBack" {
		t.Errorf("kısmi iade yolu = %q", requests[0].path)
	}

	if requests[1].path != "/DrawBack" {
		t.Errorf("tam iade yolu = %q", requests[1].path)
	}

	if requests[2].path != "/SaleReversal" {
		t.Errorf("iptal yolu = %q", requests[2].path)
	}

	if requests[0].request["Amount"] != "50" {
		t.Errorf("iade tutarı = %v", requests[0].request["Amount"])
	}

	if requests[0].request["OrderId"] != "ORD-BANKA" {
		t.Errorf("banka sipariş numarası = %v", requests[0].request["OrderId"])
	}

	// Tutar verilmezse alan hiç gönderilmez.
	if _, ok := requests[1].request["Amount"]; ok {
		t.Error("tam iadede tutar gönderildi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><OrderId>CAP1</OrderId></VPosTransactionResponseContract>`
	})

	amount := anadolupay.FromMinorUnits(100, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODMTEST1",
		Amount:   &amount,
		Metadata: map[string]any{"remote_order_id": "ORD-BANKA"},
		IP:       "10.0.0.1",
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/PreAuthorizatenClose" {
		t.Errorf("kapama yolu = %q", item.path)
	}

	if item.request["CustomerIPAddress"] != "10.0.0.1" || item.request["Amount"] != "100" {
		t.Errorf("kapama alanları yanlış: %v", item.request)
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract>
	<ResponseCode>00</ResponseCode>
	<VPosOrderData>
		<OrderContract>
			<LastOrderStatus>1</LastOrderStatus>
			<OrderId>ORD1</OrderId>
			<FEC>100</FEC>
			<InstallmentCount>3</InstallmentCount>
			<MaskedPAN>415565****6111</MaskedPAN>
			<OrderDate>2026-08-22</OrderDate>
		</OrderContract>
	</VPosOrderData>
</VPosTransactionResponseContract>`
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

	if response.Installment != 3 || response.PaymentID != "ORD1" {
		t.Errorf("alanlar eşlenmedi: %+v", response)
	}

	if response.MaskedCardNumber != "415565****6111" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}

	if captured.all()[0].path != "/SelectOrderByMerchantOrderId" {
		t.Errorf("sorgu yolu = %q", captured.all()[0].path)
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>99</ResponseCode></VPosTransactionResponseContract>`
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
			return `<VPosTransactionResponseContract>
	<ResponseCode>00</ResponseCode>
	<VPosOrderData><OrderContract><LastOrderStatus>` + code + `</LastOrderStatus></OrderContract></VPosOrderData>
</VPosTransactionResponseContract>`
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

func TestOrderHistory(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) string {
		return `<VPosTransactionResponseContract><ResponseCode>00</ResponseCode><VPosOrderData>kayitlar</VPosOrderData></VPosTransactionResponseContract>`
	})

	history, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["VPosOrderData"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	if captured.all()[0].path != "/SelectOrder" {
		t.Errorf("döküm yolu = %q", captured.all()[0].path)
	}
}

func TestAltUyeIsyeri(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		request, _ := bankxml.Decode(raw, charset.Latin1)

		if request["SubMerchantId"] != "ALT001" {
			t.Errorf("alt üye işyeri = %v", request["SubMerchantId"])
		}

		_, _ = w.Write([]byte("<html/>"))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		CustomerID:    testCustomerID,
		Username:      testUsername,
		Password:      testPassword,
		SubMerchantID: "ALT001",
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
}

// ISO-8859-1 Türkçe harfleri taşımıyor; mevcut davranış sabitleniyor.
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

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
