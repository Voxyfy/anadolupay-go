package asseco

import "encoding/xml"

// NestPay istek gövdeleri.
//
// Her işlem türü için ayrı bir struct tanımlanmasının nedeni, boş alanın
// iki farklı anlamı olması: bazı isteklerde alan hiç gönderilmez, bazı
// isteklerde boş olarak gönderilir. Tek bir struct ile omitempty
// kullanmak bu ayrımı ifade edemez — sağlayıcı boş beklerken alanı
// tamamen düşürürdü.
//
// Alan sırası struct sırasıdır; haritadan üretilen bir gövde Go'da her
// çağrıda farklı sıralanırdı.

// authRequest, 3D'siz satış ve ön provizyon isteğidir.
type authRequest struct {
	XMLName   xml.Name `xml:"CC5Request"`
	Name      string   `xml:"Name"`
	Password  string   `xml:"Password"`
	ClientID  string   `xml:"ClientId"`
	Type      string   `xml:"Type"`
	IPAddress string   `xml:"IPAddress"`
	OrderID   string   `xml:"OrderId"`
	Total     string   `xml:"Total"`
	Currency  string   `xml:"Currency"`
	Taksit    string   `xml:"Taksit"`
	Number    string   `xml:"Number"`
	Expires   string   `xml:"Expires"`
	Cvv2Val   string   `xml:"Cvv2Val"`
	Mode      string   `xml:"Mode"`
	PbOrder   *pbOrder `xml:"PbOrder,omitempty"`
}

// provisionRequest, 3D doğrulaması sonrası provizyon isteğidir.
type provisionRequest struct {
	XMLName                 xml.Name `xml:"CC5Request"`
	Name                    string   `xml:"Name"`
	Password                string   `xml:"Password"`
	ClientID                string   `xml:"ClientId"`
	Type                    string   `xml:"Type"`
	IPAddress               string   `xml:"IPAddress"`
	OrderID                 string   `xml:"OrderId"`
	Total                   string   `xml:"Total"`
	Currency                string   `xml:"Currency"`
	Taksit                  string   `xml:"Taksit"`
	Number                  string   `xml:"Number"`
	PayerTxnID              string   `xml:"PayerTxnId"`
	PayerSecurityLevel      string   `xml:"PayerSecurityLevel"`
	PayerAuthenticationCode string   `xml:"PayerAuthenticationCode"`
	Mode                    string   `xml:"Mode"`
}

// reversalRequest, iade (Credit) ve iptal (Void) isteğidir.
//
// Total alanı işaretçidir: tutar verilmezse banka tam iade uygular ve
// alanın hiç gönderilmemesi gerekir; boş gönderilmesi değil.
type reversalRequest struct {
	XMLName  xml.Name `xml:"CC5Request"`
	Name     string   `xml:"Name"`
	Password string   `xml:"Password"`
	ClientID string   `xml:"ClientId"`
	Type     string   `xml:"Type"`
	OrderID  string   `xml:"OrderId"`
	Total    *string  `xml:"Total,omitempty"`
}

// captureRequest, ön provizyon kapama (PostAuth) isteğidir.
type captureRequest struct {
	XMLName  xml.Name `xml:"CC5Request"`
	Name     string   `xml:"Name"`
	Password string   `xml:"Password"`
	ClientID string   `xml:"ClientId"`
	Type     string   `xml:"Type"`
	OrderID  string   `xml:"OrderId"`
	Total    *string  `xml:"Total,omitempty"`
	Extra    *extra   `xml:"Extra,omitempty"`
}

// queryRequest, durum sorgusu ve hareket dökümü isteğidir.
type queryRequest struct {
	XMLName  xml.Name `xml:"CC5Request"`
	Name     string   `xml:"Name"`
	Password string   `xml:"Password"`
	ClientID string   `xml:"ClientId"`
	OrderID  string   `xml:"OrderId"`
	Extra    *extra   `xml:"Extra"`
}

// extra, bankanın Extra düğümünde beklediği alanlardır.
type extra struct {
	OrderStatus  string `xml:"ORDERSTATUS,omitempty"`
	OrderHistory string `xml:"ORDERHISTORY,omitempty"`

	// PreAmt, kapama tutarı ön provizyondan küçük olduğunda farkın
	// bildirildiği alandır.
	PreAmt string `xml:"PREAMT,omitempty"`
}

// pbOrder, tekrarlayan ödeme planıdır.
type pbOrder struct {
	// OrderType 0, taksitsiz varsayılan sipariş tipidir.
	OrderType              string `xml:"OrderType"`
	OrderFrequencyInterval string `xml:"OrderFrequencyInterval"`
	OrderFrequencyCycle    string `xml:"OrderFrequencyCycle"`
	TotalNumberPayments    string `xml:"TotalNumberPayments"`
}
