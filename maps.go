package anadolupay

import (
	"fmt"
	"strconv"
)

// Gevşek kayıt yardımcıları.
//
// Ödeme yolunda veri sık sık map[string]any olarak gelir: HTTP form
// gövdesi, JSON yükü, banka yanıtı. Bu dosyadaki yardımcılar o
// kayıtlardan güvenli okuma yapar — eksik anahtar ya da beklenmeyen tip
// panik üretmez, sıfır değer döndürür.

// toString, gevşek bir değeri dizgiye çevirir. Sayısal tipler için
// fmt.Sprint yerine strconv kullanılır: fmt.Sprint bir float64'ü
// "1.999e+06" gibi bilimsel gösterimle yazabilir ve bu biçim imzaya
// girdiğinde işlem reddedilir.
func toString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint:
		return strconv.FormatUint(uint64(typed), 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case fmt.Stringer:
		return typed.String()
	default:
		return fmt.Sprint(typed)
	}
}

// pullString, verilen anahtarları sırayla dener ve ilk boş olmayan
// değeri dizgi olarak döndürür.
func pullString(record map[string]any, keys []string) string {
	for _, key := range keys {
		value, ok := record[key]
		if !ok || value == nil {
			continue
		}

		if text := toString(value); text != "" {
			return text
		}
	}

	return ""
}

// lookupString, tek bir anahtarı dizgi olarak okur.
func lookupString(record map[string]any, key string) string {
	return pullString(record, []string{key})
}

// lookupMap, bir anahtarı iç içe kayıt olarak okur. Değer map değilse
// ikinci dönüş false olur.
func lookupMap(record map[string]any, key string) (map[string]any, bool) {
	value, ok := record[key]
	if !ok {
		return nil, false
	}

	nested, ok := value.(map[string]any)

	return nested, ok
}
