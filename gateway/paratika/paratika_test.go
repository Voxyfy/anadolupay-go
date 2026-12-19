package paratika

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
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
)

const (
	testMerchant  = "10000000001"
	testUsername  = "apiuser"
	testPassword  = "api-password"
	testSecretKey = "paratika-secret"
)

type capture struct {
	fields url.Values
}

func (c capture) action() string { return c.fields.Get("ACTION") }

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

func (r *recorder) actions() []string {
	names := make([]string, 0)
	for _, item := range r.all() {
		names = append(names, item.action())
	}

	return names
}

func stub(t *testing.T, handler func(fields url.Values) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fields, _ := url.ParseQuery(string(raw))

		records.add(capture{fields: fields})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(fields))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:       testMerchant,
		Username:         testUsername,
		Password:         testPassword,
		SecretKey:        testSecretKey,
		PaymentAPIURL:    server.URL,
		Gateway3DURL:     server.URL + "/post/sale3d",
		Gateway3DAuthURL: server.URL + "/post/auth3d",
		Gateway3DHostURL: server.URL + "/post/threedhost",
		HTTPClient:       server.Client(),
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
		IP:         "10.0.0.1",
		Customer: map[string]any{
			"id":    "MUS-1",
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
			"phone": "+905551112233",
		},
		Card: &anadolupay.CardData{
			Number:      "4355084355084358",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "000",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func session(token string) map[string]any {
	return map[string]any{"responseCode": approved, "sessionToken": token}
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchant,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: "https://vpos.paratika.com.tr",
	}

	if _, err := New(full); err != nil {
		t.Fatalf("tam yapılandırma reddedildi: %v", err)
	}

	cases := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"Username":      func(c *Config) { c.Username = " " },
		"Password":      func(c *Config) { c.Password = "" },
		"PaymentAPIURL": func(c *Config) { c.PaymentAPIURL = "" },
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

func TestKimlikAlanlariHerIstegeEklenir(t *testing.T) {
	// Paratika istek imzası kullanmaz. Kimlik bu üç alanla doğrulanır.
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	if _, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil); err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	fields := records.all()[0].fields

	if fields.Get("MERCHANT") != testMerchant ||
		fields.Get("MERCHANTUSER") != testUsername ||
		fields.Get("MERCHANTPASSWORD") != testPassword {
		t.Fatalf("kimlik alanları eksik: %v", fields)
	}
}

func TestUcBoyutluOturumVeFormAlanlari(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return session("SES-1")
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	sent := records.all()
	if len(sent) != 1 || sent[0].action() != "SESSIONTOKEN" {
		t.Fatalf("oturum isteği beklenirdi, gelen: %v", records.actions())
	}

	fields := sent[0].fields

	if fields.Get("SESSIONTYPE") != "PAYMENTSESSION" {
		t.Fatalf("oturum tipi yanlış: %s", fields.Get("SESSIONTYPE"))
	}

	if fields.Get("AMOUNT") != "199.90" {
		t.Fatalf("tutar ondalık gönderilmeli, gelen: %s", fields.Get("AMOUNT"))
	}

	// Para birimi ISO alfabetik kod olarak gider, sayısal değil.
	if fields.Get("CURRENCY") != "TRY" {
		t.Fatalf("para birimi TRY olmalı, gelen: %s", fields.Get("CURRENCY"))
	}

	if fields.Get("MERCHANTPAYMENTID") != "ODMTEST1" {
		t.Fatalf("sipariş numarası taşınmadı: %s", fields.Get("MERCHANTPAYMENTID"))
	}

	if fields.Get("CUSTOMER") != "MUS-1" || fields.Get("CUSTOMERIP") != "10.0.0.1" {
		t.Fatalf("müşteri bilgisi eksik: %v", fields)
	}

	if fields.Get("CUSTOMERNAME") != "Test Kullanıcı" ||
		fields.Get("CUSTOMEREMAIL") != "test@example.com" ||
		fields.Get("CUSTOMERPHONE") != "+905551112233" {
		t.Fatalf("müşteri iletişim alanları eksik: %v", fields)
	}

	// Klasik 3D yalnızca kimlik doğrular. auth3d ucuna gidilir.
	if !strings.HasSuffix(response.FormAction, "/post/auth3d/SES-1") {
		t.Fatalf("beklenmeyen form adresi: %s", response.FormAction)
	}

	expected := map[string]string{
		"cardOwner":        "Test Kullanıcı",
		"pan":              "4355084355084358",
		"expiryMonth":      "12",
		"expiryYear":       "2030",
		"cvv":              "000",
		"installmentCount": "1",
		"callbackUrl":      "https://magaza.example/donus",
	}

	for key, want := range expected {
		if response.FormFields[key] != want {
			t.Fatalf("%s alanı %q olmalı, gelen %q", key, want, response.FormFields[key])
		}
	}

	if response.Raw["session_token"] != "SES-1" {
		t.Fatalf("oturum anahtarı ham yanıtta taşınmalı: %v", response.Raw)
	}
}

