package serviceapi

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// ---- Ausgabe-DTOs ----

type meterPointView struct {
	ID              string  `json:"id"`
	Zaehlpunkt      string  `json:"zaehlpunkt"`
	Energierichtung string  `json:"energierichtung"`
	Erzeugungsart   *string `json:"erzeugungsart,omitempty"`
	RegistriertSeit *string `json:"registriert_seit"`
	AbgemeldetAm    *string `json:"abgemeldet_am"`
	Strasse         string  `json:"strasse"`
	Plz             string  `json:"plz"`
	Ort             string  `json:"ort"`
	Notizen         string  `json:"notizen"`
	Umspannwerk     string  `json:"umspannwerk"`
	Anlagenname     string  `json:"anlagenname"`
}

type memberView struct {
	ID                  string               `json:"id"`
	ExternalID          string               `json:"external_id,omitempty"`
	MitgliedsNr         string               `json:"mitglieds_nr"`
	Kundenkonto         string               `json:"kundenkonto"`
	Name1               string               `json:"name1"`
	Name2               string               `json:"name2"`
	Titel               string               `json:"titel"`
	Email               string               `json:"email"`
	Telefon             string               `json:"telefon"`
	Kontoinhaber        string               `json:"kontoinhaber"`
	Bankname            string               `json:"bankname"`
	Strasse             string               `json:"strasse"`
	Plz                 string               `json:"plz"`
	Ort                 string               `json:"ort"`
	IBAN                string               `json:"iban"`
	BusinessRole        string               `json:"business_role"`
	UidNummer           string               `json:"uid_nummer"`
	Status              string               `json:"status"`
	BeitrittDatum       *string              `json:"beitritt_datum"`
	AustrittDatum       *string              `json:"austritt_datum"`
	TarifplanExternalID *string              `json:"tarifplan_external_id"`
	SepaMandat          *MandateProof        `json:"sepa_mandat,omitempty"`
	MitgliedsTyp        string               `json:"mitglieds_typ_abgeleitet"`
	EffectiveTariff     *effectiveTariffView `json:"effective_tariff,omitempty"`
	Zaehlpunkte         []meterPointView     `json:"zaehlpunkte"`
	Warnings            []Warning            `json:"warnings,omitempty"`
}

// effectiveTariffView: wirksamer Tarif des Mitglieds mit Quelle.
type effectiveTariffView struct {
	Quelle   string `json:"quelle"` // individualtarif | zugewiesen | standard | keiner
	PlanName string `json:"plan_name"`
}

