package interpos

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testShopCode  = "3123"
	testUsername  = "InterTestApi"
	testPassword  = "3"
	testSecretKey = "gDg1N"
)

type recorder struct {
	mu       sync.Mutex
	captured []url.Values
}

func (r *recorder) add(item url.Values) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.captured = append(r.captured, item)
}

func (r *recorder) all() []url.Values {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := make([]url.Values, len(r.captured))
	copy(snapshot, r.captured)

	return snapshot
}

func stub(t *testing.T, handler func(fields url.Values) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fields, _ := url.ParseQuery(string(raw))

		records.add(fields)

		_, _ = w.Write([]byte(handler(fields)))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ShopCode:      testShopCode,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  "https://interpos.example/3d",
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
			Number:      "5555444433332222",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "123",
			Type:        "mastercard",
		},
	}
}

func hashOf(value string) string {
	sum := sha1.Sum([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		ShopCode:      testShopCode,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://interpos.example",
	}

	fields := map[string]func(*Config){
		"ShopCode":      func(c *Config) { c.ShopCode = "" },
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
	gateway, _ := stub(t, func(fields url.Values) string { return "" })

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	fields := response.FormFields

	expected := map[string]string{
		"ShopCode":    testShopCode,
		"TxnType":     "Auth",
		"SecureType":  "3DModel",
		"PurchAmount": "1",
		"OrderId":     "ODMTEST1",
		"OkUrl":       "https://magaza.example/basarili",
		"FailUrl":     "https://magaza.example/basarisiz",
		"Lang":        "tr",
		"Currency":    "949",
		// InterPos tek çekimde taksit alanını boş bekler.
		"InstallmentCount": "",
		"CardType":         "1",
		"Pan":              "5555444433332222",
		"Expiry":           "1230",
		"Cvv2":             "123",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, fields[key], want)
		}
	}

	want := hashOf(testShopCode + "ODMTEST1" + "1" +
		"https://magaza.example/basarili" + "https://magaza.example/basarisiz" +
		"Auth" + "" + fields["Rnd"] + testSecretKey)

	if fields["Hash"] != want {
		t.Errorf("3D imzası uyuşmuyor:\n alınan:   %s\n beklenen: %s", fields["Hash"], want)
	}
}

func TestKartTipiKodlari(t *testing.T) {
	tests := map[string]string{"visa": "0", "mastercard": "1", "amex": "2", "troy": "3"}

	gateway, _ := stub(t, func(fields url.Values) string { return "" })

	for cardType, want := range tests {
		data := payment()
		data.Card.Type = cardType

		response, err := gateway.CreatePayment(context.Background(), data)
		if err != nil {
			t.Fatalf("%s: beklenmeyen hata: %v", cardType, err)
		}

		if response.FormFields["CardType"] != want {
			t.Errorf("%s => %q, beklenen %q", cardType, response.FormFields["CardType"], want)
		}
	}

	// Bilinmeyen kart tipi boş gider.
	data := payment()
	data.Card.Type = "bilinmeyen"

	response, _ := gateway.CreatePayment(context.Background(), data)

	if response.FormFields["CardType"] != "" {
		t.Errorf("bilinmeyen kart tipi = %q", response.FormFields["CardType"])
	}
}

// callbackPayload, imzası geçerli bir dönüş üretir.
func callbackPayload(fields map[string]any) map[string]any {
	payload := map[string]any{
		"OrderId":                 "ODMTEST1",
		"ProcReturnCode":          "00",
		"3DStatus":                "1",
		"SecureType":              "3DModel",
		"PurchAmount":             "1",
		"Currency":                "949",
		"InstallmentCount":        "",
		"MD":                      "MD-DEGER",
		"PayerTxnId":              "PTXN-1",
		"Eci":                     "05",
		"PayerAuthenticationCode": "CAVV-1",
	}

	for key, value := range fields {
		payload[key] = value
	}

	params := "OrderId:ProcReturnCode:3DStatus:PurchAmount"
	payload["HASHPARAMS"] = params

	values := ""
	for _, field := range strings.Split(params, ":") {
		values += anadolupay.StringValue(payload[field])
	}

	payload["HASH"] = hashOf(values + testSecretKey)

	return payload
}

