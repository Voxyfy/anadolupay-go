package fake_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/gateway/fake"
)

func payment(orderID string) anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:  anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID: orderID,
	}
}

func TestTamAkis(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	response, err := gateway.CreatePayment(ctx, payment("SIPARIS-1"))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !response.Success {
		t.Fatalf("ödeme başarılı olmalıydı: %+v", response)
	}

	if response.PaymentID != "SIPARIS-1" {
		t.Errorf("PaymentID = %q, beklenen SIPARIS-1", response.PaymentID)
	}

	status, err := gateway.Status(ctx, "SIPARIS-1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !status.Found || !status.IsPaid() {
		t.Fatalf("durum ödenmiş olmalıydı: %+v", status)
	}

	if status.Amount == nil || status.Amount.MinorUnits() != 19990 {
		t.Errorf("durum tutarı = %v, beklenen 19990 kuruş", status.Amount)
	}

	refund, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: "SIPARIS-1"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !refund.Success {
		t.Fatalf("iade başarılı olmalıydı: %+v", refund)
	}

	if !strings.Contains(refund.RefundID, "SIPARIS-1") {
		t.Errorf("RefundID sipariş numarasını taşımalı: %q", refund.RefundID)
	}

	status, err = gateway.Status(ctx, "SIPARIS-1", nil)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !status.IsRefunded() {
		t.Errorf("durum iade edilmiş olmalıydı: %+v", status)
	}
}

func TestIptal(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	if _, err := gateway.CreatePayment(ctx, payment("SIPARIS-2")); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	cancel, err := gateway.Cancel(ctx, anadolupay.RefundPaymentData{PaymentID: "SIPARIS-2"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !cancel.Success {
		t.Fatalf("iptal başarılı olmalıydı: %+v", cancel)
	}

	status, _ := gateway.Status(ctx, "SIPARIS-2", nil)
	if !status.IsCancelled() {
		t.Errorf("durum iptal edilmiş olmalıydı: %+v", status)
	}
}

// İade ve iptal yalnızca ödenmiş bir işlem üzerinde yapılabilir. Bir
// kez iade edilen işlem ikinci kez iade edilemez.
func TestIadeYalnizcaOdenmisIslemde(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	if _, err := gateway.CreatePayment(ctx, payment("SIPARIS-3")); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if _, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: "SIPARIS-3"}); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	second, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: "SIPARIS-3"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if second.Success {
		t.Error("aynı işlem ikinci kez iade edilmemeliydi")
	}

	// Hiç var olmayan ödeme de iade edilememeli.
	unknown, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: "YOK"})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if unknown.Success {
		t.Error("bilinmeyen ödeme iade edildi")
	}
}

func TestBasarisizOdeme(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New(fake.WithApprover(func(anadolupay.CreatePaymentData) bool { return false }))

	response, err := gateway.CreatePayment(ctx, payment("SIPARIS-4"))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.Success {
		t.Fatal("ödeme başarısız olmalıydı")
	}

	if response.ErrorMessage == "" {
		t.Error("başarısız yanıtta hata mesajı olmalı")
	}

	status, _ := gateway.Status(ctx, "SIPARIS-4", nil)
	if status.Status != anadolupay.StatusFailed {
		t.Errorf("durum = %q, beklenen %q", status.Status, anadolupay.StatusFailed)
	}
}

// Onaylayıcı, sipariş verisine göre karar verebilmeli. Testlerin
// belirli bir siparişi başarısız kılma yolu budur.
func TestOnaylayiciVeriyeBakar(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New(fake.WithApprover(func(data anadolupay.CreatePaymentData) bool {
		return data.Amount.MinorUnits() < 100_000
	}))

	small, _ := gateway.CreatePayment(ctx, anadolupay.CreatePaymentData{
		Amount:  anadolupay.FromMinorUnits(50_000, "TRY"),
		OrderID: "KUCUK",
	})

	large, _ := gateway.CreatePayment(ctx, anadolupay.CreatePaymentData{
		Amount:  anadolupay.FromMinorUnits(150_000, "TRY"),
		OrderID: "BUYUK",
	})

	if !small.Success {
		t.Error("küçük tutar onaylanmalıydı")
	}

	if large.Success {
		t.Error("büyük tutar reddedilmeliydi")
	}
}

// Ön provizyonda para tahsil edilmez. Durum bunu ayrı bildirmeli.
func TestOnProvizyon(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	data := payment("SIPARIS-5").AsPreAuthorization()

	if _, err := gateway.CreatePayment(ctx, data); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	status, _ := gateway.Status(ctx, "SIPARIS-5", nil)

	if !status.IsPreAuthorized() {
		t.Errorf("durum ön provizyon olmalıydı: %+v", status)
	}

	if status.IsPaid() {
		t.Error("ön provizyonda para tahsil edilmiş sayılmamalı")
	}

	verification, err := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
		Payload: map[string]any{"orderId": "SIPARIS-5"},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if verification.Status != anadolupay.VerificationPending {
		t.Errorf("doğrulama durumu = %q, beklenen %q",
			verification.Status, anadolupay.VerificationPending)
	}
}

