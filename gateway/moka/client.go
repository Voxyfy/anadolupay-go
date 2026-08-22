package moka

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
)

const (
	driverName = "moka"

	// resultSuccess, isteğin Moka tarafında işlenebildiğini bildirir.
	// Bu, bankanın ödemeyi onayladığı anlamına gelmez — onu IsSuccessful
	// söyler.
	resultSuccess = "Success"

	// defaultWrapper, servislerin çoğunun istek gövdesini beklediği
	// sarmalayıcıdır.
	defaultWrapper = "PaymentDealerRequest"

	// binWrapper, BIN sorgusunun beklediği sarmalayıcıdır. Yanlış
	// sarmalayıcıya InvalidRequest döner.
	binWrapper = "BankCardInformationRequest"
)

// post, kimlik bloğunu ekleyip isteği gönderir ve Data zarfını açar.
func (g *Gateway) post(
	ctx context.Context,
	path string,
	request map[string]any,
	wrapper string,
) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{
		"PaymentDealerAuthentication": map[string]any{
			"DealerCode": g.dealerCode,
			"Username":   g.username,
			"Password":   g.password,
			"CheckKey":   g.checkKey(),
		},
		wrapper: request,
	})
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"Moka isteği JSON olarak kodlanamadı",
			map[string]any{"driver": driverName},
		)
	}

	response, err := g.transport.PostJSON(ctx, path, body, nil)
	if err != nil {
		return nil, err
	}

	// Moka isteği hiç işleyemediyse Data null gelir ve hata kodu dış
	// zarfta durur. Bunu "banka reddetti" ile karıştırmamak gerekir:
	// biri yapılandırma ya da istek hatası, öteki bir iş kuralı reddi.
	if code := driver.Pick(response, "ResultCode"); code != "" && code != resultSuccess {
		message := driver.Pick(response, "ResultMessage")
		if message == "" {
			message = code
		}

		return nil, anadolupay.PaymentFailedError(message, map[string]any{
			"driver":     driverName,
			"resultCode": code,
		})
	}

	if data, ok := response["Data"].(map[string]any); ok {
		return data, nil
	}

	return response, nil
}

// checkKey, Moka'nın her istekte beklediği kimlik anahtarıdır:
//
//	sha256hex(DealerCode + "MK" + Username + "PD" + Password)
//
// Bu anahtar isteğe göre değişmez; sabittir. Yani bir istek imzası
// değil, bir kimlik doğrulama parolasıdır ve gövdeyi korumaz — gövdenin
// yolda değiştirilmesine karşı koruma TLS'ten gelir.
func (g *Gateway) checkKey() string {
	sum := sha256.Sum256([]byte(g.dealerCode + "MK" + g.username + "PD" + g.password))

	return hex.EncodeToString(sum[:])
}

// resultHash, dönüş sonucunu okumak için kullanılan hash'i üretir.
//
// Moka ödemenin başarılı olup olmadığını ayrı bir alanda bildirmez:
// CodeForHash değerinin sonuna T (başarılı) veya F (başarısız) eklenip
// sha256'sı alınır ve sonuç hashValue olarak gönderilir. Dönüşteki
// resultCode başarılı işlemlerde boş gelir; sonucu okumanın tek yolu
// bu hash'tir.
//
// Doküman kodun büyük harfli olmasını şart koşar.
func resultHash(codeForHash, result string) string {
	sum := sha256.Sum256([]byte(upper(codeForHash) + result))

	return hex.EncodeToString(sum[:])
}

// secureEqual, hash'leri sabit sürede karşılaştırır.
func secureEqual(expected, incoming string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}