func effectiveSource(src string) string {
	switch src {
	case "individual":
		return "individualtarif"
	case "assigned":
		return "zugewiesen"
	case "default":
		return "standard"
	default:
		return "keiner" // kein Plan: EEG-Flachpreise
	}
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func memberType(mps []domain.MeterPoint) string {
	cons, gen := false, false
	for _, mp := range mps {
		if mp.AbgemeldetAm != nil {
			continue
		}
		if mp.Energierichtung == "GENERATION" {
			gen = true
		} else {
			cons = true
		}
	}
	switch {
	case cons && gen:
		return "PROSUMER"
	case gen:
		return "PRODUCER"
	default:
		return "CONSUMER"
	}
}

// viewContext hält die EEG-weiten Nachschlagetabellen für die Mitglieds-Ausgabe.
type viewContext struct {
	extIDs    map[uuid.UUID]string
	tariffExt map[uuid.UUID]string
	effective map[uuid.UUID]domain.EffectiveTariff
	mps       map[uuid.UUID][]domain.MeterPoint
}

func (d *Deps) loadViewContext(ctx context.Context, eegID uuid.UUID) (*viewContext, error) {
	vc := &viewContext{mps: map[uuid.UUID][]domain.MeterPoint{}}
	var err error
	if vc.extIDs, err = d.Master.Members.ExternalIDs(ctx, eegID); err != nil {
		return nil, err
	}
	if vc.tariffExt, err = d.Master.Members.TariffExternalIDs(ctx, eegID); err != nil {
		return nil, err
	}
	if vc.effective, err = d.Master.Members.EffectiveTariffs(ctx, eegID); err != nil {
		return nil, err
	}
	all, err := d.Master.MeterPoints.ListByEeg(ctx, eegID)
	if err != nil {
		return nil, err
	}
	for _, mp := range all {
		vc.mps[mp.MemberID] = append(vc.mps[mp.MemberID], mp)
	}
	return vc, nil
}

func toMemberView(m domain.Member, vc *viewContext) memberView {
	v := memberView{
		ID: m.ID.String(), ExternalID: vc.extIDs[m.ID], MitgliedsNr: m.MitgliedsNr, Kundenkonto: m.Kundenkonto,
		Name1: m.Name1, Name2: m.Name2, Titel: m.Titel, Telefon: m.Telefon, Kontoinhaber: m.Kontoinhaber, Bankname: m.Bankname,
		Email: m.Email, Strasse: m.Strasse, Plz: m.Plz, Ort: m.Ort, IBAN: m.IBAN,
		BusinessRole: m.BusinessRole, UidNummer: m.UidNummer, Status: m.Status,
		BeitrittDatum: dateStr(m.BeitrittsDatum), AustrittDatum: dateStr(m.AustrittsDatum),
		Zaehlpunkte: []meterPointView{},
	}
	if m.TariffScheduleID != nil {
		if ext, ok := vc.tariffExt[*m.TariffScheduleID]; ok {
			v.TarifplanExternalID = &ext
		}
	}
	if m.SepaMandateSignedAt != nil {
		v.SepaMandat = &MandateProof{UnterschriebenAm: m.SepaMandateSignedAt, IP: m.SepaMandateSignedIP, Text: m.SepaMandateText}
	}
	if et, ok := vc.effective[m.ID]; ok {
		v.EffectiveTariff = &effectiveTariffView{Quelle: effectiveSource(et.Source), PlanName: et.Name}
	}
	mps := vc.mps[m.ID]
	sort.Slice(mps, func(i, j int) bool { return mps[i].Zaehlpunkt < mps[j].Zaehlpunkt })
	for _, mp := range mps {
		v.Zaehlpunkte = append(v.Zaehlpunkte, meterPointView{
			ID: mp.ID.String(), Zaehlpunkt: mp.Zaehlpunkt, Energierichtung: mp.Energierichtung, Erzeugungsart: mp.GenerationType,
			RegistriertSeit: dateStr(mp.RegistriertSeit), AbgemeldetAm: dateStr(mp.AbgemeldetAm),
			Strasse: mp.Strasse, Plz: mp.Plz, Ort: mp.Ort, Notizen: mp.Notes,
			Umspannwerk: mp.Umspannwerk, Anlagenname: mp.Anlagenname,
		})
	}
	v.MitgliedsTyp = memberType(mps)
	return v
}

// ---- Fehler-Mapping ----

// writeSyncError übersetzt Fehler des Stammdaten-Abgleichs in Problem-Antworten.
func writeSyncError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *ValidationError
	var ce *ConflictError
	switch {
	case errors.As(err, &ve):
		WriteValidation(w, r, ve.Errs)
	case errors.As(err, &ce):
		WriteProblem(w, r, http.StatusConflict, CodeConflict, "Konflikt", strings.Join(ce.Msgs, "; "))
	default:
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
	}
}

func syncErrorMessages(err error) []string {
	var ve *ValidationError
	var ce *ConflictError
	switch {
	case errors.As(err, &ve):
		msgs := make([]string, 0, len(ve.Errs))
		for _, e := range ve.Errs {
			msgs = append(msgs, e.Field+": "+e.Message)
		}
		return msgs
	case errors.As(err, &ce):
		return ce.Msgs
	default:
		return []string{"interner Fehler"}
	}
}

// ---- Handler ----

