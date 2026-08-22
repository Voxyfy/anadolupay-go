package anadolupay

import "testing"

func TestRecurringPlanValidate(t *testing.T) {
	valid := RecurringPlan{Interval: 1, Frequency: FrequencyMonth, PaymentCount: 12}

	if err := valid.Validate(); err != nil {
		t.Fatalf("geçerli plan reddedildi: %v", err)
	}

	invalid := []RecurringPlan{
		{Interval: 1, Frequency: "haftalik", PaymentCount: 12},
		{Interval: 1, Frequency: "", PaymentCount: 12},
		{Interval: 0, Frequency: FrequencyMonth, PaymentCount: 12},
		{Interval: 1, Frequency: FrequencyMonth, PaymentCount: 0},
		{Interval: -2, Frequency: FrequencyMonth, PaymentCount: -1},
	}

	for _, plan := range invalid {
		if err := plan.Validate(); err == nil {
			t.Errorf("geçersiz plan kabul edildi: %+v", plan)
		}
	}
}

func TestRecurringPlanFrequencyCode(t *testing.T) {
	plan := RecurringPlan{Interval: 1, Frequency: FrequencyMonth, PaymentCount: 12}

	code, err := plan.FrequencyCode(map[RecurringFrequency]string{
		FrequencyMonth: "M",
		FrequencyYear:  "Y",
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if code != "M" {
		t.Errorf("FrequencyCode() = %q, beklenen M", code)
	}
}

// Desteklenmeyen bir frekansı en yakınına yuvarlamak müşteriden yanlış
// sıklıkta para çekilmesine yol açar; hata dönmesi gerekir.
func TestRecurringPlanDesteklenmeyenFrekans(t *testing.T) {
	plan := RecurringPlan{Interval: 1, Frequency: FrequencyDay, PaymentCount: 30}

	if _, err := plan.FrequencyCode(map[RecurringFrequency]string{FrequencyMonth: "M"}); err == nil {
		t.Fatal("desteklenmeyen frekans için hata beklendi")
	}
}

// Dışa verilen dilim kopya olmalı: çağıranın değişikliği paketin iç
// durumunu bozmamalı.
func TestRecurringFrequenciesKopyaDoner(t *testing.T) {
	first := RecurringFrequencies()
	first[0] = "bozuk"

	if RecurringFrequencies()[0] == "bozuk" {
		t.Error("dışa verilen dilim paketin iç durumunu paylaşıyor")
	}
}
