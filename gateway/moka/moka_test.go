package moka

import (
	"context"
	"crypto/sha256"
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
	testDealerCode = "1234"
	testUsername   = "apiuser"
	testPassword   = "apipass"
)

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
		DealerCode: testDealerCode,
		Username:   testUsername,
		Password:   testPassword,
		BaseURL:    server.URL,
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
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/donus",
		Customer: map[string]any{
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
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

// request, dış zarftan istek gövdesini çıkarır.
func request(t *testing.T, item capture, wrapper string) map[string]any {
	t.Helper()

	inner, ok := item.body[wrapper].(map[string]any)
	if !ok {
		t.Fatalf("%s sarmalayıcısı yok: %v", wrapper, item.body)
	}

	return inner
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		DealerCode: testDealerCode,
		Username:   testUsername,
		Password:   testPassword,
		BaseURL:    "https://moka.example",
	}

	for _, field := range []string{"DealerCode", "Username", "Password", "BaseURL"} {
		config := full

		switch field {
		case "DealerCode":
			config.DealerCode = ""
		case "Username":
			config.Username = ""
		case "Password":
			config.Password = ""
		case "BaseURL":
			config.BaseURL = ""
		}

		if _, err := New(config); err == nil {
			t.Errorf("%s eksikken yapılandırma kabul edildi", field)
		}
	}
}

// CheckKey formülü: sha256hex(DealerCode + "MK" + Username + "PD" + Password)
func TestCheckKey(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"Data": map[string]any{"Url": "https://moka.example/3d", "CodeForHash": "ABC"}}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	auth, ok := captured.all()[0].body["PaymentDealerAuthentication"].(map[string]any)
	if !ok {
		t.Fatalf("kimlik bloğu yok: %v", captured.all()[0].body)
	}

	sum := sha256.Sum256([]byte(testDealerCode + "MK" + testUsername + "PD" + testPassword))
	expected := hex.EncodeToString(sum[:])

	if auth["CheckKey"] != expected {
		t.Errorf("CheckKey = %v, beklenen %v", auth["CheckKey"], expected)
	}

	if auth["DealerCode"] != testDealerCode || auth["Username"] != testUsername {
		t.Errorf("kimlik alanları eksik: %v", auth)
	}
}

func TestCreatePayment3D(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"Data": map[string]any{
				"Url":         "https://moka.example/3d/xyz",
				"CodeForHash": "CODE123",
			},
		}
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı olmalıydı: %+v", response)
	}

	// Moka form değil yönlendirme adresi döner.
	if response.RedirectURL != "https://moka.example/3d/xyz" {
		t.Errorf("yönlendirme adresi = %q", response.RedirectURL)
	}

	if response.RequiresForm() {
		t.Error("Moka 3D akışında form beklenmez")
	}

	// CodeForHash saklanabilmesi için yanıtta durmalı.
	if anadolupay.MapString(response.Raw, "code_for_hash") != "CODE123" {
		t.Errorf("code_for_hash yanıtta yok: %v", response.Raw)
	}

	item := captured.all()[0]

	if item.path != "/PaymentDealer/DoDirectPaymentThreeD" {
		t.Errorf("istek yolu = %q", item.path)
	}

	inner := request(t, item, defaultWrapper)

	// Tutar ondalık sayı, para birimi Moka kısaltması.
	if inner["Amount"] != float64(199.9) {
		t.Errorf("tutar = %v, beklenen 199.9", inner["Amount"])
	}

	if inner["Currency"] != "TL" {
		t.Errorf("para birimi = %v, beklenen TL", inner["Currency"])
	}

	if inner["OtherTrxCode"] != "ODMTEST1" {
		t.Errorf("sipariş numarası = %v", inner["OtherTrxCode"])
	}

	if inner["ExpYear"] != "2030" {
		t.Errorf("son kullanma yılı = %v, dört haneli olmalı", inner["ExpYear"])
	}

	if inner["RedirectUrl"] != "https://magaza.example/donus" {
		t.Errorf("dönüş adresi = %v", inner["RedirectUrl"])
	}

	if inner["ClientIP"] != "10.0.0.1" {
		t.Errorf("müşteri IP = %v", inner["ClientIP"])
	}

	buyer, ok := inner["BuyerInformation"].(map[string]any)
	if !ok {
		t.Fatalf("alıcı bilgisi yok: %v", inner)
	}

	if buyer["BuyerFullName"] != "Test Kullanıcı" || buyer["BuyerEmail"] != "test@example.com" {
		t.Errorf("alıcı bilgisi eksik: %v", buyer)
	}

	// Boş alanlar hiç gönderilmemeli.
	if _, ok := buyer["BuyerAddress"]; ok {
		t.Errorf("boş alıcı alanı gönderildi: %v", buyer)
	}
}