func TestSepetSatiriIkiKezKodlanir(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any { return session("SES-1") })

	data := payment()
	data.Metadata = map[string]any{"description": "Kırmızı gömlek"}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	// Form gövdesi çözüldükten sonra elde kalan değer hâlâ URL
	// kodludur. Paratika JSON taşıyan alanları kodlanmış bekliyor.
	raw := records.all()[0].fields.Get("ORDERITEMS")

	if strings.HasPrefix(raw, "[") {
		t.Fatalf("sepet satırı bir kez daha kodlanmalıydı: %s", raw)
	}

	decoded, err := url.QueryUnescape(raw)
	if err != nil {
		t.Fatalf("sepet satırı çözülemedi: %v", err)
	}

	var items []map[string]any
	if err := json.Unmarshal([]byte(decoded), &items); err != nil {
		t.Fatalf("sepet satırı JSON değil: %s", decoded)
	}

	if len(items) != 1 {
		t.Fatalf("tek satır beklenirdi: %v", items)
	}

	if items[0]["name"] != "Kırmızı gömlek" || items[0]["productCode"] != "ODMTEST1" {
		t.Fatalf("sepet satırı yanlış: %v", items[0])
	}

	// Tutar sayı olarak gider. Kayan nokta gösterimi bozulmamalı.
	if items[0]["amount"] != 199.90 {
		t.Fatalf("sepet tutarı yanlış: %v", items[0]["amount"])
	}
}

func TestSepetSatiriVerilebilir(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any { return session("SES-1") })

	data := payment()
	data.Metadata = map[string]any{"items": []any{
		map[string]any{"productCode": "A-1", "name": "Ürün", "quantity": 2, "amount": 99.95},
	}}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	decoded, _ := url.QueryUnescape(records.all()[0].fields.Get("ORDERITEMS"))

	if !strings.Contains(decoded, `"productCode":"A-1"`) {
		t.Fatalf("verilen sepet satırı kullanılmadı: %s", decoded)
	}
}

func TestMusteriReferansiEmaileVeSiparisNumarasinaDuser(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any { return session("SES-1") })

	data := payment()
	delete(data.Customer, "id")

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if got := records.all()[0].fields.Get("CUSTOMER"); got != "test@example.com" {
		t.Fatalf("müşteri referansı e-postaya düşmeli, gelen: %s", got)
	}

	data.Customer = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if got := records.all()[1].fields.Get("CUSTOMER"); got != "ODMTEST1" {
		t.Fatalf("müşteri referansı sipariş numarasına düşmeli, gelen: %s", got)
	}
}

func TestUcBoyutluPayVeHostAdresleri(t *testing.T) {
	cases := map[anadolupay.PaymentModel]string{
		anadolupay.Model3DSecure: "/post/auth3d/SES-1",
		anadolupay.Model3DPay:    "/post/sale3d/SES-1",
	}

	for model, suffix := range cases {
		gateway, _ := stub(t, func(url.Values) map[string]any { return session("SES-1") })

		data := payment()
		data.Model = model

		response, err := gateway.CreatePayment(context.Background(), data)
		if err != nil {
			t.Fatalf("%s başarısız: %v", model, err)
		}

		if !strings.HasSuffix(response.FormAction, suffix) {
			t.Fatalf("%s: %s ile bitmeli, gelen: %s", model, suffix, response.FormAction)
		}
	}
}

