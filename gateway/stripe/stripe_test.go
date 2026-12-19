package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Voxyfy/anadolupay-go"
)

const (
	testSecret        = "sk_test_gizli_anahtar_12345"
	testWebhookSecret = "whsec_test_gizli_imza_67890"
)

type capturedRequest struct {
	method string
	path   string
	header http.Header
	form   url.Values
}

func stubGateway(
	t *testing.T,
	handler func(req capturedRequest) (int, map[string]any),
) (*Gateway, *[]capturedRequest) {
	t.Helper()

	var recorded []capturedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		rec := capturedRequest{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Clone(),
			form:   form,
		}
		recorded = append(recorded, rec)

		status, body := handler(rec)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(server.Close)

	gw, err := New(Config{
		SecretKey:        testSecret,
		WebhookSecret:    testWebhookSecret,
		APIVersion:       "2024-06-20",
		BaseURL:          server.URL,
		WebhookTolerance: 300 * time.Second,
		HTTPClient:       server.Client(),
	})
	if err != nil {
		t.Fatalf("geçit kurulamadı: %v", err)
	}

	return gw, &recorded
}

func stripeOrder(amount anadolupay.Money, model anadolupay.PaymentModel) anadolupay.CreatePaymentData {
	return anadolupay.CreatePaymentData{
		Amount:     amount,
		OrderID:    "ORDER-1",
		Customer:   map[string]any{"name": "Ahmet Yılmaz", "email": "ahmet@example.com"},
		SuccessURL: "https://shop.test/basarili",
		FailURL:    "https://shop.test/iptal",
		Model:      model,
	}
}

func signWebhook(rawBody string, ts int64, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.%s", ts, rawBody)))
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func TestStripeBosSecretKeyReddi(t *testing.T) {
	_, err := New(Config{SecretKey: ""})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("boş SecretKey için ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
}

func TestStripeCreatePaymentCheckoutOturumu(t *testing.T) {
	gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"id":  "cs_test_123",
			"url": "https://checkout.stripe.com/c/pay/cs_test_123",
		}
	})

	resp, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(19990, "TRY"), anadolupay.Model3DHost))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success || resp.PaymentID != "cs_test_123" || resp.RedirectURL != "https://checkout.stripe.com/c/pay/cs_test_123" {
		t.Fatalf("beklenmeyen yanıt: %+v", resp)
	}

	if len(*recorded) != 1 {
		t.Fatalf("1 istek beklenirdi, gelen: %d", len(*recorded))
	}
	req := (*recorded)[0]
	if req.method != http.MethodPost || req.path != "/v1/checkout/sessions" {
		t.Fatalf("yanlış uç: %s %s", req.method, req.path)
	}
	if req.header.Get("Authorization") != "Bearer "+testSecret {
		t.Fatalf("Authorization başlığı yanlış: %q", req.header.Get("Authorization"))
	}
	if req.header.Get("Stripe-Version") != "2024-06-20" {
		t.Fatalf("Stripe-Version başlığı yanlış: %q", req.header.Get("Stripe-Version"))
	}
	if req.header.Get("Idempotency-Key") != "anadolupay-checkout-ORDER-1" {
		t.Fatalf("Idempotency-Key yanlış: %q", req.header.Get("Idempotency-Key"))
	}
	if req.form.Get("mode") != "payment" ||
		req.form.Get("client_reference_id") != "ORDER-1" ||
		req.form.Get("metadata[order_id]") != "ORDER-1" ||
		req.form.Get("success_url") != "https://shop.test/basarili" ||
		req.form.Get("cancel_url") != "https://shop.test/iptal" ||
		req.form.Get("line_items[0][price_data][currency]") != "try" ||
		req.form.Get("line_items[0][price_data][unit_amount]") != "19990" ||
		req.form.Get("line_items[0][quantity]") != "1" ||
		req.form.Get("customer_email") != "ahmet@example.com" ||
		req.form.Get("payment_intent_data[capture_method]") != "" {
		t.Fatalf("form alanları beklenenden farklı: %v", req.form)
	}
}

func TestStripePreAuthorizeCaptureMethodManual(t *testing.T) {
	gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"id":  "cs_test_pre_1",
			"url": "https://checkout.stripe.com/c/pay/cs_test_pre_1",
		}
	})

	resp, err := gw.PreAuthorize(context.Background(), stripeOrder(anadolupay.FromMinorUnits(19990, "TRY"), anadolupay.Model3DHost))
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı ön provizyon beklenirdi: %+v", resp)
	}
	req := (*recorded)[0]
	if req.header.Get("Idempotency-Key") != "anadolupay-preauth-ORDER-1" {
		t.Fatalf("Idempotency-Key yanlış: %q", req.header.Get("Idempotency-Key"))
	}
	if req.form.Get("payment_intent_data[capture_method]") != "manual" {
		t.Fatalf("capture_method manual olmalı, gelen: %q", req.form.Get("payment_intent_data[capture_method]"))
	}
}

