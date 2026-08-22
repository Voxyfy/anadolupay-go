package akbankpos

// Akbank POS istek gövdeleri.
//
// Gövde JSON'dur ve alanlar iç içe bloklara ayrılmıştır. İşlem türü
// gövdedeki txnCode alanıyla belirlenir, adresle değil.

type request struct {
	Terminal        terminal            `json:"terminal"`
	Version         string              `json:"version"`
	TxnCode         string              `json:"txnCode"`
	RequestDateTime string              `json:"requestDateTime"`
	RandomNumber    string              `json:"randomNumber"`
	Order           order               `json:"order"`
	Card            *card               `json:"card,omitempty"`
	Transaction     *transactionDetails `json:"transaction,omitempty"`
	SecureTxn       *secureTransaction  `json:"secureTransaction,omitempty"`
	Customer        *customer           `json:"customer,omitempty"`
	Recurring       *recurring          `json:"recurring,omitempty"`
}

type terminal struct {
	MerchantSafeID string `json:"merchantSafeId"`
	TerminalSafeID string `json:"terminalSafeId"`
}

type order struct {
	OrderID string `json:"orderId"`
}

type card struct {
	CardNumber string `json:"cardNumber"`
	CVV2       string `json:"cvv2"`
	ExpireDate string `json:"expireDate"`
}

type transactionDetails struct {
	Amount       string `json:"amount"`
	CurrencyCode int    `json:"currencyCode"`

	// MotoInd ve InstallCount yalnızca ödeme isteklerinde gönderilir;
	// iade ve iptalde alanlar hiç yer almaz.
	MotoInd      *int `json:"motoInd,omitempty"`
	InstallCount *int `json:"installCount,omitempty"`
}

type secureTransaction struct {
	SecureID      string `json:"secureId"`
	SecureEcomInd string `json:"secureEcomInd"`
	SecureData    string `json:"secureData"`
	SecureMd      string `json:"secureMd"`
}

type customer struct {
	IPAddress string `json:"ipAddress"`
}

type recurring struct {
	FrequencyInterval int    `json:"frequencyInterval"`
	FrequencyCycle    string `json:"frequencyCycle"`
	NumberOfPayments  int    `json:"numberOfPayments"`
}
