package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/xuri/excelize/v2"
)

type EEGHandler struct {
	eegRepo        *repository.EEGRepository
	memberRepo     *repository.MemberRepository
	meterPointRepo *repository.MeterPointRepository
	participRepo   *repository.ParticipationRepository
	extraMeterRepo *repository.ExtraMeterRepository
}

func NewEEGHandler(eegRepo *repository.EEGRepository, memberRepo *repository.MemberRepository, meterPointRepo *repository.MeterPointRepository, participRepo *repository.ParticipationRepository, extraMeterRepo *repository.ExtraMeterRepository) *EEGHandler {
	return &EEGHandler{eegRepo: eegRepo, memberRepo: memberRepo, meterPointRepo: meterPointRepo, participRepo: participRepo, extraMeterRepo: extraMeterRepo}
}

func validInvoicePaymentNoticeMode(mode string) bool {
	switch mode {
	case "", "sepa_lastschrift", "ueberweisung", "custom", "none":
		return true
	default:
		return false
	}
}

func validFeeBillingMode(mode string) bool {
	switch mode {
	case "", "per_month", "per_invoice":
		return true
	default:
		return false
	}
}

func validEdaDisModel(model string) bool {
	switch model {
	case "", "S", "D":
		return true
	default:
		return false
	}
}

func validInvoiceDesign(design string) bool {
	switch design {
	case "", "standard", "individuell":
		return true
	default:
		return false
	}
}

func validInvoiceChartType(t string) bool {
	switch t {
	case "", "absolute", "percentage":
		return true
	default:
		return false
	}
}

func validInvoiceFooterMode(m string) bool {
	switch m {
	case "", "inline", "page":
		return true
	default:
		return false
	}
}

func validInvoiceFontFamily(family string) bool {
	switch family {
	case "", "dejavu", "roboto", "opensans", "ptserif":
		return true
	default:
		return false
	}
}

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validInvoiceAccentColor(color string) bool {
	return color == "" || hexColorRe.MatchString(color)
}

func validInvoiceFontSize(size int) bool {
	return size == 0 || (size >= 8 && size <= 12)
}

func validInvoiceRowSpacing(spacing float64) bool {
	return spacing == 0 || (spacing >= 0.7 && spacing <= 1.3)
}

// validInvoiceLogoScale allows up to 2.5x. The themed renderer's recipient
// block sits at a fixed y=45mm — a large logo can grow tall enough (long
// address + high row spacing) to overlap it, so EEGs pushing the top of this
// range should check the live preview.
func validInvoiceLogoScale(scale float64) bool {
	return scale == 0 || (scale >= 0.5 && scale <= 2.5)
}

func publicLogoURL(eeg domain.EEG) string {
	if eeg.LogoPath == "" {
		return ""
	}
	return fmt.Sprintf("/api/v1/eegs/%s/logo", eeg.ID)
}

func presentEEG(eeg domain.EEG) domain.EEG {
	eeg.LogoPath = publicLogoURL(eeg)
	return eeg
}

func presentEEGs(eegs []domain.EEG) []domain.EEG {
	out := make([]domain.EEG, len(eegs))
	for i, eeg := range eegs {
		out[i] = presentEEG(eeg)
	}
	return out
}

// eegRequest is shared by CreateEEG and UpdateEEG.
type eegRequest struct {
	GemeinschaftID                 string  `json:"gemeinschaft_id"`
	GemeinschaftTyp                string  `json:"gemeinschaft_typ"`
	Netzbetreiber                  string  `json:"netzbetreiber"`
	Name                           string  `json:"name"`
	DisplayName                    string  `json:"display_name"`
	EnergyPrice                    float64 `json:"energy_price"`
	ProducerPrice                  float64 `json:"producer_price"`
	UseVat                         bool    `json:"use_vat"`
	VatPct                         float64 `json:"vat_pct"`
	MeterFeeEur                    float64 `json:"meter_fee_eur"`
	FreeKwh                        float64 `json:"free_kwh"`
	DiscountPct                    float64 `json:"discount_pct"`
	ParticipationFeeEur            float64 `json:"participation_fee_eur"`
	ZaehlpunktsGebuehrEur          float64 `json:"zaehlpunkts_gebuehr_eur"`
	ServicegebuehrBezugCtKwh       float64 `json:"servicegebuehr_bezug_ct_kwh"`
	ServicegebuehrEinspeisungCtKwh float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
	BillingPeriod                  string  `json:"billing_period"`
	InvoiceNumberPrefix            string  `json:"invoice_number_prefix"`
	InvoiceNumberDigits            int     `json:"invoice_number_digits"`
	InvoiceNumberStart             int     `json:"invoice_number_start"`
	KundenkontoStart               int     `json:"kundenkonto_start"`
	InvoicePreText                 string  `json:"invoice_pre_text"`
	InvoicePostText                string  `json:"invoice_post_text"`
	InvoiceFooterText              string  `json:"invoice_footer_text"`
	InvoiceFooterMode              string  `json:"invoice_footer_mode"`
	InvoicePaymentNoticeMode       string  `json:"invoice_payment_notice_mode"`
	InvoicePaymentNoticeText       string  `json:"invoice_payment_notice_text"`
	InvoiceEmailSubject            string  `json:"invoice_email_subject"`
	InvoiceEmailBody               string  `json:"invoice_email_body"`
	FeeBillingMode                 string  `json:"fee_billing_mode"`
	GenerateCreditNotes            bool    `json:"generate_credit_notes"`
	CreditNoteNumberPrefix         string  `json:"credit_note_number_prefix"`
	CreditNoteNumberDigits         int     `json:"credit_note_number_digits"`
	IBAN                           string  `json:"iban"`
	BIC                            string  `json:"bic"`
	SepaCreditorID                 string  `json:"sepa_creditor_id"`
	EdaTransitionDate              string  `json:"eda_transition_date,omitempty"`
	EdaMarktpartnerID              string  `json:"eda_marktpartner_id"`
	EdaNetzbetreiberID             string  `json:"eda_netzbetreiber_id"`
	EdaDisModel                    string  `json:"eda_dis_model"`
	// Accounting / DATEV
	AccountingRevenueAccount int    `json:"accounting_revenue_account"`
	AccountingExpenseAccount int    `json:"accounting_expense_account"`
	AccountingDebitorPrefix  int    `json:"accounting_debitor_prefix"`
	DatevConsultantNr        string `json:"datev_consultant_nr"`
	DatevClientNr            string `json:"datev_client_nr"`
	// Rechnungssteller address (§11 UStG)
	Strasse   string `json:"strasse"`
	Plz       string `json:"plz"`
	Ort       string `json:"ort"`
	UidNummer string `json:"uid_nummer"`
	// Gründungsdatum (date-only, YYYY-MM-DD)
	Gruendungsdatum string `json:"gruendungsdatum"`
	// Onboarding
	OnboardingContractText string   `json:"onboarding_contract_text"`
	ReferralOptions        []string `json:"referral_options"`
	// Per-EEG EDA credentials (IMAP + SMTP for MaKo)
	EDAIMAPHost     string `json:"eda_imap_host"`
	EDAIMAPUser     string `json:"eda_imap_user"`
	EDAIMAPPassword string `json:"eda_imap_password"`
	EDASmtpHost     string `json:"eda_smtp_host"`
	EDASmtpUser     string `json:"eda_smtp_user"`
	EDASmtpPassword string `json:"eda_smtp_password"`
	EDASmtpFrom     string `json:"eda_smtp_from"`
	// Per-EEG invoice SMTP credentials
	SMTPHost     string `json:"smtp_host"`
	SMTPUser     string `json:"smtp_user"`
	SMTPPassword string `json:"smtp_password"`
	SMTPFrom     string `json:"smtp_from"`
	// Auto-billing
	AutoBillingEnabled    bool   `json:"auto_billing_enabled"`
	AutoBillingDayOfMonth int    `json:"auto_billing_day_of_month"`
	AutoBillingPeriod     string `json:"auto_billing_period"`
	// Gap alert
	GapAlertEnabled       bool `json:"gap_alert_enabled"`
	GapAlertThresholdDays int  `json:"gap_alert_threshold_days"`
	// Onboarding reminders (72h follow-ups); nil = keep the stored value
	OnboardingReminderEnabled *bool `json:"onboarding_reminder_enabled"`
	// Energy imbalance warning tolerance (‰)
	EnergyImbalanceThresholdPromille float64 `json:"energy_imbalance_threshold_promille"`
	// Member portal
	PortalShowFullEnergy     bool `json:"portal_show_full_energy"`
	PortalShowCommunityStats bool `json:"portal_show_community_stats"`
	// Invoice visual design ("standard" | "individuell") — see domain.EEG for field meaning
	InvoiceDesign      string `json:"invoice_design"`
	InvoiceAccentColor string `json:"invoice_accent_color"`
	InvoiceLogoLeft    bool   `json:"invoice_logo_left"`
	InvoiceFontFamily  string `json:"invoice_font_family"`
	InvoiceFontSize    int    `json:"invoice_font_size"`
	// Energy table labels + zero-fee display — see domain.EEG for field meaning
	InvoiceEnergyLabelZeitraumVon                string  `json:"invoice_energy_label_zeitraum_von"`
	InvoiceEnergyLabelZeitraumBis                string  `json:"invoice_energy_label_zeitraum_bis"`
	InvoiceEnergyLabelGesamtverbrauch            string  `json:"invoice_energy_label_gesamtverbrauch"`
	InvoiceEnergyLabelNetzbezug                  string  `json:"invoice_energy_label_netzbezug"`
	InvoiceEnergyLabelCommunityVerbrauch         string  `json:"invoice_energy_label_community_verbrauch"`
	InvoiceShowZeroFeeFixgebuehr                 bool    `json:"invoice_show_zero_fee_fixgebuehr"`
	InvoiceShowZeroFeeZaehlpunktsgebuehr         bool    `json:"invoice_show_zero_fee_zaehlpunktsgebuehr"`
	InvoiceShowZeroFeeServicegebuehrBezug        bool    `json:"invoice_show_zero_fee_servicegebuehr_bezug"`
	InvoiceShowZeroFeeServicegebuehrEinspeisung  bool    `json:"invoice_show_zero_fee_servicegebuehr_einspeisung"`
	InvoiceRowSpacing                            float64 `json:"invoice_row_spacing"`
	InvoiceShowMonthlyBreakdown                  bool    `json:"invoice_show_monthly_breakdown"`
	InvoiceEnergyLabelGesamteinspeisung          string  `json:"invoice_energy_label_gesamteinspeisung"`
	InvoiceEnergyLabelAbnahmeEnergiegemeinschaft string  `json:"invoice_energy_label_abnahme_energiegemeinschaft"`
	InvoiceEnergyLabelResteinspeisung            string  `json:"invoice_energy_label_resteinspeisung"`
	InvoiceLogoScale                             float64 `json:"invoice_logo_scale"`
	InvoiceAlwaysShowZaehlpunkt                  bool    `json:"invoice_always_show_zaehlpunkt"`
	InvoiceCompactKuAmount                       bool    `json:"invoice_compact_ku_amount"`
	InvoiceChartType                             string  `json:"invoice_chart_type"`
	InvoiceChartTitle                            string  `json:"invoice_chart_title"`
	InvoiceChartColorCommunityBezug              string  `json:"invoice_chart_color_community_bezug"`
	InvoiceChartColorNetzbezug                   string  `json:"invoice_chart_color_netzbezug"`
	InvoiceChartColorCommunityEinspeisung        string  `json:"invoice_chart_color_community_einspeisung"`
	InvoiceChartColorResteinspeisung             string  `json:"invoice_chart_color_resteinspeisung"`
	InvoiceChartLabelCommunity                   string  `json:"invoice_chart_label_community"`
	InvoiceChartLabelCommunityBezug              string  `json:"invoice_chart_label_community_bezug"`
	InvoiceChartLabelCommunityEinspeisung        string  `json:"invoice_chart_label_community_einspeisung"`
	InvoiceChartLabelNetzbezug                   string  `json:"invoice_chart_label_netzbezug"`
	InvoiceChartLabelResteinspeisung             string  `json:"invoice_chart_label_resteinspeisung"`
	InvoiceChartLabelBezug                       string  `json:"invoice_chart_label_bezug"`
	InvoiceChartLabelEinspeisung                 string  `json:"invoice_chart_label_einspeisung"`
	// Web reports page chart colors — see domain.EEG for field meaning
	ReportChartColorAusgetauscht      string `json:"report_chart_color_ausgetauscht"`
	ReportChartColorRestbedarf        string `json:"report_chart_color_restbedarf"`
	ReportChartColorEinspeisungEeg    string `json:"report_chart_color_einspeisung_eeg"`
	ReportChartColorResteinspeisung   string `json:"report_chart_color_resteinspeisung"`
	ReportChartColorBilledEinspeisung string `json:"report_chart_color_billed_einspeisung"`
	ReportChartColorBilledBezug       string `json:"report_chart_color_billed_bezug"`
	ReportChartColorEinnahmen         string `json:"report_chart_color_einnahmen"`
	ReportChartColorGutschriften      string `json:"report_chart_color_gutschriften"`
	ReportChartColorMemberEinspeisung string `json:"report_chart_color_member_einspeisung"`
	ReportChartColorMemberBezug       string `json:"report_chart_color_member_bezug"`
	// Zusatzzähler feature toggle — see domain.EEG for field meaning
	ExtraMetersEnabled bool `json:"extra_meters_enabled"`
	// Mindestbetrag je Rechnung (portal open-balance card); nil = keep the stored value
	MinInvoiceAmountEur *float64 `json:"min_invoice_amount_eur"`
}

