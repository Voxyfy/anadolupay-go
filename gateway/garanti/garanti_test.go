package garanti

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

const (
	testMerchantID     = "7000679"
	testTerminalID     = "30691297"
	testUsername       = "PROVAUT"
	testPassword       = "123qweASD/"
	testRefundPassword = "RefundPass1"
	testSecretKey      = "12345678"
)

type capture struct {
	raw     []byte
	request map[string]any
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

func stub(t *testing.T, config Config, handler func(request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		request, _ := bankxml.Decode(raw, charset.UTF8)

		records.add(capture{raw: raw, request: request})

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(handler(request)))
	}))

	t.Cleanup(server.Close)

	config.MerchantID = testMerchantID
	config.TerminalID = testTerminalID
	config.Username = testUsername
	config.Password = testPassword
	config.SecretKey = testSecretKey
	config.PaymentAPIURL = server.URL
	config.HTTPClient = server.Client()

	if config.Gateway3DURL == "" {
		config.Gateway3DURL = "https://garanti.example/3d"
	}

	gateway, err := New(config)
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func newGateway(t *testing.T) *Gateway {
	t.Helper()

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://garanti.example/api",
		Gateway3DURL:  "https://garanti.example/3d",
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(199, "TRY"),
		OrderID:    "ODM-TEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer:   map[string]any{"email": "test@example.com"},
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4282209027132016",
			ExpireMonth: "08",
			ExpireYear:  "2027",
			CVV:         "358",
		},
	}
}

