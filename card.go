package anadolupay

import "strings"

// CardData, kredi kartı bilgisini taşır.
//
// Bu yapı asla loglanmamalı ve kalıcı olarak saklanmamalıdır. Kazara
// sızmayı zorlaştırmak için [CardData.String] ve [CardData.GoString]
// maskeli gösterim döndürür. fmt paketiyle basılan bir kart nesnesi
// kart numarasını açığa çıkarmaz.
//
//	fmt.Printf("%v",   card) // 454671******7894
//	fmt.Printf("%+v",  card) // 454671******7894
//	fmt.Printf("%#v",  card) // anadolupay.CardData{...maskelenmiş...}
//
// Yine de yansıma (reflection) ile alanları tek tek okuyan bir
// günlükleyici bu korumayı aşar. Yapıyı hiç loglamamak tek güvenli yoldur.
type CardData struct {
	// Number, kart numarasıdır. Yalnızca rakam içermelidir.
	// [CardFromMap] bunu garanti eder, doğrudan kurulan yapılarda
	// çağıranın sorumluluğundadır.
	Number string

	// ExpireMonth, son kullanma ayıdır. İki hane (örn. "01").
	ExpireMonth string

	// ExpireYear, son kullanma yılıdır. İki veya dört hane
	// (örn. "30" veya "2030").
	ExpireYear string

	CVV string

	HolderName string

	// Type, kart markasıdır (visa, mastercard, troy, amex). Bazı
	// bankalarda zorunludur.
	Type string
}

// cardFieldAliases, gevşek bir kayıttan kart okunurken denenecek
// anahtar adlarını sırayla tanımlar. Farklı isimlendirmeler, kart
// verisinin genellikle bir HTTP formundan ya da JSON gövdesinden
// geldiği için gereklidir.
var cardFieldAliases = struct {
	number, month, year, cvv, holder, cardType []string
}{
	number:   []string{"number", "cardNumber", "card_number"},
	month:    []string{"expireMonth", "expire_month", "month"},
	year:     []string{"expireYear", "expire_year", "year"},
	cvv:      []string{"cvv", "cvc", "cvv2"},
	holder:   []string{"holderName", "holder_name", "cardHolderName", "card_holder_name", "name"},
	cardType: []string{"type", "cardType", "card_type"},
}

// CardFromMap, gevşek bir kayıttan (farklı anahtar isimleriyle) kart
// nesnesi üretir. Zorunlu alanlardan biri eksikse hata döner.
func CardFromMap(card map[string]any) (*CardData, error) {
	number := pullString(card, cardFieldAliases.number)
	month := pullString(card, cardFieldAliases.month)
	year := pullString(card, cardFieldAliases.year)
	cvv := pullString(card, cardFieldAliases.cvv)

	required := []struct {
		field string
		value string
	}{
		{"number", number},
		{"expireMonth", month},
		{"expireYear", year},
		{"cvv", cvv},
	}

	for _, item := range required {
		if item.value == "" {
			return nil, PaymentFailedError(
				"kart bilgisi eksik: "+item.field+" alanı zorunludur",
				map[string]any{"field": item.field},
			)
		}
	}

	return &CardData{
		Number:      digitsOf(number),
		ExpireMonth: leftPad(month, 2),
		ExpireYear:  year,
		CVV:         cvv,
		HolderName:  pullString(card, cardFieldAliases.holder),
		Type:        pullString(card, cardFieldAliases.cardType),
	}, nil
}

// ExpireYearShort, son kullanma yılını iki haneli döndürür ("30").
func (c CardData) ExpireYearShort() string {
	if len(c.ExpireYear) <= 2 {
		return c.ExpireYear
	}

	return c.ExpireYear[len(c.ExpireYear)-2:]
}

// ExpireYearLong, son kullanma yılını dört haneli döndürür ("2030").
func (c CardData) ExpireYearLong() string {
	if len(c.ExpireYear) == 4 {
		return c.ExpireYear
	}

	return "20" + c.ExpireYearShort()
}

// Expiry, son kullanma tarihini istenen kalıpta döndürür. Desteklenen
// yer tutucular. 'm' (ay), 'y' (yıl kısa), 'Y' (yıl uzun).
//
//	card.Expiry("m/y")  // "01/30"
//	card.Expiry("Ym")   // "203001"
//
// Bankaların son kullanma tarihi biçimleri birbirine benzemez ve bu
// dizgi çoğu zaman imzaya girer. Biçimi sürücüde elle kurmak yerine
// buradan geçirmek biçim hatalarını tek yerde toplar.
func (c CardData) Expiry(format string) string {
	return strings.NewReplacer(
		"Y", c.ExpireYearLong(),
		"y", c.ExpireYearShort(),
		"m", c.ExpireMonth,
	).Replace(format)
}

// Masked, kart numarasını maskeler. İlk altı ve son dört hane korunur.
// Loglama için güvenli gösterim budur.
func (c CardData) Masked() string {
	length := len(c.Number)

	if length <= 10 {
		return strings.Repeat("*", length)
	}

	return c.Number[:6] + strings.Repeat("*", length-10) + c.Number[length-4:]
}

// String, kart nesnesinin fmt ile basılan gösterimidir ve yalnızca
// maskeli numarayı verir.
func (c CardData) String() string { return c.Masked() }

// GoString, %#v biçiminde bile kart numarasının açığa çıkmamasını
// sağlar.
func (c CardData) GoString() string {
	return "anadolupay.CardData{Number:" + c.Masked() +
		", ExpireMonth:" + c.ExpireMonth +
		", ExpireYear:" + c.ExpireYear +
		", CVV:[gizlendi], HolderName:" + c.HolderName +
		", Type:" + c.Type + "}"
}
