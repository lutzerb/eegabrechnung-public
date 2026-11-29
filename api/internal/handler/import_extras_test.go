package handler

import (
	"strings"
	"testing"

	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func TestValidateStammdatenExtras(t *testing.T) {
	ok := domain.StammdatenRow{Kontoinhaber: "Muster GmbH", SepaMandatDatum: "01.05.2025", MPAnlagenname: "PV"}
	if msg := validateStammdatenExtras(ok); msg != "" {
		t.Errorf("valid row rejected: %s", msg)
	}
	for name, row := range map[string]domain.StammdatenRow{
		"kontoinhaber zu lang": {Kontoinhaber: strings.Repeat("x", maxKontoinhaberLen+1)},
		"anlagenname zu lang":  {MPAnlagenname: strings.Repeat("x", maxAnlagennameLen+1)},
		"datum unlesbar":       {SepaMandatDatum: "gestern"},
		"datum zukunft":        {SepaMandatDatum: "2999-01-01"},
	} {
		if msg := validateStammdatenExtras(row); msg == "" {
			t.Errorf("%s: must be rejected", name)
		}
	}
}
