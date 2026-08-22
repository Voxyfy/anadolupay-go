package anadolupay

// RefundPaymentData, bir ödemenin tamamen veya kısmen iade edilmesi
// için gereken verileri taşır. Aynı yapı iptal ([Canceller]) için de
// kullanılır.
type RefundPaymentData struct {
	// PaymentID, sağlayıcıya özel ödeme tanımlayıcısıdır.
	PaymentID string

	// Amount nil ise tam iade yapılır.
	Amount *Money

	Reason string

	// Metadata, bankaya özel ek alanları taşır. Bazı bankalar iade için
	// sipariş numarası dışında bir referans bekler (örn. Garanti
	// ref_ret_num); o referans burada taşınır.
	Metadata map[string]any
}

// IsPartial, kısmi iade olup olmadığını bildirir.
func (d RefundPaymentData) IsPartial() bool { return d.Amount != nil }

// Meta, bankaya özel bir ek alanı okur.
func (d RefundPaymentData) Meta(key string) (any, bool) {
	value, ok := d.Metadata[key]

	return value, ok
}

// MetaString, bankaya özel bir ek alanı dizgi olarak okur.
func (d RefundPaymentData) MetaString(key string) string {
	return lookupString(d.Metadata, key)
}

// RefundResponse, iade veya iptal işleminin sonucudur.
type RefundResponse struct {
	Success bool

	RefundID string

	ErrorMessage string

	// Raw, sağlayıcının ham yanıtıdır. Loglanmadan önce [Scrub] ile
	// temizlenmelidir.
	Raw map[string]any
}