// memberWithMeterPoints is the response shape for ListMembers and GetMember.
type memberWithMeterPoints struct {
	ID             uuid.UUID         `json:"id"`
	EegID          uuid.UUID         `json:"eeg_id"`
	MitgliedsNr    string            `json:"mitglieds_nr"`
	Kundenkonto    string            `json:"kundenkonto"`
	ReferralCode   string            `json:"referral_code,omitempty"`
	Name           string            `json:"name"`
	Name1          string            `json:"name1"`
	Name2          string            `json:"name2"`
	Titel          string            `json:"titel"`
	Email          string            `json:"email"`
	Telefon        string            `json:"telefon"`
	IBAN           string            `json:"iban"`
	Kontoinhaber   string            `json:"kontoinhaber"`
	Bankname       string            `json:"bankname"`
	// SEPA mandate signature date (nil = none stored; PDF/pain.008 then use created_at)
	// and its origin: "" = online, "manuell" = entered by an admin.
	SepaMandateSignedAt *time.Time `json:"sepa_mandate_signed_at,omitempty"`
	SepaMandateQuelle   string     `json:"sepa_mandate_quelle"`
	Strasse        string            `json:"strasse"`
	Plz            string            `json:"plz"`
	Ort            string            `json:"ort"`
	BusinessRole   string            `json:"business_role"`
	UidNummer      string            `json:"uid_nummer"`
	UseVat         *bool             `json:"use_vat"`
	VatPct         *float64          `json:"vat_pct"`
	Status         string            `json:"status"`
	BeitrittsDatum *time.Time        `json:"beitritts_datum,omitempty"`
	AustrittsDatum *time.Time        `json:"austritts_datum,omitempty"`
	MeterPoints    []meterPointShort `json:"meter_points"`
	// TariffScheduleID is the explicitly assigned EEG-wide plan (nil = Standardtarif);
	// EffectiveTariff is the plan that is valid right now (Individualtarif > assigned > default).
	TariffScheduleID *uuid.UUID               `json:"tariff_schedule_id,omitempty"`
	EffectiveTariff  *domain.EffectiveTariff `json:"effective_tariff,omitempty"`
	// ExtraMetersCount is the number of Zusatzzähler (manually-read submeters, any
	// status) the member has — used by the members overview to show a clickable
	// indicator without a per-member follow-up request.
	ExtraMetersCount int `json:"extra_meters_count"`
}

type meterPointShort struct {
	ID                  uuid.UUID  `json:"id"`
	MeterID             string     `json:"meter_id"`
	Direction           string     `json:"direction"`
	GenerationType      *string    `json:"generation_type,omitempty"`
	ParticipationFactor float64    `json:"participation_factor"`
	FactorValidFrom     *time.Time `json:"factor_valid_from,omitempty"` // valid_from of the EDA process that set the factor
	RegistriertSeit     *time.Time `json:"registriert_seit,omitempty"`
	AbgemeldetAm        *time.Time `json:"abgemeldet_am,omitempty"`
	AnmeldungStatus     *string    `json:"anmeldung_status,omitempty"` // latest EC_REQ_ONL status
	AbmeldungStatus     *string    `json:"abmeldung_status,omitempty"` // latest CM_REV_SP status
	Strasse             string     `json:"strasse"`
	Plz                 string     `json:"plz"`
	Ort                 string     `json:"ort"`
	Umspannwerk         string     `json:"umspannwerk"`
	Anlagenname         string     `json:"anlagenname"`
}

// currentFactor resolves a meter point's current Teilnahmefaktor using the same
// precedence everywhere in the app: an active eeg_meter_participations row (set
// manually or via a confirmed EC_PRTFACT_CHG/EC_PODLIST-Abgleich) takes priority,
// then the factor submitted on the latest EC_REQ_ONL (Anmeldung), then the implicit
// default of 100%. Shared by toMemberWithMPs and the EC_PODLIST reconciliation handler
// so the two can never drift apart.
func currentFactor(mpID uuid.UUID, factors map[uuid.UUID]float64, edaStatus map[uuid.UUID]repository.MeterPointEDAStatus) float64 {
	if f, ok := factors[mpID]; ok {
		return f
	}
	if s := edaStatus[mpID]; s.ParticipationFactor != nil {
		return *s.ParticipationFactor
	}
	return 100.0
}

