package payfor

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

const (
	testMerchantID = "085300000009704"
	testUsername   = "QNB_API_KULLANICI"
	testPassword   = "UcBrLRi"
	testSecretKey  = "10,10,10,10,10,10,10,10"
)

type recorder struct {
	mu       sync.Mutex
	captured []map[string]any
}

func (r *recorder) add(item map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.captured = append(r.captured, item)
}

func (r *recorder) all() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := make([]map[string]any, len(r.captured))
	copy(snapshot, r.captured)

	return snapshot
}

func stub(t *testing.T, handler func(request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		request, _ := bankxml.Decode(raw, charset.UTF8)
		records.add(request)

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(handler(request)))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		Bank:          "qnbfinansbank",
		MerchantID:    testMerchantID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  "https://payfor.example/3d",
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
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://payfor.example",
	}

	fields := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"Username":      func(c *Config) { c.Username = "" },
		"Password":      func(c *Config) { c.Password = "" },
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

func TestCreatePayment3DForm(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string { return "" })

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	fields := response.FormFields

	expected := map[string]string{
		"MbrId":            defaultMbrID,
		"MerchantID":       testMerchantID,
		"UserCode":         testUsername,
		"OrderId":          "ODMTEST1",
		"Lang":             "TR",
		"SecureType":       "3DModel",
		"TxnType":          "Auth",
		"PurchAmount":      "1",
		"InstallmentCount": "0",
		"Currency":         "949",
		"OkUrl":            "https://magaza.example/basarili",
		"FailUrl":          "https://magaza.example/basarisiz",
		"Pan":              "4155650100416111",
		"Expiry":           "1229",
		"Cvv2":             "123",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, fields[key], want)
		}
	}

	// 3D form imzası sabit sıralı alanlardan hesaplanır.
	want := hashOf(defaultMbrID + "ODMTEST1" + "1" +
		"https://magaza.example/basarili" + "https://magaza.example/basarisiz" +
		"Auth" + "0" + fields["Rnd"] + testSecretKey)

	if fields["Hash"] != want {
		t.Errorf("3D imzası uyuşmuyor:\n alınan:   %s\n beklenen: %s", fields["Hash"], want)
	}

	if len(fields["Rnd"]) != randomLength {
		t.Errorf("Rnd uzunluğu = %d", len(fields["Rnd"]))
	}
}

func TestCreatePaymentModeller(t *testing.T) {
	tests := map[anadolupay.PaymentModel]string{
		anadolupay.Model3DSecure: "3DModel",
		anadolupay.Model3DPay:    "3DPay",
		anadolupay.Model3DHost:   "3DHost",
	}

	gateway, _ := stub(t, func(request map[string]any) string { return "" })

	for model, want := range tests {
		data := payment()
		data.Model = model

		response, err := gateway.CreatePayment(context.Background(), data)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", model, err)
		}

		if response.FormFields["SecureType"] != want {
			t.Errorf("%q => %q, beklenen %q", model, response.FormFields["SecureType"], want)
		}
	}
}

// 3D Host modelinde kart banka sayfasında toplanır.
func TestCreatePayment3DHostKartsiz(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string { return "" })

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host kartsız çalışmalı: %v", err)
	}

	if _, ok := response.FormFields["Pan"]; ok {
		t.Error("3D Host formunda kart alanı var")
	}
}

// Dönüş imzası 3D form imzasından farklı bir alan sırası kullanıyor.
// İkisini karıştırmak yalnızca dönüş doğrulamasını bozar.
func callbackPayload(fields map[string]any) map[string]any {
	payload := map[string]any{
		"OrderId":        "ODMTEST1",
		"AuthCode":       "AUTH1",
		"ProcReturnCode": "00",
		"3DStatus":       "1",
		"ResponseRnd":    "RND-YANIT",
		"SecureType":     "3DModel",
		"RequestGuid":    "GUID-1",
	}

	for key, value := range fields {
		payload[key] = value
	}

	payload["ResponseHash"] = hashOf(
		testMerchantID + testSecretKey +
			anadolupay.StringValue(payload["OrderId"]) +
			anadolupay.StringValue(payload["AuthCode"]) +
			anadolupay.StringValue(payload["ProcReturnCode"]) +
			anadolupay.StringValue(payload["3DStatus"]) +
			anadolupay.StringValue(payload["ResponseRnd"]) +
			testUsername,
	)

	return payload
}

