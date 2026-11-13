package serviceapi

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

var granularities = []string{"annual", "monthly", "daily", "quarter_hour"}

const (
	maxTariffEntries = 20000
	maxPriceCt       = 10000.0
)

// TariffPrice ist ein Preis innerhalb eines Zeitfensters [gueltig_ab, gueltig_bis).
type TariffPrice struct {
	GueltigAb                time.Time `json:"gueltig_ab"`
	GueltigBis               time.Time `json:"gueltig_bis"`
	ArbeitspreisCtKwh        float64   `json:"arbeitspreis_ct_kwh"`
	EinspeiseverguetungCtKwh float64   `json:"einspeiseverguetung_ct_kwh"`
}

// TariffOverrides: nil/fehlend = erbt von der nächsten Ebene, 0 = befreit.
type TariffOverrides struct {
	FreikontingentKwh             *float64 `json:"freikontingent_kwh"`
	RabattPct                     *float64 `json:"rabatt_pct"`
	FixgebuehrEur                 *float64 `json:"fixgebuehr_eur"`
	MitgliedsbeitragEur           *float64 `json:"mitgliedsbeitrag_eur"`
	ZaehlpunktsgebuehrEur         *float64 `json:"zaehlpunktsgebuehr_eur"`
	ServicegebuehrBezugCtKwh      *float64 `json:"servicegebuehr_bezug_ct_kwh"`
	ServicegebuehrEinspeisungCtKw *float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
}

// TariffPlanUpsert ist der gewünschte Zustand eines Plans (Vollersatz inkl. Preisverlauf).
type TariffPlanUpsert struct {
	Name          string        `json:"name"`
	Granularitaet string        `json:"granularitaet"`
	IstStandard   bool          `json:"ist_standard"`
	Aktiv         *bool         `json:"aktiv"`
	Preise        []TariffPrice `json:"preise"`
	TariffOverrides
}

func (o TariffOverrides) any() bool {
	return o.FreikontingentKwh != nil || o.RabattPct != nil || o.FixgebuehrEur != nil || o.MitgliedsbeitragEur != nil ||
		o.ZaehlpunktsgebuehrEur != nil || o.ServicegebuehrBezugCtKwh != nil || o.ServicegebuehrEinspeisungCtKw != nil
}

func (o TariffOverrides) toRepo() repository.PlanOverrides {
	return repository.PlanOverrides{
		FreeKwh: o.FreikontingentKwh, DiscountPct: o.RabattPct, MeterFeeEur: o.FixgebuehrEur,
		ParticipationFeeEur: o.MitgliedsbeitragEur, ZaehlpunktsGebuehrEur: o.ZaehlpunktsgebuehrEur,
		ServicegebuehrBezugCtKwh: o.ServicegebuehrBezugCtKwh, ServicegebuehrEinspeisungCtKwh: o.ServicegebuehrEinspeisungCtKw,
	}
}

// aligned prüft, ob t zur Granularität passt (Wiener Ortszeit; Jahres-/Monats-/Tagesgrenzen = Wiener Mitternacht).
func aligned(t time.Time, gran string, loc *time.Location) bool {
	l := t.In(loc)
	if l.Nanosecond() != 0 || l.Second() != 0 {
		return false
	}
	switch gran {
	case "annual":
		return l.Month() == time.January && l.Day() == 1 && l.Hour() == 0 && l.Minute() == 0
	case "monthly":
		return l.Day() == 1 && l.Hour() == 0 && l.Minute() == 0
	case "daily":
		return l.Hour() == 0 && l.Minute() == 0
	default: // quarter_hour
		return l.Minute()%15 == 0
	}
}

