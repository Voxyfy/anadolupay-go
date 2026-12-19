package anadolupay

import "testing"

func TestCurrencyNumeric(t *testing.T) {
	tests := map[string]string{
		"TRY":   "949",
		"try":   "949",
		" TRY ": "949",
		"USD":   "840",
		"EUR":   "978",
		"AUD":   "036",
	}

	for input, want := range tests {
		got, err := CurrencyNumeric(input)
		if err != nil {
			t.Fatalf("CurrencyNumeric(%q) beklenmeyen hata: %v", input, err)
		}

		if got != want {
			t.Errorf("CurrencyNumeric(%q) = %q, beklenen %q", input, got, want)
		}
	}
}

func TestCurrencyAlphabetic(t *testing.T) {
	tests := map[string]string{
		"949": "TRY",
		"840": "USD",
		"036": "AUD",
		// Baştaki sıfırlar önemsizdir. Bazı bankalar kodu sıfırla
		// doldurarak gönderir.
		"0949": "TRY",
		"36":   "AUD",
	}

	for input, want := range tests {
		if got := CurrencyAlphabetic(input); got != want {
			t.Errorf("CurrencyAlphabetic(%q) = %q, beklenen %q", input, got, want)
		}
	}
}

// Tanınmayan kod hata üretmez. Başarılı bir ödemeyi eşleme hatası
// yüzünden kaybetmemek için girdi olduğu gibi taşınır.
func TestCurrencyAlphabeticTaninmayanKod(t *testing.T) {
	for _, input := range []string{"999", "", "abc", "000"} {
		if got := CurrencyAlphabetic(input); got != input {
			t.Errorf("CurrencyAlphabetic(%q) = %q, girdi olduğu gibi dönmeliydi", input, got)
		}
	}
}

func TestSupportedCurrenciesSirali(t *testing.T) {
	codes := SupportedCurrencies()

	if len(codes) == 0 {
		t.Fatal("desteklenen para birimi listesi boş")
	}

	for index := 1; index < len(codes); index++ {
		if codes[index-1] >= codes[index] {
			t.Fatalf("liste sıralı değil: %v", codes)
		}
	}
}