func upperHexSHA512(value string) string {
	sum := sha512.Sum512([]byte(value))

	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func upperHexSHA1(value string) string {
	sum := sha1.Sum([]byte(value))

	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://garanti.example",
	}

	fields := map[string]func(*Config){
		"MerchantID":    func(c *Config) { c.MerchantID = "" },
		"TerminalID":    func(c *Config) { c.TerminalID = "" },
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

// Tanınmayan bayi yerleşimi baştan reddedilmeli. Yazım hatası olan bir
// yol sessizce yanlış düğüm yaratır ve işlem 0809 ile reddedilir.
func TestNewTaninmayanBayiYerlesimi(t *testing.T) {
	_, err := New(Config{
		MerchantID:           testMerchantID,
		TerminalID:           testTerminalID,
		Username:             testUsername,
		Password:             testPassword,
		SecretKey:            testSecretKey,
		PaymentAPIURL:        "https://garanti.example",
		SubMerchantPlacement: "Terminal.SubMerchandID",
	})

	if err == nil {
		t.Fatal("tanınmayan yerleşim kabul edildi")
	}

	if !strings.Contains(err.Error(), "yerleşimi tanınmadı") {
		t.Errorf("hata mesajı nedeni söylemeli: %v", err)
	}
}

// securityData = sha1(şifre + terminalin dokuz haneye sıfır dolgulusu)
func TestSecurityData(t *testing.T) {
	gateway := newGateway(t)

	// 30691297 sekiz hane. Dokuza tamamlanmalı.
	if got := padTerminal(testTerminalID); got != "030691297" {
		t.Errorf("terminal dolgusu = %q, beklenen 030691297", got)
	}

	expected := upperHexSHA1(testPassword + "030691297")

	if got := gateway.securityData(typeSales); got != expected {
		t.Errorf("securityData = %q, beklenen %q", got, expected)
	}
}

// İptal ve iade işlemlerinde normal şifre yerine iade şifresi
// kullanılır. Atlanırsa yalnızca iade/iptal imza hatası verir. Satış
// çalıştığı için sorun üretime kadar görünmez.
func TestSecurityDataIadeSifresi(t *testing.T) {
	gateway, err := New(Config{
		MerchantID:     testMerchantID,
		TerminalID:     testTerminalID,
		Username:       testUsername,
		Password:       testPassword,
		RefundPassword: testRefundPassword,
		SecretKey:      testSecretKey,
		PaymentAPIURL:  "https://garanti.example",
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	sales := gateway.securityData(typeSales)
	refund := gateway.securityData(typeRefund)
	void := gateway.securityData(typeVoid)

	if sales == refund {
		t.Error("iade imzası satış şifresiyle hesaplanıyor")
	}

	if refund != void {
		t.Error("iptal ve iade aynı şifreyi kullanmalı")
	}

	if refund != upperHexSHA1(testRefundPassword+"030691297") {
		t.Error("iade securityData'sı beklenen değeri üretmiyor")
	}
}

// İade şifresi verilmezse normal şifreye düşülür.
func TestIadeSifresiVarsayilani(t *testing.T) {
	gateway := newGateway(t)

	if gateway.securityData(typeRefund) != gateway.securityData(typeSales) {
		t.Error("iade şifresi verilmediğinde normal şifreye düşülmeli")
	}
}

func TestCreatePayment3DForm(t *testing.T) {
	gateway := newGateway(t)

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || !response.RequiresForm() {
		t.Fatalf("form döndürmeliydi: %+v", response)
	}

	fields := response.FormFields

	expected := map[string]string{
		"secure3dsecuritylevel": "3D",
		"mode":                  "PROD",
		"apiversion":            apiVersion,
		"terminalprovuserid":    testUsername,
		"terminaluserid":        testUsername,
		"terminalmerchantid":    testMerchantID,
		"terminalid":            testTerminalID,
		"txntype":               "sales",
		// Garanti tutarı kuruş cinsinden tam sayı bekler. 1,99 TL => 199.
		"txnamount":           "199",
		"txncurrencycode":     "949",
		"txninstallmentcount": "",
		"orderid":             "ODM-TEST1",
		"successurl":          "https://magaza.example/basarili",
		"errorurl":            "https://magaza.example/basarisiz",
		"customeripaddress":   "10.0.0.1",
		"cardnumber":          "4282209027132016",
		"cardexpiredatemonth": "08",
		"cardexpiredateyear":  "27",
		"cardcvv2":            "358",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, fields[key], want)
		}
	}

	// İmza sabit sıralı alanlardan hesaplanır.
	securityData := upperHexSHA1(testPassword + "030691297")
	want := upperHexSHA512(
		testTerminalID + "ODM-TEST1" + "199" + "949" +
			"https://magaza.example/basarili" + "https://magaza.example/basarisiz" +
			"sales" + "" + testSecretKey + securityData,
	)

	if fields["secure3dhash"] != want {
		t.Errorf("3D imzası uyuşmuyor:\n alınan:   %s\n beklenen: %s", fields["secure3dhash"], want)
	}

	// Bayi kodu tanımlı değilse alan hiç gönderilmez.
	if _, ok := fields["submerchantid"]; ok {
		t.Error("bayi kodu tanımsızken alan gönderildi")
	}
}

func TestCreatePayment3DPay(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Model = anadolupay.Model3DPay

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["secure3dsecuritylevel"] != "3D_PAY" {
		t.Errorf("güvenlik seviyesi = %q", response.FormFields["secure3dsecuritylevel"])
	}
}

func TestCreatePaymentTaksitVeOnProvizyon(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Installment = 6

	response, err := gateway.PreAuthorize(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["txninstallmentcount"] != "6" {
		t.Errorf("taksit = %q", response.FormFields["txninstallmentcount"])
	}

	if response.FormFields["txntype"] != "preauth" {
		t.Errorf("işlem tipi = %q, beklenen preauth", response.FormFields["txntype"])
	}
}

func TestTestModu(t *testing.T) {
	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://garanti.example",
		Gateway3DURL:  "https://garanti.example/3d",
		TestMode:      true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	response, err := gateway.CreatePayment(context.Background(), payment())
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["mode"] != "TEST" {
		t.Errorf("mod = %q, beklenen TEST", response.FormFields["mode"])
	}
}

// Bayi kodu varsayılan olarak Terminal düğümüne yazılır. B2B dokümanı
// yerini böyle tanımlıyor.
func TestBayiKoduTerminalDuguemunde(t *testing.T) {
	gateway, captured := stub(t, Config{SubMerchantID: "BAYI001"}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN1</RetrefNum></Transaction></GVPSResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0].request

	terminalNode, ok := request["Terminal"].(map[string]any)
	if !ok {
		t.Fatalf("Terminal düğümü yok: %v", request)
	}

	if terminalNode["SubMerchantID"] != "BAYI001" {
		t.Errorf("bayi kodu Terminal düğümünde değil: %v", terminalNode)
	}

	if _, ok := request["SubMerchantID"]; ok {
		t.Error("bayi kodu köke de yazıldı")
	}
}

func TestBayiKoduKokte(t *testing.T) {
	gateway, captured := stub(t, Config{
		SubMerchantID:        "BAYI001",
		SubMerchantPlacement: SubMerchantAtRoot,
	}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	request := captured.all()[0].request

	if request["SubMerchantID"] != "BAYI001" {
		t.Errorf("bayi kodu kökte değil: %v", request)
	}

	terminalNode, _ := request["Terminal"].(map[string]any)
	if _, ok := terminalNode["SubMerchantID"]; ok {
		t.Error("bayi kodu Terminal düğümüne de yazıldı")
	}
}

// Bayi kodunun eklenmesi imzayı değiştirmemeli. İmza sabit beş alan
// üzerinden hesaplanıyor.
func TestBayiKoduImzayiEtkilemez(t *testing.T) {
	withSub, captured := stub(t, Config{SubMerchantID: "BAYI001"}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	without, captured2 := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := withSub.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, err := without.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	first, _ := captured.all()[0].request["Terminal"].(map[string]any)
	second, _ := captured2.all()[0].request["Terminal"].(map[string]any)

	if first["HashData"] != second["HashData"] {
		t.Error("bayi kodu imzayı değiştirdi")
	}
}

// 3D_PAY modelinde provizyonu banka form gönderiminden tamamladığı için
// bayi kodu formda da gerekiyor.
func TestBayiKodu3DPayFormunda(t *testing.T) {
	gateway, _ := stub(t, Config{SubMerchantID: "BAYI001"}, func(request map[string]any) string {
		return ""
	})

	data := payment()
	data.Model = anadolupay.Model3DPay

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["submerchantid"] != "BAYI001" {
		t.Errorf("bayi kodu formda yok: %v", response.FormFields)
	}
}

func TestNonSecurePayment(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN1</RetrefNum></Transaction></GVPSResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "RRN1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	cardNode, ok := request["Card"].(map[string]any)
	if !ok {
		t.Fatalf("Card düğümü yok: %v", request)
	}

	// Garanti son kullanma tarihini ayraçsız bekler.
	if cardNode["ExpireDate"] != "0827" {
		t.Errorf("son kullanma = %v, beklenen 0827", cardNode["ExpireDate"])
	}

	transactionNode, _ := request["Transaction"].(map[string]any)

	if transactionNode["Amount"] != "199" {
		t.Errorf("tutar = %v, beklenen 199 kuruş", transactionNode["Amount"])
	}

	if transactionNode["MotoInd"] != motoInd {
		t.Errorf("MotoInd = %v", transactionNode["MotoInd"])
	}

	// XML imzası beş alan üzerinden hesaplanır.
	terminalNode, _ := request["Terminal"].(map[string]any)
	securityData := upperHexSHA1(testPassword + "030691297")
	want := upperHexSHA512("ODM-TEST1" + testTerminalID + "4282209027132016" + "199" + "949" + securityData)

	if terminalNode["HashData"] != want {
		t.Errorf("XML imzası uyuşmuyor:\n alınan:   %v\n beklenen: %s", terminalNode["HashData"], want)
	}
}

func TestNonSecureReddi(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>51</Code><ErrorMsg>Yetersiz bakiye</ErrorMsg></Response></Transaction></GVPSResponse>`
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

	if response.ErrorMessage != "Yetersiz bakiye" || response.ErrorCode != "51" {
		t.Errorf("hata bilgisi eşlenmedi: %+v", response)
	}
}

// callbackPayload, imzası geçerli bir 3D dönüşü üretir.
func callbackPayload(fields map[string]any) map[string]any {
	payload := map[string]any{
		"orderid":               "ODM-TEST1",
		"mdstatus":              "1",
		"txnamount":             "199",
		"txncurrencycode":       "949",
		"txntype":               "sales",
		"txninstallmentcount":   "",
		"customeripaddress":     "10.0.0.1",
		"md":                    "MD-DEGER",
		"xid":                   "XID-DEGER",
		"eci":                   "05",
		"cavv":                  "CAVV-DEGER",
		"secure3dsecuritylevel": "3D",
	}

	for key, value := range fields {
		payload[key] = value
	}

	// Garanti imzaya giren alan adlarını hashparams alanında bildirir.
	if _, ok := payload["procreturncode"]; !ok {
		payload["procreturncode"] = "00"
	}
	params := "orderid:txnamount:txncurrencycode:mdstatus:procreturncode"
	payload["hashparams"] = params

	values := ""
	for _, field := range strings.Split(params, ":") {
		values += anadolupay.StringValue(payload[field])
	}

	payload["hash"] = upperHexSHA512(values + testSecretKey)

	return payload
}

func TestVerify3DSecureProvizyonIster(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN9</RetrefNum></Transaction></GVPSResponse>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(nil),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "RRN9" {
		t.Fatalf("doğrulama başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	transactionNode, _ := request["Transaction"].(map[string]any)

	if transactionNode["CardholderPresentCode"] != cardholderPresent3D {
		t.Errorf("kart sahibi kodu = %v, beklenen %s", transactionNode["CardholderPresentCode"], cardholderPresent3D)
	}

	secure, ok := transactionNode["Secure3D"].(map[string]any)
	if !ok {
		t.Fatalf("Secure3D düğümü yok: %v", transactionNode)
	}

	if secure["AuthenticationCode"] != "CAVV-DEGER" || secure["Md"] != "MD-DEGER" ||
		secure["TxnID"] != "XID-DEGER" || secure["SecurityLevel"] != "05" {
		t.Errorf("3D doğrulama alanları eksik: %v", secure)
	}
}

// 3D Pay modelinde banka provizyonu form gönderiminden tamamlar. Ek
// istek atılmamalı.
func TestVerify3DPayProvizyonIstemez(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(map[string]any{
			"secure3dsecuritylevel": "3D_PAY",
			"procreturncode":        "00",
			"transid":               "TRX5",
		}),
		Order: map[string]any{"payment_model": anadolupay.Model3DPay},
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

// Garanti'de mdstatus 1-4 arası başarılı sayılır. 2-4 yarı güvenli
// akışlardır.
func TestVerifyMdStatus(t *testing.T) {
	for _, mdStatus := range []string{"1", "2", "3", "4"} {
		gateway, captured := stub(t, Config{}, func(request map[string]any) string {
			return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"mdstatus": mdStatus}),
		})
		if err != nil {
			t.Fatalf("mdstatus %q: beklenmeyen hata: %v", mdStatus, err)
		}

		if !response.Success {
			t.Errorf("mdstatus %q başarılı sayılmalıydı", mdStatus)
		}

		if len(captured.all()) != 1 {
			t.Errorf("mdstatus %q için provizyon isteği atılmadı", mdStatus)
		}
	}

	for _, mdStatus := range []string{"0", "5", "7", ""} {
		gateway, captured := stub(t, Config{}, func(request map[string]any) string {
			return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"mdstatus": mdStatus}),
		})
		if err != nil {
			t.Fatalf("mdstatus %q: beklenmeyen hata: %v", mdStatus, err)
		}

		if response.Success {
			t.Errorf("mdstatus %q başarılı sayıldı", mdStatus)
		}

		if len(captured.all()) != 0 {
			t.Errorf("mdstatus %q için provizyon isteği atıldı", mdStatus)
		}
	}
}

func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	payload := callbackPayload(nil)
	payload["hash"] = "BOZUK"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}
}

// hashparams gelmezse imza hesaplanamaz.
func TestVerifyHashParamsEksik(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return ""
	})

	payload := callbackPayload(nil)
	delete(payload, "hashparams")

	if _, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload}); !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}
}

// İade referansı olmadan istek atılmamalı. Banka iadeyi orijinal
// işlemin referansıyla eşliyor.
func TestRefundReferansZorunlu(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return ""
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODM-TEST1"})
	if err == nil {
		t.Fatal("referans olmadan hata beklendi")
	}

	if !strings.Contains(err.Error(), "ref_ret_num") {
		t.Errorf("hata mesajı eksik alanı söylemeli: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("referans yokken istek atıldı")
	}
}

func TestRefundVeCancel(t *testing.T) {
	gateway, captured := stub(t, Config{RefundPassword: testRefundPassword}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>REV1</RetrefNum></Transaction></GVPSResponse>`
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	refund, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODM-TEST1",
		Amount:    &amount,
		Metadata:  map[string]any{"ref_ret_num": "RRN-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success || refund.RefundID != "REV1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	cancel, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODM-TEST1",
		Metadata:  map[string]any{"ref_ret_num": "RRN-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !cancel.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", cancel)
	}

	requests := captured.all()

	refundTransaction, _ := requests[0].request["Transaction"].(map[string]any)
	cancelTransaction, _ := requests[1].request["Transaction"].(map[string]any)

	if refundTransaction["Type"] != typeRefund {
		t.Errorf("iade tipi = %v", refundTransaction["Type"])
	}

	if cancelTransaction["Type"] != typeVoid {
		t.Errorf("iptal tipi = %v", cancelTransaction["Type"])
	}

	if refundTransaction["OriginalRetrefNum"] != "RRN-ORIJINAL" {
		t.Errorf("orijinal referans = %v", refundTransaction["OriginalRetrefNum"])
	}

	if refundTransaction["Amount"] != "5000" {
		t.Errorf("iade tutarı = %v", refundTransaction["Amount"])
	}

	// Tutar verilmezse Garanti sabit bir kuruş bekler.
	if cancelTransaction["Amount"] != "1" {
		t.Errorf("tutarsız iptalde tutar = %v, beklenen 1", cancelTransaction["Amount"])
	}

	// İade imzası iade şifresiyle hesaplanmalı.
	terminalNode, _ := requests[0].request["Terminal"].(map[string]any)
	securityData := upperHexSHA1(testRefundPassword + "030691297")
	want := upperHexSHA512("ODM-TEST1" + testTerminalID + "" + "5000" + "949" + securityData)

	if terminalNode["HashData"] != want {
		t.Error("iade imzası iade şifresiyle hesaplanmadı")
	}
}

func TestCaptureReferansZorunlu(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return ""
	})

	if _, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID: "ODM-TEST1",
	}); err == nil {
		t.Fatal("referans olmadan hata beklendi")
	}
}

func TestCapture(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>CAP1</RetrefNum></Transaction></GVPSResponse>`
	})

	amount := anadolupay.FromMinorUnits(150, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODM-TEST1",
		Amount:   &amount,
		Metadata: map[string]any{"ref_ret_num": "RRN-ORIJINAL"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "CAP1" {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	transactionNode, _ := captured.all()[0].request["Transaction"].(map[string]any)

	if transactionNode["Type"] != typePostAuth {
		t.Errorf("işlem tipi = %v", transactionNode["Type"])
	}

	// Kapama isteğinde taksit ve MotoInd alanları gönderilmez.
	if _, ok := transactionNode["InstallmentCnt"]; ok {
		t.Error("kapama isteğinde taksit alanı gönderildi")
	}
}

func TestStatus(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse>
	<Transaction><Response><Code>00</Code></Response></Transaction>
	<Order>
		<OrderInqResult>
			<Status>APPROVED</Status>
			<AuthAmount>199</AuthAmount>
			<PreAuthAmount>0</PreAuthAmount>
			<InstallmentCnt>6</InstallmentCnt>
			<RetrefNum>RRN1</RetrefNum>
			<ProvDate>2026-08-22 13:45:30</ProvDate>
			<CardNumberMasked>428220****2016</CardNumberMasked>
		</OrderInqResult>
	</Order>
</GVPSResponse>`
	})

	response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	// Garanti tutarları kuruş cinsinden döndürür.
	if response.Amount == nil || response.Amount.MinorUnits() != 199 {
		t.Errorf("tutar = %v, beklenen 199 kuruş", response.Amount)
	}

	if response.Installment != 6 || response.PaymentID != "RRN1" {
		t.Errorf("alanlar eşlenmedi: %+v", response)
	}

	if response.MaskedCardNumber != "428220****2016" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}

	transactionNode, _ := captured.all()[0].request["Transaction"].(map[string]any)

	if transactionNode["Type"] != typeOrderInq {
		t.Errorf("işlem tipi = %v", transactionNode["Type"])
	}

	// Garanti sorgu isteğinde de tutar alanını zorunlu tutuyor.
	if transactionNode["Amount"] != "1" {
		t.Errorf("sorgu tutarı = %v, beklenen 1", transactionNode["Amount"])
	}
}

