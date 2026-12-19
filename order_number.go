package anadolupay

import (
	"crypto/rand"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// orderAlphabet, sipariş numarasının rastgele bölümünde kullanılan
// karakter kümesidir.
//
// Küme bilinçli olarak A-Z0-9 ile sınırlıdır. Bazı bankalar küçük harf
// ya da noktalama içeren sipariş numarasını reddeder, bir kısmı da
// numarayı imzaya soktuğu için harf büyüklüğünü değiştirip hash'i bozar.
const orderAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// orderPrefixPattern, ön ekte kabul edilen karakterleri tanımlar. Tire
// ve alt çizgi okunabilirlik için serbesttir. Bunun dışındaki noktalama
// bankalarda güvenilir biçimde geçmiyor.
var orderPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)

const (
	// minOrderRandomLength, rastgele bölümün en kısa uzunluğudur.
	//
	// Bunun altında çakışma olasılığı gerçek trafikte ihmal edilebilir
	// değildir. 4 karakterde ~1.7 milyon olasılık vardır ve doğum günü
	// paradoksu yüzünden birkaç bin siparişte çakışma beklenir hâle gelir.
	minOrderRandomLength = 6

	// defaultOrderRandomLength, seçenek verilmediğinde kullanılan
	// rastgele bölüm uzunluğudur.
	defaultOrderRandomLength = 10
)

// Sipariş numarası üretimini yapılandıran ortam değişkenleri.
const (
	envOrderPrefix = "ANADOLUPAY_ORDER_PREFIX"
	envOrderLength = "ANADOLUPAY_ORDER_LENGTH"
)

// OrderNumberOption, [MakeOrderNumber] davranışını değiştirir.
//
// Seçeneklerin fonksiyon olmasının nedeni "verilmedi" ile "boş verildi"
// ayrımıdır. WithPrefix("") ön eki açıkça kaldırır ve ortam
// değişkenine düşmez, seçeneği hiç vermemek ise ortam değişkenini
// okur. Bu ayrım bir yapı alanıyla (string) yapılamaz.
type OrderNumberOption func(*orderNumberConfig)

type orderNumberConfig struct {
	prefix *string
	length *int
}

// WithOrderPrefix, sipariş numarasının başına eklenecek sabit ön eki
// belirler (örn. "ODM-").
func WithOrderPrefix(prefix string) OrderNumberOption {
	return func(config *orderNumberConfig) { config.prefix = &prefix }
}

// WithOrderLength, rastgele bölümün karakter sayısını belirler. En az
// 6 olmalıdır.
func WithOrderLength(length int) OrderNumberOption {
	return func(config *orderNumberConfig) { config.length = &length }
}

// MakeOrderNumber, yeni bir sipariş numarası üretir (örn. "ODM-4KX9AB2Q7T").
//
// Sipariş numarası bankada kalıcı bir anahtardır. Aynı numara ikinci
// kez gönderildiğinde banka işlemi reddeder ve numara iade/sorgulamada
// da kullanıldığı için sonradan değiştirilemez. Bu yüzden numara
// rastgele üretilir. Sayaç tutmak kalıcı depolama ve kilit gerektirir,
// çakışması da sessizce olur.
//
// Seçenek verilmezse ANADOLUPAY_ORDER_PREFIX ve ANADOLUPAY_ORDER_LENGTH
// ortam değişkenlerine düşer. Paketin geri kalanı ortam değişkeni
// okumaz. Burada okunması .env ile ön ek tanımlamayı mümkün kılmak
// içindir ve değişken tanımlı değilse davranış değişmez (ön eksiz, 10
// karakter).
func MakeOrderNumber(options ...OrderNumberOption) (string, error) {
	config := orderNumberConfig{}
	for _, option := range options {
		option(&config)
	}

	prefix := os.Getenv(envOrderPrefix)
	if config.prefix != nil {
		prefix = *config.prefix
	}

	length := defaultOrderRandomLength

	if config.length != nil {
		length = *config.length
	} else if envValue, ok := envOrderLengthValue(); ok {
		length = envValue
	}

	if !orderPrefixPattern.MatchString(prefix) {
		return "", PaymentFailedError(
			fmt.Sprintf(
				"sipariş numarası ön eki yalnızca harf, rakam, '-' ve '_' içerebilir; %q verildi",
				prefix,
			),
			map[string]any{"prefix": prefix},
		)
	}

	if length < minOrderRandomLength {
		return "", PaymentFailedError(
			fmt.Sprintf(
				"sipariş numarasının rastgele bölümü en az %d karakter olmalı; %d verildi",
				minOrderRandomLength, length,
			),
			map[string]any{"length": length},
		)
	}

	suffix, err := randomOrderSuffix(length)
	if err != nil {
		return "", err
	}

	return prefix + suffix, nil
}

// envOrderLengthValue, ANADOLUPAY_ORDER_LENGTH değerini sayıya çevirir.
//
// Değer sayıya çevrilemiyorsa sessizce varsayılana düşmek yerine
// geçersiz uzunluk olarak geçirilir (0 döner) ki hata mesajı neyin
// yanlış yazıldığını gösterebilsin.
func envOrderLengthValue() (int, bool) {
	raw := strings.TrimSpace(os.Getenv(envOrderLength))
	if raw == "" {
		return 0, false
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, true
	}

	return value, true
}

// randomOrderSuffix, kriptografik olarak güvenli rastgele karakterlerden
// oluşan bir dizgi üretir.
func randomOrderSuffix(length int) (string, error) {
	// 256, alfabe uzunluğuna (36) tam bölünmediği için baytların en
	// büyük dört değeri (252-255) atılır. Bu eleme olmadan alfabenin ilk
	// dört karakteri diğerlerinden yaklaşık %1.6 daha sık çıkardı. Küçük
	// ama gereksiz bir sapma.
	const limit = 256 - (256 % len(orderAlphabet))

	suffix := make([]byte, 0, length)
	buffer := make([]byte, length)

	for len(suffix) < length {
		if _, err := rand.Read(buffer); err != nil {
			return "", PaymentFailedError(
				"sipariş numarası için rastgele veri üretilemedi",
				map[string]any{"length": length},
			)
		}

		for _, value := range buffer {
			if int(value) >= limit {
				continue
			}

			suffix = append(suffix, orderAlphabet[int(value)%len(orderAlphabet)])

			if len(suffix) == length {
				break
			}
		}
	}

	return string(suffix), nil
}
