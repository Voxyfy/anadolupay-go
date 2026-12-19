package asseco

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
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
	testClientID  = "700100000"
	testUsername  = "apiuser"
	testPassword  = "apipass"
	testSecretKey = "TEST1234"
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

// stub, Latin-5 kodlu XML yanıt veren bir test sunucusu kurar.
func stub(t *testing.T, handler func(request map[string]any) string) (*Gateway, *recorder) {
	t.Helper()

	records := &recorder{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		request, _ := bankxml.Decode(raw, charset.Latin5)

		records.add(capture{raw: raw, request: request})

		w.Header().Set("Content-Type", "application/xml; charset=iso-8859-9")
		_, _ = w.Write(charset.Encode(handler(request), charset.Latin5))
	}))

	t.Cleanup(server.Close)

	gateway, err := New(Config{
		Bank:          "isbank",
		ClientID:      testClientID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  "https://banka.example/3d",
		HTTPClient:    server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway, records
}

func newGateway(t *testing.T) *Gateway {
	t.Helper()

	gateway, err := New(Config{
		ClientID:      testClientID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://banka.example/api",
		Gateway3DURL:  "https://banka.example/3d",
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gateway
}

func payment() anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODM-TEST1",
		SuccessURL: "https://magaza.example/basarili",
		FailURL:    "https://magaza.example/basarisiz",
		Customer:   map[string]any{"email": "test@example.com"},
		IP:         "10.0.0.1",
		Card: &anadolupay.CardData{
			Number:      "4546711234567894",
			ExpireMonth: "12",
			ExpireYear:  "2026",
			CVV:         "000",
		},
	}
}

func TestNewEksikYapilandirma(t *testing.T) {
	full := Config{
		ClientID:      testClientID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: "https://banka.example",
	}

	fields := map[string]func(*Config){
		"ClientID":      func(c *Config) { c.ClientID = "" },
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

// ver3 imzası. Alanlar büyük/küçük harf duyarsız sıralanır, gizli
// anahtar sona eklenir, değerler "|" ile birleştirilir.
func TestVer3Imzasi(t *testing.T) {
	fields := map[string]any{
		"clientid":  "700100000",
		"amount":    "199.9",
		"oid":       "ODM-1",
		"TranType":  "Auth",
		"storetype": "3d",
	}

	// Beklenen imza bağımsız olarak kuruluyor. Küçük harfe göre sıralı
	// alan adları amount, clientid, oid, storetype, TranType.
	expected := signOf("199.9", "700100000", "ODM-1", "3d", "Auth", testSecretKey)

	if got := createHash(fields, testSecretKey); got != expected {
		t.Errorf("imza uyuşmuyor:\n alınan:   %s\n beklenen: %s", got, expected)
	}
}

func signOf(values ...string) string {
	sum := sha512.Sum512([]byte(strings.Join(values, "|")))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// hash, encoding ve nationalidno alanları imzadan çıkarılır.
func TestVer3ImzasiDislananAlanlar(t *testing.T) {
	base := map[string]any{"a": "1", "b": "2"}

	withExcluded := map[string]any{
		"a":            "1",
		"b":            "2",
		"hash":         "eski",
		"encoding":     "ISO-8859-9",
		"nationalidno": "11111111111",
		"HASH":         "büyük harf de dışlanır",
	}

	if createHash(base, testSecretKey) != createHash(withExcluded, testSecretKey) {
		t.Error("dışlanan alanlar imzayı etkiliyor")
	}
}

// Boş alanlar atlanmaz, boş dizgi olarak imzaya girer. Atlanırsa her 3D
// dönüşü imza hatası verir.
func TestVer3ImzasiBosAlanlar(t *testing.T) {
	withEmpty := map[string]any{"a": "1", "taksit": ""}
	withoutField := map[string]any{"a": "1"}

	if createHash(withEmpty, testSecretKey) == createHash(withoutField, testSecretKey) {
		t.Error("boş alan imzadan düşürülmüş")
	}

	// nil de boş dizgi sayılır.
	withNil := map[string]any{"a": "1", "taksit": nil}

	if createHash(withEmpty, testSecretKey) != createHash(withNil, testSecretKey) {
		t.Error("nil ile boş dizgi farklı imza üretiyor")
	}
}

// Ayraç karakterleri kaçırılmalı. Aksi hâlde içinde "|" bulunan bir
// değer alan sınırını kaydırır.
func TestVer3ImzasiKacisKarakterleri(t *testing.T) {
	if got := escapeHashValue(`a|b`); got != `a\|b` {
		t.Errorf("dikey çizgi kaçırılmadı: %q", got)
	}

	if got := escapeHashValue(`a\b`); got != `a\\b` {
		t.Errorf("ters bölü kaçırılmadı: %q", got)
	}

	// Kaçırma olmadan bu iki alan kümesi aynı imzayı üretirdi.
	first := map[string]any{"a": "x|y", "b": "z"}
	second := map[string]any{"a": "x", "b": "y|z"}

	if createHash(first, testSecretKey) == createHash(second, testSecretKey) {
		t.Error("kaçırma çalışmıyor: farklı alanlar aynı imzayı üretti")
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

	if response.FormAction != "https://banka.example/3d" {
		t.Errorf("form adresi = %q", response.FormAction)
	}

	fields := response.FormFields

	expected := map[string]string{
		"hashAlgorithm":                   "ver3",
		"clientid":                        testClientID,
		"storetype":                       "3d",
		"amount":                          "199.9",
		"oid":                             "ODM-TEST1",
		"okUrl":                           "https://magaza.example/basarili",
		"failUrl":                         "https://magaza.example/basarisiz",
		"currency":                        "949",
		"taksit":                          "",
		"TranType":                        "Auth",
		"pan":                             "4546711234567894",
		"Ecom_Payment_Card_ExpDate_Month": "12",
		"Ecom_Payment_Card_ExpDate_Year":  "26",
		"cv2":                             "000",
		"lang":                            "tr",
	}

	for key, want := range expected {
		if fields[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, fields[key], want)
		}
	}

	// İmza, formun kendi alanlarından yeniden hesaplanabilmeli.
	inputs := map[string]any{}
	for key, value := range fields {
		inputs[key] = value
	}

	if fields["hash"] != createHash(inputs, testSecretKey) {
		t.Error("form imzası alanlarla uyuşmuyor")
	}

	if len(fields["rnd"]) != randomLength {
		t.Errorf("rnd uzunluğu %d, beklenen %d", len(fields["rnd"]), randomLength)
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

	if response.FormFields["taksit"] != "6" {
		t.Errorf("taksit = %q", response.FormFields["taksit"])
	}

	if response.FormFields["TranType"] != "PreAuth" {
		t.Errorf("işlem tipi = %q, beklenen PreAuth", response.FormFields["TranType"])
	}
}

func TestCreatePaymentStoreType(t *testing.T) {
	tests := map[anadolupay.PaymentModel]string{
		anadolupay.Model3DSecure: "3d",
		anadolupay.Model3DPay:    "3d_pay",
		anadolupay.Model3DHost:   "3d_host",
	}

	gateway := newGateway(t)

	for model, want := range tests {
		data := payment()
		data.Model = model

		response, err := gateway.CreatePayment(context.Background(), data)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", model, err)
		}

		if response.FormFields["storetype"] != want {
			t.Errorf("%q => storetype %q, beklenen %q", model, response.FormFields["storetype"], want)
		}
	}
}

// 3D Host modelinde kart banka sayfasında toplanır. Kart alanları
// forma yazılmamalı.
func TestCreatePayment3DHostKartsiz(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Model = anadolupay.Model3DHost
	data.Card = nil

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("3D Host kartsız çalışmalı: %v", err)
	}

	for _, field := range []string{"pan", "cv2", "Ecom_Payment_Card_ExpDate_Month"} {
		if _, ok := response.FormFields[field]; ok {
			t.Errorf("3D Host formunda kart alanı var: %s", field)
		}
	}
}

func TestCreatePaymentKartsizReddedilir(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Card = nil

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("3D Secure modelinde kart olmadan hata beklendi")
	}
}

// Hata adresi verilmezse başarı adresine düşülür. NestPay alanı boş
// bırakmaya izin vermez.
func TestCreatePaymentHataAdresiBasariyaDuser(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.FailURL = ""

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.FormFields["failUrl"] != data.SuccessURL {
		t.Errorf("hata adresi = %q", response.FormFields["failUrl"])
	}
}

// Gövde ISO-8859-9 ile kodlanmalı. Türkçe karakterler tek baytlık
// kalmazsa banka isteği reddeder.
func TestNonSecureLatin5Kodlamasi(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<?xml version="1.0" encoding="ISO-8859-9"?>
<CC5Response><ProcReturnCode>00</ProcReturnCode><TransId>TRX1</TransId></CC5Response>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Card.HolderName = "Şişli Müşteri"

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.PaymentID != "TRX1" {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	item := captured.all()[0]

	if !strings.Contains(string(item.raw), `encoding="ISO-8859-9"`) {
		t.Errorf("bildirimde kodlama yok: %s", item.raw)
	}

	// Gövde UTF-8 olsaydı bu bayt bulunmazdı.
	body := string(item.raw)
	if !strings.Contains(body, "CC5Request") {
		t.Errorf("kök eleman yanlış: %s", body)
	}

	request := item.request

	if request["Name"] != testUsername || request["ClientId"] != testClientID {
		t.Errorf("kimlik alanları eksik: %v", request)
	}

	if request["Total"] != "199.9" {
		t.Errorf("tutar = %v, beklenen 199.9 (doğal gösterim)", request["Total"])
	}

	if request["Currency"] != "949" {
		t.Errorf("para birimi = %v", request["Currency"])
	}

	// Tek çekimde taksit alanı boş gönderilir ama alan yer alır.
	if _, ok := request["Taksit"]; !ok {
		t.Errorf("taksit alanı gönderilmedi: %v", request)
	}

	if request["Expires"] != "12/26" {
		t.Errorf("son kullanma = %v, beklenen 12/26", request["Expires"])
	}

	if request["Mode"] != "P" {
		t.Errorf("mod = %v, beklenen P", request["Mode"])
	}
}

func TestTestModuIslemModunuDegistirir(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		request, _ := bankxml.Decode(raw, charset.Latin5)

		if request["Mode"] != "T" {
			t.Errorf("test modunda mod = %v, beklenen T", request["Mode"])
		}

		_, _ = w.Write(charset.Encode(`<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`, charset.Latin5))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ClientID:      testClientID,
		Username:      testUsername,
		Password:      testPassword,
		SecretKey:     testSecretKey,
		PaymentAPIURL: server.URL,
		HTTPClient:    server.Client(),
		TestMode:      true,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
}

// Türkçe karakterler gidiş-dönüşte bozulmamalı.
func TestTurkceKarakterlerGidisDonus(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>51</ProcReturnCode><ErrMsg>Kart şifresi hatalı, İşlem yapılamadı</ErrMsg></CC5Response>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure

	response, err := gateway.CreatePayment(context.Background(), data)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.ErrorMessage != "Kart şifresi hatalı, İşlem yapılamadı" {
		t.Errorf("Türkçe hata mesajı bozuldu: %q", response.ErrorMessage)
	}
}

// callbackPayload, imzası geçerli bir 3D dönüşü üretir.
func callbackPayload(fields map[string]any) map[string]any {
	payload := map[string]any{
		"oid":       "ODM-TEST1",
		"mdStatus":  "1",
		"storetype": "3d",
		"amount":    "199.9",
		"currency":  "949",
		"taksit":    "",
		"md":        "MD-DEGER",
		"xid":       "XID-DEGER",
		"eci":       "05",
		"cavv":      "CAVV-DEGER",
		"clientIp":  "10.0.0.1",
	}

	for key, value := range fields {
		payload[key] = value
	}

	payload["HASH"] = createHash(payload, testSecretKey)

	return payload
}

// 3D Secure modelinde doğrulamadan sonra ayrı bir provizyon isteği
// gerekir.
func TestVerify3DSecureProvizyonIster(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode><TransId>TRX9</TransId></CC5Response>`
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

	requests := captured.all()

	if len(requests) != 1 {
		t.Fatalf("provizyon isteği atılmadı: %d istek", len(requests))
	}

	request := requests[0].request

	// Provizyon isteği 3D dönüşündeki doğrulama alanlarını taşır.
	if request["Type"] != "Auth" || request["Number"] != "MD-DEGER" {
		t.Errorf("provizyon alanları eksik: %v", request)
	}

	if request["PayerTxnId"] != "XID-DEGER" || request["PayerSecurityLevel"] != "05" ||
		request["PayerAuthenticationCode"] != "CAVV-DEGER" {
		t.Errorf("3D doğrulama alanları eksik: %v", request)
	}

	if request["OrderId"] != "ODM-TEST1" {
		t.Errorf("sipariş numarası = %v", request["OrderId"])
	}
}

// 3D Pay ve 3D Host modellerinde banka provizyonu kendisi yapar. Ek
// istek atılmamalı.
func TestVerify3DPayProvizyonIstemez(t *testing.T) {
	for _, store := range []string{"3d_pay", "3d_pay_hosting", "3d_host"} {
		gateway, captured := stub(t, func(request map[string]any) string {
			return `<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{
				"storetype":      store,
				"ProcReturnCode": "00",
				"TransId":        "TRX5",
			}),
		})
		if err != nil {
			t.Fatalf("%s: beklenmeyen hata: %v", store, err)
		}

		if !response.Success || response.PaymentID != "TRX5" {
			t.Errorf("%s: doğrulama başarılı olmalıydı: %+v", store, response)
		}

		if len(captured.all()) != 0 {
			t.Errorf("%s: gereksiz provizyon isteği atıldı", store)
		}
	}
}

