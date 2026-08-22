package garanti

import "encoding/xml"

// Garanti istek gövdeleri (GVPSRequest).
//
// İstek sarmalayıcısı generic: Mode, Version, Terminal, Customer, Order
// her işlemde aynı, değişen yalnızca Transaction düğümü. İşlem başına
// ayrı bir sarmalayıcı tanımlamak yerine tip parametresi kullanmak altı
// neredeyse aynı struct'ı ortadan kaldırıyor.
//
// Transaction düğümünün işlem başına ayrı tanımlanmasının nedeni, boş
// alanın iki anlamı olması: satış isteğinde InstallmentCnt boş olarak
// gönderilir, BIN sorgusunda hiç gönderilmez. Tek bir struct ile
// omitempty bu ayrımı ifade edemez.
type request[T any] struct {
	XMLName     xml.Name `xml:"GVPSRequest"`
	Mode        string   `xml:"Mode"`
	Version     string   `xml:"Version"`
	Terminal    terminal `xml:"Terminal"`
	Customer    customer `xml:"Customer"`
	Card        *card    `xml:"Card,omitempty"`
	Order       order    `xml:"Order"`
	Transaction T        `xml:"Transaction"`

	Recurring *recurring `xml:"Recurring,omitempty"`

	// SubMerchantID, bayi kodunun kök düğüme yazıldığı yerleşimdir; bkz.
	// [SubMerchantPlacement].
	SubMerchantID string `xml:"SubMerchantID,omitempty"`
}

type terminal struct {
	ProvUserID string `xml:"ProvUserID"`
	UserID     string `xml:"UserID"`
	HashData   string `xml:"HashData"`
	ID         string `xml:"ID"`
	MerchantID string `xml:"MerchantID"`

	// SubMerchantID, bayi kodunun varsayılan yerleşimidir. Garanti'nin
	// bayi (B2B) dokümanı alanı bu düğümde tanımlar.
	SubMerchantID string `xml:"SubMerchantID,omitempty"`
}

type customer struct {
	IPAddress string `xml:"IPAddress"`
}

type card struct {
	Number     string `xml:"Number"`
	ExpireDate string `xml:"ExpireDate"`
	CVV2       string `xml:"CVV2"`
}

type order struct {
	OrderID string `xml:"OrderID"`
}

// saleTransaction, 3D'siz satış ve ön provizyon isteğidir.
type saleTransaction struct {
	Type                  string `xml:"Type"`
	InstallmentCnt        string `xml:"InstallmentCnt"`
	Amount                string `xml:"Amount"`
	CurrencyCode          string `xml:"CurrencyCode"`
	CardholderPresentCode string `xml:"CardholderPresentCode"`
	MotoInd               string `xml:"MotoInd"`
}

// secure3DTransaction, 3D doğrulaması sonrası provizyon isteğidir.
type secure3DTransaction struct {
	Type                  string   `xml:"Type"`
	InstallmentCnt        string   `xml:"InstallmentCnt"`
	Amount                string   `xml:"Amount"`
	CurrencyCode          string   `xml:"CurrencyCode"`
	CardholderPresentCode string   `xml:"CardholderPresentCode"`
	MotoInd               string   `xml:"MotoInd"`
	Secure3D              secure3D `xml:"Secure3D"`
}

type secure3D struct {
	AuthenticationCode string `xml:"AuthenticationCode"`
	SecurityLevel      string `xml:"SecurityLevel"`
	TxnID              string `xml:"TxnID"`
	Md                 string `xml:"Md"`
}

// reversalTransaction, iade ve iptal isteğidir.
type reversalTransaction struct {
	Type                  string `xml:"Type"`
	InstallmentCnt        string `xml:"InstallmentCnt"`
	Amount                string `xml:"Amount"`
	CurrencyCode          string `xml:"CurrencyCode"`
	CardholderPresentCode string `xml:"CardholderPresentCode"`
	MotoInd               string `xml:"MotoInd"`
	OriginalRetrefNum     string `xml:"OriginalRetrefNum"`
}

