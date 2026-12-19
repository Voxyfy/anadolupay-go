package paratika

import (
	"context"
	"net/url"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM2Auth3DTokenSilininceBasariDonmez(t *testing.T) {
	gateway, records := stub(t, func(url.Values) map[string]any {
		return map[string]any{"responseCode": "99", "errorMsg": "Declined"}
	})

	payload := callback(map[string]string{
		"responseCode":      approved,
		"merchantPaymentId": "ODMTEST1",
		"customerId":        "MUS-1",
		"sessionToken":      "SES-1",
		"random":            "rastgele",
		"pgTranId":          "PG-9",
	})

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if resp.Success {
		t.Fatalf("auth3DToken silinince sahte başarı dönmemeli: %+v", resp)
	}
	if len(records.all()) != 1 {
		t.Fatalf("SALE provizyon isteği gönderilmeliydi, gelen: %d", len(records.all()))
	}
}
