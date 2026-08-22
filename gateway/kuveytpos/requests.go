package kuveytpos

import "encoding/xml"

// Kuveyt Türk istek gövdeleri (KuveytTurkVPosMessage).

// enrollRequest, 3D kayıt isteğidir.
type enrollRequest struct {
	XMLName             xml.Name       `xml:"KuveytTurkVPosMessage"`
	MerchantID          string         `xml:"MerchantId"`
	CustomerID          string         `xml:"CustomerId"`
	UserName            string         `xml:"UserName"`
	APIVersion          string         `xml:"APIVersion"`
	HashData            string         `xml:"HashData"`
	TransactionType     string         `xml:"TransactionType"`
	TransactionSecurity string         `xml:"TransactionSecurity"`
	InstallmentCount    string         `xml:"InstallmentCount"`
	Amount              string         `xml:"Amount"`
	DisplayAmount       string         `xml:"DisplayAmount"`
	CurrencyCode        string         `xml:"CurrencyCode"`
	MerchantOrderID     string         `xml:"MerchantOrderId"`
	OkURL               string         `xml:"OkUrl"`
	FailURL             string         `xml:"FailUrl"`
	DeviceData          deviceData     `xml:"DeviceData"`
	CardHolderData      cardHolderData `xml:"CardHolderData"`
	CardHolderName      string         `xml:"CardHolderName"`
	CardType            string         `xml:"CardType"`
	CardNumber          string         `xml:"CardNumber"`
	CardExpireDateYear  string         `xml:"CardExpireDateYear"`
	CardExpireDateMonth string         `xml:"CardExpireDateMonth"`
	CardCVV2            string         `xml:"CardCVV2"`
}

type deviceData struct {
	ClientIP string `xml:"ClientIP"`

	// DeviceChannel için 03: web tarayıcı.
	DeviceChannel string `xml:"DeviceChannel"`
}

type cardHolderData struct {
	BillAddrCity     string      `xml:"BillAddrCity"`
	BillAddrCountry  string      `xml:"BillAddrCountry"`
	BillAddrLine1    string      `xml:"BillAddrLine1"`
	BillAddrPostCode string      `xml:"BillAddrPostCode"`
	BillAddrState    string      `xml:"BillAddrState"`
	Email            string      `xml:"Email"`
	MobilePhone      mobilePhone `xml:"MobilePhone"`
}

type mobilePhone struct {
	CountryCode string `xml:"Cc"`
	Subscriber  string `xml:"Subscriber"`
}

// provisionRequest, 3D doğrulaması sonrası provizyon isteğidir.
type provisionRequest struct {
	XMLName             xml.Name       `xml:"KuveytTurkVPosMessage"`
	MerchantID          string         `xml:"MerchantId"`
	CustomerID          string         `xml:"CustomerId"`
	UserName            string         `xml:"UserName"`
	APIVersion          string         `xml:"APIVersion"`
	HashData            string         `xml:"HashData"`
	CustomerIPAddress   string         `xml:"CustomerIPAddress"`
	AdditionalData      additionalData `xml:"KuveytTurkVPosAdditionalData"`
	TransactionType     string         `xml:"TransactionType"`
	InstallmentCount    string         `xml:"InstallmentCount"`
	Amount              string         `xml:"Amount"`
	DisplayAmount       string         `xml:"DisplayAmount"`
	CurrencyCode        string         `xml:"CurrencyCode"`
	MerchantOrderID     string         `xml:"MerchantOrderId"`
	TransactionSecurity string         `xml:"TransactionSecurity"`
}

type additionalData struct {
	Data additionalDataItem `xml:"AdditionalData"`
}

type additionalDataItem struct {
	Key  string `xml:"Key"`
	Data string `xml:"Data"`
}

// saleRequest, 3D'siz doğrudan provizyon isteğidir.
type saleRequest struct {
	XMLName             xml.Name `xml:"KuveytTurkVPosMessage"`
	MerchantID          string   `xml:"MerchantId"`
	CustomerID          string   `xml:"CustomerId"`
	UserName            string   `xml:"UserName"`
	APIVersion          string   `xml:"APIVersion"`
	HashData            string   `xml:"HashData"`
	TransactionType     string   `xml:"TransactionType"`
	TransactionSecurity string   `xml:"TransactionSecurity"`
	MerchantOrderID     string   `xml:"MerchantOrderId"`
	Amount              string   `xml:"Amount"`
	DisplayAmount       string   `xml:"DisplayAmount"`
	CurrencyCode        string   `xml:"CurrencyCode"`
	InstallmentCount    string   `xml:"InstallmentCount"`
	CardHolderName      string   `xml:"CardHolderName"`
	CardNumber          string   `xml:"CardNumber"`
	CardExpireDateYear  string   `xml:"CardExpireDateYear"`
	CardExpireDateMonth string   `xml:"CardExpireDateMonth"`
	CardCVV2            string   `xml:"CardCVV2"`
}

// envelope, sorgu ve iade/iptal isteklerinin JSON zarfıdır.
//
// Bu istekler ödeme ucundan değil ayrı bir BOA servisinden yürütülüyor ve
// gövde şeması da farklı: VPosMessage bloğu bir zarfın içine sarılıyor.
type envelope struct {
	IsFromExternalNetwork bool   `json:"IsFromExternalNetwork"`
	BusinessKey           int    `json:"BusinessKey"`
	ResourceID            int    `json:"ResourceId"`
	ActionID              int    `json:"ActionId"`
	LanguageID            int    `json:"LanguageId"`
	CustomerID            string `json:"CustomerId"`
	MailOrTelephoneOrder  bool   `json:"MailOrTelephoneOrder"`
	Amount                string `json:"Amount"`
	MerchantID            string `json:"MerchantId"`

	MerchantOrderID string `json:"MerchantOrderId,omitempty"`
	OrderID         string `json:"OrderId,omitempty"`
	TransactionType int    `json:"TransactionType,omitempty"`

	// RRN, Stan ve ProvisionNumber iade ve iptalde bankanın kendi
	// referanslarını taşır.
	RRN             string `json:"RRN,omitempty"`
	Stan            string `json:"Stan,omitempty"`
	ProvisionNumber string `json:"ProvisionNumber,omitempty"`

	VPosMessage vposMessage `json:"VPosMessage"`
}

// vposMessage, zarfın içindeki işlem bloğudur.
type vposMessage struct {
	MerchantID                       string `json:"MerchantId"`
	CustomerID                       string `json:"CustomerId"`
	UserName                         string `json:"UserName"`
	APIVersion                       string `json:"APIVersion"`
	InstallmentMaturityCommisionFlag int    `json:"InstallmentMaturityCommisionFlag"`
	HashData                         string `json:"HashData"`
	SubMerchantID                    int    `json:"SubMerchantId"`
	BatchID                          int    `json:"BatchID"`
	TransactionType                  string `json:"TransactionType"`
	InstallmentCount                 int    `json:"InstallmentCount"`
	Amount                           string `json:"Amount"`
	DisplayAmount                    string `json:"DisplayAmount"`
	CancelAmount                     string `json:"CancelAmount"`
	MerchantOrderID                  string `json:"MerchantOrderId"`
	CurrencyCode                     string `json:"CurrencyCode"`
	FECAmount                        int    `json:"FECAmount"`
	QueryID                          int    `json:"QeryId"`
	DebtID                           int    `json:"DebtId"`
	SurchargeAmount                  int    `json:"SurchargeAmount"`
	SGKDebtAmount                    int    `json:"SGKDebtAmount"`
	TransactionSecurity              int    `json:"TransactionSecurity"`
}
