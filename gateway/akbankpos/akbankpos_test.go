package akbankpos

import (
	"context"
	"crypto/hmac"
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
	"time"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testMerchantSafeID = "2023090417500272654BD9A6"
	testTerminalSafeID = "2023090417500284633D137A"
	testSecretKey      = "3230323330393034313735303032363236"
)

// testClock, isteklerin zaman damgasını sabitler. İmza doğrulaması
// damganın istekle birebir aynı olmasına dayanıyor.
var testClock = time.Date(2026, 8, 22, 14, 30, 5, 0, time.UTC)

type capture struct {
	path   string
	raw    string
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

func stub(t *testing.T, handler func(body map[string]any) map[string]any) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		records.add(capture{path: r.URL.Path, raw: string(raw), body: body, header: r.Header.Clone()})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(handler(body))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantSafeID: testMerchantSafeID,
		TerminalSafeID: testTerminalSafeID,
		SecretKey:      testSecretKey,
		PaymentAPIURL:  server.URL,
		Gateway3DURL:   server.URL + "/api/v1/payment/virtualpos/transaction/process",
		HTTPClient:     server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	gateway.now = func() time.Time { return testClock }

	return gateway, records
}

func sign(value string) string {
	mac := hmac.New(sha512.New, []byte(testSecretKey))
	mac.Write([]byte(value))

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4355084355084358",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "000",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func approved(extra map[string]any) map[string]any {
	response := map[string]any{
		"responseCode":    successCode,
		"responseMessage": "Onaylandı",
	}

	for key, value := range extra {
		response[key] = value
	}

	return response
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantSafeID: testMerchantSafeID,
		TerminalSafeID: testTerminalSafeID,
		SecretKey:      testSecretKey,
		PaymentAPIURL:  "https://apipre.akbank.com",
	}

	if _, err := New(full); err != nil {
		t.Fatalf("tam yapılandırma reddedildi: %v", err)
	}

	cases := map[string]func(*Config){
		"MerchantSafeID": func(c *Config) { c.MerchantSafeID = "" },
		"TerminalSafeID": func(c *Config) { c.TerminalSafeID = " " },
		"SecretKey":      func(c *Config) { c.SecretKey = "" },
		"PaymentAPIURL":  func(c *Config) { c.PaymentAPIURL = "" },
	}

	for name, mutate := range cases {
		config := full
		mutate(&config)

		_, err := New(config)
		if err == nil {
			t.Fatalf("%s eksikken hata beklenirdi", name)
		}

		if !errors.Is(err, anadolupay.ErrPaymentFailed) {
			t.Fatalf("%s: ErrPaymentFailed beklenirdi, gelen: %v", name, err)
		}

		if !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: hata mesajı eksik alanı bildirmiyor: %s", name, err.Error())
		}
	}
}

func TestVarsayilanDilVeYapilandirma(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	if gateway.lang != "TR" {
		t.Fatalf("varsayılan dil TR olmalı, gelen: %s", gateway.lang)
	}

	if !gateway.verifyHash {
		t.Fatal("imza doğrulaması sıfır değerde açık olmalı")
	}

	if got := gateway.language(""); got != "TR" {
		t.Fatalf("boş dil TR'ye düşmeli, gelen: %s", got)
	}

	if got := gateway.language("en"); got != "EN" {
		t.Fatalf("en -> EN beklenirdi, gelen: %s", got)
	}

	if got := gateway.language("de"); got != "TR" {
		t.Fatalf("bilinmeyen dil TR'ye düşmeli, gelen: %s", got)
	}
}

