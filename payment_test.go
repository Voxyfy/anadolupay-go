package anadolupay

import (
	"strings"
	"testing"
)

func TestCreatePaymentDataWithDefaults(t *testing.T) {
	t.Setenv(envOrderPrefix, "")
	t.Setenv(envOrderLength, "")

	data := CreatePaymentData{Amount: FromMinorUnits(19990, "TRY")}

	normalized, err := data.WithDefaults()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if normalized.OrderID == "" {
		t.Error("sipariş numarası üretilmeliydi")
	}

	if normalized.Model != Model3DSecure {
		t.Errorf("Model = %q, beklenen %q", normalized.Model, Model3DSecure)
	}

	if normalized.Lang != "tr" {
		t.Errorf("Lang = %q, beklenen tr", normalized.Lang)
	}

	if normalized.Installment != 1 {
		t.Errorf("Installment = %d, beklenen 1", normalized.Installment)
	}
}

func TestCreatePaymentDataWithDefaultsVerilenlereDokunmaz(t *testing.T) {
	data := CreatePaymentData{
		Amount:      FromMinorUnits(19990, "TRY"),
		OrderID:     "SIPARIS-123",
		Model:       ModelNonSecure,
		Lang:        "en",
		Installment: 6,
	}

	normalized, err := data.WithDefaults()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if normalized.OrderID != "SIPARIS-123" || normalized.Model != ModelNonSecure ||
		normalized.Lang != "en" || normalized.Installment != 6 {
		t.Errorf("verilmiş alanlar değişti: %+v", normalized)
	}
}

// Sipariş numarasının üretim anı önemlidir: aynı veriden iki kez okuma
// yapmak farklı numara üretmemeli, çünkü numara geri dönüş adresine ve
// satıcının kaydına aynı değerle yazılır.
func TestCreatePaymentDataWithDefaultsIdempotent(t *testing.T) {
	data := CreatePaymentData{Amount: FromMinorUnits(100, "TRY")}

	first, err := data.WithDefaults()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	second, err := first.WithDefaults()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if first.OrderID != second.OrderID {
		t.Errorf("normalleştirilmiş veri yeniden numara üretti: %q -> %q", first.OrderID, second.OrderID)
	}
}

func TestCreatePaymentDataInstallments(t *testing.T) {
	tests := map[int]int{0: 1, 1: 1, -5: 1, 2: 2, 12: 12}

	for input, want := range tests {
		data := CreatePaymentData{Installment: input}

		if got := data.Installments(); got != want {
			t.Errorf("Installment %d için Installments() = %d, beklenen %d", input, got, want)
		}
	}
}

func TestCreatePaymentDataClientIP(t *testing.T) {
	direct := CreatePaymentData{IP: "10.0.0.1"}
	if got := direct.ClientIP(); got != "10.0.0.1" {
		t.Errorf("ClientIP() = %q, beklenen 10.0.0.1", got)
	}

	fromCustomer := CreatePaymentData{Customer: map[string]any{"ip": "10.0.0.2"}}
	if got := fromCustomer.ClientIP(); got != "10.0.0.2" {
		t.Errorf("ClientIP() = %q, müşteri kaydından okunmalıydı", got)
	}

	// Bazı bankalar IP alanını zorunlu tutar ve boş gönderildiğinde
	// isteği reddeder; yedek değer bu yüzden var.
	empty := CreatePaymentData{}
	if got := empty.ClientIP(); got != "127.0.0.1" {
		t.Errorf("ClientIP() = %q, beklenen 127.0.0.1", got)
	}
}

func TestCreatePaymentDataResolvedCard(t *testing.T) {
	explicit := &CardData{Number: "4111111111111111"}
	data := CreatePaymentData{Card: explicit}

	card, err := data.ResolvedCard()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if card != explicit {
		t.Error("doğrudan verilen kart döndürülmeliydi")
	}

	fromCustomer := CreatePaymentData{Customer: map[string]any{
		"card": map[string]any{
			"number": "5555555555554444",
			"month":  "01",
			"year":   "30",
			"cvv":    "123",
		},
	}}

	card, err = fromCustomer.ResolvedCard()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if card == nil || card.Number != "5555555555554444" {
		t.Errorf("kart müşteri kaydından üretilmeliydi: %v", card)
	}

	// 3D Host akışında kart satıcıya hiç uğramaz; kartsız veri hata
	// değildir.
	none, err := CreatePaymentData{Model: Model3DHost}.ResolvedCard()
	if err != nil {
		t.Fatalf("kartsız veri hata üretmemeli: %v", err)
	}

	if none != nil {
		t.Error("kart verilmediğinde nil dönmeliydi")
	}
}