func TestCreatePaymentTaksitVeOnProvizyon(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"Data": map[string]any{"Url": "https://moka.example/3d", "CodeForHash": "C"}}
	})

	data := payment()
	data.Installment = 6

	if _, err := gateway.PreAuthorize(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	inner := request(t, captured.all()[0], defaultWrapper)

	if inner["InstallmentNumber"] != float64(6) {
		t.Errorf("taksit = %v, beklenen 6", inner["InstallmentNumber"])
	}

	if inner["IsPreAuth"] != "1" {
		t.Errorf("ön provizyon işareti = %v, beklenen 1", inner["IsPreAuth"])
	}
}

func TestCreatePaymentBaglantiAlinamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"Data": map[string]any{"CodeForHash": "C"}}
	})

	if _, err := gateway.CreatePayment(context.Background(), payment()); err == nil {
		t.Fatal("bağlantı adresi yoksa hata beklendi")
	}
}

// Moka isteği hiç işleyemediyse hata dış zarfta gelir; bu bir banka
// reddi değil.
func TestDisZarfHatasi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode":    "PaymentDealer.CheckPaymentDealerAuthentication.InvalidAccount",
			"ResultMessage": "Geçersiz hesap",
			"Data":          nil,
		}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("dış zarf hatasında hata beklendi")
	}

	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Errorf("hata sınıfı ErrPaymentFailed olmalı: %v", err)
	}

	if !strings.Contains(err.Error(), "Geçersiz hesap") {
		t.Errorf("sağlayıcı mesajı iletilmedi: %v", err)
	}
}

func TestCreatePaymentNonSecure(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data": map[string]any{
				"IsSuccessful":      true,
				"VirtualPosOrderId": "VPO1",
			},
		}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "VPO1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	if captured.all()[0].path != "/PaymentDealer/DoDirectPayment" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

// Banka onayı IsSuccessful alanından okunur; ResultCode "Success" olsa
// bile işlem reddedilmiş olabilir.
func TestCreatePaymentNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data": map[string]any{
				"IsSuccessful":  false,
				"ResultCode":    "051",
				"ResultMessage": "Yetersiz bakiye",
			},
		}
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

	if response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "051" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func hashOf(code, result string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(code) + result))

	return hex.EncodeToString(sum[:])
}

// Ödeme sonucu yalnızca hash'ten okunabilir: T başarılı, F başarısız.
func TestVerifyBasarili(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"hashValue":    hashOf("CODE123", "T"),
			"trxCode":      "TRX1",
			"OtherTrxCode": "ODMTEST1",
		},
		Order: map[string]any{"code_for_hash": "CODE123"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.Status != anadolupay.VerificationSuccess {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	// trxCode iptal ve iade işlemlerinde kullanılacak numaradır.
	if response.PaymentID != "TRX1" {
		t.Errorf("PaymentID = %q, beklenen TRX1", response.PaymentID)
	}

	// Moka provizyonu kendisi tamamlar; ek istek atılmamalı.
	if len(captured.all()) != 0 {
		t.Error("doğrulama için ağ isteği atıldı")
	}
}

func TestVerifyBasarisiz(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"hashValue": hashOf("CODE123", "F")},
		Order:   map[string]any{"code_for_hash": "CODE123"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("F hash'i başarılı sayıldı")
	}

	if response.Status != anadolupay.VerificationFailed {
		t.Errorf("durum = %q", response.Status)
	}
}

// Hash iki geçerli değerden birine uymuyorsa yük değiştirilmiştir.
func TestVerifyHashUyusmazligi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"hashValue": "bozuk"},
		Order:   map[string]any{"code_for_hash": "CODE123"},
	})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