func TestStripeDesteklenmeyenModellerReddedilir(t *testing.T) {
	gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusOK, map[string]any{}
	})

	models := []anadolupay.PaymentModel{
		anadolupay.Model3DSecure,
		anadolupay.Model3DPay,
		anadolupay.ModelNonSecure,
	}

	for _, model := range models {
		t.Run(string(model), func(t *testing.T) {
			_, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(1000, "TRY"), model))
			if !errors.Is(err, anadolupay.ErrUnsupportedOperation) {
				t.Fatalf("model %s için ErrUnsupportedOperation beklenirdi, gelen: %v", model, err)
			}
		})
	}
}

func TestStripeSifirVeUcOndalikliParaBirimleri(t *testing.T) {
	gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusOK, map[string]any{
			"id":  "cs_cur_1",
			"url": "https://checkout.stripe.com/c/pay/cs_cur_1",
		}
	})

	if _, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(50000, "JPY"), anadolupay.Model3DHost)); err != nil {
		t.Fatalf("JPY ödeme hatası: %v", err)
	}
	if (*recorded)[0].form.Get("line_items[0][price_data][unit_amount]") != "500" {
		t.Fatalf("JPY unit_amount 500 olmalı, gelen: %q", (*recorded)[0].form.Get("line_items[0][price_data][unit_amount]"))
	}

	if _, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(50050, "JPY"), anadolupay.Model3DHost)); !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("küsuratlı JPY için ErrPaymentFailed beklenirdi, gelen: %v", err)
	}

	if _, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(1050, "KWD"), anadolupay.Model3DHost)); err != nil {
		t.Fatalf("KWD ödeme hatası: %v", err)
	}
	if (*recorded)[1].form.Get("line_items[0][price_data][unit_amount]") != "10500" {
		t.Fatalf("KWD unit_amount 10500 olmalı, gelen: %q", (*recorded)[1].form.Get("line_items[0][price_data][unit_amount]"))
	}
}

func TestStripeCardErrorHataYanitiSecretSizdirmaz(t *testing.T) {
	gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusPaymentRequired, map[string]any{
			"error": map[string]any{
				"type":    "card_error",
				"code":    "card_declined",
				"message": "Your card was declined.",
			},
		}
	})

	_, err := gw.CreatePayment(context.Background(), stripeOrder(anadolupay.FromMinorUnits(19990, "TRY"), anadolupay.Model3DHost))
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
	if !strings.Contains(err.Error(), "Your card was declined.") {
		t.Fatalf("hata mesajı Stripe mesajını içermeli: %v", err)
	}
	if strings.Contains(err.Error(), testSecret) {
		t.Fatalf("hata mesajında secret yer almamalı: %v", err)
	}
}

