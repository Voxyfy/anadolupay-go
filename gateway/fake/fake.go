// Package fake, ağ çağrısı yapmayan bir ödeme geçidi sunar.
//
// Gerçek istek atmadan akışı denemek için kullanılır. Yaptığı işlemleri
// bellekte tutar: ödeyip sonra durum sorarsanız gerçekten "paid" döner,
// iade ederseniz "refunded" olur.
//
// Paketin ilk sürücüsü olarak seçilmesinin nedeni budur — ağ çağrısı
// yapmadığı için hem mimarinin (veri yapıları, arayüzler, yetenek
// tespiti) doğru kurulduğunu kanıtlar hem de gerçek bir banka kimliği
// gerektirmez.
package fake

import (
	"context"
	"math/rand/v2"
	"sync"

	"github.com/Voxyfy/anadolupay-go"
)

// Geçidin uyduğu sözleşmeler derleme zamanında denetlenir: bir arayüz
// değiştiğinde hata testte değil derlemede çıkar.
var (
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.Canceller     = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
)

// Approver, bir ödemenin başarılı sayılıp sayılmayacağına karar verir.
type Approver func(data anadolupay.CreatePaymentData) bool

// Option, [New] davranışını değiştirir.
type Option func(*Gateway)

// WithApprover, her ödeme için kararı verecek işlevi belirler.
// Testlerde belirli siparişleri başarısız kılmanın yolu budur:
//
//	fake.New(fake.WithApprover(func(d anadolupay.CreatePaymentData) bool {
//		return d.Amount.MinorUnits() < 100_000
//	}))
func WithApprover(approver Approver) Option {
	return func(g *Gateway) { g.approver = approver }
}

// WithSuccessRate, her işlemin başarılı sayılma olasılığını belirler
// (0-1 arası).
//
// Bu seçenek rastgeleliğe dayandığı için testleri kırılgan yapar;
// belirli bir sonucu garantilemek gerektiğinde [WithApprover]
// kullanılmalıdır. Varsayılan davranış (seçeneksiz) her işlemi
// başarılı saymaktır ve rastgelelik içermez.
func WithSuccessRate(rate float64) Option {
	return WithApprover(func(anadolupay.CreatePaymentData) bool {
		return rand.Float64() < rate
	})
}

type transaction struct {
	status anadolupay.OrderStatus
	amount anadolupay.Money
}

// Gateway, bellekte çalışan sahte ödeme geçididir. Eşzamanlı kullanıma
// uygundur.
type Gateway struct {
	approver Approver

	mu           sync.Mutex
	transactions map[string]*transaction
}

// New, sahte bir geçit üretir. Seçenek verilmezse her işlem başarılı olur.
func New(options ...Option) *Gateway {
	gateway := &Gateway{
		transactions: make(map[string]*transaction),
	}

	for _, option := range options {
		option(gateway)
	}

	return gateway
}

// CreatePayment, ödemeyi kaydeder ve sonucu döndürür.
func (g *Gateway) CreatePayment(
	ctx context.Context,
	data anadolupay.CreatePaymentData,
) (anadolupay.PaymentResponse, error) {
	if err := ctx.Err(); err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	normalized, err := data.WithDefaults()
	if err != nil {
		return anadolupay.PaymentResponse{}, err
	}

	approved := g.approve(normalized)

	status := anadolupay.StatusFailed
	if approved {
		status = anadolupay.StatusPaid
	}

	if normalized.PreAuthorization && approved {
		status = anadolupay.StatusPreAuthorized
	}

	g.mu.Lock()
	g.transactions[normalized.OrderID] = &transaction{status: status, amount: normalized.Amount}
	g.mu.Unlock()

	response := anadolupay.PaymentResponse{
		Success:   approved,
		PaymentID: normalized.OrderID,
		Raw:       map[string]any{"fake": true, "orderId": normalized.OrderID},
	}

	if !approved {
		response.ErrorMessage = "sahte geçit: işlem başarısız olarak işaretlendi"
	}

	return response, nil
}

