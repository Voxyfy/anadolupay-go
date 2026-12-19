package anadolupay

import (
	"errors"
	"testing"
)

func TestParseDecimal(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int64
	}{
		{"tam sayı", "199", 19900},
		{"iki ondalık", "199.90", 19990},
		{"tek ondalık", "199.9", 19990},
		{"virgüllü ayraç", "199,90", 19990},
		{"sıfır", "0", 0},
		{"boşluklu", "  12.34  ", 1234},
		{"üçüncü hane yukarı yuvarlanır", "0.005", 1},
		{"üçüncü hane aşağı kalır", "0.004", 0},
		{"yuvarlama tam kısma taşar", "199.995", 20000},
		{"negatif", "-5.50", -550},
		{"büyük tutar", "1234567.89", 123456789},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			money, err := ParseDecimal(test.input, "TRY")
			if err != nil {
				t.Fatalf("ParseDecimal(%q) beklenmeyen hata: %v", test.input, err)
			}

			if money.MinorUnits() != test.want {
				t.Errorf("ParseDecimal(%q) = %d kuruş, beklenen %d", test.input, money.MinorUnits(), test.want)
			}
		})
	}
}

func TestParseDecimalGecersizGirdi(t *testing.T) {
	for _, input := range []string{"", "abc", "1.2.3", "12,34,56", "1e5", "--5", "+5"} {
		if _, err := ParseDecimal(input, "TRY"); err == nil {
			t.Errorf("ParseDecimal(%q) hata döndürmeliydi", input)
		} else if !errors.Is(err, ErrPaymentFailed) {
			t.Errorf("ParseDecimal(%q) hatası ErrPaymentFailed olmalı, alınan: %v", input, err)
		}
	}
}

// Bankaların aynı tutarı üç ayrı biçimde beklemesi bu paketin en sık
// hata kaynağı olduğu için üç biçimlendirici birlikte doğrulanıyor.
func TestMoneyBicimlendirme(t *testing.T) {
	tests := []struct {
		minorUnits int64
		decimal    string
		natural    string
		minor      string
	}{
		{19990, "199.90", "199.9", "19990"},
		{10000, "100.00", "100", "10000"},
		{100000, "1000.00", "1000", "100000"},
		{1, "0.01", "0.01", "1"},
		{0, "0.00", "0", "0"},
		{19999, "199.99", "199.99", "19999"},
		{-550, "-5.50", "-5.5", "-550"},
		{5, "0.05", "0.05", "5"},
		{50, "0.50", "0.5", "50"},
	}

	for _, test := range tests {
		money := FromMinorUnits(test.minorUnits, "TRY")

		if got := money.DecimalString(); got != test.decimal {
			t.Errorf("%d kuruş DecimalString() = %q, beklenen %q", test.minorUnits, got, test.decimal)
		}

		if got := money.NaturalString(); got != test.natural {
			t.Errorf("%d kuruş NaturalString() = %q, beklenen %q", test.minorUnits, got, test.natural)
		}

		if got := money.MinorUnitsString(); got != test.minor {
			t.Errorf("%d kuruş MinorUnitsString() = %q, beklenen %q", test.minorUnits, got, test.minor)
		}
	}
}

func TestFromFloatKayanNoktaArtiginiTasimaz(t *testing.T) {
	// 0.1 + 0.2, ikili gösterimde tam olarak 0.3 değildir. Kuruşa
	// taşımaması gerekir.
	if got := FromFloat(0.1+0.2, "TRY").MinorUnits(); got != 30 {
		t.Errorf("FromFloat(0.1+0.2) = %d kuruş, beklenen 30", got)
	}

	if got := FromFloat(199.90, "TRY").MinorUnits(); got != 19990 {
		t.Errorf("FromFloat(199.90) = %d kuruş, beklenen 19990", got)
	}

	if got := FromFloat(-5.50, "TRY").MinorUnits(); got != -550 {
		t.Errorf("FromFloat(-5.50) = %d kuruş, beklenen -550", got)
	}
}

func TestMoneyParaBirimiNormalizasyonu(t *testing.T) {
	money := FromMinorUnits(100, " try ")

	if money.Currency() != "TRY" {
		t.Errorf("Currency() = %q, beklenen TRY", money.Currency())
	}

	numeric, err := money.NumericCurrency()
	if err != nil {
		t.Fatalf("NumericCurrency() beklenmeyen hata: %v", err)
	}

	if numeric != "949" {
		t.Errorf("NumericCurrency() = %q, beklenen 949", numeric)
	}
}

func TestMoneyDesteklenmeyenParaBirimi(t *testing.T) {
	if _, err := FromMinorUnits(100, "XYZ").NumericCurrency(); err == nil {
		t.Fatal("desteklenmeyen para birimi için hata beklendi")
	}
}

// Money değer tipi olduğu için karşılaştırma operatörüyle kıyaslanabilir
// olmalı. Bu davranış paketin sözleşmesinin parçasıdır.
func TestMoneyKarsilastirilabilir(t *testing.T) {
	if FromMinorUnits(100, "TRY") != FromMinorUnits(100, "TRY") {
		t.Error("aynı tutar ve para birimi eşit olmalı")
	}

	if FromMinorUnits(100, "TRY") == FromMinorUnits(100, "USD") {
		t.Error("farklı para birimleri eşit olmamalı")
	}
}

func TestMoneyWithAmountVeIsZero(t *testing.T) {
	money := FromMinorUnits(19990, "TRY")

	if money.IsZero() {
		t.Error("19990 kuruş sıfır sayılmamalı")
	}

	replaced := money.WithAmount(0)

	if !replaced.IsZero() || replaced.Currency() != "TRY" {
		t.Errorf("WithAmount(0) = %v, sıfır ve TRY olmalı", replaced)
	}

	if money.MinorUnits() != 19990 {
		t.Error("WithAmount özgün tutarı değiştirmemeli")
	}
}

func TestMoneyString(t *testing.T) {
	if got := FromMinorUnits(19990, "TRY").String(); got != "199.90 TRY" {
		t.Errorf("String() = %q, beklenen \"199.90 TRY\"", got)
	}

	// Sıfır değerinde para birimi yoktur. Gösterimin ardında boşluk kalmamalı.
	if got := (Money{}).String(); got != "0.00" {
		t.Errorf("boş Money String() = %q, beklenen \"0.00\"", got)
	}
}
