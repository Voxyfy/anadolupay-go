package akbankpos

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM1HashParamsDaraltmaReddi(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := map[string]any{
		"hashParams":   "zz",
		"zz":           "V",
		"hash":         sign("V"),
		"orderId":      "ODMTEST1",
		"responseCode": successCode,
		"mdStatus":     "1",
		"paymentModel": "3D_PAY",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
	if len(records.all()) != 0 {
		t.Fatal("geçersiz imzada provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM2ImzasizModelProvizyonuAtlamaz(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := successfulCallback("3D_PAY")

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı provizyon beklenirdi: %+v", resp)
	}
	if len(records.all()) != 1 {
		t.Fatalf("imzasız paymentModel=3D_PAY provizyonu atlamamalı, gelen: %d", len(records.all()))
	}
}

func TestGuvenlikM6TutarUyusmazligiReddi(t *testing.T) {
	gateway, records := stub(t, func(map[string]any) map[string]any { return approved(nil) })

	payload := callback(map[string]string{
		"responseCode":  successCode,
		"orderId":       "ODMTEST1",
		"mdStatus":      "1",
		"amount":        "1.00",
		"currencyCode":  "949",
		"installCount":  "1",
		"secureId":      "1234567890123456",
		"secureEcomInd": "05",
		"secureData":    "cavv-degeri",
		"secureMd":      "md-degeri",
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: payload,
		Order: map[string]any{
			"amount":   anadolupay.FromMinorUnits(10000, "TRY"),
			"currency": "TRY",
		},
	})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("tutar uyuşmazlığında ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
	if len(records.all()) != 0 {
		t.Fatal("tutar uyuşmazlığında provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM6TutarEslesmesindeOrderTutariGider(t *testing.T) {
	var sentAmount any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if tx, ok := body["transaction"].(map[string]any); ok {
			sentAmount = tx["amount"]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(approved(nil))
	}))
	t.Cleanup(server.Close)

	gateway, err := New(Config{
		MerchantSafeID:          testMerchantSafeID,
		TerminalSafeID:          testTerminalSafeID,
		SecretKey:               testSecretKey,
		PaymentAPIURL:           server.URL,
		DisableHashVerification: true,
		HTTPClient:              server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"responseCode":  successCode,
			"orderId":       "ODMTEST1",
			"mdStatus":      "1",
			"amount":        "100.00",
			"currencyCode":  "949",
			"installCount":  "1",
			"secureId":      "1234567890123456",
			"secureEcomInd": "05",
			"secureData":    "cavv-degeri",
			"secureMd":      "md-degeri",
		},
		Order: map[string]any{
			"amount":   anadolupay.FromMinorUnits(10000, "TRY"),
			"currency": "TRY",
		},
	})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı provizyon beklenirdi: %+v", resp)
	}
	if sentAmount != "100.00" {
		t.Fatalf("provizyon tutarı 100.00 olmalı, gelen: %v", sentAmount)
	}
}
