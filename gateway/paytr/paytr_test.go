package paytr

import (
	"context"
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
	"github.com/Voxyfy/anadolupay-go/internal/driver"
)

const (
	testMerchantID   = "123456"
	testMerchantKey  = "test-merchant-key"
	testMerchantSalt = "test-merchant-salt"
)

type capture struct {
	path   string
	fields url.Values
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

func stub(t *testing.T, handler func(path string, fields url.Values) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fields, _ := url.ParseQuery(string(raw))

		records.add(capture{path: r.URL.Path, fields: fields})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(r.URL.Path, fields))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:   testMerchantID,
		MerchantKey:  testMerchantKey,
		MerchantSalt: testMerchantSalt,
		BaseURL:      server.URL,
		HTTPClient:   server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func newGateway(t *testing.T) *Gateway {
	t.Helper()

	gateway, err := New(Config{
		MerchantID:   testMerchantID,
		MerchantKey:  testMerchantKey,
		MerchantSalt: testMerchantSalt,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer: map[string]any{
			"name":    "Test Kullanıcı",
			"email":   "test@example.com",
			"address": "Kadıköy",
			"phone":   "+905551112233",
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
	tests := []Config{
		{MerchantKey: "k", MerchantSalt: "s"},
		{MerchantID: "1", MerchantSalt: "s"},
		{MerchantID: "1", MerchantKey: "k"},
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

func TestNewVarsayilanAdresler(t *testing.T) {
	gateway := newGateway(t)

	if gateway.gateway3DURL != DefaultBaseURL+"/odeme" {
		t.Errorf("3D adresi = %q, beklenen %q", gateway.gateway3DURL, DefaultBaseURL+"/odeme")
	}
}

// 3D akışında sürücü ağa çıkmaz. Müşteri tarayıcısının PayTR'ye POST
// edeceği imzalı form döner.
func TestCreatePayment3D(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "success"}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("3D akışında sunucudan istek atılmamalı")
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	if response.PaymentID != "ODMTEST1" {
		t.Errorf("PaymentID = %q", response.PaymentID)
	}

	fields := response.FormFields

	expected := map[string]string{
		"merchant_id":       testMerchantID,
		"merchant_oid":      "ODMTEST1",
		"user_ip":           "10.0.0.1",
		"email":             "test@example.com",
		"payment_amount":    "199.90",
		"installment_count": "0",
		"currency":          "TL",
		"non_3d":            "0",
		"sync_mode":         "0",
		"payment_type":      "card",
		"card_number":       "4111111111111111",
		"expiry_month":      "12",
		"expiry_year":       "30",
		"cvv":               "123",
		"merchant_ok_url":   "https://magaza.example/basarili",
		"merchant_fail_url": "https://magaza.example/basarisiz",
		"client_lang":       "tr",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, fields[key], want)
		}
	}

	// İmza, PayTR'nin sabitlediği alan sırasıyla hesaplanır.
	var signed strings.Builder
	for _, field := range paymentTokenFields {
		signed.WriteString(fields[field])
	}

	signed.WriteString(testMerchantSalt)

	if fields["paytr_token"] != gateway.sign(signed.String()) {
		t.Error("paytr_token beklenen alan sırasıyla hesaplanmadı")
	}

	// Sepet base64 kodlu JSON olmalı.
	decoded, err := base64.StdEncoding.DecodeString(fields["user_basket"])
	if err != nil {
		t.Fatalf("sepet base64 değil: %v", err)
	}

	var basket []any
	if err := json.Unmarshal(decoded, &basket); err != nil {
		t.Fatalf("sepet JSON değil: %v", err)
	}

	if len(basket) != 1 {
		t.Errorf("varsayılan sepet tek satır olmalı: %v", basket)
	}
}

// İmza haritadan sırasız okunmadığı için aynı veri her çağrıda aynı
// imzayı üretmeli. Go'da harita gezinme sırası rastgeledir. Sıraya
// dayanan bir imza işlemleri rastgele reddettirirdi.
func TestPaymentTokenKararli(t *testing.T) {
	gateway := newGateway(t)

	first, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	for i := 0; i < 50; i++ {
		next, err := gateway.CreatePayment(context.Background(), payment())
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}

		if next.FormFields["paytr_token"] != first.FormFields["paytr_token"] {
			t.Fatal("aynı veri için imza değişkenlik gösteriyor")
		}
	}
}

func TestCreatePaymentTaksit(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Installment = 6

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["installment_count"] != "6" {
		t.Errorf("taksit = %q, beklenen 6", response.FormFields["installment_count"])
	}

	// Tek çekimde PayTR sıfır bekler.
	data.Installment = 1

	single, _ := gateway.CreatePayment(context.Background(), data)
	if single.FormFields["installment_count"] != "0" {
		t.Errorf("tek çekim = %q, beklenen 0", single.FormFields["installment_count"])
	}
}

func TestCreatePaymentBasariAdresiZorunlu(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.SuccessURL = ""

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("başarı adresi olmadan hata beklendi")
	}
}

// Hata adresi verilmezse başarı adresine düşülür. PayTR alanı boş
// bırakılmasına izin vermez.
func TestCreatePaymentHataAdresiBasariyaDuser(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.FailURL = ""

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["merchant_fail_url"] != data.SuccessURL {
		t.Errorf("hata adresi = %q, başarı adresine düşmeliydi", response.FormFields["merchant_fail_url"])
	}
}

func TestCreatePaymentKartsizReddedilir(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklendi")
	}
}

