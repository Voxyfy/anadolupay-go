package tami

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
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
	testMerchant  = "77006950"
	testTerminal  = "84006953"
	testSecretKey = "test-secret-key"
	testKeyID     = "test-kid"
)

// testJWKKey, base64url kodlu JWK "k" değeri ("tami-test-key").
var testJWKKey = base64.RawURLEncoding.EncodeToString([]byte("tami-test-key"))

type capture struct {
	path   string
	body   map[string]any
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

func stub(t *testing.T, handler func(path string, body map[string]any) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{path: r.URL.Path, body: body, header: r.Header.Clone()})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(r.URL.Path, body))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantNumber: testMerchant,
		TerminalNumber: testTerminal,
		SecretKey:      testSecretKey,
		JWKKeyID:       testKeyID,
		JWKKey:         testJWKKey,
		BaseURL:        server.URL,
		HTTPClient:     server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/donus",
		Customer: map[string]any{
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
			"phone": "+905551112233",
		},
		IP: "10.0.0.1",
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
		MerchantNumber: testMerchant,
		TerminalNumber: testTerminal,
		SecretKey:      testSecretKey,
		JWKKeyID:       testKeyID,
		JWKKey:         testJWKKey,
		BaseURL:        "https://tami.example",
	}

	for _, field := range []string{"MerchantNumber", "TerminalNumber", "SecretKey", "JWKKeyID", "JWKKey", "BaseURL"} {
		config := full

		switch field {
		case "MerchantNumber":
			config.MerchantNumber = ""
		case "TerminalNumber":
			config.TerminalNumber = ""
		case "SecretKey":
			config.SecretKey = ""
		case "JWKKeyID":
			config.JWKKeyID = ""
		case "JWKKey":
			config.JWKKey = ""
		case "BaseURL":
			config.BaseURL = ""
		}

		if _, err := New(config); err == nil {
			t.Errorf("%s eksikken yapılandırma kabul edildi", field)
		}
	}
}

// PG-Auth-Token = "merchantNumber:terminalNumber:base64(sha256(m+t+secret))"
func TestAuthToken(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "threeDSHtmlContent": base64.StdEncoding.EncodeToString([]byte("<html/>"))}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	token := captured.all()[0].header.Get("PG-Auth-Token")

	sum := sha256.Sum256([]byte(testMerchant + testTerminal + testSecretKey))
	expected := testMerchant + ":" + testTerminal + ":" + base64.StdEncoding.EncodeToString(sum[:])

	if token != expected {
		t.Errorf("PG-Auth-Token = %q, beklenen %q", token, expected)
	}

	if !strings.HasPrefix(captured.all()[0].header.Get("CorrelationId"), "Correlation") {
		t.Errorf("CorrelationId başlığı eksik: %q", captured.all()[0].header.Get("CorrelationId"))
	}
}

// securityHash geçerli bir HS512 JWT olmalı ve imzası JWK anahtarıyla
// doğrulanabilmeli.
func TestSecurityHashGecerliJWT(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "threeDSHtmlContent": base64.StdEncoding.EncodeToString([]byte("<html/>"))}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	token, ok := captured.all()[0].body["securityHash"].(string)
	if !ok {
		t.Fatalf("securityHash gövdede yok: %v", captured.all()[0].body)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("securityHash üç bölümlü JWT olmalı: %q", token)
	}

	// Başlık doğru algoritma ve anahtar kimliğini taşımalı.
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("başlık çözümlenemedi: %v", err)
	}

	var header map[string]any
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		t.Fatalf("başlık JSON değil: %v", err)
	}

	if header["alg"] != "HS512" || header["typ"] != "JWT" || header["kid"] != testKeyID {
		t.Errorf("JWT başlığı yanlış: %v", header)
	}

	// İmza JWK anahtarıyla doğrulanabilmeli.
	key, _ := base64.RawURLEncoding.DecodeString(testJWKKey)
	mac := hmac.New(sha512.New, key)
	mac.Write([]byte(parts[0] + "." + parts[1]))

	if parts[2] != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) {
		t.Error("JWT imzası JWK anahtarıyla doğrulanamadı")
	}

	// Yük, securityHash hariç gövdenin kendisi olmalı.
	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("yük çözümlenemedi: %v", err)
	}

	var signed map[string]any
	if err := json.Unmarshal(payloadJSON, &signed); err != nil {
		t.Fatalf("yük JSON değil: %v", err)
	}

	if _, ok := signed["securityHash"]; ok {
		t.Error("imzalanan yük securityHash alanını taşımamalı")
	}

	if signed["orderId"] != "ODMTEST1" {
		t.Errorf("imzalanan yük gövdeyle uyuşmuyor: %v", signed)
	}
}

