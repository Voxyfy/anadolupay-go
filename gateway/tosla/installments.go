package tosla

import (
	"context"
	"strconv"
	"strings"

	"github.com/Voxyfy/anadolupay-go"
	"github.com/Voxyfy/anadolupay-go/internal/driver"
)

// InstallmentOptions, taksit seçeneklerini sorgular.
//
// Tosla bu bilgiyi iki ayrı uçtan iki ayrı biçimde veriyor ve hangisinin
// kullanılacağını BIN'in verilip verilmemesi belirler:
//
//   - BIN verilirse karta özel komisyon oranları döner, tutar dönmez.
//   - BIN verilmezse taksit başına hesaplanmış tutarlar döner, oran dönmez.
//
// Bu yüzden dönen seçeneklerde ya tutar ya oran dolu olur, ikisi birden
// değil.
func (g *Gateway) InstallmentOptions(
	ctx context.Context,
	amount anadolupay.Money,
	bin string,
) ([]anadolupay.InstallmentOption, error) {
	request := g.baseRequest()

	if bin != "" {
		binNumber, err := strconv.Atoi(binPrefix(bin))
		if err != nil {
			return nil, anadolupay.PaymentFailedError(
				"Tosla taksit sorgusu için geçersiz BIN: "+bin,
				map[string]any{"driver": driverName, "bin": bin},
			)
		}

		request["bin"] = binNumber

		response, err := g.post(ctx, "/GetCommissionAndInstallmentInfo", request)
		if err != nil {
			return nil, err
		}

		return mapCommissionRates(response), nil
	}

	request["amount"] = amount.MinorUnits()

	response, err := g.post(ctx, "/GetInstallmentOptions", request)
	if err != nil {
		return nil, err
	}

	return mapInstallmentAmounts(response, amount), nil
}

// mapInstallmentAmounts, GetInstallmentOptions yanıtını eşler: taksit
// sayısı ve karşılık gelen toplam tutar (kuruş, komisyon dâhil).
func mapInstallmentAmounts(
	response map[string]any,
	amount anadolupay.Money,
) []anadolupay.InstallmentOption {
	rows, _ := response["InstallmentOptions"].([]any)

	options := make([]anadolupay.InstallmentOption, 0, len(rows))

	for _, row := range rows {
		record, ok := row.(map[string]any)
		if !ok {
			continue
		}

		count, err := strconv.Atoi(driver.Pick(record, "Installment"))
		if err != nil || count < 1 {
			continue
		}

		option := anadolupay.InstallmentOption{
			Count: count,
			Raw:   record,
		}

		if total, err := strconv.ParseInt(driver.Pick(record, "Amount"), 10, 64); err == nil {
			money := amount.WithAmount(total)
			option.TotalPrice = &money
		}

		options = append(options, option)
	}

	return options
}

// mapCommissionRates, GetCommissionAndInstallmentInfo yanıtını eşler.
//
// Oranlar InstallmentRate altında T2, T3… anahtarlarıyla gelir;
// anahtarın sayısal kısmı taksit sayısıdır.
func mapCommissionRates(response map[string]any) []anadolupay.InstallmentOption {
	packages, _ := response["CommissionPackages"].([]any)
	bankName := driver.Pick(response, "BankName")

	options := make([]anadolupay.InstallmentOption, 0, len(packages))

	for _, item := range packages {
		record, ok := item.(map[string]any)
		if !ok {
			continue
		}

		rates, ok := record["InstallmentRate"].(map[string]any)
		if !ok {
			continue
		}

		for key, value := range rates {
			count, err := strconv.Atoi(strings.TrimLeft(key, "Tt"))
			if err != nil || count < 1 {
				continue
			}

			rateRecord, ok := value.(map[string]any)
			if !ok {
				continue
			}

			option := anadolupay.InstallmentOption{
				Count:    count,
				BankName: bankName,
				Raw:      rateRecord,
			}

			if rate, err := strconv.ParseFloat(driver.Pick(rateRecord, "Rate"), 64); err == nil {
				option.CommissionRate = &rate
			}

			options = append(options, option)
		}
	}

	return options
}

// binPrefix, BIN'in Tosla'nın beklediği ilk altı hanesini döndürür.
func binPrefix(bin string) string {
	if len(bin) > 6 {
		return bin[:6]
	}

	return bin
}
