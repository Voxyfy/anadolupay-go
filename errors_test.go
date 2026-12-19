package anadolupay

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestHataSiniflari(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kind error
	}{
		{"ödeme reddi", PaymentFailedError("reddedildi", nil), ErrPaymentFailed},
		{"sürücü yok", DriverNotFoundError("garanti", []string{"fake"}), ErrDriverNotFound},
		{"çift ödeme", DuplicatePaymentError("fake", "SIPARIS-1", 30*time.Second), ErrDuplicatePayment},
		{"geçersiz imza", InvalidSignatureError("paytr", nil), ErrInvalidSignature},
		{"desteklenmeyen işlem", UnsupportedOperationError("cancel", "paytr"), ErrUnsupportedOperation},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !errors.Is(test.err, test.kind) {
				t.Errorf("%v hatası %v sınıfına uymalıydı", test.err, test.kind)
			}

			if errors.Is(test.err, ErrTransport) {
				t.Errorf("%v taşıma hatası sayılmamalıydı", test.err)
			}
		})
	}
}

// Taşıma hataları hem kendi sınıflarına hem ortak ErrTransport
// sınıfına uymalı. Çağıran taraf ayrıntıya inmeden "banka ile
// konuşulamadı" durumunu tek koşulla yakalayabilmeli.
func TestTasimaHatasiSinifHiyerarsisi(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kind error
	}{
		{"bağlantı kurulamadı", ConnectionFailed("garanti", "https://banka", nil, nil), ErrGatewayUnreachable},
		{"zaman aşımı", TimedOut("garanti", "https://banka", 30*time.Second, nil, nil), ErrGatewayUnreachable},
		{"beklenmeyen durum", UnexpectedStatus("garanti", "https://banka", 502, "", nil), ErrGatewayHTTP},
		{"çözümlenemeyen gövde", UnreadableBody("garanti", "https://banka", "", nil), ErrGatewayHTTP},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !errors.Is(test.err, test.kind) {
				t.Errorf("%v, %v sınıfına uymalıydı", test.err, test.kind)
			}

			if !errors.Is(test.err, ErrTransport) {
				t.Errorf("%v, ErrTransport sınıfına da uymalıydı", test.err)
			}

			if errors.Is(test.err, ErrPaymentFailed) {
				t.Errorf("%v ödeme reddi sayılmamalıydı", test.err)
			}
		})
	}
}

// Kurtarma davranışının dayandığı ayrım. Yeniden denemek güvenli mi,
// yoksa durum sorgusu mu gerekiyor?
func TestTasimaHatasiKurtarmaIsaretleri(t *testing.T) {
	tests := []struct {
		name             string
		err              *TransportError
		safeToRetry      bool
		outcomeUncertain bool
	}{
		{
			"bağlantı hiç kurulmadıysa yeniden denemek güvenli",
			ConnectionFailed("garanti", "https://banka", nil, nil),
			true, false,
		},
		{
			"zaman aşımında sonuç belirsiz",
			TimedOut("garanti", "https://banka", 30*time.Second, nil, nil),
			false, true,
		},
		{
			"5xx'te istek işlenmiş olabilir",
			UnexpectedStatus("garanti", "https://banka", 502, "", nil),
			false, true,
		},
		{
			"4xx'te istek işlenmemiştir",
			UnexpectedStatus("garanti", "https://banka", 400, "", nil),
			false, false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.err.SafeToRetry != test.safeToRetry {
				t.Errorf("SafeToRetry = %v, beklenen %v", test.err.SafeToRetry, test.safeToRetry)
			}

			if test.err.OutcomeUncertain != test.outcomeUncertain {
				t.Errorf("OutcomeUncertain = %v, beklenen %v", test.err.OutcomeUncertain, test.outcomeUncertain)
			}
		})
	}
}

func TestTasimaHatasiErrorsAsIleOkunur(t *testing.T) {
	// Hata, çağrı yığınında sarılmış olsa bile okunabilmeli.
	wrapped := fmt.Errorf("ödeme başlatılamadı: %w",
		TimedOut("garanti", "https://banka", 30*time.Second, nil, nil))

	var transport *TransportError
	if !errors.As(wrapped, &transport) {
		t.Fatal("sarılmış taşıma hatası errors.As ile okunamadı")
	}

	if !transport.OutcomeUncertain {
		t.Error("zaman aşımında sonuç belirsiz olmalı")
	}

	if !errors.Is(wrapped, ErrTransport) {
		t.Error("sarılmış hata ErrTransport sınıfına uymalı")
	}
}

func TestHataAltHatayiSarar(t *testing.T) {
	cause := errors.New("dns çözülemedi")
	err := ConnectionFailed("garanti", "https://banka", nil, cause)

	if !errors.Is(err, cause) {
		t.Error("alt hata Unwrap zinciriyle bulunabilmeli")
	}
}

func TestHataBaglami(t *testing.T) {
	err := DriverNotFoundError("garanti", []string{"fake", "tami"})

	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatal("hata *Error olarak okunamadı")
	}

	if typed.Context["driver"] != "garanti" {
		t.Errorf("bağlamda sürücü adı yok: %v", typed.Context)
	}

	if typed.Kind() != ErrDriverNotFound {
		t.Errorf("Kind() = %v, beklenen %v", typed.Kind(), ErrDriverNotFound)
	}
}

// Çağıranın verdiği bağlam, paketin kendi alanlarını ezmemeli.
func TestHataBaglamiPaketAlanlariniKorur(t *testing.T) {
	err := ConnectionFailed("garanti", "https://banka",
		map[string]any{"bank": "sahte", "orderId": "SIPARIS-1"}, nil)

	var typed *TransportError
	if !errors.As(err, &typed) {
		t.Fatal("hata okunamadı")
	}

	if typed.Context["bank"] != "garanti" {
		t.Errorf("bank alanı çağıran tarafından ezildi: %v", typed.Context["bank"])
	}

	if typed.Context["orderId"] != "SIPARIS-1" {
		t.Errorf("çağıranın alanı kayboldu: %v", typed.Context)
	}
}

// Gövde hata bağlamına sınırsız yazılmamalı. Log hacmini şişirir ve
// gövdede kart verisi bulunabilir.
func TestHataGovdesiKisaltilir(t *testing.T) {
	long := ""
	for len(long) < maxLoggedBodyLength*2 {
		long += "abcdefghij"
	}

	err := UnexpectedStatus("garanti", "https://banka", 500, long, nil)

	body, _ := err.Context["body"].(string)
	if len(body) > maxLoggedBodyLength {
		t.Errorf("gövde uzunluğu %d, en fazla %d olmalı", len(body), maxLoggedBodyLength)
	}
}

// Kısaltma çok baytlı karakterin ortasına düşerse geçersiz UTF-8
// bırakmamalı.
func TestHataGovdesiKisaltmaUTF8Bozmaz(t *testing.T) {
	long := ""
	for len(long) < maxLoggedBodyLength*2 {
		long += "ğüşiöç"
	}

	err := UnexpectedStatus("garanti", "https://banka", 500, long, nil)

	body, _ := err.Context["body"].(string)
	for index, character := range body {
		if character == '�' {
			t.Fatalf("kısaltma %d konumunda geçersiz UTF-8 bıraktı", index)
		}
	}
}
