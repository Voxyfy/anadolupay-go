# AnadoluPay (Go) — Türk bankaları için sanal POS ve ödeme kütüphanesi

<p align="center">
  <img src=".github/banner.png" alt="anadolupay-go — Türk bankaları için Go ödeme kütüphanesi" width="640">
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/Voxyfy/anadolupay-go"><img src="https://pkg.go.dev/badge/github.com/Voxyfy/anadolupay-go.svg" alt="Go Reference"></a>
  <a href="https://github.com/Voxyfy/anadolupay-go/tags"><img src="https://img.shields.io/github/v/tag/Voxyfy/anadolupay-go?label=s%C3%BCr%C3%BCm&color=00ADD8" alt="Sürüm"></a>
  <img src="https://img.shields.io/badge/go-1.23%2B-00ADD8" alt="Go 1.23 veya üstü">
  <img src="https://img.shields.io/badge/ba%C4%9F%C4%B1ml%C4%B1l%C4%B1k-0-brightgreen" alt="Sıfır dış bağımlılık">
  <a href="LICENSE"><img src="https://img.shields.io/badge/lisans-MIT-blue" alt="MIT lisansı"></a>
</p>

**Türk bankalarının sanal POS sistemleri ve ödeme kuruluşları için tek
arayüzlü, framework'e bağımlı olmayan bir Go ödeme kütüphanesi.** 3D
Secure, ön provizyon, provizyon kapama, iade, iptal, durum sorgusu,
taksit sorgusu, BIN sorgusu ve tekrarlayan ödeme — hepsi aynı `Gateway`
arayüzünün arkasında.

Tek arayüzle **19 sürücü, 25'ten fazla banka ve ödeme kuruluşu**: Akbank,
İş Bankası, Ziraat Bankası, Halkbank, QNB Finansbank, TEB, Şekerbank,
Anadolubank, ING (NestPay/Asseco), Garanti BBVA (GVPS), Yapı Kredi
(PosNet), Albaraka Türk (PosNet V1), VakıfBank (PayFlex), DenizBank
(InterPos), Kuveyt Türk ve Vakıf Katılım (BOA), Ziraat Katılım ve Enpara
(PayFor), iyzico, PayTR, Tosla, Moka United, Paycell, Tami, Paratika
(Payten) ve Craftgate.

```bash
go get github.com/Voxyfy/anadolupay-go
```

## Neden bu paket var

Go tarafında Türk ödeme ekosistemi fiilen boş. Ölçtüğümüzde gördüğümüz
şuydu: mevcut kütüphaneler tek bir bankayı ya da tek bir protokolü
kapsıyor, çoğu yıllardır güncellenmiyor ve onlarca sağlayıcıyı tek
arayüzde toplayan testli bir paket yok. Craftgate tek istisna — onun
resmi ve bakımlı bir Go istemcisi var.

Bu paketin dayandığı üç şey:

- **Protokoller sıfırdan çıkarılmadı.** Aynı mimarinin PHP
  ([voxyfy/anadolupay](https://github.com/Voxyfy/anadolupay)) ve Node.js
  ([@voxyfy/anadolupay-node](https://github.com/Voxyfy/anadolupay-node))
  sürümleri gerçek banka test ortamlarına karşı tek tek ölçülerek
  doğrulanmıştı. İmza sırası, alan adları, 3D Secure akışının
  dokümanlarda yazmayan gerçek davranışı elimizdeydi.
- **Sıfır dış bağımlılık.** XML/JSON çözümleme, ISO-8859-9 kodlama, imza
  hesabı ve HTTP taşıması standart kütüphaneyle yapılır. Para taşıyan
  bir kütüphanede bağımlılık yüzeyini sıfırda tutmak bilinçli bir
  karardır; `go.mod` bu yüzden Go 1.23'te duruyor ve tüketiciyi daha
  yeni bir sürüme zorlamıyor.
- **Kod çevirmek, protokolü yeniden ölçmek değildir.** PHP tarafındaki
  en kalıcı ders şu: bir sürücünün "doğru yazılmış olması" ile "gerçekten
  bir bankaya karşı çalışması" ayrı şeyler. Bu paketteki testler taklit
  sunucuya karşı çalışıyor; canlı doğrulama hâlâ yol haritasında.

## Durum

Node sürümündeki tüm sürücüler taşındı. Protokol bilgisi PHP ve Node
sürümlerinde çözülmüş durumda; buradaki iş onu Go'nun tip sistemine ve
hata sözleşmesine oturtmaktı.

| Sürücü | Paket | Yetenekler |
| --- | --- | --- |
| Sahte geçit | `gateway/fake` | Durum sorgusu, iptal — ağ çağrısı yapmaz |
| iyzico | `gateway/iyzico` | Durum, BIN, taksit |
| PayTR | `gateway/paytr` | Durum, BIN, taksit, webhook onayı |
| Tosla | `gateway/tosla` | Durum, iptal, ön provizyon, taksit, hareket dökümü |
| Moka | `gateway/moka` | Durum, iptal, ön provizyon, BIN, hareket dökümü, webhook onayı |
| Tami | `gateway/tami` | Durum, iptal, ön provizyon |
| Paycell | `gateway/paycell` | Durum, iptal, ön provizyon |
| NestPay ailesi | `gateway/asseco` | Durum, iptal, ön provizyon, hareket dökümü, tekrarlayan ödeme |
| Garanti BBVA | `gateway/garanti` | Durum, iptal, ön provizyon, BIN, hareket dökümü, tekrarlayan ödeme |
| Yapı Kredi PosNet | `gateway/posnet` | Durum, iptal, ön provizyon |
| PayFlex | `gateway/payflex` | Durum, iptal, ön provizyon, tekrarlayan ödeme |
| PayFor | `gateway/payfor` | Durum, iptal, ön provizyon, hareket dökümü |
| InterPos | `gateway/interpos` | Durum, iptal, ön provizyon |
| Kuveyt Türk | `gateway/kuveytpos` | Durum, iptal |
| Vakıf Katılım | `gateway/vakifkatilim` | Durum, iptal, ön provizyon, hareket dökümü |
| Akbank POS | `gateway/akbankpos` | İptal, ön provizyon, hareket dökümü, tekrarlayan ödeme |
| Albaraka PosNet V1 | `gateway/posnetv1` | Durum, iptal, ön provizyon |
| Paratika | `gateway/paratika` | Durum, iptal, ön provizyon, BIN, taksit, hareket dökümü |
| Craftgate | `gateway/craftgate` | Durum, ön provizyon, BIN, taksit, hareket dökümü, webhook imzası |
| Stripe | `gateway/stripe` | Durum, iptal, ön provizyon, webhook imzası (gerçek hesapla denenmedi) |

### Hangi banka hangi sürücüde

Bir sanal POS altyapısını birden çok banka paylaşıyor; o yüzden sürücü
sayısı banka sayısından az. Banka adı yapılandırmada veriliyor.

| Banka / kuruluş | Altyapı | Sürücü |
| --- | --- | --- |
| Akbank | NestPay / Asseco | `gateway/asseco` |
| Akbank (yeni JSON API) | Akbank POS | `gateway/akbankpos` |
| İş Bankası | NestPay / Asseco | `gateway/asseco` |
| Ziraat Bankası | NestPay / Asseco | `gateway/asseco` |
| Halkbank | NestPay / Asseco | `gateway/asseco` |
| QNB Finansbank | NestPay / Asseco | `gateway/asseco` |
| TEB | NestPay / Asseco | `gateway/asseco` |
| Şekerbank | NestPay / Asseco | `gateway/asseco` |
| Anadolubank | NestPay / Asseco | `gateway/asseco` |
| ING | NestPay / Asseco | `gateway/asseco` |
| Garanti BBVA | GVPS | `gateway/garanti` |
| Yapı Kredi | PosNet (XML) | `gateway/posnet` |
| Albaraka Türk | PosNet V1 (JSON) | `gateway/posnetv1` |
| VakıfBank | PayFlex V4 | `gateway/payflex` |
| Ziraat Bankası (PayFlex) | PayFlex V4 | `gateway/payflex` |
| İş Bankası (PayFlex) | PayFlex V4 | `gateway/payflex` |
| DenizBank | InterPos (Intertech) | `gateway/interpos` |
| QNB Finansbank (PayFor) | PayFor | `gateway/payfor` |
| Enpara | PayFor | `gateway/payfor` |
| Ziraat Katılım | PayFor | `gateway/payfor` |
| Kuveyt Türk | BOA / TDV2.0 | `gateway/kuveytpos` |
| Vakıf Katılım | BOA | `gateway/vakifkatilim` |
| iyzico | — | `gateway/iyzico` |
| PayTR | — | `gateway/paytr` |
| Tosla (AkÖde) | — | `gateway/tosla` |
| Moka United | — | `gateway/moka` |
| Paycell (Turkcell) | — | `gateway/paycell` |
| Tami | — | `gateway/tami` |
| Paratika (Payten) | çoklu sanal POS | `gateway/paratika` |
| Craftgate | çoklu sanal POS | `gateway/craftgate` |
| Stripe | küresel ödeme platformu | `gateway/stripe` |

Üç ayrıntı tabloda görünmüyor:

- **Akbank iki kez geçiyor** çünkü iki ayrı altyapısı var. Yeni JSON
  API'si `gateway/akbankpos`, NestPay tabanlı eski kurulumu
  `gateway/asseco` içinde yaşamaya devam ediyor.
- **Paratika ve Craftgate banka değil**, birden çok sanal POS'u tek API
  arkasında toplayan platformlar.
- **Param taşınmadı.** Sanal POS altyapısı TMSF kayyımlığında fiilen
  kapalı olduğu için PHP sürümünde de aktif sürdürülmüyor.

**Testler taklit sunucuya karşı çalışıyor, gerçek sağlayıcıya karşı
değil.** İmza şemaları, alan eşlemeleri ve akışlar PHP ve Node
sürümleriyle birebir aynı ve birim testleriyle doğrulanmış durumda; ama
bir sağlayıcının canlı ucunun bunları kabul ettiği bu pakette henüz
ölçülmedi.

## Kurulum

```bash
go get github.com/Voxyfy/anadolupay-go
```

Go 1.23 veya üstü gerekir. Paket
[pkg.go.dev'de yayında](https://pkg.go.dev/github.com/Voxyfy/anadolupay-go)
ve dış bağımlılığı yoktur — `go.sum` dosyanıza bu paket dışında hiçbir
satır eklemez.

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

### Tosla

```go
gateway, err := tosla.New(tosla.Config{
	ClientID:         os.Getenv("TOSLA_CLIENT_ID"),
	APIUser:          os.Getenv("TOSLA_API_USER"),
	SecretKey:        os.Getenv("TOSLA_SECRET_KEY"),
	PaymentAPIURL:    "https://prepentegrasyon.tosla.com/api/Payment",
	Gateway3DURL:     "https://prepentegrasyon.tosla.com/api/Payment/ProcessCardForm",
	Gateway3DHostURL: "https://prepentegrasyon.tosla.com/api/Payment/threeDSecure",
})
```

Tosla'nın 3D akışı iki adımlıdır ve bu onu diğerlerinden ayırır: önce
sunucudan sunucuya bir ödeme oturumu açılır, sonra kart bilgileri o
oturum kimliğiyle POST edilir. Yani `CreatePayment` ağa çıkar ve
ardından yine bir form döner.

Zaman damgası UTC+3'ten üretilir. Tosla damganın GMT+3 diliminde ve en
fazla bir saat farkla olmasını şart koşuyor; sunucu UTC'de çalışıyorsa
yerel saatten üretilen damga her isteği doğrulama hatasıyla reddettirir
ve hata mesajı nedenini söylemez.

### Moka

```go
gateway, err := moka.New(moka.Config{
	DealerCode: os.Getenv("MOKA_DEALER_CODE"),
	Username:   os.Getenv("MOKA_USERNAME"),
	Password:   os.Getenv("MOKA_PASSWORD"),
	BaseURL:    "https://service.refmoka.com",
})
```

Moka'nın kendine özgü bir yeri var: ödemenin başarılı olup olmadığı ayrı
bir alanda değil, ödeme başlatılırken dönen `CodeForHash` değerinden
üretilen hash'te saklıdır. Bu değer saklanmalı ve doğrulama sırasında
geri verilmelidir:

```go
response, err := gateway.CreatePayment(ctx, data)
codeForHash := anadolupay.MapString(response.Raw, "code_for_hash")
// codeForHash'i siparişle birlikte saklayın

verification, err := gateway.Verify(ctx, anadolupay.VerifyPaymentData{
	Payload: callbackBody,
	Order:   map[string]any{"code_for_hash": codeForHash},
})
```

`Refund` bir iade **talebi** oluşturur, iadeyi anında gerçekleştirmez.
Aynı gün içinde parayı geri vermek için `Cancel` kullanılmalı.

### Tami

```go
gateway, err := tami.New(tami.Config{
	MerchantNumber: os.Getenv("TAMI_MERCHANT_NUMBER"),
	TerminalNumber: os.Getenv("TAMI_TERMINAL_NUMBER"),
	SecretKey:      os.Getenv("TAMI_SECRET_KEY"),
	JWKKeyID:       os.Getenv("TAMI_JWK_KID"),
	JWKKey:         os.Getenv("TAMI_JWK_K"),
	BaseURL:        "https://api.tami.com.tr",
})
```

Kimlik doğrulama iki katmanlıdır: `PG-Auth-Token` başlığı ve gövdedeki
`securityHash` (HS512 ile imzalanmış bir JWT).

Bu sürücünün paket içindeki en belirsiz noktası: `securityHash`'in JWT
olduğu yorumu dokümandaki kod örneğine dayanıyor ama başka sayfalardaki
örnek değerler nokta içermiyor — doküman kendi içinde çelişkili. Dönüş
imzasının formülü de Tami tarafından hiç belgelenmemiş, bağımsız bir
kaynaktan çıkarıldı. Ayrıntı için paket dokümantasyonuna bakın.

### Paycell

```go
gateway, err := paycell.New(paycell.Config{
	ApplicationName:     os.Getenv("PAYCELL_APP_NAME"),
	ApplicationPassword: os.Getenv("PAYCELL_APP_PASSWORD"),
	SecretKey:           os.Getenv("PAYCELL_SECRET_KEY"),
	MerchantCode:        os.Getenv("PAYCELL_MERCHANT_CODE"),
	TokenAPIURL:         "https://omccstb.turkcell.com.tr/paymentmanagement/rest/getCardTokenSecure",
	PaymentAPIURL:       "https://tpay-test.turkcell.com.tr/tpay/provision/services/restful/getCardToken",
	Gateway3DURL:        "https://omccstb.turkcell.com.tr/paymentmanagement/rest/threeDSecure",
	MSISDN:              os.Getenv("PAYCELL_MSISDN"),
})
```

Kart verisi ödeme ucuna hiç gitmez: önce ayrı bir uçta bir token'a
çevrilir, ödeme o token ile yapılır. Bu yüzden iki taban adres vardır.

İmza iki aşamalıdır ve **her iki aşamada da girdi büyük harfe
çevrilir** — bu adım atlanırsa imza hiçbir zaman tutmaz, Paycell'in en
sık düşülen tuzağı budur.

### NestPay ailesi (Asseco / Payten)

```go
gateway, err := asseco.New(asseco.Config{
	Bank:          "isbank",
	ClientID:      os.Getenv("ISBANK_CLIENT_ID"),
	Username:      os.Getenv("ISBANK_USERNAME"),
	Password:      os.Getenv("ISBANK_PASSWORD"),
	SecretKey:     os.Getenv("ISBANK_SECRET_KEY"),
	PaymentAPIURL: "https://entegrasyon.asseco-see.com.tr/fim/api",
	Gateway3DURL:  "https://entegrasyon.asseco-see.com.tr/fim/est3Dgate",
	TestMode:      true,
})
```

Türkiye'de en yaygın sanal POS altyapısı. `Bank` alanı yalnızca
günlüklerde ve hata bağlamlarında görünür; protokol bankadan bankaya
değişmiyor.

Gövde **ISO-8859-9** ile kodlanır ve gerçek baytlarla gönderilir. Bu
ayrıntı önemli: gövde dizgi olarak taşınıp ağ katmanında yeniden
kodlanırsa tek baytlık "Ş" iki bayta dönüşür, tutar ve ad alanları
imzaya girdiği için işlem reddedilir.

`TestMode` isteklere `T` modunu yazar — işlem bankaya ulaşır ama
finansal kayda geçmez.

Durum sorgusunda bir tuzak var: NestPay durumu `Extra.ORDERSTATUS`
alanında bildirir ve bu alan kurulumdan kuruluma iki farklı biçimde
gelir. Birleşik biçimde (`ORD_ID:… TRANS_STAT:…`) tutarlar **kuruş**
cinsindendir, düz gelen `ORIG_TRANS_AMT` ise ondalıktır. Sürücü ikisini
biçime bakarak ayırıyor.

### Garanti BBVA

```go
gateway, err := garanti.New(garanti.Config{
	MerchantID:    os.Getenv("GARANTI_MERCHANT_ID"),
	TerminalID:    os.Getenv("GARANTI_TERMINAL_ID"),
	Username:      os.Getenv("GARANTI_USERNAME"),
	Password:      os.Getenv("GARANTI_PASSWORD"),
	SecretKey:     os.Getenv("GARANTI_SECRET_KEY"),
	PaymentAPIURL: "https://sanalposprovtest.garantibbva.com.tr/VPServlet",
	Gateway3DURL:  "https://sanalposprovtest.garantibbva.com.tr/servlet/gt3dengine",
	TestMode:      true,
})
```

Tutarlar **kuruş cinsinden tam sayı** gider: 1,99 TL için `199`.

Üç ayrı imza var ve üçü de onaltılık BÜYÜK harfli özet üretiyor.
Hepsinin ortak bileşeni `securityData`: `sha1(şifre + terminal
numarasının dokuz haneye sıfır dolgulusu)`.

**Kolay atlanan ayrıntı:** iptal ve iade isteklerinde normal şifre
yerine iade şifresi kullanılır. `RefundPassword` verilmezse `Password`
kullanılıyor — bankanın ayrı bir iade şifresi tanımladığı kurulumlarda
bu alan doldurulmalı, yoksa satış çalışırken yalnızca iade ve iptal imza
hatası verir ve sorun üretime kadar görünmez.

İade, iptal ve provizyon kapama orijinal işlemin banka referansıyla
eşlenir; bu değer zorunludur:

```go
gateway.Refund(ctx, anadolupay.RefundPaymentData{
	PaymentID: "ODM-TEST1",
	Amount:    &amount,
	Metadata:  map[string]any{"ref_ret_num": "..."},
})
```

#### Bayi (SubMerchantID)

Bayi terminallerinde Garanti her finansal istekte bayi kodunu zorunlu
tutar; alan gitmezse işlem `0809` ile reddedilir.

```go
garanti.Config{
	SubMerchantID:        "BAYI001",
	SubMerchantPlacement: garanti.SubMerchantInTerminal, // varsayılan
}
```

Varsayılan yerleşim `Terminal` düğümünün içidir — Garanti'nin bayi (B2B)
dokümanı yerini böyle tanımlıyor. Kök yerleşim için
`garanti.SubMerchantAtRoot` kullanılır. Tanınmayan bir yerleşim adı
geçit kurulurken reddedilir: serbest metin bir yol kabul etmek, yazım
hatası olan bir değerin sessizce yanlış düğüm yaratmasına ve işlemin
nedeni görünmeyen bir `0809` ile reddedilmesine yol açardı.

Bayi tanımı **kart bazlıdır**: her bayinin kullanacağı kart numaraları
banka panelinde tanımlanır ve gönderilen kart o bayi altında kayıtlı
değilse işlem reddedilir.

Bayi kodu imza hesaplandıktan sonra ekleniyor ve bu güvenli — istek
imzası sabit beş alan üzerinden hesaplanıyor, bayi kodu o listede yok.

### Yapı Kredi PosNet

```go
gateway, err := posnet.New(posnet.Config{
	MerchantID:    os.Getenv("YAPIKREDI_MERCHANT_ID"),
	TerminalID:    os.Getenv("YAPIKREDI_TERMINAL_ID"),
	SecretKey:     os.Getenv("YAPIKREDI_SECRET_KEY"),
	PosNetID:      os.Getenv("YAPIKREDI_POSNET_ID"),
	PaymentAPIURL: "https://setmpos.ykb.com/PosnetWebService/XML",
	Gateway3DURL:  "https://setmpos.ykb.com/3DSWebService/YKBPaymentService",
})
```

PosNet'in 3D akışı paketteki en uzun olanı — **üç sunucu isteği**
içeriyor: önce bankadan `data1`/`data2`/`sign` paketleri alınır, müşteri
onlarla doğrulama yapar, dönüşte paketler bankaya geri gönderilip
çözülür ve ardından ayrı bir provizyon isteği atılır. Yani
`CreatePayment` ağa çıkar ve ardından yine bir form döner.

İki ayrıntı kolay atlanıyor:

**Para birimi kısaltmayla gider** (`TL`, `US`, `EU`). Sayısal ISO kodu
(`949`) gönderildiğinde banka `E190 CurrencyCode hatalı` döndürüyor — bu
yüzden paketin paylaşılan para birimi tablosu burada kullanılmıyor.

**Dönüşte `mac` alanı gelmiyor.** Doküman bu değerin üye işyeri
tarafından hesaplanmasını istiyor; boş gönderildiğinde banka `E216 Mac
Doğrulama hatalı` döndürüyor. Sürücü değeri sipariş bağlamından
hesaplıyor, o yüzden `Verify` çağrılırken bağlam verilmeli:

```go
gateway.Verify(ctx, anadolupay.VerifyPaymentData{
	Payload: callbackBody,
	Order:   map[string]any{"id": "...", "amount": "175", "currency": "TRY"},
})
```

Sipariş numarası sabit uzunluğa sıfırla doldurulur (ödemede 20, iade ve
sorguda 24 hane; 3D siparişler `TDSC` ön eki taşır). Uzun numara sessizce
kesilmez, hata verir — kesilen bir numara başka bir siparişle çakışabilir
ve iade yanlış ödemeye gider.

### PayFlex

```go
gateway, err := payflex.New(payflex.Config{
	Bank:          "vakifbank",
	MerchantID:    os.Getenv("VAKIFBANK_MERCHANT_ID"),
	Password:      os.Getenv("VAKIFBANK_PASSWORD"),
	TerminalNo:    os.Getenv("VAKIFBANK_TERMINAL_NO"),
	PaymentAPIURL: "https://onlineodemetest.vakifbank.com.tr:4443/VposService/v3/Vposreq.aspx",
	EnrollmentURL: "https://3dsecuretest.vakifbank.com.tr:4443/MPIAPI/MPI_Enrollment.aspx",
	QueryAPIURL:   "https://onlineodemetest.vakifbank.com.tr:4443/UIService/Search.aspx",
})
```

PayFlex akışı iki noktada ayrılıyor. Birincisi: **3D formu PayFlex'e
değil, kartı çıkaran bankanın ACS adresine POST edilir.** Kart bilgisi
önce MPI'ya gönderilir, banka kartın 3D programına dâhil olup olmadığını
ve ACS adresini döner.

İkincisi: **provizyon isteğinde kart zorunlu değil** — banka işlemi
`MpiTransactionId` üzerinden buluyor. Kart yine de gönderilebilir ama
bazı kurulumlar bunu `1127` ile reddediyor, o yüzden yalnızca verildiyse
iletiliyor.

Bir taşıma ayrıntısı: MPI kayıt isteği **düz form alanları** bekliyor,
diğer uçlar gibi `prmstr` içinde XML değil. XML gönderildiğinde banka
alanları hiç okumuyor ve yanıltıcı bir `2030 Invalid expire date`
döndürüyor.

Durum sorgusunda tek bir durum alanı yok: durum `IsCanceled`,
`IsRefunded`, `IsCaptured` bayraklarının birleşiminden türetiliyor.
Kısmî iade edilmiş bir işlem hâlâ tahsil edilmiş sayılıyor; yalnızca
tamamı iade edildiğinde iade oluyor.

### PayFor

```go
gateway, err := payfor.New(payfor.Config{
	Bank:          "qnbfinansbank",
	MerchantID:    os.Getenv("QNB_MERCHANT_ID"),
	Username:      os.Getenv("QNB_USERNAME"),
	Password:      os.Getenv("QNB_PASSWORD"),
	SecretKey:     os.Getenv("QNB_SECRET_KEY"),
	PaymentAPIURL: "https://vpostest.qnbfinansbank.com/Gateway/XMLGate.aspx",
	Gateway3DURL:  "https://vpostest.qnbfinansbank.com/Gateway/3DHost.aspx",
})
```

İki imza var ve **alan sıraları farklı**: 3D form imzası `MbrId`'yle
başlıyor, dönüş imzası `MerchantId + gizli anahtar` ile. İkisini
karıştırmak yalnızca dönüş doğrulamasını bozar — ödeme başlatma sorunsuz
çalışmaya devam eder, yani hata geç fark edilir.

Provizyon, 3D dönüşünde gelen `RequestGuid` ile tamamlanıyor; kart ve
tutar yeniden gönderilmiyor.

### InterPos

```go
gateway, err := interpos.New(interpos.Config{
	ShopCode:      os.Getenv("DENIZBANK_SHOP_CODE"),
	Username:      os.Getenv("DENIZBANK_USERNAME"),
	Password:      os.Getenv("DENIZBANK_PASSWORD"),
	SecretKey:     os.Getenv("DENIZBANK_SECRET_KEY"),
	PaymentAPIURL: "https://test.inter-vpos.com.tr/mpi/Default.aspx",
	Gateway3DURL:  "https://test.inter-vpos.com.tr/mpi/Default.aspx",
})
```

Paketteki tek sürücü ki **XML hiç kullanmıyor** — hem 3D formu hem
sunucu istekleri düz form alanlarından oluşuyor. Yanıt biçimi de sabit
değil: aynı uç duruma göre XML ya da JSON döndürebiliyor, sürücü biçimi
gövdenin ilk karakterinden anlıyor.

Dönüş imzası, bankanın `HASHPARAMS` alanında bildirdiği alanlardan
hesaplanıyor.

### Kuveyt Türk ve Vakıf Katılım (BOA)

```go
gateway, err := kuveytpos.New(kuveytpos.Config{
	MerchantID:    os.Getenv("KUVEYTTURK_MERCHANT_ID"),
	CustomerID:    os.Getenv("KUVEYTTURK_CUSTOMER_ID"),
	Username:      os.Getenv("KUVEYTTURK_USERNAME"),
	Password:      os.Getenv("KUVEYTTURK_PASSWORD"),
	PaymentAPIURL: "https://boatest.kuveytturk.com.tr/boa.virtualpos.services/Home",
	QueryAPIURL:   "https://boatest.kuveytturk.com.tr/BOA.Integration.WCFService/BOA.Integration.VirtualPos/VirtualPosService.svc/Basic",
})
```

İkisi de aynı iki aşamalı imzayı kullanıyor — **şifre önce tek başına
özetlenir, sonucu ikinci özete girer.** Bu adım atlandığında her istek
imza hatası verir.

3D adımında ikisi de form alanları değil **hazır bir HTML sayfası**
döndürüyor; yanıtın `HTMLContent` alanı doğrudan tarayıcıya yazılabilir.

Kuveyt Türk'ün dönüşü ayrıca sarmalı: `AuthenticationResponse` alanı URL
kodlanmış bir XML belgesidir (form gövdesi zaten kodluyken içeriği bir
kez daha kodlanmış), çözülüp provizyon isteği yapılır.

İki uyarı:

**Kodlama.** Gövde ISO-8859-1 ile kodlanıyor ve bu kodlama Türkçe
`ı`, `İ`, `ş`, `Ş`, `ğ`, `Ğ` harflerini taşımıyor — kart sahibi adı ve
adres alanlarında soru işaretine dönüşüyorlar. Kodlama PHP ve Node
sürümlerinden birebir taşındı; Türkçe bir banka için şüpheli duruyor ve
gerçek terminale karşı ölçülmedi.

**Kuveyt Türk sorgu servisi.** Durum sorgusu, iade ve iptal ayrı bir BOA
servisine gidiyor. O servis bir WCF `basicHttpBinding` uç noktası olarak
ölçüldü ve JSON gövdeyi `415 Unsupported Media Type` ile reddettiği
doğrulandı; doğru SOAP zarfı bankanın entegrasyon dokümanından alınmalı.
Ödeme ve provizyon akışı bundan etkilenmiyor.

### Akbank POS

```go
gateway, err := akbankpos.New(akbankpos.Config{
	MerchantSafeID: os.Getenv("AKBANK_MERCHANT_SAFE_ID"),
	TerminalSafeID: os.Getenv("AKBANK_TERMINAL_SAFE_ID"),
	SecretKey:      os.Getenv("AKBANK_SECRET_KEY"),
	PaymentAPIURL:  "https://apipre.akbank.com/api/v1/payment/virtualpos",
	Gateway3DURL:   "https://virtualpospaymentgatewaypre.akbank.com/payhosting",
})
```

Akbank'ın NestPay'in yerini alan JSON API'si. Akbank'ın eski kurulumu
`gateway/asseco` içinde yaşamaya devam ediyor; ikisi aynı bankanın iki
farklı altyapısıdır.

İki ayrı imza var. API istekleri gövdenin **tamamı** üzerinden
hesaplanan `auth-hash` başlığıyla imzalanıyor; 3D formu ise 22 alanı
sabit bir sırada ayraçsız birleştiren ayrı bir imza kullanıyor.
Kullanılmayan alanlar boş dizgi olarak imzaya girer, atlanmaz.

**Tekil durum sorgusu yok.** Akbank yalnızca hareket dökümü sunuyor, bu
yüzden sürücü `StatusQuerier` uygulamıyor ve siparişin son durumu
`OrderHistory` ile okunuyor. Aynı sebeple tutarsız iade de dökümden
hesaplanan kalan tutarla yapılıyor.

İade ve iptal banka referansıyla değil **sipariş numarasıyla** eşleniyor;
yanlış değer `VPS-1007 Orjinal İşlem bulunamadı` veriyor. Referans
`metadata["order_id"]` ile bildirilebilir.

### Albaraka PosNet V1

```go
gateway, err := posnetv1.New(posnetv1.Config{
	MerchantID:    os.Getenv("ALBARAKA_MERCHANT_ID"),
	TerminalID:    os.Getenv("ALBARAKA_TERMINAL_ID"),
	PosNetID:      os.Getenv("ALBARAKA_POSNET_ID"),
	SecretKey:     os.Getenv("ALBARAKA_SECRET_KEY"),
	PaymentAPIURL: "https://boatest.albarakaturk.com.tr/CalculatorEndPoints/Payment/api/v1",
	Gateway3DURL:  "https://boatest.albarakaturk.com.tr/CalculatorEndPoints/Payment/3DSecure",
})
```

PosNet'in JSON tabanlı sürümü. Yapı Kredi'nin XML tabanlı PosNet'inden
(`gateway/posnet`) farklı olarak paket (data1/data2/sign) mekanizması
yok.

MAC'e giren alan adları isteğin `MACParams` alanında bildiriliyor ve bu
adların bir kısmı iç bloklarda duruyor (`Cvc2`, `CavvData`); sürücü adı
nerede geçiyorsa oradan okuyor.

**Sipariş numarası sabit uzunlukta.** Ödemede 20, iade/iptal/durum
sorgusunda 24 karakter; kısa numaralar soldan sıfırla dolduruluyor. 3D
Secure ile alınan siparişler sorgulanırken numara `TDS_` önekiyle
gidiyor — önek olmadan banka siparişi tanımıyor. Ödeme modeli
`metadata["payment_model"]` (iade/iptal) ya da `options["payment_model"]`
(durum) ile bildirilir; verilmezse 3D Secure varsayılır.

### Paratika

```go
gateway, err := paratika.New(paratika.Config{
	MerchantID:       os.Getenv("PARATIKA_MERCHANT_ID"),
	Username:         os.Getenv("PARATIKA_USERNAME"),
	Password:         os.Getenv("PARATIKA_PASSWORD"),
	SecretKey:        os.Getenv("PARATIKA_SECRET_KEY"),
	PaymentAPIURL:    "https://vpos.paratika.com.tr/paratika/api/v2",
	Gateway3DURL:     "https://vpos.paratika.com.tr/paratika/api/v2/post/sale3d",
	Gateway3DAuthURL: "https://vpos.paratika.com.tr/paratika/api/v2/post/auth3d",
	Gateway3DHostURL: "https://vpos.paratika.com.tr/paratika/api/v2/post/threedhost",
})
```

Paratika (Payten) **istek imzası kullanmıyor**; kimlik her isteğe eklenen
üç alanla (`MERCHANT`, `MERCHANTUSER`, `MERCHANTPASSWORD`) doğrulanıyor.
İmza yalnızca 3D dönüşünde var.

Akış her modelde bir **oturum anahtarıyla** başlıyor. 3D Pay tek adımda
satışı da tamamlıyor; klasik 3D yalnızca kimlik doğruluyor ve satış
dönüşte aynı oturum üzerinden yapılıyor. Bu yüzden iki ayrı yönlendirme
adresi gerekiyor.

**Dönüş imzasında bir tuzak var.** İki imza alanı geliyor: `SD_SHA512`
dokümanda "Deprecated / Legacy - Do not use!" olarak işaretli ama örnek
yanıtlarda önce göründüğü için yaygın biçimde yanlışlıkla kullanılıyor.
Bu sürücü güncel olanı, `sdSha512`'yi doğruluyor.

Durum sorgusu siparişe ait **tüm** işlemleri (satış, iade, iptal)
birlikte yorumluyor: iade edilmiş bir satışın kendi kaydı hâlâ `AP`
görünüyor, tek kayda bakmak yanıltıcı.

### Craftgate

```go
gateway, err := craftgate.New(craftgate.Config{
	APIKey:          os.Getenv("CRAFTGATE_API_KEY"),
	SecretKey:       os.Getenv("CRAFTGATE_SECRET_KEY"),
	CallbackKey:     os.Getenv("CRAFTGATE_CALLBACK_KEY"),
	MerchantHookKey: os.Getenv("CRAFTGATE_HOOK_KEY"),
	BaseURL:         "https://sandbox-api.craftgate.io",
})
```

Craftgate bir bankanın sanal POS'u değil, birden çok POS'u tek API
arkasında toplayan bir orkestrasyon platformu. Akış iki noktada
ayrılıyor: müşteri bir banka geçidine form POST edilmiyor (`3ds-init`
hazır bir HTML sayfası döndürüyor, `HTMLContent` alanında gelir) ve
tutarlar kuruş değil **ondalık sayı** olarak gönderiliyor.

Üç ayrı imza var ve üçünün de anahtarı farklı: API imzası (`x-signature`,
gövdenin gönderilen baytları üzerinden), 3D dönüş imzası (panelden alınan
3D Secure Callback Key, `###` ayracıyla) ve webhook imzası (Merchant Hook
Key; `VerifyWebhookSignature` ile doğrulanır).

**3ds-complete yalnızca gerektiğinde çağrılır.** Craftgate bazı
kurulumlarda provizyonu kendisi kapatıyor; sürücü ikinci isteği yalnızca
dönüşteki `completeStatus` değeri `WAITING` olduğunda gönderiyor, aksi
hâlde çift çekim olurdu.

**Kısmi iade işlem bazında.** `/refunds` ödemenin tamamını iade ediyor;
kısmi iade için `metadata["payment_transaction_id"]` zorunlu. Craftgate
bir ödemeyi birden çok satıcı işlemine bölebildiği için hangi işlemin
iade edileceğini paket kendi başına seçemiyor.

Gün içi iptal ayrı bir uç değil — platform mutabakata girmemiş işlemi
kendisi iptal olarak geçiyor. Bu yüzden sürücü `Canceller` uygulamıyor.

### Stripe

```go
gateway, err := stripe.New(stripe.Config{
	SecretKey:     os.Getenv("STRIPE_SECRET_KEY"),
	WebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
	APIVersion:    os.Getenv("STRIPE_API_VERSION"),
})
```

Stripe sürücüsü sıfır harici bağımlılıkla doğrudan Stripe REST API'si
üzerinden çalışır. Yalnızca barındırılan ödeme sayfası (`Model3DHost`)
desteklenir. Ön provizyonda (`capture_method=manual`) tamamlanmış oturum
`unpaid` dönse de `Verify()` bağlı `PaymentIntent` kaydının
`requires_capture` olduğunu sunucudan teyit eder. Gerçek Stripe test
hesabıyla henüz denenmemiştir.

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

## Sık sorulan sorular

**Hangi bankaları ve ödeme kuruluşlarını destekliyor?**
25'ten fazla banka ve kuruluş, 19 sürücü altında. Tam eşleme için
[Hangi banka hangi sürücüde](#hangi-banka-hangi-sürücüde) tablosuna
bakın. Bir sanal POS altyapısını birden çok banka paylaştığı için sürücü
sayısı banka sayısından azdır — örneğin `gateway/asseco` tek başına
NestPay kullanan dokuz bankayı kapsar.

**Gerçek ödeme almak için hazır mı?**
Protokol seviyesinde evet, ölçülmüş olarak hayır. İmza şemaları, alan
eşlemeleri ve akışlar PHP ve Node sürümleriyle birebir aynı ve birim
testleriyle doğrulanmış durumda; ama bu paketteki testler taklit
sunucuya karşı çalışıyor, bir sağlayıcının canlı ucuna karşı değil.
Üretime almadan önce ilgili bankanın test ortamında kendiniz
doğrulayın.

**Bir framework gerekiyor mu?**
Hayır. Kütüphane düz `net/http` ile çalışır; Gin, Echo, Fiber veya Chi
ile kullanmak için ek bir adaptör yoktur çünkü gerekmiyor —
`CreatePayment` bir yanıt döndürür, onu hangi yönlendiriciyle
yazacağınız size kalır.

**PHP ve Node sürümlerinden farkı ne?**
Protokol bilgisi aynı, üç yerde bilinçli olarak ayrılıyor: yetenek
tespiti `instanceof` yerine yapısal arayüzlerle yapılıyor (bkz.
[Yetenekler](#yetenekler)), tutar ve para birimi tek bir değer tipinde
birleşti (bkz. [Tutarlar](#tutarlar)) ve tüm geçit metotları
`context.Context` alıyor.

**3D Secure akışı nasıl işliyor?**
Türk sanal POS'larında 3D adımı bir GET yönlendirmesi değil, bankanın
geçidine yapılan HTML form POST'udur. Yanıtın `RequiresForm()` metodu
bunu bildirir, `HTMLForm("")` kendini gönderen formu üretir. Bazı
sağlayıcılar (Kuveyt Türk, Craftgate, iyzico) form alanları yerine hazır
bir HTML sayfası döndürür; o durumda sayfa `HTMLContent` alanında gelir
ve aynı metot onu döndürür. Bkz.
[3D Secure formu](#3d-secure-formu).

**Tutarları neden kuruş olarak veriyorum?**
Çünkü bankaların tutar biçimleri birbirine benzemiyor: kimi kuruş
(`19990`), kimi ondalık (`199.90`), kimi tam sayı (`199`) istiyor.
`Money` tutarı tam sayı olarak taşır ve biçime çevirmeyi sürücüye
bırakır — float aritmetiği ödeme yolunda hiç yapılmaz. Bkz.
[Tutarlar](#tutarlar).

**Sürücüler eşzamanlı kullanılabilir mi?**
Evet. `Client` ve tüm geçitler eşzamanlı kullanıma uygundur; testler
`-race` altında çalışır. Bir geçidi uygulama ömrü boyunca bir kez kurup
paylaşmak beklenen kullanımdır.

**Listede olmayan bir bankanın sanal POS'unu eklemek istiyorum.**
Muhtemelen zaten var: Türkiye'deki sanal POS'ların büyük kısmı yukarıdaki
altyapılardan birini kullanıyor ve mevcut bir sürücü farklı kimlik
bilgileriyle çalışıyor. Gerçekten yeni bir protokolse
[Sürücü yazmak](#sürücü-yazmak) bölümü başlangıç noktası.

## Yol haritası

1. **Her sürücüyü ilgili sağlayıcının gerçek test ortamına karşı
   doğrulamak.** Şu anki tek gerçek eksik bu. Kimlik durumu:
   iyzico, Tosla, Moka ve Tami'de var; Paycell'de dokümanda açık ama
   denenmemiş; PayTR'de hiç yok.
2. ISO-8859-1 kullanan iki BOA sürücüsünde (Kuveyt Türk, Vakıf Katılım)
   kodlamanın gerçekten ISO-8859-9 olması gerekip gerekmediğini gerçek
   terminale karşı ölçmek.
3. Kuveyt Türk sorgu servisinin SOAP zarfını bankanın dokümanından
   tamamlamak.
4. PayTR'de istekle yanıt arasındaki tutar biçimi asimetrisini bir
   sandbox ödemesiyle kesinleştirmek.

## Geliştirme

```bash
go build ./...
go vet ./...
go test -race ./...
go test -coverpkg=./... ./...
```

## İlgili projeler

Aynı ödeme mimarisi üç dilde:

- **[Voxyfy/anadolupay](https://github.com/Voxyfy/anadolupay)** — PHP /
  Laravel sürümü. Protokol bilgisinin ilk çıkarıldığı ve gerçek banka
  test ortamlarına karşı doğrulandığı yer; bankaların tam listesi ve
  doğrulama durumu için oradaki README.
- **[@voxyfy/anadolupay](https://github.com/Voxyfy/anadolupay-node)** —
  Node.js / TypeScript sürümü ([npm'de](https://www.npmjs.com/package/@voxyfy/anadolupay));
  bu paketin doğrudan esin kaynağı.
- **[Voxyfy/anadolupay-data](https://github.com/Voxyfy/anadolupay-data)**
  — üç paketin de paylaştığı para birimi tablosu ve sağlayıcı durum
  sözlükleri.

Kargo tarafındaki kardeş proje:
**[Voxyfy/anadoluship](https://github.com/Voxyfy/anadoluship)** — MNG,
UPS, Yurtiçi, Aras, PTT ve Sürat için tek arayüzlü kargo SDK'sı.

## Katkı

Sorun bildirimi ve düzeltme memnuniyetle karşılanır. En değerli katkı
şu: bir sürücüyü gerçek bir banka test ortamına karşı çalıştırıp
sonucu bildirmek. Kod göndermeden önce `go vet ./...` ve
`go test -race ./...` temiz olmalı; testler taklit sunucuyla yazılır,
imza beklentileri sabit dizgi olarak değil sunucu tarafında yeniden
hesaplanarak doğrulanır.

## Lisans

MIT. Bkz. [LICENSE](LICENSE).