// Dolgulu (padding'li) bir JWK anahtarı da kabul edilmeli. Panelden öyle
// kopyalanabiliyor.
func TestJWKAnahtariDolguluKabulEdilir(t *testing.T) {
	padded := base64.URLEncoding.EncodeToString([]byte("dort"))

	if !strings.HasSuffix(padded, "=") {
		t.Skipf("test verisi dolgu üretmedi: %q", padded)
	}

	key, err := decodeJWKKey(padded)
	if err != nil {
		t.Fatalf("dolgulu anahtar reddedildi: %v", err)
	}

	if string(key) != "dort" {
		t.Errorf("anahtar = %q, beklenen dort", key)
	}
}

func TestCreatePayment3D(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"success":            true,
			"orderId":            "ODMTEST1",
			"threeDSHtmlContent": base64.StdEncoding.EncodeToString([]byte("<html>3ds</html>")),
		}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı olmalıydı: %+v", response)
	}

	// Tami hazır HTML sayfası döner. base64 çözülmüş olmalı.
	if response.HTMLContent != "<html>3ds</html>" {
		t.Errorf("HTMLContent = %q", response.HTMLContent)
	}

	item := captured.all()[0]

	if item.path != "/payment/auth" {
		t.Errorf("istek yolu = %q", item.path)
	}

	if item.body["amount"] != "199.90" {
		t.Errorf("tutar = %v, beklenen \"199.90\"", item.body["amount"])
	}

	if item.body["currency"] != "TRY" {
		t.Errorf("para birimi = %v", item.body["currency"])
	}

	// Tek çekimde Tami 1 bekler (0 değil).
	if item.body["installmentCount"] != float64(1) {
		t.Errorf("taksit = %v, beklenen 1", item.body["installmentCount"])
	}

	if item.body["callbackUrl"] != "https://magaza.example/donus" {
		t.Errorf("dönüş adresi = %v", item.body["callbackUrl"])
	}

	card, ok := item.body["card"].(map[string]any)
	if !ok {
		t.Fatalf("kart bloğu yok: %v", item.body)
	}

	// Tami ay ve yılı sayı olarak bekler.
	if card["expireMonth"] != float64(12) || card["expireYear"] != float64(2030) {
		t.Errorf("son kullanma alanları sayı olmalı: %v", card)
	}

	buyer, ok := item.body["buyer"].(map[string]any)
	if !ok {
		t.Fatalf("alıcı bloğu yok: %v", item.body)
	}

	// Ad tek alanda geldiğinde ilk boşluktan bölünür.
	if buyer["name"] != "Test" || buyer["surName"] != "Kullanıcı" {
		t.Errorf("ad ayrıştırma yanlış: %v", buyer)
	}

	if buyer["ipAddress"] != "10.0.0.1" {
		t.Errorf("IP = %v", buyer["ipAddress"])
	}
}

// Soyad yoksa Tami alanı boş bırakmaya izin vermediği için "-"
// gönderilir.
func TestAliciSoyadYedegi(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "threeDSHtmlContent": base64.StdEncoding.EncodeToString([]byte("x"))}
	})

	data := payment()
	data.Customer = map[string]any{"name": "Ahmet"}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	buyer := captured.all()[0].body["buyer"].(map[string]any)

	if buyer["name"] != "Ahmet" || buyer["surName"] != "-" {
		t.Errorf("soyad yedeği uygulanmadı: %v", buyer)
	}
}