func TestCreatePaymentSepetMetadatadan(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Metadata = map[string]any{
		"basket": []any{
			[]any{"Ürün A", "99.95", 1},
			[]any{"Ürün B", "99.95", 1},
		},
	}

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	decoded, _ := base64.StdEncoding.DecodeString(response.FormFields["user_basket"])

	var basket []any
	_ = json.Unmarshal(decoded, &basket)

	if len(basket) != 2 {
		t.Errorf("metadata sepeti kullanılmadı: %v", basket)
	}
}

func TestCreatePaymentTestModu(t *testing.T) {
	gateway, err := New(Config{
		MerchantID:   testMerchantID,
		MerchantKey:  testMerchantKey,
		MerchantSalt: testMerchantSalt,
		TestMode:     true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["test_mode"] != "1" || response.FormFields["debug_on"] != "1" {
		t.Errorf("test modu işaretlenmedi: %+v", response.FormFields)
	}
}

// 3D'siz modelde istek sunucudan atılır ve sonuç eş zamanlı döner.
func TestCreatePaymentNonSecure(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "success"}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if len(requests) != 1 || requests[0].path != "/odeme" {
		t.Fatalf("beklenmeyen istek: %+v", requests)
	}

	if requests[0].fields.Get("non_3d") != "1" || requests[0].fields.Get("sync_mode") != "1" {
		t.Errorf("3D'siz işaretleri eksik: %v", requests[0].fields)
	}
}

func TestCreatePaymentNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{
			"status": "failed",
			"reason": "Kart limiti yetersiz",
			"err_no": "10",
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

	if response.ErrorMessage != "Kart limiti yetersiz" || response.ErrorCode != "10" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func callbackPayload(gateway *Gateway, status string) map[string]any {
	payload := map[string]any{
		"merchant_oid": "ODMTEST1",
		"status":       status,
		"total_amount": "19990",
	}

	payload["hash"] = gateway.sign("ODMTEST1" + testMerchantSalt + status + "19990")

	return payload
}

func TestVerifyBasarili(t *testing.T) {
	gateway := newGateway(t)

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(gateway, "success"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.Status != anadolupay.VerificationSuccess {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	if response.PaymentID != "ODMTEST1" {
		t.Errorf("PaymentID = %q", response.PaymentID)
	}
}

func TestVerifyBasarisiz(t *testing.T) {
	gateway := newGateway(t)

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(gateway, "failed"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("başarısız bildirim başarılı sayıldı")
	}
}

// İmza uyuşmazlığı ödeme reddi değil, olası sahtecilik girişimidir.
func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway := newGateway(t)

	payload := callbackPayload(gateway, "success")
	payload["hash"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

func TestVerifyImzaEksik(t *testing.T) {
	gateway := newGateway(t)

	payload := callbackPayload(gateway, "success")
	delete(payload, "hash")

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

// Bildirim alan adlarının harf düzeni belgelenenden farklı gelebiliyor.
func TestVerifyAlanAdlariHarfDuzeninden_Bagimsiz(t *testing.T) {
	gateway := newGateway(t)

	payload := map[string]any{
		"MERCHANT_OID": "ODMTEST1",
		"Status":       "success",
		"Total_Amount": "19990",
	}

	payload["HASH"] = gateway.sign("ODMTEST1" + testMerchantSalt + "success" + "19990")

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Error("harf düzeni farklı alanlar okunamadı")
	}
}

func TestVerifyImzaDogrulamasiKapatilabilir(t *testing.T) {
	gateway, err := New(Config{
		MerchantID:              testMerchantID,
		MerchantKey:             testMerchantKey,
		MerchantSalt:            testMerchantSalt,
		DisableHashVerification: true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"merchant_oid": "ODMTEST1", "status": "success"},
	})
	if err != nil {
		t.Fatalf("imza doğrulaması kapalıyken hata: %v", err)
	}

	if !response.Success {
		t.Error("doğrulama başarılı olmalıydı")
	}
}

func TestRefund(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "success", "merchant_oid": "ODMTEST1"}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.RefundID != "ODMTEST1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	requests := captured.all()

	if requests[0].path != "/odeme/iade" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	if requests[0].fields.Get("return_amount") != "50.00" {
		t.Errorf("iade tutarı = %q", requests[0].fields.Get("return_amount"))
	}

	expected := gateway.sign(testMerchantID + "ODMTEST1" + "50.00" + testMerchantSalt)
	if requests[0].fields.Get("paytr_token") != expected {
		t.Error("iade imzası beklenen sırayla hesaplanmadı")
	}
}

func TestRefundTutarsiz(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "success", "merchant_oid": "ODMTEST1"}
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("tutarsız iadede ErrPaymentFailed beklenirdi, gelen: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("tutarsız iadede bankaya istek atılmamalı")
	}
}

func TestRefundReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "failed", "err_msg": "İade süresi geçti"}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")
	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success || response.ErrorMessage != "İade süresi geçti" {
		t.Errorf("iade reddi eşlenmedi: %+v", response)
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{
			"status":         "success",
			"payment_status": "success",
			"total_amount":   "19990",
			"payment_date":   "2026-08-22 10:00:00",
		}
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	// PayTR sorgu yanıtlarında tutarları kuruş cinsinden bildirir.
	if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
		t.Errorf("tutar = %v, beklenen 19990 kuruş", response.Amount)
	}

	requests := captured.all()

	if requests[0].path != "/odeme/durum" {
		t.Errorf("istek yolu = %q", requests[0].path)
	}

	expected := gateway.sign(testMerchantID + "ODMTEST1" + testMerchantSalt)
	if requests[0].fields.Get("paytr_token") != expected {
		t.Error("durum sorgusu imzası beklenen sırayla hesaplanmadı")
	}
}

