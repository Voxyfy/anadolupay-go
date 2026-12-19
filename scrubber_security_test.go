package anadolupay

import (
	"strings"
	"testing"
)

func TestGuvenlikM8YeniAnahtarlarMaskelenir(t *testing.T) {
	keys := []string{"CvcNumber", "CARDCVV", "cvcNo", "CheckKey", "SESSIONTOKEN", "cardToken"}
	for _, key := range keys {
		if got := ScrubField(key, "gizli-deger"); got != Redacted {
			t.Errorf("ScrubField(%q) = %q, beklenen %q", key, got, Redacted)
		}
	}

	jsonBody := `{"CvcNumber":"321","CARDCVV":"654","cvcNo":"987","CheckKey":"secret1","SESSIONTOKEN":"secret2","cardToken":"secret3","orderId":"ORDER-1"}`
	scrubbed := ScrubBody(jsonBody)

	for _, secret := range []string{"321", "654", "987", "secret1", "secret2", "secret3"} {
		if strings.Contains(scrubbed, secret) {
			t.Errorf("ScrubBody içinde %q maskelenmedi: %s", secret, scrubbed)
		}
	}
	if !strings.Contains(scrubbed, "ORDER-1") {
		t.Errorf("orderId korunmalıydı: %s", scrubbed)
	}
}

func TestGuvenlikM8JsonSayisalCVVMaskelenir(t *testing.T) {
	scrubbed := ScrubBody(`{"cvv":123,"CvcNumber":456,"orderId":"ORDER-1"}`)

	if strings.Contains(scrubbed, "123") || strings.Contains(scrubbed, "456") {
		t.Fatalf("sayısal JSON CVV maskelenmedi: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, Redacted) || !strings.Contains(scrubbed, "ORDER-1") {
		t.Fatalf("beklenen maskeleme çıktısı oluşmadı: %s", scrubbed)
	}
}

func TestGuvenlikM8AyracliKartNumarasiMaskelenir(t *testing.T) {
	spaced := ScrubBody("kart: 4155 6501 0041 6111 siparis: ORDER-1")
	if strings.Contains(spaced, "4155 6501 0041 6111") || !strings.Contains(spaced, "415565******6111") {
		t.Fatalf("boşluklu kart numarası maskelenmedi: %s", spaced)
	}

	dashed := ScrubBody("kart: 4155-6501-0041-6111 siparis: ORDER-1")
	if strings.Contains(dashed, "4155-6501-0041-6111") || !strings.Contains(dashed, "415565******6111") {
		t.Fatalf("tireli kart numarası maskelenmedi: %s", dashed)
	}
}

func TestGuvenlikM8IcIceJsonClientSecretMaskelenir(t *testing.T) {
	body := `{"id":"pi_1","payment_intent":{"client_secret":"pi_1_secret_xyz987","status":"requires_payment_method"}}`
	scrubbed := ScrubBody(body)

	if strings.Contains(scrubbed, "pi_1_secret_xyz987") {
		t.Fatalf("iç içe JSON içindeki client_secret maskelenmedi: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, `"client_secret":"`+Redacted+`"`) || !strings.Contains(scrubbed, `"id":"pi_1"`) {
		t.Fatalf("beklenen maskeleme çıktısı oluşmadı: %s", scrubbed)
	}
}
