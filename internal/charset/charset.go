// Package charset, banka sanal POS'larının kullandığı karakter
// kodlamalarını çevirir.
//
// Paket internal altındadır. Tüketiciye açılmaz, dolayısıyla API
// taahhüdü doğurmaz.
//
// # Neden elle yazıldı
//
// Bu çeviri golang.org/x/text/encoding/charmap ile de yapılabilirdi. İki
// nedenle yapılmadı. Paketin sıfır bağımlılıklı olması bilinçli bir
// karar (para taşıyan bir kütüphanede bağımlılık yüzeyi risktir) ve
// x/text'in güncel sürümleri go.mod'da Go 1.25 gerektirerek bu
// kısıtlamayı paketin bütün tüketicilerine yayıyor.
//
// Karşılığında ödenen bedel küçük. ISO-8859-9 tek baytlık bir
// kodlamadır ve ISO-8859-1'den yalnızca altı konumda ayrılır. Tablonun
// doğruluğu x/text'e karşı 256 baytın tamamında karşılaştırılarak
// doğrulandı.
package charset

import (
	"strings"
	"unicode/utf8"
)

// Desteklenen kodlama adları.
const (
	UTF8 = "UTF-8"

	// Latin5, Türkçe Latin-5 kodlamasıdır. NestPay ailesi ve bazı
	// bankalar gövdeyi bu kodlamada bekler.
	Latin5 = "ISO-8859-9"

	// Latin1, Batı Avrupa kodlamasıdır. BOA tabanlı bankalar (Kuveyt
	// Türk, Vakıf Katılım) gövdeyi bu kodlamada bekler.
	//
	// Türkçe harfleri taşımaz. Latin-1'de Ğ, İ, Ş yoktur. Bankanın
	// beklediği kodlama bu olduğu için değiştirilmiyor. O karakterler
	// ikame edilir.
	Latin1 = "ISO-8859-1"
)

// latin5ToRune, ISO-8859-9'un ISO-8859-1'den ayrıldığı altı konumu
// tanımlar. Diğer tüm baytlarda bayt değeri Unicode kod noktasına eşittir.
var latin5ToRune = map[byte]rune{
	0xD0: 'Ğ',
	0xDD: 'İ',
	0xDE: 'Ş',
	0xF0: 'ğ',
	0xFD: 'ı',
	0xFE: 'ş',
}

// runeToLatin5, yukarıdaki tablonun tersidir.
var runeToLatin5 = map[rune]byte{
	'Ğ': 0xD0,
	'İ': 0xDD,
	'Ş': 0xDE,
	'ğ': 0xF0,
	'ı': 0xFD,
	'ş': 0xFE,
}

// latin1Replaced, ISO-8859-1'de bulunup ISO-8859-9'da yerini Türkçe
// harflere bırakan karakterlerdir. Bunlar Latin-5'te kodlanamaz.
var latin1Replaced = map[rune]bool{
	'Ð': true, 'Ý': true, 'Þ': true,
	'ð': true, 'ý': true, 'þ': true,
}

// substitute, kodlanamayan karakterin yerine yazılan bayttır.
//
// Hata döndürmek yerine ikame edilmesi bilinçli. Bir müşteri adında
// beklenmeyen bir karakter bulunması ödemenin tamamen reddedilmesine
// değil, o karakterin okunamaz görünmesine yol açmalı.
const substitute = '?'

// Supports, kodlamanın tanınıp tanınmadığını bildirir.
func Supports(encoding string) bool {
	switch normalize(encoding) {
	case UTF8, Latin5, Latin1:
		return true
	default:
		return false
	}
}

// Encode, metni verilen kodlamada baytlara çevirir. Tanınmayan kodlama
// adlarında metin UTF-8 kabul edilir.
func Encode(text, encoding string) []byte {
	switch normalize(encoding) {
	case Latin1:
		return encodeLatin1(text)

	case Latin5:
		// Aşağıda ele alınıyor.

	default:
		return []byte(text)
	}

	encoded := make([]byte, 0, len(text))

	for _, character := range text {
		switch {
		case latin1Replaced[character]:
			// ISO-8859-9'da bu konumları Türkçe harfler devraldı.
			encoded = append(encoded, substitute)

		default:
			if value, ok := runeToLatin5[character]; ok {
				encoded = append(encoded, value)

				continue
			}

			if character < 0x100 {
				encoded = append(encoded, byte(character))

				continue
			}

			encoded = append(encoded, substitute)
		}
	}

	return encoded
}

// Decode, baytları verilen kodlamada metne çevirir.
//
// UTF-8 girdide geçersiz bayt dizileri Unicode değiştirme karakterine
// dönüşür. Bankanın yanıtını çözümlenemedi diye tamamen atmak yerine
// okunabilir kısmını korumak doğrudur.
func Decode(data []byte, encoding string) string {
	switch normalize(encoding) {
	case Latin1:
		return decodeLatin1(data)

	case Latin5:
		// Aşağıda ele alınıyor.

	default:
		if utf8.Valid(data) {
			return string(data)
		}

		return strings.ToValidUTF8(string(data), string(utf8.RuneError))
	}

	var builder strings.Builder
	builder.Grow(len(data))

	for _, value := range data {
		if character, ok := latin5ToRune[value]; ok {
			builder.WriteRune(character)

			continue
		}

		builder.WriteRune(rune(value))
	}

	return builder.String()
}

// encodeLatin1, metni ISO-8859-1 baytlarına çevirir. Bu kodlamada bayt
// değeri Unicode kod noktasına eşittir. Aralık dışındaki karakterler
// ikame edilir.
func encodeLatin1(text string) []byte {
	encoded := make([]byte, 0, len(text))

	for _, character := range text {
		if character < 0x100 {
			encoded = append(encoded, byte(character))

			continue
		}

		encoded = append(encoded, substitute)
	}

	return encoded
}

// decodeLatin1, ISO-8859-1 baytlarını metne çevirir.
func decodeLatin1(data []byte) string {
	var builder strings.Builder
	builder.Grow(len(data))

	for _, value := range data {
		builder.WriteRune(rune(value))
	}

	return builder.String()
}

func normalize(encoding string) string {
	switch strings.ToUpper(strings.TrimSpace(encoding)) {
	case "", "UTF-8", "UTF8":
		return UTF8
	case "ISO-8859-9", "ISO88599", "LATIN5", "LATIN-5", "TR":
		return Latin5
	case "ISO-8859-1", "ISO88591", "LATIN1", "LATIN-1":
		return Latin1
	default:
		return strings.ToUpper(strings.TrimSpace(encoding))
	}
}
