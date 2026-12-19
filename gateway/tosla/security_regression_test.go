package tosla

import (
	"context"
	"errors"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM1HashParametersDaraltmaReddi(t *testing.T) {
	gateway, _ := stub(t, func(path string, request map[string]any) map[string]any {
		return map[string]any{}
	})

	payload := map[string]any{
		"HashParameters":   "zz",
		"zz":               "V",
		"Hash":             hashBase64(testSecretKey + "V"),
		"OrderId":          "ODMTEST1",
		"MdStatus":         "1",
		"BankResponseCode": "00",
		"RequestStatus":    "1",
		"TransactionId":    "TX-FAKE",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}
