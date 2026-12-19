package bankxml

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

func TestDecodeKokunCocuklariniDoner(t *testing.T) {
	document := `<?xml version="1.0"?>
<CC5Response>
	<OrderId>ODM-1</OrderId>
	<Response>Approved</Response>
	<ProcReturnCode>00</ProcReturnCode>
</CC5Response>`

	record, err := Decode([]byte(document), charset.UTF8)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	// Kök sarmalayıcı olduğu için atılmalı.
	if _, ok := record["CC5Response"]; ok {
		t.Errorf("kök eleman kayda taşındı: %v", record)
	}

	if record["OrderId"] != "ODM-1" || record["ProcReturnCode"] != "00" {
		t.Errorf("alanlar eşlenmedi: %v", record)
	}
}

func TestDecodeIcIceElemanlar(t *testing.T) {
	document := `<Response>
	<Transaction>
		<Response>Approved</Response>
		<AuthCode>123456</AuthCode>
	</Transaction>
</Response>`

	record, err := Decode([]byte(document), charset.UTF8)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	transaction, ok := record["Transaction"].(map[string]any)
	if !ok {
		t.Fatalf("iç içe eleman kayıt olarak çözülmedi: %#v", record["Transaction"])
	}

	if transaction["AuthCode"] != "123456" {
		t.Errorf("iç içe alan = %v", transaction["AuthCode"])
	}
}

// Tekrar eden elemanlar diziye dönüşmeli. İlkini ezmek veriyi sessizce
// kaybettirir.
func TestDecodeTekrarEdenElemanlar(t *testing.T) {
	document := `<Response>
	<Extra>bir</Extra>
	<Extra>iki</Extra>
	<Extra>üç</Extra>
</Response>`

	record, err := Decode([]byte(document), charset.UTF8)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	list, ok := record["Extra"].([]any)
	if !ok {
		t.Fatalf("tekrar eden eleman diziye dönüşmedi: %#v", record["Extra"])
	}

	if len(list) != 3 || list[0] != "bir" || list[2] != "üç" {
		t.Errorf("dizi içeriği = %v", list)
	}
}

func TestDecodeOznitelikler(t *testing.T) {
	document := `<Response><Item code="00" name="tamam">değer</Item></Response>`

	record, err := Decode([]byte(document), charset.UTF8)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	item, ok := record["Item"].(map[string]any)
	if !ok {
		t.Fatalf("öznitelikli eleman kayıt olmalı: %#v", record["Item"])
	}

	if item[AttributePrefix+"code"] != "00" || item[AttributePrefix+"name"] != "tamam" {
		t.Errorf("öznitelikler eşlenmedi: %v", item)
	}

	// Karışık içerikte metin de korunmalı.
	if item["value"] != "değer" {
		t.Errorf("eleman metni kayboldu: %v", item)
	}
}

// Ad alanı ön ekleri atılmalı. Sürücüler alanları ön eksiz adlarıyla
// okur.
func TestDecodeAdAlaniOnEkleriAtilir(t *testing.T) {
	document := `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
	<soap:Body><Result>ok</Result></soap:Body>
</soap:Envelope>`

	record, err := Decode([]byte(document), charset.UTF8)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	body, ok := record["Body"].(map[string]any)
	if !ok {
		t.Fatalf("ad alanı ön eki atılmadı: %v", record)
	}

	if body["Result"] != "ok" {
		t.Errorf("iç alan = %v", body["Result"])
	}

	// Ad alanı beyanı veri değil. Kayda taşınmamalı.
	if _, ok := record[AttributePrefix+"xmlns"]; ok {
		t.Errorf("ad alanı beyanı kayda taşındı: %v", record)
	}
}

func TestDecodeBosVeGecersizGovde(t *testing.T) {
	if _, err := Decode([]byte("   "), charset.UTF8); err == nil {
		t.Error("boş gövdede hata beklendi")
	}

	if _, err := Decode([]byte("bu XML değil"), charset.UTF8); err == nil {
		t.Error("kök elemanı olmayan gövdede hata beklendi")
	}
}

