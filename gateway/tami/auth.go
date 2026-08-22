package tami

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"

	"github.com/Voxyfy/anadolupay-go"
)

const driverName = "tami"

// authToken, PG-Auth-Token başlığını üretir:
//
//	"merchantNumber:terminalNumber:hash"
//	hash = base64(sha256(merchantNumber + terminalNumber + secretKey))
func (g *Gateway) authToken() string {
	sum := sha256.Sum256([]byte(g.merchantNumber + g.terminalNumber + g.secretKey))

	return g.merchantNumber + ":" + g.terminalNumber + ":" +
		base64.StdEncoding.EncodeToString(sum[:])
}

// securityHash, gövdeye eklenecek imzayı üretir.
//
// İmza HS512 ile imzalanmış bir JWT'dir (JWS compact serileştirme):
// başlık {"alg":"HS512","typ":"JWT","kid":<anahtar kimliği>}, yük
// gövdenin bu alan hariç JSON'u, anahtar da üye işyeri panelinden alınan
// JWK "k" değeridir.
//
// Yükün anahtar sırası imzayı bozmaz: doğrulayan taraf yükü token'ın
// kendi baytlarından çözer ve imzayı o baytlar üzerinden denetler.
func (g *Gateway) securityHash(body map[string]any) (string, error) {
	header, err := json.Marshal(map[string]any{
		"alg": "HS512",
		"typ": "JWT",
		"kid": g.jwkKeyID,
	})
	if err != nil {
		return "", encodeError()
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return "", encodeError()
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(payload)

	key, err := decodeJWKKey(g.jwkKey)
	if err != nil {
		return "", err
	}

	mac := hmac.New(sha512.New, key)
	mac.Write([]byte(signingInput))

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// decodeJWKKey, JWK "k" değerini ham bayta çevirir.
//
// JWK base64url kullanır ve dolgu (padding) taşımaz; yine de panelden
// dolgulu kopyalanmış bir değeri reddetmemek için dolgulu biçim de
// denenir.
func decodeJWKKey(value string) ([]byte, error) {
	if key, err := base64.RawURLEncoding.DecodeString(value); err == nil {
		return key, nil
	}

	key, err := base64.URLEncoding.DecodeString(value)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Tami JWK anahtarı base64url olarak çözümlenemedi",
			map[string]any{"driver": driverName},
		)
	}

	return key, nil
}

// callbackHash, 3D dönüşünün imzasını hesaplar.
//
// UYARI: Tami'nin kendi dokümantasyonu bu formülü vermiyor. Alan sırası
// ve anahtarın PG-Auth-Token'daki secretKey olduğu bağımsız bir
// kaynaktan çıkarıldı; Tami'nin resmî onayı değil ve gerçek bir
// sandbox'a karşı ölçülmedi. Doğrulama Config ile kapatılabilir.
func callbackHash(secretKey string, fields []string) string {
	mac := hmac.New(sha256.New, []byte(secretKey))

	for _, field := range fields {
		mac.Write([]byte(field))
	}

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func secureEqual(expected, incoming string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}

func encodeError() error {
	return anadolupay.PaymentFailedError(
		"Tami isteği JSON olarak kodlanamadı",
		map[string]any{"driver": driverName},
	)
}