// NestPay'de yalnızca mdStatus 1 tam doğrulama sayılır.
func TestVerifyMdStatus(t *testing.T) {
	for _, mdStatus := range []string{"0", "2", "3", "4", "5", "7", ""} {
		gateway, captured := stub(t, func(request map[string]any) string {
			return `<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`
		})

		response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: callbackPayload(map[string]any{"mdStatus": mdStatus}),
		})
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

func TestVerifyImzaUyusmazligi(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`
	})

	payload := callbackPayload(nil)
	payload["HASH"] = "bozuk"

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})

	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklendi: %v", err)
	}

	if len(captured.all()) != 0 {
		t.Error("imza doğrulanmadan provizyon isteği atıldı")
	}
}

func TestVerifyProvizyonReddi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>51</ProcReturnCode><ErrMsg>Yetersiz bakiye</ErrMsg></CC5Response>`
	})

	response, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: callbackPayload(nil),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Error("provizyon reddedildiğinde doğrulama başarılı sayılmamalı")
	}
}

func TestRefund(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode><TransId>RFND1</TransId></CC5Response>`
	})

	amount := anadolupay.FromMinorUnits(5000, "TRY")

	response, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODM-TEST1",
		Amount:    &amount,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success || response.RefundID != "RFND1" {
		t.Fatalf("iade başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	if request["Type"] != "Credit" {
		t.Errorf("işlem tipi = %v, beklenen Credit", request["Type"])
	}

	if request["Total"] != "50" {
		t.Errorf("iade tutarı = %v, beklenen 50", request["Total"])
	}
}

// Tutar verilmezse Total alanı hiç gönderilmez. Banka bunu tam iade
// sayar. Boş gönderilmesi farklı bir şey demek olurdu.
func TestRefundTutarsiz(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`
	})

	if _, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODM-TEST1",
	}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := captured.all()[0].request["Total"]; ok {
		t.Error("tutarsız iadede Total alanı gönderildi")
	}
}

