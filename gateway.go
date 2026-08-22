package anadolupay

import "context"

// Gateway, tüm ödeme sürücülerinin uyduğu temel sözleşmedir: satış,
// doğrulama, iade.
//
// Her sürücü bu üç metodu uygular. Bunların ötesindeki yetenekler
// (iptal, durum sorgusu, ön provizyon, taksit, BIN) ayrı arayüzlerle
// bildirilir ve çağıran taraf tip iddiasıyla yoklar; bkz. [StatusQuerier].
//
// Tüm metotlar ilk parametre olarak context alır. Ödeme yolunda bu
// ihmal edilebilir bir ayrıntı değil: bir bankanın yanıt vermemesi
// durumunda isteği süresiz beklemek yerine kesmek ve ardından durum
// sorgusuyla teyit etmek doğru davranıştır.
type Gateway interface {
	// CreatePayment, yeni bir ödeme işlemi başlatır. Yanıt, sağlayıcıya
	// ve ödeme modeline göre doğrudan bir sonuç ya da 3D doğrulaması
	// için bir form/yönlendirme içerebilir.
	//
	// Sürücüler işe başlamadan önce
	// [CreatePaymentData.WithDefaults] çağırır.
	CreatePayment(ctx context.Context, data CreatePaymentData) (PaymentResponse, error)

	// Verify, sağlayıcıdan gelen geri dönüş verisini doğrular: imza
	// kontrolü ve işlem durumunun tespiti.
	Verify(ctx context.Context, data VerifyPaymentData) (VerificationResponse, error)

	// Refund, tamamlanmış bir ödeme için tam veya kısmi iade başlatır.
	Refund(ctx context.Context, data RefundPaymentData) (RefundResponse, error)
}

// Canceller, işlem iptalini destekleyen sürücüleri işaretler.
//
// İptal ile iade farklı işlemlerdir: iptal yalnızca gün sonu
// kapanmadan önce yapılabilir, işlemi hiç olmamış gibi siler ve
// genellikle komisyon alınmaz. Her sağlayıcı sunmaz — PayTR örneğin
// yalnızca iade destekler.
type Canceller interface {
	Cancel(ctx context.Context, data RefundPaymentData) (RefundResponse, error)
}

// StatusQuerier, sipariş durumu sorgusunu destekleyen sürücüleri
// işaretler.
//
// Ödeme akışının en kritik kurtarma yolu budur: bir istek zaman
// aşımına uğradığında paranın çekilip çekilmediğini öğrenmenin tek
// yolu bankaya sormaktır.
type StatusQuerier interface {
	// Status, siparişin güncel durumunu sorgular. options, bankaya özel
	// ek alanları taşır ve boş bırakılabilir.
	Status(ctx context.Context, orderID string, options map[string]any) (StatusResponse, error)
}

// PreAuthorizer, ön provizyonu destekleyen sürücüleri işaretler.
//
// Ön provizyon karttaki tutarı bloke eder ama tahsil etmez; nihai
// tutar belli olduğunda Capture ile tahsilat yapılır. Bloke süresiz
// değildir — bankaya göre tipik olarak 1-30 gün içinde kapatılmazsa
// kendiliğinden düşer.
type PreAuthorizer interface {
	PreAuthorize(ctx context.Context, data CreatePaymentData) (PaymentResponse, error)
	Capture(ctx context.Context, data CapturePaymentData) (PaymentResponse, error)
}

// BinQuerier, kartın ilk hanelerinden bankasını, markasını ve tipini
// sorgulayabilen sürücüleri işaretler (taksit gösterimi için).
type BinQuerier interface {
	BinLookup(ctx context.Context, bin string, options map[string]any) (BinResponse, error)
}

// InstallmentQuerier, taksit seçeneği sorgusunu destekleyen sürücüleri
// işaretler. bin boş bırakılabilir; verildiğinde sağlayıcı karta özel
// oranları döndürür.
type InstallmentQuerier interface {
	InstallmentOptions(ctx context.Context, amount Money, bin string) ([]InstallmentOption, error)
}

// OrderHistoryQuerier, sipariş hareket dökümünü destekleyen sürücüleri
// işaretler.
//
// Durum sorgusu siparişin güncel hâlini verir; hareket dökümü o
// sipariş üzerindeki tüm işlemleri (satış, iptal, kısmi iade,
// provizyon kapama) sırasıyla listeler. Mutabakat incelemelerinde
// asıl ihtiyaç budur.
type OrderHistoryQuerier interface {
	OrderHistory(ctx context.Context, orderID string, options map[string]any) (map[string]any, error)
}

// RecurringPayer, tekrarlayan ödemeyi destekleyen sürücüleri
// işaretler. Plan [CreatePaymentData.Metadata] içinde "recurring"
// anahtarıyla geçirilir; bu arayüz yalnızca yeteneği bildirir.
type RecurringPayer interface {
	SupportedRecurringFrequencies() []RecurringFrequency
}

// WebhookAcknowledger, webhook'un işlendiğini belirli bir yanıt
// gövdesiyle bildirmesi gereken sürücüleri işaretler.
//
// Bazı sağlayıcılar bildirimi yalnızca beklediği gövdeyi görünce
// kapatır: PayTR düz metin "OK" bekler ve JSON dönerse bildirimi
// saatlerce yeniden dener.
type WebhookAcknowledger interface {
	WebhookAcknowledgement(handled bool) string
	WebhookAcknowledgementContentType() string
}
