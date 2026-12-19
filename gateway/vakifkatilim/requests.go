package vakifkatilim

import "encoding/xml"

// Vakıf Katılım istek gövdeleri (VPosMessageContract).
//
// İşlem tipi URL'in son parçasıdır, gövdede taşınmaz. Bu yüzden
// gövdeler işlem tipine göre değil taşıdıkları alanlara göre ayrılıyor.

// enrollRequest, 3D kayıt isteğidir.
type enrollRequest struct {
	XMLName             xml.Name `xml:"VPosMessageContract"`
	MerchantID          string   `xml:"MerchantId"`
	CustomerID          string   `xml:"CustomerId"`
	UserName            string   `xml:"UserName"`
	SubMerchantID       string   `xml:"SubMerchantId"`
	APIVersion          string   `xml:"APIVersion"`
	HashPassword        string   `xml:"HashPassword"`
	TransactionSecurity string   `xml:"TransactionSecurity"`
	InstallmentCount    string   `xml:"InstallmentCount"`
	Amount              string   `xml:"Amount"`
	DisplayAmount       string   `xml:"DisplayAmount"`
	FECCurrencyCode     string   `xml:"FECCurrencyCode"`
	MerchantOrderID     string   `xml:"MerchantOrderId"`
	OkURL               string   `xml:"OkUrl"`
	FailURL             string   `xml:"FailUrl"`

	// Kart alanları 3D Host modelinde gönderilmez. Kart banka
	// sayfasında toplanır.
	CardHolderName      string `xml:"CardHolderName,omitempty"`
	CardNumber          string `xml:"CardNumber,omitempty"`
	CardExpireDateYear  string `xml:"CardExpireDateYear,omitempty"`
	CardExpireDateMonth string `xml:"CardExpireDateMonth,omitempty"`
	CardCVV2            string `xml:"CardCVV2,omitempty"`

	HashData string `xml:"HashData"`
}

// provisionRequest, 3D doğrulaması sonrası provizyon isteğidir.
type provisionRequest struct {
	XMLName             xml.Name       `xml:"VPosMessageContract"`
	MerchantID          string         `xml:"MerchantId"`
	CustomerID          string         `xml:"CustomerId"`
	UserName            string         `xml:"UserName"`
	SubMerchantID       string         `xml:"SubMerchantId"`
	OkURL               string         `xml:"OkUrl"`
	FailURL             string         `xml:"FailUrl"`
	HashData            string         `xml:"HashData"`
	APIVersion          string         `xml:"APIVersion"`
	AdditionalData      additionalData `xml:"AdditionalData"`
	InstallmentCount    string         `xml:"InstallmentCount"`
	Amount              string         `xml:"Amount"`
	MerchantOrderID     string         `xml:"MerchantOrderId"`
	TransactionSecurity string         `xml:"TransactionSecurity"`
}

type additionalData struct {
	List additionalDataList `xml:"AdditionalDataList"`
}

type additionalDataList struct {
	Item additionalDataItem `xml:"VPosAdditionalData"`
}

type additionalDataItem struct {
	Key  string `xml:"Key"`
	Data string `xml:"Data"`
}

// saleRequest, 3D'siz satış ve ön provizyon isteğidir.
type saleRequest struct {
	XMLName             xml.Name `xml:"VPosMessageContract"`
	MerchantID          string   `xml:"MerchantId"`
	CustomerID          string   `xml:"CustomerId"`
	UserName            string   `xml:"UserName"`
	SubMerchantID       string   `xml:"SubMerchantId"`
	APIVersion          string   `xml:"APIVersion"`
	HashPassword        string   `xml:"HashPassword"`
	MerchantOrderID     string   `xml:"MerchantOrderId"`
	InstallmentCount    string   `xml:"InstallmentCount"`
	Amount              string   `xml:"Amount"`
	FECCurrencyCode     string   `xml:"FECCurrencyCode"`
	CurrencyCode        string   `xml:"CurrencyCode"`
	TransactionSecurity string   `xml:"TransactionSecurity"`
	CardNumber          string   `xml:"CardNumber"`
	CardExpireDateYear  string   `xml:"CardExpireDateYear"`
	CardExpireDateMonth string   `xml:"CardExpireDateMonth"`
	CardCVV2            string   `xml:"CardCVV2"`
	CardHolderName      string   `xml:"CardHolderName"`
	HashData            string   `xml:"HashData"`
}

// reversalRequest, iade ve iptal isteğidir.
type reversalRequest struct {
	XMLName         xml.Name `xml:"VPosMessageContract"`
	MerchantID      string   `xml:"MerchantId"`
	CustomerID      string   `xml:"CustomerId"`
	UserName        string   `xml:"UserName"`
	SubMerchantID   string   `xml:"SubMerchantId"`
	HashPassword    string   `xml:"HashPassword"`
	MerchantOrderID string   `xml:"MerchantOrderId"`
	OrderID         string   `xml:"OrderId"`

	// Amount tutar verilmediğinde hiç gönderilmez. Banka bunu tam iade
	// olarak değerlendirir.
	Amount string `xml:"Amount,omitempty"`

	HashData string `xml:"HashData"`
}

// captureRequest, ön provizyon kapama isteğidir.
type captureRequest struct {
	XMLName           xml.Name `xml:"VPosMessageContract"`
	MerchantID        string   `xml:"MerchantId"`
	CustomerID        string   `xml:"CustomerId"`
	UserName          string   `xml:"UserName"`
	SubMerchantID     string   `xml:"SubMerchantId"`
	HashPassword      string   `xml:"HashPassword"`
	MerchantOrderID   string   `xml:"MerchantOrderId"`
	OrderID           string   `xml:"OrderId"`
	CustomerIPAddress string   `xml:"CustomerIPAddress"`
	Amount            string   `xml:"Amount"`
	HashData          string   `xml:"HashData"`
}

// inquiryRequest, durum sorgusu ve hareket dökümü isteğidir.
type inquiryRequest struct {
	XMLName         xml.Name `xml:"VPosMessageContract"`
	MerchantID      string   `xml:"MerchantId"`
	CustomerID      string   `xml:"CustomerId"`
	UserName        string   `xml:"UserName"`
	SubMerchantID   string   `xml:"SubMerchantId"`
	MerchantOrderID string   `xml:"MerchantOrderId"`
	HashData        string   `xml:"HashData"`
}
