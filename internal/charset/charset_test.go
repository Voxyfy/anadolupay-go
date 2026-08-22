package charset

import (
	"strings"
	"testing"
)

// ISO-8859-9'un ISO-8859-1'den ayrıldığı altı konum. Bu tablo
// golang.org/x/text/encoding/charmap ile 256 baytın tamamında
// karşılaştırılarak doğrulandı; test onu burada sabitliyor.
func TestLatin5TurkceHarfler(t *testing.T) {
	tests := map[string]byte{
		"Ğ": 0xD0,
		"İ": 0xDD,
		"Ş": 0xDE,
		"ğ": 0xF0,
		"ı": 0xFD,
		"ş": 0xFE,
	}

	for text, want := range tests {
		encoded := Encode(text, Latin5)

		if len(encoded) != 1 {
			t.Errorf("%q => %d bayt, tek bayt olmalı", text, len(encoded))

			continue
		}

		if encoded[0] != want {
			t.Errorf("%q => 0x%02X, beklenen 0x%02X", text, encoded[0], want)
		}

		if got := Decode(encoded, Latin5); got != text {
			t.Errorf("0x%02X => %q, beklenen %q", want, got, text)
		}
	}
}

// Türkçe alfabenin tamamı tek baytlık kalmalı: çift bayta dönüşen bir
// karakter, bankanın uzunluk denetimini ve imzayı bozar.
func TestLatin5TurkceAlfabeTekBayt(t *testing.T) {
	alphabet := "abcçdefgğhıijklmnoöprsştuüvyzABCÇDEFGĞHIİJKLMNOÖPRSŞTUÜVYZ"

	encoded := Encode(alphabet, Latin5)

	if len(encoded) != len([]rune(alphabet)) {
		t.Errorf("%d karakter %d bayta kodlandı", len([]rune(alphabet)), len(encoded))
	}

	if got := Decode(encoded, Latin5); got != alphabet {
		t.Errorf("gidiş-dönüş bozuldu:\n giden: %s\n dönen: %s", alphabet, got)
	}
}

func TestLatin5GidisDonus(t *testing.T) {
	for _, text := range []string{
		"Şişli Mahallesi",
		"İstanbul",
		"Çağrı Öztürk",
		"ODM-4KX9AB2Q7T",
		"199.90",
		"",
		"ASCII only",
	} {
		if got := Decode(Encode(text, Latin5), Latin5); got != text {
			t.Errorf("gidiş-dönüş bozuldu: %q => %q", text, got)
		}
	}
}

// ISO-8859-9'da yeri Türkçe harflere bırakılmış Latin-1 karakterleri
// kodlanamaz; ödemeyi reddetmek yerine ikame edilir.
func TestLatin5KodlanamayanKarakterler(t *testing.T) {
	for _, text := range []string{"Ð", "Ý", "Þ", "ð", "ý", "þ", "日本語", "😀"} {
		encoded := Encode(text, Latin5)

		if !strings.Contains(string(encoded), "?") {
			t.Errorf("%q kodlanamayan karakter ikame edilmedi: % x", text, encoded)
		}
	}
}

// Latin-1 aralığındaki diğer karakterler bayt değerlerini korur.
func TestLatin5Latin1Araligi(t *testing.T) {
	tests := map[string]byte{
		"Ö": 0xD6,
		"ö": 0xF6,
		"Ü": 0xDC,
		"ü": 0xFC,
		"Ç": 0xC7,
		"ç": 0xE7,
		"é": 0xE9,
		"£": 0xA3,
	}

	for text, want := range tests {
		encoded := Encode(text, Latin5)

		if len(encoded) != 1 || encoded[0] != want {
			t.Errorf("%q => % x, beklenen 0x%02X", text, encoded, want)
		}
	}
}

func TestUTF8Gecisli(t *testing.T) {
	text := "Şişli 日本語 😀"

	encoded := Encode(text, UTF8)

	if string(encoded) != text {
		t.Errorf("UTF-8 kodlaması metni değiştirdi: %q", encoded)
	}

	if got := Decode(encoded, UTF8); got != text {
		t.Errorf("UTF-8 çözümlemesi metni değiştirdi: %q", got)
	}
}

// Geçersiz UTF-8 baytları yanıtı tamamen atmak yerine okunabilir kısmı
// korur.
func TestUTF8GecersizBaytlar(t *testing.T) {
	got := Decode([]byte{0x48, 0xFF, 0x69}, UTF8)

	if !strings.HasPrefix(got, "H") || !strings.HasSuffix(got, "i") {
		t.Errorf("okunabilir kısım korunmadı: %q", got)
	}
}

func TestKodlamaAdlari(t *testing.T) {
	for _, name := range []string{"ISO-8859-9", "iso-8859-9", " latin5 ", "LATIN-5", "TR"} {
		if !Supports(name) {
			t.Errorf("%q tanınmalıydı", name)
		}

		if normalize(name) != Latin5 {
			t.Errorf("%q => %q, beklenen %q", name, normalize(name), Latin5)
		}
	}

	for _, name := range []string{"", "UTF-8", "utf8"} {
		if !Supports(name) {
			t.Errorf("%q tanınmalıydı", name)
		}

		if normalize(name) != UTF8 {
			t.Errorf("%q => %q, beklenen %q", name, normalize(name), UTF8)
		}
	}

	if Supports("SHIFT_JIS") {
		t.Error("desteklenmeyen kodlama tanınıyor")
	}
}
