package paycell

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
)

const driverName = "paycell"

// hash, Paycell'in özet fonksiyonudur: girdi büyük harfe çevrilir,
// sha256 alınır ve base64 kodlanır.
//
// Büyük harfe çevirme adımı atlanırsa imza hiçbir zaman tutmaz ve
// Paycell'in en sık düşülen tuzağı budur. Dikkat: çevrim ikinci
// aşamadaki base64 girdisini de kapsar — protokol böyle tanımlı.
func hash(value string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(value)))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// hashData, iki aşamalı imzayı üretir.
//
//	securityData = hash(applicationPwd + applicationName)
//	hashData     = hash(applicationName + transactionId + transactionDateTime +
//	                    responseCode + cardToken + secretKey + securityData)
//
// İstek imzasında responseCode ve cardToken boştur; yanıt imzasında
// ikisi de araya girer.
func (g *Gateway) hashData(transactionID, dateTime, responseCode, cardToken string) string {
	securityData := hash(g.applicationPassword + g.applicationName)

	return hash(
		g.applicationName + transactionID + dateTime +
			responseCode + cardToken + g.secretKey + securityData,
	)
}

// requestHash, istek imzasını üretir.
func (g *Gateway) requestHash(transactionID, dateTime string) string {
	return g.hashData(transactionID, dateTime, "", "")
}

// responseHash, yanıt imzasını üretir.
func (g *Gateway) responseHash(transactionID, dateTime, responseCode, cardToken string) string {
	return g.hashData(transactionID, dateTime, responseCode, cardToken)
}

// transactionID, 20 haneli tekil işlem numarası üretir.
func transactionID() (string, error) {
	var builder strings.Builder

	for builder.Len() < 20 {
		block, err := rand.Int(rand.Reader, big.NewInt(1_000_000_000))
		if err != nil {
			return "", anadolupay.PaymentFailedError(
				"Paycell işlem numarası üretilemedi",
				map[string]any{"driver": driverName},
			)
		}

		builder.WriteString(leftPad(block.String(), 9))
	}

	return builder.String()[:20], nil
}

// transactionDateTime, yyyyMMddHHmmssSSS biçiminde 17 haneli damga
// üretir.
//
// Damga sunucunun yerel saatinden üretilir; PHP ve Node sürümleri de
// böyle yapıyor. Paycell'in damgayı hangi saat diliminde beklediği
// belgelenmiş değil ve gerçek ortama karşı ölçülmedi — sunucu UTC'de
// çalışıyorsa bu bir sorun kaynağı olabilir.
func transactionDateTime(at time.Time) (string, error) {
	milli, err := rand.Int(rand.Reader, big.NewInt(1000))
	if err != nil {
		return "", anadolupay.PaymentFailedError(
			"Paycell zaman damgası üretilemedi",
			map[string]any{"driver": driverName},
		)
	}

	return at.Format("20060102150405") + leftPad(milli.String(), 3), nil
}

// referenceNumber, Paycell'in beklediği 20 haneli referans numarasını
// üretir.
//
// Sipariş numarası kısaysa soldan sıfırla doldurulur. Uzunsa sessizce
// kesmek yerine hata verilir: kesilen bir referans başka bir işlemle
// çakışabilir ve iade yanlış ödemeye gidebilir.
func referenceNumber(orderID string) (string, error) {
	if orderID == "" {
		return transactionID()
	}

	digits := onlyDigits(orderID)

	if len(digits) > 20 {
		return "", anadolupay.PaymentFailedError(
			"Paycell referans numarası en fazla 20 hane olabilir; "+orderID+" bu sınırı aşıyor",
			map[string]any{"driver": driverName, "orderId": orderID},
		)
	}

	if digits == "" {
		digits = "0"
	}

	return leftPad(digits, 20), nil
}

func onlyDigits(value string) string {
	var builder strings.Builder

	for _, character := range value {
		if character >= '0' && character <= '9' {
			builder.WriteRune(character)
		}
	}

	return builder.String()
}

func leftPad(value string, length int) string {
	if len(value) >= length {
		return value
	}

	return strings.Repeat("0", length-len(value)) + value
}

// minorUnits, Paycell'in kuruş cinsinden bildirdiği tutarı okur.
func minorUnits(value string) (int64, bool) {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, false
	}

	return parsed, true
}

func secureEqual(expected, incoming string) bool {
	return subtle.ConstantTimeCompare([]byte(expected), []byte(incoming)) == 1
}
