// Package driver, sürücülerin paylaştığı küçük yardımcıları toplar.
//
// Paket internal altındadır: tüketiciye açılmaz, dolayısıyla API
// taahhüdü doğurmaz ve sürücüler eklendikçe serbestçe değişebilir.
//
// Buraya yalnızca birden fazla sürücüde gerçekten tekrarlanan şeyler
// girer. Ortaklık tahminle değil, ikinci sürücü aynı kodu isteyince
// çıkarılır.
package driver

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
)

// Pick, yanıt kaydından alanı harf büyüklüğüne duyarsız okur ve verilen
// anahtarları sırayla dener.
//
// Duyarsızlığın nedeni: sağlayıcılar dönüş alan adlarının harf düzenini
// belgeledikleriyle tutarlı kullanmıyor. Aynı uç bir yanıtta
// "merchant_oid", başka bir yanıtta "MERCHANT_OID" gönderebiliyor.
//
// İç içe değerler (kayıt ve dizi) atlanır: bu işlev tek düzeyli alan
// okumak içindir, iç içe yapılar sürücüde açıkça ele alınır.
func Pick(payload map[string]any, keys ...string) string {
	lowered := make(map[string]string, len(payload))

	for key, value := range payload {
		if value == nil {
			continue
		}

		switch value.(type) {
		case map[string]any, []any:
			continue
		}

		lowered[strings.ToLower(key)] = anadolupay.StringValue(value)
	}

	for _, key := range keys {
		if value := lowered[strings.ToLower(key)]; value != "" {
			return value
		}
	}

	return ""
}

// PickFrom, bir kayıttan sırayla denenen alanlardan ilk dolu olanı
// döndürür. Pick'ten farkı harf düzenine duyarlı olması: bu işlev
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
// için kullanılır. Kriptografik kaynak kullanılır: tahmin edilebilir bir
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
// döner: kartsız bir istek sağlayıcıda anlaşılmaz bir doğrulama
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
