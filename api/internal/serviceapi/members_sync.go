package serviceapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/netzbetreiber"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// Warning ist ein nicht blockierender Hinweis.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Ref     string `json:"ref,omitempty"`
}

// MasterData führt den Stammdaten-Abgleich (Mitglieder + Zählpunkte) über die vorhandenen Repositories aus.
type MasterData struct {
	Members     *repository.MemberRepository
	MeterPoints *repository.MeterPointRepository
	Tariffs     *repository.TariffRepository
	EEGs        *repository.EEGRepository
	Readings    *repository.ReadingRepository
	// Participations ist optional; ohne wird GET …/participations nicht registriert.
	Participations *repository.ParticipationRepository
}

// UpsertResult beschreibt das Ergebnis eines Mitglieds-Upserts.
type UpsertResult struct {
	Member   *domain.Member // nil bei dry_run eines neuen Mitglieds
	Created  bool
	Changed  bool // false = alles bereits identisch (unverändert)
	Warnings []Warning
}

// ConflictError: Datenkonflikt (z. B. Mitgliedsnummer vergeben, Zählpunkt bei anderem Mitglied aktiv) → 409.
type ConflictError struct{ Msgs []string }

func (e *ConflictError) Error() string { return fmt.Sprint(e.Msgs) }

// ValidationError: fachliche Prüfung fehlgeschlagen → 422.
type ValidationError struct{ Errs []FieldError }

func (e *ValidationError) Error() string { return fmt.Sprint(e.Errs) }

type mpAction int

const (
	mpNone mpAction = iota
	mpCreate
	mpUpdate
)

type mpPlan struct {
	in          parsedMP
	existing    *domain.MeterPoint
	action      mpAction
	closeAt     *time.Time // abgemeldet_am setzen
	reopen      bool       // abgemeldet_am zurücknehmen
	regChanged  bool       // registriert_seit geändert (aktive Zeile)
	attrChanged bool
}

func sameUUIDPtr(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sameDate(a *time.Time, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Format("2006-01-02") == b.Format("2006-01-02")
}

func genTypeOf(in parsedMP) *string {
	if in.Energierichtung != "GENERATION" || in.Erzeugungsart == nil || *in.Erzeugungsart == "" {
		return nil
	}
	return in.Erzeugungsart
}

// planMeterPoints prüft alle Zählpunkte des Datensatzes gegen den Bestand, ohne zu schreiben.
func (md *MasterData) planMeterPoints(ctx context.Context, eeg *domain.EEG, member *domain.Member, in []parsedMP) ([]mpPlan, []FieldError, error) {
	var plans []mpPlan
	var errs []FieldError
	for i, z := range in {
		field := fmt.Sprintf("zaehlpunkte[%d].zaehlpunkt", i)
		if err := netzbetreiber.ValidateZaehlpunkt(z.Zaehlpunkt, eeg.GemeinschaftTyp, eeg.EdaNetzbetreiberID); err != nil {
			errs = append(errs, FieldError{Field: field, Message: err.Error()})
			continue
		}
		latest, err := md.MeterPoints.GetLatestAnyByZaehlpunkt(ctx, eeg.ID, z.Zaehlpunkt)
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			return nil, nil, err
		}
		if errors.Is(err, repository.ErrNotFound) {
			latest = nil
		}
		pl := mpPlan{in: z}
		switch {
		case latest == nil:
			pl.action, pl.closeAt = mpCreate, z.abgemeldet
		case member != nil && latest.MemberID == member.ID:
			pl.existing, pl.action = latest, mpUpdate
			pl.regChanged = latest.AbgemeldetAm == nil && !sameDate(latest.RegistriertSeit, &z.registriert)
			switch {
			case latest.AbgemeldetAm == nil && z.abgemeldet != nil:
				pl.closeAt = z.abgemeldet
			case latest.AbgemeldetAm != nil && z.abgemeldet == nil:
				pl.reopen = true
			case latest.AbgemeldetAm != nil && z.abgemeldet != nil && !sameDate(latest.AbgemeldetAm, z.abgemeldet):
				errs = append(errs, FieldError{Field: fmt.Sprintf("zaehlpunkte[%d].abgemeldet_am", i),
					Message: "bereits abgemeldet; ein abweichendes Datum kann nicht nachträglich gesetzt werden"})
				continue
			}
			pl.attrChanged = latest.Energierichtung != z.Energierichtung ||
				ptrStr(latest.GenerationType) != ptrStr(genTypeOf(z)) ||
				(z.Strasse != nil && *z.Strasse != latest.Strasse) || (z.Plz != nil && *z.Plz != latest.Plz) ||
				(z.Ort != nil && *z.Ort != latest.Ort) || (z.Notizen != nil && *z.Notizen != latest.Notes) ||
				(z.Umspannwerk != nil && *z.Umspannwerk != latest.Umspannwerk) || (z.Anlagenname != nil && *z.Anlagenname != latest.Anlagenname)
			if !pl.attrChanged && !pl.regChanged && pl.closeAt == nil && !pl.reopen {
				pl.action = mpNone
			}
		case latest.AbgemeldetAm == nil:
			errs = append(errs, FieldError{Field: field, Message: "Zählpunkt ist bei einem anderen Mitglied aktiv — dort zuerst abgemeldet_am setzen (Mieterwechsel)"})
			continue
		default:
			// bei anderem Mitglied bereits abgemeldet → neu anlegen (Recycling)
			pl.action, pl.closeAt = mpCreate, z.abgemeldet
		}
		plans = append(plans, pl)
	}
	return plans, errs, nil
}