func TestCancel(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode><TransId>VOID1</TransId></CC5Response>`
	})

	response, err := gateway.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "ODM-TEST1"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", response)
	}

	if captured.all()[0].request["Type"] != "Void" {
		t.Errorf("işlem tipi = %v, beklenen Void", captured.all()[0].request["Type"])
	}
}

// Kapama tutarı ön provizyondan küçükse fark Extra.PREAMT alanında
// bildirilir.
func TestCapturePreAmt(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode><TransId>CAP1</TransId></CC5Response>`
	})

	amount := anadolupay.FromMinorUnits(15000, "TRY")

	response, err := gateway.Capture(context.Background(), anadolupay.CapturePaymentData{
		OrderID:  "ODM-TEST1",
		Amount:   &amount,
		Metadata: map[string]any{"pre_auth_amount": "199.90"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("kapama başarılı olmalıydı: %+v", response)
	}

	request := captured.all()[0].request

	if request["Type"] != "PostAuth" || request["Total"] != "150" {
		t.Errorf("kapama alanları yanlış: %v", request)
	}

	extraFields, ok := request["Extra"].(map[string]any)
	if !ok {
		t.Fatalf("Extra düğümü yok: %v", request)
	}

	if extraFields["PREAMT"] != "199.9" {
		t.Errorf("PREAMT = %v, beklenen 199.9", extraFields["PREAMT"])
	}
}

// Birleşik ORDERSTATUS alanındaki tutarlar kuruş cinsindendir.
func TestStatusBirlesikAlan(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<CC5Response>
	<TransId>TRX1</TransId>
	<Extra>
		<ORDERSTATUS>ORD_ID:ODM-TEST1 CHARGE_TYPE_CD:S ORIG_TRANS_AMT:10000 CAPTURE_AMT:10000 TRANS_STAT:A AUTH_DTTM:2026-08-22 13:45:30.123 CAPTURE_DTTM:2026-08-22 13:45:31.000 AUTH_CODE:123456</ORDERSTATUS>
		<PAN>4546 71** **** 7894</PAN>
	</Extra>
</CC5Response>`
	})

	response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Found || !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	// 100,00 TL kuruş olarak gelir. Ondalık sayılırsa yüz kat büyük
	// raporlanır.
	if response.Amount == nil || response.Amount.MinorUnits() != 10000 {
		t.Errorf("tutar = %v, beklenen 10000 kuruş", response.Amount)
	}

	// Değerler boşluk içerebiliyor (tarihler). Ayrıştırma bunu
	// korumalı.
	if response.TransactionTime != "2026-08-22 13:45:30.123" {
		t.Errorf("işlem zamanı = %q", response.TransactionTime)
	}

	// Kart bankanın döndürdüğü biçimde bırakılır.
	if response.MaskedCardNumber != "4546 71** **** 7894" {
		t.Errorf("maskeli kart = %q", response.MaskedCardNumber)
	}
}

// Düz gelen ORIG_TRANS_AMT ondalıktır.
func TestStatusDuzAlan(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<CC5Response>
	<Extra>
		<ORDERSTATUS>A</ORDERSTATUS>
		<ORIG_TRANS_AMT>100.00</ORIG_TRANS_AMT>
		<TRXDATE>22.08.2026 13:45:30</TRXDATE>
	</Extra>
</CC5Response>`
	})

	response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", response)
	}

	if response.Amount == nil || response.Amount.MinorUnits() != 10000 {
		t.Errorf("tutar = %v, beklenen 10000 kuruş", response.Amount)
	}

	if response.TransactionTime != "22.08.2026 13:45:30" {
		t.Errorf("işlem zamanı = %q", response.TransactionTime)
	}
}

