package asseco

import (
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"sort"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
)

// hashExcludedFields, imza hesabından her zaman çıkarılan alanlardır.
var hashExcludedFields = map[string]bool{
	"hash":         true,
	"encoding":     true,
	"nationalidno": true,
}

// createHash, NestPay'in hashAlgorithm=ver3 imzasını üretir.
//
// Alanlar adlarına göre büyük/küçük harf duyarsız sıralanır, yukarıdaki
// alanlar çıkarılır, sona gizli anahtar eklenir, değerlerdeki "\" ve "|"
// karakterleri kaçırılır, değerler "|" ile birleştirilir ve sonucun
// sha512 özeti base64 kodlanır.
//
// Boş alanlar atlanmaz, boş dizgi olarak imzaya girer. Banka da böyle
// yapıyor. Atlanırsa o alanlar imzadan düşer ve her 3D dönüşü imza
// hatası verir.
func createHash(fields map[string]any, secretKey string) string {
	values := make(map[string]string, len(fields))

	for key, value := range fields {
		if hashExcludedFields[strings.ToLower(key)] {
			continue
		}

		if value == nil {
			values[key] = ""

			continue
		}

		// Kayıt ve dizi değerler imzaya girmez. Banka bunları düz alan
		// olarak göndermez.
		switch value.(type) {
		case map[string]any, []any, []string:
			continue
		}

		values[key] = anadolupay.StringValue(value)
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	// Sıralama büyük/küçük harf duyarsızdır. Yalnızca harf düzeniyle
	// ayrışan iki anahtar bulunursa sıra belirsiz kalmasın diye özgün
	// ada göre ikinci bir karşılaştırma yapılır.
	sort.Slice(keys, func(first, second int) bool {
		left, right := strings.ToLower(keys[first]), strings.ToLower(keys[second])

		if left != right {
			return left < right
		}

		return keys[first] < keys[second]
	})

	ordered := make([]string, 0, len(keys)+1)
	for _, key := range keys {
		ordered = append(ordered, escapeHashValue(values[key]))
	}

	ordered = append(ordered, escapeHashValue(secretKey))

	sum := sha512.Sum512([]byte(strings.Join(ordered, "|")))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// escapeHashValue, ayraç karakterlerini kaçırır. Kaçırma olmadan
// içinde "|" bulunan bir değer alan sınırını kaydırır ve imza tutmaz.
func escapeHashValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)

	return strings.ReplaceAll(value, "|", `\|`)
}

func secureEqual(expected, incoming string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}
