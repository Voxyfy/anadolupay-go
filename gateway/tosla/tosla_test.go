package tosla

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testClientID  = "1000000001"
	testAPIUser   = "apiuser"
	testSecretKey = "test-secret-key"
)

// fixedNow, zaman damgasını sabitler. 22 Ağustos 2026, 13:45:30 UTC+3.
var fixedNow = time.Date(2026, 8, 22, 13, 45, 30, 0, turkeyOffset)

type capture struct {
	path    string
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

func stub(t *testing.T, handler func(path string, request map[string]any) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var request map[string]any
		_ = json.Unmarshal(raw, &request)

		records.add(capture{path: r.URL.Path, request: request})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(r.URL.Path, request))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ClientID:         testClientID,
		APIUser:          testAPIUser,
		SecretKey:        testSecretKey,
		PaymentAPIURL:    server.URL,
		Gateway3DURL:     "https://tosla.example/3d",
		Gateway3DHostURL: "https://tosla.example/host",
		HTTPClient:       server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	gateway.now = func() time.Time { return fixedNow }

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/donus",
		Customer:   map[string]any{"email": "test@example.com"},
		Card: &anadolupay.CardData{
			Number:      "4111111111111111",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "123",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		ClientID:      testClientID,
		APIUser:       testAPIUser,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://tosla.example",
	}

	for _, field := range []string{"ClientID", "APIUser", "SecretKey", "PaymentAPIURL"} {
		config := full

		switch field {
		case "ClientID":
			config.ClientID = ""
		case "APIUser":
			config.APIUser = ""
		case "SecretKey":
			config.SecretKey = ""
		case "PaymentAPIURL":
			config.PaymentAPIURL = ""
		}

		if _, err := New(config); err == nil {
			t.Errorf("%s eksikken yapılandırma kabul edildi", field)
		} else if !strings.Contains(err.Error(), field) {
			t.Errorf("%s eksikliği mesajda görünmüyor: %v", field, err)
		}
	}
}

// İmzayı sunucu tarafında yeniden hesaplayarak şemanın doğruluğunu
// kanıtlar. base64(sha512(secret + clientId + apiUser + rnd + timeSpan)).
func TestIstekImzasi(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0].request

	expected := hashBase64(
		testSecretKey +
			anadolupay.StringValue(request["clientId"]) +
			anadolupay.StringValue(request["apiUser"]) +
			anadolupay.StringValue(request["rnd"]) +
			anadolupay.StringValue(request["timeSpan"]),
	)

	if request["hash"] != expected {
		t.Errorf("imza uyuşmuyor:\n alınan:   %v\n beklenen: %v", request["hash"], expected)
	}

	if request["clientId"] != testClientID || request["apiUser"] != testAPIUser {
		t.Errorf("kimlik alanları eksik: %v", request)
	}
}

// Zaman damgası sunucunun yerel saatinden değil UTC+3'ten üretilmeli.
// Aksi hâlde Tosla her isteği doğrulama hatasıyla reddeder.
func TestZamanDamgasiTurkiyeSaatinde(t *testing.T) {
	if got := timeSpan(fixedNow); got != "20260822134530" {
		t.Errorf("timeSpan = %q, beklenen 20260822134530", got)
	}

	// Aynı an UTC olarak verildiğinde de Türkiye saatine çevrilmeli.
	utc := fixedNow.UTC()

	if got := timeSpan(utc); got != "20260822134530" {
		t.Errorf("UTC girdide timeSpan = %q, beklenen 20260822134530", got)
	}

	// Farklı bir dilimde verilen aynı an da aynı damgayı üretmeli.
	tokyo := fixedNow.In(time.FixedZone("+09", 9*60*60))

	if got := timeSpan(tokyo); got != "20260822134530" {
		t.Errorf("başka dilimde timeSpan = %q", got)
	}
}

// Her istek tekrarsız bir rnd taşımalı. Tahmin edilebilir bir rnd
// imzanın yeniden oynatılabilmesi demek.
func TestRndTekrarEtmez(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	seen := make(map[string]bool)

	for i := 0; i < 20; i++ {
		if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
	}

	for _, request := range captured.all() {
		random := anadolupay.StringValue(request.request["rnd"])

		if len(random) != randomLength {
			t.Fatalf("rnd uzunluğu %d, beklenen %d", len(random), randomLength)
		}

		if seen[random] {
			t.Fatalf("rnd tekrar etti: %q", random)
		}

		seen[random] = true
	}
}

