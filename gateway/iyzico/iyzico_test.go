package iyzico

import (
	"context"
	"encoding/base64"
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
	testAPIKey    = "sandbox-api-key"
	testSecretKey = "sandbox-secret-key"
)

// capture, test sunucusunun aldığı isteği saklar.
type capture struct {
	path    string
	body    string
	headers http.Header
}

// recorder, kaydedilen istekleri eşzamanlı erişime karşı korur. İstekler
// sunucunun goroutine'inde kaydedilir, testin goroutine'inde okunur.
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

// stub, verilen yol için yanıt döndüren bir test sunucusu kurar ve
// aldığı istekleri sırayla kaydeder.
func stub(t *testing.T, handler func(path string, body string) (int, map[string]any)) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		records.add(capture{path: r.URL.Path, body: string(raw), headers: r.Header.Clone()})

		status, payload := handler(r.URL.Path, string(raw))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)

		if payload != nil {
			_ = json.NewEncoder(w).Encode(payload)
		}
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		BaseURL:    server.URL,
		APIKey:     testAPIKey,
		SecretKey:  testSecretKey,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODM-TEST1",
		SuccessURL: "https://magaza.example/donus",
		Customer: map[string]any{
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
		},
		Card: &anadolupay.CardData{
			Number:      "5528790000000008",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "123",
		},
	}
}

// signFields, imzalanacak alanları test tarafında bağımsız hesaplar.
func signFields(values ...string) string {
	return hmacHex(testSecretKey, strings.Join(values, ":"))
}

func TestNewEksikYapilandirma(t *testing.T) {
	tests := []Config{
		{APIKey: "a", SecretKey: "b"},
		{BaseURL: "https://x", SecretKey: "b"},
		{BaseURL: "https://x", APIKey: "a"},
		{},
	}

	for _, config := range tests {
		if _, err := New(config); err == nil {
			t.Errorf("eksik yapılandırma kabul edildi: %+v", config)
		} else if !errors.Is(err, anadolupay.ErrPaymentFailed) {
			t.Errorf("hata sınıfı ErrPaymentFailed olmalı: %v", err)
		}
	}
}

// İmzanın gönderilen gövdenin tam olarak kendisi üzerinden
// hesaplandığını sunucu tarafında yeniden hesaplayarak doğrular. Gövde
// iki kez kodlanırsa (anahtar sırası ya da kaçış biçimi değişir) bu
// test kırılır.
func TestIYZWSv2ImzasiGonderilenGovdeyleHesaplanir(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, initializeSuccess()
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0]

	authorization := request.headers.Get("Authorization")
	randomKey := request.headers.Get("x-iyzi-rnd")

	if randomKey == "" {
		t.Fatal("x-iyzi-rnd başlığı gönderilmedi")
	}

	if !strings.HasPrefix(authorization, "IYZWSv2 ") {
		t.Fatalf("Authorization başlığı IYZWSv2 şemasını kullanmalı: %q", authorization)
	}

	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(authorization, "IYZWSv2 "))
	if err != nil {
		t.Fatalf("Authorization başlığı base64 değil: %v", err)
	}

	expectedSignature := hmacHex(testSecretKey, randomKey+request.path+request.body)
	expected := "apiKey:" + testAPIKey + "&randomKey:" + randomKey + "&signature:" + expectedSignature

	if string(decoded) != expected {
		t.Errorf("imza dizgisi uyuşmuyor:\n alınan:   %s\n beklenen: %s", decoded, expected)
	}
}

// Her istek tekrar etmeyen bir anahtar taşımalı: iyzico aynı anahtarla
// gelen ikinci isteği yeniden oynatma sayar.
func TestRastgeleAnahtarTekrarEtmez(t *testing.T) {
	seen := make(map[string]bool)

	for i := 0; i < 200; i++ {
		key, err := newRandomKey()
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}

		if seen[key] {
			t.Fatalf("rastgele anahtar tekrar etti: %q", key)
		}

		seen[key] = true
	}
}

