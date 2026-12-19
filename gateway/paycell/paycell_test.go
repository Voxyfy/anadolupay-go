package paycell

import (
	"context"
	"crypto/sha256"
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
	"time"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testAppName  = "PAYCELLTEST"
	testAppPwd   = "PaycellTestPassword"
	testSecret   = "PAYCELL12345"
	testMerchant = "9998"
	testMSISDN   = "905551112233"
)

var fixedNow = time.Date(2026, 8, 22, 13, 45, 30, 0, time.UTC)

type capture struct {
	path string
	body map[string]any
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

// tokenPath, test sunucusunda kart token ucunun yoludur.
const tokenPath = "/token"

func stub(t *testing.T, handler func(path string, body map[string]any) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{path: r.URL.Path, body: body})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(r.URL.Path, body))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         server.URL + tokenPath,
		PaymentAPIURL:       server.URL,
		Gateway3DURL:        "https://paycell.example/3d",
		MSISDN:              testMSISDN,
		HTTPClient:          server.Client(),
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
		OrderID:    "12345678",
		SuccessURL: "https://magaza.example/donus",
		Customer:   map[string]any{"email": "test@example.com"},
		Card: &anadolupay.CardData{
			Number:      "4111111111111111",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "123",
		},
	}
}

// tokenResponse, imzası geçerli bir kart token yanıtı üretir.
func tokenResponse(gateway *Gateway, cardToken string, body map[string]any) map[string]any {
	header, _ := body["header"].(map[string]any)
	transactionID := anadolupay.StringValue(header["transactionId"])

	response := map[string]any{
		"cardToken": cardToken,
		"header": map[string]any{
			"transactionId":    transactionID,
			"responseDateTime": "20260822134530500",
			"responseCode":     "0",
		},
	}

	response["hashData"] = gateway.responseHash(transactionID, "20260822134530500", "0", cardToken)

	return response
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         "https://paycell.example/token",
		PaymentAPIURL:       "https://paycell.example",
	}

	fields := map[string]func(*Config){
		"ApplicationName":     func(c *Config) { c.ApplicationName = "" },
		"ApplicationPassword": func(c *Config) { c.ApplicationPassword = "" },
		"SecretKey":           func(c *Config) { c.SecretKey = "" },
		"MerchantCode":        func(c *Config) { c.MerchantCode = "" },
		"TokenAPIURL":         func(c *Config) { c.TokenAPIURL = "" },
		"PaymentAPIURL":       func(c *Config) { c.PaymentAPIURL = "" },
	}

	for field, clear := range fields {
		config := full
		clear(&config)

		if _, err := New(config); err == nil {
			t.Errorf("%s eksikken yapılandırma kabul edildi", field)
		} else if !strings.Contains(err.Error(), field) {
			t.Errorf("%s eksikliği mesajda görünmüyor: %v", field, err)
		}
	}
}

// Paycell'in en sık düşülen tuzağı. Özet girdisi büyük harfe
// çevrilmeden hesaplanırsa imza hiçbir zaman tutmaz.
func TestHashGirdiyiBuyukHarfeCevirir(t *testing.T) {
	lower := hash("abc")
	upper := hash("ABC")

	if lower != upper {
		t.Error("özet girdiyi büyük harfe çevirmiyor")
	}

	sum := sha256.Sum256([]byte("ABC"))

	if lower != base64.StdEncoding.EncodeToString(sum[:]) {
		t.Error("özet base64(sha256(UPPER(girdi))) olmalı")
	}
}

// İmzayı bağımsız hesaplayarak iki aşamalı şemayı doğrular.
func TestIkiAsamaliImza(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	securityData := hash(testAppPwd + testAppName)
	expected := hash(testAppName + "TRX1" + "DT1" + "" + "" + testSecret + securityData)

	if got := gateway.requestHash("TRX1", "DT1"); got != expected {
		t.Errorf("istek imzası = %q, beklenen %q", got, expected)
	}

	// Yanıt imzasında responseCode ve cardToken araya girer.
	expectedResponse := hash(testAppName + "TRX1" + "DT1" + "0" + "TOKEN" + testSecret + securityData)

	if got := gateway.responseHash("TRX1", "DT1", "0", "TOKEN"); got != expectedResponse {
		t.Errorf("yanıt imzası = %q, beklenen %q", got, expectedResponse)
	}

	if gateway.requestHash("TRX1", "DT1") == expectedResponse {
		t.Error("istek ve yanıt imzaları aynı çıkıyor")
	}
}

