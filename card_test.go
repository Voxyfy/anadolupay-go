package anadolupay

import (
	"fmt"
	"strings"
	"testing"
)

func TestCardMasked(t *testing.T) {
	tests := map[string]string{
		"4111111111111111":    "411111******1111",
		"5555555555554444":    "555555******4444",
		"378282246310005":     "378282*****0005",
		"1234567890":          "**********",
		"12345":               "*****",
		"4111111111111111111": "411111*********1111",
	}

	for number, want := range tests {
		card := CardData{Number: number}

		if got := card.Masked(); got != want {
			t.Errorf("Masked(%q) = %q, beklenen %q", number, got, want)
		}
	}
}

// Kart nesnesinin fmt ile basılması kart numarasını açığa çıkarmamalı.
// Kazara loglama bu paketteki en pahalı hata türüdür.
func TestCardFmtGosterimiNumarayiSizdirmaz(t *testing.T) {
	card := CardData{
		Number:      "4111111111111111",
		ExpireMonth: "01",
		ExpireYear:  "2030",
		CVV:         "123",
		HolderName:  "Test Kullanıcı",
	}

	for _, format := range []string{"%v", "%s", "%+v", "%#v"} {
		output := fmt.Sprintf(format, card)

		if strings.Contains(output, "4111111111111111") {
			t.Errorf("%s biçimi kart numarasını sızdırıyor: %s", format, output)
		}

		if strings.Contains(output, "123") && format == "%#v" {
			t.Errorf("%s biçimi CVV'yi sızdırıyor: %s", format, output)
		}
	}
}

func TestCardExpiry(t *testing.T) {
	card := CardData{ExpireMonth: "01", ExpireYear: "2030"}

	tests := map[string]string{
		"m/y":  "01/30",
		"m/Y":  "01/2030",
		"ym":   "3001",
		"Ym":   "203001",
		"my":   "0130",
		"m.Y.": "01.2030.",
	}

	for format, want := range tests {
		if got := card.Expiry(format); got != want {
			t.Errorf("Expiry(%q) = %q, beklenen %q", format, got, want)
		}
	}
}

func TestCardExpireYearDonusumu(t *testing.T) {
	tests := []struct {
		year  string
		short string
		long  string
	}{
		{"2030", "30", "2030"},
		{"30", "30", "2030"},
		{"9", "9", "209"},
	}

	for _, test := range tests {
		card := CardData{ExpireYear: test.year}

		if got := card.ExpireYearShort(); got != test.short {
			t.Errorf("ExpireYearShort(%q) = %q, beklenen %q", test.year, got, test.short)
		}

		if got := card.ExpireYearLong(); got != test.long {
			t.Errorf("ExpireYearLong(%q) = %q, beklenen %q", test.year, got, test.long)
		}
	}
}

func TestCardFromMap(t *testing.T) {
	card, err := CardFromMap(map[string]any{
		"card_number": "4111 1111-1111 1111",
		"month":       "1",
		"expire_year": "2030",
		"cvc":         "123",
		"name":        "Test Kullanıcı",
		"card_type":   "visa",
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if card.Number != "4111111111111111" {
		t.Errorf("Number = %q, boşluk ve tireler temizlenmeliydi", card.Number)
	}

	if card.ExpireMonth != "01" {
		t.Errorf("ExpireMonth = %q, iki haneye tamamlanmalıydı", card.ExpireMonth)
	}

	if card.CVV != "123" || card.HolderName != "Test Kullanıcı" || card.Type != "visa" {
		t.Errorf("alanlar eksik eşlendi: %#v", card)
	}
}

func TestCardFromMapSayisalDegerler(t *testing.T) {
	// Form ve JSON gövdelerinden gelen değerler dizgi olmayabilir.
	card, err := CardFromMap(map[string]any{
		"number": 4111111111111111,
		"month":  1,
		"year":   2030,
		"cvv":    123,
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if card.Number != "4111111111111111" || card.ExpireMonth != "01" || card.CVV != "123" {
		t.Errorf("sayısal değerler doğru çevrilmedi: %#v", card)
	}
}

func TestCardFromMapEksikAlan(t *testing.T) {
	tests := []map[string]any{
		{"month": "01", "year": "30", "cvv": "123"},
		{"number": "4111111111111111", "year": "30", "cvv": "123"},
		{"number": "4111111111111111", "month": "01", "cvv": "123"},
		{"number": "4111111111111111", "month": "01", "year": "30"},
		{},
	}

	for _, record := range tests {
		if _, err := CardFromMap(record); err == nil {
			t.Errorf("eksik alanlı kayıt kabul edildi: %v", record)
		}
	}
}