func TestVerify(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	if _, err := gateway.CreatePayment(ctx, payment("SIPARIS-6")); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	// Sipariş numarası ya sağlayıcı yükünde ya sipariş bağlamında gelir.
	fromPayload, _ := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
		Payload: map[string]any{"orderId": "SIPARIS-6"},
	})

	if !fromPayload.Success || fromPayload.Status != anadolupay.VerificationSuccess {
		t.Errorf("yükten okuma başarısız: %+v", fromPayload)
	}

	fromOrder, _ := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
		Order: map[string]any{"id": "SIPARIS-6"},
	})

	if !fromOrder.Success {
		t.Errorf("sipariş bağlamından okuma başarısız: %+v", fromOrder)
	}

	unknown, _ := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
		Payload: map[string]any{"orderId": "YOK"},
	})

	if unknown.Success || unknown.Status != anadolupay.VerificationFailed {
		t.Errorf("bilinmeyen sipariş doğrulandı: %+v", unknown)
	}
}

// Sipariş numarası verilmezse üretilmeli ve yanıtta geri dönmeli.
func TestSiparisNumarasiUretilir(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	response, err := gateway.CreatePayment(ctx, anadolupay.CreatePaymentData{
		Amount: anadolupay.FromMinorUnits(100, "TRY"),
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if response.PaymentID == "" {
		t.Fatal("sipariş numarası üretilmeliydi")
	}

	status, _ := gateway.Status(ctx, response.PaymentID, nil)
	if !status.Found {
		t.Error("üretilen numarayla işlem bulunamadı")
	}
}

// Yeteneklerin tip iddiasıyla yoklanması paketin sözleşmesinin
// parçasıdır. Sahte geçit durum sorgusu ve iptal sunar, ön provizyon
// sunmaz.
func TestYetenekTespiti(t *testing.T) {
	var gateway anadolupay.Gateway = fake.New()

	if _, ok := gateway.(anadolupay.StatusQuerier); !ok {
		t.Error("sahte geçit durum sorgusu sunmalı")
	}

	if _, ok := gateway.(anadolupay.Canceller); !ok {
		t.Error("sahte geçit iptal sunmalı")
	}

	if _, ok := gateway.(anadolupay.PreAuthorizer); ok {
		t.Error("sahte geçit ön provizyon sunmuyor, sunuyormuş gibi görünüyor")
	}

	if _, ok := gateway.(anadolupay.InstallmentQuerier); ok {
		t.Error("sahte geçit taksit sorgusu sunmuyor")
	}
}

// Context iptali her metotta gözetilmeli. Bir bankanın yanıt vermemesi
// durumunda isteği kesmek çağıranın elinde olmalı.
func TestContextIptali(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	gateway := fake.New()

	if _, err := gateway.CreatePayment(ctx, payment("SIPARIS-7")); err == nil {
		t.Error("CreatePayment iptal edilmiş context'te hata dönmeliydi")
	}

	if _, err := gateway.Status(ctx, "SIPARIS-7", nil); err == nil {
		t.Error("Status iptal edilmiş context'te hata dönmeliydi")
	}

	if _, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: "SIPARIS-7"}); err == nil {
		t.Error("Refund iptal edilmiş context'te hata dönmeliydi")
	}

	if _, err := gateway.Verify(ctx, anadolupay.VerifyPaymentData{}); err == nil {
		t.Error("Verify iptal edilmiş context'te hata dönmeliydi")
	}
}

func TestSnapshot(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	if _, err := gateway.CreatePayment(ctx, payment("SIPARIS-8")); err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	snapshot := gateway.Snapshot()

	if snapshot["SIPARIS-8"] != anadolupay.StatusPaid {
		t.Errorf("anlık kopya = %v", snapshot)
	}

	// Kopya, geçidin iç durumunu paylaşmamalı.
	snapshot["SIPARIS-8"] = anadolupay.StatusFailed

	if gateway.Snapshot()["SIPARIS-8"] != anadolupay.StatusPaid {
		t.Error("anlık kopya geçidin iç durumunu paylaşıyor")
	}
}

// Go'da bir geçide birden fazla goroutine'den erişilmesi olağandır.
// Bu test -race ile anlamlıdır.
func TestEszamanliKullanim(t *testing.T) {
	ctx := context.Background()
	gateway := fake.New()

	var group sync.WaitGroup

	for i := 0; i < 64; i++ {
		group.Add(1)

		go func(index int) {
			defer group.Done()

			orderID := "ES-" + string(rune('A'+index%26)) + string(rune('0'+index/26))

			if _, err := gateway.CreatePayment(ctx, payment(orderID)); err != nil {
				t.Errorf("ödeme hatası: %v", err)

				return
			}

			if _, err := gateway.Status(ctx, orderID, nil); err != nil {
				t.Errorf("durum hatası: %v", err)
			}

			if _, err := gateway.Refund(ctx, anadolupay.RefundPaymentData{PaymentID: orderID}); err != nil {
				t.Errorf("iade hatası: %v", err)
			}

			_ = gateway.Snapshot()
		}(i)
	}

	group.Wait()
}
