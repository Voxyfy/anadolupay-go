package craftgate

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testAPIKey      = "api-key-degeri"
	testSecretKey   = "secret-key-degeri"
	testCallbackKey = "3d-callback-key"
	testHookKey     = "merchant-hook-key"
)

type capture struct {
	method string
	target string
	body   string
	header http.Header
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

// stub, isteği kaydeden bir sunucu kurar. handler'a yol ve gövde
// verilir; yanıt data zarfına sarılır.
func stub(t *testing.T, handler func(target string, body map[string]any) map[string]any) (*Gateway, *recorder, string) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{
			method: r.Method,
			target: r.URL.RequestURI(),
			body:   string(raw),
			header: r.Header.Clone(),
		})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": handler(r.URL.RequestURI(), body)})
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		APIKey:          testAPIKey,
		SecretKey:       testSecretKey,
		BaseURL:         server.URL,
		CallbackKey:     testCallbackKey,
		MerchantHookKey: testHookKey,
		HTTPClient:      server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records, server.URL
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/donus",
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "5258640000000001",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "000",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		APIKey:    testAPIKey,
		SecretKey: testSecretKey,
		BaseURL:   "https://sandbox-api.craftgate.io",
	}

	if _, err := New(full); err != nil {
		t.Fatalf("tam yapılandırma reddedildi: %v", err)
	}

	cases := map[string]func(*Config){
		"APIKey":    func(c *Config) { c.APIKey = "" },
		"SecretKey": func(c *Config) { c.SecretKey = " " },
		"BaseURL":   func(c *Config) { c.BaseURL = "" },
	}

	for name, mutate := range cases {
		config := full
		mutate(&config)

		_, err := New(config)
		if err == nil {
			t.Fatalf("%s eksikken hata beklenirdi", name)
		}

		if !errors.Is(err, anadolupay.ErrPaymentFailed) || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: beklenmeyen hata: %v", name, err)
		}
	}
}

func TestVarsayilanlar(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	if gateway.paymentGroup != "PRODUCT" {
		t.Fatalf("varsayılan ödeme grubu PRODUCT olmalı, gelen: %s", gateway.paymentGroup)
	}

	if gateway.lang != "tr" {
		t.Fatalf("varsayılan dil tr olmalı, gelen: %s", gateway.lang)
	}

	if !gateway.verifyHash {
		t.Fatal("imza doğrulaması sıfır değerde açık olmalı")
	}
}

func TestUcBoyutluHazirSayfaDondurur(t *testing.T) {
	page := "<html><body>3D sayfası</body></html>"

	gateway, records, baseURL := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"paymentId":   "1",
			"htmlContent": base64.StdEncoding.EncodeToString([]byte(page)),
		}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	// Craftgate'e form POST edilmez; sayfa doğrudan tarayıcıya basılır.
	if response.HTMLContent != page {
		t.Fatalf("sayfa base64'ten çözülmeli, gelen: %q", response.HTMLContent)
	}

	if response.FormAction != "" || len(response.FormFields) != 0 {
		t.Fatal("Craftgate form alanı döndürmez")
	}

	// Hazır sayfa da müşterinin tarayıcısına basılması gereken bir
	// adımdır; yanıt bunu bildirmeli.
	if !response.RequiresForm() {
		t.Fatal("yanıt tarayıcı adımı gerektirmeli")
	}

	if response.HTMLForm("") != page {
		t.Fatal("hazır sayfa doğrudan döndürülmeli")
	}

	sent := records.all()
	if len(sent) != 1 || sent[0].target != "/payment/v1/card-payments/3ds-init" {
		t.Fatalf("beklenmeyen istek: %+v", sent)
	}

	if sent[0].method != http.MethodPost {
		t.Fatalf("POST beklenirdi, gelen: %s", sent[0].method)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent[0].body), &body)

	if body["callbackUrl"] != "https://magaza.example/donus" {
		t.Fatalf("dönüş adresi taşınmadı: %v", body["callbackUrl"])
	}

	// Tutarlar kuruş değil ondalık sayı olarak gider.
	if body["price"] != 199.90 || body["paidPrice"] != 199.90 {
		t.Fatalf("tutar ondalık sayı olmalı: %v", body["price"])
	}

	if body["currency"] != "TRY" || body["paymentGroup"] != "PRODUCT" || body["paymentPhase"] != "AUTH" {
		t.Fatalf("ödeme bilgisi yanlış: %v", body)
	}

	if body["conversationId"] != "ODMTEST1" || body["externalId"] != "ODMTEST1" {
		t.Fatalf("sipariş numarası taşınmadı: %v", body)
	}

	if body["clientIp"] != "10.0.0.1" || body["installment"] != float64(1) {
		t.Fatalf("istek alanları eksik: %v", body)
	}

	card, _ := body["card"].(map[string]any)
	if card["cardNumber"] != "5258640000000001" || card["expireYear"] != "2030" || card["cvc"] != "000" {
		t.Fatalf("kart bilgisi yanlış: %v", card)
	}

	// İmza gövdenin gönderilen baytları üzerinden hesaplanır.
	assertSignature(t, sent[0], baseURL, "/payment/v1/card-payments/3ds-init", sent[0].body)
}

