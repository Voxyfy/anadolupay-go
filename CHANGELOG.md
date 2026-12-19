# Changelog

`github.com/Voxyfy/anadolupay-go` üzerindeki tüm kayda değer
değişiklikler bu dosyada tutulur.

## v1.1.0 - 2026-12-19

### Yeni sürücü — Stripe

- `gateway/stripe` paketi eklendi: Stripe Checkout Sessions (`3d_host`),
  sunucu taraflı oturum doğrulaması, tam ve kısmi iade, yakalanmamış
  ödeme iptali, ön provizyon ve kapama, durum sorgusu, sıfır/üç ondalıklı
  para birimi dönüşümü ve ham gövde üzerinden `Stripe-Signature` webhook
  doğrulaması. Sıfır harici bağımlılıkla çalışır.

### Güvenlik sıkılaştırmaları

- `Verify` girişlerinde harf duyarsız yinelenen anahtarlar reddedilir;
  `internal/driver.Pick` çakışan harf düzenlerinde rastgele seçim yapmaz.
- Alan listesiyle imza doğrulayan sürücülerde (Garanti, InterPos, Akbank
  POS, Tosla, PosNet v1) zorunlu alan kümesi ve yasaklı alan kontrolü
  eklendi; Garanti'de `oid` ve `orderid` birlikte geliyorsa eşitlik
  aranır.
- Ödeme modeli tespiti sıkılaştırıldı: `VerifyPaymentData.Order` içindeki
  `payment_model` / `model` alanı önceliklidir; callback'teki model alanı
  yalnızca imzalı listede yer alıyorsa dikkate alınır, aksi hâlde klasik
  3D (provizyon) yolu seçilir. PayFor ve Paratika'da model yalnızca
  sipariş bağlamından okunur.
- Provizyon yollarında sipariş bağlamında `amount`, `currency` veya
  `installment` verilmişse değerler bağlamdan alınır ve callback değeriyle
  uyuşmazlık reddedilir.
- PosNet form alanı XML logları kodlanmamış hâliyle `ScrubBody` üzerinden
  geçirilir; temizleyiciye eksik hassas alan adları, JSON sayısal değer
  maskelemesi ve boşluklu/tireli kart numarası maskelemesi eklendi.
- Tutar verilmeden yapılan iadelerde (Garanti, PosNet, PayTR) varsayılan
  tutar gönderilmek yerine açık hata verilir; Garanti'de 1 kuruş varsayımı
  yalnızca iptal dalında kalır.
- `bankxml.Decode` DTD/ENTITY bildirimlerini reddeder ve hata bağlamındaki
  gövdeyi `ScrubBody` ile maskeler.

## v1.0.1 - 2026-08-23

Yalnızca doküman ve depo düzeni. Go kodunda değişiklik yok; bu sürümü
atlamak davranışsal bir fark yaratmaz.

- README yeniden düzenlendi: banka ve altyapı adlarını taşıyan bir
  "hangi banka hangi sürücüde" tablosu, sık sorulan sorular, yol
  haritası, geliştirme ve katkı bölümleri eklendi. Hangi sürücünün hangi
  bankaları kapsadığı düz yazı yerine tabloda duruyor.
- `LICENSE.md` dosyası `LICENSE` olarak yeniden adlandırıldı; lisans
  tespiti uzantısız ada bakan araçlarda çalışmıyordu.
- Depo başlığı için `.github/banner.png` eklendi.

## v1.0.0 - 2026-08-23

İlk sürüm: çekirdek ve on dokuz sürücü.

### Kapsam

Paket, PHP ve Node sürümlerini Go'ya taşıyor. Node sürümündeki tüm
sürücüler karşılığını buldu; eksik sürücü yok.