func (d *Deps) viewOne(w http.ResponseWriter, r *http.Request, eeg *domain.EEG, m domain.Member, status int, warnings []Warning) {
	vc, err := d.loadViewContext(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	v := toMemberView(m, vc)
	v.Warnings = warnings
	writeJSON(w, status, v)
}

func (d *Deps) memberByExternalID(w http.ResponseWriter, r *http.Request, eeg *domain.EEG) (*domain.Member, bool) {
	ext := chi.URLParam(r, "memberExternalId")
	m, err := d.Master.Members.GetByExternalID(r.Context(), eeg.ID, ext)
	if errors.Is(err, repository.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Mitglied nicht gefunden")
		return nil, false
	}
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return nil, false
	}
	return m, true
}

func (d *Deps) getMember(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	m, ok := d.memberByExternalID(w, r, eeg)
	if !ok {
		return
	}
	d.viewOne(w, r, eeg, *m, http.StatusOK, nil)
}

func (d *Deps) listMembers(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	page, ok := ParsePage(w, r)
	if !ok {
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && !oneOf(status, memberStatus) {
		WriteValidation(w, r, []FieldError{{Field: "status", Message: "erlaubt: ACTIVE, INACTIVE"}})
		return
	}
	all, err := d.Master.Members.ListByEeg(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.Before(all[j].CreatedAt)
		}
		return all[i].ID.String() < all[j].ID.String()
	})
	vc, err := d.loadViewContext(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := make([]memberView, 0, page.Limit)
	var next *string
	var last *domain.Member
	for i := range all {
		m := &all[i]
		if status != "" && m.Status != status {
			continue
		}
		if page.Cursor != nil {
			if m.CreatedAt.Before(page.Cursor.T) || (m.CreatedAt.Equal(page.Cursor.T) && m.ID.String() <= page.Cursor.ID.String()) {
				continue
			}
		}
		if len(items) == page.Limit {
			c := EncodeCursor(Cursor{T: last.CreatedAt, ID: last.ID})
			next = &c
			break
		}
		items = append(items, toMemberView(*m, vc))
		last = m
	}
	writeJSON(w, http.StatusOK, Page[memberView]{Items: items, NextCursor: next})
}