func TestStripeVerifySenaryolari(t *testing.T) {
	t.Run("dogru_oturum_kabul", func(t *testing.T) {
		gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{
				"id":                  "cs_test_ok",
				"payment_status":      "paid",
				"status":              "complete",
				"amount_total":        19990,
				"currency":            "try",
				"client_reference_id": "ORDER-1",
				"payment_intent":      "pi_test_999",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_test_ok"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if !resp.Success || resp.PaymentID != "pi_test_999" {
			t.Fatalf("başarılı doğrulama beklenirdi: %+v", resp)
		}
	})

	rejectCases := []struct {
		name    string
		session map[string]any
	}{
		{
			name: "odenmemis_oturum",
			session: map[string]any{
				"id":                  "cs_unpaid",
				"payment_status":      "unpaid",
				"status":              "open",
				"amount_total":        19990,
				"currency":            "try",
				"client_reference_id": "ORDER-1",
			},
		},
		{
			name: "tutar_uyusmazligi",
			session: map[string]any{
				"id":                  "cs_amt",
				"payment_status":      "paid",
				"amount_total":        100,
				"currency":            "try",
				"client_reference_id": "ORDER-1",
			},
		},
		{
			name: "para_birimi_uyusmazligi",
			session: map[string]any{
				"id":                  "cs_cur",
				"payment_status":      "paid",
				"amount_total":        19990,
				"currency":            "usd",
				"client_reference_id": "ORDER-1",
			},
		},
		{
			name: "client_reference_id_uyusmazligi",
			session: map[string]any{
				"id":                  "cs_ref",
				"payment_status":      "paid",
				"amount_total":        19990,
				"currency":            "try",
				"client_reference_id": "BASKA-SIPARIS",
			},
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
				return http.StatusOK, tc.session
			})

			resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
				Payload: map[string]any{"session_id": tc.session["id"]},
				Order: map[string]any{
					"id":       "ORDER-1",
					"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
					"currency": "TRY",
				},
			})
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}
			if resp.Success {
				t.Fatalf("%s reddedilmeliydi: %+v", tc.name, resp)
			}
		})
	}

	t.Run("on_provizyon_unpaid_requires_capture_manual_kabul_iki_get", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			if strings.HasSuffix(req.path, "/v1/checkout/sessions/cs_pre_ok") {
				return http.StatusOK, map[string]any{
					"id":                  "cs_pre_ok",
					"payment_status":      "unpaid",
					"status":              "complete",
					"amount_total":        19990,
					"currency":            "try",
					"client_reference_id": "ORDER-1",
					"payment_intent":      "pi_pre_ok",
				}
			}
			return http.StatusOK, map[string]any{
				"id":                "pi_pre_ok",
				"status":            "requires_capture",
				"capture_method":    "manual",
				"amount":            19990,
				"amount_capturable": 19990,
				"currency":          "try",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_pre_ok"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if !resp.Success || resp.PaymentID != "pi_pre_ok" {
			t.Fatalf("ön provizyon doğrulaması kabul edilmeliydi: %+v", resp)
		}
		if len(*recorded) != 2 {
			t.Fatalf("tam 2 GET beklenirdi, gelen: %d", len(*recorded))
		}
	})

	t.Run("on_provizyon_requires_payment_method_reddi", func(t *testing.T) {
		gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			if strings.HasSuffix(req.path, "/v1/checkout/sessions/cs_pre_fail") {
				return http.StatusOK, map[string]any{
					"id":                  "cs_pre_fail",
					"payment_status":      "unpaid",
					"status":              "complete",
					"amount_total":        19990,
					"currency":            "try",
					"client_reference_id": "ORDER-1",
					"payment_intent":      "pi_pre_fail",
				}
			}
			return http.StatusOK, map[string]any{
				"id":             "pi_pre_fail",
				"status":         "requires_payment_method",
				"capture_method": "manual",
				"amount":         19990,
				"currency":       "try",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_pre_fail"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if resp.Success {
			t.Fatalf("requires_payment_method reddedilmeliydi: %+v", resp)
		}
	})

	t.Run("on_provizyon_tutar_uyusmazligi_reddi", func(t *testing.T) {
		gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			if strings.HasSuffix(req.path, "/v1/checkout/sessions/cs_pre_amt") {
				return http.StatusOK, map[string]any{
					"id":                  "cs_pre_amt",
					"payment_status":      "unpaid",
					"status":              "complete",
					"amount_total":        100,
					"currency":            "try",
					"client_reference_id": "ORDER-1",
					"payment_intent":      "pi_pre_amt",
				}
			}
			return http.StatusOK, map[string]any{
				"id":                "pi_pre_amt",
				"status":            "requires_capture",
				"capture_method":    "manual",
				"amount":            100,
				"amount_capturable": 100,
				"currency":          "try",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_pre_amt"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if resp.Success {
			t.Fatalf("tutar uyuşmazlığı reddedilmeliydi: %+v", resp)
		}
	})

	t.Run("unpaid_open_oturum_reddi_tek_get", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{
				"id":                  "cs_pre_open",
				"payment_status":      "unpaid",
				"status":              "open",
				"amount_total":        19990,
				"currency":            "try",
				"client_reference_id": "ORDER-1",
				"payment_intent":      "pi_pre_open",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_pre_open"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if resp.Success {
			t.Fatalf("open oturum reddedilmeliydi: %+v", resp)
		}
		if len(*recorded) != 1 {
			t.Fatalf("open oturumda tek GET yapılmalı, gelen: %d", len(*recorded))
		}
	})

	t.Run("paid_yolunda_tek_get", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{
				"id":                  "cs_paid_single",
				"payment_status":      "paid",
				"status":              "complete",
				"amount_total":        19990,
				"currency":            "try",
				"client_reference_id": "ORDER-1",
				"payment_intent":      "pi_paid_single",
			}
		})

		resp, err := gw.Verify(context.Background(), anadolupay.VerifyPaymentData{
			Payload: map[string]any{"session_id": "cs_paid_single"},
			Order: map[string]any{
				"id":       "ORDER-1",
				"amount":   anadolupay.FromMinorUnits(19990, "TRY"),
				"currency": "TRY",
			},
		})
		if err != nil {
			t.Fatalf("beklenmeyen hata: %v", err)
		}
		if !resp.Success || resp.PaymentID != "pi_paid_single" {
			t.Fatalf("paid oturum kabul edilmeliydi: %+v", resp)
		}
		if len(*recorded) != 1 {
			t.Fatalf("paid yolunda tek GET yapılmalı, gelen: %d", len(*recorded))
		}
	})
}