**Sürücüler yalnızca taklit sunucuya karşı ölçüldü, gerçek sağlayıcıya
karşı değil.** İmza şemaları, alan eşlemeleri ve akışlar PHP ve Node
sürümleriyle birebir aynı ve birim testleriyle doğrulanmış durumda; ama
bir sağlayıcının canlı ucunun bunları kabul ettiği bu pakette henüz
ölçülmedi.

- `Gateway` sözleşmesi (satış, doğrulama, iade) ve sekiz yetenek
  arayüzü: `Canceller`, `StatusQuerier`, `PreAuthorizer`, `BinQuerier`,
  `InstallmentQuerier`, `OrderHistoryQuerier`, `RecurringPayer`,
  `WebhookAcknowledger`.
- Veri yapıları: ödeme/iade/kapama/doğrulama istekleri, ödeme/iade/
  doğrulama/durum/BIN yanıtları, kart, taksit seçeneği, tekrarlayan
  ödeme planı.
- `Money`, `Currency`, sipariş numarası üretimi, durum kodu eşleme.
- Hata sınıflandırması ve hassas veri temizleyici.
- `gateway/fake`: bellekte çalışan sahte geçit.

### Sürücüler

- `gateway/fake` — ağ çağrısı yapmayan sahte geçit.
- `gateway/iyzico` — IYZWSv2 kimlik doğrulaması, dört ayrı yanıt imzası
  şeması, webhook imzası, 3DS başlatma ve provizyon, iade, durum, BIN,
  taksit.
- `gateway/paytr` — form kodlu istekler, beş ayrı imza şeması, 3D form
  akışı ve 3D'siz doğrudan ödeme, iade, durum, BIN, taksit oranları,
  webhook onayı.
- `gateway/tosla` — iki adımlı 3D akışı (oturum açma + form), sha512
  imzası, UTC+3 zaman damgası, 3D Host yönlendirmesi, iade, iptal,
  provizyon kapama, durum, iki ayrı taksit ucu, hareket dökümü.
- `gateway/moka` — kimlik zarfı ve Data zarfının açılması, sonucun
  CodeForHash üzerinden okunması, iade talebi ile iptalin ayrılması,
  durum (PaymentStatus + TrxStatus birleşimi), BIN, hareket dökümü,
  webhook onayı.
- `gateway/tami` — iki katmanlı kimlik doğrulama (PG-Auth-Token + JWT
  securityHash), 3D başlatma ve ayrı complete-3ds provizyonu, iade,
  iptal, provizyon kapama, durum.
- `gateway/paycell` — kart token ucu ile provizyon ucunun ayrılması, iki
  aşamalı büyük-harf imzası, üç adımlı 3D akışı, iade, iptal, provizyon
  kapama, durum.
- `gateway/asseco` — NestPay ailesi (dokuz banka), ver3 imzası,
  ISO-8859-9 kodlu XML, 3D Secure/Pay/Host modelleri, iade, iptal,
  provizyon kapama, birleşik ORDERSTATUS çözümlemesi, hareket dökümü,
  tekrarlayan ödeme.
- `gateway/garanti` — üç ayrı imza şeması, kuruş cinsinden tutarlar,
  3D Secure ve 3D Pay modelleri, iade, iptal, provizyon kapama, durum,
  BIN, hareket dökümü, tekrarlayan ödeme, bayi (SubMerchantID) desteği.
- `gateway/posnet` — Yapı Kredi, üç istekli 3D akışı (paket alma,
  çözümleme, provizyon), xmldata form alanı içinde ISO-8859-9 XML,
  iade, iptal, provizyon kapama, durum.
- `gateway/payflex` — VakıfBank/Ziraat/İş Bankası kurulumları, MPI kayıt
  sorgusu ve ACS yönlendirmesi, gömülü ACS formu çıkarma, prmstr form
  alanı içinde XML, iade, iptal, provizyon kapama, ayrı uçtan durum
  sorgusu, tekrarlayan ödeme.
