package posnet

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM7PosNetLogundaKartVeCVVYok(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="ISO-8859-9"?><posnetResponse><approved>1</approved><oosRequestDataResponse><data1>D1</data1><data2>D2</data2><sign>S</sign></oosRequestDataResponse></posnetResponse>`))
	}))
	t.Cleanup(server.Close)

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	gateway, err := New(Config{
		MerchantID:    testMerchantID,
		TerminalID:    testTerminalID,
		SecretKey:     testSecretKey,
		PosNetID:      testPosNetID,
		PaymentAPIURL: server.URL,
		Gateway3DURL:  server.URL + "/3d",
		HTTPClient:    server.Client(),
		Logger:        logger,
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	_, err = gateway.CreatePayment(context.Background(), anadolupay.CreatePaymentData{
		Amount:     anadolupay.FromMinorUnits(19990, "TRY"),
		OrderID:    "ODMTEST1",
		SuccessURL: "https://shop.test/ok",
		FailURL:    "https://shop.test/fail",
		Card: &anadolupay.CardData{
			Number:      "4155650100416111",
			ExpireMonth: "12",
			ExpireYear:  "30",
			CVV:         "123",
			HolderName:  "AHMET YILMAZ",
		},
	})
	if err != nil {
		t.Fatalf("ödeme başlatma başarısız: %v", err)
	}

	rawLog := buf.String()
	decodedLog, err := url.QueryUnescape(rawLog)
	if err != nil {
		decodedLog = rawLog
	}

	if rawLog == "" {
		t.Fatal("log çıktısı boş olmamalı")
	}
	if strings.Contains(rawLog, "4155650100416111") || strings.Contains(decodedLog, "4155650100416111") {
		t.Fatalf("PosNet logunda kart numarası açık metin geçti: %s", rawLog)
	}
	if strings.Contains(rawLog, "<cvc>123</cvc>") || strings.Contains(decodedLog, "<cvc>123</cvc>") {
		t.Fatalf("PosNet logunda CVV açık metin geçti: %s", rawLog)
	}
}

func TestGuvenlikM12TutarsizIadeReddi(t *testing.T) {
	gateway, captured := stub(t, func(request map[string]any) string {
		return `<posnetResponse><approved>1</approved></posnetResponse>`
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
	})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("tutarsız iadede ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
	if len(captured.all()) != 0 {
		t.Fatal("tutarsız iadede bankaya istek atılmamalı")
	}
}
