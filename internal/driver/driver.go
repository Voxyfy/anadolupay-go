// Package driver, sürücülerin paylaştığı küçük yardımcıları toplar.
//
// Paket internal altındadır. Tüketiciye açılmaz, dolayısıyla API
// taahhüdü doğurmaz ve sürücüler eklendikçe serbestçe değişebilir.
//
// Buraya yalnızca birden fazla sürücüde gerçekten tekrarlanan şeyler
// girer. Ortaklık tahminle değil, ikinci sürücü aynı kodu isteyince
// çıkarılır.
package driver

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
)

// Pick, yanıt kaydından alanı harf büyüklüğüne duyarsız okur ve verilen
// anahtarları sırayla dener.
//
// Duyarsızlığın nedeni. Sağlayıcılar dönüş alan adlarının harf düzenini
// belgeledikleriyle tutarlı kullanmıyor. Aynı uç bir yanıtta
// "merchant_oid", başka bir yanıtta "MERCHANT_OID" gönderebiliyor.
//
// İç içe değerler (kayıt ve dizi) atlanır. Bu işlev tek düzeyli alan
// okumak içindir, iç içe yapılar sürücüde açıkça ele alınır.
func Pick(payload map[string]any, keys ...string) string {
	// Önce tam eşleşme denenir. Harf duyarsız aramada aynı alanın
	// birden fazla harf düzeni varsa rastgele seçim yapmak yerine o
	// alan yok sayılır.
	for _, key := range keys {
		if value, ok := payload[key]; ok && isScalar(value) {
			if text := anadolupay.StringValue(value); text != "" {
				return text
			}
		}
	}

	lowered := make(map[string]string, len(payload))
	ambiguous := make(map[string]bool)

	for key, value := range payload {
		if !isScalar(value) {
			continue
		}

		norm := strings.ToLower(key)
		if _, exists := lowered[norm]; exists {
			ambiguous[norm] = true

			continue
		}

		lowered[norm] = anadolupay.StringValue(value)
	}

	for _, key := range keys {
		norm := strings.ToLower(key)
		if ambiguous[norm] {
			continue
		}

		if value := lowered[norm]; value != "" {
			return value
		}
	}

	return ""
}

func isScalar(value any) bool {
	if value == nil {
		return false
	}

	switch value.(type) {
	case map[string]any, []any:
		return false
	default:
		return true
	}
}

// RejectDuplicateKeys, yükte aynı alan adının birden fazla harf
// düzeniyle bulunmasını reddeder.
//
// Go'da map gezinme sırası rastgele olduğu için harf duyarsız alan
// okumada iki farklı kopyadan hangisinin seçileceği belirsizdir.
// Doğrulama girişinde çakışma yakalanıp reddedilir.
func RejectDuplicateKeys(driverName string, payload map[string]any) error {
	seen := make(map[string]struct{}, len(payload))

	for key := range payload {
		norm := strings.ToLower(key)
		if _, exists := seen[norm]; exists {
			return anadolupay.InvalidSignatureError(driverName, map[string]any{
				"reason": "duplicate_key",
				"key":    norm,
			})
		}

		seen[norm] = struct{}{}
	}

	return nil
}

// ParseSignedFields, callback içinde bildirilen imzalı alan listesini
// doğrular ve böler.
//
// Liste zorunlu alan gruplarından birini içermiyorsa ya da imza/liste
// alanının kendisini taşıyorsa (nil, false) döner.
func ParseSignedFields(
	rawList string,
	separator string,
	requiredGroups [][]string,
	forbidden []string,
) ([]string, bool) {
	forbiddenSet := make(map[string]struct{}, len(forbidden))
	for _, item := range forbidden {
		forbiddenSet[strings.ToLower(item)] = struct{}{}
	}

	parts := strings.Split(rawList, separator)
	fields := make([]string, 0, len(parts))
	lowered := make(map[string]struct{}, len(parts))

	for _, part := range parts {
		field := strings.TrimSpace(part)
		if field == "" {
			continue
		}

		key := strings.ToLower(field)
		if _, banned := forbiddenSet[key]; banned {
			return nil, false
		}

		fields = append(fields, field)
		lowered[key] = struct{}{}
	}

	if len(fields) == 0 {
		return nil, false
	}

	for _, group := range requiredGroups {
		found := false

		for _, candidate := range group {
			if _, ok := lowered[strings.ToLower(candidate)]; ok {
				found = true

				break
			}
		}

		if !found {
			return nil, false
		}
	}

	return fields, true
}

// IsFieldSigned, verilen alanın callback'teki imzalı alan listesinde
// yer alıp almadığını döner.
func IsFieldSigned(payload map[string]any, listKey, separator, field string) bool {
	rawList := Pick(payload, listKey)
	if rawList == "" {
		return false
	}

	target := strings.ToLower(field)

	for _, part := range strings.Split(rawList, separator) {
		if strings.ToLower(strings.TrimSpace(part)) == target {
			return true
		}
	}

	return false
}

