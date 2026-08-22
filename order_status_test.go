package anadolupay

import "testing"

func TestMapStatus(t *testing.T) {
	dictionary := map[string]OrderStatus{
		"APPROVED": StatusPaid,
		"DECLINED": StatusFailed,
		"1":        StatusPaid,
	}

	tests := map[string]OrderStatus{
		"APPROVED":   StatusPaid,
		"approved":   StatusPaid,
		"  Approved": StatusPaid,
		"DECLINED":   StatusFailed,
		"1":          StatusPaid,
	}

	for code, want := range tests {
		if got := MapStatus(code, dictionary); got != want {
			t.Errorf("MapStatus(%q) = %q, beklenen %q", code, got, want)
		}
	}
}

// Bilinmeyen bir kodu sessizce "başarılı" saymak ödeme yolunda
// yapılabilecek en pahalı hatadır; bilinmediğini söylemek doğrudur.
func TestMapStatusTaninmayanKod(t *testing.T) {
	dictionary := map[string]OrderStatus{"APPROVED": StatusPaid}

	for _, code := range []string{"", "   ", "BILINMEYEN", "99"} {
		if got := MapStatus(code, dictionary); got != StatusUnknown {
			t.Errorf("MapStatus(%q) = %q, beklenen %q", code, got, StatusUnknown)
		}
	}

	if got := MapStatus("APPROVED", nil); got != StatusUnknown {
		t.Errorf("boş sözlükte MapStatus = %q, beklenen %q", got, StatusUnknown)
	}
}

// Büyük harfe çevrilerek bulunamayan kod, ham hâliyle de aranmalı:
// bazı sağlayıcıların kodları küçük harf duyarlıdır.
func TestMapStatusHamKodlaDaArar(t *testing.T) {
	dictionary := map[string]OrderStatus{"pending_3d": StatusPending}

	if got := MapStatus("pending_3d", dictionary); got != StatusPending {
		t.Errorf("MapStatus = %q, beklenen %q", got, StatusPending)
	}
}