// 3D akışı iki adımlı. Önce sunucudan oturum açılır, sonra kart
// alanlarını taşıyan form döner.
func TestCreatePayment3DSecure(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	if response.FormAction != "https://tosla.example/3d" {
		t.Errorf("form adresi = %q", response.FormAction)
	}

	expected := map[string]string{
		"ThreeDSessionId": "SESSION1",
		"CardHolderName":  "Test Kullanıcı",
		"CardNo":          "4111111111111111",
		"ExpireDate":      "12/30",
		"Cvv":             "123",
	}

	for key, want := range expected {
		if response.FormFields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, response.FormFields[key], want)
		}
	}

	requests := captured.all()

	if len(requests) != 1 || requests[0].path != "/threeDPayment" {
		t.Fatalf("beklenmeyen istek: %+v", requests)
	}

	request := requests[0].request

	// Tutar kuruş, para birimi sayısal kod olarak gider.
	if request["amount"] != float64(19990) {
		t.Errorf("tutar = %v, beklenen 19990 kuruş", request["amount"])
	}

	if request["currency"] != float64(949) {
		t.Errorf("para birimi = %v, beklenen 949", request["currency"])
	}

	if request["callbackUrl"] != "https://magaza.example/donus" {
		t.Errorf("dönüş adresi = %v", request["callbackUrl"])
	}

	// Tek çekim sıfır olarak bildirilir.
	if request["installmentCount"] != float64(0) {
		t.Errorf("taksit = %v, tek çekimde 0 olmalı", request["installmentCount"])
	}
}

func TestCreatePaymentTaksit(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	data := payment()
	data.Installment = 6

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if got := captured.all()[0].request["installmentCount"]; got != float64(6) {
		t.Errorf("taksit = %v, beklenen 6", got)
	}
}

// 3D Host'ta kart Tosla'nın sayfasında toplanır. Müşteri GET ile
// yönlendirilir ve kart satıcı sunucusuna hiç uğramaz.
func TestCreatePayment3DHost(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host kartsız çalışmalı: %v", err)
	}

	if response.RedirectURL != "https://tosla.example/host/SESSION1" {
		t.Errorf("yönlendirme adresi = %q", response.RedirectURL)
	}

	if response.RequiresForm() {
		t.Error("3D Host modelinde form beklenmez")
	}
}

func TestCreatePaymentPreAuth(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	if _, err := gateway.PreAuthorize(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if got := captured.all()[0].path; got != "/threeDPreAuth" {
		t.Errorf("ön provizyon ucu = %q, beklenen /threeDPreAuth", got)
	}
}

func TestCreatePaymentOturumAcilamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"Code": "998", "Message": "Validasyon Hatası"}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("oturum açılamadığında hata beklendi")
	}

	// Sağlayıcının mesajı kaybolmamalı.
	if !strings.Contains(err.Error(), "Validasyon Hatası") {
		t.Errorf("sağlayıcı mesajı iletilmedi: %v", err)
	}
}

func TestCreatePaymentDonusAdresiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	data := payment()
	data.SuccessURL = ""

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("dönüş adresi olmadan hata beklendi")
	}
}

func TestCreatePaymentNonSecure(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{
			"BankResponseCode": "00",
			"TransactionId":    "TRX1",
		}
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

	requests := captured.all()

	if requests[0].path != "/Payment" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	// 3D'siz akışta son kullanma tarihi ayraçsız gider.
	if requests[0].request["expireDate"] != "1230" {
		t.Errorf("son kullanma = %v, beklenen 1230", requests[0].request["expireDate"])
	}
}

func TestCreatePaymentNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{
			"BankResponseCode":    "51",
			"BankResponseMessage": "Yetersiz bakiye",
		}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("sağlayıcı reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success {
		t.Error("ödeme başarısız olmalıydı")
	}

	if response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "51" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

// Dönüş imzası, alan adları yanıtın HashParameters alanında bildirilen
// alanların değerlerinden hesaplanır.
func callbackPayload(status string) map[string]any {
	payload := map[string]any{
		"OrderId":          "ODMTEST1",
		"MdStatus":         "1",
		"BankResponseCode": status,
		"RequestStatus":    "1",
		"TransactionId":    "TRX1",
		"HashParameters":   "OrderId,MdStatus,BankResponseCode,RequestStatus,ClientId,ApiUser",
	}

	values := "ODMTEST1" + "1" + status + "1" + testClientID + testAPIUser
	payload["Hash"] = hashBase64(testSecretKey + values)

	return payload
}

