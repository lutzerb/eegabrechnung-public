package handler

// App-Schnittstelle: Stammdaten, Energie und Rechnungen je Mitglied für ein App-Backend.
// Damit braucht ein App-Backend keinen Datenbankzugang zur Installation; es reicht der
// API-Schlüssel aus /admin/app-backends. Felder und Rechenwege wie im Mitgliederportal:
//
//   GET /api/v1/app-backend/eegs                                  Gemeinschaften der Organisation
//   GET /api/v1/app-backend/members/{ref}                         Mitglied, Gemeinschaft, Zählpunkte
//   GET /api/v1/app-backend/members/{ref}/energy?from=&to=&granularity=   wie /public/portal/energy
//   GET /api/v1/app-backend/members/{ref}/community-energy?from=&to=&granularity=
//                                                                 wie /public/portal/community-energy
//   GET /api/v1/app-backend/members/{ref}/invoices                wie /public/portal/invoices, ohne Dateipfade
//
// Zugriff, Grenzen und Fehler wie bei den übrigen Daten je Mitglied (appBackendMember).
// Bewusst nicht enthalten: IBAN, Anschrift, UID-Nummer und SEPA-Mandat.

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// appBackendEEG is a community as an app shows it (e.g. for choosing the EEG at login).
type appBackendEEG struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	LegalName       string    `json:"legal_name"`
	GemeinschaftTyp string    `json:"gemeinschaft_typ"`
	IsDemo          bool      `json:"is_demo"`
	PortalURL       string    `json:"portal_url"`
}

// appBackendFeatures tells the app which optional views the community has switched on.
type appBackendFeatures struct {
	CommunityStats bool `json:"community_stats"`
	LoadPeaks      bool `json:"load_peaks"`
}

type appBackendMemberProfile struct {
	MemberRef      uuid.UUID          `json:"member_ref"`
	MemberNo       string             `json:"member_no"`
	Name1          string             `json:"name1"`
	Name2          string             `json:"name2"`
	Email          string             `json:"email"`
	Status         string             `json:"status"`
	BusinessRole   string             `json:"business_role"`
	BeitrittsDatum *time.Time         `json:"beitritts_datum,omitempty"`
	AustrittsDatum *time.Time         `json:"austritts_datum,omitempty"`
	EEG            appBackendEEG      `json:"eeg"`
	Features       appBackendFeatures `json:"features"`
	MeterPoints    []portalMeterPoint `json:"meter_points"`
}

// newAppBackendEEG maps a community to its app view.
func newAppBackendEEG(e *domain.EEG) appBackendEEG {
	return appBackendEEG{
		ID: e.ID, Name: e.DisplayNameOrName(), LegalName: e.Name, GemeinschaftTyp: e.GemeinschaftTyp,
		IsDemo: e.IsDemo, PortalURL: portalLoginURL(e.PortalBaseURL),
	}
}

// newAppBackendMemberProfile copies only the fields an app may show; IBAN, address, UID
// number and SEPA mandate stay out on purpose.
func newAppBackendMemberProfile(m *domain.Member, e *domain.EEG, loadPeaks bool, mps []portalMeterPoint) appBackendMemberProfile {
	if mps == nil {
		mps = []portalMeterPoint{}
	}
	return appBackendMemberProfile{
		MemberRef: m.ID, MemberNo: m.MitgliedsNr, Name1: m.Name1, Name2: m.Name2,
		Email: m.Email, Status: m.Status, BusinessRole: m.BusinessRole,
		BeitrittsDatum: m.BeitrittsDatum, AustrittsDatum: m.AustrittsDatum,
		EEG:         newAppBackendEEG(e),
		Features:    appBackendFeatures{CommunityStats: e.PortalShowCommunityStats, LoadPeaks: loadPeaks},
		MeterPoints: mps,
	}
}

