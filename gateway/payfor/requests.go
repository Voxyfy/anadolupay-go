package payfor

import "encoding/xml"

// PayFor istek gövdeleri (PayforRequest).
//
// İşlem başına ayrı struct tanımlanıyor. Alan kümesi işleme göre
// değişiyor ve boş gönderilmesi gereken alanlar ile hiç gönderilmemesi
// gerekenler tek bir struct'ta ayırt edilemez.

// saleRequest, 3D'siz satış ve ön provizyon isteğidir.
type saleRequest struct {
	XMLName          xml.Name `xml:"PayforRequest"`
	MerchantID       string   `xml:"MerchantId"`
	UserCode         string   `xml:"UserCode"`
	UserPass         string   `xml:"UserPass"`
	MbrID            string   `xml:"MbrId"`
	MOTO             string   `xml:"MOTO"`
	OrderID          string   `xml:"OrderId"`
	SecureType       string   `xml:"SecureType"`
	TxnType          string   `xml:"TxnType"`
	PurchAmount      string   `xml:"PurchAmount"`
	Currency         string   `xml:"Currency"`
	InstallmentCount string   `xml:"InstallmentCount"`
	Lang             string   `xml:"Lang"`
	CardHolderName   string   `xml:"CardHolderName"`
	Pan              string   `xml:"Pan"`
	Expiry           string   `xml:"Expiry"`
	CVV2             string   `xml:"Cvv2"`
}

// provisionRequest, 3D dönüşü sonrası provizyon isteğidir. Kart ve tutar
// taşımaz. Banka işlemi RequestGuid üzerinden bulur.
type provisionRequest struct {
	XMLName     xml.Name `xml:"PayforRequest"`
	RequestGuid string   `xml:"RequestGuid"`
	UserCode    string   `xml:"UserCode"`
	UserPass    string   `xml:"UserPass"`
	OrderID     string   `xml:"OrderId"`
	SecureType  string   `xml:"SecureType"`
}

// reversalRequest, iade, iptal ve provizyon kapama isteğidir.
type reversalRequest struct {
	XMLName    xml.Name `xml:"PayforRequest"`
	MerchantID string   `xml:"MerchantId"`
	UserCode   string   `xml:"UserCode"`
	UserPass   string   `xml:"UserPass"`
	MbrID      string   `xml:"MbrId"`
	OrgOrderID string   `xml:"OrgOrderId"`
	SecureType string   `xml:"SecureType"`
	TxnType    string   `xml:"TxnType"`

	// PurchAmount tutar verilmediğinde hiç gönderilmez. Banka bunu tam
	// iade olarak değerlendirir.
	PurchAmount string `xml:"PurchAmount,omitempty"`

	Currency string `xml:"Currency"`
	Lang     string `xml:"Lang"`
}

// inquiryRequest, durum sorgusu isteğidir.
type inquiryRequest struct {
	XMLName    xml.Name `xml:"PayforRequest"`
	MerchantID string   `xml:"MerchantId"`
	UserCode   string   `xml:"UserCode"`
	UserPass   string   `xml:"UserPass"`
	MbrID      string   `xml:"MbrId"`
	OrgOrderID string   `xml:"OrgOrderId"`
	SecureType string   `xml:"SecureType"`
	Lang       string   `xml:"Lang"`
	TxnType    string   `xml:"TxnType"`
}

// reportRequest, hareket dökümü isteğidir.
type reportRequest struct {
	XMLName    xml.Name `xml:"PayforRequest"`
	MerchantID string   `xml:"MerchantId"`
	UserCode   string   `xml:"UserCode"`
	UserPass   string   `xml:"UserPass"`
	MbrID      string   `xml:"MbrId"`
	SecureType string   `xml:"SecureType"`
	OrderID    string   `xml:"OrderId"`
	TxnType    string   `xml:"TxnType"`
	Lang       string   `xml:"Lang"`
}