// assertSignature, istek imzasını sunucu tarafında yeniden hesaplar.
func assertSignature(t *testing.T, sent capture, baseURL, path, body string) {
	t.Helper()

	randomKey := sent.header.Get("x-rnd-key")

	if len(randomKey) != randomKeyLength {
		t.Fatalf("rastgele anahtar %d karakter olmalı, gelen %d", randomKeyLength, len(randomKey))
	}

	sum := sha256.Sum256([]byte(baseURL + path + testAPIKey + testSecretKey + randomKey + body))
	expected := base64.StdEncoding.EncodeToString(sum[:])

	if got := sent.header.Get("x-signature"); got != expected {
		t.Fatalf("imza uyuşmuyor:\nbeklenen %s\ngelen    %s", expected, got)
	}

	if sent.header.Get("x-api-key") != testAPIKey {
		t.Fatalf("API anahtarı başlığı eksik: %s", sent.header.Get("x-api-key"))
	}

	if sent.header.Get("x-auth-version") != "v1" {
		t.Fatalf("imza sürümü yanlış: %s", sent.header.Get("x-auth-version"))
	}

	if sent.header.Get("lang") != "tr" {
		t.Fatalf("dil başlığı eksik: %s", sent.header.Get("lang"))
	}
}

func TestUcBoyutluYonlendirmeAdresi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentId": "1", "redirectUrl": "https://craftgate.example/3d/1"}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if response.RedirectURL != "https://craftgate.example/3d/1" {
		t.Fatalf("yönlendirme adresi taşınmadı: %s", response.RedirectURL)
	}
}

func TestUcBoyutluOturumAcilamadi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"errorDescription": "Üye işyeri kapalı"}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil || !strings.Contains(err.Error(), "Üye işyeri kapalı") {
		t.Fatalf("bankanın gerekçesi taşınmalıydı: %v", err)
	}
}

func TestUcBoyutluOturumAcilamadiGerekcesiz(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil || !strings.Contains(err.Error(), "3D oturumu açılamadı") {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
}

func TestUcBoyutluBasariAdresiZorunlu(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentId": "1", "redirectUrl": "https://craftgate.example"}
	})

	data := payment()
	data.SuccessURL = ""

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("SuccessURL yokken hata beklenirdi")
	}
}

func TestBozukSayfaOldugGibiTasinir(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentId": "1", "htmlContent": "base64-degil!!!"}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if response.HTMLContent != "base64-degil!!!" {
		t.Fatalf("çözülemeyen değer olduğu gibi taşınmalı: %q", response.HTMLContent)
	}
}

func TestGuvenliOlmayanOdeme(t *testing.T) {
	gateway, records, baseURL := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Installment = 3

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("ödeme başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "1234" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	sent := records.all()[0]

	if sent.target != "/payment/v1/card-payments" {
		t.Fatalf("beklenmeyen adres: %s", sent.target)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent.body), &body)

	if body["installment"] != float64(3) {
		t.Fatalf("taksit taşınmadı: %v", body["installment"])
	}

	// 3D'siz akışta dönüş adresi gönderilmez.
	if _, ok := body["callbackUrl"]; ok {
		t.Fatal("3D'siz ödemede callbackUrl gönderilmemeli")
	}

	assertSignature(t, sent, baseURL, "/payment/v1/card-payments", sent.body)
}