// AppBackendEEGs handles GET /api/v1/app-backend/eegs → the communities of the backend's
// organization, demo communities included (marked), sorted by name.
func (h *MemberPortalHandler) AppBackendEEGs(w http.ResponseWriter, r *http.Request) {
	b := appBackendFromContext(r.Context())
	if b == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.appBackendLimits.DataPerBackend != nil && !h.appBackendLimits.DataPerBackend.Allow(b.ID.String()) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	list, err := h.eegRepo.List(r.Context(), b.OrganizationID)
	if err != nil {
		slog.Error("app backend: listing communities failed", "error", err, "app_backend_id", b.ID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	out := make([]appBackendEEG, 0, len(list))
	for _, e := range list {
		out = append(out, newAppBackendEEG(&e))
	}
	jsonOK(w, out)
}

// AppBackendMemberProfile handles GET /api/v1/app-backend/members/{ref}.
func (h *MemberPortalHandler) AppBackendMemberProfile(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	member, err := h.memberRepo.GetByID(r.Context(), memberID)
	if err != nil {
		slog.Error("app backend: member lookup failed", "error", err, "member_ref", memberID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	eeg, err := h.eegRepo.GetByIDInternal(r.Context(), eegID)
	if err != nil {
		slog.Error("app backend: community lookup failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	loadPeaks, err := h.eegRepo.LoadPeakPortalEnabled(r.Context(), eegID)
	if err != nil {
		slog.Error("app backend: load peak switch lookup failed", "error", err, "eeg_id", eegID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	mps, err := h.memberMeterPoints(r.Context(), memberID, eegID)
	if err != nil {
		slog.Error("app backend: meter points lookup failed", "error", err, "member_ref", memberID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, newAppBackendMemberProfile(member, eeg, loadPeaks, mps))
}

// AppBackendMemberEnergy handles GET /api/v1/app-backend/members/{ref}/energy.
func (h *MemberPortalHandler) AppBackendMemberEnergy(w http.ResponseWriter, r *http.Request) {
	memberID, _, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	h.writeMemberEnergy(w, r, memberID)
}

// AppBackendCommunityEnergy handles GET /api/v1/app-backend/members/{ref}/community-energy;
// 403 while the community has not switched on its statistics for the portal.
func (h *MemberPortalHandler) AppBackendCommunityEnergy(w http.ResponseWriter, r *http.Request) {
	_, eegID, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	h.writeCommunityEnergy(w, r, eegID)
}

// appBackendInvoice is an invoice as an app shows it: the fields of /public/portal/invoices
// (same names) without server file paths and without the internal SEPA return notes.
type appBackendInvoice struct {
	ID                   uuid.UUID  `json:"id"`
	MemberID             uuid.UUID  `json:"member_id"`
	EegID                uuid.UUID  `json:"eeg_id"`
	PeriodStart          time.Time  `json:"period_start"`
	PeriodEnd            time.Time  `json:"period_end"`
	TotalKwh             float64    `json:"total_kwh"`
	TotalAmount          float64    `json:"total_amount"`
	NetAmount            float64    `json:"net_amount"`
	VatAmount            float64    `json:"vat_amount"`
	VatPctApplied        float64    `json:"vat_pct_applied"`
	ConsumptionKwh       float64    `json:"consumption_kwh"`
	GenerationKwh        float64    `json:"generation_kwh"`
	ConsumptionNetAmount float64    `json:"consumption_net_amount"`
	GenerationNetAmount  float64    `json:"generation_net_amount"`
	ConsumptionVatPct    float64    `json:"consumption_vat_pct"`
	ConsumptionVatAmount float64    `json:"consumption_vat_amount"`
	GenerationVatPct     float64    `json:"generation_vat_pct"`
	GenerationVatAmount  float64    `json:"generation_vat_amount"`
	HasPDF               bool       `json:"has_pdf"`
	SentAt               *time.Time `json:"sent_at,omitempty"`
	InvoiceNumber        *int       `json:"invoice_number,omitempty"`
	Status               string     `json:"status"`
	DocumentType         string     `json:"document_type"`
	CreatedAt            time.Time  `json:"created_at"`
	PaidAt               *time.Time `json:"paid_at,omitempty"`
	SepaReturnAt         *time.Time `json:"sepa_return_at,omitempty"`
}

func newAppBackendInvoice(i *domain.Invoice) appBackendInvoice {
	return appBackendInvoice{
		ID: i.ID, MemberID: i.MemberID, EegID: i.EegID, PeriodStart: i.PeriodStart, PeriodEnd: i.PeriodEnd,
		TotalKwh: i.TotalKwh, TotalAmount: i.TotalAmount, NetAmount: i.NetAmount, VatAmount: i.VatAmount,
		VatPctApplied: i.VatPctApplied, ConsumptionKwh: i.ConsumptionKwh, GenerationKwh: i.GenerationKwh,
		ConsumptionNetAmount: i.ConsumptionNetAmount, GenerationNetAmount: i.GenerationNetAmount,
		ConsumptionVatPct: i.ConsumptionVatPct, ConsumptionVatAmount: i.ConsumptionVatAmount,
		GenerationVatPct: i.GenerationVatPct, GenerationVatAmount: i.GenerationVatAmount,
		HasPDF: i.PdfPath != "", SentAt: i.SentAt, InvoiceNumber: i.InvoiceNumber, Status: i.Status,
		DocumentType: i.DocumentType, CreatedAt: i.CreatedAt, PaidAt: i.PaidAt, SepaReturnAt: i.SepaReturnAt,
	}
}

// AppBackendMemberInvoices handles GET /api/v1/app-backend/members/{ref}/invoices (without drafts and
// cancelled invoices, like the portal).
func (h *MemberPortalHandler) AppBackendMemberInvoices(w http.ResponseWriter, r *http.Request) {
	memberID, eegID, ok := h.appBackendMember(w, r)
	if !ok {
		return
	}
	invs, err := h.invoiceRepo.ListByMember(r.Context(), eegID, memberID)
	if err != nil {
		slog.Error("app backend: invoices lookup failed", "error", err, "member_ref", memberID)
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	out := make([]appBackendInvoice, 0, len(invs))
	for i := range invs {
		out = append(out, newAppBackendInvoice(&invs[i]))
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOK(w, out)
}
