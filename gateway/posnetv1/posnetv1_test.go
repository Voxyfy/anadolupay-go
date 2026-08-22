package posnetv1

import (
	"context"
	"crypto/sha256"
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
	testMerchant  = "6706598320"
	testTerminal  = "67005551"
	testPosNetID  = "27426"
	testSecretKey = "10,10,10,10,10,10,10,10"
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
		MerchantID:    testMerchant,
		TerminalID:    testTerminal,
		PosNetID:      testPosNetID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  server.URL + "/3DSWebService/YKBPaymentService",
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func mac(value string) string {
	sum := sha256.Sum256([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://magaza.example/donus",
		Card: &anadolupay.CardData{
			Number:      "4355084355084358",
			ExpireMonth: "12",
			ExpireYear:  "2030",
			CVV:         "000",
			HolderName:  "Test Kullanıcı",
		},
	}
}

func serviceResponse(code, description string, extra map[string]any) map[string]any {
	response := map[string]any{
		"ServiceResponseData": map[string]any{
			"ResponseCode":        code,
			"ResponseDescription": description,
		},
	}

	for key, value := range extra {
		response[key] = value
	}

	return response
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchant,
		TerminalID:    testTerminal,
		PosNetID:      testPosNetID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://boa.albarakaturk.com.tr",
	}

	if _, err := New(full); err != nil {
		t.Fatalf("tam yapılandırma reddedildi: %v", err)
	}

	cases := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"TerminalID":    func(c *Config) { c.TerminalID = " " },
		"PosNetID":      func(c *Config) { c.PosNetID = "" },
		"SecretKey":     func(c *Config) { c.SecretKey = "" },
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

func TestUcBoyutluFormAlanlari(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "Onaylandı", nil)
	})

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("ödeme kurulamadı: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("3D formu hazırlanırken bankaya istek gitmemeli")
	}

	fields := response.FormFields

	expected := map[string]string{
		"MerchantNo":        testMerchant,
		"TerminalNo":        testTerminal,
		"PosnetID":          testPosNetID,
		"TransactionType":   "Sale",
		"CurrencyCode":      "TL",
		"MerchantReturnURL": "https://magaza.example/donus",
		"InstallmentCount":  "0",
		"Language":          "tr",
		"TxnState":          "INITIAL",
		"OpenNewWindow":     "0",
		"UseOOS":            "0",
		"CardNo":            "4355084355084358",
		"Cvv":               "000",
		"CardHolderName":    "Test Kullanıcı",
		"MacParams":         "MerchantNo:TerminalNo:CardNo:Cvc2:ExpireDate:Amount",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Fatalf("%s alanı %q olmalı, gelen %q", key, want, fields[key])
		}
	}

	// Tutar kuruş cinsinden tam sayı gider.
	if fields["Amount"] != "19990" {
		t.Fatalf("tutar kuruş olmalı, gelen: %s", fields["Amount"])
	}

	// Son kullanma tarihi yıl-ay sırasıyla, iki haneli yılla gider.
	if fields["ExpiredDate"] != "3012" {
		t.Fatalf("son kullanma biçimi yanlış: %s", fields["ExpiredDate"])
	}

	// Sipariş numarası 20 karaktere soldan sıfırla doldurulur.
	if fields["OrderId"] != "000000000000ODMTEST1" || len(fields["OrderId"]) != orderIDLength {
		t.Fatalf("sipariş numarası biçimi yanlış: %q", fields["OrderId"])
	}

	if fields["Mac"] != mac(testMerchant+testTerminal+"4355084355084358"+"000"+"3012"+"19990"+testSecretKey) {
		t.Fatal("form MAC'i beklenen değerle uyuşmuyor")
	}
}