// validatePlan prüft einen Plan und liefert die Preiseinträge sortiert. individual: Individualtarif
// (kein ist_standard). Der Standardtarif darf keine Gebühren-Overrides tragen.
func validatePlan(in TariffPlanUpsert, individual bool) (domain.TariffSchedule, []domain.TariffEntry, []FieldError) {
	var errs []FieldError
	add := func(f, m string) { errs = append(errs, FieldError{Field: f, Message: m}) }
	name := clean(in.Name)
	if name == "" || len(name) > 200 {
		add("name", "erforderlich, höchstens 200 Zeichen")
	}
	gran := in.Granularitaet
	if gran == "" {
		gran = "monthly"
	}
	if !oneOf(gran, granularities) {
		add("granularitaet", "erlaubt: "+strings.Join(granularities, ", "))
	}
	if individual && in.IstStandard {
		add("ist_standard", "nicht für Individualtarife")
	}
	if in.IstStandard && in.TariffOverrides.any() {
		add("ist_standard", "Der Standardtarif darf keine Gebühren-Overrides enthalten (Gebühren stehen in der EEG-Konfiguration)")
	}
	if in.IstStandard && in.Aktiv != nil && !*in.Aktiv {
		add("aktiv", "Der Standardtarif ist immer aktiv")
	}
	check := func(field string, v *float64, max float64) {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > max) {
			add(field, fmt.Sprintf("muss zwischen 0 und %g liegen", max))
		}
	}
	check("freikontingent_kwh", in.FreikontingentKwh, 1e9)
	check("rabatt_pct", in.RabattPct, 100)
	check("fixgebuehr_eur", in.FixgebuehrEur, 1e6)
	check("mitgliedsbeitrag_eur", in.MitgliedsbeitragEur, 1e6)
	check("zaehlpunktsgebuehr_eur", in.ZaehlpunktsgebuehrEur, 1e6)
	check("servicegebuehr_bezug_ct_kwh", in.ServicegebuehrBezugCtKwh, maxPriceCt)
	check("servicegebuehr_einspeisung_ct_kwh", in.ServicegebuehrEinspeisungCtKw, maxPriceCt)

	if len(in.Preise) > maxTariffEntries {
		add("preise", fmt.Sprintf("höchstens %d Einträge", maxTariffEntries))
		return domain.TariffSchedule{}, nil, errs
	}
	loc := viennaLoc()
	entries := make([]domain.TariffEntry, 0, len(in.Preise))
	for i, p := range in.Preise {
		f := fmt.Sprintf("preise[%d].", i)
		if p.GueltigAb.IsZero() || p.GueltigBis.IsZero() {
			add(f+"gueltig_ab", "gueltig_ab und gueltig_bis sind erforderlich (RFC 3339 mit Zeitzone)")
			continue
		}
		if !p.GueltigAb.Before(p.GueltigBis) {
			add(f+"gueltig_bis", "muss nach gueltig_ab liegen")
		}
		if oneOf(gran, granularities) {
			if !aligned(p.GueltigAb, gran, loc) {
				add(f+"gueltig_ab", "passt nicht zur Granularität "+gran+" (Wiener Ortszeit)")
			}
			if !aligned(p.GueltigBis, gran, loc) {
				add(f+"gueltig_bis", "passt nicht zur Granularität "+gran+" (Wiener Ortszeit)")
			}
		}
		for fld, v := range map[string]float64{"arbeitspreis_ct_kwh": p.ArbeitspreisCtKwh, "einspeiseverguetung_ct_kwh": p.EinspeiseverguetungCtKwh} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > maxPriceCt {
				add(f+fld, fmt.Sprintf("muss zwischen 0 und %g liegen", maxPriceCt))
			}
		}
		entries = append(entries, domain.TariffEntry{ValidFrom: p.GueltigAb, ValidUntil: p.GueltigBis,
			EnergyPrice: p.ArbeitspreisCtKwh, ProducerPrice: p.EinspeiseverguetungCtKwh})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ValidFrom.Before(entries[j].ValidFrom) })
	for i := 1; i < len(entries); i++ {
		if entries[i].ValidFrom.Before(entries[i-1].ValidUntil) {
			add("preise", fmt.Sprintf("Überlappung: Eintrag ab %s beginnt vor dem Ende des vorherigen (%s) — Zeiträume würden doppelt bewertet",
				entries[i].ValidFrom.Format(time.RFC3339), entries[i-1].ValidUntil.Format(time.RFC3339)))
			break
		}
	}
	return domain.TariffSchedule{Name: name, Granularity: gran}, entries, errs
}