func (d *Deps) putMember(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	var in MemberUpsert
	if !DecodeJSON(w, r, &in) {
		return
	}
	// externe ID aus dem Pfad ist maßgeblich; steht sie auch im Body, muss sie übereinstimmen
	pathExt := chi.URLParam(r, "memberExternalId")
	if in.ExternalID == "" {
		in.ExternalID = pathExt
	} else if in.ExternalID != pathExt {
		WriteValidation(w, r, []FieldError{{Field: "external_id", Message: "weicht von der ID im Pfad ab"}})
		return
	}
	p, errs := validateMember(in, "")
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	res, err := d.Master.UpsertMember(r.Context(), eeg, p, false)
	if err != nil {
		writeSyncError(w, r, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	// Ergebnis frisch laden (Zählpunkte, wirksamer Tarif)
	m, err := d.Master.Members.GetByExternalID(r.Context(), eeg.ID, p.ExternalID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.viewOne(w, r, eeg, *m, status, res.Warnings)
}

func (d *Deps) deactivateMember(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	m, ok := d.memberByExternalID(w, r, eeg)
	if !ok {
		return
	}
	date := time.Now().In(viennaLoc())
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	if s := r.URL.Query().Get("austritt_datum"); s != "" {
		t, err := parseDate(s)
		if err != nil {
			WriteValidation(w, r, []FieldError{{Field: "austritt_datum", Message: "Format YYYY-MM-DD"}})
			return
		}
		day = *t
	}
	m.Status = "INACTIVE"
	m.AustrittsDatum = &day
	if err := d.Master.Members.Update(r.Context(), m); err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	d.viewOne(w, r, eeg, *m, http.StatusOK, nil)
}

var viennaLocation *time.Location

func viennaLoc() *time.Location {
	if viennaLocation == nil {
		loc, err := time.LoadLocation("Europe/Vienna")
		if err != nil {
			loc = time.UTC
		}
		viennaLocation = loc
	}
	return viennaLocation
}

// ---- Bulk ----

type bulkRequest struct {
	Prune   bool           `json:"prune"`
	DryRun  bool           `json:"dry_run"`
	Members []MemberUpsert `json:"members"`
}

type bulkFailure struct {
	ExternalID string   `json:"external_id"`
	Errors     []string `json:"errors"`
}

type bulkResult struct {
	Created     int           `json:"created"`
	Updated     int           `json:"updated"`
	Unchanged   int           `json:"unchanged"`
	Deactivated int           `json:"deactivated"`
	Failed      []bulkFailure `json:"failed"`
	Warnings    []Warning     `json:"warnings"`
}

func (d *Deps) bulkMembers(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	var req bulkRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if len(req.Members) == 0 || len(req.Members) > maxBulkMembers {
		WriteValidation(w, r, []FieldError{{Field: "members", Message: "1 bis 500 Einträge erforderlich"}})
		return
	}
	res := bulkResult{Failed: []bulkFailure{}, Warnings: []Warning{}}
	seen := map[string]bool{}
	for i, in := range req.Members {
		p, errs := validateMember(in, "")
		ext := strings.TrimSpace(in.ExternalID)
		if len(errs) == 0 && seen[p.ExternalID] {
			errs = []FieldError{{Field: "external_id", Message: "im Request doppelt"}}
		}
		if len(errs) > 0 {
			msgs := make([]string, 0, len(errs))
			for _, e := range errs {
				msgs = append(msgs, e.Field+": "+e.Message)
			}
			res.Failed = append(res.Failed, bulkFailure{ExternalID: ext, Errors: msgs})
			continue
		}
		seen[p.ExternalID] = true
		ur, err := d.Master.UpsertMember(r.Context(), eeg, p, req.DryRun)
		if err != nil {
			var ve *ValidationError
			var ce *ConflictError
			if !errors.As(err, &ve) && !errors.As(err, &ce) {
				WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler",
					"Abbruch bei Eintrag "+itoa(i)+"; bereits verarbeitete Einträge sind gespeichert — Wiederholung ist gefahrlos (idempotent)")
				return
			}
			res.Failed = append(res.Failed, bulkFailure{ExternalID: p.ExternalID, Errors: syncErrorMessages(err)})
			continue
		}
		switch {
		case ur.Created:
			res.Created++
		case ur.Changed:
			res.Updated++
		default:
			res.Unchanged++
		}
		for _, wn := range ur.Warnings {
			if wn.Ref == "" {
				wn.Ref = p.ExternalID
			}
			res.Warnings = append(res.Warnings, wn)
		}
	}
	if req.Prune {
		if err := d.prune(r.Context(), eeg, seen, req.DryRun, &res); err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
			return
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// prune setzt verwaltete Mitglieder (mit externer ID), die nicht im Request stehen, auf INACTIVE —
// sofern sie keine offenen Rechnungen haben. Mitglieder ohne externe ID bleiben unberührt.
func (d *Deps) prune(ctx context.Context, eeg *domain.EEG, present map[string]bool, dryRun bool, res *bulkResult) error {
	ext, err := d.Master.Members.ExternalIDs(ctx, eeg.ID)
	if err != nil {
		return err
	}
	all, err := d.Master.Members.ListByEeg(ctx, eeg.ID)
	if err != nil {
		return err
	}
	today := time.Now().In(viennaLoc())
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	for i := range all {
		m := all[i]
		e, managed := ext[m.ID]
		if !managed || present[e] || m.Status != "ACTIVE" {
			continue
		}
		n, err := d.Master.Members.CountOpenInvoices(ctx, m.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			res.Warnings = append(res.Warnings, Warning{Code: "prune_skipped_open_invoices", Ref: e,
				Message: "nicht deaktiviert: offene Rechnungen vorhanden"})
			continue
		}
		if !dryRun {
			m.Status = "INACTIVE"
			if m.AustrittsDatum == nil {
				m.AustrittsDatum = &day
			}
			if err := d.Master.Members.Update(ctx, &m); err != nil {
				return err
			}
		}
		res.Deactivated++
	}
	return nil
}
