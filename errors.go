package anadolupay

import (
	"errors"
	"fmt"
	"time"
)

// Hata türleri. Çağıran taraf hata sınıfını errors.Is ile yoklar:
//
//	if errors.Is(err, anadolupay.ErrInvalidSignature) { ... }
//
// Bu değerler yalnızca sınıflandırma içindir; taşıdıkları bağlamı
// okumak için errors.As ile [Error] veya [TransportError] alınır.
var (
	// ErrPaymentFailed, sağlayıcının isteği alıp reddettiğini bildirir.
	// Sonuç kesindir: para çekilmemiştir.
	ErrPaymentFailed = errors.New("ödeme işlemi başarısız")

	// ErrDriverNotFound, istenen sürücünün kayıtlı olmadığını bildirir.
	ErrDriverNotFound = errors.New("ödeme sürücüsü kayıtlı değil")

	// ErrDuplicatePayment, aynı sipariş numarası için koruma penceresi
	// içinde ikinci bir ödeme başlatıldığında döner (çift tıklama).
	ErrDuplicatePayment = errors.New("aynı sipariş için ödeme zaten başlatıldı")

	// ErrInvalidSignature, geri dönüş (callback/webhook) imzasının
	// doğrulanamadığını bildirir. Bu bir ödeme reddi değil, olası bir
	// sahtecilik girişimidir.
	ErrInvalidSignature = errors.New("geri dönüş imzası geçersiz")

	// ErrUnsupportedOperation, sürücünün istenen yeteneği sunmadığını
	// bildirir.
	ErrUnsupportedOperation = errors.New("işlem sürücü tarafından desteklenmiyor")

	// ErrTransport, taşıma katmanı hatalarının ortak üst sınıfıdır.
	// ErrGatewayUnreachable ve ErrGatewayHTTP bu sınıfa da uyar.
	ErrTransport = errors.New("taşıma katmanı hatası")

	// ErrGatewayUnreachable, bağlantı kurulamadığını, DNS'in
	// çözülemediğini veya isteğin zaman aşımına uğradığını bildirir.
	ErrGatewayUnreachable = errors.New("ödeme geçidine ulaşılamadı")

	// ErrGatewayHTTP, bağlantı kurulduğunu ama geçidin 2xx dışında ya
	// da çözümlenemeyen bir yanıt döndürdüğünü bildirir.
	ErrGatewayHTTP = errors.New("ödeme geçidi beklenmeyen yanıt döndü")
)

// Hata tiplerinin error arayüzünü karşıladığı derleme zamanında
// denetlenir. Gömme kullanıldığında bu kolayca bozulabilir: gömülen bir
// *Error alanının adı "Error" olur ve tipin Error() metodunu gölgeler.
var (
	_ error = (*Error)(nil)
	_ error = (*TransportError)(nil)
)

// Error, paketin taşıdığı hata tipidir. Mesajın yanında hata ayıklama
// için yapılandırılmış bağlam taşır; bu bağlam loglanmadan önce
// [Scrub] ile temizlenmelidir çünkü içinde sipariş/kart alanları
// bulunabilir.
type Error struct {
	// kind, hatanın sınıfıdır (yukarıdaki sentinel değerlerden biri).
	// Dışa kapalıdır: sınıf errors.Is ile sorgulanır, elle
	// değiştirilmemesi gerekir.
	kind error

	Message string
	Context map[string]any

	// Err, sarılan alt hatadır (varsa). errors.Unwrap ile erişilir.
	Err error
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.kind.Error()
	}

	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// Is, hatanın sınıf karşılaştırmasını sağlar. Unwrap zinciri sarılan
// alt hataya ayrıca bakar; bu metot yalnızca sınıfı eşler.
func (e *Error) Is(target error) bool { return target == e.kind }

// Kind, hatanın sınıfını döndürür. Karşılaştırma için errors.Is
// tercih edilmelidir; bu metot günlükleme ve ölçüm etiketleri içindir.
func (e *Error) Kind() error { return e.kind }

// PaymentFailedError, sağlayıcının isteği reddettiği durumlar için
// hata üretir.
func PaymentFailedError(message string, context map[string]any) *Error {
	if message == "" {
		message = ErrPaymentFailed.Error()
	}

	return &Error{kind: ErrPaymentFailed, Message: message, Context: context}
}

