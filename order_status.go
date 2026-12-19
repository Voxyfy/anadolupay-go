package anadolupay

import "strings"

// OrderStatus, sipariş durumunun sağlayıcıdan bağımsız karşılığıdır.
type OrderStatus string

// Sipariş durumları.
const (
	StatusPaid OrderStatus = "paid"

	StatusFailed OrderStatus = "failed"

	StatusPending OrderStatus = "pending"

	StatusCancelled OrderStatus = "cancelled"

	StatusRefunded OrderStatus = "refunded"

	// StatusPreAuthorized, tutarın bloke edildiğini ama tahsil
	// edilmediğini bildirir. Bu durumda para henüz satıcıya geçmemiştir.
	StatusPreAuthorized OrderStatus = "pre_authorized"

	// StatusUnknown, sağlayıcının döndürdüğü kodun sözlükte
	// bulunmadığını bildirir.
	StatusUnknown OrderStatus = "unknown"
)

// MapStatus, sağlayıcının durum kodunu paketin ortak durumuna çevirir.
//
// Tanınmayan kodlar [StatusUnknown] döner. Bilinmeyen bir kodu sessizce
// "başarılı" saymak, ödeme yolunda yapılabilecek en pahalı hatadır.
// Bilinmediğini söylemek doğru davranıştır.
//
// Sağlayıcıların durum sözlükleri sürücüleri taşındıkça eklenecektir.
func MapStatus(code string, dictionary map[string]OrderStatus) OrderStatus {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return StatusUnknown
	}

	if status, ok := dictionary[strings.ToUpper(trimmed)]; ok {
		return status
	}

	if status, ok := dictionary[trimmed]; ok {
		return status
	}

	return StatusUnknown
}
