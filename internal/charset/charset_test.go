package charset

import (
	"strings"
	"testing"
)

// ISO-8859-9'un ISO-8859-1'den ayrıldığı altı konum. Bu tablo
// golang.org/x/text/encoding/charmap ile 256 baytın tamamında
// karşılaştırılarak doğrulandı. Test onu burada sabitliyor.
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

// Türkçe alfabenin tamamı tek baytlık kalmalı. Çift bayta dönüşen bir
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
// kodlanamaz. Ödemeyi reddetmek yerine ikame edilir.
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

// ISO-8859-1'de bayt değeri Unicode kod noktasına eşittir.
func TestLatin1GidisDonus(t *testing.T) {
	for _, text := range []string{
		"Ataturk Bulvari",
		"Ozturk",
		"ODM-4KX9AB2Q7T",
		"199.90",
		"",
		"café",
		"Müller",
	} {
		if got := Decode(Encode(text, Latin1), Latin1); got != text {
			t.Errorf("gidiş-dönüş bozuldu: %q => %q", text, got)
		}
	}
}

func TestLatin1BaytDegerleri(t *testing.T) {
	tests := map[string]byte{
		"A": 0x41,
		"Ö": 0xD6,
		"ü": 0xFC,
		"ç": 0xE7,
		"é": 0xE9,
		"£": 0xA3,
		// Latin-1'de bu konumlar Türkçe harflere bırakılmadı.
		"Ð": 0xD0,
		"Þ": 0xDE,
		"ý": 0xFD,
	}

	for text, want := range tests {
		encoded := Encode(text, Latin1)

		if len(encoded) != 1 || encoded[0] != want {
			t.Errorf("%q => % x, beklenen 0x%02X", text, encoded, want)
		}
	}
}

// ISO-8859-1 Türkçe ı, İ, ş, Ş, ğ, Ğ harflerini taşımaz. BOA tabanlı
// bankalar gövdeyi bu kodlamada istiyor. O karakterler ikame edilir.
func TestLatin1TurkceHarfleriTasiyamaz(t *testing.T) {
	for _, text := range []string{"ı", "İ", "ş", "Ş", "ğ", "Ğ"} {
		encoded := Encode(text, Latin1)

		if string(encoded) != "?" {
			t.Errorf("%q => %q, ikame edilmeliydi", text, encoded)
		}
	}

	// Aynı metinde taşınabilir harfler korunmalı. "Işık"ın ilk harfi
	// düz ASCII I. Latin-1'de temsil edilebiliyor.
	if got := string(Encode("Işık", Latin1)); got != "I??k" {
		t.Errorf("Işık => %q, beklenen I??k", got)
	}
}

func TestLatin1AralikDisi(t *testing.T) {
	for _, text := range []string{"日本語", "😀", "€"} {
		if !strings.Contains(string(Encode(text, Latin1)), "?") {
			t.Errorf("%q aralık dışı karakter ikame edilmedi", text)
		}
	}
}

// Latin-1 ve Latin-5 aynı baytı farklı harfe çözer. İkisinin
// karıştırılması sessiz veri bozulmasıdır.
func TestLatin1VeLatin5Ayrisir(t *testing.T) {
	// 0xDE Latin-5'te Ş, Latin-1'de Þ.
	if Decode([]byte{0xDE}, Latin5) == Decode([]byte{0xDE}, Latin1) {
		t.Error("iki kodlama aynı baytı aynı harfe çözüyor")
	}

	if got := Decode([]byte{0xDE}, Latin1); got != "Þ" {
		t.Errorf("Latin-1 0xDE = %q, beklenen Þ", got)
	}

	if got := Decode([]byte{0xDE}, Latin5); got != "Ş" {
		t.Errorf("Latin-5 0xDE = %q, beklenen Ş", got)
	}
}