func TestOnProvizyonAsamasiBildirilir(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1", "paymentStatus": statusSuccess}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.PreAuthorize(context.Background(), data); err != nil {
		t.Fatalf("ön provizyon başarısız: %v", err)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(records.all()[0].body), &body)

	if body["paymentPhase"] != "PRE_AUTH" {
		t.Fatalf("ön provizyon aşaması PRE_AUTH olmalı, gelen: %v", body["paymentPhase"])
	}
}

func TestOdemeReddi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"paymentStatus": "FAILURE",
			"paymentError": map[string]any{
				"errorCode":        "10051",
				"errorDescription": "Yetersiz bakiye",
			},
		}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success {
		t.Fatal("başarısız ödeme Success=false olmalı")
	}

	// Hata ayrıntısı iç blokta gelebiliyor.
	if response.ErrorCode != "10051" || response.ErrorMessage != "Yetersiz bakiye" {
		t.Fatalf("hata bilgisi taşınmadı: %+v", response)
	}

	if response.PaymentID != "ODMTEST1" {
		t.Fatalf("sipariş numarasına düşülmeli: %s", response.PaymentID)
	}
}

func TestOdemeReddiGerekcesiz(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentStatus": "FAILURE"}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, _ := gateway.CreatePayment(context.Background(), data)

	if response.ErrorMessage != "Ödeme reddedildi" {
		t.Fatalf("varsayılan gerekçe beklenirdi: %s", response.ErrorMessage)
	}
}

func TestKartZorunlu(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	data := payment()
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklenirdi")
	}
}

// callback, 3D dönüşünü imzalayarak üretir.
func callback(fields map[string]string) map[string]any {
	payload := make(map[string]any, len(fields)+1)
	for key, value := range fields {
		payload[key] = value
	}

	// İmza API imzasından farklı: sha256 onaltılık ve "###" ayracı.
	value := testCallbackKey
	for _, field := range callbackHashFields {
		value += "###" + fields[field]
	}

	sum := sha256.Sum256([]byte(value))
	payload["hash"] = hex.EncodeToString(sum[:])

	return payload
}

func TestDogrulamaBekleyenOdemeyiTamamlar(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"status":         statusSuccess,
			"completeStatus": completeStatusWaiting,
			"paymentId":      "1234",
			"conversationId": "ODMTEST1",
			"callbackStatus": "SUCCESS",
		}),
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "1234" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 || sent[0].target != "/payment/v1/card-payments/3ds-complete" {
		t.Fatalf("beklenmeyen istek: %+v", sent)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent[0].body), &body)

	// Ödeme numarası sayı olarak gider.
	if body["paymentId"] != float64(1234) {
		t.Fatalf("ödeme numarası sayı olmalı: %v", body["paymentId"])
	}
}

func TestDogrulamaKapanmisOdemeyiTekrarKapatmaz(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"status":         statusSuccess,
			"completeStatus": "COMPLETED",
			"paymentId":      "1234",
			"conversationId": "ODMTEST1",
		}),
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "1234" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	// Craftgate provizyonu kendisi kapattıysa ikinci istek çift çekim
	// demektir.
	if len(records.all()) != 0 {
		t.Fatalf("ek istek gitmemeli: %+v", records.all())
	}
}

func TestDogrulamaTamamlamaReddi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentStatus": "FAILURE"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"status":         statusSuccess,
			"completeStatus": completeStatusWaiting,
			"paymentId":      "1234",
		}),
	})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.Status != anadolupay.VerificationFailed {
		t.Fatalf("başarısız doğrulama beklenirdi: %+v", response)
	}

	// Tamamlama yanıtı numara vermezse dönüşteki numaraya düşülür.
	if response.PaymentID != "1234" {
		t.Fatalf("ödeme numarasına düşülmeli: %s", response.PaymentID)
	}
}

