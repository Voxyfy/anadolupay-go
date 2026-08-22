package anadolupay

import (
	"strings"
	"testing"
)

func TestLooksLikeCardNumber(t *testing.T) {
	valid := []string{
		"4111111111111111",
		"4111 1111 1111 1111",
		"4111-1111-1111-1111",
		"5555555555554444",
		"378282246310005",
		"  4111111111111111  ",
	}

	for _, value := range valid {
		if !LooksLikeCardNumber(value) {
			t.Errorf("%q kart numarası olarak tanınmalıydı", value)
		}
	}

	// Uzun sipariş numaraları, tutarlar ve zaman damgaları da uzun sayı
	// dizileridir; Luhn denetimi bu yanlış pozitifleri eler.
	invalid := []string{
		"",
		"1234567890123",
		"1700000000000",
		"4111111111111112",
		"411111111111",
		"41111111111111111111",
		"SIPARIS-4111111111111111",
		"abc",
	}

	for _, value := range invalid {
		if LooksLikeCardNumber(value) {
			t.Errorf("%q kart numarası sayılmamalıydı", value)
		}
	}
}

func TestMaskPAN(t *testing.T) {
	tests := map[string]string{
		"4111111111111111":    "411111******1111",
		"4111 1111 1111 1111": "411111******1111",
		"378282246310005":     "378282*****0005",
		"12345678901":         "***********",
		"":                    "",
	}

	for input, want := range tests {
		if got := MaskPAN(input); got != want {
			t.Errorf("MaskPAN(%q) = %q, beklenen %q", input, got, want)
		}
	}
}

func TestScrubField(t *testing.T) {
	tests := []struct {
		key   string
		value string
		want  string
	}{
		{"cvv", "123", Redacted},
		{"CVV", "123", Redacted},
		{"  Cvc2  ", "999", Redacted},
		{"merchantpassword", "gizli", Redacted},
		{"api_key", "anahtar", Redacted},
		{"pan", "4111111111111111", "411111******1111"},
		// PAN alanında Luhn geçmese bile maskelenir: hatalı girilmiş bir
		// numara da kart verisidir.
		{"card_number", "1234567890123", "123456***0123"},
		{"aciklama", "4111111111111111", "411111******1111"},
		{"orderId", "SIPARIS-123", "SIPARIS-123"},
		{"amount", "199.90", "199.90"},
		{"installment", "6", "6"},
	}

	for _, test := range tests {
		if got := ScrubField(test.key, test.value); got != test.want {
			t.Errorf("ScrubField(%q, %q) = %q, beklenen %q", test.key, test.value, got, test.want)
		}
	}
}

func TestScrubMapIcIce(t *testing.T) {
	record := map[string]any{
		"orderId": "SIPARIS-1",
		"amount":  199.90,
		"card": map[string]any{
			"number": "4111111111111111",
			"cvv":    "123",
			"holder": "Test Kullanıcı",
		},
		"items": []any{
			map[string]any{"pan": "5555555555554444"},
			"4111111111111111",
		},
		"bos": nil,
	}

	scrubbed := ScrubMap(record)

	card, ok := scrubbed["card"].(map[string]any)
	if !ok {
		t.Fatalf("iç içe kayıt korunmadı: %#v", scrubbed["card"])
	}

	if card["number"] != "411111******1111" {
		t.Errorf("iç içe kart numarası maskelenmedi: %v", card["number"])
	}

	if card["cvv"] != Redacted {
		t.Errorf("iç içe CVV gizlenmedi: %v", card["cvv"])
	}

	if card["holder"] != "Test Kullanıcı" {
		t.Errorf("zararsız alan değişti: %v", card["holder"])
	}

	items, ok := scrubbed["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("dizi korunmadı: %#v", scrubbed["items"])
	}

	nested, ok := items[0].(map[string]any)
	if !ok || nested["pan"] != "555555******4444" {
		t.Errorf("dizi içindeki kayıt temizlenmedi: %#v", items[0])
	}

	if items[1] != "411111******1111" {
		t.Errorf("dizi içindeki kart numarası maskelenmedi: %v", items[1])
	}

	if scrubbed["orderId"] != "SIPARIS-1" {
		t.Errorf("sipariş numarası değişti: %v", scrubbed["orderId"])
	}

	// Sayısal tutar bilimsel gösterime kaymamalı: bu dizgi imzaya girer.
	if scrubbed["amount"] != "199.9" {
		t.Errorf("tutar = %v, beklenen 199.9", scrubbed["amount"])
	}

	if scrubbed["bos"] != nil {
		t.Errorf("nil değer değişti: %v", scrubbed["bos"])
	}

	// Özgün kayıt değişmemeli.
	if record["card"].(map[string]any)["cvv"] != "123" {
		t.Error("temizleme özgün kaydı değiştirdi")
	}
}