func TestUcBoyutluFormAlanlari(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("3D formu hazırlanırken bankaya istek gitmemeli")
	}

	if !response.Success || response.FormAction == "" {
		t.Fatalf("form yanıtı beklenirdi: %+v", response)
	}

	fields := response.FormFields

	expected := map[string]string{
		"paymentModel":   "3D",
		"txnCode":        txnCode3D,
		"merchantSafeId": testMerchantSafeID,
		"terminalSafeId": testTerminalSafeID,
		"orderId":        "ODMTEST1",
		"lang":           "TR",
		"amount":         "199.90",
		"currencyCode":   "949",
		"installCount":   "1",
		"okUrl":          "https://magaza.example/basarili",
		"failUrl":        "https://magaza.example/basarisiz",
		"creditCard":     "4355084355084358",
		"expiredDate":    "1230",
		"cvv":            "000",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Fatalf("%s alanı %q olmalı, gelen %q", key, want, fields[key])
		}
	}

	if fields["requestDateTime"] != "2026-08-22T14:30:05.000" {
		t.Fatalf("zaman damgası biçimi yanlış: %s", fields["requestDateTime"])
	}

	if len(fields["randomNumber"]) != randomLength {
		t.Fatalf("randomNumber %d karakter olmalı, gelen %d", randomLength, len(fields["randomNumber"]))
	}

	// İmza, alanları sabit sırada ayraçsız birleştirerek üretilir.
	// Formda olmayan alanlar boş dizgi olarak imzaya girer.
	var concatenated strings.Builder
	for _, field := range hashFieldOrder {
		concatenated.WriteString(fields[field])
	}

	if fields["hash"] != sign(concatenated.String()) {
		t.Fatal("form imzası beklenen değerle uyuşmuyor")
	}
}

func TestUcBoyutluFormAlanSirasiSabit(t *testing.T) {
	// Sıra bankaca sabitlenmiştir. Bozulması tüm 3D akışını kırar.
	if len(hashFieldOrder) != 22 {
		t.Fatalf("imza 22 alan bekliyor, tanımlı: %d", len(hashFieldOrder))
	}

	if hashFieldOrder[0] != "paymentModel" || hashFieldOrder[21] != "b2bIdentityNumber" {
		t.Fatalf("imza alan sırası bozulmuş: %v", hashFieldOrder)
	}
}

func TestUcBoyutluHostModelindeKartIstenmez(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host formu kurulamadı: %v", err)
	}

	if response.FormFields["paymentModel"] != "3D_PAY_HOSTING" {
		t.Fatalf("3D Host modeli 3D_PAY_HOSTING olmalı, gelen: %s", response.FormFields["paymentModel"])
	}

	for _, field := range []string{"creditCard", "expiredDate", "cvv"} {
		if _, ok := response.FormFields[field]; ok {
			t.Fatalf("3D Host modelinde %s alanı gönderilmemeli", field)
		}
	}
}

func TestUcBoyutluPayModeli(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.Model3DPay

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Pay formu kurulamadı: %v", err)
	}

	if response.FormFields["paymentModel"] != "3D_PAY" {
		t.Fatalf("3D Pay modeli 3D_PAY olmalı, gelen: %s", response.FormFields["paymentModel"])
	}
}

func TestUcBoyutluOnProvizyonIslemKodu(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	response, err := gateway.PreAuthorize(context.Background(), payment())
	if err != nil {
		t.Fatalf("ön provizyon kurulamadı: %v", err)
	}

	if response.FormFields["txnCode"] != txnCode3DPreAuth {
		t.Fatalf("3D ön provizyon %s olmalı, gelen: %s", txnCode3DPreAuth, response.FormFields["txnCode"])
	}
}

func TestUcBoyutluIcinGatewayAdresiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })
	gateway.gateway3DURL = ""

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil {
		t.Fatal("Gateway3DURL yokken hata beklenirdi")
	}

	if !strings.Contains(err.Error(), "Gateway3DURL") {
		t.Fatalf("hata eksik yapılandırmayı bildirmiyor: %v", err)
	}
}

func TestUcBoyutluBasariAdresiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.SuccessURL = ""

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("SuccessURL yokken hata beklenirdi")
	}
}