func TestUcBoyutluHostKartIstemez(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host formu kurulamadı: %v", err)
	}

	fields := response.FormFields

	// UseOOS=1: kart bilgileri bankanın ortak ödeme sayfasında toplanır.
	if fields["UseOOS"] != "1" {
		t.Fatalf("UseOOS 1 olmalı, gelen: %s", fields["UseOOS"])
	}

	if fields["MacParams"] != "MerchantNo:TerminalNo:Amount" {
		t.Fatalf("MacParams yanlış: %s", fields["MacParams"])
	}

	for _, field := range []string{"CardNo", "Cvv", "ExpiredDate"} {
		if _, ok := fields[field]; ok {
			t.Fatalf("3D Host'ta %s gönderilmemeli", field)
		}
	}

	// Kart alanları boş dizgi olarak MAC'e girer.
	if fields["Mac"] != mac(testMerchant+testTerminal+"19990"+testSecretKey) {
		t.Fatal("3D Host MAC'i beklenen değerle uyuşmuyor")
	}
}

func TestUcBoyutluOnProvizyonVeTaksit(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.Installment = 6
	data.Lang = "EN"

	response, err := gateway.PreAuthorize(context.Background(), data)
	if err != nil {
		t.Fatalf("ön provizyon kurulamadı: %v", err)
	}

	if response.FormFields["TransactionType"] != "Auth" {
		t.Fatalf("ön provizyon Auth olmalı, gelen: %s", response.FormFields["TransactionType"])
	}

	if response.FormFields["InstallmentCount"] != "6" {
		t.Fatalf("taksit taşınmadı: %s", response.FormFields["InstallmentCount"])
	}

	if response.FormFields["Language"] != "en" {
		t.Fatalf("dil taşınmadı: %s", response.FormFields["Language"])
	}
}

func TestUcBoyutluIcinGatewayAdresiZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})
	gateway.gateway3DURL = ""

	_, err := gateway.CreatePayment(context.Background(), payment())
	if err == nil || !strings.Contains(err.Error(), "Gateway3DURL") {
		t.Fatalf("Gateway3DURL hatası beklenirdi: %v", err)
	}
}

func TestUzunSiparisNumarasiReddedilir(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.OrderID = strings.Repeat("A", orderIDLength+1)

	_, err := gateway.CreatePayment(context.Background(), data)
	if err == nil || !strings.Contains(err.Error(), "en fazla 20 karakter") {
		t.Fatalf("uzun sipariş numarası reddedilmeliydi: %v", err)
	}
}

func TestDesteklenmeyenParaBirimi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.Amount = anadolupay.FromMinorUnits(19990, "CHF")

	_, err := gateway.CreatePayment(context.Background(), data)
	if err == nil || !strings.Contains(err.Error(), "CHF") {
		t.Fatalf("desteklenmeyen para birimi reddedilmeliydi: %v", err)
	}
}

func TestParaBirimiKisaltmalari(t *testing.T) {
	for currency, code := range map[string]string{
		"TRY": "TL",
		"USD": "US",
		"EUR": "EU",
		"GBP": "GB",
		"JPY": "JP",
		"RUB": "RU",
	} {
		got, err := currencyCode(currency)
		if err != nil {
			t.Fatalf("%s reddedildi: %v", currency, err)
		}

		if got != code {
			t.Fatalf("%s -> %s beklenirdi, gelen %s", currency, code, got)
		}
	}
}

func TestGuvenliOlmayanOdeme(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "Onaylandı", map[string]any{
			"ReferenceCode": "16053403324500000000",
			"AuthCode":      "S05229",
		})
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Installment = 3

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("ödeme başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "16053403324500000000" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 {
		t.Fatalf("tek istek beklenirdi: %d", len(sent))
	}

	// İşlem tipi adresin son parçası olarak gider.
	if sent[0].path != "/Sale" {
		t.Fatalf("beklenmeyen adres: %s", sent[0].path)
	}

	body := sent[0].body

	if body["ApiVersion"] != apiVersion || body["ApiType"] != "JSON" {
		t.Fatalf("API bilgisi eksik: %v", body)
	}

	if body["Amount"] != float64(19990) {
		t.Fatalf("tutar kuruş tam sayı olmalı, gelen: %v", body["Amount"])
	}

	if body["InstallmentCount"] != "3" || body["InstallmentType"] != "Y" {
		t.Fatalf("taksit bilgisi yanlış: %v", body)
	}

	card, _ := body["CardInformationData"].(map[string]any)
	if card["CardNo"] != "4355084355084358" || card["ExpireDate"] != "3012" || card["Cvc2"] != "000" {
		t.Fatalf("kart bilgisi yanlış: %v", card)
	}

	// MAC'e giren alanların bir kısmı iç bloktadır; adı nerede geçiyorsa
	// oradan okunur.
	expected := mac(testMerchant + testTerminal + "4355084355084358" + "000" + "3012" + "19990" + testSecretKey)
	if body["MAC"] != expected {
		t.Fatal("istek MAC'i iç bloktaki alanları kapsamıyor")
	}
}

