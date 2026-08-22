# Changelog

`github.com/Voxyfy/anadolupay-go` üzerindeki tüm kayda değer
değişiklikler bu dosyada tutulur.

## v0.1.0 - 2026-08-22

İlk sürüm: çekirdek ve sahte sürücü.

### Kapsam

Paket, PHP ve Node sürümlerinin çekirdeğini Go'ya taşıyor. Gerçek banka
ve sağlayıcı sürücüleri henüz yok; bu sürümün işi mimariyi doğru
kurmak ve onu ağ çağrısı yapmayan bir sürücüyle uçtan uca kanıtlamak.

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

`Client` ve `gateway/fake` eşzamanlı kullanıma uygundur. PHP ve Node
sürümlerinde gerekmeyen bir koruma bu: Go'da aynı nesneye birden fazla
goroutine'den erişilmesi olağandır ve kilitsiz bir harita eşzamanlı
yazımda programı düşürür. Testler `-race` altında çalıştırılıyor.