func TestIslemNumarasiVeDamga(t *testing.T) {
	seen := make(map[string]bool)

	for i := 0; i < 100; i++ {
		id, err := transactionID()
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}

		if len(id) != 20 {
			t.Fatalf("işlem numarası %d hane, beklenen 20: %q", len(id), id)
		}

		if seen[id] {
			t.Fatalf("işlem numarası tekrar etti: %q", id)
		}

		seen[id] = true
	}

	stamp, err := transactionDateTime(fixedNow)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(stamp) != 17 {
		t.Errorf("zaman damgası %d hane, beklenen 17: %q", len(stamp), stamp)
	}

	if !strings.HasPrefix(stamp, "20260822134530") {
		t.Errorf("zaman damgası = %q", stamp)
	}
}

// Referans numarası 20 hanedir. Kısa numara soldan doldurulur, uzun
// numara sessizce kesilmez.
func TestReferansNumarasi(t *testing.T) {
	reference, err := referenceNumber("ODM-12345")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if reference != "00000000000000012345" {
		t.Errorf("referans = %q", reference)
	}

	if len(reference) != 20 {
		t.Errorf("referans %d hane", len(reference))
	}

	// Rakam içermeyen numara sıfıra düşer.
	reference, err = referenceNumber("ABC")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if reference != "00000000000000000000" {
		t.Errorf("rakamsız referans = %q", reference)
	}

	// Yirmi haneden uzun numara kesilmek yerine hata verir. Kesilen bir
	// referans başka bir işlemle çakışabilir.
	if _, err := referenceNumber("123456789012345678901"); err == nil {
		t.Fatal("uzun referans için hata beklendi")
	}
}

// 3D akışı üç adımlıdır. Token, oturum, form.
func TestCreatePayment3D(t *testing.T) {
	// Token yanıtının imzası doğrulandığı için bu akış imzalı yanıt
	// üreten sunucuyu kullanır.
	gateway, captured := stubWithToken(t)

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	if response.FormAction != "https://paycell.example/3d" {
		t.Errorf("form adresi = %q", response.FormAction)
	}

	if response.FormFields["threeDSessionId"] != "SESSION1" {
		t.Errorf("oturum kimliği = %q", response.FormFields["threeDSessionId"])
	}

	if response.FormFields["isPost3DResult"] != "true" {
		t.Errorf("isPost3DResult = %q", response.FormFields["isPost3DResult"])
	}

	// Dönüş adresi oturum kimliğini ve abone numarasını sorgu dizgisinde
	// taşımalı. Paycell bunları gövdede geri göndermiyor.
	callback, err := url.Parse(response.FormFields["callbackurl"])
	if err != nil {
		t.Fatalf("dönüş adresi çözümlenemedi: %v", err)
	}

	if callback.Query().Get("threeDSessionId") != "SESSION1" {
		t.Errorf("dönüş adresinde oturum kimliği yok: %q", response.FormFields["callbackurl"])
	}

	if callback.Query().Get("msisdn") != testMSISDN {
		t.Errorf("dönüş adresinde abone numarası yok: %q", response.FormFields["callbackurl"])
	}

	requests := captured.all()

	if len(requests) != 2 {
		t.Fatalf("iki istek beklendi (token + oturum): %d", len(requests))
	}

	// Kart bilgisi yalnızca token ucuna gider.
	if requests[0].path != tokenPath {
		t.Errorf("ilk istek token ucuna gitmeliydi: %q", requests[0].path)
	}

	if requests[0].body["creditCardNo"] != "4111111111111111" {
		t.Errorf("kart numarası token isteğinde yok: %v", requests[0].body)
	}

	if _, ok := requests[1].body["creditCardNo"]; ok {
		t.Error("kart numarası ödeme ucuna gönderildi")
	}

	if requests[1].body["cardToken"] != "TOKEN1" {
		t.Errorf("oturum isteğinde token yok: %v", requests[1].body)
	}

	// Tutar kuruş cinsinden gider.
	if requests[1].body["amount"] != "19990" {
		t.Errorf("tutar = %v, beklenen \"19990\"", requests[1].body["amount"])
	}
}

