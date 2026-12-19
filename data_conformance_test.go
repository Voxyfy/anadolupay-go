package anadolupay

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// dataVersion, bu paketin uyduğu paylaşılan veri sürümüdür.
//
// data/ altındaki dosyalar github.com/Voxyfy/anadolupay-data
// deposunun kopyasıdır ve PHP ile Node paketlerindeki aynı adlı
// dosyalarla birebir aynıdır. Bkz. data/README.md. Veri
// yükseltildiğinde aşağıdaki testler kırılır ve yerel tablolarla
// birlikte bu sabit de güncellenir. Sabitin elle yükseltilmesi
// zorunlu. Böylece veri değişikliği fark edilmeden geçemez.
const dataVersion = "1.0.0"

type currencyData struct {
	Version string            `json:"version"`
	Numeric map[string]string `json:"numeric"`
}

type providerData struct {
	Note  string            `json:"note"`
	Codes map[string]string `json:"codes"`
}

type orderStatusData struct {
	Version   string                  `json:"version"`
	Statuses  []string                `json:"statuses"`
	Providers map[string]providerData `json:"providers"`
}

func loadJSON[T any](t *testing.T, path string) T {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s okunamadı: %v", path, err)
	}

	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%s çözümlenemedi: %v", path, err)
	}

	return value
}

// Para birimi tablosu paylaşılan veriyle birebir aynı olmalı.
func TestParaBirimiVeriUygunlugu(t *testing.T) {
	data := loadJSON[currencyData](t, "data/currencies.json")

	if data.Version != dataVersion {
		t.Fatalf("veri sürümü %q, bu paket %q bekliyor — data/ kopyası ile dataVersion sabiti uyuşmuyor",
			data.Version, dataVersion)
	}

	for code, numeric := range data.Numeric {
		local, ok := currencyNumeric[code]
		if !ok {
			t.Errorf("%s para birimi paylaşılan veride var, pakette yok", code)

			continue
		}

		if local != numeric {
			t.Errorf("%s sayısal kodu pakette %q, paylaşılan veride %q", code, local, numeric)
		}
	}

	for code := range currencyNumeric {
		if _, ok := data.Numeric[code]; !ok {
			t.Errorf("%s para birimi pakette var, paylaşılan veride yok", code)
		}
	}
}

// Durum sözlükleri paylaşılan veriyle birebir aynı olmalı. Atlanan
// sözlükler gerekçesiyle bildirilmiş olmalı.
func TestDurumSozlukleriVeriUygunlugu(t *testing.T) {
	data := loadJSON[orderStatusData](t, "data/order-status.json")

	if data.Version != dataVersion {
		t.Fatalf("veri sürümü %q, bu paket %q bekliyor", data.Version, dataVersion)
	}

	known := knownStatuses(data.Statuses)

	for name, provider := range data.Providers {
		local, implemented := statusDictionaries[name]
		reason, omitted := omittedDictionaries[name]

		switch {
		case implemented && omitted:
			t.Errorf("%s sözlüğü hem uygulanmış hem atlanmış olarak işaretli", name)

		case !implemented && !omitted:
			t.Errorf("%s sözlüğü paylaşılan veride var ama pakette ne uygulanmış ne atlanmış; "+
				"ekleyin ya da omittedDictionaries'e gerekçesiyle yazın", name)

		case omitted:
			if reason == "" {
				t.Errorf("%s sözlüğü gerekçesiz atlanmış", name)
			}

		default:
			compareDictionary(t, name, provider.Codes, local, known)
		}
	}

	// Pakette olup paylaşılan veride olmayan bir sözlük, kaynağı
	// belirsiz veri demektir.
	for name := range statusDictionaries {
		if _, ok := data.Providers[name]; !ok {
			t.Errorf("%s sözlüğü pakette var, paylaşılan veride yok", name)
		}
	}

	for name := range omittedDictionaries {
		if _, ok := data.Providers[name]; !ok {
			t.Errorf("%s atlanmış olarak işaretli ama paylaşılan veride yok; listeden çıkarın", name)
		}
	}
}

func compareDictionary(
	t *testing.T,
	name string,
	shared map[string]string,
	local map[string]OrderStatus,
	known map[OrderStatus]bool,
) {
	t.Helper()

	for code, status := range shared {
		expected := OrderStatus(status)

		if !known[expected] {
			t.Errorf("%s.%s paylaşılan veride tanımsız duruma eşleniyor: %q", name, code, status)

			continue
		}

		got, ok := local[code]
		if !ok {
			t.Errorf("%s.%s paylaşılan veride var, pakette yok", name, code)

			continue
		}

		if got != expected {
			t.Errorf("%s.%s pakette %q, paylaşılan veride %q", name, code, got, expected)
		}
	}

	for code := range local {
		if _, ok := shared[code]; !ok {
			t.Errorf("%s.%s pakette var, paylaşılan veride yok", name, code)
		}
	}
}

