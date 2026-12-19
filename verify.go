package anadolupay

// VerificationStatus, doğrulama sonucunun sağlayıcıdan bağımsız
// karşılığıdır.
type VerificationStatus string

const (
	VerificationSuccess VerificationStatus = "success"
	VerificationFailed  VerificationStatus = "failed"

	// VerificationPending, akışın henüz bitmediğini bildirir. 3D
	// doğrulaması geçilmiş ama provizyon tamamlanmamış olabilir.
	VerificationPending VerificationStatus = "pending"
)

// VerifyPaymentData, sağlayıcıdan gelen geri dönüş (callback/webhook)
// isteğini doğrulamak için gereken verileri taşır.
type VerifyPaymentData struct {
	// Payload, sağlayıcının gönderdiği alanlardır (form ya da JSON).
	Payload map[string]any

	Headers map[string]any

	// RawBody, imza doğrulaması için ham istek gövdesidir.
	//
	// Ham gövdenin ayrıca taşınması zorunludur. Bazı sağlayıcılar
	// imzayı gövdenin baytları üzerinden hesaplar ve çözümlenip yeniden
	// serileştirilmiş bir gövde (alan sırası, boşluk, sayı biçimi
	// değiştiği için) farklı bir imza üretir.
	RawBody string

	// Order, orijinal sipariş bağlamıdır (id, amount, currency,
	// installment, model). Bazı bankalar dönüşte bu alanları geri
	// göndermez ve provizyon isteği için satıcı tarafından sağlanması
	// gerekir.
	Order map[string]any
}

// OrderField, sipariş bağlamından bir alanı okur.
func (d VerifyPaymentData) OrderField(key string) (any, bool) {
	value, ok := d.Order[key]

	return value, ok
}

// OrderString, sipariş bağlamından bir alanı dizgi olarak okur.
func (d VerifyPaymentData) OrderString(key string) string {
	return lookupString(d.Order, key)
}

// PayloadString, sağlayıcı yükünden bir alanı dizgi olarak okur.
func (d VerifyPaymentData) PayloadString(key string) string {
	return lookupString(d.Payload, key)
}

// HeaderString, istek başlığını dizgi olarak okur.
func (d VerifyPaymentData) HeaderString(key string) string {
	return lookupString(d.Headers, key)
}

// VerificationResponse, doğrulama isteğinin sonucudur.
type VerificationResponse struct {
	Success bool

	PaymentID string

	Status VerificationStatus

	// Raw, sağlayıcının ham yanıtıdır. Loglanmadan önce [Scrub] ile
	// temizlenmelidir.
	Raw map[string]any
}