// İade edilmiş sipariş PayTR tarafında hâlâ "success" bildirir. İade
// yalnızca returned_amount alanından anlaşılır.
func TestStatusIadeEdilmis(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{
			"status":          "success",
			"payment_status":  "success",
			"total_amount":    "19990",
			"returned_amount": "19990",
		}
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.IsRefunded() {
		t.Errorf("durum iade edilmiş olmalıydı: %+v", response)
	}

	if response.RefundedAmount == nil || response.RefundedAmount.MinorUnits() != 19990 {
		t.Errorf("iade tutarı = %v", response.RefundedAmount)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"success":    anadolupay.StatusPaid,
		"failed":     anadolupay.StatusFailed,
		"waiting":    anadolupay.StatusPending,
		"bilinmeyen": anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
			return map[string]any{"status": "success", "payment_status": code}
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("payment_status %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "failed", "err_msg": "Sipariş bulunamadı"}
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

func TestBinLookup(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{
			"status":       "success",
			"bankName":     "Yapı Kredi",
			"brand":        "VISA",
			"cardType":     "CREDIT",
			"businessCard": "1",
		}
	})

	response, err := gateway.BinLookup(context.Background(), "411111", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found {
		t.Fatalf("BIN tanınmalıydı: %+v", response)
	}

	if response.BankName != "Yapı Kredi" || response.Brand != "visa" || response.Type != "credit" {
		t.Errorf("alanlar eşlenmedi: %+v", response)
	}

	if response.Commercial == nil || !*response.Commercial {
		t.Errorf("ticari kart işaretlenmedi: %v", response.Commercial)
	}

	// Bu uçta imza şeması farklı. BIN öne, üye işyeri numarası arkaya gelir.
	expected := gateway.sign("411111" + testMerchantID + testMerchantSalt)
	if captured.all()[0].fields.Get("paytr_token") != expected {
		t.Error("BIN sorgusu imzası beklenen sırayla hesaplanmadı")
	}
}

func TestBinLookupBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "failed"}
	})

	response, err := gateway.BinLookup(context.Background(), "000000", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found {
		t.Error("tanınmayan BIN için Found false olmalı")
	}
}

