// Package anadolupay, Türk bankaları ve ödeme sağlayıcıları için tek bir
// arayüz sunan ödeme kütüphanesidir.
//
// Paket, aynı mimarinin PHP (voxyfy/anadolupay) ve Node.js
// (@voxyfy/anadolupay-node) sürümlerinden taşınmıştır. Protokol bilgisi
// (hangi alan hangi düğüme yazılır, imza hangi dizgiden hesaplanır,
// hangi durum kodu neye karşılık gelir) o iki sürümde çözülmüştür;
// buradaki iş, o bilgiyi Go'nun tip sistemine ve hata sözleşmesine
// oturtmaktır.
//
// # Tasarım
//
// Çekirdek sözleşme [Gateway] arayüzüdür: satış, doğrulama, iade. Bir
// sağlayıcının bunların ötesindeki yetenekleri (iptal, durum sorgusu,
// ön provizyon, taksit, BIN) ayrı arayüzlerle bildirilir ve çağıran
// taraf tip iddiasıyla yoklar:
//
//	if sq, ok := gw.(anadolupay.StatusQuerier); ok {
//		status, err := sq.Status(ctx, "SIPARIS-123", nil)
//	}
//
// Bu, kütüphanenin Go'da PHP ve TypeScript sürümlerinden daha temiz
// durduğu yer: PHP tarafında aynı kontrol `instanceof` ile, TypeScript
// tarafında ise derleme sonrası arayüzler silindiği için elle yazılmış
// tip-koruyucu fonksiyonlarla yapılmak zorundaydı. Go'nun yapısal
// arayüzleri bunu dilin kendisine devrediyor.
//
// # Bağımlılıklar
//
// Yoktur. XML/JSON çözümleme, imza hesabı ve HTTP taşıması standart
// kütüphaneyle yapılır. Para taşıyan bir kütüphanede bağımlılık
// yüzeyini sıfırda tutmak bilinçli bir karardır.
//
// # Tutarlar
//
// Tutarlar [Money] ile taşınır ve her zaman kuruş cinsinden int64'tür.
// Ödeme yolunda kayan nokta aritmetiği yapılmaz: imzaya giren tutar
// dizgisinin bir kuruş kayması işlemin banka tarafından reddedilmesine
// yeter.
package anadolupay