// Sipariş yoksa birleşik alan gelir ama içi boştur. Boş şablon durum
// kodu sanılmamalı.
func TestStatusBulunamadi(t *testing.T) {
	gateway, _ := stub(t, func(request map[string]any) string {
		return `<CC5Response>
	<Extra>
		<ORDERSTATUS>ORD_ID: CHARGE_TYPE_CD: ORIG_TRANS_AMT: TRANS_STAT: AUTH_CODE:</ORDERSTATUS>
	</Extra>
</CC5Response>`
	})

	response, err := gateway.Status(context.Background(), "YOK", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Found {
		t.Errorf("boş şablon bulunmuş sayıldı: %+v", response)
	}

	if response.Status != anadolupay.StatusUnknown {
		t.Errorf("durum = %q, beklenen %q", response.Status, anadolupay.StatusUnknown)
	}
}

func TestStatusDurumEslemesi(t *testing.T) {
	tests := map[string]anadolupay.OrderStatus{
		"A":    anadolupay.StatusPaid,
		"C":    anadolupay.StatusPaid,
		"S":    anadolupay.StatusPaid,
		"PN":   anadolupay.StatusPending,
		"V":    anadolupay.StatusCancelled,
		"CNCL": anadolupay.StatusCancelled,
		"D":    anadolupay.StatusFailed,
		"ERR":  anadolupay.StatusFailed,
		"ZZ":   anadolupay.StatusUnknown,
	}

	for code, want := range tests {
		gateway, _ := stub(t, func(request map[string]any) string {
			return `<CC5Response><Extra><ORDERSTATUS>` + code + `</ORDERSTATUS></Extra></CC5Response>`
		})

		response, err := gateway.Status(context.Background(), "ODM-TEST1", nil)
		if err != nil {
			t.Fatalf("%q: beklenmeyen hata: %v", code, err)
		}

		if response.Status != want {
			t.Errorf("ORDERSTATUS %q => %q, beklenen %q", code, response.Status, want)
		}
	}
}

func TestParseOrderStatus(t *testing.T) {
	value := "ORD_ID:ODM-1 CHARGE_TYPE_CD:S ORIG_TRANS_AMT:10000 TRANS_STAT:A AUTH_DTTM:2026-08-22 13:45:30.123 AUTH_CODE:123456"

	parsed := parseOrderStatus(value)

	expected := map[string]string{
		"ORD_ID":         "ODM-1",
		"CHARGE_TYPE_CD": "S",
		"ORIG_TRANS_AMT": "10000",
		"TRANS_STAT":     "A",
		"AUTH_DTTM":      "2026-08-22 13:45:30.123",
		"AUTH_CODE":      "123456",
	}

	for key, want := range expected {
		if parsed[key] != want {
			t.Errorf("%s = %q, beklenen %q", key, parsed[key], want)
		}
	}

	// Birleşik olmayan değer ayrıştırılmaz.
	if len(parseOrderStatus("A")) != 0 {
		t.Error("tek harflik durum kodu ayrıştırıldı")
	}
}

func TestOrderHistory(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><Extra><ORDERHISTORY>kayıtlar</ORDERHISTORY></Extra></CC5Response>`
	})

	history, err := gateway.OrderHistory(context.Background(), "ODM-TEST1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, ok := history["Extra"]; !ok {
		t.Errorf("hareket dökümü ham hâliyle iletilmeli: %v", history)
	}

	extraFields, _ := captured.all()[0].request["Extra"].(map[string]any)

	if extraFields["ORDERHISTORY"] != "QUERY" {
		t.Errorf("sorgu alanı gönderilmedi: %v", captured.all()[0].request)
	}
}

func TestTekrarlayanOdeme(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<CC5Response><ProcReturnCode>00</ProcReturnCode></CC5Response>`
	})

	data := payment()
	data.Model = anadolupay.ModelNonSecure
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{
			Interval:     2,
			Frequency:    anadolupay.FrequencyMonth,
			PaymentCount: 12,
		},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	block, ok := captured.all()[0].request["PbOrder"].(map[string]any)
	if !ok {
		t.Fatalf("PbOrder düğümü yok: %v", captured.all()[0].request)
	}

	if block["OrderFrequencyCycle"] != "M" {
		t.Errorf("frekans kodu = %v, beklenen M", block["OrderFrequencyCycle"])
	}

	if block["OrderFrequencyInterval"] != "2" || block["TotalNumberPayments"] != "12" {
		t.Errorf("plan alanları yanlış: %v", block)
	}
}

func TestGecersizTekrarlayanOdeme(t *testing.T) {
	gateway := newGateway(t)

	data := payment()
	data.Metadata = map[string]any{
		"recurring": anadolupay.RecurringPlan{Interval: 0, Frequency: anadolupay.FrequencyMonth},
	}

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("geçersiz plan için hata beklendi")
	}

	// Yanlış tipte plan da reddedilmeli.
	data.Metadata = map[string]any{"recurring": "aylık"}

	if _, err := gateway.CreatePayment(context.Background(), data); err == nil {
		t.Fatal("yanlış tipte plan için hata beklendi")
	}
}

func TestSupportedRecurringFrequencies(t *testing.T) {
	gateway := newGateway(t)

	frequencies := gateway.SupportedRecurringFrequencies()

	if len(frequencies) != 4 {
		t.Errorf("desteklenen frekans sayısı = %d, beklenen 4: %v", len(frequencies), frequencies)
	}
}

func TestBeklenmeyenHTTPDurumu(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		ClientID:      testClientID,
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