// NestPay ailesi yanıtı ISO-8859-9'da gönderir. UTF-8 varsayarak okumak
// Türkçe karakterleri bozar.
func TestDecodeLatin5Yanit(t *testing.T) {
	document := `<Response><ErrMsg>Kart şifresi hatalı</ErrMsg></Response>`

	encoded := charset.Encode(document, charset.Latin5)

	record, err := Decode(encoded, charset.Latin5)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if record["ErrMsg"] != "Kart şifresi hatalı" {
		t.Errorf("Türkçe karakterler bozuldu: %v", record["ErrMsg"])
	}
}

type testRequest struct {
	XMLName xml.Name `xml:"CC5Request"`
	Name    string   `xml:"Name"`
	Amount  string   `xml:"Total"`
	City    string   `xml:"City"`
}

func TestEncodeBildirimVeSiralama(t *testing.T) {
	encoded, err := Encode(
		testRequest{Name: "ODM-1", Amount: "199.90", City: "İstanbul"},
		charset.UTF8,
		true,
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	document := string(encoded)

	if !strings.HasPrefix(document, `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Errorf("bildirim eksik: %s", document)
	}

	// Alan sırası struct sırasını izlemeli. Bankaların şema doğrulayan
	// ayrıştırıcıları alanları belgelenen sırada bekler.
	nameIndex := strings.Index(document, "<Name>")
	amountIndex := strings.Index(document, "<Total>")
	cityIndex := strings.Index(document, "<City>")

	if !(nameIndex < amountIndex && amountIndex < cityIndex) {
		t.Errorf("alan sırası korunmadı: %s", document)
	}
}

func TestEncodeBildirimsiz(t *testing.T) {
	encoded, err := Encode(testRequest{Name: "ODM-1"}, charset.UTF8, false)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if strings.Contains(string(encoded), "<?xml") {
		t.Errorf("bildirim istenmediği hâlde eklendi: %s", encoded)
	}
}

// Latin-5 isteyen bankalarda gövde gerçek baytlarla gitmeli.
func TestEncodeLatin5Baytlari(t *testing.T) {
	encoded, err := Encode(
		testRequest{Name: "Şişli", City: "İstanbul"},
		charset.Latin5,
		true,
	)
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}

	if !strings.Contains(string(encoded), `encoding="ISO-8859-9"`) {
		t.Errorf("bildirimde kodlama yok: %s", encoded)
	}

	// "Ş" tek bayt olmalı. UTF-8'e kaçmışsa iki bayt olurdu.
	if !bytesContain(encoded, 0xDE) {
		t.Errorf("Ş tek baytlık kodlanmadı: % x", encoded)
	}

	// Gidiş-dönüş bozulmamalı.
	record, err := Decode(encoded, charset.Latin5)
	if err != nil {
		t.Fatalf("çözümlenemedi: %v", err)
	}

	if record["Name"] != "Şişli" || record["City"] != "İstanbul" {
		t.Errorf("gidiş-dönüş bozuldu: %v", record)
	}
}

func bytesContain(data []byte, value byte) bool {
	for _, item := range data {
		if item == value {
			return true
		}
	}

	return false
}

// Yüzde kodlama bayt güvenli olmalı. net/url dizgiyi UTF-8'e çevirip
// kodlar ve Latin-5 baytlarını bozar.
func TestPercentEncodeBytes(t *testing.T) {
	if got := PercentEncodeBytes([]byte("ABCabc123-_.~")); got != "ABCabc123-_.~" {
		t.Errorf("ayrılmamış karakterler kodlandı: %q", got)
	}

	if got := PercentEncodeBytes([]byte{0xDE}); got != "%DE" {
		t.Errorf("Latin-5 baytı = %q, beklenen %%DE", got)
	}

	if got := PercentEncodeBytes([]byte("<a>&")); got != "%3Ca%3E%26" {
		t.Errorf("XML karakterleri = %q", got)
	}

	// Latin-5 ile kodlanmış Türkçe metin tek baytlık yüzde dizileri
	// üretmeli.
	encoded := PercentEncodeBytes(charset.Encode("Şişli", charset.Latin5))

	if encoded != "%DEi%FEli" {
		t.Errorf("Türkçe metin = %q, beklenen %%DEi%%FEli", encoded)
	}
}