// knownStatuses, paylaşılan veride bildirilen durumların paketin
// sabitlerine karşılık geldiğini doğrular ve arama kümesi üretir.
func knownStatuses(statuses []string) map[OrderStatus]bool {
	packageStatuses := map[OrderStatus]bool{
		StatusPaid:          true,
		StatusFailed:        true,
		StatusPending:       true,
		StatusCancelled:     true,
		StatusRefunded:      true,
		StatusPreAuthorized: true,
		StatusUnknown:       true,
	}

	known := make(map[OrderStatus]bool, len(statuses))

	for _, status := range statuses {
		if packageStatuses[OrderStatus(status)] {
			known[OrderStatus(status)] = true
		}
	}

	return known
}

// Paylaşılan verideki her durumun pakette bir sabiti olmalı. Olmayan
// bir durum, eşlemenin sessizce unknown'a düşmesi demektir.
func TestPaylasilanDurumlarPakettteTanimli(t *testing.T) {
	data := loadJSON[orderStatusData](t, "data/order-status.json")

	known := knownStatuses(data.Statuses)

	if len(known) != len(data.Statuses) {
		t.Errorf("paylaşılan veride %d durum var, pakette %d tanesi tanımlı: %v",
			len(data.Statuses), len(known), data.Statuses)
	}
}

// Eşleme işlevlerinin doğru sözlüğe bağlandığını doğrular. Yanlış
// sözlüğe bağlanmış bir işlev derleme hatası vermez.
func TestEslemeIslevleriDogruSozluge_Bagli(t *testing.T) {
	tests := []struct {
		name string
		got  OrderStatus
		want OrderStatus
	}{
		{"NestPay A", MapNestPayStatus("A"), StatusPaid},
		{"NestPay CNCL", MapNestPayStatus("cncl"), StatusCancelled},
		{"Garanti WAITINGPOSTAUTH", MapGarantiStatus("WAITINGPOSTAUTH"), StatusPreAuthorized},
		{"BOA 6", MapBoaStatus("6"), StatusCancelled},
		{"Tosla 5", MapToslaStatus("5"), StatusPreAuthorized},
		{"iyzico INIT_THREEDS", MapIyzicoStatus("INIT_THREEDS"), StatusPending},
		{"Craftgate WAITING", MapCraftgateStatus("WAITING"), StatusPending},
		{"Moka 1", MapMokaStatus("1"), StatusPreAuthorized},
		{"Paratika MR", MapParatikaStatus("MR"), StatusPending},
		// Bir sözlükte olup diğerinde olmayan kod, karışmayı yakalar.
		// Tosla'nın "1" kodu paid, Moka'nın "1" kodu ön provizyondur.
		{"Tosla 1", MapToslaStatus("1"), StatusPaid},
		{"tanınmayan kod", MapNestPayStatus("ZZZ"), StatusUnknown},
	}

	for _, test := range tests {
		if test.got != test.want {
			t.Errorf("%s = %q, beklenen %q", test.name, test.got, test.want)
		}
	}
}

// Paylaşılan verinin kendi değişmezleri.
//
// Bu denetimler tabloların pakete uygunluğunu değil, verinin kendi
// tutarlılığını sınar. Üç paketin hepsinde tekrarlanmaları gerekmiyor.
// Veri her yerde aynı olduğu için tek yerde denetlenmesi yeterli.
func TestPaylasilanVeriDegismezleri(t *testing.T) {
	currencies := loadJSON[currencyData](t, "data/currencies.json")
	statuses := loadJSON[orderStatusData](t, "data/order-status.json")

	if currencies.Version != statuses.Version {
		t.Errorf("veri dosyalarının sürümleri farklı: currencies=%q order-status=%q",
			currencies.Version, statuses.Version)
	}

	// Aynı sayısal kodun iki alfabetik koda düşmesi, ters çevirmeyi
	// (sayısal -> alfabetik) belirsiz hâle getirir. CurrencyAlphabetic
	// hangisini döndüreceğini bilemez.
	owner := make(map[string]string, len(currencies.Numeric))

	for code, numeric := range currencies.Numeric {
		if previous, taken := owner[numeric]; taken {
			t.Errorf("%s sayısal kodu hem %s hem %s için tanımlı", numeric, previous, code)
		}

		owner[numeric] = code
	}

	known := knownStatuses(statuses.Statuses)

	for name, provider := range statuses.Providers {
		if provider.Note == "" {
			t.Errorf("%s için açıklama yok", name)
		}

		if len(provider.Codes) == 0 {
			t.Errorf("%s sözlüğü boş", name)
		}

		for code, status := range provider.Codes {
			if !known[OrderStatus(status)] {
				t.Errorf("%s.%s tanımsız duruma eşleniyor: %q", name, code, status)
			}

			// StatusUnknown bir eşleme hedefi değil, eşlenemeyen kodun
			// yedeğidir. Sözlükte görünmesi, bilinen bir kodun
			// bilinmiyor gibi davranmasına yol açar.
			if OrderStatus(status) == StatusUnknown {
				t.Errorf("%s.%s %q'a eşlenemez; sözlükten çıkarılmalı", name, code, StatusUnknown)
			}

			if code != strings.TrimSpace(code) {
				t.Errorf("%s sözlüğünde baştaki/sondaki boşluk taşıyan kod: %q", name, code)
			}
		}
	}
}