func TestUcBoyutluHostYonlendirir(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any { return session("SES-1") })

	data := payment()
	data.Model = anadolupay.Model3DHost
	// 3D Host'ta kart bilgisi de Paratika'da toplanır.
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host başarısız: %v", err)
	}

	if !strings.HasSuffix(response.RedirectURL, "/post/threedhost/SES-1") {
		t.Fatalf("beklenmeyen yönlendirme: %s", response.RedirectURL)
	}

	if len(response.FormFields) != 0 {
		t.Fatal("3D Host'ta form alanı gönderilmemeli")
	}
}

func TestOturumAnahtariAdreseKodlanarakEklenir(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any { return session("SES/1 2") })

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host başarısız: %v", err)
	}

	if strings.HasSuffix(response.RedirectURL, "SES/1 2") {
		t.Fatalf("oturum anahtarı kodlanmalı: %s", response.RedirectURL)
	}
}

func TestUcBoyutluAdresYoksaHata(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any { return session("SES-1") })
	gateway.gateway3DAut = ""

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("adres yokken hata beklenirdi")
	}

	if !strings.Contains(err.Error(), "Gateway3DAuthURL") {
		t.Fatalf("hata eksik ayarı bildirmiyor: %v", err)
	}

	// Yapılandırma eksikken bankaya boşuna oturum isteği gitmemeli.
	if len(records.all()) != 0 {
		t.Fatal("adres yokken istek gönderilmemeli")
	}
}

func TestUcBoyutluKartZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any { return session("SES-1") })

	data := payment()
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklenirdi")
	}
}

func TestOturumAnahtariAlinamadi(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99", "errorMsg": "Üye işyeri bulunamadı"}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("oturum alınamadığında hata beklenirdi")
	}

	if !strings.Contains(err.Error(), "Üye işyeri bulunamadı") {
		t.Fatalf("bankanın gerekçesi taşınmadı: %v", err)
	}
}

func TestOturumAnahtariAlinamadiGerekcesizYanit(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99"}
	})

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil || !strings.Contains(err.Error(), "oturum anahtarı alınamadı") {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
}

