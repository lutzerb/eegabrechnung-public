package serviceapi

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

func partDay(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func partPtr[T any](v T) *T { return &v }

func TestBuildParticipations(t *testing.T) {
	// Testdaten erfunden: zwei Zählpunkte mit Faktorwechsel bzw. ohne Eintrag, ein fremder Datensatz
	mpA := domain.MeterPoint{ID: uuid.New(), Zaehlpunkt: "AT0000000000000000000000000000001", Energierichtung: "CONSUMPTION", RegistriertSeit: partPtr(partDay("2026-01-01"))}
	mpB := domain.MeterPoint{ID: uuid.New(), Zaehlpunkt: "AT0000000000000000000000000000002", Energierichtung: "GENERATION",
		RegistriertSeit: partPtr(partDay("2026-03-01")), AbgemeldetAm: partPtr(partDay("2026-10-31"))}
	ps := []domain.EEGMeterParticipation{
		{MeterPointID: mpA.ID, ParticipationFactor: 40, ShareType: "RC_L", ValidFrom: partDay("2026-06-15")},
		{MeterPointID: mpA.ID, ParticipationFactor: 60, ShareType: "RC_L", ValidFrom: partDay("2026-01-01"), ValidUntil: partPtr(partDay("2026-06-14"))},
		{MeterPointID: uuid.New(), ParticipationFactor: 10, ValidFrom: partDay("2026-01-01")}, // Zählpunkt gehört nicht zur EEG
	}
	mps := []domain.MeterPoint{mpB, mpA}

	all := buildParticipations(mps, ps, "", nil)
	if len(all) != 3 {
		t.Fatalf("want 3 entries, got %d: %+v", len(all), all)
	}
	// sortiert nach Zählpunkt und Beginn
	if all[0].Teilnahmefaktor != 60 || *all[0].GueltigBis != "2026-06-14" || all[1].Teilnahmefaktor != 40 || all[1].GueltigBis != nil {
		t.Errorf("A: %+v %+v", all[0], all[1])
	}
	if all[0].Quelle != "eintrag" || all[0].ShareType != "RC_L" {
		t.Errorf("A quelle/share_type: %+v", all[0])
	}
	b := all[2]
	if b.Quelle != "standard" || b.Teilnahmefaktor != 100 || *b.GueltigAb != "2026-03-01" || *b.GueltigBis != "2026-10-31" || b.Energierichtung != "GENERATION" {
		t.Errorf("B: %+v", b)
	}

	// Stichtag: am 14.06. gilt 60 %, am 15.06. 40 %; B ist im November abgemeldet
	at := func(s string) []participationOut {
		d := partDay(s)
		return buildParticipations(mps, ps, "", &d)
	}
	if got := at("2026-06-14"); len(got) != 2 || got[0].Teilnahmefaktor != 60 {
		t.Errorf("14.06.: %+v", got)
	}
	if got := at("2026-06-15"); len(got) != 2 || got[0].Teilnahmefaktor != 40 {
		t.Errorf("15.06.: %+v", got)
	}
	if got := at("2026-11-15"); len(got) != 1 || got[0].Zaehlpunkt != mpA.Zaehlpunkt {
		t.Errorf("15.11.: %+v", got)
	}
	if got := at("2025-12-31"); len(got) != 0 {
		t.Errorf("vor Beginn: %+v", got)
	}

	// Filter Zählpunkt
	if got := buildParticipations(mps, ps, mpB.Zaehlpunkt, nil); len(got) != 1 || got[0].Zaehlpunkt != mpB.Zaehlpunkt {
		t.Errorf("Filter: %+v", got)
	}
	// leere EEG: leere Liste, nicht nil (JSON [] statt null)
	if got := buildParticipations(nil, nil, "", nil); got == nil || len(got) != 0 {
		t.Errorf("leer: %#v", got)
	}
}
