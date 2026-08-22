package payflex

import "encoding/xml"

// PayFlex istek gövdeleri.
//
// Provizyon, iade, iptal ve kapama istekleri VposRequest kök elemanlı
// XML'in prmstr form alanı içinde gider; sorgu ayrı bir uca SearchRequest
// köküyle gider.
//
// İşlem başına ayrı struct tanımlanıyor çünkü alan kümesi işleme göre
// belirgin biçimde değişiyor: iade isteği terminal numarası taşımıyor,
// provizyon isteği 3D doğrulama alanları taşıyor.

// saleRequest, 3D'siz satış ve ön provizyon isteğidir.
type saleRequest struct {
	XMLName                 xml.Name `xml:"VposRequest"`
	MerchantID              string   `xml:"MerchantId"`
	Password                string   `xml:"Password"`
	TerminalNo              string   `xml:"TerminalNo"`
	TransactionType         string   `xml:"TransactionType"`
	OrderID                 string   `xml:"OrderId"`
	CurrencyAmount          string   `xml:"CurrencyAmount"`
	CurrencyCode            string   `xml:"CurrencyCode"`
	ClientIP                string   `xml:"ClientIp"`
	TransactionDeviceSource string   `xml:"TransactionDeviceSource"`
	Pan                     string   `xml:"Pan"`
	Expiry                  string   `xml:"Expiry"`
	CVV                     string   `xml:"Cvv"`
}

// provisionRequest, 3D doğrulaması sonrası provizyon isteğidir.
//
// Kart alanları işaretçi değil ama omitempty taşıyor: banka işlemi
// MpiTransactionId üzerinden bulduğu için kart zorunlu değildir ve bazı
// kurulumlar kart gönderilmesini 1127 ile reddediyor.
type provisionRequest struct {
	XMLName                 xml.Name `xml:"VposRequest"`
	MerchantID              string   `xml:"MerchantId"`
	Password                string   `xml:"Password"`
	TerminalNo              string   `xml:"TerminalNo"`
	TransactionType         string   `xml:"TransactionType"`
	TransactionID           string   `xml:"TransactionId"`
	ECI                     string   `xml:"ECI"`
	CAVV                    string   `xml:"CAVV"`
	MpiTransactionID        string   `xml:"MpiTransactionId"`
	OrderID                 string   `xml:"OrderId"`
	ClientIP                string   `xml:"ClientIp"`
	TransactionDeviceSource string   `xml:"TransactionDeviceSource"`

	CurrencyAmount string `xml:"CurrencyAmount,omitempty"`
	CurrencyCode   string `xml:"CurrencyCode,omitempty"`

	CardHoldersName string `xml:"CardHoldersName,omitempty"`
	CVV             string `xml:"Cvv,omitempty"`
	Pan             string `xml:"Pan,omitempty"`
	Expiry          string `xml:"Expiry,omitempty"`

	NumberOfInstallments string `xml:"NumberOfInstallments,omitempty"`
}

// reversalRequest, iade ve iptal isteğidir. Terminal numarası
// taşımıyor.
type reversalRequest struct {
	XMLName                xml.Name `xml:"VposRequest"`
	MerchantID             string   `xml:"MerchantId"`
	Password               string   `xml:"Password"`
	TransactionType        string   `xml:"TransactionType"`
	ReferenceTransactionID string   `xml:"ReferenceTransactionId"`
	ClientIP               string   `xml:"ClientIp"`
	CurrencyAmount         string   `xml:"CurrencyAmount,omitempty"`
}

// captureRequest, ön provizyon kapama isteğidir.
type captureRequest struct {
	XMLName                xml.Name `xml:"VposRequest"`
	MerchantID             string   `xml:"MerchantId"`
	Password               string   `xml:"Password"`
	TerminalNo             string   `xml:"TerminalNo"`
	TransactionType        string   `xml:"TransactionType"`
	ReferenceTransactionID string   `xml:"ReferenceTransactionId"`
	CurrencyAmount         string   `xml:"CurrencyAmount"`
	CurrencyCode           string   `xml:"CurrencyCode"`
	ClientIP               string   `xml:"ClientIp"`
}

// searchRequest, sipariş durumu sorgusudur ve ayrı bir uca gider.
type searchRequest struct {
	XMLName             xml.Name            `xml:"SearchRequest"`
	MerchantCriteria    merchantCriteria    `xml:"MerchantCriteria"`
	TransactionCriteria transactionCriteria `xml:"TransactionCriteria"`
}

type merchantCriteria struct {
	HostMerchantID   string `xml:"HostMerchantId"`
	MerchantPassword string `xml:"MerchantPassword"`
}

type transactionCriteria struct {
	TransactionID string `xml:"TransactionId"`
	OrderID       string `xml:"OrderId"`
	AuthCode      string `xml:"AuthCode"`
}