func TestUriPathQueryStringiDislar(t *testing.T) {
	tests := map[string]string{
		"/payment/detail":           "/payment/detail",
		"/payment/detail?locale=tr": "/payment/detail",
		"/payment/detail?a=1&b=2":   "/payment/detail",
		"/payment/detail?":          "/payment/detail",
	}

	for input, want := range tests {
		if got := uriPath(input); got != want {
			t.Errorf("uriPath(%q) = %q, beklenen %q", input, got, want)
		}
	}
}

// Gövde kodlanırken HTML kaçışı uygulanmamalı ve sonuna satır sonu
// eklenmemeli: ikisi de imzaya girer.
func TestGovdeKodlamasi(t *testing.T) {
	body, err := encodeBody(map[string]any{"address": "Kadıköy & Üsküdar"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	text := string(body)

	// encoding/json varsayılan olarak '&' karakterini \u0026 biçiminde
	// yazar; kaçış kapatılmadan gövde gereksiz yere farklılaşır.
	if strings.Contains(text, `\u0026`) {
		t.Errorf("HTML kaçışı uygulanmış: %s", text)
	}

	if !strings.Contains(text, "&") {
		t.Errorf("ampersan korunmadı: %s", text)
	}

	if strings.HasSuffix(text, "\n") {
		t.Errorf("gövde satır sonuyla bitiyor: %q", text)
	}
}

func initializeSuccess() map[string]any {
	html := base64.StdEncoding.EncodeToString([]byte("<html>3ds</html>"))

	return map[string]any{
		"status":             "success",
		"paymentId":          "12345",
		"conversationId":     "ODM-TEST1",
		"threeDSHtmlContent": html,
		"signature":          signFields("12345", "ODM-TEST1"),
	}
}

func TestCreatePayment(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, initializeSuccess()
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı olmalıydı: %+v", response)
	}

	if response.PaymentID != "12345" {
		t.Errorf("PaymentID = %q, beklenen 12345", response.PaymentID)
	}

	// iyzico form alanı değil, hazır HTML sayfası döner.
	if response.HTMLContent != "<html>3ds</html>" {
		t.Errorf("HTMLContent = %q, base64 çözülmeliydi", response.HTMLContent)
	}

	if !response.RequiresForm() {
		t.Error("hazır HTML taşıyan yanıt form gerektirir olarak işaretlenmeli")
	}

	request := captured.all()[0]

	if request.path != "/payment/3dsecure/initialize" {
		t.Errorf("istek yolu = %q", request.path)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(request.body), &sent); err != nil {
		t.Fatalf("gövde çözümlenemedi: %v", err)
	}

	// Tutar doğal biçimde gider: 19990 kuruş => "199.9".
	if sent["price"] != "199.9" || sent["paidPrice"] != "199.9" {
		t.Errorf("tutar biçimi yanlış: price=%v paidPrice=%v", sent["price"], sent["paidPrice"])
	}

	if sent["callbackUrl"] != "https://magaza.example/donus" {
		t.Errorf("callbackUrl = %v", sent["callbackUrl"])
	}

	if sent["conversationId"] != "ODM-TEST1" || sent["basketId"] != "ODM-TEST1" {
		t.Errorf("sipariş numarası eşlenmedi: %v / %v", sent["conversationId"], sent["basketId"])
	}

	card, ok := sent["paymentCard"].(map[string]any)
	if !ok {
		t.Fatalf("paymentCard eksik: %v", sent["paymentCard"])
	}

	// iyzico yılı dört haneli bekler.
	if card["expireYear"] != "2030" {
		t.Errorf("expireYear = %v, beklenen 2030", card["expireYear"])
	}

	buyer, ok := sent["buyer"].(map[string]any)
	if !ok {
		t.Fatalf("buyer eksik")
	}

	// "Test Kullanıcı" ad ve soyada bölünür.
	if buyer["name"] != "Test" || buyer["surname"] != "Kullanıcı" {
		t.Errorf("ad ayrıştırma yanlış: %v / %v", buyer["name"], buyer["surname"])
	}
}

func TestCreatePaymentDonusAdresiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, initializeSuccess()
	})

	data := payment()
	data.SuccessURL = ""

	_, err := gateway.CreatePayment(context.Background(), data)
	if err == nil {
		t.Fatal("dönüş adresi olmadan hata beklendi")
	}

	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Errorf("hata sınıfı ErrPaymentFailed olmalı: %v", err)
	}
}