// Ön provizyonda tahsil tutarı sıfır gelir. Gerçek tutar PreAuthAmount
// alanındadır.
func TestStatusOnProvizyonTutari(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse>
	<Transaction><Response><Code>00</Code></Response></Transaction>
	<Order><OrderInqResult>
		<Status>WAITINGPOSTAUTH</Status>
		<AuthAmount>0</AuthAmount>
		<PreAuthAmount>19900</PreAuthAmount>
	</OrderInqResult></Order>
</GVPSResponse>`
	})

	response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.IsPreAuthorized() {
		t.Errorf("durum ön provizyon olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 19900 {
		t.Errorf("tutar = %v, beklenen 19900 kuruş", response.Amount)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"APPROVED":        anadolupay.StatusPaid,
		"VOID":            anadolupay.StatusCancelled,
		"CANCELLED":       anadolupay.StatusCancelled,
		"REFUNDED":        anadolupay.StatusRefunded,
		"DECLINED":        anadolupay.StatusFailed,
		"ERROR":           anadolupay.StatusFailed,
		"WAITINGPOSTAUTH": anadolupay.StatusPreAuthorized,
		"BILINMEYEN":      anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, Config{}, func(request map[string]any) string {
			return `<GVPSResponse>
	<Transaction><Response><Code>00</Code></Response></Transaction>
	<Order><OrderInqResult><Status>` + code + `</Status></OrderInqResult></Order>
</GVPSResponse>`
		})

		response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("Status %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>99</Code><ErrorMsg>Kayıt bulunamadı</ErrorMsg></Response></Transaction></GVPSResponse>`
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
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse>
	<Transaction>
		<Response><Code>00</Code></Response>
		<BINList><BINInfo>
			<BankName>Garanti BBVA</BankName>
			<CardType>C</CardType>
			<CardBrand>BONUS</CardBrand>
		</BINInfo></BINList>
	</Transaction>
</GVPSResponse>`
	})

	response, err := gateway.BinLookup(context.Background(), "428220", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsCredit() {
		t.Fatalf("kredi kartı olarak tanınmalıydı: %+v", response)
	}

	if response.BankName != "Garanti BBVA" || response.Brand != "bonus" {
		t.Errorf("alanlar eşlenmedi: %+v", response)
	}

	request := captured.all()[0].request

	// BIN sorgusu farklı bir sürüm alanı bekler.
	if request["Version"] != binAPIVersion {
		t.Errorf("sürüm = %v, beklenen %s", request["Version"], binAPIVersion)
	}

	transactionNode, _ := request["Transaction"].(map[string]any)
	inq, ok := transactionNode["BINInq"].(map[string]any)
	if !ok {
		t.Fatalf("BINInq düğümü yok: %v", transactionNode)
	}

	if inq["BINNum"] != "428220" || inq["Group"] != "A" || inq["CardType"] != "A" {
		t.Errorf("BIN sorgu alanları yanlış: %v", inq)
	}
}

// Banka BIN bilgisini liste olarak da döndürebiliyor.
func TestBinLookupListeYanit(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse>
	<Transaction>
		<Response><Code>00</Code></Response>
		<BINList>
			<BINInfo><BankName>Banka A</BankName><CardType>D</CardType></BINInfo>
			<BINInfo><BankName>Banka B</BankName><CardType>C</CardType></BINInfo>
		</BINList>
	</Transaction>
</GVPSResponse>`
	})

	response, err := gateway.BinLookup(context.Background(), "428220", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.BankName != "Banka A" || !response.IsDebit() {
		t.Errorf("listenin ilk kaydı okunmalıydı: %+v", response)
	}
}