func TestGuvenliOlmayanOdemeTekCekim(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("ödeme başarısız: %v", err)
	}

	body := records.all()[0].body

	// Tek çekim taksit adedi "0" ile bildirilir.
	if body["InstallmentCount"] != "0" || body["InstallmentType"] != "N" {
		t.Fatalf("tek çekim bilgisi yanlış: %v", body)
	}
}

func TestGuvenliOlmayanOdemeReddi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse("0148", "Yetersiz bakiye", nil)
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

	if response.ErrorCode != "0148" || response.ErrorMessage != "Yetersiz bakiye" {
		t.Fatalf("hata bilgisi taşınmadı: %+v", response)
	}

	// İşlem numarası dönmediğinde sipariş numarasına düşülür.
	if response.PaymentID != "ODMTEST1" {
		t.Fatalf("sipariş numarasına düşülmeli: %s", response.PaymentID)
	}
}

func TestGuvenliOlmayanOdemeKartZorunlu(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("kart olmadan hata beklenirdi")
	}
}

// callback, bankanın 3D dönüşünü MAC'iyle üretir.
func callback(fields map[string]string, params string) map[string]any {
	payload := make(map[string]any, len(fields)+2)
	for key, value := range fields {
		payload[key] = value
	}

	var values strings.Builder
	for _, field := range strings.Split(params, ":") {
		values.WriteString(fields[field])
	}

	payload["MacParams"] = params
	payload["Mac"] = mac(values.String() + testSecretKey)

	return payload
}

func successfulCallback() map[string]any {
	return callback(map[string]string{
		"MdStatus":            "1",
		"OrderId":             "000000000000ODMTEST1",
		"Amount":              "19990",
		"CurrencyCode":        "TL",
		"InstallmentCount":    "0",
		"SecureTransactionId": "1029161",
		"CAVV":                "cavv-degeri",
		"ECI":                 "02",
		"MD":                  "md-degeri",
		"TransactionType":     "Sale",
	}, "MdStatus:OrderId:Amount:CurrencyCode")
}

func TestDogrulamaProvizyonuTamamlar(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "Onaylandı", map[string]any{
			"ReferenceCode": "16053403324500000000",
		})
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: successfulCallback(),
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "16053403324500000000" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}

	sent := records.all()
	if len(sent) != 1 || sent[0].path != "/Sale" {
		t.Fatalf("satış isteği beklenirdi: %+v", sent)
	}

	body := sent[0].body

	if body["IsTDSecureMerchant"] != "Y" {
		t.Fatalf("3D satıcı işareti eksik: %v", body)
	}

	secure, _ := body["ThreeDSecureData"].(map[string]any)
	if secure["SecureTransactionId"] != "1029161" ||
		secure["CavvData"] != "cavv-degeri" ||
		secure["Eci"] != "02" ||
		secure["MD"] != "md-degeri" {
		t.Fatalf("3D verisi taşınmadı: %v", secure)
	}

	// MdStatus sayı olarak gider, dizgi olarak değil.
	if secure["MdStatus"] != float64(1) {
		t.Fatalf("MdStatus sayı olmalı, gelen: %v", secure["MdStatus"])
	}

	if body["Amount"] != float64(19990) {
		t.Fatalf("tutar dönüşten taşınmadı: %v", body["Amount"])
	}

	expected := mac(testMerchant + testTerminal + "1029161" + "cavv-degeri" + "02" + "1" + testSecretKey)
	if body["MAC"] != expected {
		t.Fatal("provizyon MAC'i beklenen değerle uyuşmuyor")
	}
}

