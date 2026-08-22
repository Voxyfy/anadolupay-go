package anadolupay

import (
	"regexp"
	"strconv"
	"strings"
)

// Money, bir para tutarını taşır.
//
// Tutar her zaman kuruş cinsinden int64'tür. Ödeme yolunda kayan nokta
// aritmetiği yapılmaz: 0.1 + 0.2 != 0.3 olduğu için kayan noktayla
// hesaplanan bir tutar, imzaya giren dizgiyi bir kuruş kaydırabilir ve
// banka işlemi reddeder.
//
// Bankalar aynı tutarı üç ayrı biçimde ister; bu yüzden üç ayrı
// biçimlendirici vardır:
//
//	19990 kuruş → MinorUnitsString() => "19990"  (Garanti, PosNet, Kuveyt Türk)
//	              DecimalString()    => "199.90" (Akbank POS, PayFlex, iyzico)
//	              NaturalString()    => "199.9"  (NestPay, PayFor)
//
// Alanları dışa kapalı olduğu için Money değişmezdir ve karşılaştırma
// operatörüyle (==) doğrudan kıyaslanabilir. Sıfır değeri (Money{})
// para birimi taşımaz; bu yüzden tutarlar yapıcılardan üretilmelidir.
type Money struct {
	minorUnits int64
	currency   string
}

// decimalPattern, ondalıklı tutar dizgisinin kabul edilen biçimidir.
var decimalPattern = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// FromMinorUnits, kuruş cinsinden tam sayıdan tutar üretir. Kesinlik
// kaybı olmayan tek yol budur; mümkün olan her yerde bu tercih edilmeli.
func FromMinorUnits(minorUnits int64, currency string) Money {
	return Money{minorUnits: minorUnits, currency: normalizeCurrency(currency)}
}

// ParseDecimal, ondalıklı bir tutar dizgisinden ("199.90", "199,90")
// tutar üretir.
//
// Çevrim kayan nokta üzerinden değil, tam sayı üzerinden yapılır:
// dizgi tam ve ondalık kısmına ayrılır, ondalık kısım iki haneye
// yuvarlanır. Böylece "199.90" her zaman tam olarak 19990 kuruş olur.
func ParseDecimal(amount, currency string) (Money, error) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(amount), ",", ".")

	if !decimalPattern.MatchString(cleaned) {
		return Money{}, PaymentFailedError(
			"geçersiz tutar: "+amount,
			map[string]any{"amount": amount},
		)
	}

	negative := strings.HasPrefix(cleaned, "-")
	cleaned = strings.TrimPrefix(cleaned, "-")

	whole, fraction, _ := strings.Cut(cleaned, ".")

	units, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return Money{}, PaymentFailedError(
			"tutar int64 aralığının dışında: "+amount,
			map[string]any{"amount": amount},
		)
	}

	cents, carry := centsFromFraction(fraction)
	minorUnits := units*100 + cents + carry*100

	if negative {
		minorUnits = -minorUnits
	}

	return Money{minorUnits: minorUnits, currency: normalizeCurrency(currency)}, nil
}

// FromFloat, kayan noktalı bir tutardan tutar üretir.
//
// Kayan noktanın ikili gösterim artığı kuruşa taşmasın diye iki
// ondalık haneye yuvarlanır. Yine de bu yol kesinlik garantisi
// vermez — tutar bir dizgiden ya da tam sayıdan geliyorsa
// [ParseDecimal] veya [FromMinorUnits] kullanılmalıdır.
func FromFloat(amount float64, currency string) Money {
	minorUnits := int64(amount*100 + copysignHalf(amount))

	return Money{minorUnits: minorUnits, currency: normalizeCurrency(currency)}
}

// MinorUnits, tutarı kuruş cinsinden döndürür.
func (m Money) MinorUnits() int64 { return m.minorUnits }

// Currency, alfabetik para birimi kodunu döndürür.
func (m Money) Currency() string { return m.currency }

// DecimalString, sabit iki ondalıklı gösterimi döndürür: "199.90".
func (m Money) DecimalString() string {
	sign := ""
	absolute := m.minorUnits

	if absolute < 0 {
		sign = "-"
		absolute = -absolute
	}

	return sign + strconv.FormatInt(absolute/100, 10) + "." +
		leftPad(strconv.FormatInt(absolute%100, 10), 2)
}

// NaturalString, NestPay ve PayFor'un beklediği doğal biçimi döndürür:
// "199.9", "100" — gereksiz sondaki sıfırlar atılır.
//
// İmza bu dizgiden hesaplandığı için biçimin birebir korunması
// zorunludur: "199.90" gönderilen bir yerde "199.9" beklenmesi hash'i
// bozar ve işlem reddedilir.
func (m Money) NaturalString() string {
	decimal := m.DecimalString()

	trimmed := strings.TrimRight(decimal, "0")
	trimmed = strings.TrimSuffix(trimmed, ".")

	return trimmed
}

// MinorUnitsString, kuruş cinsinden tutarın dizgi hâlini döndürür: "19990".
func (m Money) MinorUnitsString() string {
	return strconv.FormatInt(m.minorUnits, 10)
}

// NumericCurrency, para biriminin sayısal ISO 4217 kodunu döndürür: "949".
func (m Money) NumericCurrency() (string, error) {
	return CurrencyNumeric(m.currency)
}

// WithAmount, aynı para biriminde yeni bir tutar üretir.
func (m Money) WithAmount(minorUnits int64) Money {
	return Money{minorUnits: minorUnits, currency: m.currency}
}

// IsZero, tutarın sıfır olup olmadığını bildirir.
func (m Money) IsZero() bool { return m.minorUnits == 0 }

// String, tutarı insan okur biçimde döndürür: "199.90 TRY".
func (m Money) String() string {
	if m.currency == "" {
		return m.DecimalString()
	}

	return m.DecimalString() + " " + m.currency
}

// centsFromFraction, ondalık kısmı iki haneye indirir ve gerekiyorsa
// tam kısma taşıyacak eldeyi ayrıca döndürür ("995" => 0 kuruş, 1 elde).
func centsFromFraction(fraction string) (cents, carry int64) {
	if fraction == "" {
		return 0, 0
	}

	padded := fraction + "00"
	value, _ := strconv.ParseInt(padded[:2], 10, 64)

	// Üçüncü hane yuvarlama kararını verir; yarım yukarı yuvarlanır.
	if len(fraction) > 2 && fraction[2] >= '5' {
		value++
	}

	if value >= 100 {
		return value - 100, 1
	}

	return value, 0
}

// copysignHalf, yuvarlama için işarete uygun 0.5 döndürür; kesme
// (int64 dönüşümü) sıfıra doğru yaptığı için negatif tutarlarda da
// yarım yukarı yuvarlama korunur.
func copysignHalf(value float64) float64 {
	if value < 0 {
		return -0.5
	}

	return 0.5
}

func leftPad(value string, length int) string {
	for len(value) < length {
		value = "0" + value
	}

	return value
}