func TestStripeRefundCancelCapture(t *testing.T) {
	t.Run("tam_iade", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{"id": "re_full_1", "status": "succeeded"}
		})

		resp, err := gw.Refund(context.Background(), anadolupay.RefundPaymentData{PaymentID: "pi_123"})
		if err != nil || !resp.Success || resp.RefundID != "re_full_1" {
			t.Fatalf("tam iade başarısız: resp=%+v err=%v", resp, err)
		}
		req := (*recorded)[0]
		if req.path != "/v1/refunds" || req.header.Get("Idempotency-Key") != "anadolupay-refund-pi_123-full" || req.form.Get("amount") != "" {
			t.Fatalf("tam iade isteği yanlış: %+v", req)
		}
	})

	t.Run("kismi_iade", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{"id": "re_part_1", "status": "succeeded"}
		})

		amt := anadolupay.FromMinorUnits(5000, "TRY")
		resp, err := gw.Refund(context.Background(), anadolupay.RefundPaymentData{
			PaymentID: "pi_123",
			Amount:    &amt,
			Metadata:  map[string]any{"reason": "requested_by_customer"},
		})
		if err != nil || !resp.Success || resp.RefundID != "re_part_1" {
			t.Fatalf("kısmi iade başarısız: resp=%+v err=%v", resp, err)
		}
		req := (*recorded)[0]
		if req.header.Get("Idempotency-Key") != "anadolupay-refund-pi_123-5000" ||
			req.form.Get("amount") != "5000" ||
			req.form.Get("reason") != "requested_by_customer" {
			t.Fatalf("kısmi iade isteği yanlış: %+v", req)
		}
	})

	t.Run("iptal", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{"id": "pi_123", "status": "canceled"}
		})

		resp, err := gw.Cancel(context.Background(), anadolupay.RefundPaymentData{PaymentID: "pi_123"})
		if err != nil || !resp.Success || resp.RefundID != "pi_123" {
			t.Fatalf("iptal başarısız: resp=%+v err=%v", resp, err)
		}
		req := (*recorded)[0]
		if req.path != "/v1/payment_intents/pi_123/cancel" || req.header.Get("Idempotency-Key") != "anadolupay-cancel-pi_123" {
			t.Fatalf("iptal isteği yanlış: %+v", req)
		}
	})

	t.Run("kapama", func(t *testing.T) {
		gw, recorded := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			return http.StatusOK, map[string]any{"id": "pi_123", "status": "succeeded"}
		})

		amt := anadolupay.FromMinorUnits(7550, "TRY")
		resp, err := gw.Capture(context.Background(), anadolupay.CapturePaymentData{
			OrderID: "pi_123",
			Amount:  &amt,
		})
		if err != nil || !resp.Success || resp.PaymentID != "pi_123" {
			t.Fatalf("kapama başarısız: resp=%+v err=%v", resp, err)
		}
		req := (*recorded)[0]
		if req.path != "/v1/payment_intents/pi_123/capture" ||
			req.header.Get("Idempotency-Key") != "anadolupay-capture-pi_123-7550" ||
			req.form.Get("amount_to_capture") != "7550" {
			t.Fatalf("kapama isteği yanlış: %+v", req)
		}
	})
}