func TestCreatePaymentVarsayilanDonusAdresi(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(initializeSuccess())
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		BaseURL:            server.URL,
		APIKey:             testAPIKey,
		SecretKey:          testSecretKey,
		HTTPClient:         server.Client(),
		DefaultCallbackURL: "https://magaza.example/varsayilan",
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	data := payment()
	data.SuccessURL = ""

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("varsayılan dönüş adresi kullanılmalıydı: %v", err)
	}
}

func TestCreatePaymentKartsizReddedilir(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, initializeSuccess()
	})

	data := payment()
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklendi")
	}
}

func TestCreatePaymentSaglayiciReddi(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":       "failure",
			"errorCode":    "5008",
			"errorMessage": "Kart numarası geçersiz",
		}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("sağlayıcı reddinde hata beklendi")
	}

	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Errorf("hata sınıfı ErrPaymentFailed olmalı: %v", err)
	}

	// Bankanın mesajı kaybolmamalı; entegrasyon hatalarını ayıklamanın
	// tek yolu bu.
	if !strings.Contains(err.Error(), "Kart numarası geçersiz") {
		t.Errorf("sağlayıcının mesajı iletilmedi: %v", err)
	}

	var typed *anadolupay.Error
	if errors.As(err, &typed) && typed.Context["errorCode"] != "5008" {
		t.Errorf("hata kodu bağlama yazılmadı: %v", typed.Context)
	}
}

// İmza eşleşmezse yanıt kabul edilmemeli: bu bir ödeme reddi değil,
// olası sahtecilik girişimidir.
func TestCreatePaymentImzaUyusmazligi(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		response := initializeSuccess()
		response["signature"] = "bozuk"

		return http.StatusOK, response
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi, alınan: %v", err)
	}
}

func TestCreatePaymentImzaEksik(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		response := initializeSuccess()
		delete(response, "signature")

		return http.StatusOK, response
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi, alınan: %v", err)
	}
}

func callbackPayload() map[string]any {
	return map[string]any{
		"status":           "success",
		"mdStatus":         "1",
		"paymentId":        "12345",
		"conversationId":   "ODM-TEST1",
		"conversationData": "veri",
		"signature":        signFields("veri", "ODM-TEST1", "1", "12345", "success"),
	}
}

func TestVerifyCallbackBasarili(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":         "success",
			"paymentId":      "12345",
			"currency":       "TRY",
			"basketId":       "ODM-TEST1",
			"conversationId": "ODM-TEST1",
			"paidPrice":      "199.90",
			"price":          "199.90",
			"signature":      signFields("12345", "TRY", "ODM-TEST1", "ODM-TEST1", "199.9", "199.9"),
		}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.Status != anadolupay.VerificationSuccess {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	if requests := captured.all(); len(requests) != 1 || requests[0].path != "/payment/3dsecure/auth" {
		t.Fatalf("provizyon isteği atılmadı: %+v", requests)
	}
}

// mdStatus 1 dışındaki değerler doğrulamanın geçmediğini gösterir;
// provizyon isteği hiç atılmamalı.
func TestVerifyCallbackMdStatusBasarisiz(t *testing.T) {
	for _, mdStatus := range []string{"0", "2", "3", "4", "7", ""} {
		gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
			return http.StatusOK, map[string]any{"status": "success"}
		})

		payload := callbackPayload()
		payload["mdStatus"] = mdStatus
		payload["signature"] = signFields("veri", "ODM-TEST1", mdStatus, "12345", "success")

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if err != nil {
			t.Fatalf("mdStatus %q: beklenmeyen hata: %v", mdStatus, err)
		}

		if response.Success {
			t.Errorf("mdStatus %q başarılı sayıldı", mdStatus)
		}

		if len(captured.all()) != 0 {
			t.Errorf("mdStatus %q için provizyon isteği atıldı", mdStatus)
		}
	}
}

func TestVerifyCallbackImzaUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{"status": "success"}
	})

	payload := callbackPayload()
	payload["signature"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi, alınan: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}
}

// Doğrulamanın geçmesi paranın çekildiği anlamına gelmez: provizyon
// ayrıca reddedilebilir.
func TestVerifyCallbackProvizyonReddi(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":       "failure",
			"errorMessage": "Yetersiz bakiye",
		}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("provizyon reddedildiğinde doğrulama başarılı sayılmamalı")
	}
}

func TestVerifyWebhook(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, nil
	})

	payload := map[string]any{
		"iyziEventType":         "PAYMENT_API",
		"paymentId":             "12345",
		"paymentConversationId": "ODM-TEST1",
		"status":                "SUCCESS",
	}

	signature := hmacHex(testSecretKey, testSecretKey+"PAYMENT_API"+"12345"+"ODM-TEST1"+"SUCCESS")

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: payload,
		Headers: map[string]any{"X-IYZ-SIGNATURE-V3": signature},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Errorf("webhook başarılı olmalıydı: %+v", response)
	}

	// Webhook doğrulaması ağ isteği gerektirmez.
	if len(captured.all()) != 0 {
		t.Error("webhook doğrulaması için istek atıldı")
	}
}

// HPP bildirimlerinde token alanı imzaya dâhildir ve ödeme numarası
// farklı alandan okunur.
func TestVerifyWebhookHPP(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, nil
	})

	payload := map[string]any{
		"iyziEventType":         "CHECKOUT_FORM_AUTH",
		"iyziPaymentId":         "999",
		"token":                 "tok",
		"paymentConversationId": "ODM-TEST1",
		"status":                "SUCCESS",
	}

	signature := hmacHex(testSecretKey,
		testSecretKey+"CHECKOUT_FORM_AUTH"+"999"+"tok"+"ODM-TEST1"+"SUCCESS")

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: payload,
		Headers: map[string]any{"x-iyz-signature-v3": signature},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Errorf("HPP webhook'u başarılı olmalıydı: %+v", response)
	}
}

func TestVerifyWebhookImzaBasligiEksik(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, nil
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"iyziEventType": "PAYMENT_API", "status": "SUCCESS"},
	})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi, alınan: %v", err)
	}
}

// Başlıklar http.Header olarak da geçirilebilmeli: çağıran taraf
// isteğin başlıklarını olduğu gibi vermek isteyecektir.
func TestVerifyWebhookCokDegerliBaslik(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, nil
	})

	payload := map[string]any{
		"iyziEventType":         "PAYMENT_API",
		"paymentId":             "12345",
		"paymentConversationId": "ODM-TEST1",
		"status":                "SUCCESS",
	}

	signature := hmacHex(testSecretKey, testSecretKey+"PAYMENT_API"+"12345"+"ODM-TEST1"+"SUCCESS")

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: payload,
		Headers: map[string]any{"X-Iyz-Signature-V3": []string{signature}},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Error("dizi değerli başlık okunamadı")
	}
}

func TestRefundVerilenTutarla(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":         "success",
			"paymentId":      "12345",
			"price":          "50.00",
			"currency":       "TRY",
			"conversationId": "12345",
			"signature":      signFields("12345", "50.0", "TRY", "12345"),
		}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "12345",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	// Tutar verildiğinde ek sorgu yapılmamalı.
	requests := captured.all()

	if len(requests) != 1 || requests[0].path != "/v2/payment/refund" {
		t.Fatalf("beklenmeyen istek dizisi: %+v", requests)
	}

	var sent map[string]any
	_ = json.Unmarshal([]byte(requests[0].body), &sent)

	if sent["price"] != "50.00" {
		t.Errorf("iade tutarı = %v, beklenen 50.00", sent["price"])
	}
}