func TestDogrulamaBasarisizDonus(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentStatus": statusSuccess}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"status":         "FAILURE",
			"completeStatus": completeStatusWaiting,
			"paymentId":      "1234",
		}),
	})
	if err != nil {
		t.Fatalf("başarısız dönüş hata olarak dönmemeli: %v", err)
	}

	if response.Success {
		t.Fatal("başarısız dönüş Success=false olmalı")
	}

	if len(records.all()) != 0 {
		t.Fatal("3D geçmediyse tamamlama istenmemeli")
	}
}

func TestDogrulamaImzasiTutmuyorsaReddedilir(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"paymentStatus": statusSuccess}
	})

	payload := callback(map[string]string{
		"status":         statusSuccess,
		"completeStatus": completeStatusWaiting,
		"paymentId":      "1234",
	})
	payload["paymentId"] = "9999"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("imza tutmadığında istek gitmemeli")
	}
}

func TestDogrulamaImzaAlaniYoksaReddedilir(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"status": statusSuccess, "paymentId": "1"},
	})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestDogrulamaCallbackAnahtariYoksaReddedilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		APIKey:     testAPIKey,
		SecretKey:  testSecretKey,
		BaseURL:    server.URL,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	// Anahtar yoksa imza doğrulanamaz; sessizce geçmek yerine reddetmek
	// doğru davranış.
	_, err = gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"status": statusSuccess, "hash": "abc"},
	})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestDogrulamaImzaKontroluKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		APIKey:                  testAPIKey,
		SecretKey:               testSecretKey,
		BaseURL:                 server.URL,
		DisableHashVerification: true,
		HTTPClient:              server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"status":         statusSuccess,
			"completeStatus": "COMPLETED",
			"paymentId":      "1234",
		},
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı doğrulama beklenirdi: %+v", response)
	}
}

func TestWebhookImzasi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	payload := map[string]any{
		"eventType":      "API_VERIFY_AND_AUTH",
		"eventTimestamp": "1700000000",
		"status":         statusSuccess,
		"payloadId":      "1234",
	}

	mac := hmac.New(sha256.New, []byte(testHookKey))
	mac.Write([]byte("API_VERIFY_AND_AUTH" + "1700000000" + statusSuccess + "1234"))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	if !gateway.VerifyWebhookSignature(signature, payload) {
		t.Fatal("geçerli webhook imzası kabul edilmeliydi")
	}

	if gateway.VerifyWebhookSignature("baska-imza", payload) {
		t.Fatal("geçersiz webhook imzası reddedilmeliydi")
	}

	if gateway.VerifyWebhookSignature("", payload) {
		t.Fatal("boş imza reddedilmeliydi")
	}

	// Anahtar tanımlı değilse doğrulama yapılamaz.
	gateway.hookKey = ""

	if gateway.VerifyWebhookSignature(signature, payload) {
		t.Fatal("anahtar yokken imza kabul edilmemeliydi")
	}
}

func TestTamIade(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "5678", "status": statusSuccess}
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "1234",
		Metadata:  map[string]any{"conversation_id": "ODMTEST1"},
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if !response.Success || response.RefundID != "5678" {
		t.Fatalf("beklenmeyen iade yanıtı: %+v", response)
	}

	sent := records.all()[0]

	if sent.target != "/payment/v1/refunds" {
		t.Fatalf("tam iade /refunds ucuna gitmeli, gelen: %s", sent.target)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent.body), &body)

	if body["paymentId"] != float64(1234) {
		t.Fatalf("ödeme numarası sayı olmalı: %v", body["paymentId"])
	}

	if body["refundDestinationType"] != "PROVIDER" || body["conversationId"] != "ODMTEST1" {
		t.Fatalf("iade isteği eksik: %v", body)
	}
}

func TestKismiIadeIslemBazinda(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "5678", "status": statusSuccess}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "1234",
		Amount:    &amount,
		Metadata:  map[string]any{"payment_transaction_id": "9876"},
	})
	if err != nil {
		t.Fatalf("kısmi iade başarısız: %v", err)
	}

	sent := records.all()[0]

	if sent.target != "/payment/v1/refund-transactions" {
		t.Fatalf("kısmi iade işlem ucuna gitmeli, gelen: %s", sent.target)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent.body), &body)

	if body["paymentTransactionId"] != float64(9876) || body["refundPrice"] != 50.00 {
		t.Fatalf("kısmi iade isteği yanlış: %v", body)
	}

	// Tutar verilmediğinde gönderilmeyen conversationId, verilmediyse
	// istekte hiç yer almaz.
	if _, ok := body["conversationId"]; ok {
		t.Fatal("conversationId verilmediğinde gönderilmemeli")
	}
}