func TestDogrulamaOnProvizyonAyriUcaGider(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	payload := successfulCallback()
	payload["TransactionType"] = "Auth"

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if got := records.all()[0].path; got != "/Auth" {
		t.Fatalf("/Auth beklenirdi, gelen: %s", got)
	}
}

func TestDogrulamaKabulEdilenMdStatusDegerleri(t *testing.T) {
	// 2, 3 ve 4 tam doğrulama değildir ama banka kabul eder.
	for _, mdStatus := range []string{"1", "2", "3", "4"} {
		gateway, records := stub(t, func(string, map[string]any) map[string]any {
			return serviceResponse(successCode, "", nil)
		})

		payload := successfulCallback()
		payload["MdStatus"] = mdStatus
		payload = callback(stringMap(payload), "MdStatus:OrderId:Amount:CurrencyCode")

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if err != nil {
			t.Fatalf("MdStatus %s: doğrulama başarısız: %v", mdStatus, err)
		}

		if !response.Success {
			t.Fatalf("MdStatus %s kabul edilmeliydi", mdStatus)
		}

		if len(records.all()) != 1 {
			t.Fatalf("MdStatus %s: provizyon istenmeliydi", mdStatus)
		}
	}
}

func TestDogrulamaReddedilenMdStatus(t *testing.T) {
	for _, mdStatus := range []string{"0", "5", "7", ""} {
		gateway, records := stub(t, func(string, map[string]any) map[string]any {
			return serviceResponse(successCode, "", nil)
		})

		payload := successfulCallback()
		payload["MdStatus"] = mdStatus
		payload = callback(stringMap(payload), "MdStatus:OrderId:Amount:CurrencyCode")

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if err != nil {
			t.Fatalf("MdStatus %q: hata dönmemeli: %v", mdStatus, err)
		}

		if response.Success {
			t.Fatalf("MdStatus %q reddedilmeliydi", mdStatus)
		}

		// 3D doğrulaması geçmediyse provizyon istenmemeli.
		if len(records.all()) != 0 {
			t.Fatalf("MdStatus %q: provizyon istenmemeliydi", mdStatus)
		}
	}
}

// stringMap, imzayı yeniden hesaplamak için yükü dizgi haritasına
// çevirir.
func stringMap(payload map[string]any) map[string]string {
	fields := make(map[string]string, len(payload))

	for key, value := range payload {
		if key == "Mac" || key == "MacParams" {
			continue
		}

		fields[key] = anadolupay.StringValue(value)
	}

	return fields
}

func TestDogrulamaProvizyonReddi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse("0148", "Red", nil)
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: successfulCallback(),
	})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.Status != anadolupay.VerificationFailed {
		t.Fatalf("başarısız doğrulama beklenirdi: %+v", response)
	}

	// Provizyon referans vermediğinde sipariş numarasına düşülür.
	if response.PaymentID != "000000000000ODMTEST1" {
		t.Fatalf("sipariş numarasına düşülmeli: %s", response.PaymentID)
	}
}

func TestDogrulamaMacTutmuyorsaReddedilir(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	payload := successfulCallback()
	payload["Amount"] = "100"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}

	if len(records.all()) != 0 {
		t.Fatal("MAC tutmadığında istek gitmemeli")
	}
}

func TestDogrulamaMacAlanlariEksik(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	cases := []map[string]any{
		{"MdStatus": "1", "OrderId": "ODMTEST1"},
		{"MdStatus": "1", "Mac": "abc"},
		{"MdStatus": "1", "MacParams": "MdStatus"},
	}

	for index, payload := range cases {
		_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("%d: ErrInvalidSignature beklenirdi, gelen: %v", index, err)
		}
	}
}

