package garanti

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM1HashParamsDaraltmaReddi(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	payload := map[string]any{
		"hashparams":            "zz",
		"zz":                    "V",
		"hash":                  upperHexSHA512("V" + testSecretKey),
		"orderid":               "ODMTEST1",
		"mdstatus":              "1",
		"procreturncode":        "00",
		"secure3dsecuritylevel": "3D_PAY",
	}

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
	if len(captured.all()) != 0 {
		t.Fatal("geçersiz imzada provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM1GercekBicimKabul(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN-1</RetrefNum></Transaction></GVPSResponse>`
	})

	hashParams := "clientid:oid:authcode:procreturncode:response:mdstatus:cavv:eci:md:rnd:"
	payload := map[string]any{
		"clientid":        testTerminalID,
		"oid":             "ODMTEST1",
		"authcode":        "123456",
		"procreturncode":  "00",
		"response":        "Approved",
		"mdstatus":        "1",
		"cavv":            "CAVV-1",
		"eci":             "05",
		"md":              "MD-1",
		"rnd":             "RND-1",
		"txnamount":       "19990",
		"txncurrencycode": "949",
		"hashparams":      hashParams,
	}

	var values strings.Builder
	for _, field := range strings.Split(hashParams, ":") {
		if field != "" {
			values.WriteString(anadolupay.StringValue(payload[field]))
		}
	}
	payload["hash"] = upperHexSHA512(values.String() + testSecretKey)

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("gerçek biçimli Garanti dönüşü kabul edilmeliydi: %v", err)
	}
	if !resp.Success || resp.PaymentID != "RRN-1" {
		t.Fatalf("beklenmeyen yanıt: %+v", resp)
	}
}

func TestGuvenlikM1OidOrderIDAyrismasiReddi(t *testing.T) {
	gateway, _ := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	hashParams := "clientid:oid:authcode:procreturncode:response:mdstatus:cavv:eci:md:rnd:"
	payload := map[string]any{
		"clientid":       testTerminalID,
		"oid":            "ORDER-A",
		"orderid":        "ORDER-B",
		"authcode":       "123456",
		"procreturncode": "00",
		"response":       "Approved",
		"mdstatus":       "1",
		"cavv":           "CAVV-1",
		"eci":            "05",
		"md":             "MD-1",
		"rnd":            "RND-1",
		"hashparams":     hashParams,
	}

	var values strings.Builder
	for _, field := range strings.Split(hashParams, ":") {
		if field != "" {
			values.WriteString(anadolupay.StringValue(payload[field]))
		}
	}
	payload["hash"] = upperHexSHA512(values.String() + testSecretKey)

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("oid ve orderid ayrışmasında ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestGuvenlikM4YinelenenAnahtarReddi(t *testing.T) {
	gateway, _ := stub(t, Config{DisableHashVerification: true}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"orderid":  "ODMTEST1",
			"mdstatus": "0",
			"MdStatus": "1",
		},
	})
	if !errors.Is(err, anadolupay.ErrInvalidSignature) {
		t.Fatalf("yinelenen anahtarda ErrInvalidSignature beklenirdi, gelen: %v", err)
	}
}

func TestGuvenlikM2ImzasizModelProvizyonuAtlamaz(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN-1</RetrefNum></Transaction></GVPSResponse>`
	})

	payload := callbackPayload(map[string]any{
		"secure3dsecuritylevel": "3D_PAY",
		"procreturncode":        "00",
	})

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{Payload: payload})
	if err != nil {
		t.Fatalf("beklenmeyen hata: %v", err)
	}
	if !resp.Success {
		t.Fatalf("başarılı provizyon beklenirdi: %+v", resp)
	}
	if len(captured.all()) != 1 {
		t.Fatalf("imzasız secure3dsecuritylevel=3D_PAY provizyonu atlamamalı, gelen: %d", len(captured.all()))
	}
}

func TestGuvenlikM6TutarUyusmazligiReddi(t *testing.T) {
	gateway, captured := stub(t, Config{DisableHashVerification: true}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	_, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"orderid":         "ODMTEST1",
			"mdstatus":        "1",
			"txnamount":       "100",
			"txncurrencycode": "949",
			"cavv":            "CAVV-1",
			"eci":             "05",
			"xid":             "XID-1",
			"md":              "MD-1",
		},
		Order: map[string]any{
			"amount":   anadolupay.FromMinorUnits(10000, "TRY"),
			"currency": "TRY",
		},
	})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("tutar uyuşmazlığında ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
	if len(captured.all()) != 0 {
		t.Fatal("tutar uyuşmazlığında provizyon isteği atılmamalı")
	}
}

func TestGuvenlikM6TutarEslesmesindeOrderTutariGider(t *testing.T) {
	gateway, captured := stub(t, Config{DisableHashVerification: true}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response><RetrefNum>RRN-1</RetrefNum></Transaction></GVPSResponse>`
	})

	resp, err := gateway.Verify(context.Background(), anadolupay.VerifyPaymentData{
		Payload: map[string]any{
			"orderid":         "ODMTEST1",
			"mdstatus":        "1",
			"txnamount":       "10000",
			"txncurrencycode": "949",
			"cavv":            "CAVV-1",
			"eci":             "05",
			"xid":             "XID-1",
			"md":              "MD-1",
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

	sent := captured.all()
	if len(sent) != 1 {
		t.Fatalf("tek provizyon isteği beklenirdi, gelen: %d", len(sent))
	}
	tx, _ := sent[0].request["Transaction"].(map[string]any)
	if tx["Amount"] != "10000" {
		t.Fatalf("provizyon tutarı 10000 olmalı, gelen: %v", tx["Amount"])
	}
}

func TestGuvenlikM12TutarsizIadeReddi(t *testing.T) {
	gateway, captured := stub(t, Config{}, func(request map[string]any) string {
		return `<GVPSResponse><Transaction><Response><Code>00</Code></Response></Transaction></GVPSResponse>`
	})

	_, err := gateway.Refund(context.Background(), anadolupay.RefundPaymentData{
		PaymentID: "ODMTEST1",
		Metadata:  map[string]any{"ref_ret_num": "RRN-1"},
	})
	if !errors.Is(err, anadolupay.ErrPaymentFailed) {
		t.Fatalf("tutarsız iadede ErrPaymentFailed beklenirdi, gelen: %v", err)
	}
	if len(captured.all()) != 0 {
		t.Fatal("tutarsız iadede 1 kuruşluk istek gönderilmemeli")
	}
}
