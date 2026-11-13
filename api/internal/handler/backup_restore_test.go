package handler

import (
	"testing"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func TestValidateBackupEEGIDs(t *testing.T) {
	own, foreign := uuid.New(), uuid.New()

	ok := &EEGBackup{
		Members:     []domain.Member{{EegID: own}},
		MeterPoints: []domain.MeterPoint{{EegID: own}},
		Invoices:    []domain.Invoice{{EegID: own}},
	}
	if err := validateBackupEEGIDs(ok, own); err != nil {
		t.Fatalf("own EEG rejected: %v", err)
	}

	cases := map[string]*EEGBackup{
		"member":        {Members: []domain.Member{{EegID: own}, {EegID: foreign}}},
		"meter point":   {MeterPoints: []domain.MeterPoint{{EegID: foreign}}},
		"tariff":        {TariffSchedules: []domain.TariffSchedule{{EegID: foreign}}},
		"billing run":   {BillingRuns: []domain.BillingRun{{EegID: foreign}}},
		"invoice":       {Invoices: []domain.Invoice{{EegID: foreign}}},
		"participation": {Participations: []domain.EEGMeterParticipation{{EegID: foreign}}},
		"nil id":        {Members: []domain.Member{{EegID: uuid.Nil}}},
	}
	for name, b := range cases {
		if err := validateBackupEEGIDs(b, own); err == nil {
			t.Errorf("%s with a foreign EEG ID was accepted", name)
		}
	}
}
