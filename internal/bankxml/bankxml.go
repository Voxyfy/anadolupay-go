// Package bankxml, banka sanal POS'larının XML gövdelerini kodlar ve
// çözer.
//
// Paket internal altındadır. Tüketiciye açılmaz, dolayısıyla API
// taahhüdü doğurmaz.
//
// # İstek ve yanıt neden asimetrik ele alınıyor
//
// İstekler tipli struct'lardan kodlanır, yanıtlar ise jenerik bir kayda
// çözülür. Bu bilinçli bir asimetri.
//
// İstek tarafında eleman sırası önemlidir. Bankaların şema doğrulayan
// ayrıştırıcıları alanları belgelenen sırada bekler. Go'da harita
// gezinme sırası rastgele olduğu için haritadan XML üretmek her çağrıda
// farklı sıralı bir gövde çıkarırdı. Struct alan sırası bu sorunu
// dilin kendisiyle çözüyor, üstelik alan adlarını da derleme zamanında
// denetliyor.
//
// Yanıt tarafında ise şekil sabit değil. Aynı uç hata durumunda bambaşka
// alanlar döndürebiliyor ve bankalar belgelenmemiş alanlar ekliyor.
// Tipli çözümleme burada veri kaybettirir. Jenerik kayıt hepsini
// korur ve sürücü ihtiyacı olan alanı okur.
package bankxml

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

var doctypeOrEntityPattern = regexp.MustCompile(`(?i)<!(?:DOCTYPE|ENTITY)\b`)

// AttributePrefix, çözülen kayıtta özniteliklerin aldığı ön ektir. PHP
// ve Node sürümleri de aynı sözleşmeyi kullanıyor.
const AttributePrefix = "@"

// Encode, bir isteği XML belgesine kodlar ve verilen kodlamada baytlara
// çevirir.
//
// Dönen baytlar doğrudan ağa verilmelidir. Belgeyi dizgi olarak taşıyıp
// sonra ağ katmanının kodlamasına bırakmak, ISO-8859-9 isteyen
// bankalarda Türkçe karakterleri bozar. Dizgi UTF-8'e yeniden kodlanır
// ve tek baytlık "Ş" iki bayta dönüşür.
func Encode(request any, encoding string, withDeclaration bool) ([]byte, error) {
	body, err := xml.Marshal(request)
	if err != nil {
		return nil, anadolupay.PaymentFailedError(
			"istek XML olarak kodlanamadı: "+err.Error(),
			nil,
		)
	}

	document := string(body)

	if withDeclaration {
		document = `<?xml version="1.0" encoding="` + declarationName(encoding) + `"?>` + document
	}

	return charset.Encode(document, encoding), nil
}

// Decode, banka yanıtını kayda çevirir ve kök elemanın çocuklarını
// döndürür.
//
// Kökün kendisi sarmalayıcı olduğu için atılır. Sürücüler alanları
// doğrudan okumak ister, her okumada kök adını yazmak zorunda kalmak
// istemez.
func Decode(data []byte, encoding string) (map[string]any, error) {
	document := strings.TrimSpace(charset.Decode(data, encoding))

	if document == "" {
		return nil, anadolupay.PaymentFailedError("banka boş yanıt döndü", nil)
	}

	// Banka yanıtları DTD veya varlık bildirimi taşımaz. Gelen belge
	// bunları içeriyorsa ayrıştırmadan reddedilir.
	if doctypeOrEntityPattern.MatchString(document) {
		return nil, anadolupay.PaymentFailedError("banka geçersiz XML yanıtı döndü", nil)
	}

	root, err := parse(document)
	if err != nil {
		return nil, err
	}

	switch value := root.(type) {
	case map[string]any:
		return value, nil

	case nil:
		return map[string]any{}, nil

	default:
		// Kök yalnızca metin taşıyorsa sürücünün okuyabileceği tek
		// alanlı bir kayda sarılır.
		return map[string]any{"value": value}, nil
	}
}

// parse, belgeyi gezip kök elemanın değerini döndürür.
func parse(document string) (any, error) {
	decoder := xml.NewDecoder(strings.NewReader(document))

	// Bankaların yanıtlarında beyan edilmemiş varlıklar (entity)
	// bulunabiliyor. Bunlar yüzünden yanıtın tamamını atmamak için
	// katı mod gevşetilir.
	decoder.Strict = false

	// Gövde bu noktada zaten UTF-8'e çevrildi, ama belgedeki bildirim
	// hâlâ özgün kodlamayı (örn. ISO-8859-9) söylüyor. Go'nun
	// ayrıştırıcısı tanımadığı bir bildirim gördüğünde CharsetReader
	// olmadan çalışmayı reddeder. Burada geçişli bir okuyucu vermek
	// doğru davranıştır çünkü çevrim çoktan yapıldı.
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}

	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil, anadolupay.PaymentFailedError(
				"banka yanıtında kök eleman bulunamadı",
				map[string]any{"body": truncate(document)},
			)
		}

		if err != nil {
			return nil, invalidXML(document, err)
		}

		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}

		value, err := element(decoder, start)
		if err != nil {
			return nil, invalidXML(document, err)
		}

		return value, nil
	}
}