// Ayrı verilen ad ve soyad, tek alandan bölmeye tercih edilir.
func TestAliciAyriAdSoyad(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "threeDSHtmlContent": base64.StdEncoding.EncodeToString([]byte("x"))}
	})

	data := payment()
	data.Customer = map[string]any{
		"name":       "Yanlış Ayrışacak İsim",
		"first_name": "Ayşe",
		"last_name":  "Yılmaz",
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	buyer := captured.all()[0].body["buyer"].(map[string]any)

	if buyer["name"] != "Ayşe" || buyer["surName"] != "Yılmaz" {
		t.Errorf("ayrı alanlar öncelenmedi: %v", buyer)
	}
}

func TestCreatePaymentBasarisiz(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"success":      false,
			"errorCode":    "1001",
			"errorMessage": "Kart bilgileri geçersiz",
		}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("sağlayıcı reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success {
		t.Error("başarısız olmalıydı")
	}

	if response.ErrorMessage != "Kart bilgileri geçersiz" || response.ErrorCode != "1001" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func TestCreatePaymentHTMLYok(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err == nil {
		t.Fatal("HTML içerik dönmediğinde hata beklendi")
	}
}

func TestCreatePaymentNonSecure(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "bankReferenceNumber": "BRN1"}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "BRN1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	// 3D'siz akışta dönüş adresi gönderilmez.
	if _, ok := captured.all()[0].body["callbackUrl"]; ok {
		t.Error("3D'siz istekte callbackUrl gönderildi")
	}
}

func callbackPayload(success string) map[string]any {
	payload := map[string]any{
		"cardOrg":          "VISA",
		"cardBrand":        "BONUS",
		"cardType":         "CREDIT",
		"maskedNumber":     "411111****1111",
		"installmentCount": "1",
		"currency":         "TRY",
		"originalAmount":   "199.90",
		"orderId":          "ODMTEST1",
		"systemTime":       "20260822134530",
		"success":          success,
	}

	fields := []string{
		"VISA", "BONUS", "CREDIT", "411111****1111", "1",
		"TRY", "199.90", "ODMTEST1", "20260822134530", success,
	}

	payload["hashedData"] = callbackHash(testSecretKey, fields)

	return payload
}

// Doğrulamanın geçmesi paranın çekildiği anlamına gelmez. Provizyon ayrı
// bir istekle tamamlanır.
func TestVerifyBasarili(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "bankReferenceNumber": "BRN9"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload("true"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "BRN9" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if len(requests) != 1 || requests[0].path != "/payment/complete-3ds" {
		t.Fatalf("provizyon isteği atılmadı: %+v", requests)
	}

	// Provizyon isteği yalnızca sipariş numarasını taşır.
	if requests[0].body["orderId"] != "ODMTEST1" {
		t.Errorf("provizyon isteği = %v", requests[0].body)
	}
}

// 3D doğrulaması geçse bile provizyon reddedilebilir.
func TestVerifyProvizyonReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": false, "errorMessage": "Yetersiz bakiye"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload("true"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("provizyon reddedildiğinde doğrulama başarılı sayılmamalı")
	}
}

// 3D başarısızsa provizyon isteği hiç atılmamalı.
func TestVerify3DBasarisiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload("false"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("başarısız 3D dönüşü başarılı sayıldı")
	}

	if len(captured.all()) != 0 {
		t.Error("başarısız dönüşte provizyon isteği atıldı")
	}
}

func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true}
	})

	payload := callbackPayload("true")
	payload["hashedData"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}
}

// İmza formülü Tami tarafından belgelenmediği için doğrulama
// kapatılabilir olmalı.
func TestVerifyImzaDogrulamasiKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "bankReferenceNumber": "BRN1"})
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantNumber:          testMerchant,
		TerminalNumber:          testTerminal,
		SecretKey:               testSecretKey,
		JWKKeyID:                testKeyID,
		JWKKey:                  testJWKKey,
		BaseURL:                 server.URL,
		HTTPClient:              server.Client(),
		DisableHashVerification: true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"success": "true", "orderId": "ODMTEST1"},
	})
	if err != nil {
		t.Fatalf("imza doğrulaması kapalıyken hata: %v", err)
	}

	if !response.Success {
		t.Error("doğrulama başarılı olmalıydı")
	}
}