func TestVerifyProvizyonRequestGuidIle(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>TRX9</TransId></PayforResponse>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(nil),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX9" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0]

	// Provizyon RequestGuid ile tamamlanır. Kart ve tutar gönderilmez.
	if request["RequestGuid"] != "GUID-1" || request["SecureType"] != "3DModelPayment" {
		t.Errorf("provizyon alanları yanlış: %v", request)
	}

	for _, field := range []string{"Pan", "PurchAmount", "Cvv2"} {
		if _, ok := request[field]; ok {
			t.Errorf("provizyon isteğinde gereksiz alan: %s", field)
		}
	}
}

// 3D Pay ve 3D Host modellerinde provizyon istenmez.
func TestVerify3DPayProvizyonIstemez(t *testing.T) {
	cases := []struct {
		secureType string
		model      anadolupay.PaymentModel
	}{
		{"3DPay", anadolupay.Model3DPay},
		{"3DHost", anadolupay.Model3DHost},
	}

	for _, tc := range cases {
		gateway, captured := stub(t, func(request map[string]any) string { return "" })

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"SecureType": tc.secureType, "TransId": "TRX5"}),
			Order:   map[string]any{"payment_model": tc.model},
		})
		if err != nil {
			t.Fatalf("%s: beklenmeyen hata: %v", tc.secureType, err)
		}

		if !response.Success || response.PaymentID != "TRX5" {
			t.Errorf("%s: doğrulama başarılı olmalıydı: %+v", tc.secureType, response)
		}

		if len(captured.all()) != 0 {
			t.Errorf("%s: gereksiz provizyon isteği atıldı", tc.secureType)
		}
	}
}

