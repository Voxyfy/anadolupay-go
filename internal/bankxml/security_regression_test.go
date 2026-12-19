package bankxml

import (
	"errors"
	"testing"

	"github.com/Voxyfy/anadolupay-go"
)

func TestGuvenlikM15DoctypeVeEntityReddi(t *testing.T) {
	cases := []string{
		`<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY xxe "bar">]><Root><A>&xxe;</A></Root>`,
		`<!ENTITY gizli "deger"><Root><A>1</A></Root>`,
	}

	for _, raw := range cases {
		_, err := Decode([]byte(raw), "UTF-8")
		if !errors.Is(err, anadolupay.ErrPaymentFailed) {
			t.Errorf("DOCTYPE veya ENTITY içeren belge için ErrPaymentFailed beklenirdi, gelen: %v", err)
		}
	}
}