- `gateway/payfor` — QNB Finansbank/Enpara/Ziraat Katılım, iki ayrı imza
  sırası, RequestGuid ile provizyon, iade, iptal, provizyon kapama,
  durum, hareket dökümü.
- `gateway/interpos` — Denizbank, tamamen form alanlı istekler, biçim
  algılamalı yanıt çözümleme, HASHPARAMS ile dönüş imzası, iade, iptal,
  provizyon kapama, durum.
- `gateway/kuveytpos` — Kuveyt Türk BOA/TDV2.0, iki aşamalı imza, hazır
  HTML dönen 3D adımı, URL kodlanmış dönüş belgesinin çözülmesi, JSON
  zarflı sorgu/iade/iptal.
- `gateway/vakifkatilim` — Vakıf Katılım BOA, adreste taşınan işlem
  tipi, iade, iptal, provizyon kapama, durum, hareket dökümü.
- `gateway/akbankpos` — Akbank'ın NestPay'in yerini alan JSON API'si,
  gövdenin tamamı üzerinden auth-hash başlığı, 22 alanlı sabit sıralı 3D
  form imzası, artı ile ayrılmış dönüş imzası, iade, iptal, provizyon
  kapama, hareket dökümü, tekrarlayan ödeme.
- `gateway/posnetv1` — Albaraka PosNet V1 (JSON), MACParams ile bildirilen
  alanlardan iç içe gövdede MAC üretimi, sabit uzunluklu sipariş
  numarası ve TDS_ öneki, iade, iptal, provizyon kapama, durum.
- `gateway/paratika` — Payten, oturum anahtarıyla başlayan dört ayrı
  model, iki kez URL kodlanan sepet satırları, sdSha512 dönüş imzası,
  iade, iptal, provizyon kapama, tüm işlemleri birlikte yorumlayan durum
  sorgusu, BIN, taksit, hareket dökümü.
- `gateway/craftgate` — hazır 3D sayfası döndüren orkestrasyon
  platformu, üç ayrı imza şeması (API, 3D dönüş, webhook), ondalık
  tutarlar, tam ve işlem bazlı kısmi iade, provizyon kapama, durum,
  BIN, taksit, hareket dökümü.

### ISO-8859-1 ve Türkçe harfler

BOA tabanlı iki sürücü (Kuveyt Türk, Vakıf Katılım) gövdeyi ISO-8859-1
ile kodluyor ve bu kodlama Türkçe ı, İ, ş, Ş, ğ, Ğ harflerini taşımıyor;
kart sahibi adı ve adres alanlarında soru işaretine dönüşüyorlar.

Kodlama PHP ve Node sürümlerinden birebir taşındı. Türkçe bir banka için
bu seçim şüpheli duruyor — doğrusunun ISO-8859-9 olup olmadığı gerçek
terminale karşı ölçülmedi. Mevcut davranış testle sabitlendi ki kodlama
değiştirildiğinde fark görünür olsun.

### Garanti bayi kodu: serbest yol yerine adlandırılmış yerleşim

PHP ve Node sürümleri bayi kodunun yazılacağı düğümü serbest bir nokta
ayrılmış yol olarak alıyor (`sub_merchant_id_path`). Bu yaklaşımın sessiz
bir hata modu var: yazım hatası olan bir yol geçerli sayılıyor, isteğe
yanlış adlı bir düğüm ekleniyor ve banka işlemi `0809` ile reddediyor —
hatanın nedeni de hiçbir yerde görünmüyor.

Go sürümü yerine iki adlandırılmış yerleşim sunuyor
(`SubMerchantInTerminal`, `SubMerchantAtRoot`) ve tanınmayan bir değeri
geçit kurulurken reddediyor. Varsayılan, B2B dokümanının tanımladığı
`Terminal` düğümü.

Banka sürücüleri için üç altyapı parçası eklendi: `internal/charset`
(ISO-8859-9), `internal/bankxml` (XML kodlama/çözme, bayt güvenli
yüzde kodlama) ve taşıma katmanına XML gövde desteği.