func TestDogrulamaMacKontroluKapatilabilir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(serviceResponse(successCode, "", nil))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:              testMerchant,
		TerminalID:              testTerminal,
		PosNetID:                testPosNetID,
		SecretKey:               testSecretKey,
		PaymentAPIURL:           server.URL,
		DisableHashVerification: true,
		HTTPClient:              server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{"MdStatus": "1", "OrderId": "ODMTEST1"},
	})
	if err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	if !response.Success {
		t.Fatalf("başarılı doğrulama beklenirdi: %+v", response)
	}
}

func TestDogrulamaEksikAlanlarVarsayilanaDuser(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	payload := callback(map[string]string{
		"MdStatus": "1",
		"OrderId":  "000000000000ODMTEST1",
	}, "MdStatus:OrderId")

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); err != nil {
		t.Fatalf("doğrulama başarısız: %v", err)
	}

	body := records.all()[0].body

	if body["CurrencyCode"] != "TL" {
		t.Fatalf("para birimi TL'ye düşmeli, gelen: %v", body["CurrencyCode"])
	}

	if body["Amount"] != float64(0) {
		t.Fatalf("tutar sıfıra düşmeli, gelen: %v", body["Amount"])
	}
}

func TestIadeSiparisNumarasiyla(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "Onaylandı", map[string]any{"ReferenceCode": "REF-1"})
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if !response.Success || response.RefundID != "REF-1" {
		t.Fatalf("beklenmeyen iade yanıtı: %+v", response)
	}

	sent := records.all()[0]

	if sent.path != "/Return" {
		t.Fatalf("beklenmeyen adres: %s", sent.path)
	}

	// 3D Secure ile alınan sipariş TDS_ önekiyle sorgulanır ve toplam
	// uzunluk 24 karakterdir.
	orderID, _ := sent.body["OrderId"].(string)

	if orderID != "TDS_000000000000ODMTEST1" || len(orderID) != orderIDTotalLength {
		t.Fatalf("sipariş numarası biçimi yanlış: %q (%d)", orderID, len(orderID))
	}

	if !strings.HasPrefix(orderID, orderID3DPrefix) {
		t.Fatalf("3D siparişi TDS_ önekiyle gitmeli: %q", orderID)
	}

	if sent.body["ReferenceCode"] != nil {
		t.Fatalf("referans kodu verilmediğinde alan boş kalmalı: %v", sent.body["ReferenceCode"])
	}
}

func TestIadeReferansKoduyla(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	for index, key := range []string{"ref_ret_num", "reference_code"} {
		_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
			PaymentID: "ODMTEST1",
			Metadata:  map[string]any{key: "16053403324500000000"},
		})
		if err != nil {
			t.Fatalf("%s ile iade başarısız: %v", key, err)
		}

		body := records.all()[index].body

		if body["ReferenceCode"] != "16053403324500000000" {
			t.Fatalf("%s taşınmadı: %v", key, body["ReferenceCode"])
		}

		// Referans kodu varsa sipariş numarası gönderilmez.
		if body["OrderId"] != nil {
			t.Fatalf("%s verildiğinde sipariş numarası boş kalmalı: %v", key, body["OrderId"])
		}

		expected := mac(testMerchant + testTerminal + "16053403324500000000" + testSecretKey)
		if body["MAC"] != expected {
			t.Fatalf("%s: MAC beklenen değerle uyuşmuyor", key)
		}
	}
}

func TestKismiIadeYalnizcaUcBoyutsuzIslemdeTutarTasir(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	// 3D akışında banka tutarı kendi kaydından okur.
	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	if _, ok := records.all()[0].body["Amount"]; ok {
		t.Fatal("3D iadesinde tutar gönderilmemeli")
	}

	_, err = gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Amount:    &amount,
		Metadata:  map[string]any{"payment_model": string(anadolupay.ModelNonSecure)},
	})
	if err != nil {
		t.Fatalf("iade başarısız: %v", err)
	}

	body := records.all()[1].body

	if body["Amount"] != float64(5000) || body["CurrencyCode"] != "TL" {
		t.Fatalf("3D'siz kısmi iadede tutar gönderilmeli: %v", body)
	}

	// 3D'siz sipariş TDS_ öneki almaz.
	orderID, _ := body["OrderId"].(string)
	if strings.HasPrefix(orderID, orderID3DPrefix) {
		t.Fatalf("3D'siz sipariş öneksiz gitmeli: %q", orderID)
	}
}