// Tutar verilmezse iyzico'nun zorunlu tuttuğu tutar ödemeden okunur.
func TestRefundTutarsizOdemedenOkur(t *testing.T) {
	gateway, captured := stub(t, func(path, body string) (int, map[string]any) {
		if path == "/payment/detail" {
			return http.StatusOK, map[string]any{
				"status":    "success",
				"paidPrice": 199.9,
				"currency":  "TRY",
			}
		}

		return http.StatusOK, map[string]any{
			"status":         "success",
			"paymentId":      "12345",
			"price":          "199.90",
			"currency":       "TRY",
			"conversationId": "12345",
			"signature":      signFields("12345", "199.9", "TRY", "12345"),
		}
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "12345"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if len(requests) != 2 {
		t.Fatalf("iki istek beklendi (detay + iade): %d", len(requests))
	}

	var sent map[string]any
	_ = json.Unmarshal([]byte(requests[1].body), &sent)

	if sent["price"] != "199.90" {
		t.Errorf("okunan tutar iade isteğine yazılmadı: %v", sent["price"])
	}
}

func TestRefundTutarOkunamazsaHata(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{"status": "failure"}
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "12345"})
	if err == nil {
		t.Fatal("tutar okunamadığında hata beklendi")
	}

	if !strings.Contains(err.Error(), "Amount") {
		t.Errorf("hata mesajı çözümü göstermeli: %v", err)
	}
}

func TestRefundSaglayiciReddi(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":       "failure",
			"errorMessage": "İade tutarı ödemeden büyük",
		}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "12345",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("sağlayıcı reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success {
		t.Error("iade başarısız olmalıydı")
	}

	if response.ErrorMessage != "İade tutarı ödemeden büyük" {
		t.Errorf("hata mesajı = %q", response.ErrorMessage)
	}
}

func TestStatus(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":        "success",
			"paymentStatus": "SUCCESS",
			"paymentId":     "12345",
			"paidPrice":     199.9,
			"currency":      "TRY",
			"installment":   6,
			"createdDate":   "2026-08-22 10:00:00",
			"binNumber":     "552879",
		}
	})

	response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
		t.Errorf("tutar = %v, beklenen 19990 kuruş", response.Amount)
	}

	if response.Installment != 6 {
		t.Errorf("taksit = %d, beklenen 6", response.Installment)
	}

	if response.MaskedCardNumber != "552879******" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{"status": "failure", "errorCode": "1000"}
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found {
		t.Error("bulunamayan sipariş için Found false olmalı")
	}

	if response.Status != anadolupay.StatusUnknown {
		t.Errorf("durum = %q, beklenen %q", response.Status, anadolupay.StatusUnknown)
	}
}

func TestBinLookup(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status":          "success",
			"bankName":        "Akbank",
			"cardType":        "CREDIT_CARD",
			"cardAssociation": "MASTER CARD",
			"commercial":      1,
		}
	})

	response, err := gateway.BinLookup(context.Background(), "552879", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsCredit() {
		t.Fatalf("kredi kartı olarak tanınmalıydı: %+v", response)
	}

	if response.Brand != "mastercard" {
		t.Errorf("marka = %q, beklenen mastercard", response.Brand)
	}

	if response.Commercial == nil || !*response.Commercial {
		t.Errorf("ticari kart işaretlenmedi: %v", response.Commercial)
	}
}