// mdStatus 1 de başarı sayılır.
func TestVerifyMdStatus(t *testing.T) {
	if !is3DSuccess(map[string]any{"mdStatus": "1"}) {
		t.Error("mdStatus 1 başarı sayılmalı")
	}

	if is3DSuccess(map[string]any{"mdStatus": "0"}) {
		t.Error("mdStatus 0 başarı sayılmamalı")
	}
}

// İade ve iptal Tami dokümanında aynı uca gidiyor.
func TestRefundVeCancelAyniUc(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "bankReferenceNumber": "REV1"}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Reason:    "müşteri talebi",
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	cancel, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || !cancel.Success {
		t.Fatalf("ikisi de başarılı olmalıydı: %+v %+v", refund, cancel)
	}

	requests := captured.all()

	for _, item := range requests {
		if item.path != "/payment/reverse" {
			t.Errorf("istek yolu = %q, beklenen /payment/reverse", item.path)
		}
	}

	if requests[0].body["amount"] != "50.00" {
		t.Errorf("iade tutarı = %v", requests[0].body["amount"])
	}

	if requests[0].body["reason"] != "müşteri talebi" {
		t.Errorf("iade sebebi = %v", requests[0].body["reason"])
	}

	// Tutarsız iptalde tutar alanı gönderilmez.
	if _, ok := requests[1].body["amount"]; ok {
		t.Error("tutarsız iptalde amount gönderildi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": true, "bankReferenceNumber": "CAP1"}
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

	if captured.all()[0].path != "/payment/post-auth" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"success":          true,
			"orderStatus":      "AUTH",
			"paymentStatus":    "SUCCESS",
			"correlationId":    "COR1",
			"amount":           "199.90",
			"currency":         "TRY",
			"installmentCount": 6,
			"orderDate":        "2026-08-22T13:45:30",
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
		t.Errorf("tutar = %v", response.Amount)
	}

	if response.Installment != 6 {
		t.Errorf("taksit = %d", response.Installment)
	}

	if response.PaymentID != "COR1" {
		t.Errorf("PaymentID = %q", response.PaymentID)
	}

	item := captured.all()[0]

	if item.path != "/payment/query" {
		t.Errorf("istek yolu = %q", item.path)
	}

	if item.body["isTransactionDetail"] != true {
		t.Errorf("işlem detayı istenmedi: %v", item.body)
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"success": false, "errorMessage": "Sipariş bulunamadı"}
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

// Ödeme durumu başarısızlık bildiriyorsa sipariş durumu ne olursa olsun
// işlem başarısızdır.
func TestStatusDurumEslemesi(t *testing.T) {
	tests := []struct {
		orderStatus   string
		paymentStatus string
		want          anadolupay.OrderStatus
	}{
		{"AUTH", "SUCCESS", anadolupay.StatusPaid},
		{"POST_AUTH", "SUCCESS", anadolupay.StatusPaid},
		{"PRE_AUTH", "SUCCESS", anadolupay.StatusPreAuthorized},
		{"REVERSE", "SUCCESS", anadolupay.StatusCancelled},
		{"REFUND", "SUCCESS", anadolupay.StatusRefunded},
		{"PARTIAL_REFUND", "SUCCESS", anadolupay.StatusRefunded},
		{"BILINMEYEN", "SUCCESS", anadolupay.StatusUnknown},
		// Ödeme durumu başarısızsa sipariş durumu geçersiz kalır.
		{"AUTH", "FAIL", anadolupay.StatusFailed},
		{"AUTH", "TIME_OUT", anadolupay.StatusFailed},
	}

	for _, test := range tests {
		if got := mapOrderStatus(test.orderStatus, test.paymentStatus); got != test.want {
			t.Errorf("mapOrderStatus(%q, %q) = %q, beklenen %q",
				test.orderStatus, test.paymentStatus, got, test.want)
		}
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantNumber: testMerchant,
		TerminalNumber: testTerminal,
		SecretKey:      testSecretKey,
		JWKKeyID:       testKeyID,
		JWKKey:         testJWKKey,
		BaseURL:        server.URL,
		HTTPClient:     server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