func TestKismiIadeIslemNumarasiZorunlu(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	// Craftgate bir ödemeyi birden çok satıcı işlemine bölebildiği için
	// hangi işlemin iade edileceğini paket seçemez.
	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "1234",
		Amount:    &amount,
	})
	if err == nil || !strings.Contains(err.Error(), "payment_transaction_id") {
		t.Fatalf("işlem numarası istenmeliydi: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("eksik veriyle istek gönderilmemeli")
	}
}

func TestIadeSayisalOlmayanNumaralar(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	cases := []anadolupay.RefundPaymentData{
		{PaymentID: "ODMTEST1"},
		{PaymentID: "1234", Amount: &amount, Metadata: map[string]any{"payment_transaction_id": "abc"}},
	}

	for index, data := range cases {
		if _, err := gateway.Refund(context.Background(), data); err == nil {
			t.Fatalf("%d: sayısal olmayan numara reddedilmeliydi", index)
		}
	}
}

func TestIadeReddi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"status": "FAILURE", "errorDescription": "İade süresi geçti"}
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "1234"})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.ErrorMessage != "İade süresi geçti" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestIadeReddiGerekcesiz(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"status": "FAILURE"}
	})

	response, _ := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "1234"})

	if response.ErrorMessage != "İade reddedildi" {
		t.Fatalf("varsayılan gerekçe beklenirdi: %s", response.ErrorMessage)
	}
}

func TestIptalDesteklenmez(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return nil })

	// Craftgate'te gün içi iptal ayrı bir uç değil; mutabakata girmemiş
	// işlemi platform kendisi iptal olarak geçer.
	if _, ok := any(gateway).(anadolupay.Canceller); ok {
		t.Fatal("Craftgate ayrı bir iptal ucu sunmuyor, Canceller uygulanmamalı")
	}
}

func TestOnProvizyonKapama(t *testing.T) {
	gateway, records, baseURL := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "1234",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı kapama beklenirdi: %+v", response)
	}

	sent := records.all()[0]
	path := "/payment/v1/card-payments/1234/post-auth"

	if sent.target != path {
		t.Fatalf("beklenmeyen adres: %s", sent.target)
	}

	var body map[string]any
	_ = json.Unmarshal([]byte(sent.body), &body)

	if body["paidPrice"] != 150.00 {
		t.Fatalf("kapama tutarı yanlış: %v", body["paidPrice"])
	}

	assertSignature(t, sent, baseURL, path, sent.body)
}

func TestOnProvizyonKapamaTutarsiz(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	if _, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{OrderID: "1234"}); err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	// Tutar verilmediğinde bloke tutarının tamamı kapatılır; alan hiç
	// gönderilmez.
	if records.all()[0].body != "{}" {
		t.Fatalf("boş gövde beklenirdi: %s", records.all()[0].body)
	}
}