// CodeForHash olmadan sonuç okunamaz; sessizce başarısız saymak yerine
// eksik olduğunu söylemek gerekir.
func TestVerifyCodeForHashZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"hashValue": "herhangi"},
	})

	if err == nil {
		t.Fatal("code_for_hash olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "code_for_hash") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}
}

// Büyük/küçük harf farkı hash'i bozmamalı: doküman kodun büyük harfli
// olmasını şart koşuyor ve sürücü bunu kendisi uyguluyor.
func TestVerifyKodBuyukHarfeCevrilir(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"hashValue": hashOf("code123", "T")},
		Order:   map[string]any{"code_for_hash": "code123"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Error("küçük harfli kod doğrulanamadı")
	}
}

func TestRefund(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data":       map[string]any{"IsSuccessful": true, "RefundRequestId": "RR1"},
		}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.RefundID != "RR1" {
		t.Fatalf("iade talebi oluşmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/PaymentDealer/DoCreateRefundRequest" {
		t.Errorf("istek yolu = %q", item.path)
	}

	inner := request(t, item, defaultWrapper)

	if inner["Amount"] != float64(50) {
		t.Errorf("iade tutarı = %v, beklenen 50", inner["Amount"])
	}

	if inner["OtherTrxCode"] != "ODMTEST1" {
		t.Errorf("referans = %v", inner["OtherTrxCode"])
	}
}

// Moka'nın kendi işlem kodu verilirse referans o alandan gönderilir.
func TestRefundVirtualPosOrderId(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"ResultCode": resultSuccess, "Data": map[string]any{"IsSuccessful": true}}
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Metadata:  map[string]any{"virtual_pos_order_id": "VPO9"},
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	inner := request(t, captured.all()[0], defaultWrapper)

	if inner["VirtualPosOrderId"] != "VPO9" || inner["OtherTrxCode"] != "" {
		t.Errorf("referans yanlış kuruldu: %v", inner)
	}
}

func TestCancel(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data":       map[string]any{"IsSuccessful": true, "VirtualPosOrderId": "VPO1"},
		}
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/PaymentDealer/DoVoid" {
		t.Errorf("istek yolu = %q", item.path)
	}

	inner := request(t, item, defaultWrapper)

	if inner["VoidRefundReason"] != float64(reasonExternal) {
		t.Errorf("iptal sebebi = %v, beklenen %d", inner["VoidRefundReason"], reasonExternal)
	}

	if inner["ClientIP"] != "127.0.0.1" {
		t.Errorf("IP verilmediğinde yedek kullanılmalı: %v", inner["ClientIP"])
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data":       map[string]any{"IsSuccessful": true, "VirtualPosOrderId": "VPO1"},
		}
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("provizyon kapama başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if item.path != "/PaymentDealer/DoCapture" {
		t.Errorf("istek yolu = %q", item.path)
	}

	if request(t, item, defaultWrapper)["Amount"] != float64(150) {
		t.Errorf("kapama tutarı yanlış: %v", request(t, item, defaultWrapper)["Amount"])
	}
}

func TestStatus(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data": map[string]any{
				"PaymentDetail": map[string]any{
					"PaymentStatus":      "2",
					"TrxStatus":          "1",
					"OtherTrxCode":       "ODMTEST1",
					"DealerPaymentId":    "DP1",
					"Amount":             "199.90",
					"RefAmount":          "0",
					"CurrencyCode":       "TL",
					"InstallmentNumber":  "6",
					"PaymentDate":        "2026-08-22 13:45:30",
					"CardNumberFirstSix": "411111",
					"CardNumberLastFour": "1111",
				},
			},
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

	if response.Amount.Currency() != "TRY" {
		t.Errorf("para birimi = %q, TL ISO koduna çevrilmeliydi", response.Amount.Currency())
	}

	if response.Installment != 6 {
		t.Errorf("taksit = %d", response.Installment)
	}

	if response.MaskedCardNumber != "411111******1111" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}
}