func TestVerifyProvizyon(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode><TransId>TRX9</TransId></InterPosResponse>`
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

	fields := captured.all()[0]

	if fields.Get("SecureType") != "NonSecure" || fields.Get("TxnType") != "Auth" {
		t.Errorf("provizyon alanları yanlış: %v", fields)
	}

	// 3D doğrulama alanları iletilmeli.
	if fields.Get("MD") != "MD-DEGER" || fields.Get("Eci") != "05" ||
		fields.Get("PayerAuthenticationCode") != "CAVV-1" || fields.Get("PayerTxnId") != "PTXN-1" {
		t.Errorf("3D alanları eksik: %v", fields)
	}
}

// İmza, bankanın HASHPARAMS alanında bildirdiği alanlardan hesaplanır.
func TestVerifyHashParams(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string { return "" })

	payload := callbackPayload(nil)
	payload["HASH"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}

	// HASHPARAMS gelmezse imza hesaplanamaz.
	payload = callbackPayload(nil)
	delete(payload, "HASHPARAMS")

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

func TestVerify3DStatus(t *testing.T) {
	for _, status := range []string{"1", "2", "3", "4"} {
		gateway, _ := stub(t, func(fields url.Values) string {
			return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode></InterPosResponse>`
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
		gateway, captured := stub(t, func(fields url.Values) string { return "" })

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

func TestVerify3DPayProvizyonIstemez(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string { return "" })

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(map[string]any{"SecureType": "3DPay", "TransId": "TRX5"}),
		Order:   map[string]any{"payment_model": anadolupay.Model3DPay},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX5" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	if len(captured.all()) != 0 {
		t.Error("gereksiz provizyon isteği atıldı")
	}
}

// InterPos yanıtı XML de JSON da olabiliyor. Biçim gövdeden algılanıyor.
func TestJSONYanitiCozulur(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) string {
		return `{"ProcReturnCode":"00","TransId":"TRX-JSON"}`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX-JSON" {
		t.Fatalf("JSON yanıt çözülmedi: %+v", response)
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode><TransId>TRX1</TransId></InterPosResponse>`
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

	fields := captured.all()[0]

	if fields.Get("SecureType") != "NonSecure" || fields.Get("MOTO") != moto {
		t.Errorf("istek alanları yanlış: %v", fields)
	}

	if fields.Get("PurchAmount") != "1" {
		t.Errorf("tutar = %q, beklenen 1", fields.Get("PurchAmount"))
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>99</ProcReturnCode><ErrorMessage>Kart bulunamadı</ErrorMessage></InterPosResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("banka reddi hata değil, başarısız yanıt olmalı: %v", err)
	}

	if response.Success || response.ErrorMessage != "Kart bulunamadı" || response.ErrorCode != "99" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

func TestRefundVeCancel(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode><TransId>REV1</TransId></InterPosResponse>`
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

	if requests[0].Get("TxnType") != "Refund" || requests[1].Get("TxnType") != "Void" {
		t.Errorf("işlem tipleri yanlış")
	}

	// Alan adı küçük harfle başlıyor. Bankanın belgelediği hâli bu.
	if requests[0].Get("orgOrderId") != "ODMTEST1" {
		t.Errorf("orijinal sipariş numarası = %q", requests[0].Get("orgOrderId"))
	}

	if requests[0].Get("PurchAmount") != "0.5" {
		t.Errorf("iade tutarı = %q", requests[0].Get("PurchAmount"))
	}

	if requests[1].Has("PurchAmount") {
		t.Error("tutarsız iptalde tutar gönderildi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode><TransId>CAP1</TransId></InterPosResponse>`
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

	if captured.all()[0].Get("TxnType") != "PostAuth" {
		t.Errorf("işlem tipi = %q", captured.all()[0].Get("TxnType"))
	}
}

// Banka "iptal edilmedi" durumunda boş dizgi değil sabit bir tarih
// döndürüyor. Yalnızca alanın dolu olmasına bakmak yanlış sonuç verir.
func TestStatusBosIptalTarihi(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) string {
		return `<InterPosResponse>
	<ProcReturnCode>00</ProcReturnCode>
	<PurchAmount>1</PurchAmount>
	<VoidDate>1.1.0001 00:00:00</VoidDate>
</InterPosResponse>`
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.IsPaid() {
		t.Errorf("boş iptal tarihi iptal sayıldı: %+v", response)
	}
}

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
			`<ProcReturnCode>00</ProcReturnCode><PurchAmount>1</PurchAmount><VoidDate>22.08.2026 13:45:30</VoidDate>`,
			anadolupay.StatusCancelled,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway, captured := stub(t, func(fields url.Values) string {
				return `<InterPosResponse>` + test.fields + `</InterPosResponse>`
			})

			response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}

			if !response.Found || response.Status != test.want {
				t.Errorf("durum = %q, beklenen %q", response.Status, test.want)
			}

			if response.Amount == nil || response.Amount.MinorUnits() != 100 {
				t.Errorf("tutar = %v, beklenen 100 kuruş", response.Amount)
			}

			if captured.all()[0].Get("TxnType") != "StatusHistory" {
				t.Errorf("sorgu tipi = %q", captured.all()[0].Get("TxnType"))
			}
		})
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>99</ProcReturnCode></InterPosResponse>`
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Errorf("bulunamayan sipariş: %+v", response)
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ShopCode:      testShopCode,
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

// Çözümlenemeyen gövde yanıtı tamamen kaybetmek yerine belirgin bir
// hata vermeli.
func TestCozumlenemeyenGovde(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) string {
		return "ne XML ne JSON"
	})

	if _, err := gateway.Status(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
