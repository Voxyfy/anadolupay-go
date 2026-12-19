// Package transport, sürücülerin paylaştığı HTTP taşıma katmanıdır.
//
// Paket internal altındadır. Tüketiciye açılmaz, dolayısıyla API
// taahhüdü doğurmaz ve sürücüler eklendikçe serbestçe değişebilir.
//
// Burada toplanmasının nedeni hata sınıflandırmasıdır. Bir bankayla
// konuşurken "bağlanamadım" ile "yanıt vermedi" arasındaki ayrım
// kurtarma davranışını belirler ve bu ayrımı her sürücüde yeniden
// yazmak, birinde yanlış yazılması demektir.
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/bankxml"
	"github.com/Voxyfy/anadolupay-go/internal/charset"
)

// maxResponseBytes, okunacak yanıt gövdesinin üst sınırıdır. Sınırsız
// okumak, hatalı davranan bir ucun belleği tüketmesine izin verir.
const maxResponseBytes = 8 << 20 // 8 MiB

// DefaultTimeout, istek zaman aşımının varsayılanıdır.
//
// Zaman aşımının var olması zorunlu. Yanıt vermeyen bir ucu süresiz
// beklemek isteği tutan goroutine'i ve bağlantıyı kilitler. Süre
// bilinçli olarak uzun. Ödeme uçları yavaş olabilir ve erken kesmek
// sonucu belirsiz bırakır.
const DefaultTimeout = 30 * time.Second

// Client, bir sağlayıcının ucuna istek atar. Eşzamanlı kullanıma
// uygundur.
type Client struct {
	// Driver, hata bağlamlarında ve günlüklerde görünen sürücü adıdır.
	Driver string

	// BaseURL, isteklerin önüne eklenen kök adrestir.
	BaseURL string

	// Timeout sıfır ya da negatifse [DefaultTimeout] kullanılır.
	Timeout time.Duration

	// HTTPClient verilmezse http.DefaultClient kullanılır.
	HTTPClient *http.Client

	// Logger verilirse istek ve yanıt gövdeleri hassas veri
	// temizlendikten sonra Debug seviyesinde kaydedilir.
	Logger *slog.Logger

	// Encoding, gövdelerin karakter kodlamasıdır ve yalnızca günlüğe
	// yazarken kullanılır. Boş bırakılırsa UTF-8 kabul edilir.
	//
	// Ayrıca belirtilmesi gerekiyor çünkü ISO-8859-9 gövdeyi UTF-8
	// varsayarak günlüğe yazmak Türkçe karakterleri okunamaz hâle
	// getirir ve günlüğün varlık nedeni tam olarak o gövdeyi
	// okuyabilmektir.
	Encoding string
}

// PostJSON, JSON gövdeli bir istek gönderir ve yanıtı kayıt olarak
// çözer.
//
// Gövde hazır bayt dizisi olarak alınır, burada yeniden kodlanmaz.
// İmza gövdenin gönderilen hâli üzerinden hesaplanan sürücülerde
// (iyzico gibi) yeniden kodlamak imzayı sessizce bozar.
func (c *Client) PostJSON(
	ctx context.Context,
	path string,
	body []byte,
	header http.Header,
) (map[string]any, error) {
	return c.post(ctx, path, body, "application/json", header)
}

// PostXML, XML gövdeli bir istek gönderir ve yanıtı kayıt olarak çözer.
//
// Gövde hazır bayt dizisi olarak alınır. ISO-8859-9 isteyen bankalarda
// gövdenin dizgi olarak taşınıp burada yeniden kodlanması Türkçe
// karakterleri bozar.
func (c *Client) PostXML(
	ctx context.Context,
	path string,
	body []byte,
	header http.Header,
) (map[string]any, error) {
	contentType := "application/xml"
	if encoding := strings.TrimSpace(c.Encoding); encoding != "" {
		contentType += "; charset=" + strings.ToLower(encoding)
	}

	status, raw, err := c.Send(ctx, path, body, contentType, header)
	if err != nil {
		return nil, err
	}

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, c.logBody(raw), nil)
	}

	return bankxml.Decode(raw, c.Encoding)
}

// PostXMLRaw, XML gövdeli bir istek gönderir ve yanıtı çözümlemeden,
// kodlaması açılmış metin olarak döndürür.
//
// BOA tabanlı bankalar (Kuveyt Türk, Vakıf Katılım) 3D adımında form
// alanları değil, doğrudan tarayıcıya basılacak bir HTML sayfası
// döndürüyor. O sayfa XML olarak çözümlenemez.
func (c *Client) PostXMLRaw(
	ctx context.Context,
	path string,
	body []byte,
	header http.Header,
) (string, error) {
	contentType := "application/xml"
	if encoding := strings.TrimSpace(c.Encoding); encoding != "" {
		contentType += "; charset=" + strings.ToLower(encoding)
	}

	status, raw, err := c.Send(ctx, path, body, contentType, header)
	if err != nil {
		return "", err
	}

	if status < 200 || status > 299 {
		return "", anadolupay.UnexpectedStatus(c.Driver, path, status, c.logBody(raw), nil)
	}

	return charset.Decode(raw, c.Encoding), nil
}