func TestCreatePaymentDataAsPreAuthorization(t *testing.T) {
	data := CreatePaymentData{Amount: FromMinorUnits(100, "TRY")}
	preAuth := data.AsPreAuthorization()

	if !preAuth.PreAuthorization {
		t.Error("ön provizyon işaretlenmeliydi")
	}

	if data.PreAuthorization {
		t.Error("özgün veri değişmemeliydi")
	}
}

func TestPaymentResponseRequiresForm(t *testing.T) {
	tests := []struct {
		name     string
		response PaymentResponse
		want     bool
	}{
		{"boş yanıt", PaymentResponse{}, false},
		{"yalnızca eylem adresi", PaymentResponse{FormAction: "https://banka"}, false},
		{"yalnızca alanlar", PaymentResponse{FormFields: map[string]string{"a": "b"}}, false},
		{"eylem ve alanlar", PaymentResponse{
			FormAction: "https://banka",
			FormFields: map[string]string{"a": "b"},
		}, true},
		{"hazır html", PaymentResponse{HTMLContent: "<html></html>"}, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.response.RequiresForm(); got != test.want {
				t.Errorf("RequiresForm() = %v, beklenen %v", got, test.want)
			}
		})
	}
}

// Go'da map gezinme sırası rastgeledir; üretilen HTML'in çağrıdan
// çağrıya aynı kalması testlerin ve hata ayıklamanın koşuludur.
func TestPaymentResponseHTMLFormKararli(t *testing.T) {
	response := PaymentResponse{
		FormAction: "https://banka/3d",
		FormFields: map[string]string{
			"clientid": "100",
			"amount":   "199.90",
			"oid":      "SIPARIS-1",
			"hash":     "abc==",
			"rnd":      "xyz",
		},
	}

	first := response.HTMLForm("")

	for i := 0; i < 50; i++ {
		if response.HTMLForm("") != first {
			t.Fatal("aynı yanıt için üretilen HTML değişkenlik gösteriyor")
		}
	}

	if !strings.Contains(first, `action="https://banka/3d"`) {
		t.Errorf("form eylem adresi eksik: %s", first)
	}

	if !strings.Contains(first, `method="POST"`) {
		t.Errorf("varsayılan yöntem POST olmalı: %s", first)
	}

	// Betik çalışmazsa ödeme sessizce yarıda kalmasın.
	if !strings.Contains(first, "<noscript>") {
		t.Errorf("betiksiz devam düğmesi eksik: %s", first)
	}
}

func TestPaymentResponseHTMLFormKacisKarakterleri(t *testing.T) {
	response := PaymentResponse{
		FormAction: `https://banka/3d?a=1&b=2`,
		FormFields: map[string]string{
			`quote"field`: `deger" onload="kotu()`,
			"tag":         "<script>",
		},
	}

	form := response.HTMLForm("")

	if strings.Contains(form, `onload="kotu()`) {
		t.Errorf("alan değeri kaçırılmamış, nitelik dışına taşıyor: %s", form)
	}

	if strings.Contains(form, "<script>") {
		t.Errorf("alan değerindeki etiket kaçırılmamış: %s", form)
	}

	if !strings.Contains(form, "a=1&amp;b=2") {
		t.Errorf("eylem adresindeki & kaçırılmamış: %s", form)
	}
}

func TestPaymentResponseHTMLFormHazirIcerik(t *testing.T) {
	response := PaymentResponse{HTMLContent: "<html>banka sayfası</html>"}

	if got := response.HTMLForm(""); got != "<html>banka sayfası</html>" {
		t.Errorf("hazır HTML olduğu gibi dönmeliydi: %q", got)
	}
}

func TestPaymentResponseHTMLFormGereksizse(t *testing.T) {
	if got := (PaymentResponse{Success: true}).HTMLForm(""); got != "" {
		t.Errorf("form gerekmiyorken HTML üretildi: %q", got)
	}
}

func TestPaymentResponseMethod(t *testing.T) {
	if got := (PaymentResponse{}).Method(); got != "POST" {
		t.Errorf("Method() = %q, beklenen POST", got)
	}

	if got := (PaymentResponse{FormMethod: "GET"}).Method(); got != "GET" {
		t.Errorf("Method() = %q, beklenen GET", got)
	}
}