func TestGuvenliOlmayanOdemeVeGovdeImzasi(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any {
		return approved(map[string]any{"transaction": map[string]any{"rrn": "234910123456"}})
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Installment = 3

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("ödeme başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "ODMTEST1" {
		t.Fatalf("başarılı ödeme beklenirdi: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 {
		t.Fatalf("tek istek beklenirdi, gelen: %d", len(sent))
	}

	if sent[0].path != "/transaction/process" {
		t.Fatalf("beklenmeyen adres: %s", sent[0].path)
	}

	// İmza, gövdenin gönderilen hâli üzerinden hesaplanır. Çözümlenip
	// yeniden serileştirilmiş bir gövde farklı bir imza üretir.
	if got := sent[0].header.Get("auth-hash"); got != sign(sent[0].raw) {
		t.Fatal("auth-hash başlığı gövdeyle uyuşmuyor")
	}

	if sent[0].body["txnCode"] != txnCodeNonSecure {
		t.Fatalf("işlem kodu %s olmalı, gelen: %v", txnCodeNonSecure, sent[0].body["txnCode"])
	}

	if sent[0].body["version"] != apiVersion {
		t.Fatalf("sürüm %s olmalı, gelen: %v", apiVersion, sent[0].body["version"])
	}

	terminal, _ := sent[0].body["terminal"].(map[string]any)
	if terminal["merchantSafeId"] != testMerchantSafeID || terminal["terminalSafeId"] != testTerminalSafeID {
		t.Fatalf("terminal bilgisi eksik: %v", terminal)
	}

	transaction, _ := sent[0].body["transaction"].(map[string]any)
	if transaction["amount"] != "199.90" {
		t.Fatalf("tutar ondalık gönderilmeli, gelen: %v", transaction["amount"])
	}

	if transaction["currencyCode"] != float64(949) {
		t.Fatalf("para birimi sayısal 949 olmalı, gelen: %v", transaction["currencyCode"])
	}

	if transaction["installCount"] != float64(3) {
		t.Fatalf("taksit 3 olmalı, gelen: %v", transaction["installCount"])
	}

	if transaction["motoInd"] != float64(0) {
		t.Fatalf("motoInd 0 gönderilmeli, gelen: %v", transaction["motoInd"])
	}

	card, _ := sent[0].body["card"].(map[string]any)
	if card["cardNumber"] != "4355084355084358" || card["expireDate"] != "1230" || card["cvv2"] != "000" {
		t.Fatalf("kart bilgisi yanlış: %v", card)
	}

	customer, _ := sent[0].body["customer"].(map[string]any)
	if customer["ipAddress"] != "10.0.0.1" {
		t.Fatalf("müşteri IP'si taşınmadı: %v", customer)
	}
}

func TestGuvenliOlmayanOnProvizyon(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.PreAuthorize(context.Background(), data); err != nil {
		t.Fatalf("ön provizyon başarısız: %v", err)
	}

	if got := records.all()[0].body["txnCode"]; got != txnCodeNonSecurePreAuth {
		t.Fatalf("ön provizyon kodu %s olmalı, gelen: %v", txnCodeNonSecurePreAuth, got)
	}
}

func TestGuvenliOlmayanOdemeKartZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklenirdi")
	}
}

func TestBasarisizOdemeYanitiEslenir(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any {
		return map[string]any{
			"responseCode":    "VPS-1058",
			"responseMessage": "Genel hata",
			"hostMessage":     "Yetersiz bakiye",
		}
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("başarısız yanıt hata olarak dönmemeli: %v", err)
	}

	if response.Success {
		t.Fatal("başarısız yanıt Success=false olmalı")
	}

	if response.ErrorCode != "VPS-1058" {
		t.Fatalf("hata kodu taşınmadı: %s", response.ErrorCode)
	}

	// hostMessage varsa banka tarafındaki gerçek gerekçeyi taşır ve
	// genel responseMessage'a yeğ tutulur.
	if response.ErrorMessage != "Yetersiz bakiye" {
		t.Fatalf("hostMessage yeğ tutulmalı, gelen: %s", response.ErrorMessage)
	}
}

func TestTekrarliOdemePlaniGonderilir(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Frequency:    anadolupay.FrequencyMonth,
			Interval:     1,
			PaymentCount: 12,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("tekrarlı ödeme başarısız: %v", err)
	}

	plan, _ := records.all()[0].body["recurring"].(map[string]any)
	if plan["frequencyCycle"] != "M" || plan["frequencyInterval"] != float64(1) || plan["numberOfPayments"] != float64(12) {
		t.Fatalf("tekrar planı yanlış gönderildi: %v", plan)
	}
}