func TestVerify3DStatus(t *testing.T) {
	for _, status := range []string{"1", "2", "3", "4"} {
		gateway, _ := stub(t, func(request map[string]any) string {
			return `<PayforResponse><ProcReturnCode>00</ProcReturnCode></PayforResponse>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"3DStatus": status}),
		})
		if err != nil {
			t.Fatalf("3DStatus %q: beklenmeyen hata: %v", status, err)
		}

		if !response.Success {
			t.Errorf("3DStatus %q başarılı sayılmalıydı", status)
		}
	}

	for _, status := range []string{"0", "5", ""} {
		gateway, captured := stub(t, func(request map[string]any) string { return "" })

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"3DStatus": status}),
		})
		if err != nil {
			t.Fatalf("3DStatus %q: beklenmeyen hata: %v", status, err)
		}

		if response.Success {
			t.Errorf("3DStatus %q başarılı sayıldı", status)
		}

		if len(captured.all()) != 0 {
			t.Errorf("3DStatus %q için provizyon istendi", status)
		}
	}
}

func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string { return "" })

	payload := callbackPayload(nil)
	payload["ResponseHash"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>TRX1</TransId></PayforResponse>`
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

	request := captured.all()[0]

	if request["SecureType"] != "NonSecure" || request["MOTO"] != moto {
		t.Errorf("istek alanları yanlış: %v", request)
	}

	// PayFor tutarı doğal gösterimle bekler. 100 kuruş => "1".
	if request["PurchAmount"] != "1" {
		t.Errorf("tutar = %v, beklenen 1", request["PurchAmount"])
	}

	if request["Expiry"] != "1229" {
		t.Errorf("son kullanma = %v, beklenen 1229", request["Expiry"])
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>V014</ProcReturnCode><ErrMsg>Kart limiti yetersiz</ErrMsg></PayforResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success || response.ErrorMessage != "Kart limiti yetersiz" || response.ErrorCode != "V014" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func TestRefundVeCancel(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>REV1</TransId></PayforResponse>`
	})

	amount := anadolupay.FromMinorUnits(50, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "REV1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	if _, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	requests := captured.all()

	if requests[0]["TxnType"] != "Refund" || requests[1]["TxnType"] != "Void" {
		t.Errorf("işlem tipleri yanlış: %v / %v", requests[0]["TxnType"], requests[1]["TxnType"])
	}

	if requests[0]["OrgOrderId"] != "ODMTEST1" {
		t.Errorf("orijinal sipariş numarası = %v", requests[0]["OrgOrderId"])
	}

	if requests[0]["PurchAmount"] != "0.5" {
		t.Errorf("iade tutarı = %v, beklenen 0.5", requests[0]["PurchAmount"])
	}

	// Tutar verilmezse alan hiç gönderilmez.
	if _, ok := requests[1]["PurchAmount"]; ok {
		t.Error("tutarsız iptalde tutar gönderildi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>CAP1</TransId></PayforResponse>`
	})

	amount := anadolupay.FromMinorUnits(100, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	if captured.all()[0]["TxnType"] != "PostAuth" {
		t.Errorf("işlem tipi = %v", captured.all()[0]["TxnType"])
	}
}

// Durum tek bir alandan değil, iptal tarihi ve iade tutarının
// varlığından türetiliyor.
func TestStatus(t *testing.T) {
	tests := []struct {
		name   string
		fields string
		want   anadolupay.OrderStatus
	}{
		{
			"ödenmiş",
			`<ProcReturnCode>00</ProcReturnCode><PurchAmount>1</PurchAmount>`,
			anadolupay.StatusPaid,
		},
		{
			"iade edilmiş",
			`<ProcReturnCode>00</ProcReturnCode><PurchAmount>1</PurchAmount><RefundedAmount>1</RefundedAmount>`,
			anadolupay.StatusRefunded,
		},
		{
			"iptal edilmiş",
			`<ProcReturnCode>00</ProcReturnCode><PurchAmount>1</PurchAmount><VoidDate>2026-08-22</VoidDate>`,
			anadolupay.StatusCancelled,
		},
		{
			"sıfır iade tutarı iade sayılmaz",
			`<ProcReturnCode>00</ProcReturnCode><PurchAmount>1</PurchAmount><RefundedAmount>0</RefundedAmount>`,
			anadolupay.StatusPaid,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway, captured := stub(t, func(request map[string]any) string {
				return `<PayforResponse>` + test.fields + `</PayforResponse>`
			})

			response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}

			if !response.Found {
				t.Fatalf("sipariş bulunmalıydı: %+v", response)
			}

			if response.Status != test.want {
				t.Errorf("durum = %q, beklenen %q", response.Status, test.want)
			}

			if captured.all()[0]["SecureType"] != "Inquiry" {
				t.Errorf("sorgu tipi = %v", captured.all()[0]["SecureType"])
			}
		})
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>V001</ProcReturnCode><ErrMsg>Kayıt yok</ErrMsg></PayforResponse>`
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
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TxnList>kayıtlar</TxnList></PayforResponse>`
	})

	history, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["TxnList"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	if captured.all()[0]["SecureType"] != "Report" || captured.all()[0]["TxnType"] != "TxnHistory" {
		t.Errorf("rapor alanları yanlış: %v", captured.all()[0])
	}
}

// MbrId verilmezse varsayılan kullanılır.
func TestMbrIDVarsayilani(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string { return "" })

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["MbrId"] != defaultMbrID {
		t.Errorf("MbrId = %q, beklenen %q", response.FormFields["MbrId"], defaultMbrID)
	}
}

func TestTurkceKarakterler(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>V014</ProcReturnCode><ErrMsg>İşlem onaylanmadı, şifre hatalı</ErrMsg></PayforResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.ErrorMessage != "İşlem onaylanmadı, şifre hatalı" {
		t.Errorf("Türkçe mesaj bozuldu: %q", response.ErrorMessage)
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		Username:      testUsername,
		Password:      testPassword,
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

func TestSecureTypeVeTaksit(t *testing.T) {
	if got := secureType(anadolupay.ModelNonSecure); got != "NonSecure" {
		t.Errorf("secureType = %q", got)
	}

	data := payment()
	if got := installmentField(data); got != "0" {
		t.Errorf("tek çekim taksit = %q, beklenen 0", got)
	}

	data.Installment = 6
	if got := installmentField(data); got != "6" {
		t.Errorf("taksit = %q", got)
	}
}