func TestIptalIstegi(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", map[string]any{"AuthCode": "S05229"})
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("iptal başarısız: %v", err)
	}

	// Referans kodu yoksa yetki kodu taşınır.
	if !response.Success || response.RefundID != "S05229" {
		t.Fatalf("beklenmeyen iptal yanıtı: %+v", response)
	}

	if records.all()[0].path != "/Reverse" {
		t.Fatalf("beklenmeyen adres: %s", records.all()[0].path)
	}
}

func TestIadeReddi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse("0127", "İade süresi geçti", nil)
	})

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODMTEST1"})
	if err != nil {
		t.Fatalf("red hata olarak dönmemeli: %v", err)
	}

	if response.Success || response.ErrorMessage != "İade süresi geçti" {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestIadeUzunSiparisNumarasi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	// TDS_ öneki dört karakter yediği için sınır 20'ye düşer.
	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: strings.Repeat("A", 21),
	})
	if err == nil || !strings.Contains(err.Error(), "en fazla 20 karakter") {
		t.Fatalf("uzun numara reddedilmeliydi: %v", err)
	}
}

func TestOnProvizyonKapama(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", map[string]any{"ReferenceCode": "REF-KAPAMA"})
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODMTEST1",
		Amount:  &amount,
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	if !response.Success || response.PaymentID != "REF-KAPAMA" {
		t.Fatalf("beklenmeyen kapama yanıtı: %+v", response)
	}

	sent := records.all()[0]

	if sent.path != "/Capture" {
		t.Fatalf("beklenmeyen adres: %s", sent.path)
	}

	if sent.body["Amount"] != float64(15000) || sent.body["CurrencyCode"] != "TL" {
		t.Fatalf("kapama tutarı yanlış: %v", sent.body)
	}

	// Kapamada sipariş numarası 20 karakterdir, TDS_ öneki almaz.
	if sent.body["OrderId"] != "000000000000ODMTEST1" {
		t.Fatalf("sipariş numarası biçimi yanlış: %v", sent.body["OrderId"])
	}
}

func TestOnProvizyonKapamaReferansKoduyla(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	_, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODMTEST1",
		Metadata: map[string]any{"reference_code": "REF-1"},
	})
	if err != nil {
		t.Fatalf("kapama başarısız: %v", err)
	}

	body := records.all()[0].body

	if body["ReferenceCode"] != "REF-1" || body["OrderId"] != nil {
		t.Fatalf("referans kodu kullanılmalı: %v", body)
	}

	// Tutar verilmediğinde sıfır gider; banka bloke tutarının tamamını
	// kapatır.
	if body["Amount"] != float64(0) {
		t.Fatalf("tutar sıfır gitmeli, gelen: %v", body["Amount"])
	}
}

func TestDurumSorgusu(t *testing.T) {
	cases := []struct {
		transactionType string
		status          anadolupay.OrderStatus
	}{
		{"Sale", anadolupay.StatusPaid},
		{"Auth", anadolupay.StatusPreAuthorized},
		{"Return", anadolupay.StatusRefunded},
		{"Reverse", anadolupay.StatusCancelled},
		{"Void", anadolupay.StatusCancelled},
	}

	for _, testCase := range cases {
		gateway, records := stub(t, func(string, map[string]any) map[string]any {
			return serviceResponse(successCode, "", map[string]any{
				"TransactionData": map[string]any{
					"TransactionType": testCase.transactionType,
					"Amount":          "19990",
					"ReferenceCode":   "REF-1",
					"TransactionDate": "2026-08-22 14:30:05",
				},
			})
		})

		response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
		if err != nil {
			t.Fatalf("%s: sorgu başarısız: %v", testCase.transactionType, err)
		}

		if !response.Found || response.Status != testCase.status {
			t.Fatalf("%s: durum %q olmalı, gelen %q", testCase.transactionType, testCase.status, response.Status)
		}

		if response.PaymentID != "REF-1" || response.TransactionTime != "2026-08-22 14:30:05" {
			t.Fatalf("%s: alanlar eşlenmedi: %+v", testCase.transactionType, response)
		}

		if response.Amount == nil || response.Amount.MinorUnits() != 19990 {
			t.Fatalf("%s: tutar eşlenmedi: %+v", testCase.transactionType, response.Amount)
		}

		sent := records.all()[0]

		if sent.path != "/TransactionInquiry" {
			t.Fatalf("beklenmeyen adres: %s", sent.path)
		}

		if sent.body["MACParams"] != "MerchantNo:TerminalNo" {
			t.Fatalf("MACParams yanlış: %v", sent.body["MACParams"])
		}

		if sent.body["MAC"] != mac(testMerchant+testTerminal+testSecretKey) {
			t.Fatal("sorgu MAC'i beklenen değerle uyuşmuyor")
		}
	}
}

