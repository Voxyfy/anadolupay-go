package anadolupay

// StatusResponse, sipariş durumu sorgusunun sonucudur.
//
// Durum sorgusunun asıl işi, bankaların birbirine benzemeyen durum
// kodlarını (Approved, 1, SUCCESS, 00) tek bir sözlüğe indirgemektir;
// bkz. [MapStatus]. Ham yanıt Raw içinde korunur, böylece eşlemenin
// yetmediği durumlarda kaynak veri kaybolmaz.
type StatusResponse struct {
	// Found, bankanın bu sipariş numarasını tanıyıp tanımadığını
	// bildirir.
	Found bool

	Status OrderStatus

	OrderID   string
	PaymentID string

	Amount         *Money
	RefundedAmount *Money

	Installment int

	// TransactionTime, bankanın bildirdiği işlem zamanıdır ve ham dizgi
	// olarak taşınır. Bankaların tarih biçimleri birbirinden farklıdır
	// ve bir kısmı saat dilimi bilgisi vermez; çözümlemeyi sürücüye
	// bırakmak, çözümlenemeyen bir tarih yüzünden geçerli bir yanıtı
	// kaybetmekten iyidir.
	TransactionTime string

	MaskedCardNumber string

	ErrorMessage string

	// Raw, sağlayıcının ham yanıtıdır. Loglanmadan önce [Scrub] ile
	// temizlenmelidir.
	Raw map[string]any
}

// StatusNotFound, bankanın sipariş numarasını tanımadığı yanıtı üretir.
//
// Ödeme başlatılmadan önce zaman aşımı alınmışsa beklenen sonuç budur:
// işlem bankaya hiç ulaşmamıştır ve yeniden denemek güvenlidir.
func StatusNotFound(orderID string, raw map[string]any) StatusResponse {
	return StatusResponse{
		Found:   false,
		Status:  StatusUnknown,
		OrderID: orderID,
		Raw:     raw,
	}
}

// IsPaid, paranın tahsil edilip edilmediğini bildirir. Ön provizyonda
// false döner: tutar bloke edilmiştir, tahsil edilmemiştir.
func (r StatusResponse) IsPaid() bool { return r.Status == StatusPaid }

func (r StatusResponse) IsPending() bool { return r.Status == StatusPending }

func (r StatusResponse) IsCancelled() bool { return r.Status == StatusCancelled }

func (r StatusResponse) IsRefunded() bool { return r.Status == StatusRefunded }

// IsPreAuthorized, tutarın bloke edildiğini ama tahsil edilmediğini
// bildirir.
func (r StatusResponse) IsPreAuthorized() bool { return r.Status == StatusPreAuthorized }

// IsSettled, işlemin sonuçlanıp sonuçlanmadığını bildirir (beklemede
// değil). Tanınmayan sipariş sonuçlanmış sayılmaz.
func (r StatusResponse) IsSettled() bool { return r.Found && !r.IsPending() }
