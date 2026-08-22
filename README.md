# AnadoluPay (Go)

Türk bankaları ve ödeme sağlayıcıları için tek arayüzlü ödeme
kütüphanesi. Aynı mimarinin PHP
([voxyfy/anadolupay](https://github.com/Voxyfy/anadolupay)) ve Node.js
([@voxyfy/anadolupay-node](https://github.com/Voxyfy/anadolupay-node))
sürümlerinden taşınmıştır.

Dış bağımlılığı yoktur. XML/JSON çözümleme, imza hesabı ve HTTP taşıması
standart kütüphaneyle yapılır — para taşıyan bir kütüphanede bağımlılık
yüzeyini sıfırda tutmak bilinçli bir karardır.

## Durum

Sürücüler aşama aşama ekleniyor. Protokol bilgisi PHP ve Node
sürümlerinde çözülmüş durumda; buradaki iş onu Go'nun tip sistemine ve
hata sözleşmesine oturtmak.

| Sürücü | Paket | Durum |
| --- | --- | --- |
| Sahte geçit | `gateway/fake` | Hazır — ağ çağrısı yapmaz |
| iyzico | `gateway/iyzico` | Hazır — uçtan uca sandbox testi yapılmadı |
| PayTR | `gateway/paytr` | Hazır — uçtan uca sandbox testi yapılmadı |

Sıradaki faz: Tami, Tosla, Paycell, Moka. Banka sanal POS'ları
(NestPay/Asseco, Garanti, PosNet, PayFlex) daha sonra — test ortamları
büyük ölçüde kapalı olduğu için o sürücüler ölçülemeyen kod anlamına
geliyor.

**Testler taklit sunucuya karşı çalışıyor, gerçek sağlayıcıya karşı
değil.** İmza şemaları, alan eşlemeleri ve akışlar PHP ve Node
sürümleriyle birebir aynı ve birim testleriyle doğrulanmış durumda; ama
bir sağlayıcının canlı ucunun bunları kabul ettiği bu pakette henüz
ölçülmedi.

## Kurulum

```bash
go get github.com/Voxyfy/anadolupay-go
```

Go 1.23 veya üstü gerekir.

## Kullanım

```go
package main

import (
	"context"
	"fmt"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/gateway/fake"
)

func main() {
	client := anadolupay.New(anadolupay.Config{
		Drivers: map[string]anadolupay.Factory{
			"fake": func() (anadolupay.Gateway, error) { return fake.New(), nil },
		},
	})

	gateway, err := client.Driver("fake")
	if err != nil {
		panic(err)
	}

	response, err := gateway.CreatePayment(context.Background(), anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		SuccessURL: "https://magaza.example/odeme/basarili",
		FailURL:    "https://magaza.example/odeme/basarisiz",
		Customer: map[string]any{
			"name":  "Test Kullanıcı",
			"email": "test@example.com",
		},
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(response.Success, response.PaymentID)
}
```

Sürücüler bir fabrika haritasıyla verilir. PHP paketindeki
`config('anadolupay.drivers')` ile `config('anadolupay.banks')` ikilisinin
yerini burada tek bir harita alır: bu, kütüphanenin bir framework'e
bağımlı olmasını engeller — hangi sürücünün nasıl kurulacağını çağıran
taraf bilir.

`Client` eşzamanlı kullanıma uygundur. Sürücüler ilk istendiğinde
üretilip önbelleğe alınır, önbellek kilitle korunur.

### 3D Secure formu

Türk banka sanal POS'larında 3D akışı bir GET yönlendirmesi değil,
bankanın 3D geçidine yapılan bir HTML form POST'udur. Yanıt bu yüzden
`FormAction` + `FormFields` taşıyabilir:

```go
if response.RequiresForm() {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, response.HTMLForm(""))

	return
}
```

Üretilen form kendini gönderir ve betik çalışmazsa müşterinin elle
devam edebilmesi için bir düğme bırakır. Alanlar ada göre sıralı
yazılır: sıralamadan üretilen HTML her çağrıda farklı çıkar, bu da
testleri kırılgan yapar ve iki çıktıyı karşılaştırmayı imkânsız hâle
getirir.

## Sürücüler

### iyzico

```go
gateway, err := iyzico.New(iyzico.Config{
	BaseURL:            "https://sandbox-api.iyzipay.com",
	APIKey:             os.Getenv("IYZICO_API_KEY"),
	SecretKey:          os.Getenv("IYZICO_SECRET_KEY"),
	DefaultCallbackURL: "https://magaza.example/odeme/donus",
})
```

iyzico 3D adımında form alanları değil, base64 kodlanmış hazır bir HTML
sayfası döner; sürücü onu çözer ve `PaymentResponse.HTMLContent` içinde
verir. Her yanıt ve geri dönüş imzayla doğrulanır.

`Refund` çağrısında tutar vermek önerilir: iyzico'da tutar zorunludur ve
boş bırakıldığında sürücü ödemenin tahsil edilen tutarını sorgulayıp onu
gönderir. Kısmi iade yapılmış bir ödemede bu tutar kalan bakiyeden büyük
olabilir ve iyzico işlemi reddeder — fazla iade etmektense hata vermek
doğru davranış.

Yetenekler: durum sorgusu, BIN sorgusu, taksit sorgusu. İptal yoktur;
iyzico yalnızca iade ucu verir.

### PayTR

```go
gateway, err := paytr.New(paytr.Config{
	MerchantID:   os.Getenv("PAYTR_MERCHANT_ID"),
	MerchantKey:  os.Getenv("PAYTR_MERCHANT_KEY"),
	MerchantSalt: os.Getenv("PAYTR_MERCHANT_SALT"),
	TestMode:     true,
})
```

PayTR bir banka değil ödeme kuruluşudur: tüm bankaların kartlarını tek
entegrasyonla kabul eder. 3D akışında sürücü ağa çıkmaz, müşteri
tarayıcısının PayTR'ye POST edeceği imzalı formu döner — kart alanları
da bu forma dâhildir, yani kart verisi satıcı sunucusundan geçer.

Bildirimi kapatmak için PayTR düz metin `OK` bekler; başka bir gövde
dönerse bildirimi saatlerce yeniden gönderir. Sürücü bunu
`WebhookAcknowledger` arayüzüyle bildirir:

```go
if acknowledger, ok := gw.(anadolupay.WebhookAcknowledger); ok {
	w.Header().Set("Content-Type", acknowledger.WebhookAcknowledgementContentType())
	fmt.Fprint(w, acknowledger.WebhookAcknowledgement(true))
}
```

Yetenekler: durum sorgusu, BIN sorgusu, taksit sorgusu, webhook onayı.
İptal yoktur: PayTR gün sonu öncesi bile olsa yalnızca iade sunar.

### Sahte geçit

```go
gateway := fake.New()
```

Ağ çağrısı yapmaz, işlemleri bellekte tutar. Belirli bir siparişi
başarısız kılmak için `fake.WithApprover` kullanılır.

## Tutarlar

Tutarlar her zaman kuruş cinsinden `int64` olarak taşınır. Ödeme
yolunda kayan nokta aritmetiği yapılmaz: imzaya giren tutar dizgisinin
bir kuruş kayması işlemin banka tarafından reddedilmesine yeter.

Bankalar aynı tutarı üç ayrı biçimde ister, bu yüzden üç biçimlendirici
vardır:

```go
amount := anadolupay.FromMinorUnits(19990, "TRY")

amount.MinorUnitsString() // "19990"  — Garanti, PosNet, Kuveyt Türk
amount.DecimalString()    // "199.90" — Akbank POS, PayFlex, iyzico
amount.NaturalString()    // "199.9"  — NestPay, PayFor
amount.NumericCurrency()  // "949"    — ISO 4217 sayısal kodu
```

Dizgiden okurken `ParseDecimal` kullanılır; çevrim kayan nokta
üzerinden değil tam sayı üzerinden yapılır, böylece `"199.90"` her
zaman tam olarak 19990 kuruş olur.

`Money` bir değer tipidir: değişmezdir ve `==` ile karşılaştırılabilir.

## Sipariş numarası

Sipariş numarası bankada kalıcı bir anahtardır: aynı numara ikinci kez
gönderildiğinde banka işlemi reddeder ve numara iade/sorgulamada da
kullanıldığı için sonradan değiştirilemez. Bu yüzden numara rastgele
üretilir — sayaç tutmak kalıcı depolama ve kilit gerektirir, çakışması
da sessizce olur.

```go
orderID, err := client.OrderID() // "ODM-4KX9AB2Q7T"
```

Karakter kümesi bilinçli olarak `A-Z0-9` ile sınırlıdır: bazı bankalar
küçük harf ya da noktalama içeren sipariş numarasını reddeder, bir kısmı
da numarayı imzaya soktuğu için harf büyüklüğünü değiştirip hash'i bozar.

Ön ek ve uzunluk kod içinde ya da ortam değişkeniyle verilebilir:

```go
client := anadolupay.New(anadolupay.Config{
	Drivers: drivers,
	Order:   []anadolupay.OrderNumberOption{anadolupay.WithOrderPrefix("ODM-")},
})
```

```bash
ANADOLUPAY_ORDER_PREFIX=ODM-
ANADOLUPAY_ORDER_LENGTH=10
```

## Yetenekler

Her sürücü `Gateway` sözleşmesini uygular: satış, doğrulama, iade.
Bunların ötesindeki yetenekler ayrı arayüzlerle bildirilir ve tip
iddiasıyla yoklanır:

```go
if querier, ok := gateway.(anadolupay.StatusQuerier); ok {
	status, err := querier.Status(ctx, orderID, nil)
}
```

Kütüphanenin Go'da PHP ve TypeScript sürümlerinden daha temiz durduğu
yer budur: PHP tarafında aynı kontrol `instanceof` ile, TypeScript
tarafında derleme sonrası arayüzler silindiği için elle yazılmış
tip-koruyucu fonksiyonlarla yapılmak zorundaydı. Go'nun yapısal
arayüzleri bunu dilin kendisine devrediyor.

| Arayüz | Yetenek |
| --- | --- |
| `Canceller` | İşlem iptali (gün sonu kapanmadan önce, komisyonsuz) |
| `StatusQuerier` | Sipariş durumu sorgusu |
| `PreAuthorizer` | Ön provizyon ve provizyon kapama |
| `BinQuerier` | Kart ilk hanelerinden banka/marka/tip sorgusu |
| `InstallmentQuerier` | Taksit seçenekleri ve komisyon oranları |
| `OrderHistoryQuerier` | Sipariş hareket dökümü (mutabakat) |
| `RecurringPayer` | Tekrarlayan ödeme |
| `WebhookAcknowledger` | Sağlayıcıya özel webhook onay gövdesi |

## Hata yönetimi

Hatalar `errors.Is` ile sınıflandırılır, ayrıntıları `errors.As` ile
okunur:

```go
switch {
case errors.Is(err, anadolupay.ErrInvalidSignature):
	// Ödeme reddi değil, olası sahtecilik girişimi.

case errors.Is(err, anadolupay.ErrTransport):
	var transport *anadolupay.TransportError
	errors.As(err, &transport)

	if transport.OutcomeUncertain {
		// İşlemin gerçekleşip gerçekleşmediği bilinmiyor: yeniden
		// denemek çift çekim üretebilir, durum sorgusuyla teyit et.
	}

case errors.Is(err, anadolupay.ErrPaymentFailed):
	// Banka isteği aldı ve reddetti; sonuç kesin.
}
```

Ayrımın nedeni kurtarma davranışıdır. `ErrPaymentFailed` kesindir: para
çekilmemiştir. `ErrTransport` çoğu zaman belirsizdir — isteğin bankaya
ulaşıp ulaşmadığı, ulaştıysa işlenip işlenmediği bilinmez.
`SafeToRetry` ve `OutcomeUncertain` alanları bu ayrımı taşır.

## Loglama ve hassas veri

Log kayıtları PCI-DSS kapsamında kart verisi barındıramaz. Banka istek
ve yanıtları loglanmadan önce temizlenir:

```go
log.Printf("banka yanıtı: %v", anadolupay.ScrubMap(response.Raw))
log.Printf("istek gövdesi: %s", anadolupay.ScrubBody(rawRequest))
```

Temizleyici iki katmanlı çalışır: anahtar adına göre (CVV, şifre, API
anahtarı) ve değerin biçimine göre. İkincisi Luhn algoritmasına
dayanır — yalnızca hane sayısına bakmak yetmez, çünkü uzun sipariş
numaraları ve zaman damgaları da uzun sayı dizileridir.

`CardData` ayrıca kendini korur: `fmt` ile basıldığında kart numarası
maskeli çıkar, `%#v` biçiminde CVV de gizlenir. Yine de yapıyı hiç
loglamamak tek güvenli yoldur.

## Sürücü yazmak

Bir sürücü `Gateway` arayüzünü uygulayan herhangi bir tiptir. Sunduğu
ek yetenekleri ilgili arayüzleri uygulayarak bildirir ve bunu derleme
zamanında sabitler:

```go
var (
	_ anadolupay.Gateway       = (*Gateway)(nil)
	_ anadolupay.StatusQuerier = (*Gateway)(nil)
)
```

Sürücü işe başlamadan önce `data.WithDefaults()` çağırır: sipariş
numarası boşsa üretilir, ödeme modeli ve dil varsayılanlarına oturur.
Üretimin okuma anında değil burada olması idempotentlik içindir —
numarayı her okuyuşta yeniden üretmek, ödeme ile geri dönüş adresine
yazılan numaranın farklı olmasına ve işlemin eşlenememesine yol açar.

`gateway/fake` bu deseni uçtan uca gösterir ve ağ çağrısı yapmadığı
için testlerde doğrudan kullanılabilir.

## Paylaşılan veri

Para birimi tablosu ve sağlayıcı durum sözlükleri `data/` altındaki JSON
dosyalarına dayanır. Aynı dosyalar PHP ve Node paketlerinde de birebir
aynı içerikle taşınır; kanonik hâli
[Voxyfy/anadolupay-data](https://github.com/Voxyfy/anadolupay-data)
deposundadır: bir sağlayıcının durum kodu eşlemesi
değiştiğinde üçünde birlikte değişmesi gerekir, çünkü aynı bankanın
aynı kodu üç dilde farklı duruma eşlenirse sapma sessizce olur.

Dosyalar çalışma zamanında okunmaz; tablolar Go'da yazılıdır ve
`data_conformance_test.go` bu tabloların dosyalardan sapmasını
engeller. Sözlükler dışa kapalıdır — dışa açık bir `map`, tüketicinin
çalışma zamanında durum eşlemesini bozmasına izin verirdi. Erişim
eşleme işlevleriyle sağlanır:

```go
status := anadolupay.MapGarantiStatus("WAITINGPOSTAUTH") // pre_authorized
```

Kendi sözlüğünüzle çalışmanız gerekirse `MapStatus` doğrudan
kullanılabilir. Ayrıntı ve güncelleme akışı için `data/README.md`.

## Diğer diller

- **[Voxyfy/anadolupay](https://github.com/Voxyfy/anadolupay)** — PHP
  (Laravel) sürümü; protokol bilgisinin ilk çıkarıldığı yer.
- **[Voxyfy/anadolupay-node](https://github.com/Voxyfy/anadolupay-node)**
  — Node.js/TypeScript sürümü; bu paketin doğrudan esin kaynağı.

## Lisans

MIT. Bkz. [LICENSE.md](LICENSE.md).
