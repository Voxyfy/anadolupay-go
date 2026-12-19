package transport

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientGet4xxGovdesiniDondururVeSecretSizdirmaz(t *testing.T) {
	const bearerSecret = "sk_test_gizli_secret_999"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"type":"card_error","code":"card_declined","message":"Card declined","secret_key":"gizli_deger"}}`))
	}))
	t.Cleanup(server.Close)

	var buf bytes.Buffer
	client := &Client{
		Driver:     "stripe",
		BaseURL:    server.URL,
		HTTPClient: server.Client(),
		Logger:     slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+bearerSecret)

	status, raw, err := client.Get(context.Background(), "/v1/checkout/sessions/cs_1", header)
	if err != nil {
		t.Fatalf("Get 4xx yanıtında ağ hatası dönmemeli: %v", err)
	}
	if status != http.StatusPaymentRequired {
		t.Fatalf("durum kodu 402 olmalı, gelen: %d", status)
	}
	if !strings.Contains(string(raw), "card_declined") {
		t.Fatalf("4xx gövdesi dönmedi: %s", string(raw))
	}

	logOutput := buf.String()
	if strings.Contains(logOutput, bearerSecret) {
		t.Fatalf("log çıktısında Bearer secret sızdı: %s", logOutput)
	}
	if strings.Contains(logOutput, "gizli_deger") {
		t.Fatalf("log çıktısında client_secret sızdı: %s", logOutput)
	}
}