// captureTransaction, ön provizyon kapama isteğidir.
type captureTransaction struct {
	Type              string `xml:"Type"`
	Amount            string `xml:"Amount"`
	CurrencyCode      string `xml:"CurrencyCode"`
	OriginalRetrefNum string `xml:"OriginalRetrefNum"`
}

// inquiryTransaction, durum sorgusu ve hareket dökümü isteğidir.
type inquiryTransaction struct {
	Type                  string `xml:"Type"`
	InstallmentCnt        string `xml:"InstallmentCnt"`
	Amount                string `xml:"Amount"`
	CurrencyCode          string `xml:"CurrencyCode"`
	CardholderPresentCode string `xml:"CardholderPresentCode"`
	MotoInd               string `xml:"MotoInd"`
}

// binTransaction, BIN sorgusu isteğidir.
type binTransaction struct {
	Type   string `xml:"Type"`
	Amount string `xml:"Amount"`
	BINInq binInq `xml:"BINInq"`
}

type binInq struct {
	// Group ve CardType için A: tüm gruplar, tüm kart tipleri.
	Group    string `xml:"Group"`
	CardType string `xml:"CardType"`
	BINNum   string `xml:"BINNum"`
}

// recurring, tekrarlayan ödeme planıdır.
type recurring struct {
	TotalPaymentNum   string `xml:"TotalPaymentNum"`
	FrequencyType     string `xml:"FrequencyType"`
	FrequencyInterval string `xml:"FrequencyInterval"`

	// Type için R: sabit tutarlı, G: değişken tutarlı.
	Type      string `xml:"Type"`
	StartDate string `xml:"StartDate"`
}

// formFields, 3D formunun imzaya giren alanlarıdır. İmza sabit bir
// sırada hesaplandığı için alanlar haritada değil struct'ta tutulur.
type formFields struct {
	SecurityLevel    string
	Mode             string
	APIVersion       string
	ProvUserID       string
	UserID           string
	MerchantID       string
	TerminalID       string
	TransactionType  string
	Amount           string
	CurrencyCode     string
	InstallmentCount string
	OrderID          string
	SuccessURL       string
	ErrorURL         string
	CustomerIP       string
	CardNumber       string
	CardExpireMonth  string
	CardExpireYear   string
	CardCVV2         string
}

// asMap, form alanlarını HTML formuna yazılacak hâle çevirir. Alan
// adları Garanti'nin beklediği küçük harfli adlardır.
func (f formFields) asMap(hash, subMerchantID string) map[string]string {
	fields := map[string]string{
		"secure3dsecuritylevel": f.SecurityLevel,
		"mode":                  f.Mode,
		"apiversion":            f.APIVersion,
		"terminalprovuserid":    f.ProvUserID,
		"terminaluserid":        f.UserID,
		"terminalmerchantid":    f.MerchantID,
		"terminalid":            f.TerminalID,
		"txntype":               f.TransactionType,
		"txnamount":             f.Amount,
		"txncurrencycode":       f.CurrencyCode,
		"txninstallmentcount":   f.InstallmentCount,
		"orderid":               f.OrderID,
		"successurl":            f.SuccessURL,
		"errorurl":              f.ErrorURL,
		"customeripaddress":     f.CustomerIP,
		"cardnumber":            f.CardNumber,
		"cardexpiredatemonth":   f.CardExpireMonth,
		"cardexpiredateyear":    f.CardExpireYear,
		"cardcvv2":              f.CardCVV2,
		"secure3dhash":          hash,
	}

	// 3D_PAY modelinde provizyonu banka form gönderiminden tamamladığı
	// için bayi kodu formda da gerekiyor. İmzadan sonra eklenmesi
	// güvenli: imza sabit bir alan listesi üzerinden hesaplanıyor.
	if subMerchantID != "" {
		fields["submerchantid"] = subMerchantID
	}

	return fields
}