func TestInstallmentOptions(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"status": "success",
			"installmentDetails": []any{
				map[string]any{
					"bankName": "Akbank",
					"installmentPrices": []any{
						map[string]any{
							"installmentNumber": 1,
							"totalPrice":        "199.90",
							"installmentPrice":  "199.90",
						},
						map[string]any{
							"installmentNumber": 3,
							"totalPrice":        "210.00",
							"installmentPrice":  "70.00",
						},
						// Geçersiz kayıtlar atlanmalı.
						map[string]any{"installmentNumber": 0},
						"bozuk",
					},
				},
			},
		}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"552879",
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(options) != 2 {
		t.Fatalf("iki seçenek beklendi, alınan %d: %+v", len(options), options)
	}

	if !options[0].IsSingle() {
		t.Error("ilk seçenek tek çekim olmalı")
	}

	if options[1].Count != 3 || options[1].MonthlyPrice == nil ||
		options[1].MonthlyPrice.MinorUnits() != 7000 {
		t.Errorf("üç taksit seçeneği yanlış: %+v", options[1])
	}

	if options[1].BankName != "Akbank" {
		t.Errorf("banka adı = %q", options[1].BankName)
	}
}

// Zaman aşımında sonuç belirsizdir: yeniden denemek çift çekim
// üretebilir, doğru davranış durum sorgusudur.
func TestZamanAsimi(t *testing.T) {
	// İstemci zaman aşımına uğradıktan sonra işleyici de dönmeli:
	// yalnızca istek context'ini beklemek, bağlantı kapanışının sunucuya
	// yansımadığı durumlarda server.Close() çağrısını süresiz bloke eder.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		BaseURL:    server.URL,
		APIKey:     testAPIKey,
		SecretKey:  testSecretKey,
		HTTPClient: server.Client(),
		Timeout:    50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.CreatePayment(context.Background(), payment())

	if !errors.Is(err, anadolupay.ErrGatewayUnreachable) || !errors.Is(err, anadolupay.ErrTransport) {
		t.Fatalf("taşıma hatası beklendi: %v", err)
	}

	var transport *anadolupay.TransportError
	if !errors.As(err, &transport) {
		t.Fatal("hata TransportError olarak okunamadı")
	}

	if !transport.OutcomeUncertain {
		t.Error("zaman aşımında sonuç belirsiz olmalı")
	}

	if transport.SafeToRetry {
		t.Error("zaman aşımında yeniden denemek güvenli sayılmamalı")
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusBadGateway, map[string]any{"error": "gateway"}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())

	if !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}

	var transport *anadolupay.TransportError
	if errors.As(err, &transport) && !transport.OutcomeUncertain {
		t.Error("5xx yanıtında sonuç belirsiz olmalı")
	}
}

func TestCozumlenemeyenGovde(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bu json degil"))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		BaseURL:    server.URL,
		APIKey:     testAPIKey,
		SecretKey:  testSecretKey,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}

func TestContextIptali(t *testing.T) {
	gateway, _ := stub(t, func(path, body string) (int, map[string]any) {
		return http.StatusOK, initializeSuccess()
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := gateway.CreatePayment(ctx, payment()); err == nil {
		t.Fatal("iptal edilmiş context'te hata beklendi")
	}
}

// İmza doğrulaması kapatıldığında yanıt imzasız kabul edilmeli; bu
// yalnızca imzayı taklit edemeyen test kurulumları için.
func TestImzaDogrulamasiKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":    "success",
			"paymentId": "12345",
		})
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		BaseURL:                    server.URL,
		APIKey:                     testAPIKey,
		SecretKey:                  testSecretKey,
		HTTPClient:                 server.Client(),
		DisableSignatureValidation: true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("imza doğrulaması kapalıyken hata: %v", err)
	}
}

func TestNormalizePrice(t *testing.T) {
	tests := map[string]string{
		"10.50": "10.5",
		"10.00": "10.0",
		"10.5":  "10.5",
		"10":    "10",
		"199.9": "199.9",
		"0.10":  "0.1",
	}

	for input, want := range tests {
		if got := normalizePrice(input); got != want {
			t.Errorf("normalizePrice(%q) = %q, beklenen %q", input, got, want)
		}
	}
}