// PostXMLField, XML'i tek bir form alanının içinde gönderir.
//
// PosNet ve InterPos gibi bankalar gövdeyi böyle bekler. Alan değeri
// net/url ile değil bayt güvenli biçimde kodlanır. Aksi hâlde Latin-5
// baytları UTF-8'e çevrilip bozulur.
func (c *Client) PostXMLField(
	ctx context.Context,
	path string,
	field string,
	document []byte,
	header http.Header,
) (map[string]any, error) {
	body := []byte(field + "=" + bankxml.PercentEncodeBytes(document))

	// Yüzde-kodlanmış XML içinde etiket ve kart desenleri yakalanamadığı
	// için loglama kodlanmamış XML üzerinden temizlenerek yapılır.
	logSource := field + "=" + charset.Decode(document, c.Encoding)

	status, raw, err := c.sendMethodWithLog(
		ctx,
		http.MethodPost,
		path,
		body,
		"application/x-www-form-urlencoded",
		header,
		logSource,
	)
	if err != nil {
		return nil, err
	}

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, c.logBody(raw), nil)
	}

	return bankxml.Decode(raw, c.Encoding)
}

// PostFormXML, form kodlu bir istek gönderir ama yanıtı XML olarak
// çözer.
//
// PayFlex gibi bazı bankalar isteği form alanları içinde alıp yanıtı XML
// döndürüyor. İstek ve yanıt biçimlerinin aynı olması gerekmiyor.
func (c *Client) PostFormXML(
	ctx context.Context,
	path string,
	fields map[string]string,
) (map[string]any, error) {
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}

	status, raw, err := c.Send(
		ctx,
		path,
		[]byte(values.Encode()),
		"application/x-www-form-urlencoded",
		nil,
	)
	if err != nil {
		return nil, err
	}

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, c.logBody(raw), nil)
	}

	return bankxml.Decode(raw, c.Encoding)
}

// PostForm, form kodlu bir istek gönderir ve yanıtı kayıt olarak çözer.
//
// Alanlar url.Values ile kodlandığı için ada göre sıralı gider. Sıranın
// önemli olduğu tek yer imzadır ve imza sürücüde alan alan
// hesaplandığından buradaki sıra imzayı etkilemez.
func (c *Client) PostForm(
	ctx context.Context,
	path string,
	fields map[string]string,
) (map[string]any, error) {
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}

	return c.post(
		ctx,
		path,
		[]byte(values.Encode()),
		"application/x-www-form-urlencoded",
		nil,
	)
}

// PostFormAuto, form kodlu bir istek gönderir ve yanıtı biçimine göre
// çözer.
//
// Bazı bankalar aynı uçtan duruma göre JSON ya da XML döndürüyor.
// Hangisinin geleceğini istek belirlemiyor. Biçimi gövdenin ilk
// karakterinden anlamak, yanlış çözümleyiciye verip yanıtı tamamen
// kaybetmekten iyidir.
func (c *Client) PostFormAuto(
	ctx context.Context,
	path string,
	fields map[string]string,
) (map[string]any, error) {
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}

	status, raw, err := c.Send(
		ctx,
		path,
		[]byte(values.Encode()),
		"application/x-www-form-urlencoded",
		nil,
	)
	if err != nil {
		return nil, err
	}

	scrubbed := c.logBody(raw)

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, scrubbed, nil)
	}

	trimmed := bytes.TrimLeft(raw, " \t\r\n\ufeff")

	switch {
	case len(trimmed) == 0:
		return nil, anadolupay.UnreadableBody(c.Driver, path, scrubbed, nil)

	case trimmed[0] == '{' || trimmed[0] == '[':
		var decoded map[string]any
		if err := json.Unmarshal(trimmed, &decoded); err != nil || decoded == nil {
			return nil, anadolupay.UnreadableBody(c.Driver, path, scrubbed, nil)
		}

		return decoded, nil

	case trimmed[0] == '<':
		return bankxml.Decode(raw, c.Encoding)

	default:
		return nil, anadolupay.UnreadableBody(c.Driver, path, scrubbed, nil)
	}
}

func (c *Client) post(
	ctx context.Context,
	path string,
	body []byte,
	contentType string,
	header http.Header,
) (map[string]any, error) {
	status, raw, err := c.Send(ctx, path, body, contentType, header)
	if err != nil {
		return nil, err
	}

	scrubbed := c.logBody(raw)

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, scrubbed, nil)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded == nil {
		return nil, anadolupay.UnreadableBody(c.Driver, path, scrubbed, nil)
	}

	return decoded, nil
}

// Send, isteği gönderir ve durum kodu ile ham gövdeyi döndürür. Yanıtı
// çözümlemeyen sürücüler (hazır HTML sayfası dönen uçlar) bunu
// doğrudan kullanır.
func (c *Client) Send(
	ctx context.Context,
	path string,
	body []byte,
	contentType string,
	header http.Header,
) (int, []byte, error) {
	return c.sendMethod(ctx, http.MethodPost, path, body, contentType, header)
}