// DriverNotFoundError, kayıtlı olmayan bir sürücü istendiğinde hata
// üretir. Kullanılabilir sürücüleri bağlama yazar; yapılandırma
// hatalarının en sık nedeni sürücü adının yanlış yazılmasıdır.
func DriverNotFoundError(driver string, available []string) *Error {
	return &Error{
		kind:    ErrDriverNotFound,
		Message: fmt.Sprintf("ödeme sürücüsü kayıtlı değil: %q", driver),
		Context: map[string]any{"driver": driver, "available": available},
	}
}

// DuplicatePaymentError, çift tıklama korumasının devreye girdiğini
// bildiren hata üretir.
func DuplicatePaymentError(driver, orderID string, window time.Duration) *Error {
	return &Error{
		kind: ErrDuplicatePayment,
		Message: fmt.Sprintf(
			"%q siparişi için son %s içinde zaten bir ödeme başlatıldı",
			orderID, window,
		),
		Context: map[string]any{"driver": driver, "orderId": orderID, "window": window.String()},
	}
}

// InvalidSignatureError, geri dönüş imzası doğrulanamadığında hata
// üretir.
func InvalidSignatureError(driver string, context map[string]any) *Error {
	return &Error{
		kind:    ErrInvalidSignature,
		Message: fmt.Sprintf("%q sürücüsünün geri dönüş imzası geçersiz", driver),
		Context: withContext(context, map[string]any{"driver": driver}),
	}
}

// UnsupportedOperationError, sürücünün sunmadığı bir yetenek
// çağrıldığında hata üretir.
func UnsupportedOperationError(operation, driver string) *Error {
	return &Error{
		kind:    ErrUnsupportedOperation,
		Message: fmt.Sprintf("%q işlemi %q sürücüsü tarafından desteklenmiyor", operation, driver),
		Context: map[string]any{"operation": operation, "driver": driver},
	}
}

// TransportError, taşıma katmanı hatasıdır ve bankanın iş kuralı
// reddinden ayrı tutulur.
//
// Ayrımın nedeni kurtarma davranışıdır: [ErrPaymentFailed] kesindir —
// banka isteği aldı ve reddetti, tekrar denemek güvenlidir. TransportError
// ise çoğu zaman belirsizdir: isteğin bankaya ulaşıp ulaşmadığı,
// ulaştıysa işlenip işlenmediği bilinmez. Bu belirsizlikte isteği
// yeniden göndermek çift çekim üretebilir; doğru davranış durum
// sorgusuyla (bkz. [StatusQuerier]) teyit etmektir.
//
// Alanlar [Error] ile aynı biçimde tekrar edilir, gömme kullanılmaz:
// gömülen bir *Error alanının adı "Error" olur ve tipin Error()
// metodunu gölgeleyerek error arayüzünü karşılamamasına yol açar.
type TransportError struct {
	kind error

	Message string
	Context map[string]any

	// Err, sarılan alt hatadır (varsa).
	Err error

	// SafeToRetry, isteğin bankaya hiç ulaşmadığının bilindiği ve
	// yeniden gönderimin çift çekim üretmeyeceği durumlarda true olur.
	SafeToRetry bool

	// OutcomeUncertain, işlemin gerçekleşip gerçekleşmediğinin
	// bilinmediğini bildirir. true ise yeniden denemek yerine durum
	// sorgusu yapılmalıdır.
	OutcomeUncertain bool
}

func (e *TransportError) Error() string {
	if e.Message == "" {
		return e.kind.Error()
	}

	return e.Message
}

func (e *TransportError) Unwrap() error { return e.Err }

// Is, taşıma hatalarının hem kendi sınıflarına hem ortak [ErrTransport]
// sınıfına uymasını sağlar; böylece çağıran taraf ayrıntıya inmeden
// "banka ile konuşulamadı" durumunu tek koşulla yakalayabilir.
func (e *TransportError) Is(target error) bool {
	return target == ErrTransport || target == e.kind
}