func TestGuvenliOlmayanOdeme(t *testing.T) {
	gateway, records := stub(t, func(fields url.Values) map[string]any {
		if fields.Get("ACTION") == "SESSIONTOKEN" {
			return session("SES-1")
		}

		return map[string]any{"responseCode": approved, "pgTranId": "17013MUjC07014059"}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Installment = 6

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("ödeme başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "17013MUjC07014059" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	if got := records.actions(); len(got) != 2 || got[1] != "SALE" {
		t.Fatalf("oturum + satış beklenirdi, gelen: %v", got)
	}

	sale := records.all()[1].fields

	if sale.Get("SESSIONTOKEN") != "SES-1" {
		t.Fatalf("oturum anahtarı taşınmadı: %s", sale.Get("SESSIONTOKEN"))
	}

	if sale.Get("CARDPAN") != "4355084355084358" || sale.Get("CARDCVV") != "000" {
		t.Fatalf("kart bilgisi eksik: %v", sale)
	}

	// Son kullanma tarihi ay.yıl biçiminde gider.
	if sale.Get("CARDEXPIRY") != "12.2030" {
		t.Fatalf("son kullanma biçimi yanlış: %s", sale.Get("CARDEXPIRY"))
	}

	if sale.Get("INSTALLMENTS") != "6" {
		t.Fatalf("taksit taşınmadı: %s", sale.Get("INSTALLMENTS"))
	}
}

func TestGuvenliOlmayanOnProvizyon(t *testing.T) {
	gateway, records := stub(t, func(fields url.Values) map[string]any {
		if fields.Get("ACTION") == "SESSIONTOKEN" {
			return session("SES-1")
		}

		return map[string]any{"responseCode": approved}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.PreAuthorize(context.Background(), data); err != nil {
		t.Fatalf("ön provizyon başarısız: %v", err)
	}

	if got := records.actions()[1]; got != "PREAUTH" {
		t.Fatalf("PREAUTH beklenirdi, gelen: %s", got)
	}
}

func TestGuvenliOlmayanOdemeReddi(t *testing.T) {
	gateway, _ := stub(t, func(fields url.Values) map[string]any {
		if fields.Get("ACTION") == "SESSIONTOKEN" {
			return session("SES-1")
		}

		return map[string]any{
			"responseCode":    "99",
			"errorMsg":        "Yetersiz bakiye",
			"pgTranErrorCode": "51",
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

	if response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "51" {
		t.Fatalf("hata bilgisi taşınmadı: %+v", response)
	}

	// Kod ve mesaj yoksa sürücü yine de bir gerekçe üretmeli.
	if response.PaymentID != "ODMTEST1" {
		t.Fatalf("sipariş numarasına düşülmeli: %s", response.PaymentID)
	}
}

// callback, Paratika'nın 3D dönüşünü imzalayarak üretir.
func callback(fields map[string]string) map[string]any {
	payload := make(map[string]any, len(fields)+1)
	for key, value := range fields {
		payload[key] = value
	}

	sum := sha512.Sum512([]byte(strings.Join([]string{
		fields["merchantPaymentId"],
		fields["customerId"],
		fields["sessionToken"],
		fields["responseCode"],
		fields["random"],
		testSecretKey,
	}, "|")))

	payload["sdSha512"] = hex.EncodeToString(sum[:])

	// SD_SHA512 dokümanda "kullanma" işaretli olduğu hâlde örnek
	// yanıtlarda geliyor. Sürücü buna bakmamalı.
	payload["SD_SHA512"] = "kullanilmamali"

	return payload
}

func TestDogrulamaAyrikUcBoyutluSatisiTamamlar(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved, "pgTranId": "PG-1"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"responseCode":      approved,
			"merchantPaymentId": "ODMTEST1",
			"customerId":        "MUS-1",
			"sessionToken":      "SES-1",
			"random":            "rastgele",
			// auth3DToken yalnızca ayrık akışta döner.
			"auth3DToken": "AUTH-1",
		}),
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "PG-1" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 || sent[0].action() != "SALE" {
		t.Fatalf("satış isteği beklenirdi, gelen: %v", records.actions())
	}

	if sent[0].fields.Get("SESSIONTOKEN") != "SES-1" {
		t.Fatal("satış aynı oturum üzerinden yapılmalı")
	}

	if _, ok := response.Raw["provision"]; !ok {
		t.Fatal("ham yanıt satışı taşımalı")
	}
}

func TestDogrulamaPayModelindeSatisIstemez(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"responseCode":      approved,
			"merchantPaymentId": "ODMTEST1",
			"customerId":        "MUS-1",
			"sessionToken":      "SES-1",
			"random":            "rastgele",
			"pgTranId":          "PG-9",
		}),
		Order: map[string]any{"payment_model": anadolupay.Model3DPay},
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "PG-9" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	// 3D Pay ve 3D Host'ta satışı Paratika tamamlar. İkinci istek çift
	// çekim demektir.
	if len(records.all()) != 0 {
		t.Fatalf("ek istek gitmemeli, gelen: %v", records.actions())
	}
}

func TestDogrulamaSatisReddi(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99", "errorMsg": "Red"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"responseCode":      approved,
			"merchantPaymentId": "ODMTEST1",
			"sessionToken":      "SES-1",
			"auth3DToken":       "AUTH-1",
		}),
	})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.Status != anadolupay.VerificationFailed {
		t.Fatalf("başarısız doğrulama beklenirdi: %+v", response)
	}

	// Satış yanıtı işlem numarası vermezse sipariş numarasına düşülür.
	if response.PaymentID != "ODMTEST1" {
		t.Fatalf("sipariş numarasına düşülmeli: %s", response.PaymentID)
	}
}

