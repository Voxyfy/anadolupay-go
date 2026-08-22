package anadolupay

import (
	"fmt"
	"time"
)

// RecurringFrequency, tekrarlayan ödemenin dönem birimidir.
type RecurringFrequency string

const (
	FrequencyDay   RecurringFrequency = "day"
	FrequencyWeek  RecurringFrequency = "week"
	FrequencyMonth RecurringFrequency = "month"
	FrequencyYear  RecurringFrequency = "year"
)

var recurringFrequencies = []RecurringFrequency{
	FrequencyDay,
	FrequencyWeek,
	FrequencyMonth,
	FrequencyYear,
}

// RecurringFrequencies, desteklenen dönem birimlerini döndürür.
func RecurringFrequencies() []RecurringFrequency {
	// Kopya döndürülür: çağıran tarafın diliminde yaptığı değişiklik
	// paketin iç durumunu bozmasın.
	frequencies := make([]RecurringFrequency, len(recurringFrequencies))
	copy(frequencies, recurringFrequencies)

	return frequencies
}

// RecurringPlan, tekrarlayan ödeme planıdır.
//
// Plan ilk ödemeyle birlikte bankaya bildirilir; sonraki çekimleri
// banka kendisi başlatır ve kart bilgisi tekrar gönderilmez. Taksitten
// farkı budur: taksitte tek tutar bankaca bölünür, tekrarlayan ödemede
// her dönem için yeni bir çekim yapılır.
//
// Plan, [CreatePaymentData.Metadata] içinde "recurring" anahtarıyla
// taşınır.
type RecurringPlan struct {
	// Interval, frekans çarpanıdır: 2 + FrequencyMonth iki ayda bir demektir.
	Interval int

	Frequency RecurringFrequency

	// PaymentCount, toplam çekim sayısıdır.
	PaymentCount int

	StartDate *time.Time

	// EndDate, planın bitiş tarihidir. PayFlex bu alanı zorunlu tutar.
	EndDate *time.Time
}

// Validate, planın tutarlı olup olmadığını denetler. Sürücüler planı
// bankaya göndermeden önce bunu çağırır.
func (p RecurringPlan) Validate() error {
	if !p.knownFrequency() {
		return PaymentFailedError(
			fmt.Sprintf("geçersiz tekrar frekansı: %q", p.Frequency),
			map[string]any{"frequency": p.Frequency, "supported": RecurringFrequencies()},
		)
	}

	if p.Interval < 1 || p.PaymentCount < 1 {
		return PaymentFailedError(
			"tekrar aralığı ve çekim sayısı en az 1 olmalıdır",
			map[string]any{"interval": p.Interval, "paymentCount": p.PaymentCount},
		)
	}

	return nil
}

// FrequencyCode, frekansı bankanın beklediği koda çevirir. Banka o
// frekansı desteklemiyorsa hata döner — desteklenmeyen bir frekansı
// en yakınına yuvarlamak müşteriden yanlış sıklıkta para çekilmesine
// yol açar.
func (p RecurringPlan) FrequencyCode(dictionary map[RecurringFrequency]string) (string, error) {
	code, ok := dictionary[p.Frequency]
	if !ok {
		supported := make([]RecurringFrequency, 0, len(dictionary))
		for frequency := range dictionary {
			supported = append(supported, frequency)
		}

		return "", PaymentFailedError(
			fmt.Sprintf("banka tekrar frekansını desteklemiyor: %q", p.Frequency),
			map[string]any{"frequency": p.Frequency, "supported": supported},
		)
	}

	return code, nil
}

func (p RecurringPlan) knownFrequency() bool {
	for _, frequency := range recurringFrequencies {
		if frequency == p.Frequency {
			return true
		}
	}

	return false
}
