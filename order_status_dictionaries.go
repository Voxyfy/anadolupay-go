package anadolupay

// Sağlayıcı durum sözlükleri.
//
// Bu tabloların kaynağı paketin kodu değil, data/order-status.json
// dosyasıdır. Aynı dosya AnadoluPay'in PHP ve Node paketlerinde de
// birebir aynı içerikle taşınır: bir eşleme değiştiğinde üçünde
// birlikte değişmesi gerekir, çünkü aynı bankanın aynı kodu üç dilde
// farklı duruma eşlenirse sapma sessizce olur ve ödeme yolunda sessiz
// sapmanın bedeli, başarısız bir işlemin başarılı sanılmasıdır.
//
// Dosyanın kanonik hâli github.com/Voxyfy/anadolupay-data deposunda;
// paketlerdeki kopyalar oradan alınır. Buradaki tablonun o dosyadan
// ayrılması TestDurumSozlukleriVeriUygunlugu tarafından yakalanır.
//
// Tablolar dışa kapalıdır. Dışa açık bir map, tüketicinin çalışma
// zamanında durum eşlemesini değiştirmesine izin verirdi; ödeme
// yolunda bozulmuş bir eşlemenin sonucu, başarısız bir işlemin
// başarılı sanılmasıdır. Erişim aşağıdaki eşleme işlevleriyle sağlanır.

// nestPayStatuses, Asseco/NestPay ailesinin kodlarıdır (İş Bankası,
// Halkbank, Ziraat, Finansbank, TEB). Tek harfli kodlar kullanır.
var nestPayStatuses = map[string]OrderStatus{
	"A":    StatusPaid,
	"C":    StatusPaid,
	"S":    StatusPaid,
	"PN":   StatusPending,
	"CNCL": StatusCancelled,
	"V":    StatusCancelled,
	"D":    StatusFailed,
	"ERR":  StatusFailed,
}

// garantiStatuses, Garanti BBVA sipariş durumlarıdır. WAITINGPOSTAUTH
// ön provizyondur: tutar bloke edilmiş, tahsil edilmemiştir.
var garantiStatuses = map[string]OrderStatus{
	"APPROVED":        StatusPaid,
	"VOID":            StatusCancelled,
	"CANCELLED":       StatusCancelled,
	"REFUNDED":        StatusRefunded,
	"DECLINED":        StatusFailed,
	"ERROR":           StatusFailed,
	"WAITINGPOSTAUTH": StatusPreAuthorized,
}

// boaStatuses, Kuveyt Türk ve Vakıf Katılım kodlarıdır. 4 ve 5 kısmi ve
// tam iadeyi ayırır; ortak durum ikisinde de aynıdır.
var boaStatuses = map[string]OrderStatus{
	"1": StatusPaid,
	"4": StatusRefunded,
	"5": StatusRefunded,
	"6": StatusCancelled,
}

// toslaStatuses, Tosla (AkÖde) kodlarıdır.
var toslaStatuses = map[string]OrderStatus{
	"0": StatusFailed,
	"1": StatusPaid,
	"2": StatusCancelled,
	"3": StatusRefunded,
	"4": StatusRefunded,
	"5": StatusPreAuthorized,
}

// iyzicoStatuses, iyzico ödeme durumlarıdır.
var iyzicoStatuses = map[string]OrderStatus{
	"SUCCESS":          StatusPaid,
	"FAILURE":          StatusFailed,
	"INIT_THREEDS":     StatusPending,
	"CALLBACK_THREEDS": StatusPending,
	"CALLBACK_PECCO":   StatusPending,
	"BKM_POS_PENDING":  StatusPending,
}

// craftgateStatuses, Craftgate ödeme durumlarıdır. Craftgate iadeyi
// ödemenin durumunda değil ayrı bir iade kaydında tuttuğu için
// sözlükte "refunded" karşılığı yoktur.
var craftgateStatuses = map[string]OrderStatus{
	"SUCCESS":          StatusPaid,
	"FAILURE":          StatusFailed,
	"INIT_THREEDS":     StatusPending,
	"CALLBACK_THREEDS": StatusPending,
	"WAITING":          StatusPending,
}