### ISO-8859-9 neden elle yazıldı

`golang.org/x/text/encoding/charmap` denendi ve geri alındı: güncel
sürümleri `go.mod`'da Go 1.25 gerektiriyor ve bu kısıtlama bir
kütüphaneden bütün tüketicilerine yayılıyor. Paketin sıfır bağımlılıklı
olması da bilinçli bir karardı.

Karşılığında ödenen bedel küçük çıktı: ISO-8859-9 tek baytlık bir
kodlamadır ve ISO-8859-1'den yalnızca altı konumda ayrılır (Ğ ğ İ ı Ş ş).
Tablonun doğruluğu `x/text`'e karşı 256 baytın tamamında
karşılaştırılarak doğrulandı, sonra bağımlılık kaldırıldı.

### XML'de istek ve yanıt asimetrik ele alınıyor

İstekler tipli struct'lardan kodlanıyor, yanıtlar jenerik bir kayda
çözülüyor. İstek tarafında eleman sırası önemli ve Go'da harita gezinme
sırası rastgele; haritadan XML üretmek her çağrıda farklı sıralı bir
gövde çıkarırdı. Yanıt tarafında ise şekil sabit değil — aynı uç hata
durumunda bambaşka alanlar döndürüyor — ve tipli çözümleme veri
kaybettirirdi.

Ortak HTTP taşıma katmanı `internal/transport`, sürücülerin paylaştığı
küçük yardımcılar (harf duyarsız alan okuma, rastgele değer üretimi,
kart ve adres zorunluluğu) `internal/driver` altında. Orada
toplanmasının nedeni hata sınıflandırmasıdır: "bağlanamadım" ile "yanıt
vermedi" arasındaki ayrım kurtarma davranışını belirler ve bu ayrımı her
sürücüde yeniden yazmak, birinde yanlış yazılması demektir.

Node sürümündeki `AbstractBankGateway` taban sınıfı **portlanmadı**. O
sınıf on kadar banka sürücüsü arasında ortak akışı paylaşmak için var;
altı sağlayıcı sürücüsü yazıldıktan sonra bile aralarında paylaşılabilen
şey akış değil, birkaç küçük yardımcı çıktı — çünkü altısının 3D akışı
birbirinden farklı: PayTR form döner, Tosla önce oturum açar, Moka
yönlendirir, iyzico ve Tami hazır HTML döner, Paycell kartı önce token'a
çevirir. Ortak taban sınıf bu farkları gizlemek yerine her sürücüde
delinirdi.

Paylaşılan kısım bu yüzden tahminle değil gerçek tekrardan çıkarıldı ve
`internal/driver` içinde beş küçük işlevden oluşuyor.

### Sağlayıcıya özgü durum eşlemeleri

PayTR, Moka ve Tami'nin durum eşlemeleri paylaşılan veri katmanına
girmedi ve sürücülerin içinde kaldı. Nedeni bunların saf bir kod
aramasından fazlası olması: PayTR'de iade yalnızca `returned_amount`
alanından anlaşılıyor, Moka'da `TrxStatus` `PaymentStatus`'u eziyor,
Tami'de `paymentStatus` `orderStatus`'u geçersiz kılıyor, Paycell'de
durum hiç kod alanından değil tutarların birleşiminden okunuyor. Yarısı
tabloya, yarısı koda dağılan bir eşleme yanıltıcı olurdu.

### Go'ya özgü kararlar

Port birebir değil; üç yerde dilin sunduğu daha temiz yol seçildi.

**Yetenek tespiti dile devredildi.** PHP tarafında yetenek kontrolü
`instanceof` ile yapılıyordu; TypeScript'te arayüzler derleme sonrası
silindiği için her yetenek için elle tip-koruyucu fonksiyon yazmak
gerekmişti. Go'nun yapısal arayüzleri bu kontrolü doğrudan sağlıyor,
paketin taşıdığı yardımcı kod ortadan kalktı.