func TestVerifyBasarili(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload("00"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.Status != anadolupay.VerificationSuccess {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	if response.PaymentID != "TRX1" {
		t.Errorf("PaymentID = %q", response.PaymentID)
	}

	// Tosla provizyonu kendisi tamamlar. Ek istek atılmamalı.
	if len(captured.all()) != 0 {
		t.Error("doğrulama için ağ isteği atıldı")
	}
}

func TestVerifyBasarisiz(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload("51"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("başarısız dönüş başarılı sayıldı")
	}
}

func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	payload := callbackPayload("00")
	payload["Hash"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

// HashParameters gelmezse imza hesaplanamaz. Bu durumda yanıt kabul
// edilmemeli.
func TestVerifyHashParametersEksik(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	payload := callbackPayload("00")
	delete(payload, "HashParameters")

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

// ClientId ve ApiUser dönüşte gelmez. İmza hesabında yapılandırmadan
// tamamlanmaları gerekir.
func TestVerifyKimlikAlanlariYapilandirmadanTamamlanir(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	payload := callbackPayload("00")

	// Dönüşte bu alanlar yok. İmza yine doğrulanmalı.
	if _, ok := payload["ClientId"]; ok {
		t.Fatal("test verisi ClientId taşımamalı")
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("kimlik alanları tamamlanmadı: %v", err)
	}

	if !response.Success {
		t.Error("doğrulama başarılı olmalıydı")
	}
}

func TestVerifyImzaDogrulamasiKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ClientID:                testClientID,
		APIUser:                 testAPIUser,
		SecretKey:               testSecretKey,
		PaymentAPIURL:           server.URL,
		HTTPClient:              server.Client(),
		DisableHashVerification: true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"BankResponseCode": "00", "OrderId": "ODMTEST1"},
	})
	if err != nil {
		t.Fatalf("imza doğrulaması kapalıyken hata: %v", err)
	}

	if !response.Success {
		t.Error("doğrulama başarılı olmalıydı")
	}
}

func TestRefund(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"BankResponseCode": "00", "TransactionId": "RFND1"}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.RefundID != "RFND1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if requests[0].path != "/refund" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	if requests[0].request["amount"] != float64(5000) {
		t.Errorf("iade tutarı = %v, beklenen 5000 kuruş", requests[0].request["amount"])
	}
}

// Tutar verilmezse alan hiç gönderilmez. Tosla bunu tam iade sayar.
func TestRefundTutarsiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"BankResponseCode": "00"}
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := captured.all()[0].request["amount"]; ok {
		t.Error("tutarsız iadede amount alanı gönderilmemeli")
	}
}

func TestCancel(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"BankResponseCode": "00", "TransactionId": "VOID1"}
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", response)
	}

	if captured.all()[0].path != "/void" {
		t.Errorf("iptal ucu = %q, beklenen /void", captured.all()[0].path)
	}
}

func TestCancelReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"BankResponseCode": "99", "Message": "İşlem bulunamadı"}
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "YOK"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success || response.ErrorMessage != "İşlem bulunamadı" {
		t.Errorf("iptal reddi eşlenmedi: %+v", response)
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"BankResponseCode": "00", "TransactionId": "CAP1"}
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("provizyon kapama başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if requests[0].path != "/postAuth" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	if requests[0].request["amount"] != float64(15000) {
		t.Errorf("kapama tutarı = %v", requests[0].request["amount"])
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{
			"RequestStatus": "1",
			"TransactionId": "TRX1",
			"Amount":        19990,
			"CreateDate":    "2026-08-22T13:45:30",
			"MaskedPan":     "411111****1111",
		}
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
		t.Errorf("tutar = %v, beklenen 19990 kuruş", response.Amount)
	}

	if response.MaskedCardNumber != "411111****1111" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}

	if captured.all()[0].path != "/inquiry" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"0": anadolupay.StatusFailed,
		"1": anadolupay.StatusPaid,
		"2": anadolupay.StatusCancelled,
		"3": anadolupay.StatusRefunded,
		"5": anadolupay.StatusPreAuthorized,
		"9": anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
			return map[string]any{"RequestStatus": code}
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("RequestStatus %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"Code": "404", "Message": "Sipariş bulunamadı"}
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

func TestOrderHistory(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"Transactions": []any{map[string]any{"TransactionId": "TRX1"}}}
	})

	history, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["Transactions"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	if captured.all()[0].path != "/history" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

// BIN verilmezse taksit başına hesaplanmış tutarlar döner.
func TestInstallmentOptionsTutarlar(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{
			"InstallmentOptions": []any{
				map[string]any{"Installment": 1, "Amount": 19990},
				map[string]any{"Installment": 3, "Amount": 21000},
				map[string]any{"Installment": 0, "Amount": 100},
				"bozuk",
			},
		}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"",
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(options) != 2 {
		t.Fatalf("iki seçenek beklendi: %+v", options)
	}

	if options[1].Count != 3 || options[1].TotalPrice == nil ||
		options[1].TotalPrice.MinorUnits() != 21000 {
		t.Errorf("üç taksit seçeneği yanlış: %+v", options[1])
	}

	if captured.all()[0].path != "/GetInstallmentOptions" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}

	if captured.all()[0].request["amount"] != float64(19990) {
		t.Errorf("tutar gönderilmedi: %v", captured.all()[0].request)
	}
}

// BIN verilirse karta özel komisyon oranları döner, tutar dönmez.
func TestInstallmentOptionsKomisyonOranlari(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{
			"BankName": "Akbank",
			"CommissionPackages": []any{
				map[string]any{
					"InstallmentRate": map[string]any{
						"T2": map[string]any{"Rate": 2.5},
						"T3": map[string]any{"Rate": 3.75},
						"T0": map[string]any{"Rate": 0},
						"Tx": map[string]any{"Rate": 1},
					},
				},
			},
		}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"411111",
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(options) != 2 {
		t.Fatalf("iki seçenek beklendi: %+v", options)
	}

	byCount := map[int]anadolupay.InstallmentOption{}
	for _, option := range options {
		byCount[option.Count] = option
	}

	three, ok := byCount[3]
	if !ok || three.CommissionRate == nil || *three.CommissionRate != 3.75 {
		t.Errorf("üç taksit oranı yanlış: %+v", three)
	}

	if three.BankName != "Akbank" {
		t.Errorf("banka adı = %q", three.BankName)
	}

	// Bu uçta tutar dönmez.
	if three.TotalPrice != nil {
		t.Errorf("komisyon sorgusunda tutar dolmamalı: %v", three.TotalPrice)
	}

	requests := captured.all()

	if requests[0].path != "/GetCommissionAndInstallmentInfo" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	if requests[0].request["bin"] != float64(411111) {
		t.Errorf("BIN = %v, beklenen 411111", requests[0].request["bin"])
	}
}

// BIN'in yalnızca ilk altı hanesi gönderilir.
func TestInstallmentOptionsBinKisaltilir(t *testing.T) {
	gateway, captured := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"CommissionPackages": []any{}}
	})

	if _, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"41111112345",
	); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if got := captured.all()[0].request["bin"]; got != float64(411111) {
		t.Errorf("BIN = %v, ilk altı haneye kısaltılmalıydı", got)
	}
}

func TestInstallmentOptionsGecersizBin(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	if _, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"abcdef",
	); err == nil {
		t.Fatal("geçersiz BIN için hata beklendi")
	}
}

func TestDesteklenmeyenParaBirimi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{"ThreeDSessionId": "SESSION1"}
	})

	data := payment()
	data.Amount = anadolupay.FromMinorUnits(19990, "XYZ")

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("desteklenmeyen para biriminde hata beklendi")
	}
}

func TestNumericCurrency(t *testing.T) {
	tests := map[string]int{"949": 949, "036": 36, "840": 840}

	for input, want := range tests {
		got, err := numericCurrency(input)
		if err != nil {
			t.Fatalf("numericCurrency(%q) hata: %v", input, err)
		}

		if got != want {
			t.Errorf("numericCurrency(%q) = %d, beklenen %d", input, got, want)
		}
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ClientID:      testClientID,
		APIUser:       testAPIUser,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.Status(context.Background(), "ODMTEST1", nil)

	if !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