func TestDurumSorgusuSayisalNumarayla(t *testing.T) {
	gateway, records, baseURL := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"id":             "1234",
			"paymentStatus":  statusSuccess,
			"conversationId": "ODMTEST1",
			"paidPrice":      199.90,
			"currency":       "TRY",
			"installment":    "3",
			"createdDate":    "2026-08-22T14:30:05.000",
			"binNumber":      "525864",
			"lastFourDigits": "0001",
		}
	})

	response, err := gateway.Status(context.Background(), "1234", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if !response.Found || response.Status != anadolupay.StatusPaid {
		t.Fatalf("beklenmeyen durum: %+v", response)
	}

	if response.OrderID != "ODMTEST1" || response.PaymentID != "1234" {
		t.Fatalf("numaralar eşlenmedi: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
		t.Fatalf("tutar eşlenmedi: %+v", response.Amount)
	}

	if response.Installment != 3 || response.MaskedCardNumber != "525864******0001" {
		t.Fatalf("alanlar eşlenmedi: %+v", response)
	}

	sent := records.all()[0]

	// Sayısal değer doğrudan ödeme numarası sayılır.
	if sent.method != http.MethodGet || sent.target != "/payment-reporting/v1/payments/1234" {
		t.Fatalf("beklenmeyen istek: %s %s", sent.method, sent.target)
	}

	assertSignature(t, sent, baseURL, "/payment-reporting/v1/payments/1234", "")
}

func TestDurumSorgusuSiparisNumarasiylaArar(t *testing.T) {
	gateway, records, baseURL := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"items": []any{
			map[string]any{"id": "1234", "paymentStatus": statusSuccess},
		}}
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if !response.Found || response.PaymentID != "1234" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	// Sipariş numarası sayısal olmadığında raporlama ucunda aranır.
	target := records.all()[0].target

	if !strings.HasPrefix(target, "/payment-reporting/v1/payments?") {
		t.Fatalf("beklenmeyen adres: %s", target)
	}

	for _, expected := range []string{"conversationId=ODMTEST1", "page=0", "size=1"} {
		if !strings.Contains(target, expected) {
			t.Fatalf("%s sorguda yok: %s", expected, target)
		}
	}

	// İmza yolun sorgu dizgisiyle birlikte hâli üzerinden hesaplanır.
	assertSignature(t, records.all()[0], baseURL, target, "")
}

func TestDurumSorgusuOdemeNumarasiVerilebilir(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"id": "1234", "paymentStatus": statusSuccess}
	})

	_, err := gateway.Status(context.Background(), "ODMTEST1", map[string]any{"payment_id": "1234"})
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if records.all()[0].target != "/payment-reporting/v1/payments/1234" {
		t.Fatalf("verilen ödeme numarası kullanılmalı: %s", records.all()[0].target)
	}
}

func TestDurumSorgusuBulunamadi(t *testing.T) {
	cases := []map[string]any{
		{},
		{"items": []any{}},
	}

	for index, payload := range cases {
		gateway, _, _ := stub(t, func(string, map[string]any) map[string]any { return payload })

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%d: sorgu başarısız: %v", index, err)
		}

		if response.Found || response.Status != anadolupay.StatusUnknown {
			t.Fatalf("%d: sipariş bulunmamalıydı: %+v", index, response)
		}
	}
}

func TestDurumSorgusuFiyataDuser(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		// paidPrice yoksa price okunur.
		return map[string]any{"id": "1", "paymentStatus": statusSuccess, "price": 99.95}
	})

	response, err := gateway.Status(context.Background(), "1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 9995 {
		t.Fatalf("tutar price alanından okunmalı: %+v", response.Amount)
	}

	// Para birimi bildirilmediğinde TRY varsayılır.
	if response.Amount.Currency() != "TRY" {
		t.Fatalf("para birimi TRY'ye düşmeli: %s", response.Amount.Currency())
	}
}

func TestHataliYanitZarfiAcilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Hatalar data zarfı yerine errors altında geliyor.
		_, _ = w.Write([]byte(`{"errors":[{"errorCode":"1001","errorDescription":"Geçersiz kart"}]}`))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		APIKey:     testAPIKey,
		SecretKey:  testSecretKey,
		BaseURL:    server.URL,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("hata yanıtı taşıma hatası olmamalı: %v", err)
	}

	if response.Success {
		t.Fatal("hata yanıtı Success=false olmalı")
	}

	if _, ok := response.Raw["errors"]; !ok {
		t.Fatalf("hata listesi ham yanıtta taşınmalı: %v", response.Raw)
	}
}

func TestHareketDokumu(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"items": []any{map[string]any{"id": "1"}}}
	})

	response, err := gateway.OrderHistory(context.Background(), "1234", nil)
	if err != nil {
		t.Fatalf("döküm alınamadı: %v", err)
	}

	if _, ok := response["items"]; !ok {
		t.Fatalf("döküm listesi beklenirdi: %v", response)
	}

	if records.all()[0].target != "/payment-reporting/v1/payments/1234/transactions" {
		t.Fatalf("beklenmeyen adres: %s", records.all()[0].target)
	}
}