// ---- Ausgabe ----

type planView struct {
	ID                  string        `json:"id"`
	ExternalID          *string       `json:"external_id"`
	Name                string        `json:"name"`
	Granularitaet       string        `json:"granularitaet"`
	IstStandard         bool          `json:"ist_standard"`
	Aktiv               bool          `json:"aktiv"`
	ZugewieseneMitglied int           `json:"zugewiesene_mitglieder"`
	Preise              []TariffPrice `json:"preise"`
	TariffOverrides
}

func toPlanView(s domain.TariffSchedule, ext *string) planView {
	v := planView{
		ID: s.ID.String(), ExternalID: ext, Name: s.Name, Granularitaet: s.Granularity, IstStandard: s.IsDefault, Aktiv: s.IsActive,
		ZugewieseneMitglied: s.AssignedMemberCount, Preise: []TariffPrice{},
		TariffOverrides: TariffOverrides{
			FreikontingentKwh: s.FreeKwhOverride, RabattPct: s.DiscountPctOverride, FixgebuehrEur: s.MeterFeeEurOverride,
			MitgliedsbeitragEur: s.ParticipationFeeEurOverride, ZaehlpunktsgebuehrEur: s.ZaehlpunktsGebuehrOverride,
			ServicegebuehrBezugCtKwh: s.ServicegebuehrBezugCtKwhOverride, ServicegebuehrEinspeisungCtKw: s.ServicegebuehrEinspeisungCtKwhOverride,
		},
	}
	for _, e := range s.Entries {
		v.Preise = append(v.Preise, TariffPrice{GueltigAb: e.ValidFrom.In(viennaLoc()), GueltigBis: e.ValidUntil.In(viennaLoc()),
			ArbeitspreisCtKwh: e.EnergyPrice, EinspeiseverguetungCtKwh: e.ProducerPrice})
	}
	return v
}

func writePlanError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, repository.ErrDefaultPlanChange), errors.Is(err, repository.ErrPlanHasMembers):
		WriteProblem(w, r, http.StatusConflict, CodeInvalidState, "Plan nicht änderbar", err.Error())
	default:
		if c, ok := repository.IsUniqueViolation(err); ok {
			WriteProblem(w, r, http.StatusConflict, CodeConflict, "Konflikt", "Eindeutigkeit verletzt ("+c+")")
			return
		}
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
	}
}

// loadPlan lädt Plan inkl. Preisverlauf und Zuweisungszähler.
func (d *Deps) loadPlan(r *http.Request, eegID, id uuid.UUID, ext string) (*planView, error) {
	s, err := d.Master.Tariffs.GetWithEntries(r.Context(), id)
	if err != nil || s == nil || s.EegID != eegID {
		return nil, repository.ErrNotFound
	}
	n, err := d.Master.Tariffs.CountAssignedMembers(r.Context(), id)
	if err != nil {
		return nil, err
	}
	s.AssignedMemberCount = n
	v := toPlanView(*s, &ext)
	return &v, nil
}

