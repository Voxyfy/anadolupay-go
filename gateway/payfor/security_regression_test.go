package payfor

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM4YinelenenAnahtarGolgeleme(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>TX-SAHTE</TransId></PayforResponse>`
	})

	sum := sha1.Sum([]byte(testMerchantID + testSecretKey + "ODMTEST1" + "" + "99" + "1" + "RND-1" + testUsername))
	validRejectedHash := base64.StdEncoding.EncodeToString(sum[:])

	for i := 0; i < 50; i++ {
		payload := map[string]any{
			"OrderId":        "ODMTEST1",
			"AuthCode":       "",
			"ProcReturnCode": "99",
			"PROCRETURNCODE": "00",
			"3DStatus":       "1",
			"ResponseRnd":    "RND-1",
			"SecureType":     "3DPay",
			"ResponseHash":   validRejectedHash,
		}

		resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
		if !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("deneme %d içinde ErrInvalidSignature beklenirdi, gelen: %v (resp=%+v)", i+1, err, resp)
		}
		if resp.Success {
			t.Fatalf("deneme %d içinde sahte başarı döndü", i+1)
		}
	}

	if len(captured.all()) != 0 {
		t.Fatalf("reddedilen yinelenen anahtarda provizyon isteği atılmamalı, gelen: %d", len(captured.all()))
	}
}

func TestGuvenlikM2ImzasizModelProvizyonuAtlamaz(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<PayforResponse><ProcReturnCode>00</ProcReturnCode><TransId>TX-1</TransId></PayforResponse>`
	})

	payload := callbackPayload(map[string]any{
		"ProcReturnCode": "00",
		"3DStatus":       "1",
		"RequestGuid":    "GUID-1",
		"SecureType":     "3DPay",
	})

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı provizyon beklenirdi: %+v", resp)
	}
	if len(captured.all()) != 1 {
		t.Fatalf("imzasız SecureType=3DPay provizyonu atlamamalı, gönderilen istek: %d", len(captured.all()))
	}
}