func TestTekrarliOdemePlaniGecersizTip(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Metadata = map[string]any{"recurring": "aylık"}

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("geçersiz plan tipinde hata beklenirdi")
	}
}

func TestDesteklenenTekrarFrekanslari(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	frequencies := gateway.SupportedRecurringFrequencies()
	if len(frequencies) != 4 {
		t.Fatalf("dört frekans beklenirdi, gelen: %v", frequencies)
	}
}

// callback, bankanın 3D dönüşünü imzalayarak üretir.
func callback(fields map[string]string, params ...string) map[string]any {
	if len(params) == 0 {
		params = []string{"responseCode", "orderId", "mdStatus", "amount", "secureId"}
	}

	var values strings.Builder
	for _, field := range params {
		values.WriteString(fields[field])
	}

	payload := make(map[string]any, len(fields)+2)
	for key, value := range fields {
		payload[key] = value
	}

	// Alan adları iki nokta değil **artı** ile ayrılarak bildirilir.
	payload["hashParams"] = strings.Join(params, "+")
	payload["hash"] = sign(values.String())

	return payload
}

func successfulCallback(model string) map[string]any {
	return callback(map[string]string{
		"responseCode":  successCode,
		"orderId":       "ODMTEST1",
		"mdStatus":      "1",
		"amount":        "199.90",
		"currencyCode":  "949",
		"installCount":  "1",
		"secureId":      "1234567890123456",
		"secureEcomInd": "05",
		"secureData":    "cavv-degeri",
		"secureMd":      "md-degeri",
		"paymentModel":  model,
		"ipAddress":     "10.0.0.1",
	})
}

func TestDogrulamaUcBoyutluProvizyonIster(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any {
		return approved(nil)
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: successfulCallback("3D"),
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.Status != anadolupay.VerificationSuccess {
		t.Fatalf("başarılı doğrulama beklenirdi: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 {
		t.Fatalf("3D modelinde bir provizyon isteği beklenirdi, gelen: %d", len(sent))
	}

	if sent[0].body["txnCode"] != txnCodeNonSecure {
		t.Fatalf("provizyon kodu %s olmalı, gelen: %v", txnCodeNonSecure, sent[0].body["txnCode"])
	}

	secure, _ := sent[0].body["secureTransaction"].(map[string]any)
	if secure["secureId"] != "1234567890123456" || secure["secureData"] != "cavv-degeri" ||
		secure["secureMd"] != "md-degeri" || secure["secureEcomInd"] != "05" {
		t.Fatalf("3D verisi provizyona taşınmadı: %v", secure)
	}

	if _, ok := sent[0].body["card"]; ok {
		t.Fatal("3D provizyonunda kart bilgisi gönderilmemeli")
	}

	if _, ok := response.Raw["provision"]; !ok {
		t.Fatal("ham yanıt provizyonu taşımalı")
	}
}

func TestDogrulamaPayModelindeProvizyonIstemez(t *testing.T) {
	cases := []struct {
		raw   string
		model anadolupay.PaymentModel
	}{
		{"3D_PAY", anadolupay.Model3DPay},
		{"3D_PAY_HOSTING", anadolupay.Model3DHost},
	}

	for _, tc := range cases {
		gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: successfulCallback(tc.raw),
			Order:   map[string]any{"payment_model": tc.model},
		})
		if err != nil {
			t.Fatalf("%s doğrulaması başarısız: %v", tc.raw, err)
		}

		if !response.Success {
			t.Fatalf("%s: başarılı doğrulama beklenirdi", tc.raw)
		}

		if len(records.all()) != 0 {
			t.Fatalf("%s modelinde ek istek gitmemeli", tc.raw)
		}
	}
}

func TestDogrulamaProvizyonReddi(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any {
		return map[string]any{"responseCode": "VPS-1058", "hostMessage": "Red"}
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: successfulCallback("3D"),
	})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.Status != anadolupay.VerificationFailed {
		t.Fatalf("başarısız doğrulama beklenirdi: %+v", response)
	}
}