// Verify, kaydedilen işlemin durumuna göre doğrulama sonucu döndürür.
func (g *Gateway) Verify(
	ctx context.Context,
	data anadolupay.VerifyPaymentData,
) (anadolupay.VerificationResponse, error) {
	if err := ctx.Err(); err != nil {
		return anadolupay.VerificationResponse{}, err
	}

	orderID := data.PayloadString("orderId")
	if orderID == "" {
		orderID = data.OrderString("id")
	}

	g.mu.Lock()
	record, found := g.transactions[orderID]
	status := anadolupay.StatusUnknown
	if found {
		status = record.status
	}
	g.mu.Unlock()

	paid := status == anadolupay.StatusPaid

	verification := anadolupay.VerificationResponse{
		Success:   paid,
		PaymentID: orderID,
		Status:    anadolupay.VerificationFailed,
		Raw:       map[string]any{"fake": true},
	}

	switch {
	case paid:
		verification.Status = anadolupay.VerificationSuccess
	case status == anadolupay.StatusPreAuthorized:
		verification.Status = anadolupay.VerificationPending
	}

	return verification, nil
}

// Refund, ödenmiş bir işlemi iade edilmiş olarak işaretler.
func (g *Gateway) Refund(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.settle(ctx, data.PaymentID, anadolupay.StatusRefunded, "iade", "fake-refund-")
}

// Cancel, ödenmiş bir işlemi iptal edilmiş olarak işaretler.
func (g *Gateway) Cancel(
	ctx context.Context,
	data anadolupay.RefundPaymentData,
) (anadolupay.RefundResponse, error) {
	return g.settle(ctx, data.PaymentID, anadolupay.StatusCancelled, "iptal", "fake-cancel-")
}

// Status, siparişin bellekteki durumunu döndürür.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	if err := ctx.Err(); err != nil {
		return anadolupay.StatusResponse{}, err
	}

	g.mu.Lock()
	record, found := g.transactions[orderID]
	g.mu.Unlock()

	if !found {
		return anadolupay.StatusNotFound(orderID, map[string]any{"fake": true}), nil
	}

	amount := record.amount

	return anadolupay.StatusResponse{
		Found:   true,
		Status:  record.status,
		OrderID: orderID,
		Amount:  &amount,
		Raw:     map[string]any{"fake": true},
	}, nil
}

// Snapshot, kaydedilen işlemlerin anlık kopyasını döndürür. Testlerin
// geçidin iç durumunu doğrudan okumasını sağlar.
func (g *Gateway) Snapshot() map[string]anadolupay.OrderStatus {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := make(map[string]anadolupay.OrderStatus, len(g.transactions))
	for orderID, record := range g.transactions {
		snapshot[orderID] = record.status
	}

	return snapshot
}

// settle, iade ve iptalin ortak gövdesidir: her ikisi de yalnızca
// ödenmiş bir işlem üzerinde yapılabilir.
func (g *Gateway) settle(
	ctx context.Context,
	paymentID string,
	target anadolupay.OrderStatus,
	operation string,
	idPrefix string,
) (anadolupay.RefundResponse, error) {
	if err := ctx.Err(); err != nil {
		return anadolupay.RefundResponse{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, found := g.transactions[paymentID]

	if !found || record.status != anadolupay.StatusPaid {
		return anadolupay.RefundResponse{
			Success: false,
			ErrorMessage: "sahte geçit: " + paymentID + " ödemesi bulunamadı veya " +
				operation + " edilebilir durumda değil",
			Raw: map[string]any{"fake": true},
		}, nil
	}

	record.status = target

	return anadolupay.RefundResponse{
		Success:  true,
		RefundID: idPrefix + paymentID,
		Raw:      map[string]any{"fake": true},
	}, nil
}

func (g *Gateway) approve(data anadolupay.CreatePaymentData) bool {
	if g.approver == nil {
		return true
	}

	return g.approver(data)
}
