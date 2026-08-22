package posnet

import "encoding/xml"

// PosNet istek gövdeleri.
//
// Kök eleman her istekte posnetRequest; değişen, içindeki işlem
// düğümünün adı. Bu yüzden işlem başına ayrı bir struct tanımlanıyor —
// düğüm adı XML etiketinde sabitlendiği için haritayla ifade edilemez.

type oosRequest struct {
	XMLName        xml.Name       `xml:"posnetRequest"`
	MID            string         `xml:"mid"`
	TID            string         `xml:"tid"`
	OOSRequestData oosRequestData `xml:"oosRequestData"`
}

type oosRequestData struct {
	PosNetID       string `xml:"posnetid"`
	CardNumber     string `xml:"ccno"`
	ExpireDate     string `xml:"expDate"`
	CVC            string `xml:"cvc"`
	Amount         string `xml:"amount"`
	CurrencyCode   string `xml:"currencyCode"`
	Installment    string `xml:"installment"`
	XID            string `xml:"XID"`
	CardHolderName string `xml:"cardHolderName"`
	TranType       string `xml:"tranType"`
}

type resolveRequest struct {
	XMLName xml.Name    `xml:"posnetRequest"`
	MID     string      `xml:"mid"`
	TID     string      `xml:"tid"`
	Resolve resolveData `xml:"oosResolveMerchantData"`
}

type resolveData struct {
	BankData     string `xml:"bankData"`
	MerchantData string `xml:"merchantData"`
	Sign         string `xml:"sign"`
	MAC          string `xml:"mac"`
}

type tranRequest struct {
	XMLName  xml.Name `xml:"posnetRequest"`
	MID      string   `xml:"mid"`
	TID      string   `xml:"tid"`
	TranData tranData `xml:"oosTranData"`
}

type tranData struct {
	BankData     string `xml:"bankData"`
	MerchantData string `xml:"merchantData"`
	Sign         string `xml:"sign"`
	WPAmount     string `xml:"wpAmount"`
	MAC          string `xml:"mac"`
}

// saleRequest ve authRequest, 3D'siz satış ve ön provizyon isteğidir.
// İşlem düğümünün adı ikisinde farklı olduğu için ayrı tanımlanıyor.
type saleRequest struct {
	XMLName          xml.Name    `xml:"posnetRequest"`
	MID              string      `xml:"mid"`
	TID              string      `xml:"tid"`
	TranDateRequired string      `xml:"tranDateRequired"`
	Sale             transaction `xml:"sale"`
}

type authRequest struct {
	XMLName          xml.Name    `xml:"posnetRequest"`
	MID              string      `xml:"mid"`
	TID              string      `xml:"tid"`
	TranDateRequired string      `xml:"tranDateRequired"`
	Auth             transaction `xml:"auth"`
}

type transaction struct {
	OrderID      string `xml:"orderID"`
	Installment  string `xml:"installment"`
	Amount       string `xml:"amount"`
	CurrencyCode string `xml:"currencyCode"`
	CardNumber   string `xml:"ccno"`
	ExpireDate   string `xml:"expDate"`
	CVC          string `xml:"cvc"`
}

type returnRequest struct {
	XMLName          xml.Name   `xml:"posnetRequest"`
	MID              string     `xml:"mid"`
	TID              string     `xml:"tid"`
	TranDateRequired string     `xml:"tranDateRequired"`
	Return           returnData `xml:"return"`
}

type returnData struct {
	Amount       string `xml:"amount"`
	CurrencyCode string `xml:"currencyCode"`

	// HostLogKey ve OrderID birbirinin alternatifi: işlem tercihen banka
	// referansıyla, yoksa sipariş numarasıyla eşlenir.
	HostLogKey string `xml:"hostLogKey,omitempty"`
	OrderID    string `xml:"orderID,omitempty"`
}

type reverseRequest struct {
	XMLName          xml.Name    `xml:"posnetRequest"`
	MID              string      `xml:"mid"`
	TID              string      `xml:"tid"`
	TranDateRequired string      `xml:"tranDateRequired"`
	Reverse          reverseData `xml:"reverse"`
}

type reverseData struct {
	Transaction string `xml:"transaction"`
	HostLogKey  string `xml:"hostLogKey,omitempty"`
	OrderID     string `xml:"orderID,omitempty"`
	AuthCode    string `xml:"authCode,omitempty"`
}

type captureRequest struct {
	XMLName          xml.Name    `xml:"posnetRequest"`
	MID              string      `xml:"mid"`
	TID              string      `xml:"tid"`
	TranDateRequired string      `xml:"tranDateRequired"`
	Capture          captureData `xml:"capt"`
}

type captureData struct {
	HostLogKey   string `xml:"hostLogKey"`
	Amount       string `xml:"amount"`
	CurrencyCode string `xml:"currencyCode"`
	Installment  string `xml:"installment"`
}

type agreementRequest struct {
	XMLName   xml.Name      `xml:"posnetRequest"`
	MID       string        `xml:"mid"`
	TID       string        `xml:"tid"`
	Agreement agreementData `xml:"agreement"`
}

type agreementData struct {
	OrderID string `xml:"orderID"`
}