func TestStripeStatusEslemeleri(t *testing.T) {
	cases := []struct {
		stripeStatus string
		want         anadolupay.OrderStatus
	}{
		{"succeeded", anadolupay.StatusPaid},
		{"requires_capture", anadolupay.StatusPreAuthorized},
		{"canceled", anadolupay.StatusCancelled},
		{"processing", anadolupay.StatusPending},
		{"requires_action", anadolupay.StatusPending},
		{"something_else", anadolupay.StatusUnknown},
	}

	for _, tc := range cases {
		t.Run(tc.stripeStatus, func(t *testing.T) {
			gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
				return http.StatusOK, map[string]any{
					"id":       "pi_stat",
					"status":   tc.stripeStatus,
					"amount":   19990,
					"currency": "try",
					"metadata": map[string]any{"order_id": "ORDER-1"},
				}
			})

			st, err := gw.Status(context.Background(), "pi_stat", nil)
			if err != nil {
				t.Fatalf("beklenmeyen hata: %v", err)
			}
			if !st.Found || st.Status != tc.want || st.OrderID != "ORDER-1" {
				t.Fatalf("durum eşlemesi yanlış: %+v", st)
			}
		})
	}

	t.Run("checkout_session_durumlari", func(t *testing.T) {
		gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
			if strings.HasSuffix(req.path, "/cs_stat_1") {
				return http.StatusOK, map[string]any{
					"id":                  "cs_stat_1",
					"payment_status":      "paid",
					"status":              "complete",
					"amount_total":        19990,
					"currency":            "try",
					"client_reference_id": "ORDER-1",
					"payment_intent":      "pi_1",
				}
			}
			return http.StatusOK, map[string]any{
				"id":                  "cs_stat_2",
				"payment_status":      "unpaid",
				"status":              "expired",
				"client_reference_id": "ORDER-2",
			}
		})

		s1, err := gw.Status(context.Background(), "cs_stat_1", nil)
		if err != nil || s1.Status != anadolupay.StatusPaid {
			t.Fatalf("cs_stat_1 paid olmalı: %+v, err=%v", s1, err)
		}
		s2, err := gw.Status(context.Background(), "cs_stat_2", nil)
		if err != nil || s2.Status != anadolupay.StatusFailed {
			t.Fatalf("cs_stat_2 failed olmalı: %+v, err=%v", s2, err)
		}
	})
}

func TestStripeWebhookImzaDogrulamasi(t *testing.T) {
	now := time.Unix(1700000000, 0)
	gw, _ := stubGateway(t, func(req capturedRequest) (int, map[string]any) {
		return http.StatusOK, map[string]any{}
	})

	t.Run("gecerli_imza", func(t *testing.T) {
		rawBody := `{"id":"evt_1","type":"checkout.session.completed"}`
		sig := signWebhook(rawBody, now.Unix(), testWebhookSecret)
		if err := gw.VerifyWebhookSignatureAt(rawBody, sig, now); err != nil {
			t.Fatalf("geçerli imza kabul edilmeliydi: %v", err)
		}
	})

	t.Run("bozuk_imza", func(t *testing.T) {
		rawBody := `{"id":"evt_1"}`
		sig := fmt.Sprintf("t=%d,v1=%s", now.Unix(), strings.Repeat("a", 64))
		if err := gw.VerifyWebhookSignatureAt(rawBody, sig, now); !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
		}
	})

	t.Run("eski_zaman_damgasi", func(t *testing.T) {
		rawBody := `{"id":"evt_old"}`
		sig := signWebhook(rawBody, now.Unix()-301, testWebhookSecret)
		if err := gw.VerifyWebhookSignatureAt(rawBody, sig, now); !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
		}
	})

	t.Run("bos_webhook_secret", func(t *testing.T) {
		gwNoSecret, err := New(Config{SecretKey: testSecret})
		if err != nil {
			t.Fatalf("geçit kurulamadı: %v", err)
		}
		rawBody := `{"id":"evt_1"}`
		sig := signWebhook(rawBody, now.Unix(), "")
		if err := gwNoSecret.VerifyWebhookSignatureAt(rawBody, sig, now); !errors.Is(err, anadolupay.ErrPaymentFailed) {
			t.Fatalf("ErrPaymentFailed beklenirdi, gelen: %v", err)
		}
	})

	t.Run("bos_ham_govde", func(t *testing.T) {
		sig := signWebhook("", now.Unix(), testWebhookSecret)
		if err := gw.VerifyWebhookSignatureAt("", sig, now); !errors.Is(err, anadolupay.ErrInvalidSignature) {
			t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
		}
	})

	t.Run("coklu_v1_imzasi", func(t *testing.T) {
		rawBody := `{"id":"evt_rot"}`
		mac := hmac.New(sha256.New, []byte(testWebhookSecret))
		mac.Write([]byte(fmt.Sprintf("%d.%s", now.Unix(), rawBody)))
		validSig := hex.EncodeToString(mac.Sum(nil))
		header := fmt.Sprintf("t=%d,v1=%s,v1=%s", now.Unix(), strings.Repeat("0", 64), validSig)
		if err := gw.VerifyWebhookSignatureAt(rawBody, header, now); err != nil {
			t.Fatalf("çoklu v1 imzasında geçerli olan kabul edilmeliydi: %v", err)
		}
	})
}
