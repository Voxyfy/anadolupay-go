package iyzico

import (
	"strings"

	"github.com/Voxyfy/anadolupay-go"
)

// callbackStatus, 3DS dönüşünün normalleştirilmiş hâlidir.
type callbackStatus struct {
	Success          bool
	PaymentID        string
	ConversationID   string
	ConversationData string
	MdStatus         string
}

// initializePayload, 3DS başlatma isteğinin gövdesini kurar.
//
// iyzico alanların çoğunu zorunlu tutar ve boş gönderilenleri reddeder.
// Bu yüzden müşteri kaydında bulunmayan alanlar için yer tutucu
// değerler kullanılır. Yer tutucular ödemenin geçmesini sağlar ama
// sahtecilik değerlendirmesini zayıflatır. Gerçek müşteri bilgisi
// varsa geçirilmelidir.
func initializePayload(data anadolupay.CreatePaymentData, callbackURL string) (map[string]any, error) {
	card, err := data.ResolvedCard()
	if err != nil {
		return nil, err
	}

	if card == nil {
		return nil, anadolupay.PaymentFailedError(
			"3DS başlatma için kart bilgileri gereklidir",
			map[string]any{"driver": driverName, "orderId": data.OrderID},
		)
	}

	customer := data.Customer

	fullName := strings.TrimSpace(anadolupay.MapString(customer, "name"))
	explicitSurname := strings.TrimSpace(anadolupay.MapString(customer, "surname"))
	nameParts := strings.Fields(fullName)

	firstName := "Customer"
	if len(nameParts) > 0 {
		firstName = nameParts[0]
	}

	lastName := explicitSurname
	if lastName == "" {
		if len(nameParts) > 1 {
			lastName = nameParts[1]
		} else {
			lastName = "Unknown"
		}
	}

	contactName := fullName
	if contactName == "" {
		contactName = "Customer"
	}

	cardHolder := card.HolderName
	if cardHolder == "" {
		cardHolder = contactName
	}

	price := data.Amount.NaturalString()

	return map[string]any{
		"locale":         pick(customer, "locale", "tr"),
		"price":          price,
		"paidPrice":      price,
		"currency":       data.Amount.Currency(),
		"installment":    data.Installments(),
		"conversationId": data.OrderID,
		"basketId":       data.OrderID,
		"paymentChannel": pick(customer, "paymentChannel", "WEB"),
		"paymentGroup":   pick(customer, "paymentGroup", "PRODUCT"),
		"callbackUrl":    callbackURL,
		"paymentCard": map[string]any{
			"cardHolderName": cardHolder,
			"cardNumber":     card.Number,
			// iyzico son kullanma yılını dört haneli bekler.
			"expireYear":  card.ExpireYearLong(),
			"expireMonth": card.ExpireMonth,
			"cvc":         card.CVV,
		},
		"buyer": map[string]any{
			"id":                  pick(customer, "id", data.OrderID),
			"name":                firstName,
			"surname":             lastName,
			"email":               pick(customer, "email", "unknown@example.com"),
			"gsmNumber":           pickAny(customer, []string{"gsmNumber", "phone"}, "+900000000000"),
			"identityNumber":      pick(customer, "identityNumber", "11111111111"),
			"registrationAddress": pick(customer, "address", "Unknown"),
			"ip":                  data.ClientIP(),
			"city":                pick(customer, "city", "Istanbul"),
			"country":             pick(customer, "country", "Turkey"),
			"zipCode":             pick(customer, "zipCode", "00000"),
		},
		"shippingAddress": map[string]any{
			"contactName": contactName,
			"city":        pickAny(customer, []string{"shipping_city", "city"}, "Istanbul"),
			"country":     pickAny(customer, []string{"shipping_country", "country"}, "Turkey"),
			"address":     pickAny(customer, []string{"shipping_address", "address"}, "Unknown"),
			"zipCode":     pickAny(customer, []string{"shipping_zip", "zipCode"}, "00000"),
		},
		"billingAddress": map[string]any{
			"contactName": contactName,
			"city":        pickAny(customer, []string{"billing_city", "city"}, "Istanbul"),
			"country":     pickAny(customer, []string{"billing_country", "country"}, "Turkey"),
			"address":     pickAny(customer, []string{"billing_address", "address"}, "Unknown"),
			"zipCode":     pickAny(customer, []string{"billing_zip", "zipCode"}, "00000"),
		},
		"basketItems": []any{
			map[string]any{
				"id":        data.OrderID,
				"name":      "Order " + data.OrderID,
				"category1": "Payment",
				"itemType":  "VIRTUAL",
				"price":     price,
			},
		},
	}, nil
}

// normalizeCallbackStatus, 3DS dönüşünü normalleştirir.
//
// Başarı için iki koşul birlikte aranır. status "success" olmalı ve
// mdStatus "1" olmalı. mdStatus'un tek başına yeterli sayılması,
// doğrulamanın atlandığı akışların (mdStatus 2, 3, 4) başarılı
// sanılmasına yol açar.
func normalizeCallbackStatus(payload map[string]any) callbackStatus {
	status := strings.ToLower(anadolupay.MapString(payload, "status"))
	mdStatus := anadolupay.MapString(payload, "mdStatus")

	return callbackStatus{
		Success:          status == "success" && mdStatus == "1",
		PaymentID:        anadolupay.MapString(payload, "paymentId"),
		ConversationID:   anadolupay.MapString(payload, "conversationId"),
		ConversationData: anadolupay.MapString(payload, "conversationData"),
		MdStatus:         mdStatus,
	}
}

// authPayload, 3DS provizyon isteğinin gövdesini kurar.
func authPayload(paymentID, conversationData string) map[string]any {
	payload := map[string]any{"paymentId": paymentID}

	if conversationData != "" {
		payload["conversationData"] = conversationData
	}

	return payload
}

// pick, müşteri kaydından alanı okur. Boşsa yer tutucuya düşer.
func pick(record map[string]any, key, fallback string) string {
	if value := anadolupay.MapString(record, key); value != "" {
		return value
	}

	return fallback
}

// pickAny, sırayla denenen alanlardan ilk dolu olanı döndürür. Hiçbiri
// yoksa yer tutucuya düşer.
func pickAny(record map[string]any, keys []string, fallback string) string {
	for _, key := range keys {
		if value := anadolupay.MapString(record, key); value != "" {
			return value
		}
	}

	return fallback
}

// compact, boş değerleri gövdeden atar. iyzico bazı alanları boş
// gönderildiğinde reddeder. Hiç göndermemek doğru davranıştır.
func compact(record map[string]any) map[string]any {
	compacted := make(map[string]any, len(record))

	for key, value := range record {
		if value == nil {
			continue
		}

		if text, ok := value.(string); ok && text == "" {
			continue
		}

		compacted[key] = value
	}

	return compacted
}