// stubWithToken, kart token ucuna geçerli imzalı yanıt veren bir sunucu
// kurar.
func stubWithToken(t *testing.T) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	var gateway *Gateway

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{path: r.URL.Path, body: body})

		w.Header().Set("Content-Type", "application/json")

		var response map[string]any

		switch {
		case r.URL.Path == tokenPath:
			response = tokenResponse(gateway, "TOKEN1", body)
		case strings.Contains(r.URL.Path, "getThreeDSession"):
			response = map[string]any{
				"responseHeader":  map[string]any{"responseCode": "0"},
				"threeDSessionId": "SESSION1",
			}
		default:
			response = map[string]any{"responseHeader": map[string]any{"responseCode": "0"}}
		}

		_ = json.NewEncoder(w).Encode(response)
	}))

	t.Cleanup(server.Close)

	built, err := New(Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         server.URL + tokenPath,
		PaymentAPIURL:       server.URL,
		Gateway3DURL:        "https://paycell.example/3d",
		MSISDN:              testMSISDN,
		HTTPClient:          server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	built.now = func() time.Time { return fixedNow }
	gateway = built

	return built, records
}

func TestKartTokenImzasiDogrulanir(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		if path == tokenPath {
			return map[string]any{
				"cardToken": "TOKEN1",
				"hashData":  "bozuk",
				"header":    map[string]any{"responseCode": "0"},
			}
		}

		return map[string]any{}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

func TestKartTokenAlinamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"header": map[string]any{
				"responseCode":        "1",
				"responseDescription": "Kart bilgileri geçersiz",
			},
		}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("token alınamadığında hata beklendi")
	}

	if !strings.Contains(err.Error(), "Kart bilgileri geçersiz") {
		t.Errorf("sağlayıcı mesajı iletilmedi: %v", err)
	}
}

func TestCreatePayment3DAdresiZorunlu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         server.URL + tokenPath,
		PaymentAPIURL:       server.URL,
		HTTPClient:          server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); err == nil {
		t.Fatal("Gateway3DURL olmadan hata beklendi")
	}
}

func TestCreatePaymentNonSecure(t *testing.T) {
	records := &recorder{}

	var gateway *Gateway

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{path: r.URL.Path, body: body})

		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == tokenPath {
			_ = json.NewEncoder(w).Encode(tokenResponse(gateway, "TOKEN1", body))

			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"responseHeader": map[string]any{"responseCode": "0"},
			"orderId":        "ORD1",
		})
	}))
	t.Cleanup(server.Close)

	built, err := New(Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         server.URL + tokenPath,
		PaymentAPIURL:       server.URL,
		MSISDN:              testMSISDN,
		HTTPClient:          server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	built.now = func() time.Time { return fixedNow }
	gateway = built

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := built.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "ORD1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	requests := records.all()

	if requests[1].path != "/provision/" {
		t.Errorf("provizyon yolu = %q", requests[1].path)
	}

	if requests[1].body["paymentType"] != "SALE" {
		t.Errorf("ödeme tipi = %v", requests[1].body["paymentType"])
	}

	if requests[1].body["referenceNumber"] != "00000000000012345678" {
		t.Errorf("referans = %v", requests[1].body["referenceNumber"])
	}
}

// Dönüşte oturum kimliği yoksa hangi işlemin sorgulanacağı bilinemez.
func TestVerifyOturumKimligiYok(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"orderId": "ORD1"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("oturum kimliği olmadan doğrulama başarılı sayıldı")
	}

	if len(captured.all()) != 0 {
		t.Error("oturum kimliği yokken istek atıldı")
	}
}

