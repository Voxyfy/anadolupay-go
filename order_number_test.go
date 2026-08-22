package anadolupay

import (
	"errors"
	"strings"
	"testing"
)

func TestMakeOrderNumberVarsayilan(t *testing.T) {
	t.Setenv(envOrderPrefix, "")
	t.Setenv(envOrderLength, "")

	number, err := MakeOrderNumber()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(number) != defaultOrderRandomLength {
		t.Errorf("uzunluk %d, beklenen %d (%q)", len(number), defaultOrderRandomLength, number)
	}

	for _, character := range number {
		if !strings.ContainsRune(orderAlphabet, character) {
			t.Errorf("%q karakteri alfabede yok: %q", character, number)
		}
	}
}

func TestMakeOrderNumberOnEkVeUzunluk(t *testing.T) {
	number, err := MakeOrderNumber(WithOrderPrefix("ODM-"), WithOrderLength(8))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !strings.HasPrefix(number, "ODM-") {
		t.Errorf("%q, ODM- ile başlamalı", number)
	}

	if len(number) != len("ODM-")+8 {
		t.Errorf("uzunluk %d, beklenen %d (%q)", len(number), len("ODM-")+8, number)
	}
}

func TestMakeOrderNumberOrtamDegiskeni(t *testing.T) {
	t.Setenv(envOrderPrefix, "ENV-")
	t.Setenv(envOrderLength, "7")

	number, err := MakeOrderNumber()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !strings.HasPrefix(number, "ENV-") || len(number) != len("ENV-")+7 {
		t.Errorf("ortam değişkenleri uygulanmadı: %q", number)
	}
}

// Seçeneğin "verilmedi" ile "boş verildi" ayrımı: WithOrderPrefix("")
// ortam değişkenini bilinçli olarak devre dışı bırakır.
func TestMakeOrderNumberBosOnEkOrtamDegiskeniniEzer(t *testing.T) {
	t.Setenv(envOrderPrefix, "ENV-")

	number, err := MakeOrderNumber(WithOrderPrefix(""))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if strings.HasPrefix(number, "ENV-") {
		t.Errorf("boş ön ek verildiğinde ortam değişkeni uygulanmamalı: %q", number)
	}

	if len(number) != defaultOrderRandomLength {
		t.Errorf("uzunluk %d, beklenen %d", len(number), defaultOrderRandomLength)
	}
}

func TestMakeOrderNumberGecersizOnEk(t *testing.T) {
	for _, prefix := range []string{"ODM.", "ODM/", "ODM ", "ÖDM-", "ODM#"} {
		_, err := MakeOrderNumber(WithOrderPrefix(prefix))
		if err == nil {
			t.Errorf("%q ön eki reddedilmeliydi", prefix)
			continue
		}

		if !errors.Is(err, ErrPaymentFailed) {
			t.Errorf("%q için hata sınıfı ErrPaymentFailed olmalı: %v", prefix, err)
		}
	}
}

func TestMakeOrderNumberCokKisaUzunluk(t *testing.T) {
	for _, length := range []int{0, 1, 5, -3} {
		if _, err := MakeOrderNumber(WithOrderLength(length)); err == nil {
			t.Errorf("%d uzunluğu reddedilmeliydi", length)
		}
	}
}

// Sayıya çevrilemeyen ortam değişkeni sessizce varsayılana düşmez:
// yanlış yazılmış bir değerin fark edilmesi gerekir.
func TestMakeOrderNumberBozukOrtamUzunlugu(t *testing.T) {
	t.Setenv(envOrderLength, "abc")

	if _, err := MakeOrderNumber(); err == nil {
		t.Fatal("geçersiz ANADOLUPAY_ORDER_LENGTH için hata beklendi")
	}
}

// Sipariş numarası bankada kalıcı bir anahtardır ve çakışması işlemin
// reddedilmesine yol açar; üretimin gerçekten dağıldığını doğruluyoruz.
func TestMakeOrderNumberCakismiyor(t *testing.T) {
	const count = 5000

	seen := make(map[string]bool, count)

	for i := 0; i < count; i++ {
		number, err := MakeOrderNumber()
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}

		if seen[number] {
			t.Fatalf("%d üretimde çakışma: %q", count, number)
		}

		seen[number] = true
	}
}