func TestDogrulamaBasarisizDonusProvizyonaGitmez(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := callback(map[string]string{
		"responseCode": "VPS-1112",
		"orderId":      "ODMTEST1",
		"mdStatus":     "0",
		"amount":       "199.90",
		"secureId":     "1234567890123456",
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("başarısız dönüş hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.PaymentID != "ODMTEST1" {
		t.Fatalf("başarısız doğrulama beklenirdi: %+v", response)
	}

	if len(records.all()) != 0 {
		t.Fatal("başarısız 3D dönüşünde provizyon istenmemeli")
	}
}

func TestDogrulamaImzasiTutmuyorsaReddedilir(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := successfulCallback("3D")
	payload["amount"] = "1.00"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("imza tutmadığında bankaya istek gitmemeli")
	}
}

func TestDogrulamaImzaAlanlariEksik(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	cases := []map[string]any{
		{"responseCode": successCode, "orderId": "ODMTEST1"},
		{"responseCode": successCode, "hash": "abc"},
		{"responseCode": successCode, "hashParams": "responseCode"},
	}

	for index, payload := range cases {
		_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("%d: ErrInvalidSignature beklenirdi, gelen: %v", index, err)
		}
	}
}

func TestDogrulamaImzaKontroluKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(approved(nil))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantSafeID:          testMerchantSafeID,
		TerminalSafeID:          testTerminalSafeID,
		SecretKey:               testSecretKey,
		PaymentAPIURL:           server.URL,
		DisableHashVerification: true,
		HTTPClient:              server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"responseCode": successCode,
			"paymentModel": "3D_PAY",
			"order":        map[string]any{"orderId": "ODMTEST1"},
		},
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	// Sipariş numarası kökte olabildiği gibi order bloğunda da gelebilir.
	if !response.Success || response.PaymentID != "ODMTEST1" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestDogrulamaEksikAlanlarVarsayilanaDuser(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := callback(map[string]string{
		"responseCode": successCode,
		"orderId":      "ODMTEST1",
		"mdStatus":     "1",
		"amount":       "199.90",
		"secureId":     "1234567890123456",
	})

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	body := records.all()[0].body

	transaction, _ := body["transaction"].(map[string]any)
	if transaction["currencyCode"] != float64(949) {
		t.Fatalf("para birimi 949'a düşmeli, gelen: %v", transaction["currencyCode"])
	}

	if transaction["installCount"] != float64(1) {
		t.Fatalf("taksit 1'e düşmeli, gelen: %v", transaction["installCount"])
	}

	customer, _ := body["customer"].(map[string]any)
	if customer["ipAddress"] != "127.0.0.1" {
		t.Fatalf("IP 127.0.0.1'e düşmeli, gelen: %v", customer["ipAddress"])
	}
}