**Tutar birliği.** PHP ve Node sürümlerinde tutar `Money | number`
birleşimiydi ve para birimi ayrı bir alanda taşınıyordu. Go'da tutar
her zaman `Money`, para birimi de tutarın kendisinde: `CreatePaymentData`
ve iade/kapama yapılarındaki ayrı `currency` alanı kaldırıldı. `Money`
bir değer tipi olduğu için `nil` tutar diye bir durum da yok.

**Context zorunlu.** Tüm geçit metotları ilk parametre olarak
`context.Context` alır. Bankanın yanıt vermemesi durumunda isteği
süresiz beklemek yerine kesmek ve durum sorgusuyla teyit etmek doğru
davranış; bu yolu çağırana açık bırakmak gerekiyordu.

**Sıfır bağımlılık.** Node sürümü `fast-xml-parser`, `iconv-lite` ve
`zod` kullanıyordu; üçünün karşılığı da standart kütüphanede var. Tek
istisna ISO-8859-9 kodlaması olacak ve o da `x/text` ile gelecek —
sürücüler eklendiğinde.

### Doğrulanmayı bekleyen bir tutarsızlık: PayTR tutar biçimi

PayTR sürücüsünde bir asimetri var ve olduğu gibi taşındı: istekler
`payment_amount` ve `return_amount` alanlarını ondalıklı gönderiyor
(`"199.90"`), ama sorgu yanıtlarındaki `total_amount` ve
`returned_amount` kuruş cinsinden okunuyor (`19990`). Aynı sağlayıcının
aynı birimi iki yerde farklı yorumlanıyor; ikisi birden doğru olamaz.

Bu asimetri PHP ve Node sürümlerinde de birebir var. Tek bir dilde
düzeltmek üç paket arasında sapma üretirdi, o yüzden dokunulmadı.
Doğrusunu belirlemenin tek yolu PayTR sandbox'ına karşı tek bir ödeme
denemek; sandbox erişimi olduğunda ilk kontrol edilecek şey bu olmalı.

### Node sürümünden düzeltilen bir davranış

Hassas veri temizleyici Node sürümünde yalnızca anahtarlı alanlara
uygulanıyordu; bir dizinin doğrudan içinde duran kart numarası
maskelenmeden geçiyordu. Bu sürümde anahtarsız değerler de biçimlerine
göre denetleniyor ve aynı düzeltme Node paketine de taşındı.

PHP sürümü bu boşluğu taşımıyordu: dizi indeksini anahtar olarak dizgiye
çevirip biçim denetimini yine uyguladığı için çıplak kart numarası
zaten maskeleniyordu. Ölçülerek doğrulandı.

### Paylaşılan veri

Para birimi tablosu ve sağlayıcı durum sözlükleri artık `data/`
altındaki JSON dosyalarına dayanıyor; aynı dosyalar PHP ve Node
paketlerinde de birebir aynı içerikle taşınıyor ve kanonik hâlleri
`Voxyfy/anadolupay-data` deposunda tutuluyor. `data_conformance_test.go`
yerel tabloların bu dosyalardan sapmasını engelliyor. Ayrıntı için
`data/README.md`.

Sekiz durum sözlüğü bu sürümle geldi: NestPay, Garanti, BOA, Tosla,
iyzico, Craftgate, Moka, Paratika. `PARAM` ve `AKBANK` bilinçli olarak
taşınmadı; gerekçeleri uygunluk testinde açık listede duruyor.

### Eşzamanlılık

Tüm geçitler eşzamanlı kullanıma uygundur. PHP ve Node sürümlerinde
gerekmeyen bir koruma bu: Go'da aynı nesneye birden fazla goroutine'den
erişilmesi olağandır ve kilitsiz bir harita eşzamanlı yazımda programı
düşürür. Testler `-race` altında çalıştırılıyor.