func (md *MasterData) applyMeterPoint(ctx context.Context, eeg *domain.EEG, member *domain.Member, pl mpPlan) error {
	z := pl.in
	switch pl.action {
	case mpCreate:
		mp := &domain.MeterPoint{
			MemberID: member.ID, EegID: eeg.ID, Zaehlpunkt: z.Zaehlpunkt, Energierichtung: z.Energierichtung,
			Verteilungsmodell: "DYNAMIC", Status: "ACTIVATED", GenerationType: genTypeOf(z),
			RegistriertSeit: &z.registriert, Strasse: ptrStr(z.Strasse), Plz: ptrStr(z.Plz), Ort: ptrStr(z.Ort),
			Notes: ptrStr(z.Notizen), Umspannwerk: ptrStr(z.Umspannwerk), Anlagenname: ptrStr(z.Anlagenname),
		}
		if err := md.MeterPoints.Create(ctx, mp); err != nil {
			return fmt.Errorf("zählpunkt %s anlegen: %w", z.Zaehlpunkt, err)
		}
		if pl.closeAt != nil {
			mp.AbgemeldetAm = pl.closeAt
			if err := md.MeterPoints.Update(ctx, mp); err != nil {
				return err
			}
			if err := md.MeterPoints.ClosePeriodManual(ctx, eeg.ID, z.Zaehlpunkt, *pl.closeAt, "Service-API"); err != nil {
				return err
			}
		}
	case mpUpdate:
		mp := pl.existing
		prevAbgemeldet := mp.AbgemeldetAm
		mp.Energierichtung = z.Energierichtung
		mp.GenerationType = genTypeOf(z)
		if z.Strasse != nil {
			mp.Strasse = *z.Strasse
		}
		if z.Plz != nil {
			mp.Plz = *z.Plz
		}
		if z.Ort != nil {
			mp.Ort = *z.Ort
		}
		if z.Notizen != nil {
			mp.Notes = *z.Notizen
		}
		if z.Umspannwerk != nil {
			mp.Umspannwerk = *z.Umspannwerk
		}
		if z.Anlagenname != nil {
			mp.Anlagenname = *z.Anlagenname
		}
		if pl.closeAt != nil {
			mp.AbgemeldetAm = pl.closeAt
		}
		if pl.reopen {
			mp.AbgemeldetAm = nil
		}
		if pl.regChanged {
			mp.RegistriertSeit = &z.registriert
		}
		if err := md.MeterPoints.Update(ctx, mp); err != nil {
			return fmt.Errorf("zählpunkt %s ändern: %w", z.Zaehlpunkt, err)
		}
		if prevAbgemeldet == nil && mp.AbgemeldetAm != nil {
			if err := md.MeterPoints.ClosePeriodManual(ctx, eeg.ID, z.Zaehlpunkt, *mp.AbgemeldetAm, "Service-API"); err != nil {
				return err
			}
		} else if prevAbgemeldet != nil && mp.AbgemeldetAm == nil {
			if err := md.MeterPoints.ReopenPeriodManual(ctx, eeg.ID, z.Zaehlpunkt); err != nil {
				return err
			}
		}
		if pl.regChanged {
			if err := md.MeterPoints.SetPeriodStartManual(ctx, eeg.ID, z.Zaehlpunkt, z.registriert); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveTariff löst tarifplan_external_id auf (nil = Standardtarif).
func (md *MasterData) resolveTariff(ctx context.Context, eeg *domain.EEG, ext *string) (*uuid.UUID, error) {
	if ext == nil || *ext == "" {
		return nil, nil
	}
	id, err := md.Members.TariffIDByExternalID(ctx, eeg.ID, *ext)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &ValidationError{Errs: []FieldError{{Field: "tarifplan_external_id", Message: "Tarifplan unbekannt: " + *ext}}}
	}
	if err != nil {
		return nil, err
	}
	ok, err := md.Members.IsAssignableTariff(ctx, eeg.ID, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &ValidationError{Errs: []FieldError{{Field: "tarifplan_external_id", Message: "Tarifplan ist nicht aktiv (zuerst aktivieren)"}}}
	}
	return &id, nil
}

func uniqueConflict(err error) *ConflictError {
	if c, ok := repository.IsUniqueViolation(err); ok {
		switch c {
		case "members_eeg_kundenkonto_uidx":
			return &ConflictError{Msgs: []string{"kundenkonto ist in dieser EEG bereits vergeben"}}
		case "members_eeg_external_id_uidx":
			return &ConflictError{Msgs: []string{"external_id ist bereits vergeben"}}
		default:
			return &ConflictError{Msgs: []string{"mitglieds_nr ist in dieser EEG bereits vergeben (" + c + ")"}}
		}
	}
	return nil
}

// UpsertMember legt ein Mitglied an oder gleicht es ab (idempotent). Mit dryRun wird nichts geschrieben.
func (md *MasterData) UpsertMember(ctx context.Context, eeg *domain.EEG, p *parsedMember, dryRun bool) (*UpsertResult, error) {
	res := &UpsertResult{}
	adopted := false

	existing, err := md.Members.GetByExternalID(ctx, eeg.ID, p.ExternalID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	if errors.Is(err, repository.ErrNotFound) {
		existing = nil
		// Übernahme: gleiche Mitgliedsnummer ohne externe ID (z. B. per UI/Import angelegt)
		if p.MitgliedsNr != "" {
			byNr, err := md.Members.GetByEegAndMitgliedsNr(ctx, eeg.ID, p.MitgliedsNr)
			if err == nil {
				if ext, _ := md.Members.ExternalIDs(ctx, eeg.ID); ext[byNr.ID] != "" {
					return nil, &ConflictError{Msgs: []string{"mitglieds_nr gehört zu einem anderen Mitglied (external_id " + ext[byNr.ID] + ")"}}
				}
				existing, adopted = byNr, true
				res.Warnings = append(res.Warnings, Warning{Code: "member_adopted", Ref: p.ExternalID,
					Message: "bestehendes Mitglied mit gleicher mitglieds_nr übernommen"})
			}
		}
	}

	tariffID, err := md.resolveTariff(ctx, eeg, p.TarifplanExternalID)
	if err != nil {
		return nil, err
	}

	plans, ferrs, err := md.planMeterPoints(ctx, eeg, existing, p.mpDates)
	if err != nil {
		return nil, err
	}
	if len(ferrs) > 0 {
		return nil, &ValidationError{Errs: ferrs}
	}

	role := p.BusinessRole
	if role == "" {
		role = "privat"
	}

	if existing == nil {
		res.Created, res.Changed = true, true
		if dryRun {
			return res, nil
		}
		nr := p.MitgliedsNr
		if nr == "" {
			if nr, err = md.Members.NextMemberNumber(ctx, eeg.ID); err != nil {
				return nil, err
			}
		}
		status := p.Status
		if status == "" {
			status = "ACTIVE"
		}
		m := &domain.Member{
			EegID: eeg.ID, MitgliedsNr: nr, Kundenkonto: p.Kundenkonto, Name1: p.Name1, Name2: p.Name2, Email: p.Email,
			IBAN: p.IBAN, Strasse: p.Strasse, Plz: p.Plz, Ort: p.Ort, BusinessRole: role, UidNummer: p.UidNummer,
			Status: status, BeitrittsDatum: p.beitritt, AustrittsDatum: p.austritt, TariffScheduleID: tariffID,
			Titel: ptrStr(p.Titel), Telefon: ptrStr(p.Telefon), Kontoinhaber: ptrStr(p.Kontoinhaber), Bankname: ptrStr(p.Bankname),
		}
		if p.SepaMandat != nil {
			m.SepaMandateSignedAt, m.SepaMandateSignedIP, m.SepaMandateText = p.SepaMandat.UnterschriebenAm, p.SepaMandat.IP, p.SepaMandat.Text
		}
		if err := md.Members.CreateWithExternalID(ctx, m, p.ExternalID); err != nil {
			if ce := uniqueConflict(err); ce != nil {
				return nil, ce
			}
			return nil, fmt.Errorf("mitglied anlegen: %w", err)
		}
		for _, pl := range plans {
			if err := md.applyMeterPoint(ctx, eeg, m, pl); err != nil {
				return nil, err
			}
		}
		res.Member = m
		return res, nil
	}

	// --- Update ---
	changed := false
	next := *existing
	set := func(cur *string, v string) {
		if *cur != v {
			*cur, changed = v, true
		}
	}
	set(&next.Name1, p.Name1)
	set(&next.Name2, p.Name2)
	set(&next.Email, p.Email)
	set(&next.Strasse, p.Strasse)
	set(&next.Plz, p.Plz)
	set(&next.Ort, p.Ort)
	set(&next.UidNummer, p.UidNummer)
	for _, f := range []struct {
		cur *string
		in  *string
	}{{&next.Titel, p.Titel}, {&next.Telefon, p.Telefon}, {&next.Kontoinhaber, p.Kontoinhaber}, {&next.Bankname, p.Bankname}} {
		if f.in != nil { // fehlend = unverändert
			set(f.cur, *f.in)
		}
	}
	set(&next.BusinessRole, role)
	if p.MitgliedsNr != "" {
		set(&next.MitgliedsNr, p.MitgliedsNr)
	}
	if p.Kundenkonto != "" {
		set(&next.Kundenkonto, p.Kundenkonto)
	}
	if p.Status != "" {
		set(&next.Status, p.Status)
	}
	if !sameDate(existing.BeitrittsDatum, p.beitritt) {
		next.BeitrittsDatum, changed = p.beitritt, true
	}
	if !sameDate(existing.AustrittsDatum, p.austritt) {
		next.AustrittsDatum, changed = p.austritt, true
	}
	if !sameUUIDPtr(existing.TariffScheduleID, tariffID) {
		next.TariffScheduleID, changed = tariffID, true
	}
	ibanChanged := NormalizeIBAN(existing.IBAN) != p.IBAN
	if ibanChanged {
		next.IBAN, changed = p.IBAN, true
	}
	mandateChanged := p.SepaMandat != nil && (existing.SepaMandateSignedAt == nil || !existing.SepaMandateSignedAt.Equal(*p.SepaMandat.UnterschriebenAm) ||
		existing.SepaMandateSignedIP != p.SepaMandat.IP || existing.SepaMandateText != p.SepaMandat.Text)
	if mandateChanged {
		changed = true
	}
	hasMPChanges := false
	for _, pl := range plans {
		if pl.action != mpNone {
			hasMPChanges = true
		}
	}
	// aktive Zählpunkte des Mitglieds, die der Datensatz nicht nennt → nur Warnung, nie löschen
	inPayload := map[string]bool{}
	for _, z := range p.mpDates {
		inPayload[z.Zaehlpunkt] = true
	}
	if mps, err := md.MeterPoints.ListByMember(ctx, existing.ID); err == nil {
		for _, mp := range mps {
			if mp.AbgemeldetAm == nil && !inPayload[mp.Zaehlpunkt] {
				res.Warnings = append(res.Warnings, Warning{Code: "zaehlpunkt_missing", Ref: mp.Zaehlpunkt,
					Message: "Zählpunkt fehlt im Datensatz, bleibt aber aktiv — Abmeldung nur über abgemeldet_am"})
			}
		}
	}
	res.Changed = changed || hasMPChanges || adopted
	if dryRun || !res.Changed {
		res.Member = existing
		return res, nil
	}

	if ibanChanged {
		if err := md.Members.ArchiveMandate(ctx, existing, "iban_change_service"); err != nil {
			return nil, err
		}
	}
	if changed {
		if err := md.Members.Update(ctx, &next); err != nil {
			if ce := uniqueConflict(err); ce != nil {
				return nil, ce
			}
			return nil, err
		}
	}
	if ibanChanged {
		// neue IBAN ohne mitgeliefertes Mandat: Nachweis zurücksetzen (Mandat gilt als nicht bestätigt)
		if err := md.Members.ClearMandateSignature(ctx, existing.ID); err != nil {
			return nil, err
		}
		next.SepaMandateSignedAt, next.SepaMandateSignedIP, next.SepaMandateText = nil, "", ""
	}
	if mandateChanged {
		if err := md.Members.SetMandateFields(ctx, existing.ID, p.SepaMandat.UnterschriebenAm, p.SepaMandat.IP, p.SepaMandat.Text); err != nil {
			return nil, err
		}
		next.SepaMandateSignedAt, next.SepaMandateSignedIP, next.SepaMandateText = p.SepaMandat.UnterschriebenAm, p.SepaMandat.IP, p.SepaMandat.Text
	}
	if adopted {
		// Übernahme eines Mitglieds ohne externe ID
		if _, err := md.Members.SetExternalID(ctx, existing.ID, p.ExternalID); err != nil {
			if ce := uniqueConflict(err); ce != nil {
				return nil, ce
			}
			return nil, err
		}
	}
	for _, pl := range plans {
		if err := md.applyMeterPoint(ctx, eeg, &next, pl); err != nil {
			return nil, err
		}
	}
	res.Member = &next
	return res, nil
}