// PayTR tutar değil komisyon oranı döner. Toplam tutar oran uygulanarak
// bulunur.
func TestInstallmentOptions(t *testing.T) {
	gateway, captured := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{
			"status": "success",
			"oranlar": map[string]any{
				"1": 0,
				"3": 5.5,
				// Geçersiz kayıtlar atlanmalı.
				"0":     10,
				"bozuk": 1,
			},
		}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(10000, "TRY"),
		"",
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(options) != 2 {
		t.Fatalf("iki seçenek beklendi, alınan %d: %+v", len(options), options)
	}

	byCount := map[int]anadolupay.InstallmentOption{}
	for _, option := range options {
		byCount[option.Count] = option
	}

	single, ok := byCount[1]
	if !ok || single.TotalPrice == nil || single.TotalPrice.MinorUnits() != 10000 {
		t.Errorf("tek çekimde komisyon olmamalı: %+v", single)
	}

	three, ok := byCount[3]
	if !ok {
		t.Fatal("üç taksit seçeneği yok")
	}

	// 10000 kuruş * 1.055 = 10550
	if three.TotalPrice == nil || three.TotalPrice.MinorUnits() != 10550 {
		t.Errorf("toplam tutar = %v, beklenen 10550 kuruş", three.TotalPrice)
	}

	// 10550 / 3 = 3516.67 => 3517
	if three.MonthlyPrice == nil || three.MonthlyPrice.MinorUnits() != 3517 {
		t.Errorf("aylık tutar = %v, beklenen 3517 kuruş", three.MonthlyPrice)
	}

	if three.CommissionRate == nil || *three.CommissionRate != 5.5 {
		t.Errorf("komisyon oranı = %v, beklenen 5.5", three.CommissionRate)
	}

	if captured.all()[0].path != "/odeme/taksit-oranlari" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

func TestInstallmentOptionsOranYok(t *testing.T) {
	gateway, _ := stub(t, func(path string, fields url.Values) map[string]any {
		return map[string]any{"status": "success"}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(10000, "TRY"),
		"",
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(options) != 0 {
		t.Errorf("oran yoksa seçenek dönmemeli: %+v", options)
	}
}

// PayTR bildirimi yalnızca düz metin OK yanıtıyla kapatır. Başka bir
// gövde dönerse bildirimi saatlerce yeniden gönderir.
func TestWebhookAcknowledgement(t *testing.T) {
	gateway := newGateway(t)

	if got := gateway.WebhookAcknowledgement(true); got != "OK" {
		t.Errorf("işlenen bildirim yanıtı = %q, beklenen OK", got)
	}

	if got := gateway.WebhookAcknowledgement(false); got != "" {
		t.Errorf("işlenmeyen bildirim yanıtı = %q, boş olmalı", got)
	}

	if got := gateway.WebhookAcknowledgementContentType(); got != "text/plain" {
		t.Errorf("içerik tipi = %q", got)
	}
}

func TestParaBirimiCevrimi(t *testing.T) {
	tests := map[string]string{"TRY": "TL", "try": "TL", "USD": "USD", "EUR": "EUR"}

	for input, want := range tests {
		if got := payTRCurrency(input); got != want {
			t.Errorf("payTRCurrency(%q) = %q, beklenen %q", input, got, want)
		}
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:   testMerchantID,
		MerchantKey:  testMerchantKey,
		MerchantSalt: testMerchantSalt,
		BaseURL:      server.URL,
		HTTPClient:   server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}

func TestRandomHexUzunluk(t *testing.T) {
	for _, length := range []int{8, 15, 16, 32} {
		value, err := driver.RandomHex("paytr", length)
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}

		if len(value) != length {
			t.Errorf("RandomHex(%d) uzunluğu %d", length, len(value))
		}
	}
}
