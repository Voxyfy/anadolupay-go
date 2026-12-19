package garanti

import (
	"crypto/sha1"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"github.com/Voxyfy/anadolupay-go/internal/driver"
)

const driverName = "garanti"

// upperSHA512, Garanti'nin beklediği biçimde özet üretir. Onaltılık ve
// BÜYÜK harf. Küçük harfli bir özet imza denetimini her zaman düşürür.
func upperSHA512(value string) string {
	sum := sha512.Sum512([]byte(value))

	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// upperSHA1, securityData için kullanılan özeti üretir.
func upperSHA1(value string) string {
	sum := sha1.Sum([]byte(value))

	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// securityData, imzaların ikinci bileşenidir.
//
//	sha1(şifre + terminal numarasının dokuz haneye sıfır dolgulusu)
//
// İptal ve iade işlemlerinde normal şifre yerine iade şifresi
// kullanılır. Bu ayrım kolay atlanıyor ve atlandığında yalnızca
// iade/iptal istekleri imza hatası verir. Satış çalıştığı için sorun
// üretime kadar görünmez.
func (g *Gateway) securityData(transactionType string) string {
	password := g.password

	if transactionType == typeVoid || transactionType == typeRefund {
		password = g.refundPassword
	}

	return upperSHA1(password + padTerminal(g.terminalID))
}

// padTerminal, terminal numarasını dokuz haneye sıfırla doldurur.
func padTerminal(terminalID string) string {
	if len(terminalID) >= 9 {
		return terminalID
	}

	return strings.Repeat("0", 9-len(terminalID)) + terminalID
}

// create3DHash, 3D formunun imzasını üretir.
//
// Alanlar aralarında ayraç olmadan, sabit bir sırada birleştirilir.
// Sıra bankaca belirlenmiştir. Değiştirmek imzayı bozar.
func (g *Gateway) create3DHash(fields formFields) string {
	return upperSHA512(strings.Join([]string{
		fields.TerminalID,
		fields.OrderID,
		fields.Amount,
		fields.CurrencyCode,
		fields.SuccessURL,
		fields.ErrorURL,
		fields.TransactionType,
		fields.InstallmentCount,
		g.secretKey,
		g.securityData(fields.TransactionType),
	}, ""))
}

// createRequestHash, XML isteğinin Terminal.HashData alanını üretir.
//
// İmzaya yalnızca beş alan ve securityData girer. İsteğin geri kalanı
// imzalanmaz. Bayi kodunun imza hesaplandıktan sonra eklenebilmesinin
// nedeni budur.
func (g *Gateway) createRequestHash(
	orderID, cardNumber, amount, currencyCode, transactionType string,
) string {
	return upperSHA512(strings.Join([]string{
		orderID,
		g.terminalID,
		cardNumber,
		amount,
		currencyCode,
		g.securityData(transactionType),
	}, ""))
}

// checkCallbackHash, dönüş imzasını doğrular.
//
// Garanti imzaya giren alanların adlarını dönüşün hashparams alanında
// iki nokta ile ayırarak bildirir. İmza o alanların değerlerinin sırayla
// birleştirilmesiyle hesaplanır.
func (g *Gateway) checkCallbackHash(payload map[string]any) bool {
	incoming := driver.Pick(payload, "hash")
	parameters := driver.Pick(payload, "hashparams")

	if incoming == "" || parameters == "" {
		return false
	}

	// Zorunlu alan kümesi Garanti banka dönüş şemasına dayanır. Gerçek
	// hashparams listesinde sipariş numarası `oid` adıyla yer alır.
	fields, ok := driver.ParseSignedFields(
		parameters,
		":",
		[][]string{{"oid", "orderid"}, {"mdstatus"}, {"procreturncode"}},
		[]string{"hash", "hashparams"},
	)
	if !ok {
		return false
	}

	// İmza `oid` üzerinden hesaplanırken sürücü sipariş numarasını `orderid`
	// alanından okur. İkisi birlikte gelip farklılaşırsa doğrulama reddedilir.
	oid := driver.Pick(payload, "oid")
	orderID := driver.Pick(payload, "orderid")
	if oid != "" && orderID != "" && oid != orderID {
		return false
	}

	var values strings.Builder

	for _, field := range fields {
		values.WriteString(driver.Pick(payload, field))
	}

	expected := upperSHA512(values.String() + g.secretKey)

	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}
