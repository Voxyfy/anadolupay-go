package anadolupay

// CapturePaymentData, bir ön provizyonun tahsile dönüştürülmesi için
// gereken verileri taşır.
//
// Kapama tutarı ön provizyondan küçük veya eşit olabilir, büyük
// olamaz: otel ve araç kiralama gibi nihai tutarın sonradan belli
// olduğu senaryolarda yüksek bloke konur, düşük tahsilat yapılır.
type CapturePaymentData struct {
	// OrderID, ön provizyonun sipariş numarasıdır.
	OrderID string

	// Amount nil ise bloke edilen tutarın tamamı tahsil edilir.
	Amount *Money

	// Metadata, bankaya özel referansları taşır (Garanti ref_ret_num,
	// PayFlex transaction_id, PosNet host_ref_num).
	Metadata map[string]any

	IP string
}

// ClientIP, müşteri IP'sini döndürür; verilmemişse 127.0.0.1.
func (d CapturePaymentData) ClientIP() string {
	if d.IP != "" {
		return d.IP
	}

	return "127.0.0.1"
}

// Meta, bankaya özel bir ek alanı okur.
func (d CapturePaymentData) Meta(key string) (any, bool) {
	value, ok := d.Metadata[key]

	return value, ok
}

// MetaString, bankaya özel bir ek alanı dizgi olarak okur.
func (d CapturePaymentData) MetaString(key string) string {
	return lookupString(d.Metadata, key)
}
