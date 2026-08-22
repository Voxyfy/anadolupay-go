package anadolupay

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// stubGateway, istemci testleri için en küçük geçit uygulamasıdır.
// Gerçek sürücü (gateway/fake) buradan kullanılamaz: iç test paketi onu
// import ederse döngü oluşur — o paket de bu paketi import eder.
type stubGateway struct{}

func (stubGateway) CreatePayment(context.Context, CreatePaymentData) (PaymentResponse, error) {
	return PaymentResponse{Success: true}, nil
}

func (stubGateway) Verify(context.Context, VerifyPaymentData) (VerificationResponse, error) {
	return VerificationResponse{Success: true, Status: VerificationSuccess}, nil
}

func (stubGateway) Refund(context.Context, RefundPaymentData) (RefundResponse, error) {
	return RefundResponse{Success: true}, nil
}

func newStub() (Gateway, error) { return stubGateway{}, nil }

func TestClientDriver(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{
			"fake": newStub,
		},
	})

	gateway, err := client.Driver("fake")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if gateway == nil {
		t.Fatal("geçit nil döndü")
	}
}

// Sürücü ilk çağrıda üretilip önbelleğe alınmalı: her istekte yeni bir
// örnek üretmek hem bağlantı havuzunu hem sürücünün kendi durumunu
// (sahte geçidin bellekteki işlemleri gibi) yok eder.
func TestClientDriverOnbellege_Alir(t *testing.T) {
	calls := 0

	client := New(Config{
		Drivers: map[string]Factory{
			"fake": func() (Gateway, error) {
				calls++

				return stubGateway{}, nil
			},
		},
	})

	first, err := client.Driver("fake")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	second, err := client.Driver("fake")
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if first != second {
		t.Error("aynı sürücü için farklı örnekler döndü")
	}

	if calls != 1 {
		t.Errorf("fabrika %d kez çağrıldı, beklenen 1", calls)
	}
}

func TestClientBilinmeyenSurucu(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{
			"fake": newStub,
		},
	})

	_, err := client.Driver("garanti")
	if err == nil {
		t.Fatal("bilinmeyen sürücü için hata beklendi")
	}

	if !errors.Is(err, ErrDriverNotFound) {
		t.Errorf("hata sınıfı ErrDriverNotFound olmalı: %v", err)
	}

	// Yapılandırma hatalarının en sık nedeni sürücü adının yanlış
	// yazılmasıdır; kullanılabilir adların hata bağlamında olması gerekir.
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatal("hata *Error olarak okunamadı")
	}

	available, _ := typed.Context["available"].([]string)
	if len(available) != 1 || available[0] != "fake" {
		t.Errorf("bağlamdaki sürücü listesi = %v, beklenen [fake]", available)
	}
}

func TestClientFabrikaHatasiIletilir(t *testing.T) {
	sentinel := errors.New("eksik kimlik bilgisi")

	client := New(Config{
		Drivers: map[string]Factory{
			"garanti": func() (Gateway, error) { return nil, sentinel },
		},
	})

	_, err := client.Driver("garanti")
	if !errors.Is(err, sentinel) {
		t.Errorf("fabrika hatası iletilmedi: %v", err)
	}
}

func TestClientBosGecitReddedilir(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{
			"bozuk": func() (Gateway, error) { return nil, nil },
		},
	})

	if _, err := client.Driver("bozuk"); err == nil {
		t.Fatal("nil geçit döndüren fabrika için hata beklendi")
	}
}

func TestClientAvailableSirali(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{
			"tami":    newStub,
			"fake":    newStub,
			"garanti": newStub,
		},
	})

	got := client.Available()
	want := []string{"fake", "garanti", "tami"}

	if len(got) != len(want) {
		t.Fatalf("Available() = %v, beklenen %v", got, want)
	}

	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("Available() = %v, beklenen %v", got, want)
		}
	}
}

// Yapılandırma kopyalanmalı: çağıran taraf haritayı sonradan
// değiştirdiğinde istemcinin davranışı çalışma ortasında değişmemeli.
func TestClientYapilandirmayiKopyalar(t *testing.T) {
	drivers := map[string]Factory{
		"fake": newStub,
	}

	client := New(Config{Drivers: drivers})

	delete(drivers, "fake")
	drivers["sonradan"] = newStub

	if _, err := client.Driver("fake"); err != nil {
		t.Errorf("kopyalanmış sürücü kayboldu: %v", err)
	}

	if _, err := client.Driver("sonradan"); err == nil {
		t.Error("sonradan eklenen sürücü istemciye sızdı")
	}
}

func TestClientOrderID(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{},
		Order:   []OrderNumberOption{WithOrderPrefix("ODM-"), WithOrderLength(8)},
	})

	orderID, err := client.OrderID()
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if len(orderID) != len("ODM-")+8 {
		t.Errorf("sipariş numarası = %q, uzunluk beklentiyi karşılamıyor", orderID)
	}
}

// Go'da aynı istemciye birden fazla goroutine'den erişilmesi olağandır;
// her HTTP isteği ayrı bir goroutine'dir. Bu test -race ile anlamlıdır.
func TestClientEszamanliErisim(t *testing.T) {
	client := New(Config{
		Drivers: map[string]Factory{
			"fake": newStub,
		},
	})

	var group sync.WaitGroup

	for i := 0; i < 64; i++ {
		group.Add(1)

		go func() {
			defer group.Done()

			gateway, err := client.Driver("fake")
			if err != nil {
				t.Errorf("beklenmeyen hata: %v", err)

				return
			}

			if _, err := gateway.CreatePayment(context.Background(), CreatePaymentData{
				Amount: FromMinorUnits(100, "TRY"),
			}); err != nil {
				t.Errorf("ödeme hatası: %v", err)
			}

			_ = client.Available()
		}()
	}

	group.Wait()
}