// mokaStatuses, Moka United PaymentStatus kodlarıdır.
//
// Bu kod tek başına yeterli değildir: işlemin başarılı olup olmadığını
// TrxStatus söyler ve sürücü önce onu kontrol eder. Buradaki eşleme
// yalnızca işlemin hangi aşamada olduğunu anlatır.
var mokaStatuses = map[string]OrderStatus{
	"0": StatusPending,
	"1": StatusPreAuthorized,
	"2": StatusPaid,
	"3": StatusCancelled,
	"4": StatusRefunded,
}

// paratikaStatuses, Paratika transactionStatus kodlarıdır.
//
// MR (manuel inceleme) kasıtlı olarak pending'dir: işlem henüz
// sonuçlanmamıştır, başarılı da başarısız da sayılamaz.
var paratikaStatuses = map[string]OrderStatus{
	"AP": StatusPaid,
	"FA": StatusFailed,
	"VD": StatusCancelled,
	"CA": StatusCancelled,
	"IP": StatusPending,
	"MR": StatusPending,
}

// statusDictionaries, sözlükleri paylaşılan veri katmanındaki adlarıyla
// eşler. Uygunluk testi bu harita üzerinden gezer.
var statusDictionaries = map[string]map[string]OrderStatus{
	"NESTPAY":   nestPayStatuses,
	"GARANTI":   garantiStatuses,
	"BOA":       boaStatuses,
	"TOSLA":     toslaStatuses,
	"IYZICO":    iyzicoStatuses,
	"CRAFTGATE": craftgateStatuses,
	"MOKA":      mokaStatuses,
	"PARATIKA":  paratikaStatuses,
}

// omittedDictionaries, paylaşılan veride bulunup bu paketin bilinçli
// olarak taşımadığı sözlüklerdir. Gerekçesiz atlama olmasın diye liste
// açık tutulur; uygunluk testi burada yazılı olmayan bir eksiği hata
// sayar.
var omittedDictionaries = map[string]string{
	"PARAM": "Param TMSF kayyımlığında ve sanal POS altyapısı fiilen kapalı; " +
		"param sürücüsü bu pakete taşınmadı.",
	"AKBANK": "Akbank POS durum sorgusu ucu sunmuyor, dolayısıyla sürücü " +
		"StatusQuerier uygulamayacak; sözlüğü tüketen bir yol yok.",
}

// MapNestPayStatus, NestPay ailesinin durum kodunu ortak duruma çevirir.
func MapNestPayStatus(code string) OrderStatus { return MapStatus(code, nestPayStatuses) }

// MapGarantiStatus, Garanti BBVA durum kodunu ortak duruma çevirir.
func MapGarantiStatus(code string) OrderStatus { return MapStatus(code, garantiStatuses) }

// MapBoaStatus, Kuveyt Türk ve Vakıf Katılım durum kodunu ortak duruma
// çevirir.
func MapBoaStatus(code string) OrderStatus { return MapStatus(code, boaStatuses) }

// MapToslaStatus, Tosla durum kodunu ortak duruma çevirir.
func MapToslaStatus(code string) OrderStatus { return MapStatus(code, toslaStatuses) }

// MapIyzicoStatus, iyzico durum kodunu ortak duruma çevirir.
func MapIyzicoStatus(code string) OrderStatus { return MapStatus(code, iyzicoStatuses) }

// MapCraftgateStatus, Craftgate durum kodunu ortak duruma çevirir.
func MapCraftgateStatus(code string) OrderStatus { return MapStatus(code, craftgateStatuses) }

// MapMokaStatus, Moka PaymentStatus kodunu ortak duruma çevirir.
func MapMokaStatus(code string) OrderStatus { return MapStatus(code, mokaStatuses) }

// MapParatikaStatus, Paratika transactionStatus kodunu ortak duruma
// çevirir.
func MapParatikaStatus(code string) OrderStatus { return MapStatus(code, paratikaStatuses) }