func TestDogrulamaBasarisizDonus(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"responseCode":      "99",
			"merchantPaymentId": "ODMTEST1",
			"sessionToken":      "SES-1",
			"auth3DToken":       "AUTH-1",
		}),
	})
	if err != nil {
		t.Fatalf("başarısız dönüş hata olarak dönmemeli: %v", err)
	}

	if response.Success {
		t.Fatal("başarısız dönüş Success=false olmalı")
	}

	if len(records.all()) != 0 {
		t.Fatal("başarısız 3D dönüşünde satış istenmemeli")
	}
}

func TestDogrulamaOturumAnahtariEksik(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callback(map[string]string{
			"responseCode":      approved,
			"merchantPaymentId": "ODMTEST1",
			"auth3DToken":       "AUTH-1",
		}),
	})
	if err == nil || !strings.Contains(err.Error(), "sessionToken") {
		t.Fatalf("sessionToken hatası beklenirdi: %v", err)
	}
}

func TestDogrulamaImzasiTutmuyorsaReddedilir(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	payload := callback(map[string]string{
		"responseCode":      approved,
		"merchantPaymentId": "ODMTEST1",
		"sessionToken":      "SES-1",
	})
	payload["merchantPaymentId"] = "BASKA-SIPARIS"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("imza tutmadığında istek gitmemeli")
	}
}

func TestDogrulamaEskiImzaAlaniKabulEdilmez(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	// SD_SHA512 doğru hesaplanmış olsa bile kabul edilmemeli. Doküman
	// bu alanı "kullanma" olarak işaretliyor.
	payload := map[string]any{
		"responseCode":      approved,
		"merchantPaymentId": "ODMTEST1",
		"SD_SHA512":         "ne olursa olsun",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestDogrulamaGizliAnahtarYoksaReddedilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"responseCode":"00"}`))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchant,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	// İmza doğrulanacak ama anahtar yok. Sessizce geçmek yerine
	// reddetmek doğru davranış.
	_, err = gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"responseCode": approved, "sdSha512": "abc"},
	})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestDogrulamaImzaKontroluKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"responseCode":"00"}`))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:              testMerchant,
		Username:                testUsername,
		Password:                testPassword,
		PaymentAPIURL:           server.URL,
		DisableHashVerification: true,
		HTTPClient:              server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"responseCode": approved, "merchantPaymentId": "ODMTEST1"},
		Order:   map[string]any{"payment_model": anadolupay.Model3DPay},
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "ODMTEST1" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestIadeVeIptal(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved, "pgTranId": "PG-IADE"}
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if !refund.Success || refund.RefundID != "PG-IADE" {
		t.Fatalf("beklenmeyen iade yanıtı: %+v", refund)
	}

	fields := records.all()[0].fields

	if fields.Get("ACTION") != "REFUND" || fields.Get("MERCHANTPAYMENTID") != "ODMTEST1" {
		t.Fatalf("iade isteği yanlış: %v", fields)
	}

	if fields.Get("AMOUNT") != "50.00" || fields.Get("CURRENCY") != "TRY" {
		t.Fatalf("kısmi iade tutarı yanlış: %v", fields)
	}

	if _, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"}); err != nil {
		t.Fatalf("iptal başarısız: %v", err)
	}

	if got := records.actions()[1]; got != "VOID" {
		t.Fatalf("VOID beklenirdi, gelen: %s", got)
	}
}

func TestTamIadeTutarGondermez(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"}); err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	fields := records.all()[0].fields

	// Tutar gönderilmediğinde Paratika işlemin tamamını iade eder.
	for _, field := range []string{"AMOUNT", "CURRENCY"} {
		if fields.Has(field) {
			t.Fatalf("tam iadede %s gönderilmemeli", field)
		}
	}
}

func TestIadeReddi(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99", "pgTranErrorText": "İade süresi geçti"}
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.ErrorMessage != "İade süresi geçti" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestIadeReddiGerekcesiz(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99"}
	})

	response, _ := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if response.ErrorMessage != "İade reddedildi" {
		t.Fatalf("varsayılan gerekçe beklenirdi: %s", response.ErrorMessage)
	}
}