// Get, GET isteği gönderir ve durum kodu ile ham gövdeyi döndürür.
func (c *Client) Get(
	ctx context.Context,
	path string,
	header http.Header,
) (int, []byte, error) {
	return c.sendMethod(ctx, http.MethodGet, path, nil, "", header)
}

// GetJSON, GET isteği gönderir ve yanıtı kayıt olarak çözer.
//
// Ödeme uçlarının neredeyse tamamı POST'tur. Raporlama, BIN ve taksit
// sorgusu gibi okuma uçlarında GET kullanan sağlayıcılar için gerekiyor
// (Craftgate). Sorgu dizgisi path içinde taşınır. Bazı sağlayıcılar
// imzayı yolun sorgu dizgisiyle birlikte hâli üzerinden hesaplıyor ve
// dizgiyi burada yeniden kurmak imzayı sessizce bozar.
func (c *Client) GetJSON(
	ctx context.Context,
	path string,
	header http.Header,
) (map[string]any, error) {
	status, raw, err := c.sendMethod(ctx, http.MethodGet, path, nil, "", header)
	if err != nil {
		return nil, err
	}

	scrubbed := c.logBody(raw)

	if status < 200 || status > 299 {
		return nil, anadolupay.UnexpectedStatus(c.Driver, path, status, scrubbed, nil)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded == nil {
		return nil, anadolupay.UnreadableBody(c.Driver, path, scrubbed, nil)
	}

	return decoded, nil
}

func (c *Client) sendMethod(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	contentType string,
	header http.Header,
) (int, []byte, error) {
	return c.sendMethodWithLog(ctx, method, path, body, contentType, header, "")
}

func (c *Client) sendMethodWithLog(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	contentType string,
	header http.Header,
	logSource string,
) (int, []byte, error) {
	logged := c.logBody(body)
	if logSource != "" {
		logged = anadolupay.ScrubBody(logSource)
	}

	c.debug("AnadoluPay isteği",
		slog.String("driver", c.Driver),
		slog.String("path", path),
		slog.String("body", logged),
	)

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Gövdesi olmayan isteklerde okuyucu verilmez. Boş bir okuyucu
	// Content-Length 0 başlığı ekler ve bazı sağlayıcılar GET
	// isteğinde bunu reddediyor.
	var payload io.Reader
	if len(body) > 0 {
		payload = bytes.NewReader(body)
	}

	request, err := http.NewRequestWithContext(
		requestCtx,
		method,
		strings.TrimRight(c.BaseURL, "/")+path,
		payload,
	)
	if err != nil {
		return 0, nil, anadolupay.PaymentFailedError(
			c.Driver+" isteği kurulamadı: "+err.Error(),
			map[string]any{"driver": c.Driver, "path": path},
		)
	}

	for key, values := range header {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}

	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	if request.Header.Get("Accept") == "" {
		request.Header.Set("Accept", "application/json")
	}

	startedAt := time.Now()

	response, err := c.httpClient().Do(request)
	if err != nil {
		return 0, nil, c.transportError(ctx, path, timeout, err)
	}

	defer func() {
		// Gövde sonuna kadar okunup kapatılmazsa bağlantı havuza geri
		// dönmez ve her istek yeni bağlantı açar.
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}()

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, anadolupay.UnreadableBody(c.Driver, path, "", map[string]any{
			"reason_detail": err.Error(),
		})
	}

	c.debug("AnadoluPay yanıtı",
		slog.String("driver", c.Driver),
		slog.String("path", path),
		slog.Int("status", response.StatusCode),
		slog.Duration("duration", time.Since(startedAt)),
		slog.String("body", c.logBody(raw)),
	)

	return response.StatusCode, raw, nil
}

// transportError, taşıma hatasını sınıflandırır.
//
// Ayrım kurtarma davranışını belirler. Bağlantı hiç kurulmadıysa
// yeniden denemek güvenlidir, zaman aşımında ise isteğin işlenip
// işlenmediği bilinmez ve durum sorgusu gerekir.
func (c *Client) transportError(ctx context.Context, path string, timeout time.Duration, err error) error {
	// Çağıranın kendi context'i iptal edildiyse bu bizim
	// sınıflandırdığımız bir hata değil. Olduğu gibi iletilir.
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return err
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return anadolupay.TimedOut(c.Driver, path, timeout, nil, err)
	}

	return anadolupay.ConnectionFailed(c.Driver, path, nil, err)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}

	return http.DefaultClient
}

// logBody, gövdeyi günlüğe yazılabilir hâle getirir. Kodlaması çözülür
// ve hassas veri temizlenir.
func (c *Client) logBody(body []byte) string {
	return anadolupay.ScrubBody(charset.Decode(body, c.Encoding))
}

func (c *Client) debug(message string, attrs ...any) {
	if c.Logger == nil {
		return
	}

	c.Logger.Debug(message, attrs...)
}