// OrderPaymentModel, sipariş bağlamında belirtilmiş ödeme modelini
// döndürür (`payment_model` veya `model` anahtarından). Belirtilmemişse
// boş dizgi döner.
func OrderPaymentModel(data anadolupay.VerifyPaymentData) anadolupay.PaymentModel {
	raw := data.OrderString("payment_model")
	if raw == "" {
		raw = data.OrderString("model")
	}

	if raw == "" {
		return ""
	}

	return anadolupay.PaymentModel(raw)
}

// OrderMoney, sipariş bağlamından (varsa) tutarı çözer.
func OrderMoney(data anadolupay.VerifyPaymentData) (anadolupay.Money, bool, error) {
	raw, ok := data.OrderField("amount")
	if !ok || raw == nil {
		return anadolupay.Money{}, false, nil
	}

	currency := strings.ToUpper(strings.TrimSpace(data.OrderString("currency")))
	if currency == "" {
		currency = "TRY"
	}

	switch typed := raw.(type) {
	case anadolupay.Money:
		return typed, true, nil
	case *anadolupay.Money:
		if typed == nil {
			return anadolupay.Money{}, false, nil
		}

		return *typed, true, nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return anadolupay.Money{}, false, nil
		}

		parsed, err := anadolupay.ParseDecimal(typed, currency)
		if err != nil {
			return anadolupay.Money{}, false, err
		}

		return parsed, true, nil
	case float64:
		return anadolupay.FromFloat(typed, currency), true, nil
	case float32:
		return anadolupay.FromFloat(float64(typed), currency), true, nil
	case int:
		return anadolupay.FromFloat(float64(typed), currency), true, nil
	case int64:
		return anadolupay.FromFloat(float64(typed), currency), true, nil
	default:
		return anadolupay.Money{}, false, nil
	}
}

// OrderInstallment, sipariş bağlamından (varsa) taksit sayısını çözer.
func OrderInstallment(data anadolupay.VerifyPaymentData) (int, bool) {
	raw, ok := data.OrderField("installment")
	if !ok || raw == nil {
		return 0, false
	}

	switch typed := raw.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false
		}

		value, err := strconv.Atoi(trimmed)
		if err != nil {
			return 0, false
		}

		return value, true
	default:
		return 0, false
	}
}

// AssertOrderFieldMatches, callback alanının (doluysa) sipariş
// bağlamındaki beklenen değerle eşleştiğini doğrular.
func AssertOrderFieldMatches(driverName, field, expected, actual string) error {
	if actual != "" && actual != expected {
		return anadolupay.PaymentFailedError(
			"callback "+field+" değeri sipariş bağlamıyla uyuşmuyor",
			map[string]any{"driver": driverName, "field": field},
		)
	}

	return nil
}

// PickFrom, bir kayıttan sırayla denenen alanlardan ilk dolu olanı
// döndürür. Pick'ten farkı harf düzenine duyarlı olması. Bu işlev
// sağlayıcı yanıtı değil, çağıranın kendi verdiği veriyi okur ve orada
// anahtarlar bilinir.
func PickFrom(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := anadolupay.MapString(record, key); value != "" {
			return value
		}
	}

	return ""
}

// RandomHex, verilen uzunlukta büyük harfli onaltılık dizgi üretir.
//
// Sağlayıcıların imzaya kattığı tekrarsız değerler (rnd, request_id)
// için kullanılır. Kriptografik kaynak kullanılır. Tahmin edilebilir bir
// rnd, imzanın yeniden oynatılabilmesi anlamına gelir.
func RandomHex(driverName string, length int) (string, error) {
	buffer := make([]byte, (length+1)/2)

	if _, err := rand.Read(buffer); err != nil {
		return "", anadolupay.PaymentFailedError(
			driverName+" isteği için rastgele değer üretilemedi",
			map[string]any{"driver": driverName},
		)
	}

	return strings.ToUpper(hex.EncodeToString(buffer))[:length], nil
}

// RequireCard, ödeme için kart bilgisini döndürür. Kart yoksa hata
// döner. Kartsız bir istek sağlayıcıda anlaşılmaz bir doğrulama
// hatasına dönüşür.
func RequireCard(
	driverName string,
	data anadolupay.CreatePaymentData,
) (*anadolupay.CardData, error) {
	card, err := data.ResolvedCard()
	if err != nil {
		return nil, err
	}

	if card == nil {
		return nil, anadolupay.PaymentFailedError(
			"\""+string(data.Model)+"\" ödeme modeli için kart bilgisi zorunludur",
			map[string]any{"driver": driverName, "orderId": data.OrderID, "model": string(data.Model)},
		)
	}

	return card, nil
}

// RequireURL, zorunlu bir adresin dolu olduğunu doğrular.
func RequireURL(driverName, value, field string) (string, error) {
	if value == "" {
		return "", anadolupay.PaymentFailedError(
			driverName+" ödemeleri için "+field+" zorunludur",
			map[string]any{"driver": driverName, "field": field},
		)
	}

	return value, nil
}

// Flag, mantıksal değeri sağlayıcıların beklediği 1/0 biçimine çevirir.
func Flag(value bool) string {
	if value {
		return "1"
	}

	return "0"
}