// TrxStatus başarısızlık bildiriyorsa işlem tipi ne olursa olsun
// başarısızdır; iki alan ayrı okunursa başarısız bir ödeme "ödendi"
// görünür.
func TestStatusTrxStatusOnceliklidir(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data": map[string]any{
				"PaymentDetail": map[string]any{
					"PaymentStatus": "2",
					"TrxStatus":     "2",
				},
			},
		}
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Status != anadolupay.StatusFailed {
		t.Errorf("durum = %q, beklenen %q", response.Status, anadolupay.StatusFailed)
	}

	if response.IsPaid() {
		t.Error("başarısız işlem ödenmiş sayıldı")
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"0": anadolupay.StatusPending,
		"1": anadolupay.StatusPreAuthorized,
		"2": anadolupay.StatusPaid,
		"3": anadolupay.StatusCancelled,
		"4": anadolupay.StatusRefunded,
		"9": anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
			return map[string]any{
				"ResultCode": resultSuccess,
				"Data": map[string]any{
					"PaymentDetail": map[string]any{"PaymentStatus": code, "TrxStatus": "1"},
				},
			}
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("PaymentStatus %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"ResultCode": resultSuccess, "Data": map[string]any{"PaymentDetail": map[string]any{}}}
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

// BIN sorgusu farklı bir sarmalayıcı bekler; yanlış sarmalayıcıya
// InvalidRequest döner.
func TestBinLookupSarmalayici(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data": map[string]any{
				"BankName":        "Yapı Kredi",
				"CardType":        "VISA",
				"CreditType":      "CreditCard",
				"ProductCategory": "Ticari",
			},
		}
	})

	response, err := gateway.BinLookup(context.Background(), "41111111", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || response.BankName != "Yapı Kredi" {
		t.Fatalf("BIN tanınmalıydı: %+v", response)
	}

	if !response.IsCredit() {
		t.Errorf("kart tipi = %q, beklenen credit", response.Type)
	}

	if response.Commercial == nil || !*response.Commercial {
		t.Errorf("ticari kart işaretlenmedi: %v", response.Commercial)
	}

	item := captured.all()[0]

	if _, ok := item.body[binWrapper]; !ok {
		t.Errorf("BIN sorgusu %s sarmalayıcısını kullanmalı: %v", binWrapper, item.body)
	}

	if request(t, item, binWrapper)["BinNumber"] != "41111111" {
		t.Errorf("BIN gönderilmedi: %v", item.body)
	}
}

func TestBinLookupBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{"ResultCode": resultSuccess, "Data": map[string]any{}}
	})

	response, err := gateway.BinLookup(context.Background(), "00000000", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found {
		t.Error("tanınmayan BIN için Found false olmalı")
	}
}

func TestOrderHistory(t *testing.T) {
	gateway, captured := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ResultCode": resultSuccess,
			"Data":       map[string]any{"PaymentDetail": map[string]any{"TrxStatus": "1"}},
		}
	})

	history, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["PaymentDetail"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	if captured.all()[0].path != "/PaymentDealer/GetDealerPaymentTrxDetailList" {
		t.Errorf("istek yolu = %q", captured.all()[0].path)
	}
}

func TestWebhookAcknowledgement(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{}
	})

	if got := gateway.WebhookAcknowledgement(true); got != "OK" {
		t.Errorf("işlenen bildirim yanıtı = %q, beklenen OK", got)
	}

	if got := gateway.WebhookAcknowledgementContentType(); got != "text/plain" {
		t.Errorf("içerik tipi = %q", got)
	}
}

func TestParaBirimiCevrimi(t *testing.T) {
	if got := mokaCurrency("TRY"); got != "TL" {
		t.Errorf("mokaCurrency(TRY) = %q, beklenen TL", got)
	}

	if got := mokaCurrency("usd"); got != "USD" {
		t.Errorf("mokaCurrency(usd) = %q, beklenen USD", got)
	}

	if got := isoCurrency("TL"); got != "TRY" {
		t.Errorf("isoCurrency(TL) = %q, beklenen TRY", got)
	}

	if got := isoCurrency(""); got != "TRY" {
		t.Errorf("isoCurrency boş = %q, beklenen TRY", got)
	}
}

// Tutar kayan noktaya çevrilmeden, ondalık gösterimiyle gönderilmeli.
func TestTutarKodlamasi(t *testing.T) {
	tests := map[int64]string{
		19990:   "199.9",
		10000:   "100",
		2750:    "27.5",
		1:       "0.01",
		1999000: "19990",
	}

	for minor, want := range tests {
		if got := string(amountValue(anadolupay.FromMinorUnits(minor, "TRY"))); got != want {
			t.Errorf("%d kuruş => %q, beklenen %q", minor, got, want)
		}
	}
}
