package posnetv1

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM1MacParamsDaraltmaReddi(t *testing.T) {
	gateway, records := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ServiceResponseData": map[string]any{"ResponseCode": "00"},
			"ReferenceCode":       "REF-FAKE",
		}
	})

	sum := sha256.Sum256([]byte("V" + testSecretKey))
	payload := map[string]any{
		"MacParams": "zz",
		"zz":        "V",
		"Mac":       base64.StdEncoding.EncodeToString(sum[:]),
		"OrderId":   "000000000000ODMTEST1",
		"MdStatus":  "1",
		"Amount":    "19990",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
	if len(records.all()) != 0 {
		t.Fatal("geçersiz imzada provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM1GercekBicimMacParamsKabul(t *testing.T) {
	gateway, _ := stub(t, func(path string, body map[string]any) map[string]any {
		return map[string]any{
			"ServiceResponseData": map[string]any{"ResponseCode": "00"},
			"ReferenceCode":       "REF-OK",
		}
	})

	macParams := "ECI:CAVV:MdStatus:MdErrorMessage:MD:SecureTransactionId"
	payload := map[string]any{
		"ECI":                 "05",
		"CAVV":                "CAVV-1",
		"MdStatus":            "1",
		"MdErrorMessage":      "",
		"MD":                  "MD-1",
		"SecureTransactionId": "STX-1",
		"OrderId":             "000000000000ODMTEST1",
		"Amount":              "19990",
		"MacParams":           macParams,
	}

	var values strings.Builder
	for _, field := range strings.Split(macParams, ":") {
		values.WriteString(anadolupay.StringValue(payload[field]))
	}
	sum := sha256.Sum256([]byte(values.String() + testSecretKey))
	payload["Mac"] = base64.StdEncoding.EncodeToString(sum[:])

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("gerçek biçimli MacParams dönüşü kabul edilmeliydi: %v", err)
	}
	if !resp.Success || resp.PaymentID != "REF-OK" {
		t.Fatalf("beklenmeyen yanıt: %+v", resp)
	}
}
