package anadolupay

// InstallmentOption, bir taksit adedi için müşterinin ödeyeceği toplam
// ve aylık tutarı taşır.
//
// Komisyon oranları bankaya, karta ve kampanyaya göre değişir; sabit
// bir tablo tutmak yerine sorgulamak müşteriye yanlış tutar
// göstermeyi engeller.
type InstallmentOption struct {
	// Count, taksit adedidir; 1 tek çekim demektir.
	Count int

	TotalPrice   *Money
	MonthlyPrice *Money

	// CommissionRate, komisyon oranıdır (yüzde). nil, sağlayıcının oranı
	// bildirmediği anlamına gelir; sıfır komisyon anlamına gelmez.
	CommissionRate *float64

	BankName string

	Raw map[string]any
}

// IsSingle, seçeneğin tek çekim olup olmadığını bildirir.
func (o InstallmentOption) IsSingle() bool { return o.Count <= 1 }