func TestVerifyBasarili(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		if strings.Contains(path, "getThreeDSessionResult") {
			return map[string]any{
				"responseHeader": map[string]any{"responseCode": "0"},
				"mdStatus":       "1",
				"currentStep":    "PAYMENT_SUCCESS",
			}
		}

		return map[string]any{
			"responseHeader": map[string]any{"responseCode": "0"},
			"orderId":        "ORD1",
		}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"threeDSessionId": "SESSION1", "amount": "19990"},
		Order:   map[string]any{"order_id": "12345678", "amount": "19990", "currency": "TRY"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "ORD1" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if len(requests) != 2 {
		t.Fatalf("iki istek beklendi (oturum sonucu + provizyon): %d", len(requests))
	}

	if requests[0].path != "/getThreeDSessionResult/" || requests[1].path != "/provision/" {
		t.Errorf("istek sırası yanlış: %q, %q", requests[0].path, requests[1].path)
	}

	if requests[1].body["threeDSessionId"] != "SESSION1" {
		t.Errorf("provizyon isteğinde oturum kimliği yok: %v", requests[1].body)
	}
}

// mdStatus 1-4 arası başarı, dışındakiler başarısızdır. Ayrıca
// currentStep ödemenin düştüğünü bildirebilir.
func TestVerifyOturumSonucu(t *testing.T) {
	tests := []struct {
		mdStatus    string
		currentStep string
		want        bool
	}{
		{"1", "PAYMENT_SUCCESS", true},
		{"2", "", true},
		{"3", "", true},
		{"4", "", true},
		{"0", "", false},
		{"7", "", false},
		{"", "", false},
		{"1", "PAYMENT_FAILED", false},
	}

	for _, test := range tests {
		session := map[string]any{"mdStatus": test.mdStatus}
		if test.currentStep != "" {
			session["currentStep"] = test.currentStep
		}

		if got := is3DSuccess(session); got != test.want {
			t.Errorf("mdStatus %q currentStep %q => %v, beklenen %v",
				test.mdStatus, test.currentStep, got, test.want)
		}
	}
}

func TestVerifyDogrulamaBasarisiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"responseHeader": map[string]any{"responseCode": "0"},
			"mdStatus":       "0",
			"mdErrorMessage": "Doğrulama başarısız",
		}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"threeDSessionId": "SESSION1"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("başarısız doğrulama başarılı sayıldı")
	}

	// Provizyon isteği atılmamalı.
	if len(captured.all()) != 1 {
		t.Errorf("doğrulama başarısızken provizyon istendi: %d istek", len(captured.all()))
	}

	if anadolupay.MapString(response.Raw, "errorMessage") != "Doğrulama başarısız" {
		t.Errorf("hata mesajı iletilmedi: %v", response.Raw)
	}
}