func (d *Deps) listPlans(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	list, err := d.Master.Tariffs.ListByEeg(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	exts, err := d.Master.Members.TariffExternalIDs(r.Context(), eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	items := make([]planView, 0, len(list))
	for _, s := range list {
		full, err := d.Master.Tariffs.GetWithEntries(r.Context(), s.ID)
		if err != nil || full == nil {
			continue
		}
		full.AssignedMemberCount = s.AssignedMemberCount
		var ext *string
		if e, ok := exts[s.ID]; ok {
			ext = &e
		}
		items = append(items, toPlanView(*full, ext))
	}
	writeJSON(w, http.StatusOK, Page[planView]{Items: items})
}

func (d *Deps) getPlan(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	ext := chi.URLParam(r, "planExternalId")
	id, err := d.Master.Tariffs.PlanIDByExternalID(r.Context(), eeg.ID, nil, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	v, err := d.loadPlan(r, eeg.ID, id, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) planLookupError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden", "Tarifplan nicht gefunden")
		return
	}
	WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
}

func (d *Deps) putPlan(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	ext := chi.URLParam(r, "planExternalId")
	if len(ext) > 100 || ext == "" {
		WriteValidation(w, r, []FieldError{{Field: "planExternalId", Message: "1–100 Zeichen"}})
		return
	}
	var in TariffPlanUpsert
	if !DecodeJSON(w, r, &in) {
		return
	}
	sched, entries, errs := validatePlan(in, false)
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	active := in.Aktiv == nil || *in.Aktiv
	id, created, err := d.Master.Tariffs.UpsertPlan(r.Context(), eeg.ID, nil, ext, repository.PlanWrite{
		Name: sched.Name, Granularity: sched.Granularity, Overrides: in.TariffOverrides.toRepo(),
		Entries: entries, Standard: in.IstStandard, Active: active || in.IstStandard,
	})
	if err != nil {
		writePlanError(w, r, err)
		return
	}
	v, err := d.loadPlan(r, eeg.ID, id, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, v)
}

func (d *Deps) deletePlan(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	id, err := d.Master.Tariffs.PlanIDByExternalID(r.Context(), eeg.ID, nil, chi.URLParam(r, "planExternalId"))
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	if err := d.Master.Tariffs.DeletePlan(r.Context(), eeg.ID, id); err != nil {
		writePlanError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Individualtarif ----

func individualExternalID(memberExt string) string { return "individual:" + memberExt }

func (d *Deps) getIndividualTariff(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	m, ok := d.memberByExternalID(w, r, eeg)
	if !ok {
		return
	}
	ext := individualExternalID(chi.URLParam(r, "memberExternalId"))
	id, err := d.Master.Tariffs.PlanIDByExternalID(r.Context(), eeg.ID, &m.ID, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	v, err := d.loadPlan(r, eeg.ID, id, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (d *Deps) putIndividualTariff(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	m, ok := d.memberByExternalID(w, r, eeg)
	if !ok {
		return
	}
	var in TariffPlanUpsert
	if !DecodeJSON(w, r, &in) {
		return
	}
	sched, entries, errs := validatePlan(in, true)
	if len(errs) > 0 {
		WriteValidation(w, r, errs)
		return
	}
	ext := individualExternalID(chi.URLParam(r, "memberExternalId"))
	id, created, err := d.Master.Tariffs.UpsertPlan(r.Context(), eeg.ID, &m.ID, ext, repository.PlanWrite{
		Name: sched.Name, Granularity: sched.Granularity, Overrides: in.TariffOverrides.toRepo(),
		Entries: entries, Active: in.Aktiv == nil || *in.Aktiv,
	})
	if err != nil {
		writePlanError(w, r, err)
		return
	}
	v, err := d.loadPlan(r, eeg.ID, id, ext)
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, v)
}

func (d *Deps) deleteIndividualTariff(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	m, ok := d.memberByExternalID(w, r, eeg)
	if !ok {
		return
	}
	id, err := d.Master.Tariffs.PlanIDByExternalID(r.Context(), eeg.ID, &m.ID, individualExternalID(chi.URLParam(r, "memberExternalId")))
	if err != nil {
		d.planLookupError(w, r, err)
		return
	}
	if err := d.Master.Tariffs.DeletePlan(r.Context(), eeg.ID, id); err != nil {
		writePlanError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