func toMemberWithMPs(m domain.Member, mps []domain.MeterPoint, factors map[uuid.UUID]float64, edaStatus map[uuid.UUID]repository.MeterPointEDAStatus) memberWithMeterPoints {
	name := m.Name1
	if m.Name2 != "" {
		name += " " + m.Name2
	}
	shorts := make([]meterPointShort, 0, len(mps))
	for _, mp := range mps {
		factor := currentFactor(mp.ID, factors, edaStatus)
		s := edaStatus[mp.ID]
		shorts = append(shorts, meterPointShort{
			ID:                  mp.ID,
			MeterID:             mp.Zaehlpunkt,
			Direction:           mp.Energierichtung,
			GenerationType:      mp.GenerationType,
			ParticipationFactor: factor,
			FactorValidFrom:     s.FactorValidFrom,
			RegistriertSeit:     mp.RegistriertSeit,
			AbgemeldetAm:        mp.AbgemeldetAm,
			AnmeldungStatus:     s.AnmeldungStatus,
			AbmeldungStatus:     s.AbmeldungStatus,
			Strasse:             mp.Strasse,
			Plz:                 mp.Plz,
			Ort:                 mp.Ort,
			Umspannwerk:         mp.Umspannwerk,
			Anlagenname:         mp.Anlagenname,
		})
	}
	return memberWithMeterPoints{
		ID:             m.ID,
		EegID:          m.EegID,
		MitgliedsNr:    m.MitgliedsNr,
		Kundenkonto:    m.Kundenkonto,
		ReferralCode:   m.ReferralCode,
		Name:           name,
		Name1:          m.Name1,
		Name2:          m.Name2,
		Titel:          m.Titel,
		Email:          m.Email,
		Telefon:        m.Telefon,
		IBAN:           m.IBAN,
		Kontoinhaber:   m.Kontoinhaber,
		Bankname:       m.Bankname,

		SepaMandateSignedAt: m.SepaMandateSignedAt,
		SepaMandateQuelle:   m.SepaMandateQuelle,
		Strasse:        m.Strasse,
		Plz:            m.Plz,
		Ort:            m.Ort,
		BusinessRole:   m.BusinessRole,
		UidNummer:      m.UidNummer,
		UseVat:         m.UseVat,
		VatPct:         m.VatPct,
		Status:         m.Status,
		BeitrittsDatum: m.BeitrittsDatum,
		AustrittsDatum: m.AustrittsDatum,
		MeterPoints:    shorts,

		TariffScheduleID: m.TariffScheduleID,
	}
}

// ListEEGs godoc
// @Summary     List EEGs
// @Description Returns all EEGs accessible to the authenticated user. Admins see all EEGs in the organization; other roles see only their assigned EEGs.
// @Tags        EEGs
// @Produce     json
// @Success     200  {array}   domain.EEG  "List of EEGs"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs [get]
func (h *EEGHandler) ListEEGs(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	if claims == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var eegs []domain.EEG
	var err error
	if claims.Role == "admin" {
		eegs, err = h.eegRepo.List(r.Context(), claims.OrganizationID)
	} else {
		userID, _ := uuid.Parse(claims.RegisteredClaims.Subject)
		eegs, err = h.eegRepo.ListForUser(r.Context(), userID, claims.OrganizationID)
	}
	if err != nil {
		jsonError(w, "failed to list EEGs", http.StatusInternalServerError)
		return
	}
	if eegs == nil {
		eegs = []domain.EEG{}
	}
	jsonOK(w, presentEEGs(eegs))
}