func TestRefundVeCancel(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"responseHeader": map[string]any{"responseCode": "0"},
			"orderId":        "ORD1",
		}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "00000000000012345678",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "ORD1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	cancel, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "00000000000012345678",
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !cancel.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", cancel)
	}

	requests := captured.all()

	if requests[0].path != "/refund/" || requests[1].path != "/reverse/" {
		t.Errorf("uçlar yanlış: %q, %q", requests[0].path, requests[1].path)
	}

	if requests[0].body["amount"] != "5000" {
		t.Errorf("iade tutarı = %v, beklenen \"5000\"", requests[0].body["amount"])
	}

	if requests[0].body["originalReferenceNumber"] != "00000000000012345678" {
		t.Errorf("özgün referans = %v", requests[0].body["originalReferenceNumber"])
	}

	// Tutarsız iptalde tutar gönderilmez.
	if _, ok := requests[1].body["amount"]; ok {
		t.Error("iptalde tutar gönderildi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"responseHeader": map[string]any{"responseCode": "0"},
			"orderId":        "ORD1",
		}
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "00000000000012345678",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("provizyon kapama başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/provision/" {
		t.Errorf("istek yolu = %q", item.path)
	}

	if item.body["paymentType"] != "POSTAUTH" {
		t.Errorf("ödeme tipi = %v, beklenen POSTAUTH", item.body["paymentType"])
	}

	if item.body["amount"] != "15000" {
		t.Errorf("kapama tutarı = %v", item.body["amount"])
	}
}

// Durum ayrı bir kod alanından değil, tutarların birleşiminden okunur.
func TestStatus(t *testing.T) {
	tests := []struct {
		name     string
		response map[string]any
		want     anadolupay.OrderStatus
	}{
		{
			"ödenmiş",
			map[string]any{"amount": "19990", "orderId": "ORD1"},
			anadolupay.StatusPaid,
		},
		{
			"iade edilmiş",
			map[string]any{"amount": "19990", "refundedAmount": "19990"},
			anadolupay.StatusRefunded,
		},
		{
			"iptal edilmiş",
			map[string]any{"amount": "19990", "reversedAmount": "19990"},
			anadolupay.StatusCancelled,
		},
		{
			"sıfır iade tutarı iade sayılmaz",
			map[string]any{"amount": "19990", "refundedAmount": "0"},
			anadolupay.StatusPaid,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
				response := map[string]any{"responseHeader": map[string]any{"responseCode": "0"}}
				for key, value := range test.response {
					response[key] = value
				}

				return response
			})

			status, err := gateway.Status(context.Background(), "00000000000012345678", nil)
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}

			if !status.Found {
				t.Fatalf("sipariş bulunmalıydı: %+v", status)
			}

			if status.Status != test.want {
				t.Errorf("durum = %q, beklenen %q", status.Status, test.want)
			}

			// Paycell tutarları kuruş cinsinden bildirir.
			if status.Amount == nil || status.Amount.MinorUnits() != 19990 {
				t.Errorf("tutar = %v, beklenen 19990 kuruş", status.Amount)
			}
		})
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"responseHeader": map[string]any{
				"responseCode":        "1",
				"responseDescription": "İşlem bulunamadı",
			},
		}
	})

	response, err := gateway.Status(context.Background(), "00000000000012345678", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

// Yanıt kodu uca göre responseHeader ya da header altında gelir.
func TestYanitBasligiIkiAdiDaOkur(t *testing.T) {
	if got := responseCode(map[string]any{
		"responseHeader": map[string]any{"responseCode": "0"},
	}); got != "0" {
		t.Errorf("responseHeader okunamadı: %q", got)
	}

	if got := responseCode(map[string]any{
		"header": map[string]any{"responseCode": "5"},
	}); got != "5" {
		t.Errorf("header okunamadı: %q", got)
	}

	// Hiçbiri yoksa kökten okunur.
	if got := responseCode(map[string]any{"responseCode": "9"}); got != "9" {
		t.Errorf("kökten okunamadı: %q", got)
	}
}

// Abone numarası sırası. Açıkça verilen, müşteri kaydı, yapılandırma.
func TestAboneNumarasiSirasi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	if got := gateway.subscriberNumber(nil, "905550000000"); got != "905550000000" {
		t.Errorf("açık değer öncelenmedi: %q", got)
	}

	if got := gateway.subscriberNumber(map[string]any{"msisdn": "905551234567"}, ""); got != "905551234567" {
		t.Errorf("müşteri numarası okunmadı: %q", got)
	}

	if got := gateway.subscriberNumber(map[string]any{"phone": "905559876543"}, ""); got != "905559876543" {
		t.Errorf("telefon alanı okunmadı: %q", got)
	}

	if got := gateway.subscriberNumber(nil, ""); got != testMSISDN {
		t.Errorf("yapılandırmadaki numaraya düşülmedi: %q", got)
	}
}

func TestKimlikBasligi(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"responseHeader": map[string]any{"responseCode": "0"}}
	})

	if _, err := gateway.Status(context.Background(), "12345678", nil); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	header, ok := captured.all()[0].body["requestHeader"].(map[string]any)
	if !ok {
		t.Fatalf("kimlik başlığı yok: %v", captured.all()[0].body)
	}

	if header["applicationName"] != testAppName || header["applicationPwd"] != testAppPwd {
		t.Errorf("kimlik alanları eksik: %v", header)
	}

	if header["clientIPAddress"] != "127.0.0.1" {
		t.Errorf("istemci adresi = %v", header["clientIPAddress"])
	}

	// İmza istek başlığındaki değerlerle hesaplanmalı.
	expected := gateway.requestHash(
		anadolupay.StringValue(header["transactionId"]),
		anadolupay.StringValue(header["transactionDateTime"]),
	)

	if captured.all()[0].body["hashData"] != expected {
		t.Error("hashData istek başlığıyla uyuşmuyor")
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ApplicationName:     testAppName,
		ApplicationPassword: testAppPwd,
		SecretKey:           testSecret,
		MerchantCode:        testMerchant,
		TokenAPIURL:         server.URL + tokenPath,
		PaymentAPIURL:       server.URL,
		HTTPClient:          server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "12345678", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
