package anadolupay

import (
	"sort"
	"strings"
)

// currencyNumeric, alfabetik ISO 4217 kodlarını sayısal karşılıklarına
// eşler. Türk banka sanal POS'ları para birimini alfabetik kod yerine
// sayısal kodla bekler (TRY => 949).
//
// Tablonun kaynağı paketin kodu değil, data/currencies.json
// dosyasıdır; aynı dosya PHP ve Node paketlerinde de birebir aynı
// içerikle taşınır ve kanonik hâli
// github.com/Voxyfy/anadolupay-data deposundadır. Sapması
// TestParaBirimiVeriUygunlugu tarafından yakalanır.
var currencyNumeric = map[string]string{
	"TRY": "949",
	"USD": "840",
	"EUR": "978",
	"GBP": "826",
	"JPY": "392",
	"RUB": "643",
	"CHF": "756",
	"CAD": "124",
	"AUD": "036",
	"SAR": "682",
	"AED": "784",
	"CNY": "156",
}

// CurrencyNumeric, alfabetik para birimi kodunu sayısal ISO 4217
// koduna çevirir.
func CurrencyNumeric(currency string) (string, error) {
	code := normalizeCurrency(currency)

	numeric, ok := currencyNumeric[code]
	if !ok {
		return "", PaymentFailedError(
			"desteklenmeyen para birimi: "+currency,
			map[string]any{"currency": currency, "supported": SupportedCurrencies()},
		)
	}

	return numeric, nil
}

// CurrencyAlphabetic, sayısal ISO 4217 kodunu alfabetik koda çevirir.
//
// Bilinmeyen kodlarda hata döndürmez, girdiyi olduğu gibi geri verir:
// bu çeviri yanıt okuma yolunda kullanılır ve başarılı bir ödemeyi
// tanınmayan bir para birimi kodu yüzünden kaybetmek, kodu ham hâliyle
// taşımaktan daha kötüdür.
func CurrencyAlphabetic(numeric string) string {
	normalized := strings.TrimLeft(strings.TrimSpace(numeric), "0")
	if normalized == "" {
		return numeric
	}

	for code, value := range currencyNumeric {
		if strings.TrimLeft(value, "0") == normalized {
			return code
		}
	}

	return numeric
}

// SupportedCurrencies, desteklenen alfabetik kodları sıralı döndürür.
// Sıralama, hata mesajlarının çağrıdan çağrıya değişmemesi içindir —
// Go'da map gezinme sırası rastgeledir.
func SupportedCurrencies() []string {
	codes := make([]string, 0, len(currencyNumeric))
	for code := range currencyNumeric {
		codes = append(codes, code)
	}

	sort.Strings(codes)

	return codes
}

func normalizeCurrency(currency string) string {
	return strings.ToUpper(strings.TrimSpace(currency))
}
