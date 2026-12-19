package anadolupay

import (
	"regexp"
	"sort"
	"strings"
)

// Redacted, gizlenen alanların yerine yazılan değerdir.
const Redacted = "[gizlendi]"

// redactedKeys, değeri hiçbir koşulda loglanmayacak alan adlarıdır.
//
// Liste hem yapılandırılmış nesnelerde hem ham gövdelerde kullanılır.
// Bu yüzden sağlayıcıların farklı isimlendirmelerini birlikte taşır.
var redactedKeys = map[string]bool{
	"cvv":              true,
	"cvv2":             true,
	"cv2":              true,
	"cvc":              true,
	"cvc2":             true,
	"cardcvv2":         true,
	"cvv2val":          true,
	"kk_cvc":           true,
	"cvcnumber":        true,
	"cardcvv":          true,
	"cvcno":            true,
	"password":         true,
	"userpass":         true,
	"merchantpassword": true,
	"client_password":  true,
	"clientpassword":   true,
	"hashpassword":     true,
	"secret_key":       true,
	"secretkey":        true,
	"guid":             true,
	"apipass":          true,
	"apikey":           true,
	"api_key":          true,
	"merchant_key":     true,
	"merchant_salt":    true,
	"checkkey":         true,
	"sessiontoken":     true,
	"cardtoken":        true,
	"client_secret":    true,
}

// panKeys, kart numarası taşıdığı bilinen alan adlarıdır. Bu alanlarda
// değer Luhn denetimini geçmese bile (hatalı girilmiş ya da uydurma
// bir numara olabilir) maskelenir.
var panKeys = map[string]bool{
	"pan":         true,
	"cardnumber":  true,
	"card_number": true,
	"cardno":      true,
	"card_no":     true,
	"ccno":        true,
	"kk_no":       true,
	"creditcard":  true,
	"credit_card": true,
	"number":      true,
	"cc_number":   true,
}

var (
	// xmlElementPattern, niteliksiz bir XML düğümünü yakalar. Açılış ve
	// kapanış etiketinin aynı olduğu, geri başvuru (backreference)
	// yerine eşleşme sonrası karşılaştırmayla denetlenir. Go'nun RE2
	// motoru geri başvuru desteklemez.
	xmlElementPattern = regexp.MustCompile(`<([A-Za-z_][\w.:-]*)>([^<]*)</([A-Za-z_][\w.:-]*)>`)

	// longDigitPattern, kart numarası uzunluğundaki bitişik, boşluklu
	// veya tireli sayı dizilerini yakalar. Yakalananlar ayrıca Luhn
	// denetiminden geçirilir.
	longDigitPattern = regexp.MustCompile(`\b\d(?:[\s-]?\d){12,18}\b`)

	jsonKeyPattern *regexp.Regexp
	formKeyPattern *regexp.Regexp

	nonDigitsPattern = regexp.MustCompile(`[^0-9]`)
	panShapePattern  = regexp.MustCompile(`^[\d\s-]+$`)
)

func init() {
	// Anahtarlar sıralı birleştirilir. Desen dizgisinin çalışmadan
	// çalışmaya aynı kalması, hata ayıklamayı ve karşılaştırmayı
	// mümkün kılar.
	keys := make([]string, 0, len(redactedKeys))
	for key := range redactedKeys {
		keys = append(keys, regexp.QuoteMeta(key))
	}

	sort.Strings(keys)

	alternation := strings.Join(keys, "|")

	jsonKeyPattern = regexp.MustCompile(`(?i)"(` + alternation + `)"\s*:\s*(?:"[^"]*"|\d+)`)
	formKeyPattern = regexp.MustCompile(`(?i)\b(` + alternation + `)=[^&\s]*`)
}

// Scrub, bir değeri loglanmaya uygun hâle getirir. Kart numarası
// biçimindeki dizgileri maskeler, gizli anahtarların değerlerini siler.
//
// Log kayıtları PCI-DSS kapsamında kart verisi barındıramaz. Bu işlev
// loglamanın kendisinin bir güvenlik açığına dönüşmesini engeller.
//
// İki katmanlı çalışır. Anahtar adına göre (yapılandırılmış kayıtlar
// için) ve değerin biçimine göre (kart numarası gibi görünen her dizgi,
// anahtarı ne olursa olsun maskelenir).
//
// map[string]any, map[string]string ve []any içeriklerini iç içe
// gezer. Anahtarsız duran değerler (dizi elemanları, çıplak dizgiler)
// yalnızca biçimlerine göre denetlenir ve kart numarası biçimindeyse
// maskelenir.
//
// Bu üç kapsayıcının dışındaki tipler (örneğin çağıranın kendi
// yapıları) olduğu gibi döndürülür. Yansımayla alan gezmek,
// beklenmeyen tiplerde sessizce yanlış sonuç üretme riski taşır. Kendi
// yapılarınızı loglamadan önce kayda çevirin.
func Scrub(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return ScrubMap(typed)

	case map[string]string:
		scrubbed := make(map[string]string, len(typed))
		for key, item := range typed {
			scrubbed[key] = ScrubField(key, item)
		}

		return scrubbed

	case []any:
		scrubbed := make([]any, len(typed))
		for index, item := range typed {
			scrubbed[index] = Scrub(item)
		}

		return scrubbed

	default:
		// Anahtarsız değerler yalnızca biçimlerine göre denetlenir. Bir
		// dizinin doğrudan içinde duran kart numarası da bu yoldan
		// maskelenir. PHP ve Node sürümleri bu durumu kaçırıyordu çünkü
		// temizlemeyi yalnızca anahtarlı alanlara uyguluyorlardı.
		if text := toString(typed); LooksLikeCardNumber(text) {
			return MaskPAN(text)
		}

		return value
	}
}