func TestBinSorgusu(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"bankName":        "Akbank",
			"cardAssociation": "MASTER_CARD",
			"cardType":        "CREDIT_CARD",
			"commercial":      true,
		}
	})

	response, err := gateway.BinLookup(context.Background(), "525864", nil)
	if err != nil {
		t.Fatalf("BIN sorgusu başarısız: %v", err)
	}

	if !response.Found || response.BankName != "Akbank" || response.Brand != "MASTER_CARD" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	// Craftgate CREDIT_CARD döner; ortak sözlükte "credit".
	if response.Type != anadolupay.CardTypeCredit {
		t.Fatalf("kart tipi yanlış: %s", response.Type)
	}

	if response.Commercial == nil || !*response.Commercial {
		t.Fatal("ticari kart işareti taşınmalı")
	}

	if records.all()[0].target != "/installment/v1/bins/525864" {
		t.Fatalf("beklenmeyen adres: %s", records.all()[0].target)
	}
}

func TestBinSorgusuBulunamadi(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.BinLookup(context.Background(), "000000", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if response.Found {
		t.Fatal("BIN tanınmamalıydı")
	}
}

func TestBinSorgusuEksikAlanlar(t *testing.T) {
	gateway, _, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"bankName": "Ziraat"}
	})

	response, err := gateway.BinLookup(context.Background(), "540667", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	// Sağlayıcı bildirmediğinde alan nil kalır; "hayır" demek yanlış
	// olur.
	if response.Commercial != nil || response.Type != "" {
		t.Fatalf("bildirilmeyen alanlar boş kalmalı: %+v", response)
	}
}

func TestTaksitSecenekleri(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{"items": []any{
			map[string]any{
				"bankName": "Akbank",
				"installmentPrices": []any{
					map[string]any{"installmentNumber": 1, "totalPrice": 199.90, "installmentPrice": 199.90},
					map[string]any{"installmentNumber": 3, "totalPrice": 209.90, "installmentPrice": 69.97},
					// Sıfır ve altı taksit anlamsızdır.
					map[string]any{"installmentNumber": 0},
					"gecersiz",
				},
			},
			// Fiyat listesi taşımayan kayıt atlanmalı.
			map[string]any{"bankName": "Garanti"},
			"gecersiz",
		}}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"525864",
	)
	if err != nil {
		t.Fatalf("taksit sorgusu başarısız: %v", err)
	}

	if len(options) != 2 {
		t.Fatalf("iki seçenek beklenirdi, gelen: %d", len(options))
	}

	if options[0].Count != 1 || options[0].BankName != "Akbank" {
		t.Fatalf("ilk seçenek yanlış: %+v", options[0])
	}

	if options[1].TotalPrice == nil || options[1].TotalPrice.MinorUnits() != 20990 {
		t.Fatalf("toplam tutar eşlenmedi: %+v", options[1].TotalPrice)
	}

	if options[1].MonthlyPrice == nil || options[1].MonthlyPrice.MinorUnits() != 6997 {
		t.Fatalf("aylık tutar eşlenmedi: %+v", options[1].MonthlyPrice)
	}

	target := records.all()[0].target

	for _, expected := range []string{"price=199.90", "currency=TRY", "binNumber=525864"} {
		if !strings.Contains(target, expected) {
			t.Fatalf("%s sorguda yok: %s", expected, target)
		}
	}
}

func TestTaksitSecenekleriBinsiz(t *testing.T) {
	gateway, records, _ := stub(t, func(string, map[string]any) map[string]any {
		return map[string]any{}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"",
	)
	if err != nil {
		t.Fatalf("taksit sorgusu başarısız: %v", err)
	}

	if len(options) != 0 {
		t.Fatalf("boş liste beklenirdi: %v", options)
	}

	if strings.Contains(records.all()[0].target, "binNumber") {
		t.Fatal("BIN verilmediğinde sorguya eklenmemeli")
	}
}

func TestAgHatasiTasinir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()

	gateway, err := New(Config{
		APIKey:    testAPIKey,
		SecretKey: testSecretKey,
		BaseURL:   server.URL,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.OrderHistory(context.Background(), "1234", nil); !errors.Is(err, anadolupay.ErrTransport) {
		t.Fatalf("ErrTransport beklenirdi, gelen: %v", err)
	}
}