func TestBinLookupBulunamadi(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>99</Code></Response></Transaction></GVPSResponse>`
	})

	response, err := gateway.BinLookup(context.Background(), "000000", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found {
		t.Error("tanınmayan BIN için Found false olmalı")
	}
}

func TestOrderHistory(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction><Order><OrderHistInqResult>kayıtlar</OrderHistInqResult></Order></GVPSResponse>`
	})

	history, err := gateway.OrderHistory(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["Order"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	transactionNode, _ := captured.all()[0].request["Transaction"].(map[string]any)

	if transactionNode["Type"] != typeHistory {
		t.Errorf("işlem tipi = %v", transactionNode["Type"])
	}
}

// Garanti yıllık tekrar desteklemiyor.
func TestTekrarlayanOdeme(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     1,
			Frequency:    anadolupay.FrequencyMonth,
			PaymentCount: 12,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	block, ok := captured.all()[0].request["Recurring"].(map[string]any)
	if !ok {
		t.Fatalf("Recurring düğümü yok: %v", captured.all()[0].request)
	}

	if block["FrequencyType"] != "M" || block["TotalPaymentNum"] != "12" || block["Type"] != "R" {
		t.Errorf("plan alanları yanlış: %v", block)
	}
}

func TestYillikTekrarDesteklenmiyor(t *testing.T) {
	gateway := newGateway(t)

	frequencies := gateway.SupportedRecurringFrequencies()

	for _, frequency := range frequencies {
		if frequency == anadolupay.FrequencyYear {
			t.Error("yıllık tekrar desteklenir olarak bildirildi")
		}
	}

	if len(frequencies) != 3 {
		t.Errorf("frekans sayısı = %d, beklenen 3: %v", len(frequencies), frequencies)
	}

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     1,
			Frequency:    anadolupay.FrequencyYear,
			PaymentCount: 3,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("yıllık tekrar için hata beklendi")
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	if _, err := gateway.Status(context.Background(), "ODM-TEST1", nil); !errors.Is(err, anadolupay.ErrGatewayHTTP) {
		t.Fatalf("ErrGatewayHTTP beklendi: %v", err)
	}
}
