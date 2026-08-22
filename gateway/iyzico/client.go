package iyzico

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/transport"
)

// driverName, hata bağlamlarında ve günlüklerde kullanılan sürücü adı.
const driverName = "iyzico"

// client, iyzico API'sine IYZWSv2 kimlik doğrulamasıyla istek atar.
//
// İmza şeması:
//
//	signature  = hex(hmac_sha256(randomKey + uriPath + body, secretKey))
//	authString = "apiKey:{apiKey}&randomKey:{randomKey}&signature:{signature}"
//	Authorization: "IYZWSv2 " + base64(authString)
//	x-iyzi-rnd: randomKey
//
// İmza gövdenin tam olarak gönderilen hâli üzerinden hesaplanır. Bu
// yüzden gövde bir kez kodlanır ve aynı baytlar hem imzada hem istekte
// kullanılır; yeniden kodlamak (anahtar sırası ya da kaçış biçimi
// değişebilir) imzayı sessizce bozar.
type client struct {
	apiKey    string
	secretKey string
	transport *transport.Client
}

// post, imzalı bir JSON isteği gönderir ve yanıtı kayıt olarak döndürür.
func (c *client) post(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	body, err := encodeBody(payload)
	if err != nil {
		return nil, err
	}

	randomKey, err := newRandomKey()
	if err != nil {
		return nil, err
	}

	header := http.Header{}
	header.Set("Authorization", c.authorizationHeader(path, body, randomKey))
	header.Set("x-iyzi-rnd", randomKey)

	return c.transport.PostJSON(ctx, path, body, header)
}

// authorizationHeader, IYZWSv2 başlığını üretir.
func (c *client) authorizationHeader(path string, body []byte, randomKey string) string {
	signature := hmacHex(c.secretKey, randomKey+uriPath(path)+string(body))

	authString := "apiKey:" + c.apiKey + "&randomKey:" + randomKey + "&signature:" + signature

	return "IYZWSv2 " + base64.StdEncoding.EncodeToString([]byte(authString))
}

// encodeBody, gövdeyi imzada ve istekte kullanılacak tek bir bayt
// dizisine kodlar.
//
// HTML kaçışı kapatılır: encoding/json varsayılan olarak '<', '>' ve
// '&' karakterlerini < biçiminde yazar, bu da adres alanlarında
// gereksiz yere farklı bir gövde üretir. Encoder her kodlamanın sonuna
// satır sonu eklediği için o da atılır — imzaya girerse gönderilen
// gövdeyle imzalanan gövde ayrışır.
func encodeBody(payload map[string]any) ([]byte, error) {
	var buffer bytes.Buffer

	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(payload); err != nil {
		return nil, anadolupay.PaymentFailedError(
			"iyzico isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName},
		)
	}

	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// uriPath, imzaya giren yolu döndürür; query string imzaya dâhil
// edilmez.
func uriPath(path string) string {
	if position := strings.IndexByte(path, '?'); position != -1 {
		return path[:position]
	}

	return path
}

// newRandomKey, iyzico'nun her istekte beklediği tekrar etmeyen
// anahtarı üretir.
func newRandomKey() (string, error) {
	suffix := make([]byte, 4)

	if _, err := rand.Read(suffix); err != nil {
		return "", anadolupay.PaymentFailedError(
			"iyzico isteği için rastgele anahtar üretilemedi",
			map[string]any{"driver": driverName},
		)
	}

	return anadolupay.StringValue(time.Now().UnixMilli()) + hex.EncodeToString(suffix), nil
}