func TestScrubBodyXML(t *testing.T) {
	body := `<Request><Name>100</Name><Password>gizli</Password>` +
		`<Number>4111111111111111</Number><Cvv>123</Cvv><Amount>199.90</Amount></Request>`

	scrubbed := ScrubBody(body)

	if strings.Contains(scrubbed, "gizli") {
		t.Errorf("şifre gizlenmedi: %s", scrubbed)
	}

	if strings.Contains(scrubbed, "4111111111111111") {
		t.Errorf("kart numarası maskelenmedi: %s", scrubbed)
	}

	if strings.Contains(scrubbed, "<Cvv>123</Cvv>") {
		t.Errorf("CVV gizlenmedi: %s", scrubbed)
	}

	// Etiket adları korunmalı: gövdenin yapısı bozulmamalı.
	if !strings.Contains(scrubbed, "<Password>"+Redacted+"</Password>") {
		t.Errorf("etiket yapısı bozuldu: %s", scrubbed)
	}

	if !strings.Contains(scrubbed, "<Amount>199.90</Amount>") {
		t.Errorf("zararsız alan değişti: %s", scrubbed)
	}
}

// Açılış ve kapanış etiketi uyuşmayan bir düğüm geçerli XML değildir;
// etiketi yeniden kurmak gövdeyi bozacağından dokunulmaz.
func TestScrubBodyUyusmayanEtiket(t *testing.T) {
	body := `<cvv>123</password>`

	if got := ScrubBody(body); got != body {
		t.Errorf("uyuşmayan etiket değiştirildi: %q", got)
	}
}

func TestScrubBodyJSON(t *testing.T) {
	body := `{"orderId":"SIPARIS-1","cvv":"123","apiKey":"anahtar",` +
		`"cardNumber":"4111111111111111","amount":"199.90"}`

	scrubbed := ScrubBody(body)

	for _, leaked := range []string{`"123"`, "anahtar", "4111111111111111"} {
		if strings.Contains(scrubbed, leaked) {
			t.Errorf("%s sızdı: %s", leaked, scrubbed)
		}
	}

	if !strings.Contains(scrubbed, `"orderId":"SIPARIS-1"`) {
		t.Errorf("zararsız alan değişti: %s", scrubbed)
	}
}

func TestScrubBodyFormEncoded(t *testing.T) {
	body := "clientid=100&cvv=123&pan=4111111111111111&secretkey=gizli&amount=199.90"

	scrubbed := ScrubBody(body)

	if strings.Contains(scrubbed, "cvv=123") {
		t.Errorf("CVV gizlenmedi: %s", scrubbed)
	}

	if strings.Contains(scrubbed, "gizli") {
		t.Errorf("gizli anahtar sızdı: %s", scrubbed)
	}

	if strings.Contains(scrubbed, "4111111111111111") {
		t.Errorf("kart numarası maskelenmedi: %s", scrubbed)
	}

	if !strings.Contains(scrubbed, "clientid=100") || !strings.Contains(scrubbed, "amount=199.90") {
		t.Errorf("zararsız alanlar değişti: %s", scrubbed)
	}
}

// Sipariş numarası ve zaman damgası gibi uzun sayılar maskelenmemeli;
// aksi hâlde log kayıtları hata ayıklama için işe yaramaz hâle gelir.
func TestScrubBodyYanlisPozitifUretmez(t *testing.T) {
	body := "oid=1234567890123&ts=1700000000000&total=1999000"

	if got := ScrubBody(body); got != body {
		t.Errorf("kart olmayan sayılar maskelendi:\n girdi: %s\n çıktı: %s", body, got)
	}
}

func TestScrubBodyBos(t *testing.T) {
	if got := ScrubBody(""); got != "" {
		t.Errorf("boş gövde değişti: %q", got)
	}
}

// Çağıranın kendi tipleri yansımayla gezilmez; sözleşme bu.
func TestScrubBilinmeyenTipiDegistirmez(t *testing.T) {
	type custom struct{ PAN string }

	value := custom{PAN: "4111111111111111"}

	if got := Scrub(value); got != value {
		t.Errorf("bilinmeyen tip değiştirildi: %#v", got)
	}
}