func TestDurumSorgusuSonKaydiAlir(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", map[string]any{
			// Birden çok işlemde banka dizi döndürüyor; siparişin güncel
			// durumunu belirleyen son kayıttır.
			"TransactionData": []any{
				map[string]any{"TransactionType": "Sale", "Amount": "19990"},
				map[string]any{"TransactionType": "Return", "Amount": "19990"},
			},
		})
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if response.Status != anadolupay.StatusRefunded {
		t.Fatalf("son kayıt esas alınmalı, gelen: %s", response.Status)
	}
}

func TestDurumSorgusuBozukKayit(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", map[string]any{
			"TransactionData": []any{"gecersiz"},
		})
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	// Kayıt okunamadığında işlem tipi bilinmez; banka onay verdiği için
	// varsayılan ödendi olur ama tutar boş kalır.
	if !response.Found || response.Amount != nil {
		t.Fatalf("beklenmeyen yanıt: %+v", response)
	}
}

func TestDurumSorgusuBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse("0127", "Kayıt bulunamadı", nil)
	})

	response, err := gateway.Status(context.Background(), "ODMTEST1", nil)
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	if response.Found || response.Status != anadolupay.StatusUnknown {
		t.Fatalf("sipariş bulunmamalıydı: %+v", response)
	}
}

func TestDurumSorgusuOdemeModeliVerilebilir(t *testing.T) {
	gateway, records := stub(t, func(string, map[string]any) map[string]any {
		return serviceResponse(successCode, "", nil)
	})

	_, err := gateway.Status(context.Background(), "ODMTEST1", map[string]any{
		"payment_model": string(anadolupay.ModelNonSecure),
	})
	if err != nil {
		t.Fatalf("sorgu başarısız: %v", err)
	}

	orderID, _ := records.all()[0].body["OrderId"].(string)

	if strings.HasPrefix(orderID, orderID3DPrefix) {
		t.Fatalf("3D'siz sipariş öneksiz sorgulanmalı: %q", orderID)
	}

	if len(orderID) != orderIDTotalLength {
		t.Fatalf("sorgu numarası 24 karakter olmalı: %q", orderID)
	}
}

func TestIcIceAlanBulunamazsaBosGecer(t *testing.T) {
	// MACParams'ta bildirilen ad istekte yoksa boş dizgi olarak geçer;
	// hesabı bozmadan devam etmek bankanın davranışıdır.
	request := map[string]any{
		"MerchantNo": testMerchant,
		"Nested":     map[string]any{"Inner": "deger"},
	}

	if got := findNested(request, "Inner"); got != "deger" {
		t.Fatalf("iç içe alan bulunamadı: %q", got)
	}

	if got := findNested(request, "Yok"); got != "" {
		t.Fatalf("olmayan alan boş dönmeli, gelen: %q", got)
	}
}

func TestAgHatasiTasinir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()

	gateway, err := New(Config{
		MerchantID:    testMerchant,
		TerminalID:    testTerminal,
		PosNetID:      testPosNetID,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.Status(context.Background(), "ODMTEST1", nil)
	if !errors.Is(err, anadolupay.ErrTransport) {
		t.Fatalf("ErrTransport beklenirdi, gelen: %v", err)
	}
}
