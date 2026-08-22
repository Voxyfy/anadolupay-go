package anadolupay

import (
	"sort"
	"sync"
)

// Factory, bir sürücü örneği üretir. Kurulum hatası (eksik kimlik
// bilgisi, geçersiz uç adresi) döndürebilir.
type Factory func() (Gateway, error)

// Config, [New] için yapılandırmadır.
type Config struct {
	// Drivers, sürücü adını fabrikasına eşler.
	//
	// PHP paketindeki config('anadolupay.drivers') ile
	// config('anadolupay.banks') ikilisinin yerini burada tek bir harita
	// alır: banka hazır ayarları da dahil olmak üzere her sürücü bir
	// fabrikadır. Bu, framework'e bağımlılığı ortadan kaldırır —
	// çağıran taraf hangi sürücüyü nasıl kuracağını kendisi bilir.
	Drivers map[string]Factory

	// Order, [Client.OrderID] ile üretilen sipariş numarasının
	// seçenekleridir. Verilmezse ortam değişkenlerine düşülür.
	Order []OrderNumberOption
}

// Client, ödeme sürücülerini yönetir.
//
// Sürücüler ilk istendiğinde üretilir ve önbelleğe alınır. Önbellek
// kilitle korunur: Go'da aynı Client'a birden fazla goroutine'den
// erişilmesi olağandır (her HTTP isteği ayrı bir goroutine'dir) ve
// kilitsiz bir harita eşzamanlı yazımda programı düşürür. PHP ve Node
// sürümlerinde bu koruma gerekmiyordu.
//
// Client eşzamanlı kullanıma uygundur.
type Client struct {
	drivers map[string]Factory
	order   []OrderNumberOption

	mu       sync.Mutex
	resolved map[string]Gateway
}

// New, verilen yapılandırmadan bir istemci üretir.
//
//	client := anadolupay.New(anadolupay.Config{
//		Drivers: map[string]anadolupay.Factory{
//			"fake": func() (anadolupay.Gateway, error) { return fake.New(), nil },
//		},
//	})
//
//	gateway, err := client.Driver("fake")
func New(config Config) *Client {
	// Haritanın ve dilimin kopyası alınır: çağıran taraf
	// yapılandırmayı sonradan değiştirdiğinde istemcinin davranışı
	// çalışma ortasında değişmesin.
	drivers := make(map[string]Factory, len(config.Drivers))
	for name, factory := range config.Drivers {
		drivers[name] = factory
	}

	order := make([]OrderNumberOption, len(config.Order))
	copy(order, config.Order)

	return &Client{
		drivers:  drivers,
		order:    order,
		resolved: make(map[string]Gateway, len(drivers)),
	}
}

// Driver, adı verilen sürücüyü döndürür. İlk çağrıda üretir, sonraki
// çağrılarda önbellekten verir.
//
// Sürücünün [Gateway] sözleşmesine uyduğunu tip sistemi garanti eder;
// PHP ve Node sürümlerindeki çalışma zamanı arayüz denetimi burada
// gereksizdir.
func (c *Client) Driver(name string) (Gateway, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if gateway, ok := c.resolved[name]; ok {
		return gateway, nil
	}

	factory, ok := c.drivers[name]
	if !ok {
		return nil, DriverNotFoundError(name, c.availableLocked())
	}

	gateway, err := factory()
	if err != nil {
		return nil, err
	}

	if gateway == nil {
		return nil, PaymentFailedError(
			"sürücü fabrikası boş geçit döndürdü: "+name,
			map[string]any{"driver": name},
		)
	}

	c.resolved[name] = gateway

	return gateway, nil
}

// OrderID, yeni bir sipariş numarası üretir (örn. "ODM-4KX9AB2Q7T").
//
// Numara ödeme başlatılmadan önce gerekebilir: geri dönüş adresine ve
// satıcının kendi sipariş kaydına aynı değerin yazılması gerekir,
// dolayısıyla üretimin [CreatePaymentData.WithDefaults] içinde kalması
// her zaman yeterli olmaz.
func (c *Client) OrderID() (string, error) {
	return MakeOrderNumber(c.order...)
}

// Available, yapılandırılmış tüm sürücü adlarını sıralı döndürür.
func (c *Client) Available() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.availableLocked()
}

// availableLocked, kilidin çağıran tarafından alındığını varsayar.
func (c *Client) availableLocked() []string {
	names := make([]string, 0, len(c.drivers))
	for name := range c.drivers {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}
