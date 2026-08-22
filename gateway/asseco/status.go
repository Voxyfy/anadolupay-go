package asseco

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
)

// orderStatusKeys, birleşik ORDERSTATUS alanında görünebilecek
// anahtarlardır.
var orderStatusKeys = []string{
	"ORD_ID",
	"CHARGE_TYPE_CD",
	"ORIG_TRANS_AMT",
	"CAPTURE_AMT",
	"TRANS_STAT",
	"AUTH_DTTM",
	"CAPTURE_DTTM",
	"AUTH_CODE",
}

// Status, sipariş durumunu sorgular.
//
// NestPay durumu doğrudan bir alanda değil, Extra düğümündeki
// ORDERSTATUS alanında bildirir ve bu alan kurulumdan kuruluma iki
// farklı biçimde gelir: ya tek harflik bir durum kodu, ya da
// "ORD_ID:… TRANS_STAT:… AUTH_CODE:…" biçiminde birleşik bir dizgi.
func (g *Gateway) Status(
	ctx context.Context,
	orderID string,
	_ map[string]any,
) (anadolupay.StatusResponse, error) {
	response, err := g.post(ctx, queryRequest{
		Name:     g.username,
		Password: g.password,
		ClientID: g.clientID,
		OrderID:  orderID,
		Extra:    &extra{OrderStatus: "QUERY"},
	})
	if err != nil {
		return anadolupay.StatusResponse{}, err
	}

	extraFields, _ := response["Extra"].(map[string]any)

	raw := driver.Pick(extraFields, "ORDERSTATUS")

	// Alanın birleşik olup olmadığı içeriğine değil biçimine göre
	// belirlenir: sipariş bulunamadığında birleşik alan gelir ama içi
	// boştur. Ham dizgiye düşülürse o boş şablon durum kodu sanılır.
	compound := strings.Contains(raw, ":")

	// Çözümlenen alanlar Extra'nın kendi alanlarıyla birleştirilir;
	// çakışmada Extra öncelikli. Böylece aramalar hem birleşik hem düz
	// gelen kurulumlarda çalışır.
	merged := parseOrderStatus(raw)
	for key, value := range extraFields {
		merged[key] = anadolupay.StringValue(value)
	}

	var code string

	if compound {
		code = pickFrom(merged, "TRANS_STAT", "ORD_STAT")
	} else {
		code = raw
		if code == "" {
			code = pickFrom(merged, "ORD_STAT", "TRANS_STAT")
		}
	}

	// Sipariş yoksa banka tüm alanları boş döndürür; ORDERSTATUS alanı
	// dolu görünse bile içi boştur.
	if code == "" {
		return anadolupay.StatusNotFound(orderID, response), nil
	}

	result := anadolupay.StatusResponse{
		Found:           true,
		Status:          anadolupay.MapNestPayStatus(code),
		OrderID:         orderID,
		PaymentID:       driver.Pick(response, "TransId"),
		TransactionTime: pickFrom(merged, "TRXDATE", "AUTH_DTTM"),
		ErrorMessage:    driver.Pick(response, "ErrMsg"),
		Raw:             response,
	}

	// Sorgu yanıtında maskeli kart Extra.PAN alanındadır; ödeme
	// yanıtlarındaki MaskedPan sorguda gelmez. Kart bankanın döndürdüğü
	// biçimde bırakılır — NestPay araya boşluk koyuyor
	// ("5571 13** **** 5575") ve sıkıştırmak veriyi uydurmak olurdu.
	result.MaskedCardNumber = pickFrom(merged, "PAN")
	if result.MaskedCardNumber == "" {
		result.MaskedCardNumber = driver.Pick(response, "MaskedPan")
	}

	if amount := statusAmount(merged, compound); amount != nil {
		result.Amount = amount
	}

	return result, nil
}

// statusAmount, sorgu yanıtındaki tutarı okur.
//
// Birleşik alandaki tutarlar kuruş cinsindendir; düz gelen
// Extra.ORIG_TRANS_AMT ise ondalıktır. Gerçek terminalde 100,00 TL'lik
// bir ödeme birleşik alanda ORIG_TRANS_AMT:10000 olarak döndü —
// ondalık sayılırsa tutar yüz kat büyük raporlanır.
func statusAmount(merged map[string]string, compound bool) *anadolupay.Money {
	if compound {
		value := pickFrom(merged, "ORIG_TRANS_AMT", "CAPTURE_AMT")
		if value == "" {
			return nil
		}

		minor, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return nil
		}

		amount := anadolupay.FromMinorUnits(minor, "TRY")

		return &amount
	}

	value := pickFrom(merged, "ORIG_TRANS_AMT")
	if value == "" {
		return nil
	}

	amount, err := anadolupay.ParseDecimal(value, "TRY")
	if err != nil {
		return nil
	}

	return &amount
}

// parseOrderStatus, birleşik ORDERSTATUS alanını ayrıştırır.
//
// Banka alanı şu biçimde döndürür:
//
//	ORD_ID:ODM-1 CHARGE_TYPE_CD:S ORIG_TRANS_AMT:10000 TRANS_STAT:A …
//
// Değerler boşluk içerebildiği için (tarihler) ayrıştırma bilinen
// anahtarların konumlarına göre yapılır: her anahtarın değeri, bir
// sonraki anahtarın başladığı yere kadar uzanır.
//
// Düzenli ifadeyle ileriye bakış (lookahead) kullanılmaz; Go'nun RE2
// motoru desteklemez.
func parseOrderStatus(value string) map[string]string {
	parsed := map[string]string{}

	if !strings.Contains(value, ":") {
		return parsed
	}

	type marker struct {
		key   string
		start int
		end   int
	}

	markers := make([]marker, 0, len(orderStatusKeys))

	for _, key := range orderStatusKeys {
		needle := key + ":"
		offset := 0

		for {
			index := strings.Index(value[offset:], needle)
			if index == -1 {
				break
			}

			absolute := offset + index

			// Anahtar bir sözcük başında olmalı; aksi hâlde "CAPTURE_AMT"
			// içindeki "AMT" gibi parçalar anahtar sanılır.
			if absolute == 0 || value[absolute-1] == ' ' || value[absolute-1] == '\t' {
				markers = append(markers, marker{
					key:   key,
					start: absolute,
					end:   absolute + len(needle),
				})
			}

			offset = absolute + len(needle)
		}
	}

	sort.Slice(markers, func(first, second int) bool {
		return markers[first].start < markers[second].start
	})

	for index, item := range markers {
		limit := len(value)
		if index+1 < len(markers) {
			limit = markers[index+1].start
		}

		if field := strings.TrimSpace(value[item.end:limit]); field != "" {
			parsed[item.key] = field
		}
	}

	return parsed
}

// pickFrom, çözümlenmiş alanlardan ilk dolu olanı döndürür.
func pickFrom(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(fields[key]); value != "" {
			return value
		}
	}

	return ""
}