// element, bir elemanın içeriğini okur ve değerini döndürür.
//
// Değer, eleman yalnızca metin taşıyorsa dizgi. Öznitelik ya da alt
// eleman taşıyorsa kayıt olur.
func element(decoder *xml.Decoder, start xml.StartElement) (any, error) {
	children := map[string]any{}

	for _, attribute := range start.Attr {
		// Ad alanı beyanları veri değil. Kayda taşınmaları sürücülerin
		// okuduğu alanları kirletir.
		if attribute.Name.Space == "xmlns" || attribute.Name.Local == "xmlns" {
			continue
		}

		add(children, AttributePrefix+attribute.Name.Local, attribute.Value)
	}

	var text strings.Builder

	for {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}

		switch typed := token.(type) {
		case xml.StartElement:
			value, err := element(decoder, typed)
			if err != nil {
				return nil, err
			}

			add(children, typed.Name.Local, value)

		case xml.CharData:
			text.Write(typed)

		case xml.EndElement:
			if len(children) == 0 {
				return strings.TrimSpace(text.String()), nil
			}

			// Karışık içerikte (hem alt eleman hem metin) metin yalnızca
			// anlamlıysa taşınır. Girinti boşlukları atılır.
			if trimmed := strings.TrimSpace(text.String()); trimmed != "" {
				add(children, "value", trimmed)
			}

			return children, nil
		}
	}
}

// add, kayda bir alan ekler. Aynı ad ikinci kez geldiğinde alan dizi
// hâline getirilir. Bankalar tekrar eden elemanlarla liste bildiriyor ve
// ilkini ezmek veriyi sessizce kaybettirir.
func add(record map[string]any, key string, value any) {
	existing, ok := record[key]
	if !ok {
		record[key] = value

		return
	}

	if list, ok := existing.([]any); ok {
		record[key] = append(list, value)

		return
	}

	record[key] = []any{existing, value}
}

// declarationName, XML bildiriminde yazılacak kodlama adını döndürür.
//
// Ad çağıranın verdiği hâliyle korunur. Bankalar bildirimdeki dizgiyi
// olduğu gibi görmek isteyebiliyor ve normalleştirmek gereksiz risk.
func declarationName(encoding string) string {
	if trimmed := strings.TrimSpace(encoding); trimmed != "" {
		return trimmed
	}

	return charset.UTF8
}

func invalidXML(document string, err error) error {
	return anadolupay.PaymentFailedError(
		"banka geçersiz XML yanıtı döndü: "+err.Error(),
		map[string]any{"body": truncate(document)},
	)
}

func truncate(document string) string {
	const limit = 2000

	scrubbed := anadolupay.ScrubBody(document)

	if len(scrubbed) <= limit {
		return scrubbed
	}

	return scrubbed[:limit]
}

// PercentEncodeBytes, ham baytları form alanı değeri olarak
// yüzde-kodlar.
//
// net/url kullanılmaz. O dizgiyi önce UTF-8'e çevirip kodlar ve bu,
// ISO-8859-9 ile üretilmiş baytları bozar. Tek baytlık "Ş" iki baytlık
// bir UTF-8 dizisine dönüşür. Burada her bayt kendi değeriyle kodlanır.
//
// PosNet ve InterPos gibi bankalar XML'i bir form alanının içinde
// bekler. Bu işlev o alanın değerini üretir.
func PercentEncodeBytes(data []byte) string {
	var builder strings.Builder
	builder.Grow(len(data))

	for _, value := range data {
		if unreserved(value) {
			builder.WriteByte(value)

			continue
		}

		builder.WriteByte('%')
		builder.WriteByte(hexDigit(value >> 4))
		builder.WriteByte(hexDigit(value & 0x0F))
	}

	return builder.String()
}

func unreserved(value byte) bool {
	switch {
	case value >= 'A' && value <= 'Z',
		value >= 'a' && value <= 'z',
		value >= '0' && value <= '9':
		return true
	}

	return bytes.ContainsRune([]byte("-_.~"), rune(value))
}

func hexDigit(value byte) byte {
	if value < 10 {
		return '0' + value
	}

	return 'A' + (value - 10)
}
