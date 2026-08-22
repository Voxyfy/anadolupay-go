package anadolupay

import "testing"

func TestStatusNotFound(t *testing.T) {
	response := StatusNotFound("SIPARIS-1", map[string]any{"fake": true})

	if response.Found {
		t.Error("Found false olmalı")
	}

	if response.Status != StatusUnknown {
		t.Errorf("Status = %q, beklenen %q", response.Status, StatusUnknown)
	}

	if response.OrderID != "SIPARIS-1" {
		t.Errorf("OrderID = %q", response.OrderID)
	}

	// Tanınmayan sipariş sonuçlanmış sayılmaz.
	if response.IsSettled() {
		t.Error("tanınmayan sipariş sonuçlanmış sayılmamalı")
	}
}

func TestStatusResponseYardimcilari(t *testing.T) {
	tests := []struct {
		status    OrderStatus
		paid      bool
		settled   bool
		cancelled bool
		refunded  bool
	}{
		{StatusPaid, true, true, false, false},
		{StatusPending, false, false, false, false},
		{StatusCancelled, false, true, true, false},
		{StatusRefunded, false, true, false, true},
		// Ön provizyonda tutar bloke edilmiştir, tahsil edilmemiştir.
		{StatusPreAuthorized, false, true, false, false},
	}

	for _, test := range tests {
		response := StatusResponse{Found: true, Status: test.status}

		if got := response.IsPaid(); got != test.paid {
			t.Errorf("%q IsPaid() = %v, beklenen %v", test.status, got, test.paid)
		}

		if got := response.IsSettled(); got != test.settled {
			t.Errorf("%q IsSettled() = %v, beklenen %v", test.status, got, test.settled)
		}

		if got := response.IsCancelled(); got != test.cancelled {
			t.Errorf("%q IsCancelled() = %v, beklenen %v", test.status, got, test.cancelled)
		}

		if got := response.IsRefunded(); got != test.refunded {
			t.Errorf("%q IsRefunded() = %v, beklenen %v", test.status, got, test.refunded)
		}
	}
}