func TestOnProvizyonKapama(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved, "pgTranId": "PG-KAPAMA"}
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı kapama beklenirdi: %+v", response)
	}

	fields := records.all()[0].fields

	if fields.Get("ACTION") != "POSTAUTH" || fields.Get("AMOUNT") != "150.00" {
		t.Fatalf("kapama isteği yanlış: %v", fields)
	}

	if fields.Get("MERCHANTPAYMENTID") != "ODMTEST1" {
		t.Fatalf("sipariş numarası kullanılmalı: %s", fields.Get("MERCHANTPAYMENTID"))
	}
}

func TestOnProvizyonKapamaIslemNumarasiyla(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
	})

	_, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODMTEST1",
		Metadata: map[string]any{"pg_tran_id": "17013MUjC07014059"},
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	fields := records.all()[0].fields

	if fields.Get("MERCHANTPAYMENTID") != "17013MUjC07014059" {
		t.Fatalf("işlem numarası kullanılmalı: %s", fields.Get("MERCHANTPAYMENTID"))
	}

	if fields.Has("AMOUNT") {
		t.Fatal("tutar verilmediğinde alan gönderilmemeli")
	}
}

// transactions, işlem sorgusu yanıtı üretir.
func transactions(rows ...any) map[string]any {
	return map[string]any{"responseCode": approved, "transactionList": rows}
}

func TestDurumSorgusuIadeVeIptaliBirlikteYorumlar(t *testing.T) {
	cases := []struct {
		name   string
		rows   []any
		status anadolupay.OrderStatus
	}{
		{
			name: "onaylanmis satis",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
			},
			status: anadolupay.StatusPaid,
		},
		{
			name: "iptal edilmis satis",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
				map[string]any{"transactionType": "VOID", "transactionStatus": "AP"},
			},
			status: anadolupay.StatusCancelled,
		},
		{
			name: "kismi iade odemeyi dusurmez",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
				map[string]any{"transactionType": "REFUND", "transactionStatus": "AP", "amount": "50.00"},
			},
			status: anadolupay.StatusPaid,
		},
		{
			name: "tam iade",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
				map[string]any{"transactionType": "PTREFUND", "transactionStatus": "AP", "amount": "100.00"},
				map[string]any{"transactionType": "REFUND", "transactionStatus": "AP", "amount": "99.90"},
			},
			status: anadolupay.StatusRefunded,
		},
		{
			name: "kapatilmamis on provizyon",
			rows: []any{
				map[string]any{"transactionType": "PREAUTH", "transactionStatus": "AP", "amount": "199.90"},
			},
			status: anadolupay.StatusPreAuthorized,
		},
		{
			name: "basarisiz satis",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "FA", "amount": "199.90"},
			},
			status: anadolupay.StatusFailed,
		},
		{
			name: "onaylanan kayit yeg tutulur",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "FA", "amount": "199.90"},
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
			},
			status: anadolupay.StatusPaid,
		},
		{
			name: "onaylanmamis iade sayilmaz",
			rows: []any{
				map[string]any{"transactionType": "SALE", "transactionStatus": "AP", "amount": "199.90"},
				map[string]any{"transactionType": "REFUND", "transactionStatus": "FA", "amount": "199.90"},
			},
			status: anadolupay.StatusPaid,
		},
	}

	for _, testCase := range cases {
		gateway, _ := stub(t, func(url.Values) map[string]any {
			return transactions(testCase.rows...)
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%s: sorgu başarısız: %v", testCase.name, err)
		}

		if !response.Found {
			t.Fatalf("%s: sipariş bulunmalıydı", testCase.name)
		}

		if response.Status != testCase.status {
			t.Fatalf("%s: durum %q olmalı, gelen %q", testCase.name, testCase.status, response.Status)
		}
	}
}

