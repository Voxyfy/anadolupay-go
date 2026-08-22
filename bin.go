package anadolupay

// Kart tipleri. BIN sorgusunun döndürdüğü Type alanı bu değerlerden
// birine eşlenir.
const (
	CardTypeCredit  = "credit"
	CardTypeDebit   = "debit"
	CardTypePrepaid = "prepaid"
)

// BinResponse, BIN sorgusunun sonucudur.
//
// Kart numarasının ilk 6-8 hanesi (BIN) kartı çıkaran bankayı, markayı
// ve tipini belirler. Sorguya kart numarasının tamamı gönderilmemelidir.
type BinResponse struct {
	// Found, BIN'in tanınıp tanınmadığını bildirir.
	Found bool

	BankName string

	// Brand, kart markasıdır (visa, mastercard, troy, amex).
	Brand string

	// Type, kart tipidir; bkz. [CardTypeCredit] ve diğerleri.
	Type string

	// Commercial, kartın ticari (kurumsal) olup olmadığını bildirir.
	// nil, sağlayıcının bu bilgiyi vermediği anlamına gelir — ticari
	// olmadığı anlamına gelmez.
	Commercial *bool

	// Domestic, kartın yurt içi olup olmadığını bildirir. nil,
	// bilinmediği anlamına gelir.
	Domestic *bool

	// Raw, sağlayıcının ham yanıtıdır.
	Raw map[string]any
}

// BinNotFound, tanınmayan BIN için yanıt üretir.
func BinNotFound(raw map[string]any) BinResponse {
	return BinResponse{Found: false, Raw: raw}
}

func (r BinResponse) IsCredit() bool { return r.Type == CardTypeCredit }

func (r BinResponse) IsDebit() bool { return r.Type == CardTypeDebit }
