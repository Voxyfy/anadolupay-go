package interpos

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/url"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM1HashParamsDaraltmaReddi(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return "ProcReturnCode=00&TransId=TX-FAKE"
	})

	sum := sha1.Sum([]byte("V" + testSecretKey))
	payload := map[string]any{
		"HASHPARAMS":     "zz",
		"zz":             "V",
		"HASH":           base64.StdEncoding.EncodeToString(sum[:]),
		"OrderId":        "ODMTEST1",
		"3DStatus":       "1",
		"ProcReturnCode": "00",
		"SecureType":     "3DPay",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
	if len(captured.all()) != 0 {
		t.Fatal("geçersiz imzada provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM2ImzasizModelProvizyonuAtlamaz(t *testing.T) {
	gateway, captured := stub(t, func(fields url.Values) string {
		return `<InterPosResponse><ProcReturnCode>00</ProcReturnCode><TransId>TX-1</TransId></InterPosResponse>`
	})

	payload := callbackPayload(map[string]any{
		"SecureType": "3DPay",
	})

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı provizyon beklenirdi: %+v", resp)
	}
	if len(captured.all()) != 1 {
		t.Fatalf("imzasız SecureType=3DPay provizyonu atlamamalı, gelen: %d", len(captured.all()))
	}
}