// CreateEEG godoc
// @Summary     Create EEG
// @Description Creates a new Energiegemeinschaft (EEG) within the authenticated user's organization. Fields name and netzbetreiber are required.
// @Tags        EEGs
// @Accept      json
// @Produce     json
// @Param       eeg  body      eegRequest  true  "EEG data (name and netzbetreiber required)"
// @Success     201  {object}  domain.EEG  "Created EEG"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs [post]
func (h *EEGHandler) CreateEEG(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	if claims == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req eegRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Name == "" {
		jsonError(w, "name is required", http.StatusBadRequest)
		return
	}
	if req.GemeinschaftTyp != "" && !domain.ValidGemeinschaftTyp(req.GemeinschaftTyp) {
		jsonError(w, "invalid gemeinschaft_typ", http.StatusBadRequest)
		return
	}
	if !domain.AllowsMultiNetzbetreiber(req.GemeinschaftTyp) && req.Netzbetreiber == "" {
		jsonError(w, "netzbetreiber is required", http.StatusBadRequest)
		return
	}
	if !validInvoicePaymentNoticeMode(req.InvoicePaymentNoticeMode) {
		jsonError(w, "invalid invoice_payment_notice_mode", http.StatusBadRequest)
		return
	}
	if !validEdaDisModel(req.EdaDisModel) {
		jsonError(w, "invalid eda_dis_model", http.StatusBadRequest)
		return
	}
	if !validFeeBillingMode(req.FeeBillingMode) {
		jsonError(w, "invalid fee_billing_mode", http.StatusBadRequest)
		return
	}
	if !validInvoiceDesign(req.InvoiceDesign) {
		jsonError(w, "invalid invoice_design", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontFamily(req.InvoiceFontFamily) {
		jsonError(w, "invalid invoice_font_family", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceAccentColor) {
		jsonError(w, "invalid invoice_accent_color", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontSize(req.InvoiceFontSize) {
		jsonError(w, "invalid invoice_font_size", http.StatusBadRequest)
		return
	}

	eeg := &domain.EEG{
		OrganizationID:                 claims.OrganizationID,
		GemeinschaftID:                 req.GemeinschaftID,
		GemeinschaftTyp:                req.GemeinschaftTyp,
		Netzbetreiber:                  req.Netzbetreiber,
		Name:                           req.Name,
		DisplayName:                    req.DisplayName,
		EnergyPrice:                    req.EnergyPrice,
		ProducerPrice:                  req.ProducerPrice,
		UseVat:                         req.UseVat,
		VatPct:                         req.VatPct,
		MeterFeeEur:                    req.MeterFeeEur,
		FreeKwh:                        req.FreeKwh,
		DiscountPct:                    req.DiscountPct,
		ParticipationFeeEur:            req.ParticipationFeeEur,
		ZaehlpunktsGebuehrEur:          req.ZaehlpunktsGebuehrEur,
		ServicegebuehrBezugCtKwh:       req.ServicegebuehrBezugCtKwh,
		ServicegebuehrEinspeisungCtKwh: req.ServicegebuehrEinspeisungCtKwh,
		BillingPeriod:                  req.BillingPeriod,
		InvoiceNumberPrefix:            req.InvoiceNumberPrefix,
		InvoiceNumberDigits:            req.InvoiceNumberDigits,
		InvoicePreText:                 req.InvoicePreText,
		InvoicePostText:                req.InvoicePostText,
		InvoiceFooterText:              req.InvoiceFooterText,
		InvoicePaymentNoticeMode:       req.InvoicePaymentNoticeMode,
		InvoicePaymentNoticeText:       req.InvoicePaymentNoticeText,
		FeeBillingMode:                 req.FeeBillingMode,
		IBAN:                           req.IBAN,
		BIC:                            req.BIC,
		SepaCreditorID:                 req.SepaCreditorID,
		EdaMarktpartnerID:              req.EdaMarktpartnerID,
		EdaNetzbetreiberID:             req.EdaNetzbetreiberID,
		EdaDisModel:                    req.EdaDisModel,
		Strasse:                        req.Strasse,
		Plz:                            req.Plz,
		Ort:                            req.Ort,
		UidNummer:                      req.UidNummer,
		OnboardingContractText:         req.OnboardingContractText,
		DatevConsultantNr:              req.DatevConsultantNr,
		DatevClientNr:                  req.DatevClientNr,
	}
	if req.EdaTransitionDate != "" {
		t, err := time.Parse("2006-01-02", req.EdaTransitionDate)
		if err != nil {
			jsonError(w, "ungültiges EDA-Umstellungsdatum (Format: YYYY-MM-DD)", http.StatusBadRequest)
			return
		}
		eeg.EdaTransitionDate = &t
	}
	if req.Gruendungsdatum != "" {
		t, err := time.Parse("2006-01-02", req.Gruendungsdatum)
		if err != nil {
			jsonError(w, "ungültiges Gründungsdatum (Format: YYYY-MM-DD)", http.StatusBadRequest)
			return
		}
		eeg.Gruendungsdatum = &t
	}
	if err := h.eegRepo.Create(r.Context(), eeg); err != nil {
		if msg, ok := eegUniqueViolationMessage(err); ok {
			jsonError(w, msg, http.StatusConflict)
			return
		}
		slog.Error("create EEG failed", "error", err)
		jsonError(w, "failed to create EEG", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	jsonOK(w, presentEEG(*eeg))
}

// UpdateEEG godoc
// @Summary     Update EEG
// @Description Updates settings of an existing EEG. Only fields provided in the body are applied; name and netzbetreiber are kept if omitted.
// @Tags        EEGs
// @Accept      json
// @Produce     json
// @Param       eegID  path      string      true  "EEG UUID"
// @Param       eeg    body      eegRequest  true  "EEG update data"
// @Success     200  {object}  domain.EEG  "Updated EEG"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     404  {object}  map[string]string  "Not found"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID} [put]
func (h *EEGHandler) UpdateEEG(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	if claims == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	id, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}

	existing, err := h.eegRepo.GetByID(r.Context(), id, claims.OrganizationID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}

	var req eegRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !validInvoicePaymentNoticeMode(req.InvoicePaymentNoticeMode) {
		jsonError(w, "invalid invoice_payment_notice_mode", http.StatusBadRequest)
		return
	}
	if !validEdaDisModel(req.EdaDisModel) {
		jsonError(w, "invalid eda_dis_model", http.StatusBadRequest)
		return
	}
	if !validFeeBillingMode(req.FeeBillingMode) {
		jsonError(w, "invalid fee_billing_mode", http.StatusBadRequest)
		return
	}
	if !validInvoiceDesign(req.InvoiceDesign) {
		jsonError(w, "invalid invoice_design", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontFamily(req.InvoiceFontFamily) {
		jsonError(w, "invalid invoice_font_family", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceAccentColor) {
		jsonError(w, "invalid invoice_accent_color", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontSize(req.InvoiceFontSize) {
		jsonError(w, "invalid invoice_font_size", http.StatusBadRequest)
		return
	}
	if !validInvoiceRowSpacing(req.InvoiceRowSpacing) {
		jsonError(w, "invalid invoice_row_spacing", http.StatusBadRequest)
		return
	}
	if !validInvoiceLogoScale(req.InvoiceLogoScale) {
		jsonError(w, "invalid invoice_logo_scale", http.StatusBadRequest)
		return
	}
	if !validInvoiceChartType(req.InvoiceChartType) {
		jsonError(w, "invalid invoice_chart_type", http.StatusBadRequest)
		return
	}
	if !validInvoiceFooterMode(req.InvoiceFooterMode) {
		jsonError(w, "invalid invoice_footer_mode", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorCommunityBezug) {
		jsonError(w, "invalid invoice_chart_color_community_bezug", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorNetzbezug) {
		jsonError(w, "invalid invoice_chart_color_netzbezug", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorCommunityEinspeisung) {
		jsonError(w, "invalid invoice_chart_color_community_einspeisung", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorResteinspeisung) {
		jsonError(w, "invalid invoice_chart_color_resteinspeisung", http.StatusBadRequest)
		return
	}
	for _, c := range []string{
		req.ReportChartColorAusgetauscht, req.ReportChartColorRestbedarf,
		req.ReportChartColorEinspeisungEeg, req.ReportChartColorResteinspeisung,
		req.ReportChartColorBilledEinspeisung, req.ReportChartColorBilledBezug,
		req.ReportChartColorEinnahmen, req.ReportChartColorGutschriften,
		req.ReportChartColorMemberEinspeisung, req.ReportChartColorMemberBezug,
	} {
		if !validInvoiceAccentColor(c) {
			jsonError(w, "invalid report chart color", http.StatusBadRequest)
			return
		}
	}

	if req.Name != "" {
		existing.Name = req.Name
	}
	existing.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.Netzbetreiber != "" {
		existing.Netzbetreiber = req.Netzbetreiber
	}
	if req.GemeinschaftTyp != "" {
		if !domain.ValidGemeinschaftTyp(req.GemeinschaftTyp) {
			jsonError(w, "invalid gemeinschaft_typ", http.StatusBadRequest)
			return
		}
		existing.GemeinschaftTyp = req.GemeinschaftTyp
	}
	existing.EnergyPrice = req.EnergyPrice
	existing.ProducerPrice = req.ProducerPrice
	existing.UseVat = req.UseVat
	existing.VatPct = req.VatPct
	existing.MeterFeeEur = req.MeterFeeEur
	existing.FreeKwh = req.FreeKwh
	existing.DiscountPct = req.DiscountPct
	existing.ParticipationFeeEur = req.ParticipationFeeEur
	existing.ZaehlpunktsGebuehrEur = req.ZaehlpunktsGebuehrEur
	existing.ServicegebuehrBezugCtKwh = req.ServicegebuehrBezugCtKwh
	existing.ServicegebuehrEinspeisungCtKwh = req.ServicegebuehrEinspeisungCtKwh
	if req.BillingPeriod != "" {
		existing.BillingPeriod = req.BillingPeriod
	}
	if req.InvoiceNumberPrefix != "" {
		existing.InvoiceNumberPrefix = req.InvoiceNumberPrefix
	}
	if req.InvoiceNumberDigits > 0 {
		existing.InvoiceNumberDigits = req.InvoiceNumberDigits
	}
	if req.InvoiceNumberStart > 0 {
		existing.InvoiceNumberStart = req.InvoiceNumberStart
	}
	if req.KundenkontoStart > 0 {
		existing.KundenkontoStart = req.KundenkontoStart
	}
	existing.InvoicePreText = req.InvoicePreText
	existing.InvoicePostText = req.InvoicePostText
	existing.InvoiceFooterText = req.InvoiceFooterText
	existing.InvoiceEmailSubject = req.InvoiceEmailSubject
	existing.InvoiceEmailBody = req.InvoiceEmailBody
	if req.InvoiceFooterMode != "" {
		existing.InvoiceFooterMode = req.InvoiceFooterMode
	}
	if req.InvoicePaymentNoticeMode != "" {
		existing.InvoicePaymentNoticeMode = req.InvoicePaymentNoticeMode
	}
	existing.InvoicePaymentNoticeText = req.InvoicePaymentNoticeText
	if req.FeeBillingMode != "" {
		existing.FeeBillingMode = req.FeeBillingMode
	}
	existing.GenerateCreditNotes = req.GenerateCreditNotes
	if req.CreditNoteNumberPrefix != "" {
		existing.CreditNoteNumberPrefix = req.CreditNoteNumberPrefix
	}
	if req.CreditNoteNumberDigits > 0 {
		existing.CreditNoteNumberDigits = req.CreditNoteNumberDigits
	}
	existing.IBAN = req.IBAN
	existing.BIC = req.BIC
	existing.SepaCreditorID = req.SepaCreditorID
	if req.EdaTransitionDate != "" {
		t, err := time.Parse("2006-01-02", req.EdaTransitionDate)
		if err != nil {
			jsonError(w, "ungültiges EDA-Umstellungsdatum (Format: YYYY-MM-DD)", http.StatusBadRequest)
			return
		}
		existing.EdaTransitionDate = &t
	} else {
		existing.EdaTransitionDate = nil
	}
	existing.EdaMarktpartnerID = req.EdaMarktpartnerID
	existing.EdaNetzbetreiberID = req.EdaNetzbetreiberID
	if req.EdaDisModel != "" {
		existing.EdaDisModel = req.EdaDisModel
	}
	if req.AccountingRevenueAccount > 0 {
		existing.AccountingRevenueAccount = req.AccountingRevenueAccount
	}
	if req.AccountingExpenseAccount > 0 {
		existing.AccountingExpenseAccount = req.AccountingExpenseAccount
	}
	if req.AccountingDebitorPrefix > 0 {
		existing.AccountingDebitorPrefix = req.AccountingDebitorPrefix
	}
	existing.DatevConsultantNr = req.DatevConsultantNr
	existing.DatevClientNr = req.DatevClientNr
	existing.Strasse = req.Strasse
	existing.Plz = req.Plz
	existing.Ort = req.Ort
	existing.UidNummer = req.UidNummer
	existing.OnboardingContractText = req.OnboardingContractText
	referralOptions := make([]string, 0, len(req.ReferralOptions))
	for _, opt := range req.ReferralOptions {
		if trimmed := strings.TrimSpace(opt); trimmed != "" {
			referralOptions = append(referralOptions, trimmed)
		}
	}
	existing.ReferralOptions = referralOptions
	// Credentials — only overwrite if non-empty in request (empty = keep existing)
	if req.EDAIMAPHost != "" {
		existing.EDAIMAPHost = req.EDAIMAPHost
	}
	if req.EDAIMAPUser != "" {
		existing.EDAIMAPUser = req.EDAIMAPUser
	}
	if req.EDAIMAPPassword != "" {
		existing.EDAIMAPPassword = req.EDAIMAPPassword
	}
	if req.EDASmtpHost != "" {
		existing.EDASmtpHost = req.EDASmtpHost
	}
	if req.EDASmtpUser != "" {
		existing.EDASmtpUser = req.EDASmtpUser
	}
	if req.EDASmtpPassword != "" {
		existing.EDASmtpPassword = req.EDASmtpPassword
	}
	if req.EDASmtpFrom != "" {
		existing.EDASmtpFrom = req.EDASmtpFrom
	}
	if req.SMTPHost != "" {
		existing.SMTPHost = req.SMTPHost
	}
	if req.SMTPUser != "" {
		existing.SMTPUser = req.SMTPUser
	}
	if req.SMTPPassword != "" {
		existing.SMTPPassword = req.SMTPPassword
	}
	if req.SMTPFrom != "" {
		existing.SMTPFrom = req.SMTPFrom
	}
	// Refresh the has_*_password indicators so the response reflects the state
	// after this update (the flags were loaded before the passwords were applied).
	existing.HasEdaImapPassword = existing.EDAIMAPPassword != ""
	existing.HasEdaSmtpPassword = existing.EDASmtpPassword != ""
	existing.HasSmtpPassword = existing.SMTPPassword != ""
	if req.Gruendungsdatum != "" {
		t, err := time.Parse("2006-01-02", req.Gruendungsdatum)
		if err != nil {
			jsonError(w, "ungültiges Gründungsdatum (Format: YYYY-MM-DD)", http.StatusBadRequest)
			return
		}
		if !t.Before(time.Now()) {
			jsonError(w, "Gründungsdatum muss in der Vergangenheit liegen", http.StatusBadRequest)
			return
		}
		existing.Gruendungsdatum = &t
	} else {
		existing.Gruendungsdatum = nil
	}

	// Auto-billing settings
	existing.AutoBillingEnabled = req.AutoBillingEnabled
	if req.AutoBillingDayOfMonth < 1 || req.AutoBillingDayOfMonth > 28 {
		existing.AutoBillingDayOfMonth = 0
	} else {
		existing.AutoBillingDayOfMonth = req.AutoBillingDayOfMonth
	}
	if req.AutoBillingPeriod == "monthly" || req.AutoBillingPeriod == "quarterly" {
		existing.AutoBillingPeriod = req.AutoBillingPeriod
	} else {
		existing.AutoBillingPeriod = "monthly"
	}

	// Gap alert settings
	existing.GapAlertEnabled = req.GapAlertEnabled
	if req.GapAlertThresholdDays <= 0 {
		existing.GapAlertThresholdDays = 5
	} else {
		existing.GapAlertThresholdDays = req.GapAlertThresholdDays
	}

	// Onboarding reminders — only when sent, so callers that don't know the field
	// can't switch the reminders off by omission.
	if req.OnboardingReminderEnabled != nil {
		existing.OnboardingReminderEnabled = *req.OnboardingReminderEnabled
	}

	// Energy imbalance warning tolerance
	if req.EnergyImbalanceThresholdPromille <= 0 {
		existing.EnergyImbalanceThresholdPromille = 1
	} else {
		existing.EnergyImbalanceThresholdPromille = req.EnergyImbalanceThresholdPromille
	}

	// Member portal
	existing.PortalShowFullEnergy = req.PortalShowFullEnergy
	existing.PortalShowCommunityStats = req.PortalShowCommunityStats

	// Zusatzzähler feature toggle
	existing.ExtraMetersEnabled = req.ExtraMetersEnabled

	// Invoice design
	if req.InvoiceDesign != "" {
		existing.InvoiceDesign = req.InvoiceDesign
	}
	if req.InvoiceAccentColor != "" {
		existing.InvoiceAccentColor = req.InvoiceAccentColor
	}
	existing.InvoiceLogoLeft = req.InvoiceLogoLeft
	if req.InvoiceFontFamily != "" {
		existing.InvoiceFontFamily = req.InvoiceFontFamily
	}
	if req.InvoiceFontSize > 0 {
		existing.InvoiceFontSize = req.InvoiceFontSize
	}
	if req.InvoiceRowSpacing > 0 {
		existing.InvoiceRowSpacing = req.InvoiceRowSpacing
	}
	if req.InvoiceEnergyLabelZeitraumVon != "" {
		existing.InvoiceEnergyLabelZeitraumVon = req.InvoiceEnergyLabelZeitraumVon
	}
	if req.InvoiceEnergyLabelZeitraumBis != "" {
		existing.InvoiceEnergyLabelZeitraumBis = req.InvoiceEnergyLabelZeitraumBis
	}
	if req.InvoiceEnergyLabelGesamtverbrauch != "" {
		existing.InvoiceEnergyLabelGesamtverbrauch = req.InvoiceEnergyLabelGesamtverbrauch
	}
	if req.InvoiceEnergyLabelNetzbezug != "" {
		existing.InvoiceEnergyLabelNetzbezug = req.InvoiceEnergyLabelNetzbezug
	}
	if req.InvoiceEnergyLabelCommunityVerbrauch != "" {
		existing.InvoiceEnergyLabelCommunityVerbrauch = req.InvoiceEnergyLabelCommunityVerbrauch
	}
	if req.InvoiceEnergyLabelGesamteinspeisung != "" {
		existing.InvoiceEnergyLabelGesamteinspeisung = req.InvoiceEnergyLabelGesamteinspeisung
	}
	if req.InvoiceEnergyLabelAbnahmeEnergiegemeinschaft != "" {
		existing.InvoiceEnergyLabelAbnahmeEnergiegemeinschaft = req.InvoiceEnergyLabelAbnahmeEnergiegemeinschaft
	}
	if req.InvoiceEnergyLabelResteinspeisung != "" {
		existing.InvoiceEnergyLabelResteinspeisung = req.InvoiceEnergyLabelResteinspeisung
	}
	existing.InvoiceShowZeroFeeFixgebuehr = req.InvoiceShowZeroFeeFixgebuehr
	existing.InvoiceShowZeroFeeZaehlpunktsgebuehr = req.InvoiceShowZeroFeeZaehlpunktsgebuehr
	existing.InvoiceShowZeroFeeServicegebuehrBezug = req.InvoiceShowZeroFeeServicegebuehrBezug
	existing.InvoiceShowZeroFeeServicegebuehrEinspeisung = req.InvoiceShowZeroFeeServicegebuehrEinspeisung
	existing.InvoiceShowMonthlyBreakdown = req.InvoiceShowMonthlyBreakdown
	if req.InvoiceLogoScale > 0 {
		existing.InvoiceLogoScale = req.InvoiceLogoScale
	}
	existing.InvoiceAlwaysShowZaehlpunkt = req.InvoiceAlwaysShowZaehlpunkt
	existing.InvoiceCompactKuAmount = req.InvoiceCompactKuAmount
	if req.InvoiceChartType != "" {
		existing.InvoiceChartType = req.InvoiceChartType
	}
	existing.InvoiceChartTitle = req.InvoiceChartTitle
	if req.InvoiceChartColorCommunityBezug != "" {
		existing.InvoiceChartColorCommunityBezug = req.InvoiceChartColorCommunityBezug
	}
	if req.InvoiceChartColorNetzbezug != "" {
		existing.InvoiceChartColorNetzbezug = req.InvoiceChartColorNetzbezug
	}
	if req.InvoiceChartColorCommunityEinspeisung != "" {
		existing.InvoiceChartColorCommunityEinspeisung = req.InvoiceChartColorCommunityEinspeisung
	}
	if req.InvoiceChartColorResteinspeisung != "" {
		existing.InvoiceChartColorResteinspeisung = req.InvoiceChartColorResteinspeisung
	}
	existing.InvoiceChartLabelCommunity = req.InvoiceChartLabelCommunity
	existing.InvoiceChartLabelCommunityBezug = req.InvoiceChartLabelCommunityBezug
	existing.InvoiceChartLabelCommunityEinspeisung = req.InvoiceChartLabelCommunityEinspeisung
	existing.InvoiceChartLabelNetzbezug = req.InvoiceChartLabelNetzbezug
	existing.InvoiceChartLabelResteinspeisung = req.InvoiceChartLabelResteinspeisung
	existing.InvoiceChartLabelBezug = req.InvoiceChartLabelBezug
	existing.InvoiceChartLabelEinspeisung = req.InvoiceChartLabelEinspeisung

	// Web reports page chart colors — "" keeps the existing (defaulted) value
	if req.ReportChartColorAusgetauscht != "" {
		existing.ReportChartColorAusgetauscht = req.ReportChartColorAusgetauscht
	}
	if req.ReportChartColorRestbedarf != "" {
		existing.ReportChartColorRestbedarf = req.ReportChartColorRestbedarf
	}
	if req.ReportChartColorEinspeisungEeg != "" {
		existing.ReportChartColorEinspeisungEeg = req.ReportChartColorEinspeisungEeg
	}
	if req.ReportChartColorResteinspeisung != "" {
		existing.ReportChartColorResteinspeisung = req.ReportChartColorResteinspeisung
	}
	if req.ReportChartColorBilledEinspeisung != "" {
		existing.ReportChartColorBilledEinspeisung = req.ReportChartColorBilledEinspeisung
	}
	if req.ReportChartColorBilledBezug != "" {
		existing.ReportChartColorBilledBezug = req.ReportChartColorBilledBezug
	}
	if req.ReportChartColorEinnahmen != "" {
		existing.ReportChartColorEinnahmen = req.ReportChartColorEinnahmen
	}
	if req.ReportChartColorGutschriften != "" {
		existing.ReportChartColorGutschriften = req.ReportChartColorGutschriften
	}
	if req.ReportChartColorMemberEinspeisung != "" {
		existing.ReportChartColorMemberEinspeisung = req.ReportChartColorMemberEinspeisung
	}
	if req.ReportChartColorMemberBezug != "" {
		existing.ReportChartColorMemberBezug = req.ReportChartColorMemberBezug
	}

	// Validate before the update so an invalid value doesn't save half the form.
	if req.MinInvoiceAmountEur != nil && *req.MinInvoiceAmountEur < 0 {
		jsonError(w, "min_invoice_amount_eur must not be negative", http.StatusBadRequest)
		return
	}

	if err := h.eegRepo.Update(r.Context(), existing); err != nil {
		if msg, ok := eegUniqueViolationMessage(err); ok {
			jsonError(w, msg, http.StatusConflict)
			return
		}
		slog.Error("update EEG failed", "eeg_id", existing.ID, "error", err)
		jsonError(w, "failed to update EEG", http.StatusInternalServerError)
		return
	}
	// Separate column outside the repository scan, written on its own.
	if req.MinInvoiceAmountEur != nil {
		if err := h.eegRepo.SetMinInvoiceAmountEur(r.Context(), existing.ID, *req.MinInvoiceAmountEur); err != nil {
			jsonError(w, "failed to update EEG", http.StatusInternalServerError)
			return
		}
	}
	existing.MinInvoiceAmountEur, _ = h.eegRepo.GetMinInvoiceAmountEur(r.Context(), existing.ID)
	jsonOK(w, presentEEG(*existing))
}

// GetEEG godoc
// @Summary     Get EEG
// @Description Returns a single EEG by its UUID, scoped to the authenticated user's organization.
// @Tags        EEGs
// @Produce     json
// @Param       eegID  path      string      true  "EEG UUID"
// @Success     200  {object}  domain.EEG  "EEG object"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     404  {object}  map[string]string  "Not found"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID} [get]
func (h *EEGHandler) GetEEG(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	if claims == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	id, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}
	eeg, err := h.eegRepo.GetByID(r.Context(), id, claims.OrganizationID)
	if err != nil {
		jsonError(w, "EEG not found", http.StatusNotFound)
		return
	}
	eeg.MinInvoiceAmountEur, _ = h.eegRepo.GetMinInvoiceAmountEur(r.Context(), eeg.ID)
	jsonOK(w, presentEEG(*eeg))
}

// ListGapAlerts godoc
// @Summary     List current gap alerts for an EEG
// @Description Returns meter points with gap_alert_sent_at set (i.e. an alert was sent and data is still missing).
// @Tags        EEGs
// @Produce     json
// @Param       eegID  path      string  true  "EEG UUID"
// @Success     200  {array}   repository.MeterPointGap  "List of gap alerts"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/gap-alerts [get]
func (h *EEGHandler) ListGapAlerts(w http.ResponseWriter, r *http.Request) {
	_, _, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}

	eegID, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}

	gaps, err := h.meterPointRepo.ListCurrentGapAlerts(r.Context(), eegID)
	if err != nil {
		jsonError(w, "failed to list gap alerts", http.StatusInternalServerError)
		return
	}
	if gaps == nil {
		gaps = []repository.MeterPointGap{}
	}
	jsonOK(w, gaps)
}

// UploadLogo godoc
// @Summary     Upload EEG logo
// @Description Accepts a JPEG or PNG image (max 4 MB) via multipart/form-data field "logo", stores it on disk and updates the EEG logo.
// @Tags        EEGs
// @Accept      multipart/form-data
// @Produce     json
// @Param       eegID  path      string  true  "EEG UUID"
// @Param       logo   formData  file    true  "Logo image (JPEG or PNG, max 4 MB)"
// @Success     200  {object}  map[string]bool  "Upload status"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/logo [post]
func (h *EEGHandler) UploadLogo(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}

	if err := parseMultipartLimited(w, r, 4<<20); err != nil { // 4 MB
		jsonError(w, "failed to parse form", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("logo")
	if err != nil {
		jsonError(w, "logo file missing", http.StatusBadRequest)
		return
	}
	defer file.Close()

	ct := header.Header.Get("Content-Type")
	var ext string
	switch ct {
	case "image/jpeg", "image/jpg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	default:
		jsonError(w, "only JPEG and PNG are accepted", http.StatusBadRequest)
		return
	}

	logoDir := os.Getenv("INVOICE_DIR")
	if logoDir == "" {
		logoDir = "/data/invoices"
	}
	logoDir = filepath.Join(logoDir, "logos")
	if err := os.MkdirAll(logoDir, 0755); err != nil {
		jsonError(w, "failed to create logo directory", http.StatusInternalServerError)
		return
	}

	logoPath := filepath.Join(logoDir, eeg.ID.String()+ext)
	out, err := os.Create(logoPath)
	if err != nil {
		jsonError(w, "failed to write logo", http.StatusInternalServerError)
		return
	}
	defer out.Close()
	if _, err := io.Copy(out, file); err != nil {
		jsonError(w, "failed to write logo", http.StatusInternalServerError)
		return
	}

	if err := h.eegRepo.UpdateLogo(r.Context(), eeg.ID, logoPath); err != nil {
		jsonError(w, "failed to update logo path", http.StatusInternalServerError)
		return
	}

	jsonOK(w, map[string]bool{"uploaded": true})
}

// GetLogo godoc
// @Summary     Get EEG logo
// @Description Serves the stored logo image for an EEG. Returns image/jpeg or image/png depending on the stored file extension.
// @Tags        EEGs
// @Produce     image/jpeg
// @Produce     image/png
// @Param       eegID  path  string  true  "EEG UUID"
// @Success     200  {file}    binary  "Logo image"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     404  {object}  map[string]string  "Not found"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/logo [get]
// GetLogo handles GET /eegs/{eegID}/logo — serves the logo image file.
func (h *EEGHandler) GetLogo(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	if eeg.LogoPath == "" {
		http.NotFound(w, r)
		return
	}

	f, err := os.Open(eeg.LogoPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(eeg.LogoPath))
	ct := "image/png"
	if ext == ".jpg" || ext == ".jpeg" {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	io.Copy(w, f) //nolint:errcheck
}

// previewDesignRequest is the body for PreviewInvoiceDesign — the same shape as
// the invoice_design/invoice_accent_color/... fields on eegRequest, but never
// persisted; it's applied ad-hoc to a fixture invoice for the live preview.
type previewDesignRequest struct {
	InvoiceDesign                                string  `json:"invoice_design"`
	InvoiceAccentColor                           string  `json:"invoice_accent_color"`
	InvoiceLogoLeft                              bool    `json:"invoice_logo_left"`
	InvoiceFontFamily                            string  `json:"invoice_font_family"`
	InvoiceFontSize                              int     `json:"invoice_font_size"`
	InvoiceRowSpacing                            float64 `json:"invoice_row_spacing"`
	InvoiceFooterText                            string  `json:"invoice_footer_text"`
	InvoiceFooterMode                            string  `json:"invoice_footer_mode"`
	InvoicePreText                               string  `json:"invoice_pre_text"`
	InvoicePostText                              string  `json:"invoice_post_text"`
	InvoiceEnergyLabelZeitraumVon                string  `json:"invoice_energy_label_zeitraum_von"`
	InvoiceEnergyLabelZeitraumBis                string  `json:"invoice_energy_label_zeitraum_bis"`
	InvoiceEnergyLabelGesamtverbrauch            string  `json:"invoice_energy_label_gesamtverbrauch"`
	InvoiceEnergyLabelNetzbezug                  string  `json:"invoice_energy_label_netzbezug"`
	InvoiceEnergyLabelCommunityVerbrauch         string  `json:"invoice_energy_label_community_verbrauch"`
	InvoiceEnergyLabelGesamteinspeisung          string  `json:"invoice_energy_label_gesamteinspeisung"`
	InvoiceEnergyLabelAbnahmeEnergiegemeinschaft string  `json:"invoice_energy_label_abnahme_energiegemeinschaft"`
	InvoiceEnergyLabelResteinspeisung            string  `json:"invoice_energy_label_resteinspeisung"`
	InvoiceShowMonthlyBreakdown                  bool    `json:"invoice_show_monthly_breakdown"`
	InvoiceLogoScale                             float64 `json:"invoice_logo_scale"`
	InvoiceAlwaysShowZaehlpunkt                  bool    `json:"invoice_always_show_zaehlpunkt"`
	InvoiceCompactKuAmount                       bool    `json:"invoice_compact_ku_amount"`
	InvoiceChartType                             string  `json:"invoice_chart_type"`
	InvoiceChartTitle                            string  `json:"invoice_chart_title"`
	InvoiceChartColorCommunityBezug              string  `json:"invoice_chart_color_community_bezug"`
	InvoiceChartColorNetzbezug                   string  `json:"invoice_chart_color_netzbezug"`
	InvoiceChartColorCommunityEinspeisung        string  `json:"invoice_chart_color_community_einspeisung"`
	InvoiceChartColorResteinspeisung             string  `json:"invoice_chart_color_resteinspeisung"`
	InvoiceChartLabelCommunity                   string  `json:"invoice_chart_label_community"`
	InvoiceChartLabelCommunityBezug              string  `json:"invoice_chart_label_community_bezug"`
	InvoiceChartLabelCommunityEinspeisung        string  `json:"invoice_chart_label_community_einspeisung"`
	InvoiceChartLabelNetzbezug                   string  `json:"invoice_chart_label_netzbezug"`
	InvoiceChartLabelResteinspeisung             string  `json:"invoice_chart_label_resteinspeisung"`
	InvoiceChartLabelBezug                       string  `json:"invoice_chart_label_bezug"`
	InvoiceChartLabelEinspeisung                 string  `json:"invoice_chart_label_einspeisung"`
}

// PreviewInvoiceDesign godoc
// @Summary     Preview invoice design
// @Description Renders a sample invoice PDF with fixture data using the given (not necessarily saved) design parameters, and the EEG's real logo. Nothing is persisted.
// @Tags        EEGs
// @Accept      json
// @Produce     application/pdf
// @Param       eegID  path  string  true  "EEG UUID"
// @Param       design body previewDesignRequest true "Design parameters to preview"
// @Success     200  {file}    binary  "Sample PDF"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/invoice-design/preview [post]
func (h *EEGHandler) PreviewInvoiceDesign(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}

	var req previewDesignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !validInvoiceDesign(req.InvoiceDesign) {
		jsonError(w, "invalid invoice_design", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontFamily(req.InvoiceFontFamily) {
		jsonError(w, "invalid invoice_font_family", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceAccentColor) {
		jsonError(w, "invalid invoice_accent_color", http.StatusBadRequest)
		return
	}
	if !validInvoiceFontSize(req.InvoiceFontSize) {
		jsonError(w, "invalid invoice_font_size", http.StatusBadRequest)
		return
	}
	if !validInvoiceRowSpacing(req.InvoiceRowSpacing) {
		jsonError(w, "invalid invoice_row_spacing", http.StatusBadRequest)
		return
	}
	if !validInvoiceLogoScale(req.InvoiceLogoScale) {
		jsonError(w, "invalid invoice_logo_scale", http.StatusBadRequest)
		return
	}
	if !validInvoiceChartType(req.InvoiceChartType) {
		jsonError(w, "invalid invoice_chart_type", http.StatusBadRequest)
		return
	}
	if !validInvoiceFooterMode(req.InvoiceFooterMode) {
		jsonError(w, "invalid invoice_footer_mode", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorCommunityBezug) {
		jsonError(w, "invalid invoice_chart_color_community_bezug", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorNetzbezug) {
		jsonError(w, "invalid invoice_chart_color_netzbezug", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorCommunityEinspeisung) {
		jsonError(w, "invalid invoice_chart_color_community_einspeisung", http.StatusBadRequest)
		return
	}
	if !validInvoiceAccentColor(req.InvoiceChartColorResteinspeisung) {
		jsonError(w, "invalid invoice_chart_color_resteinspeisung", http.StatusBadRequest)
		return
	}

	// Start from the REAL EEG record (name, address, UID, IBAN/BIC, logo, invoice
	// texts, payment-notice config, ...) so the preview reflects the actual
	// community — only the design knobs under test (still unsaved) are overridden.
	// Member/invoice/energy data stays fictional (see SampleFixtureData).
	previewEEG := *eeg
	previewEEG.InvoiceDesign = req.InvoiceDesign
	previewEEG.InvoiceAccentColor = req.InvoiceAccentColor
	previewEEG.InvoiceLogoLeft = req.InvoiceLogoLeft
	previewEEG.InvoiceFontFamily = req.InvoiceFontFamily
	previewEEG.InvoiceFontSize = req.InvoiceFontSize
	previewEEG.InvoiceRowSpacing = req.InvoiceRowSpacing
	previewEEG.InvoiceFooterText = req.InvoiceFooterText
	previewEEG.InvoiceFooterMode = req.InvoiceFooterMode
	previewEEG.InvoicePreText = req.InvoicePreText
	previewEEG.InvoicePostText = req.InvoicePostText
	previewEEG.InvoiceEnergyLabelZeitraumVon = req.InvoiceEnergyLabelZeitraumVon
	previewEEG.InvoiceEnergyLabelZeitraumBis = req.InvoiceEnergyLabelZeitraumBis
	previewEEG.InvoiceEnergyLabelGesamtverbrauch = req.InvoiceEnergyLabelGesamtverbrauch
	previewEEG.InvoiceEnergyLabelNetzbezug = req.InvoiceEnergyLabelNetzbezug
	previewEEG.InvoiceEnergyLabelCommunityVerbrauch = req.InvoiceEnergyLabelCommunityVerbrauch
	previewEEG.InvoiceEnergyLabelGesamteinspeisung = req.InvoiceEnergyLabelGesamteinspeisung
	previewEEG.InvoiceEnergyLabelAbnahmeEnergiegemeinschaft = req.InvoiceEnergyLabelAbnahmeEnergiegemeinschaft
	previewEEG.InvoiceEnergyLabelResteinspeisung = req.InvoiceEnergyLabelResteinspeisung
	previewEEG.InvoiceShowMonthlyBreakdown = req.InvoiceShowMonthlyBreakdown
	previewEEG.InvoiceLogoScale = req.InvoiceLogoScale
	previewEEG.InvoiceAlwaysShowZaehlpunkt = req.InvoiceAlwaysShowZaehlpunkt
	previewEEG.InvoiceCompactKuAmount = req.InvoiceCompactKuAmount
	previewEEG.InvoiceChartType = req.InvoiceChartType
	previewEEG.InvoiceChartTitle = req.InvoiceChartTitle
	previewEEG.InvoiceChartColorCommunityBezug = req.InvoiceChartColorCommunityBezug
	previewEEG.InvoiceChartColorNetzbezug = req.InvoiceChartColorNetzbezug
	previewEEG.InvoiceChartColorCommunityEinspeisung = req.InvoiceChartColorCommunityEinspeisung
	previewEEG.InvoiceChartColorResteinspeisung = req.InvoiceChartColorResteinspeisung
	previewEEG.InvoiceChartLabelCommunity = req.InvoiceChartLabelCommunity
	previewEEG.InvoiceChartLabelCommunityBezug = req.InvoiceChartLabelCommunityBezug
	previewEEG.InvoiceChartLabelCommunityEinspeisung = req.InvoiceChartLabelCommunityEinspeisung
	previewEEG.InvoiceChartLabelNetzbezug = req.InvoiceChartLabelNetzbezug
	previewEEG.InvoiceChartLabelResteinspeisung = req.InvoiceChartLabelResteinspeisung
	previewEEG.InvoiceChartLabelBezug = req.InvoiceChartLabelBezug
	previewEEG.InvoiceChartLabelEinspeisung = req.InvoiceChartLabelEinspeisung

	_, member, inv, vat, energyRows, generationRows, history := invoice.SampleFixtureData()
	member.EegID = previewEEG.ID
	inv.EegID = previewEEG.ID

	var pdfData []byte
	var err error
	if req.InvoiceDesign == "individuell" {
		pdfData, err = invoice.GeneratePDFThemed(inv, &previewEEG, member, vat, history, energyRows, generationRows, invoice.ThemeFromEEG(&previewEEG))
	} else {
		pdfData, err = invoice.GeneratePDF(inv, &previewEEG, member, vat, history)
	}
	if err != nil {
		jsonError(w, "failed to render preview", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="Rechnungsdesign_Vorschau.pdf"`)
	w.Write(pdfData) //nolint:errcheck
}

// ExportStammdaten godoc
// @Summary     Export master data as XLSX
// @Description Generates and downloads an XLSX workbook with two sheets: Mitglieder (members) and Zählpunkte (meter points) for the given EEG.
// @Tags        EEGs
// @Produce     application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param       eegID  path  string  true  "EEG UUID"
// @Success     200  {file}    binary  "XLSX file attachment"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/export/stammdaten [get]
// ExportStammdaten handles GET /eegs/{eegID}/export/stammdaten
// Returns an XLSX with two sheets: Mitglieder and Zählpunkte.
func (h *EEGHandler) ExportStammdaten(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}

	members, err := h.memberRepo.ListByEeg(r.Context(), id)
	if err != nil {
		jsonError(w, "failed to list members", http.StatusInternalServerError)
		return
	}
	mps, err := h.meterPointRepo.ListByEeg(r.Context(), id)
	if err != nil {
		jsonError(w, "failed to list meter points", http.StatusInternalServerError)
		return
	}

	// Build member lookup for joining with meter points.
	memberMap := make(map[uuid.UUID]*domain.Member, len(members))
	for i := range members {
		memberMap[members[i].ID] = &members[i]
	}

	f := excelize.NewFile()

	// Sheet 1: Mitglieder — one row per member.
	sheet1 := "Mitglieder"
	f.SetSheetName("Sheet1", sheet1)
	headers1 := []string{
		"Mitglieds-Nr", "Name1", "Name2", "E-Mail", "IBAN", "Geschäftsrolle",
		"Straße", "PLZ", "Ort", "UID-Nr", "Status",
		"Titel", "Telefon", "Kontoinhaber", "Bankname", "SEPA-Mandat vom", "Beitrittsdatum",
	}
	for i, h := range headers1 {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheet1, cell, h)
	}
	for row, m := range members {
		r := row + 2
		vals := []any{
			m.MitgliedsNr, m.Name1, m.Name2, m.Email, m.IBAN, m.BusinessRole,
			m.Strasse, m.Plz, m.Ort, m.UidNummer, m.Status,
			m.Titel, m.Telefon, m.Kontoinhaber, m.Bankname, mandateDateString(m.SepaMandateSignedAt),
			mandateDateString(m.BeitrittsDatum),
		}
		for col, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(col+1, r)
			f.SetCellValue(sheet1, cell, v)
		}
	}

	// Sheet 2: Zählpunkte — one row per meter point, Mitglieds-Nr as FK.
	sheet2 := "Zählpunkte"
	f.NewSheet(sheet2)
	headers2 := []string{
		"Mitglieds-Nr", "Zählpunkt", "Energierichtung", "Verteilungsmodell",
		"Zuteilung %", "Status", "Registriert seit",
		"Zählpunkt-Straße", "Zählpunkt-PLZ", "Zählpunkt-Ort", "Umspannwerk", "Anlagenname",
	}
	for i, h := range headers2 {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheet2, cell, h)
	}
	rowNum := 2
	for _, mp := range mps {
		if mp.Status == "INACTIVE" || mp.Status == "DEACTIVATED" {
			continue
		}
		m, ok := memberMap[mp.MemberID]
		if !ok {
			continue
		}
		since := ""
		if mp.RegistriertSeit != nil {
			since = mp.RegistriertSeit.Format("2006-01-02")
		}
		vals := []any{
			m.MitgliedsNr, mp.Zaehlpunkt, mp.Energierichtung, mp.Verteilungsmodell,
			mp.ZugeteilteMenugePct, mp.Status, since,
			mp.Strasse, mp.Plz, mp.Ort, mp.Umspannwerk, mp.Anlagenname,
		}
		for col, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(col+1, rowNum)
			f.SetCellValue(sheet2, cell, v)
		}
		rowNum++
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		jsonError(w, "failed to generate XLSX", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"Stammdaten_%s.xlsx\"", id.String()[:8]))
	w.Write(buf.Bytes())
}

// ListMembers godoc
// @Summary     List members of an EEG
// @Description Returns all members belonging to the given EEG, each with their assigned meter points. Supports optional full-text search (q) and status filter.
// @Tags        EEGs
// @Produce     json
// @Param       eegID   path   string  true   "EEG UUID"
// @Param       q       query  string  false  "Full-text search string (name, email, member number)"
// @Param       status  query  string  false  "Filter by member status (ACTIVE or INACTIVE)"
// @Success     200  {array}   memberWithMeterPoints  "List of members with meter points"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID}/members [get]
func (h *EEGHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}
	q := r.URL.Query().Get("q")
	status := r.URL.Query().Get("status")
	stichtagStr := r.URL.Query().Get("stichtag")
	var stichtag *time.Time
	if stichtagStr != "" {
		if t, parseErr := time.Parse("2006-01-02", stichtagStr); parseErr == nil {
			stichtag = &t
		}
	}
	var members []domain.Member
	if q != "" || status != "" || stichtag != nil {
		members, err = h.memberRepo.SearchByEeg(r.Context(), id, q, status, stichtag)
	} else {
		members, err = h.memberRepo.ListByEeg(r.Context(), id)
	}
	if err != nil {
		jsonError(w, "failed to list members", http.StatusInternalServerError)
		return
	}

	allMPs, err := h.meterPointRepo.ListByEeg(r.Context(), id)
	if err != nil {
		jsonError(w, "failed to list meter points", http.StatusInternalServerError)
		return
	}
	mpsByMember := make(map[uuid.UUID][]domain.MeterPoint)
	for _, mp := range allMPs {
		mpsByMember[mp.MemberID] = append(mpsByMember[mp.MemberID], mp)
	}

	factors, err := h.participRepo.GetCurrentFactorsByEEG(r.Context(), id)
	if err != nil {
		factors = map[uuid.UUID]float64{} // non-fatal, fall back to 100%
	}

	mpIDs := make([]uuid.UUID, 0, len(allMPs))
	for _, mp := range allMPs {
		mpIDs = append(mpIDs, mp.ID)
	}
	edaStatus, err := h.meterPointRepo.GetEDAStatusByMeterPoints(r.Context(), mpIDs)
	if err != nil {
		edaStatus = map[uuid.UUID]repository.MeterPointEDAStatus{}
	}

	effTariffs, err := h.memberRepo.EffectiveTariffs(r.Context(), id)
	if err != nil {
		effTariffs = map[uuid.UUID]domain.EffectiveTariff{} // non-fatal, column just stays empty
	}

	extraMeterCounts, err := h.extraMeterRepo.CountByEeg(r.Context(), id)
	if err != nil {
		extraMeterCounts = map[uuid.UUID]int{} // non-fatal, counts just stay 0
	}

	result := make([]memberWithMeterPoints, 0, len(members))
	for _, m := range members {
		mw := toMemberWithMPs(m, mpsByMember[m.ID], factors, edaStatus)
		if et, ok := effTariffs[m.ID]; ok {
			mw.EffectiveTariff = &et
		}
		mw.ExtraMetersCount = extraMeterCounts[m.ID]
		result = append(result, mw)
	}
	jsonOK(w, result)
}

// DeleteEEG godoc
// @Summary     Delete EEG
// @Description Permanently deletes an EEG and all its associated data. This action is irreversible.
// @Tags        EEGs
// @Param       eegID  path  string  true  "EEG UUID"
// @Success     204  "No content"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Unauthorized"
// @Failure     404  {object}  map[string]string  "Not found"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Security    BearerAuth
// @Router      /eegs/{eegID} [delete]
// DeleteEEG handles DELETE /api/v1/eegs/{eegID}
func (h *EEGHandler) DeleteEEG(w http.ResponseWriter, r *http.Request) {
	claims := auth.ClaimsFromContext(r.Context())
	eegID, err := uuid.Parse(chi.URLParam(r, "eegID"))
	if err != nil {
		jsonError(w, "invalid EEG ID", http.StatusBadRequest)
		return
	}
	if err := h.eegRepo.Delete(r.Context(), eegID, claims.OrganizationID); err != nil {
		if err.Error() == "not found" {
			jsonError(w, "EEG not found", http.StatusNotFound)
			return
		}
		jsonError(w, "failed to delete EEG: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// eegUniqueViolationMessage turns a unique-constraint violation on the eegs
// table into a user-facing message (HTTP 409 instead of a bare 500).
func eegUniqueViolationMessage(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return "", false
	}
	if pgErr.ConstraintName == "eegs_gemeinschaft_id_key" {
		return "Diese Gemeinschafts-ID ist bereits vergeben (eine leere ID kann nur einmal verwendet werden — bitte die ID der Gemeinschaft angeben).", true
	}
	return "Eintrag existiert bereits (" + pgErr.ConstraintName + ").", true
}