func TestIadeTutarliGonderilir(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any {
		return approved(map[string]any{"transaction": map[string]any{"rrn": "234910123456"}})
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if !response.Success || response.RefundID != "234910123456" {
		t.Fatalf("beklenmeyen iade yanıtı: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 {
		t.Fatalf("tutar verildiğinde döküm istenmemeli, gelen istek: %d", len(sent))
	}

	if sent[0].body["txnCode"] != txnCodeRefund {
		t.Fatalf("iade kodu %s olmalı, gelen: %v", txnCodeRefund, sent[0].body["txnCode"])
	}

	transaction, _ := sent[0].body["transaction"].(map[string]any)
	if transaction["amount"] != "50.00" {
		t.Fatalf("iade tutarı yanlış: %v", transaction["amount"])
	}

	// İade isteğinde taksit ve moto alanları hiç yer almaz.
	for _, field := range []string{"installCount", "motoInd"} {
		if _, ok := transaction[field]; ok {
			t.Fatalf("iade isteğinde %s alanı gönderilmemeli", field)
		}
	}
}

func TestIadeSiparisNumarasiylaEslenir(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	// Akbank iadeyi banka referansıyla değil sipariş numarasıyla eşler.
	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "234910123456",
		Amount:    &amount,
		Metadata:  map[string]any{"order_id": "ODMTEST1", "ip": "10.0.0.5"},
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	body := records.all()[0].body

	order, _ := body["order"].(map[string]any)
	if order["orderId"] != "ODMTEST1" {
		t.Fatalf("metadata sipariş numarası kullanılmalı, gelen: %v", order["orderId"])
	}

	customer, _ := body["customer"].(map[string]any)
	if customer["ipAddress"] != "10.0.0.5" {
		t.Fatalf("metadata IP'si taşınmadı: %v", customer["ipAddress"])
	}
}

// history, hareket dökümü yanıtı üretir.
func history(rows ...any) map[string]any {
	return approved(map[string]any{"txnDetailList": rows})
}

func TestIadeTutarsizKalanTutariHesaplar(t *testing.T) {
	var seen []string

	gateway, records := stub(t, func(body map[string]any) map[string]any {
		code, _ := body["txnCode"].(string)
		seen = append(seen, code)

		if code == txnCodeOrderHistory {
			return history(
				map[string]any{"txnCode": txnCodeNonSecure, "amount": "199.90", "responseCode": successCode},
				map[string]any{"txnCode": txnCodeRefund, "amount": "50.00", "responseCode": successCode},
				// Başarısız kayıt ve tanınmayan işlem kodu hesaba katılmaz.
				map[string]any{"txnCode": txnCodeRefund, "amount": "20.00", "responseCode": "VPS-1058"},
				map[string]any{"txnCode": "9999", "amount": "10.00", "responseCode": successCode},
				"gecersiz-satir",
			)
		}

		return approved(nil)
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı iade beklenirdi: %+v", response)
	}

	sent := records.all()
	if len(sent) != 2 {
		t.Fatalf("döküm + iade beklenirdi, gelen: %d", len(sent))
	}

	transaction, _ := sent[1].body["transaction"].(map[string]any)
	if transaction["amount"] != "149.90" {
		t.Fatalf("kalan tutar 149.90 olmalı, gelen: %v", transaction["amount"])
	}
}

func TestIadeKalanTutarYoksaHataVerir(t *testing.T) {
	gateway, _ := stub(t, func(body map[string]any) map[string]any {
		if body["txnCode"] == txnCodeOrderHistory {
			return history(
				map[string]any{"txnCode": txnCodeNonSecure, "amount": "199.90", "responseCode": successCode},
				map[string]any{"txnCode": txnCodeCancel, "amount": "199.90", "responseCode": successCode},
			)
		}

		return approved(nil)
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err == nil {
		t.Fatal("kalan tutar sıfırken hata beklenirdi")
	}

	if !strings.Contains(err.Error(), "tutar") {
		t.Fatalf("hata gerekçesini bildirmiyor: %v", err)
	}
}

func TestIptalIstegi(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any {
		return approved(map[string]any{"transaction": map[string]any{"rrn": "0"}})
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("iptal başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı iptal beklenirdi: %+v", response)
	}

	// rrn "0" gerçek bir referans değil, taşınmamalı.
	if response.RefundID != "" {
		t.Fatalf("sıfır referans taşınmamalı: %s", response.RefundID)
	}

	body := records.all()[0].body
	if body["txnCode"] != txnCodeCancel {
		t.Fatalf("iptal kodu %s olmalı, gelen: %v", txnCodeCancel, body["txnCode"])
	}

	// İptalde tutar gönderilmez. İşlemin tamamı geri alınır.
	if _, ok := body["transaction"]; ok {
		t.Fatal("iptal isteğinde tutar bloğu gönderilmemeli")
	}
}

func TestIptalBasarisiz(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any {
		return map[string]any{"responseCode": "VPS-1007", "responseMessage": "Orjinal İşlem bulunamadı"}
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.ErrorMessage != "Orjinal İşlem bulunamadı" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestOnProvizyonKapama(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
		IP:      "10.0.0.9",
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "ODMTEST1" {
		t.Fatalf("beklenmeyen kapama yanıtı: %+v", response)
	}

	body := records.all()[0].body
	if body["txnCode"] != txnCodeCapture {
		t.Fatalf("kapama kodu %s olmalı, gelen: %v", txnCodeCapture, body["txnCode"])
	}

	transaction, _ := body["transaction"].(map[string]any)
	if transaction["amount"] != "150.00" {
		t.Fatalf("kapama tutarı yanlış: %v", transaction["amount"])
	}
}

func TestOnProvizyonKapamaTutarsizDokumdenHesaplar(t *testing.T) {
	gateway, records := stub(t, func(body map[string]any) map[string]any {
		if body["txnCode"] == txnCodeOrderHistory {
			return history(map[string]any{
				"txnCode":      txnCode3DPreAuth,
				"amount":       "199.90",
				"responseCode": successCode,
			})
		}

		return approved(nil)
	})

	if _, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{OrderID: "ODMTEST1"}); err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	sent := records.all()
	if len(sent) != 2 {
		t.Fatalf("döküm + kapama beklenirdi, gelen: %d", len(sent))
	}

	transaction, _ := sent[1].body["transaction"].(map[string]any)
	if transaction["amount"] != "199.90" {
		t.Fatalf("bloke tutarın tamamı kapatılmalı, gelen: %v", transaction["amount"])
	}
}

func TestOnProvizyonKapamaDokumBos(t *testing.T) {
	gateway, _ := stub(t, func(body map[string]any) map[string]any {
		if body["txnCode"] == txnCodeOrderHistory {
			return approved(nil)
		}

		return approved(nil)
	})

	if _, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{OrderID: "ODMTEST1"}); err == nil {
		t.Fatal("boş dökümde hata beklenirdi")
	}
}

func TestHareketDokumu(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any {
		return history(map[string]any{"txnCode": txnCodeNonSecure, "amount": "199.90", "responseCode": successCode})
	})

	response, err := gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("döküm alınamadı: %v", err)
	}

	if response["responseCode"] != successCode {
		t.Fatalf("beklenmeyen döküm yanıtı: %v", response)
	}

	body := records.all()[0].body
	if body["txnCode"] != txnCodeOrderHistory {
		t.Fatalf("döküm kodu %s olmalı, gelen: %v", txnCodeOrderHistory, body["txnCode"])
	}

	order, _ := body["order"].(map[string]any)
	if order["orderId"] != "ODMTEST1" {
		t.Fatalf("sipariş numarası taşınmadı: %v", order)
	}
}

func TestDurumSorgusuUygulanmaz(t *testing.T) {
	gateway, _ := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	// Akbank'ın yeni API'si tekil durum sorgusu sunmuyor. Yetenek
	// denetiminin bunu bildirmesi gerekiyor.
	if _, ok := any(gateway).(anadolupay.StatusQuerier); ok {
		t.Fatal("Akbank durum sorgusu desteklemiyor, StatusQuerier uygulanmamalı")
	}

	if _, ok := any(gateway).(anadolupay.OrderHistoryQuerier); !ok {
		t.Fatal("hareket dökümü desteklenmeli")
	}
}

func TestAgHatasiTasinir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	server.Close()

	gateway, err := New(Config{
		MerchantSafeID: testMerchantSafeID,
		TerminalSafeID: testTerminalSafeID,
		SecretKey:      testSecretKey,
		PaymentAPIURL:  server.URL,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.OrderHistory(context.Background(), "ODMTEST1", nil)
	if !errors.Is(err, anadolupay.ErrTransport) {
		t.Fatalf("ErrTransport beklenirdi, gelen: %v", err)
	}
}

func TestOdemeModeliKodlari(t *testing.T) {
	cases := map[anadolupay.PaymentModel]string{
		anadolupay.Model3DSecure:  "3D",
		anadolupay.Model3DPay:     "3D_PAY",
		anadolupay.Model3DHost:    "3D_PAY_HOSTING",
		anadolupay.ModelNonSecure: "PAY_HOSTING",
	}

	for model, want := range cases {
		if got := paymentModelCode(model); got != want {
			t.Fatalf("%s modeli %q olmalı, gelen %q", model, want, got)
		}
	}
}
