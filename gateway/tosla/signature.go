package tosla

import (
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// turkeyOffset, Tosla'nın beklediği saat dilimidir.
//
// Sabit ofset kullanılmasının nedeni: Türkiye 2016'dan beri kalıcı
// olarak UTC+3'tedir ve yaz saati uygulaması yoktur. time.LoadLocation
// ile bölge adı çözmek işletim sisteminin saat dilimi veritabanına
// bağımlılık getirir; garantiye almak için time/tzdata paketini import
// etmek gerekir ve o da her tüketicinin ikili dosyasına yaklaşık yarım
// megabayt ekler. Bir kütüphanenin tüketicisine bu maliyeti yüklemesi
// gereksiz.
var turkeyOffset = time.FixedZone("+03", 3*60*60)

// timeSpan, isteğin zaman damgasını yyyyMMddHHmmss biçiminde, Türkiye
// saatinde üretir.
//
// Tosla dokümanı şunu şart koşuyor: damga GMT+3 diliminde ve en fazla
// bir saat farkla olmalı. Sunucu UTC'de çalışıyorsa yerel saat üç saat
// geride bir damga üretir ve her istek "998 Validasyon Hatası" ile
// reddedilir — hata mesajı da nedenini söylemez, yalnızca genel bir
// doğrulama hatası döner. Bu yüzden damga sunucunun yerel saatinden
// değil, açıkça UTC+3'ten üretilir.
func timeSpan(at time.Time) string {
	return at.In(turkeyOffset).Format("20060102150405")
}

// sign, Tosla istek imzasını üretir:
//
//	base64(sha512(secretKey + clientId + apiUser + rnd + timeSpan))
func sign(secretKey, clientID, apiUser, random, stamp string) string {
	return hashBase64(secretKey + clientID + apiUser + random + stamp)
}

// hashBase64, sha512 özetini base64 kodlar.
func hashBase64(value string) string {
	sum := sha512.Sum512([]byte(value))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// numericCurrency, sayısal para birimi kodunu tam sayıya çevirir. Tosla
// alanı sayı olarak bekler; baştaki sıfırlar (AUD için "036") atılır.
func numericCurrency(code string) (int, error) {
	return strconv.Atoi(strings.TrimLeft(code, "0"))
}

// secureEqual, imzaları sabit sürede karşılaştırır. Bayt bayt sızdıran
// bir karşılaştırma, saldırganın doğru imzayı deneyerek bulmasına
// olanak verir.
func secureEqual(expected, incoming string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}