func TestDurumSorgusuAlanlariEsler(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return transactions(
			map[string]any{
				"transactionType":   "SALE",
				"transactionStatus": "AP",
				"amount":            "199.90",
				"currency":          "try",
				"pgTranId":          "PG-1",
				"installmentCount":  "3",
				"timeCreated":       "2026-08-22 14:30:05",
				"bin":               "435508",
				"panLast4":          "4358",
			},
			map[string]any{"transactionType": "REFUND", "transactionStatus": "AP", "amount": "50.00"},
			// Kayıt olmayan satır atlanmalı.
			"gecersiz",
		)
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if records.all()[0].action() != "QUERYTRANSACTION" {
		t.Fatalf("beklenmeyen işlem: %s", records.all()[0].action())
	}

	if response.PaymentID != "PG-1" || response.Installment != 3 {
		t.Fatalf("alanlar eşlenmedi: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
		t.Fatalf("tutar eşlenmedi: %+v", response.Amount)
	}

	if response.Amount.Currency() != "TRY" {
		t.Fatalf("para birimi büyük harfe çevrilmeli: %s", response.Amount.Currency())
	}

	if response.RefundedAmount == nil || response.RefundedAmount.MinorUnits() != 5000 {
		t.Fatalf("iade tutarı eşlenmedi: %+v", response.RefundedAmount)
	}

	if response.MaskedCardNumber != "435508******4358" {
		t.Fatalf("maskeli kart yanlış: %s", response.MaskedCardNumber)
	}

	if response.TransactionTime != "2026-08-22 14:30:05" {
		t.Fatalf("işlem zamanı taşınmadı: %s", response.TransactionTime)
	}
}

func TestDurumSorgusuBulunamadi(t *testing.T) {
	cases := []map[string]any{
		// Hiç işlem yok.
		{"responseCode": approved, "transactionList": []any{}},
		// Yalnızca iade kaydı var. Ana işlem yok.
		transactions(map[string]any{"transactionType": "REFUND", "transactionStatus": "AP", "amount": "50.00"}),
	}

	for index, payload := range cases {
		gateway, _ := stub(t, func(url.Values) map[string]any { return payload })

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%d: sorgu başarısız: %v", index, err)
		}

		if response.Found {
			t.Fatalf("%d: sipariş bulunmamalıydı", index)
		}

		if response.Status != anadolupay.StatusUnknown {
			t.Fatalf("%d: durum bilinmeyen olmalı, gelen: %s", index, response.Status)
		}
	}
}

func TestHareketDokumu(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return transactions(map[string]any{"transactionType": "SALE", "transactionStatus": "AP"})
	})

	response, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("döküm alınamadı: %v", err)
	}

	if _, ok := response["transactionList"]; !ok {
		t.Fatalf("döküm listesi beklenirdi: %v", response)
	}

	if records.all()[0].fields.Get("MERCHANTPAYMENTID") != "ODMTEST1" {
		t.Fatal("sipariş numarası taşınmadı")
	}
}

func TestBinSorgusu(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{
			"responseCode": approved,
			"bin": map[string]any{
				"issuer":       "Akbank",
				"cardBrand":    "MASTERCARD",
				"cardType":     "CREDIT",
				"cardLevel":    "BUSINESS",
				"countryIsoA3": "TUR",
			},
		}
	})

	response, err := gateway.BinLookup(context.Background(), "435508", nil)
	if err != nil {
		t.Fatalf("BIN sorgusu başarısız: %v", err)
	}

	if !response.Found || response.BankName != "Akbank" || response.Brand != "MASTERCARD" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	if response.Type != anadolupay.CardTypeCredit {
		t.Fatalf("kart tipi küçük harfe çevrilmeli: %s", response.Type)
	}

	if response.Commercial == nil || !*response.Commercial {
		t.Fatal("BUSINESS ticari kart olmalı")
	}

	if response.Domestic == nil || !*response.Domestic {
		t.Fatal("TUR yurt içi olmalı")
	}

	fields := records.all()[0].fields
	if fields.Get("ACTION") != "QUERYBIN" || fields.Get("BIN") != "435508" {
		t.Fatalf("BIN isteği yanlış: %v", fields)
	}
}