// ScrubMap, bir kaydı temizler ve kayıt olarak döndürür.
func ScrubMap(record map[string]any) map[string]any {
	if record == nil {
		return nil
	}

	scrubbed := make(map[string]any, len(record))

	for key, value := range record {
		switch typed := value.(type) {
		case map[string]any, map[string]string, []any:
			scrubbed[key] = Scrub(typed)

		case nil:
			scrubbed[key] = nil

		default:
			scrubbed[key] = ScrubField(key, toString(typed))
		}
	}

	return scrubbed
}

// ScrubField, tek bir alanı adına ve değerine göre temizler.
func ScrubField(key, value string) string {
	normalized := strings.ToLower(strings.TrimSpace(key))

	if redactedKeys[normalized] {
		return Redacted
	}

	if panKeys[normalized] && hasPANLength(value) {
		return MaskPAN(value)
	}

	if LooksLikeCardNumber(value) {
		return MaskPAN(value)
	}

	return value
}

// ScrubBody, ham bir gövdeyi (XML, JSON veya form-encoded) temizler.
//
// Gövde zaten kodlanmış olduğu için anahtar bazlı temizleme desenle
// yapılır. Ardından kart numarası biçimindeki tüm sayı dizileri
// maskelenir.
func ScrubBody(body string) string {
	if body == "" {
		return body
	}

	return maskCardNumbersIn(redactKnownKeysIn(body))
}

// LooksLikeCardNumber, bir dizginin kart numarası olup olmadığını Luhn
// algoritmasıyla belirler.
//
// Yalnızca hane sayısına bakmak yetmez. Uzun sipariş numaraları, tutar
// alanları ve zaman damgaları da uzun sayı dizileridir. Luhn denetimi
// bu yanlış pozitifleri eler.
func LooksLikeCardNumber(value string) bool {
	trimmed := strings.TrimSpace(value)

	if trimmed == "" || !panShapePattern.MatchString(trimmed) {
		return false
	}

	digits := digitsOf(trimmed)

	if len(digits) < 13 || len(digits) > 19 {
		return false
	}

	return passesLuhn(digits)
}

// MaskPAN, kart numarasını maskeler. İlk altı ve son dört hane korunur.
func MaskPAN(pan string) string {
	digits := digitsOf(pan)
	length := len(digits)

	if length < 12 {
		return strings.Repeat("*", length)
	}

	return digits[:6] + strings.Repeat("*", length-10) + digits[length-4:]
}

func redactKnownKeysIn(body string) string {
	body = xmlElementPattern.ReplaceAllStringFunc(body, func(match string) string {
		groups := xmlElementPattern.FindStringSubmatch(match)
		if groups == nil {
			return match
		}

		opening, closing := groups[1], groups[3]

		// Açılış ve kapanış etiketi farklıysa dokunulmaz. Bu geçerli
		// bir düğüm değildir ve etiketi yeniden kurmak gövdeyi bozar.
		if !strings.EqualFold(opening, closing) {
			return match
		}

		if !redactedKeys[strings.ToLower(opening)] {
			return match
		}

		return "<" + opening + ">" + Redacted + "</" + closing + ">"
	})

	body = jsonKeyPattern.ReplaceAllString(body, `"$1":"`+Redacted+`"`)
	body = formKeyPattern.ReplaceAllString(body, `${1}=`+Redacted)

	return body
}

func maskCardNumbersIn(body string) string {
	return longDigitPattern.ReplaceAllStringFunc(body, func(match string) string {
		digits := digitsOf(match)
		if !passesLuhn(digits) {
			return match
		}

		return MaskPAN(digits)
	})
}

// hasPANLength, değerin kart numarası uzunluğunda salt rakam olup
// olmadığını bildirir.
func hasPANLength(value string) bool {
	trimmed := strings.TrimSpace(value)

	if !panShapePattern.MatchString(trimmed) {
		return false
	}

	length := len(digitsOf(trimmed))

	return length >= 13 && length <= 19
}

func digitsOf(value string) string {
	return nonDigitsPattern.ReplaceAllString(value, "")
}

// passesLuhn, kart numarası kontrol hanesi doğrulamasını uygular.
func passesLuhn(digits string) bool {
	if digits == "" {
		return false
	}

	sum := 0
	double := false

	for index := len(digits) - 1; index >= 0; index-- {
		character := digits[index]

		if character < '0' || character > '9' {
			return false
		}

		digit := int(character - '0')

		if double {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}

		sum += digit
		double = !double
	}

	return sum%10 == 0
}