// Kind, hatanın sınıfını döndürür.
func (e *TransportError) Kind() error { return e.kind }

// ConnectionFailed, bağlantının hiç kurulamadığı durumlar içindir:
// istek bankaya ulaşmadığı için yeniden denemek güvenlidir.
func ConnectionFailed(bank, url string, context map[string]any, cause error) *TransportError {
	return &TransportError{
		kind:    ErrGatewayUnreachable,
		Message: fmt.Sprintf("%q bankasına bağlanılamadı", bank),
		Context: withContext(context, map[string]any{
			"bank": bank, "url": url, "reason": "connection_failed",
		}),
		Err:              cause,
		SafeToRetry:      true,
		OutcomeUncertain: false,
	}
}

// TimedOut, isteğin zaman aşımına uğradığı durumlar içindir. Bu, çift
// çekim riskinin en yüksek olduğu hâldir: banka isteği almış ve
// işlemiş olabilir.
func TimedOut(bank, url string, timeout time.Duration, context map[string]any, cause error) *TransportError {
	return &TransportError{
		kind: ErrGatewayUnreachable,
		Message: fmt.Sprintf(
			"%q bankası %s içinde yanıt vermedi; işlemin gerçekleşip gerçekleşmediği belirsizdir, durum sorgusuyla teyit edin",
			bank, timeout,
		),
		Context: withContext(context, map[string]any{
			"bank": bank, "url": url, "timeout": timeout.String(), "reason": "timeout",
		}),
		Err:              cause,
		SafeToRetry:      false,
		OutcomeUncertain: true,
	}
}

// UnexpectedStatus, bankanın 2xx dışında bir HTTP durumu döndürdüğü
// durumlar içindir. 5xx'te sonuç belirsizdir (istek işlenmiş olabilir),
// 4xx'te istek büyük olasılıkla hiç işlenmemiştir.
func UnexpectedStatus(bank, url string, status int, body string, context map[string]any) *TransportError {
	return &TransportError{
		kind:    ErrGatewayHTTP,
		Message: fmt.Sprintf("%q bankası beklenmeyen bir HTTP yanıtı döndü (%d)", bank, status),
		Context: withContext(context, map[string]any{
			"bank": bank, "url": url, "status": status,
			"body": truncate(body, maxLoggedBodyLength), "reason": "unexpected_status",
		}),
		SafeToRetry:      false,
		OutcomeUncertain: status >= 500,
	}
}

// UnreadableBody, yanıt gövdesinin çözümlenemediği durumlar içindir.
// Banka isteği işlemiş olabilir; sonuç belirsizdir.
func UnreadableBody(bank, url, body string, context map[string]any) *TransportError {
	return &TransportError{
		kind:    ErrGatewayHTTP,
		Message: fmt.Sprintf("%q bankasının yanıtı çözümlenemedi", bank),
		Context: withContext(context, map[string]any{
			"bank": bank, "url": url,
			"body": truncate(body, maxLoggedBodyLength), "reason": "unreadable_body",
		}),
		SafeToRetry:      false,
		OutcomeUncertain: true,
	}
}

// maxLoggedBodyLength, hata bağlamına yazılan yanıt gövdesinin üst
// sınırıdır. Tamamını taşımak hem log hacmini şişirir hem de gövdede
// kart verisi bulunabileceği için gereksiz risk üretir.
const maxLoggedBodyLength = 2000

// withContext, çağırandan gelen bağlamı paketin eklediği alanlarla
// birleştirir. Paketin alanları sonra yazılır: çağıran taraf "bank"
// gibi bir anahtarı yanlışlıkla ezmesin.
func withContext(base, extra map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(extra))

	for key, value := range base {
		merged[key] = value
	}

	for key, value := range extra {
		merged[key] = value
	}

	return merged
}

// truncate, dizgiyi en fazla limit bayta indirir. Kesme noktası bir
// UTF-8 dizisinin ortasına düşerse geçersiz bayt bırakmamak için
// karakter sınırına geri çekilir.
func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}

	cut := limit
	for cut > 0 && !isUTF8Start(value[cut]) {
		cut--
	}

	return value[:cut]
}

func isUTF8Start(b byte) bool { return b&0xC0 != 0x80 }