func TestBinSorgusuBulunamadi(t *testing.T) {
	for index, payload := range []map[string]any{
		{"responseCode": approved},
		{"responseCode": approved, "bin": map[string]any{}},
	} {
		gateway, _ := stub(t, func(url.Values) map[string]any { return payload })

		response, err := gateway.BinLookup(context.Background(), "000000", nil)
		if err != nil {
			t.Fatalf("%d: sorgu başarısız: %v", index, err)
		}

		if response.Found {
			t.Fatalf("%d: BIN tanınmamalıydı", index)
		}
	}
}

func TestBinSorgusuEksikAlanlar(t *testing.T) {
	gateway, _ := stub(t, func(url.Values) map[string]any {
		return map[string]any{
			"responseCode": approved,
			"bin":          map[string]any{"issuer": "Ziraat"},
		}
	})

	response, err := gateway.BinLookup(context.Background(), "435508", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	// Sağlayıcı bildirmediğinde alanlar nil kalır. "hayır" demek yanlış
	// olur.
	if response.Commercial != nil || response.Domestic != nil {
		t.Fatalf("bildirilmeyen alanlar nil kalmalı: %+v", response)
	}
}

func TestTaksitSecenekleri(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{
			"responseCode": approved,
			"paymentSystemList": []any{
				map[string]any{
					"name": "AKBANK",
					"installmentList": []any{
						map[string]any{"count": "1", "customerCostCommissionRate": "0"},
						map[string]any{"count": "3", "customerCostCommissionRate": "2.5"},
						// Sayısal olmayan taksit adedi atlanmalı.
						map[string]any{"count": "NOT_ON_US"},
					},
				},
				map[string]any{
					"name":            "GARANTI",
					"installmentList": []any{map[string]any{"count": "6"}},
				},
				// Liste taşımayan kayıt atlanmalı.
				map[string]any{"name": "YAPIKREDI"},
				"gecersiz",
			},
		}
	})

	options, err := gateway.InstallmentOptions(
		context.Background(),
		anadolupay.FromMinorUnits(19990, "TRY"),
		"435508",
	)
	if err != nil {
		t.Fatalf("taksit sorgusu başarısız: %v", err)
	}

	if len(options) != 3 {
		t.Fatalf("üç seçenek beklenirdi, gelen: %d", len(options))
	}

	// Liste POS adıyla birlikte düzleştirilir. Aynı taksit adedi birden
	// çok POS'ta bulunabilir.
	if options[0].Count != 1 || options[0].BankName != "AKBANK" {
		t.Fatalf("ilk seçenek yanlış: %+v", options[0])
	}

	if options[1].CommissionRate == nil || *options[1].CommissionRate != 2.5 {
		t.Fatalf("komisyon oranı eşlenmedi: %+v", options[1])
	}

	// Oran bildirilmediğinde nil kalır. Sıfır komisyon demek değildir.
	if options[2].CommissionRate != nil {
		t.Fatalf("bildirilmeyen oran nil kalmalı: %+v", options[2])
	}

	fields := records.all()[0].fields
	if fields.Get("ACTION") != "QUERYINSTALLMENT" || fields.Get("AMOUNT") != "199.90" {
		t.Fatalf("taksit isteği yanlış: %v", fields)
	}

	if fields.Get("BIN") != "435508" {
		t.Fatalf("BIN taşınmadı: %s", fields.Get("BIN"))
	}
}

func TestTaksitSecenekleriBinsiz(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": approved}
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

	if records.all()[0].fields.Has("BIN") {
		t.Fatal("BIN verilmediğinde alan gönderilmemeli")
	}
}

func TestAgHatasiTasinir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()

	gateway, err := New(Config{
		MerchantID:    testMerchant,
		Username:      testUsername,
		Password:      testPassword,
		PaymentAPIURL: server.URL,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil); !errors.Is(err, anadolupay.ErrTransport) {
		t.Fatalf("ErrTransport beklenirdi, gelen: %v", err)
	}
}
