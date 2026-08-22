package anadolupay_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/gateway/fake"
)

// Bir ödeme başlatıp durumunu sorgulamanın en kısa hâli.
func Example() {
	client := anadolupay.New(anadolupay.Config{
		Drivers: map[string]anadolupay.Factory{
			"fake": func() (anadolupay.Gateway, error) { return fake.New(), nil },
		},
	})

	gateway, err := client.Driver("fake")
	if err != nil {
		fmt.Println("sürücü alınamadı:", err)

		return
	}

	ctx := context.Background()

	response, err := gateway.CreatePayment(ctx, anadolupay.CreatePaymentData{
		Amount:  anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID: "ODM-DEMO1",
		Customer: map[string]any{
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
		},
	})
	if err != nil {
		fmt.Println("ödeme başlatılamadı:", err)

		return
	}

	fmt.Println("başarılı:", response.Success)
	fmt.Println("ödeme no:", response.PaymentID)

	// Output:
	// başarılı: true
	// ödeme no: ODM-DEMO1
}

// Bir sürücünün temel sözleşmenin ötesindeki yetenekleri tip iddiasıyla
// yoklanır. Go'nun yapısal arayüzleri bu kontrolü dilin kendisine
// devreder; PHP tarafında aynı iş instanceof ile, TypeScript tarafında
// elle yazılmış tip-koruyucu fonksiyonlarla yapılmak zorundaydı.
func ExampleStatusQuerier() {
	var gateway anadolupay.Gateway = fake.New()

	ctx := context.Background()

	if _, err := gateway.CreatePayment(ctx, anadolupay.CreatePaymentData{
		Amount:  anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID: "ODM-DEMO2",
	}); err != nil {
		fmt.Println("ödeme başlatılamadı:", err)

		return
	}

	querier, ok := gateway.(anadolupay.StatusQuerier)
	if !ok {
		fmt.Println("bu sürücü durum sorgusu sunmuyor")

		return
	}

	status, err := querier.Status(ctx, "ODM-DEMO2", nil)
	if err != nil {
		fmt.Println("durum sorgulanamadı:", err)

		return
	}

	fmt.Println("durum:", status.Status)
	fmt.Println("tahsil edildi:", status.IsPaid())

	// Output:
	// durum: paid
	// tahsil edildi: true
}

// Bankalar aynı tutarı üç ayrı biçimde bekler; imza bu dizgiden
// hesaplandığı için biçimin birebir doğru olması gerekir.
func ExampleMoney() {
	amount := anadolupay.FromMinorUnits(19990, "TRY")

	fmt.Println("kuruş: ", amount.MinorUnitsString())
	fmt.Println("ondalık:", amount.DecimalString())
	fmt.Println("doğal:  ", amount.NaturalString())

	numeric, err := amount.NumericCurrency()
	if err != nil {
		fmt.Println("para birimi çevrilemedi:", err)

		return
	}

	fmt.Println("iso kodu:", numeric)

	// Output:
	// kuruş:  19990
	// ondalık: 199.90
	// doğal:   199.9
	// iso kodu: 949
}

// Taşıma hatası ile bankanın iş kuralı reddi ayrı ele alınır: reddi
// yeniden denemek anlamlıdır, belirsiz bir taşıma hatasını yeniden
// denemek çift çekim üretebilir.
func ExampleTransportError() {
	err := anadolupay.TimedOut("garanti", "https://banka/uc", 30_000_000_000, nil, nil)

	fmt.Println("taşıma hatası mı:", errors.Is(err, anadolupay.ErrTransport))
	fmt.Println("ödeme reddi mi:  ", errors.Is(err, anadolupay.ErrPaymentFailed))

	var transport *anadolupay.TransportError
	if errors.As(err, &transport) {
		fmt.Println("yeniden denemek güvenli:", transport.SafeToRetry)
		fmt.Println("sonuç belirsiz:         ", transport.OutcomeUncertain)
	}

	// Output:
	// taşıma hatası mı: true
	// ödeme reddi mi:   false
	// yeniden denemek güvenli: false
	// sonuç belirsiz:          true
}

// Banka istek ve yanıtları loglanmadan önce temizlenir; log kayıtları
// PCI-DSS kapsamında kart verisi barındıramaz.
func ExampleScrubBody() {
	body := "clientid=100&pan=4111111111111111&cvv=123&amount=199.90"

	fmt.Println(anadolupay.ScrubBody(body))

	// Output:
	// clientid=100&pan=411111******1111&cvv=[gizlendi]&amount=199.90
}
