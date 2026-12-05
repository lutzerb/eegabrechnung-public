package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Organization represents a tenant/customer.
type Organization struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
}

// User represents a login user within an organization.
type User struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	Email          string    `json:"email"`
	PasswordHash   string    `json:"-"`
	Name           string    `json:"name"`
	Role           string    `json:"role"`
	CreatedAt      time.Time `json:"created_at"`
}

// EDAMessage represents an EDA protocol message.
type EDAMessage struct {
	ID           uuid.UUID  `json:"id"`
	MessageID    string     `json:"message_id"` // external message-id from MaKo header
	Direction    string     `json:"direction"`
	Process      string     `json:"process"` // EDA process code, e.g. EC_EINZEL_ANM, DATEN_CRMSG
	MessageType  string     `json:"message_type"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body,omitempty"`         // plain-text email body (MAIL transport)
	FromAddress  string     `json:"from_address,omitempty"` // sender EDA address
	ToAddress    string     `json:"to_address,omitempty"`   // recipient EDA address
	Status       string     `json:"status"`                 // pending | sent | ack | error | processed
	ErrorMsg     string     `json:"error_msg,omitempty"`
	ProcessedAt  *time.Time `json:"processed_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	EDAProcessID *uuid.UUID `json:"eda_process_id,omitempty"` // links to the originating eda_processes row, when matched
}

// EEGStats holds aggregate statistics for an EEG.
type EEGStats struct {
	MemberCount     int        `json:"member_count"`
	MeterPointCount int        `json:"meter_point_count"`
	InvoiceCount    int        `json:"invoice_count"`
	BillingRunCount int        `json:"billing_run_count"`
	TotalKwh        float64    `json:"total_kwh"`     // sum of consumption_kwh from invoices
	TotalRevenue    float64    `json:"total_revenue"` // sum of positive total_amount (consumer charges)
	LastBillingRun  *time.Time `json:"last_billing_run,omitempty"`
}

// EEG represents an Energiegemeinschaft.
type EEG struct {
	ID              uuid.UUID `json:"id"`
	OrganizationID  uuid.UUID `json:"organization_id"`
	PortalBaseURL   string    `json:"-"` // organizations.portal_base_url of the owning org — not serialized, used server-side for building links in outbound emails
	GemeinschaftID  string    `json:"gemeinschaft_id"`
	GemeinschaftTyp string    `json:"gemeinschaft_typ"` // EEG, GEA, BEG, P2P or EVA
	Netzbetreiber   string    `json:"netzbetreiber"`
	Name            string    `json:"name"`
	// Optional alias shown everywhere except legally binding documents (invoice
	// Rechnungssteller block, SEPA XML/mandate, onboarding declaration) - those
	// always use Name. Empty means "no alias", see DisplayNameOrName.
	DisplayName           string  `json:"display_name"`
	EnergyPrice           float64 `json:"energy_price"`            // consumer work price ct/kWh (net)
	ProducerPrice         float64 `json:"producer_price"`          // producer feed-in price ct/kWh (net)
	UseVat                bool    `json:"use_vat"`                 // include VAT on invoices
	VatPct                float64 `json:"vat_pct"`                 // VAT percentage (e.g. 20)
	MeterFeeEur           float64 `json:"meter_fee_eur"`           // flat fixed fee per member per period (not per meter point, despite the name)
	FreeKwh               float64 `json:"free_kwh"`                // complimentary kWh per member per period
	DiscountPct           float64 `json:"discount_pct"`            // discount on consumption in %
	ParticipationFeeEur   float64 `json:"participation_fee_eur"`   // fixed member participation fee per period
	ZaehlpunktsGebuehrEur float64 `json:"zaehlpunkts_gebuehr_eur"` // fee per active meter point per member per period
	// Optional per-kWh service fee, separate from EnergyPrice/ProducerPrice, shown
	// as its own invoice line. ServicegebuehrBezugCtKwh is charged on billed
	// consumption kWh and folded into the consumption (Bezug) net amount, so it
	// carries the same EEG-level VAT as the rest of the Bezug side.
	// ServicegebuehrEinspeisungCtKwh is charged on generation kWh but is ALSO
	// folded into the consumption net amount (not GenerationCredit) so it uses the
	// same EEG-level VAT instead of the member-specific generation VAT — the net
	// cash effect (a higher amount owed / lower payout) is identical to deducting
	// it from the feed-in credit directly. Both default to 0 (feature unused).
	ServicegebuehrBezugCtKwh       float64 `json:"servicegebuehr_bezug_ct_kwh"`
	ServicegebuehrEinspeisungCtKwh float64 `json:"servicegebuehr_einspeisung_ct_kwh"`
	BillingPeriod                  string  `json:"billing_period"` // monthly | quarterly | semiannual | annual
	InvoiceNumberPrefix            string  `json:"invoice_number_prefix"`
	InvoiceNumberDigits            int     `json:"invoice_number_digits"`
	InvoiceNumberStart             int     `json:"invoice_number_start"` // first invoice number for this EEG
	// KundenkontoStart is a per-EEG floor/suggestion for the freely-editable
	// Kundenkonto field on members — NOT a cross-EEG or org-wide sequence. An
	// org with several EEGs that wants "virtually continuous" numbers across
	// them sets a different start per EEG manually.
	KundenkontoStart  int    `json:"kundenkonto_start"`
	InvoicePreText    string `json:"invoice_pre_text"`
	InvoicePostText   string `json:"invoice_post_text"`
	InvoiceFooterText string `json:"invoice_footer_text"`
	// How InvoiceFooterText is rendered by the "individuell" design (pdf_theme.go):
	// "inline" (default) draws it once after the content, on whichever page that
	// lands on — "page" registers it as a real fpdf page footer, repeated at a fixed
	// position at the bottom of every page. Ignored by the standard design, which
	// always renders the footer inline.
	InvoiceFooterMode string `json:"invoice_footer_mode"`
	// Controls the "Zahlungshinweis" paragraph on consumer invoices (and, when not
	// "none", the Gutschrift's "Auszahlung" paragraph too): sepa_lastschrift
	// (default) | ueberweisung | custom | none
	InvoicePaymentNoticeMode string `json:"invoice_payment_notice_mode"`
	// Free-text template used when InvoicePaymentNoticeMode == "custom". Supports
	// {betrag}/{iban}/{eeg_iban}/{eeg_bic}/{datum} placeholders (same convention
	// as OnboardingContractText's {iban}/{datum}).
	InvoicePaymentNoticeText string `json:"invoice_payment_notice_text"`
	// Free-form template for the Rechnung/Gutschrift dispatch email's subject/body.
	// Empty (default) = fall back to the hardcoded text in invoice/email.go.
	// Supports {{name}} (with title)/{{titel}}/{{vorname}}/{{nachname}}/{{mitglieds_nr}}/{{eeg_name}}/
	// {{dokumenttyp}}/{{rechnungsnummer}}/{{zeitraum}}/{{zeitraum_von}}/{{zeitraum_bis}}/
	// {{betrag}}/{{bezug_kwh}}/{{einspeisung_kwh}}/{{bezug_zeile}}/{{einspeisung_zeile}}/
	// {{gesamtbetrag_zeile}}/{{zahlungshinweis}}/{{portal_link}}.
	InvoiceEmailSubject string `json:"invoice_email_subject"`
	InvoiceEmailBody    string `json:"invoice_email_body"`
	// Controls how fixed fees (meter/participation fee, Zählpunktsgebühr) are charged:
	// per_month (default: fee × started calendar months of the billing period) | per_invoice (once per billing run)
	FeeBillingMode string `json:"fee_billing_mode"`
	// MinInvoiceAmountEur: Mindestbetrag je Rechnung for the "bisher offener Betrag"
	// card in the member portal; 0 = off. Not part of the EEG repository scan —
	// GetEEG/UpdateEEG fill it via EEGRepository.GetMinInvoiceAmountEur.
	MinInvoiceAmountEur float64 `json:"min_invoice_amount_eur"`
	// Company logo path (stored as absolute filesystem path)
	LogoPath string `json:"logo_path"`
	// Credit note settings (for VAT-liable producers)
	GenerateCreditNotes    bool   `json:"generate_credit_notes"`     // if true, pure producers with UID number get Gutschrift instead of Rechnung
	CreditNoteNumberPrefix string `json:"credit_note_number_prefix"` // e.g. "GS"
	CreditNoteNumberDigits int    `json:"credit_note_number_digits"` // e.g. 5
	// SEPA banking details for payment file generation
	IBAN           string `json:"iban"`             // EEG's own bank account IBAN
	BIC            string `json:"bic"`              // EEG's bank BIC (optional)
	SepaCreditorID string `json:"sepa_creditor_id"` // SEPA Gläubiger-ID for pain.008
	// EDA communication settings (Austrian MaKo protocol)
	EdaTransitionDate  *time.Time `json:"eda_transition_date,omitempty"` // date from which EDA email replaces XLSX import
	EdaMarktpartnerID  string     `json:"eda_marktpartner_id"`           // own EC/GC/RC number for outbound messages
	EdaNetzbetreiberID string     `json:"eda_netzbetreiber_id"`          // Netzbetreiber ECNumber to send messages to
	EdaDisModel        string     `json:"eda_dis_model"`                 // ECDisModel declared to the Netzbetreiber for this community: S (statisch) | D (dynamisch, default)
	// Accounting / DATEV export configuration
	AccountingRevenueAccount int    `json:"accounting_revenue_account"` // Erlöskonto (default 4000)
	AccountingExpenseAccount int    `json:"accounting_expense_account"` // Aufwandskonto Einspeisung (default 5000)
	AccountingDebitorPrefix  int    `json:"accounting_debitor_prefix"`  // base for member debitor accounts (default 10000)
	DatevConsultantNr        string `json:"datev_consultant_nr"`        // DATEV Beraternummer (optional)
	DatevClientNr            string `json:"datev_client_nr"`            // DATEV Mandantennummer (optional)
	// Rechnungssteller (§11 UStG) — EEG address shown on invoices
	Strasse   string `json:"strasse"`
	Plz       string `json:"plz"`
	Ort       string `json:"ort"`
	UidNummer string `json:"uid_nummer"` // EEG VAT ID (optional, not all EEGs are VAT-registered)
	// Founding date — coverage tool will not flag days before this as missing
	Gruendungsdatum *time.Time `json:"gruendungsdatum,omitempty"`
	// Onboarding contract text shown to applicants (may include {iban} and {datum} placeholders)
	OnboardingContractText string `json:"onboarding_contract_text"`
	// ReferralOptions is the EEG-configurable list of "how did you hear about us" choices
	// shown on the public onboarding form. "Sonstiges" is always additionally offered by
	// the frontend and is not part of this list.
	ReferralOptions []string `json:"referral_options"`
	// Per-EEG EDA credentials (IMAP polling + SMTP send to edanet.at).
	// Passwords are stored encrypted in the DB; the repository decrypts them for
	// internal use (worker, mail send) but they are NEVER serialized to JSON
	// (json:"-") — API responses and backups only carry the Has* flags below.
	// Updates send the password via the handler's own request struct; empty
	// means "keep existing".
	EDAIMAPHost     string `json:"eda_imap_host"`
	EDAIMAPUser     string `json:"eda_imap_user"`
	EDAIMAPPassword string `json:"-"`

	EDASmtpHost     string `json:"eda_smtp_host"`
	EDASmtpUser     string `json:"eda_smtp_user"`
	EDASmtpPassword string `json:"-"`
	EDASmtpFrom     string `json:"eda_smtp_from"`

	// Per-EEG invoice SMTP credentials (Rechnungsversand via resend / own SMTP).
	SMTPHost     string `json:"smtp_host"`
	SMTPUser     string `json:"smtp_user"`
	SMTPPassword string `json:"-"`
	SMTPFrom     string `json:"smtp_from"`

	// SMTP authentication of the invoice SMTP: "password" (default) or
	// "microsoft_oauth" (XOAUTH2 via client-credentials against the EEG's own
	// Entra app registration; SMTPUser is then the mailbox).
	SMTPAuthMode             string     `json:"smtp_auth_mode"`
	SMTPOAuthTenantID        string     `json:"smtp_oauth_tenant_id"`
	SMTPOAuthClientID        string     `json:"smtp_oauth_client_id"`
	SMTPOAuthClientSecret    string     `json:"-"`
	HasSMTPOAuthClientSecret bool       `json:"has_smtp_oauth_client_secret"`
	SMTPOAuthSecretExpiresAt *time.Time `json:"smtp_oauth_secret_expires_at"`

	// Read-only indicators whether an (encrypted) password is stored — lets the
	// UI show "Passwort gesetzt" without ever transporting the secret itself.
	HasEdaImapPassword bool `json:"has_eda_imap_password"`
	HasEdaSmtpPassword bool `json:"has_eda_smtp_password"`
	HasSmtpPassword    bool `json:"has_smtp_password"`

	// SepaPreNotificationDays is the minimum days between invoice date and SEPA collection.
	// SEPA Rulebook mandates ≥14 days. Configurable per EEG. Default: 14.
	SepaPreNotificationDays int `json:"sepa_pre_notification_days"`
	// ReferralBonusEur (Migration 114) is the default flat referral-bonus credit an
	// admin grants a member for successfully referring a new member (Mitglieder
	// werben Mitglieder). Editable per grant, this is only the pre-filled default.
	ReferralBonusEur float64 `json:"referral_bonus_eur"`
	// ReferralEnabled (Migration 124) switches the whole "Mitglieder werben Mitglieder" concept on/off per EEG.
	ReferralEnabled bool `json:"referral_enabled"`
	// IsDemo marks this EEG as a demo — emails and EDA messages are suppressed
	IsDemo bool `json:"is_demo"`
	// Auto-billing: create draft billing run automatically on a fixed day each month/quarter
	AutoBillingEnabled    bool       `json:"auto_billing_enabled"`
	AutoBillingDayOfMonth int        `json:"auto_billing_day_of_month"` // 1–28
	AutoBillingPeriod     string     `json:"auto_billing_period"`       // "monthly"|"quarterly"
	AutoBillingLastRunAt  *time.Time `json:"auto_billing_last_run_at,omitempty"`
	// Gap alert: notify when meter points have no readings for N days
	GapAlertEnabled       bool `json:"gap_alert_enabled"`
	GapAlertThresholdDays int  `json:"gap_alert_threshold_days"` // default 5
	// OnboardingReminderEnabled gates both 72h onboarding reminders (eda_sent requests
	// and abandoned email verifications). Default true.
	OnboardingReminderEnabled bool `json:"onboarding_reminder_enabled"`
	// EnergyImbalanceThresholdPromille is the tolerance (‰ of the larger total) for the
	// community-wide generation-vs-consumption balance warning on billing runs. Default 1 (=0.1%).
	EnergyImbalanceThresholdPromille float64 `json:"energy_imbalance_threshold_promille"`
	// Portal: whether to show full energy data (total consumption/generation) in the member portal
	PortalShowFullEnergy bool `json:"portal_show_full_energy"`
	// Portal: whether to show EEG-wide community statistics ("Übersicht Gemeinschaft": total
	// generation, Autarkiegrad, Eigenverbrauchsanteil, community consumption breakdown) in the
	// member portal. Distinct from PortalShowFullEnergy, which only affects a member's OWN
	// totals. Default false (opt-in) — see migration 117.
	PortalShowCommunityStats bool `json:"portal_show_community_stats"`
	// Invoice visual design: "standard" (default fpdf layout) or "individuell" (alternate
	// Oikos-style layout, see internal/invoice/pdf_theme.go). The four fields below are only
	// applied when InvoiceDesign == "individuell".
	InvoiceDesign      string `json:"invoice_design"`
	InvoiceAccentColor string `json:"invoice_accent_color"` // hex, e.g. "#c9b89a"
	InvoiceLogoLeft    bool   `json:"invoice_logo_left"`
	InvoiceFontFamily  string `json:"invoice_font_family"` // dejavu | roboto | opensans | ptserif
	InvoiceFontSize    int    `json:"invoice_font_size"`   // pt, 8-12
	// Column headers for the "individuell" design's energy breakdown table
	// (see internal/invoice/pdf_theme.go's drawEnergyPeriodTable). Not used by
	// the standard design (no equivalent table there).
	InvoiceEnergyLabelZeitraumVon        string `json:"invoice_energy_label_zeitraum_von"`
	InvoiceEnergyLabelZeitraumBis        string `json:"invoice_energy_label_zeitraum_bis"`
	InvoiceEnergyLabelGesamtverbrauch    string `json:"invoice_energy_label_gesamtverbrauch"`
	InvoiceEnergyLabelNetzbezug          string `json:"invoice_energy_label_netzbezug"`
	InvoiceEnergyLabelCommunityVerbrauch string `json:"invoice_energy_label_community_verbrauch"`
	// Column headers for the generation-side counterpart table (Gesamteinspeisung/
	// Abnahme durch Energiegemeinschaft/Resteinspeisung, see drawGenerationPeriodTable)
	// — rendered alongside the consumption table above when the member has generation.
	InvoiceEnergyLabelGesamteinspeisung          string `json:"invoice_energy_label_gesamteinspeisung"`
	InvoiceEnergyLabelAbnahmeEnergiegemeinschaft string `json:"invoice_energy_label_abnahme_energiegemeinschaft"`
	InvoiceEnergyLabelResteinspeisung            string `json:"invoice_energy_label_resteinspeisung"`
	// Whether each fee-type line item is shown even when its total is 0,00 € —
	// individually selectable per fee type, applies to both invoice designs.
	InvoiceShowZeroFeeFixgebuehr                bool `json:"invoice_show_zero_fee_fixgebuehr"`
	InvoiceShowZeroFeeZaehlpunktsgebuehr        bool `json:"invoice_show_zero_fee_zaehlpunktsgebuehr"`
	InvoiceShowZeroFeeServicegebuehrBezug       bool `json:"invoice_show_zero_fee_servicegebuehr_bezug"`
	InvoiceShowZeroFeeServicegebuehrEinspeisung bool `json:"invoice_show_zero_fee_servicegebuehr_einspeisung"`
	// Whether the "individuell" design's measurement table (top) and pricing
	// table (bottom) list every calendar month individually on multi-month
	// invoices, or collapse to the period total per Zählpunkt/direction.
	// Default true (unchanged current behavior). pdf_theme.go still forces
	// monthly rows regardless of this flag whenever the tariff price actually
	// varied across months (see monthlyEnergyPriceVaries/monthlyGenerationPriceVaries).
	InvoiceShowMonthlyBreakdown bool `json:"invoice_show_monthly_breakdown"`
	// Line/row spacing scale factor for the "individuell" design (see
	// InvoiceTheme.RowSpacing / theme.h() in pdf_theme.go); 1.0 = unscaled.
	InvoiceRowSpacing float64 `json:"invoice_row_spacing"`
	// Logo height scale factor for the "individuell" design (see
	// InvoiceTheme.LogoScale in pdf_theme.go); 1.0 = unscaled (auto-matches
	// the EEG address block height). Valid range 0.5-2.5.
	InvoiceLogoScale float64 `json:"invoice_logo_scale"`
	// Forces the "individuell" design's Zählpunkt sub-heading band to show
	// even when the invoice covers only a single Zählpunkt (see
	// InvoiceTheme.AlwaysShowZaehlpunkt / showZPHeadings in pdf_theme.go).
	InvoiceAlwaysShowZaehlpunkt bool `json:"invoice_always_show_zaehlpunkt"`
	// Kleinunternehmer-EEG (UseVat=false) im "individuell"-Design: statt Netto/USt 0 %/Brutto
	// nur eine Zeile "Betrag Bezug" (mit § 6 Z 27-Hinweis), siehe InvoiceTheme.CompactKuAmount.
	InvoiceCompactKuAmount bool `json:"invoice_compact_ku_amount"`
	// Which Verbrauchsentwicklungsgrafik the "individuell" design shows: "absolute"
	// (default, kWh bar chart) or "percentage" (100%-stacked Community-vs-Netz/Rest
	// chart, see InvoiceTheme.ChartType / drawPercentBarChartThemed in pdf_theme.go).
	InvoiceChartType string `json:"invoice_chart_type"`
	// Optional custom title for the Verbrauchsentwicklungsgrafik; empty falls back
	// to the chart type's built-in default title (see InvoiceTheme.ChartTitle).
	InvoiceChartTitle string `json:"invoice_chart_title"`
	// Per-segment hex colors for the percentage chart variant only (see
	// InvoiceTheme.ChartColor* / drawPercentBarChartThemed in pdf_theme.go) — the
	// absolute chart (drawBarChartThemed) keeps its own fixed blue/green.
	InvoiceChartColorCommunityBezug       string `json:"invoice_chart_color_community_bezug"`
	InvoiceChartColorNetzbezug            string `json:"invoice_chart_color_netzbezug"`
	InvoiceChartColorCommunityEinspeisung string `json:"invoice_chart_color_community_einspeisung"`
	InvoiceChartColorResteinspeisung      string `json:"invoice_chart_color_resteinspeisung"`
	// Legend/axis label overrides for the Verbrauchsentwicklungsgrafik (see
	// InvoiceTheme.ChartLabel* / drawBarChartThemed / drawPercentBarChartThemed) —
	// empty falls back to the hardcoded German default, same convention as
	// InvoiceChartTitle. Community*/Netzbezug/Resteinspeisung apply to the
	// percentage chart variant; Bezug/Einspeisung apply to the absolute chart.
	InvoiceChartLabelCommunity            string `json:"invoice_chart_label_community"`
	InvoiceChartLabelCommunityBezug       string `json:"invoice_chart_label_community_bezug"`
	InvoiceChartLabelCommunityEinspeisung string `json:"invoice_chart_label_community_einspeisung"`
	InvoiceChartLabelNetzbezug            string `json:"invoice_chart_label_netzbezug"`
	InvoiceChartLabelResteinspeisung      string `json:"invoice_chart_label_resteinspeisung"`
	InvoiceChartLabelBezug                string `json:"invoice_chart_label_bezug"`
	InvoiceChartLabelEinspeisung          string `json:"invoice_chart_label_einspeisung"`
	// Report page chart colors (web reports page, /eegs/{id}/reports — see
	// web/components/energy-charts.tsx). Independent of the InvoiceChartColor*
	// fields above, which only affect the PDF invoice chart. Each defaults (via
	// the migration 122 column default) to the chart's original hardcoded hex.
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
	// ExtraMetersEnabled toggles the Zusatzzähler feature (manually-read submeters,
	// e.g. Wärmepumpe) for this EEG. Default false — the UI only shows the extra-meter
	// management pages/cards when this is on.
	ExtraMetersEnabled bool      `json:"extra_meters_enabled"`
	CreatedAt          time.Time `json:"created_at"`
}

// DisplayNameOrName returns the EEG's alias if set, otherwise falls back to
// its legal Name. Use this for anything shown to users (navigation, lists,
// emails, portal) - never for legally binding documents (invoice
// Rechnungssteller block, SEPA XML/mandate, onboarding declaration), which
// must keep using Name directly.
func (e EEG) DisplayNameOrName() string {
	if e.DisplayName != "" {
		return e.DisplayName
	}
	return e.Name
}

// Member represents a member of an EEG.
//
// VAT rules (per Austrian EEG law):
//
//   - Consumer invoices (Rechnung): VAT is determined solely by the EEG's
//     UseVat/VatPct settings. Member-level VAT fields are NOT applied here.
//
//   - Producer credit notes (Gutschrift, not yet implemented): VAT is
//     determined by the member's properties:
//
//   - UidNummer present           → Reverse Charge (0% + RC text)
//
//   - BusinessRole == "landwirt_pauschaliert" → 13% + § 22 UStG text
//
//   - BusinessRole == "gemeinde_hoheitlich"   → 0% + sovereignty text
//
//   - otherwise (Privatperson / Kleinunternehmer) → 0% + § 6 exemption text
//
//   - UseVat / VatPct on the member are reserved for future manual overrides
//     on credit notes and are not applied to consumer invoices.
type Member struct {
	ID          uuid.UUID `json:"id"`
	EegID       uuid.UUID `json:"eeg_id"`
	MitgliedsNr string    `json:"mitglieds_nr"`
	// Kundenkonto is a freely editable customer account number (e.g. for the
	// EEG operator's own external bookkeeping/CRM), independent of MitgliedsNr.
	// Empty = not yet assigned. Unique per EEG (members_eeg_kundenkonto_uidx),
	// never org-wide.
	Kundenkonto string `json:"kundenkonto"`
	Name1       string `json:"name1"`
	Name2       string `json:"name2"`
	// Titel is an optional academic title / salutation suffix (e.g. "DI (FH)", "Mag."). Informational.
	Titel   string `json:"titel"`
	Email   string `json:"email"`
	Telefon string `json:"telefon"`
	IBAN    string `json:"iban"`
	// Kontoinhaber is the account holder of IBAN when it differs from the member
	// (e.g. partner, company). Empty = the member's own name (see AccountHolderName).
	Kontoinhaber string `json:"kontoinhaber"`
	// Bankname is the bank's name. Informational only.
	Bankname string `json:"bankname"`
	Strasse  string `json:"strasse"`
	Plz      string `json:"plz"`
	Ort      string `json:"ort"`
	// BusinessRole classifies the member for VAT purposes on credit notes.
	// Valid values: "privat", "kleinunternehmer", "verein", "landwirt_pauschaliert",
	// "unternehmen", "gemeinde_bga", "gemeinde_hoheitlich"
	BusinessRole string `json:"business_role"`
	// UidNummer is the member's VAT ID (UID).
	// When set, the member is treated as VAT-liable → Reverse Charge on credit notes.
	UidNummer string `json:"uid_nummer"`
	// UseVat / VatPct: reserved for future manual override on credit notes.
	// NOT applied to consumer invoices (those use only the EEG's settings).
	UseVat *bool    `json:"use_vat"`
	VatPct *float64 `json:"vat_pct"`
	// Status tracks the member's lifecycle: ACTIVE | REGISTERED | NEW | INACTIVE
	Status         string     `json:"status"`
	BeitrittsDatum *time.Time `json:"beitritts_datum,omitempty"`
	AustrittsDatum *time.Time `json:"austritts_datum,omitempty"`
	// SEPA mandate data captured during onboarding (used for mandate PDF)
	SepaMandateSignedAt *time.Time `json:"sepa_mandate_signed_at,omitempty"`
	SepaMandateSignedIP string     `json:"sepa_mandate_signed_ip,omitempty"`
	SepaMandateText     string     `json:"sepa_mandate_text,omitempty"`
	// SepaMandateQuelle: "" = online signed (onboarding/portal/service API),
	// SepaMandateQuelleManuell = date entered by an admin (paper mandate, migration).
	SepaMandateQuelle string `json:"sepa_mandate_quelle,omitempty"`
	// ReferralCode (Migration 114) is a lazily-generated, unguessable token used to
	// build this member's personal "Mitglieder werben Mitglieder" invite link. Empty
	// until first requested via the member portal.
	ReferralCode string `json:"referral_code,omitempty"`
	// ReferredByMemberID is set when this member joined via another member's referral
	// link (resolved server-side from the onboarding request's referral code at
	// submit time, carried over on conversion). Nil for organic joins.
	ReferredByMemberID *uuid.UUID `json:"referred_by_member_id,omitempty"`
	// TariffScheduleID (Migration 121) is the EEG-wide tariff plan explicitly assigned to the
	// member; nil = the EEG's Standardtarif applies.
	TariffScheduleID *uuid.UUID `json:"tariff_schedule_id,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// ZaehlpunktShortDigits is how many trailing characters of the Zählpunkt are
// printed when the Zählpunkt has an Anlagenname.
const ZaehlpunktShortDigits = 13

// ZaehlpunktLabel returns the Zählpunkt as printed on invoices and in reports.
// Without Anlagenname: the full Zählpunkt. With Anlagenname: the last 13 characters
// of the Zählpunkt (marked with a leading "…") followed by the full, never shortened
// name: "…1000009227526 – PV Dach Süd".
func ZaehlpunktLabel(zaehlpunkt, anlagenname string) string {
	n := strings.TrimSpace(anlagenname)
	if n == "" {
		return zaehlpunkt
	}
	zp := []rune(strings.TrimSpace(zaehlpunkt))
	short := string(zp)
	if len(zp) > ZaehlpunktShortDigits {
		short = "…" + string(zp[len(zp)-ZaehlpunktShortDigits:])
	}
	return short + " – " + n
}

// SepaMandateQuelleManuell marks a mandate date entered by an admin (paper mandate,
// taken over from a previous system) instead of an online confirmation.
const SepaMandateQuelleManuell = "manuell"

// FullName returns the member's name as printed on documents and used in e-mail salutations:
// Titel (e.g. "Dr.", "Dipl.-Ing. Mag."), Name1 and Name2, separated by single spaces.
// Banking data (AccountHolderName, pain.001/008) stays without the title.
func (m *Member) FullName() string {
	return strings.Join(strings.Fields(m.Titel+" "+m.Name1+" "+m.Name2), " ")
}

// AccountHolderName returns the name of the IBAN's account holder for SEPA purposes
// (debtor in pain.008, creditor in pain.001, debtor on the mandate PDF):
// the explicit Kontoinhaber when set, otherwise the member's full name.
func (m *Member) AccountHolderName() string {
	if k := strings.TrimSpace(m.Kontoinhaber); k != "" {
		return k
	}
	return strings.TrimSpace(m.Name1 + " " + m.Name2)
}

// EffectiveTariff describes which tariff plan is valid for a member right now.
// Source: "individual" (active Individualtarif) | "assigned" | "default".
type EffectiveTariff struct {
	ScheduleID *uuid.UUID `json:"schedule_id,omitempty"`
	Name       string     `json:"name"`
	Source     string     `json:"source"`
}

// MemberReferralBonus (Migration 114) records a manually-granted flat referral
// bonus for the referrer of a successfully converted member. Applied automatically
// (fully, in one line) to the referrer's next billing run while status=pending;
// flipped to "applied" only once that billing run is finalized.
type MemberReferralBonus struct {
	ID               uuid.UUID  `json:"id"`
	EegID            uuid.UUID  `json:"eeg_id"`
	ReferrerMemberID uuid.UUID  `json:"referrer_member_id"`
	ReferredMemberID uuid.UUID  `json:"referred_member_id"`
	AmountEur        float64    `json:"amount_eur"`
	Status           string     `json:"status"` // pending | applied | cancelled
	GrantedAt        time.Time  `json:"granted_at"`
	GrantedBy        *uuid.UUID `json:"granted_by,omitempty"`
	AppliedInvoiceID *uuid.UUID `json:"applied_invoice_id,omitempty"`
	AppliedAt        *time.Time `json:"applied_at,omitempty"`
	// Denormalized display fields, populated only by list queries that join members.
	ReferrerName string `json:"referrer_name,omitempty"`
	ReferredName string `json:"referred_name,omitempty"`
}

// SepaMandateHistoryEntry is an archived snapshot of a member's SEPA mandate,
// preserved whenever the IBAN changes so past mandates stay retrievable
// (e.g. for audit / due-diligence purposes).
type SepaMandateHistoryEntry struct {
	ID         uuid.UUID  `json:"id"`
	MemberID   uuid.UUID  `json:"member_id"`
	EegID      uuid.UUID  `json:"eeg_id"`
	IBAN       string     `json:"iban"`
	SignedAt   *time.Time `json:"signed_at,omitempty"`
	SignedIP   string     `json:"signed_ip"`
	SignedText string     `json:"signed_text"`
	ArchivedAt time.Time  `json:"archived_at"`
	Reason     string     `json:"reason"`
}

// MeterPoint represents a Zählpunkt.
type MeterPoint struct {
	ID                  uuid.UUID  `json:"id"`
	MemberID            uuid.UUID  `json:"member_id"`
	EegID               uuid.UUID  `json:"eeg_id"`
	Zaehlpunkt          string     `json:"zaehlpunkt"`
	Energierichtung     string     `json:"energierichtung"`
	Verteilungsmodell   string     `json:"verteilungsmodell"`
	ZugeteilteMenugePct float64    `json:"zugeteilte_menge_pct"`
	Status              string     `json:"status"`
	RegistriertSeit     *time.Time `json:"registriert_seit,omitempty"`
	AbgemeldetAm        *time.Time `json:"abgemeldet_am,omitempty"`
	GenerationType      *string    `json:"generation_type,omitempty"` // PV | Windkraft | Wasserkraft; only for GENERATION meters
	GapAlertSentAt      *time.Time `json:"gap_alert_sent_at,omitempty"`
	Notes               string     `json:"notes"`
	Strasse             string     `json:"strasse"` // optional, informational Standort-Adresse
	Plz                 string     `json:"plz"`
	Ort                 string     `json:"ort"`
	ConsentID           string     `json:"consent_id"`  // NB-assigned ConsentId from ZUSTIMMUNG_ECON; required for CM_REV_SP
	Umspannwerk         string     `json:"umspannwerk"` // optional, informational Umspannwerk of the Zählpunkt
	// Anlagenname is the member-given name of the Zählpunkt/plant (e.g. "PV Dach Süd"),
	// printed next to the Zählpunkt on invoices and in reports. Optional.
	Anlagenname string    `json:"anlagenname"`
	CreatedAt   time.Time `json:"created_at"`
}

// MeterPointRegistrationPeriod is one Anmeldung/Abmeldung period for a Zählpunkt.
// Keyed by (eeg_id, zaehlpunkt) rather than meter_point_id so the history stays
// complete across Zählpunkt-recycling (a new meter_points row for a new member reusing
// the same Zählpunkt) as well as re-registration of the same row.
type MeterPointRegistrationPeriod struct {
	ID              uuid.UUID  `json:"id"`
	EegID           uuid.UUID  `json:"eeg_id"`
	Zaehlpunkt      string     `json:"zaehlpunkt"`
	MeterPointID    *uuid.UUID `json:"meter_point_id,omitempty"`
	RegistriertSeit time.Time  `json:"registriert_seit"`
	AbgemeldetAm    *time.Time `json:"abgemeldet_am,omitempty"`
	ConsentID       string     `json:"consent_id"`
	Source          string     `json:"source"` // eda | manual | backfill
	Reason          string     `json:"reason"`
	CreatedAt       time.Time  `json:"created_at"`
}

// EnergyReading represents a single 15-minute energy reading.
type EnergyReading struct {
	ID           uuid.UUID `json:"id"`
	MeterPointID uuid.UUID `json:"meter_point_id"`
	Ts           time.Time `json:"ts"`
	WhTotal      float64   `json:"wh_total"`
	WhCommunity  float64   `json:"wh_community"`
	WhSelf       float64   `json:"wh_self"`
	Source       string    `json:"source"`  // "xlsx" or "eda"
	Quality      string    `json:"quality"` // L0 (total), L1 (measured), L2 (substitute), L3 (faulty — excluded from billing)
	CreatedAt    time.Time `json:"created_at"`
}

// EDAError represents a failed inbound EDA message stored for operator review.
type EDAError struct {
	ID          uuid.UUID  `json:"id"`
	EegID       *uuid.UUID `json:"eeg_id,omitempty"`
	Direction   string     `json:"direction"`
	MessageType string     `json:"message_type"`
	Subject     string     `json:"subject"`
	RawContent  string     `json:"raw_content"`
	ErrorMsg    string     `json:"error_msg"`
	CreatedAt   time.Time  `json:"created_at"`
}

// EDAWorkerStatus holds the last-known state of the EDA worker.
type EDAWorkerStatus struct {
	TransportMode string     `json:"transport_mode"`
	LastPollAt    *time.Time `json:"last_poll_at,omitempty"`
	LastError     string     `json:"last_error"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// BillingRun groups all invoices created in one billing operation.
// BillingType ("all" | "consumption_only" | "production_only") and MemberIDs
// (nil = all members) record the run's scope so the overlap check can allow
// complementary runs over the same period (e.g. production_only after
// consumption_only, or a second disjoint member subset).
type BillingRun struct {
	ID           uuid.UUID `json:"id"`
	EegID        uuid.UUID `json:"eeg_id"`
	PeriodStart  time.Time `json:"period_start"`
	PeriodEnd    time.Time `json:"period_end"`
	Status       string    `json:"status"`
	BillingType  string    `json:"billing_type"`
	MemberIDs    []string  `json:"member_ids,omitempty"`
	InvoiceCount int       `json:"invoice_count"`
	TotalAmount  float64   `json:"total_amount"`
	CreatedAt    time.Time `json:"created_at"`
}

// EEGMeterParticipation records a meter point's participation in an EEG
// with a given factor and date range (Mehrfachteilnahme, Austrian EAG).
type EEGMeterParticipation struct {
	ID                  uuid.UUID  `json:"id"`
	EegID               uuid.UUID  `json:"eeg_id"`
	MeterPointID        uuid.UUID  `json:"meter_point_id"`
	ParticipationFactor float64    `json:"participation_factor"` // 0.0001–100
	ShareType           string     `json:"share_type"`           // GC | RC_R | RC_L | CC
	ValidFrom           time.Time  `json:"valid_from"`
	ValidUntil          *time.Time `json:"valid_until,omitempty"` // nil = open-ended
	Notes               string     `json:"notes"`
	CreatedAt           time.Time  `json:"created_at"`
}

// ExtraMeter is a manually-read submeter (e.g. Wärmepumpe, Werkstatt) that is
// NOT a Netzbetreiber smart meter and never receives EDA/Zählpunkt data.
// Billed as its own line item using cumulative counter readings (see ExtraMeterReading).
type ExtraMeter struct {
	ID        uuid.UUID `json:"id"`
	EegID     uuid.UUID `json:"eeg_id"`
	MemberID  uuid.UUID `json:"member_id"`
	Label     string    `json:"label"`
	Status    string    `json:"status"` // ACTIVE | INACTIVE
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
}

// ExtraMeterReading is one manually-entered Zählerstand (cumulative counter value)
// for an ExtraMeter. Consumption for a billing period is the difference between
// the readings bracketing the period.
type ExtraMeterReading struct {
	ID           uuid.UUID  `json:"id"`
	ExtraMeterID uuid.UUID  `json:"extra_meter_id"`
	ReadingDate  time.Time  `json:"reading_date"`
	CounterValue float64    `json:"counter_value"` // kWh, cumulative
	Notes        string     `json:"notes"`
	CreatedBy    *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// Invoice represents a billing invoice for a member.
type Invoice struct {
	ID             uuid.UUID `json:"id"`
	MemberID       uuid.UUID `json:"member_id"`
	EegID          uuid.UUID `json:"eeg_id"`
	PeriodStart    time.Time `json:"period_start"`
	PeriodEnd      time.Time `json:"period_end"`
	TotalKwh       float64   `json:"total_kwh"`       // consumption kWh (for display/stats)
	TotalAmount    float64   `json:"total_amount"`    // gross saldo incl. VAT (may be negative for producers)
	NetAmount      float64   `json:"net_amount"`      // net amount before VAT
	VatAmount      float64   `json:"vat_amount"`      // total VAT (consumption + generation)
	VatPctApplied  float64   `json:"vat_pct_applied"` // EEG-level VAT rate (consumption side)
	ConsumptionKwh float64   `json:"consumption_kwh"` // community kWh consumed
	GenerationKwh  float64   `json:"generation_kwh"`  // community kWh generated/fed in
	// Split net amounts — stored separately to enable per-account EA import bookings
	ConsumptionNetAmount float64 `json:"consumption_net_amount"` // net Bezug (consumption charge before VAT)
	GenerationNetAmount  float64 `json:"generation_net_amount"`  // net Einspeisung (generation credit before VAT)
	// Split VAT — consumption uses EEG-level rate, generation uses member-specific rate
	ConsumptionVatPct    float64    `json:"consumption_vat_pct"`
	ConsumptionVatAmount float64    `json:"consumption_vat_amount"`
	GenerationVatPct     float64    `json:"generation_vat_pct"`
	GenerationVatAmount  float64    `json:"generation_vat_amount"`
	PdfPath              string     `json:"pdf_path"`
	StornoPdfPath        string     `json:"storno_pdf_path"` // set when invoice is formally cancelled (storno document)
	SentAt               *time.Time `json:"sent_at,omitempty"`
	InvoiceNumber        *int       `json:"invoice_number,omitempty"`
	Status               string     `json:"status"`
	DocumentType         string     `json:"document_type"` // "invoice" or "credit_note"
	BillingRunID         *uuid.UUID `json:"billing_run_id,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	// Payment tracking
	PaidAt *time.Time `json:"paid_at,omitempty"`
	// SEPA return (Rücklastschrift) tracking
	SepaReturnAt     *time.Time `json:"sepa_return_at,omitempty"`
	SepaReturnReason string     `json:"sepa_return_reason,omitempty"`
	SepaReturnNote   string     `json:"sepa_return_note,omitempty"`
}

// MonthlyEnergyRow holds aggregated energy and financial data for one calendar month.
type MonthlyEnergyRow struct {
	Month          time.Time `json:"month"`
	ConsumptionKwh float64   `json:"consumption_kwh"`
	GenerationKwh  float64   `json:"generation_kwh"`
	Revenue        float64   `json:"revenue"` // sum of positive invoice totals (consumer charges incl. VAT)
	Payouts        float64   `json:"payouts"` // absolute sum of negative invoice totals (producer credits)
}

// MemberStat holds aggregated invoice totals for one member over a time range.
type MemberStat struct {
	MemberID            uuid.UUID `json:"member_id"`
	ConsumptionKwh      float64   `json:"consumption_kwh"`       // EEG share consumed (wh_self)
	GenerationKwh       float64   `json:"generation_kwh"`        // EEG share fed in (wh_community)
	ConsumptionTotalKwh float64   `json:"consumption_total_kwh"` // total consumption (wh_total); 0 for billed mode
	GenerationTotalKwh  float64   `json:"generation_total_kwh"`  // total generation (wh_total); 0 for billed mode
	TotalAmount         float64   `json:"total_amount"`
	InvoiceCount        int       `json:"invoice_count"`
	L3ReadingCount      int       `json:"l3_reading_count"` // number of L3 (faulty) readings in the period; 0 in billed mode
}

// AnnualReportMeterPoint is one meter point entry in the annual report member list.
type AnnualReportMeterPoint struct {
	Zaehlpunkt      string     `json:"zaehlpunkt"`
	Anlagenname     string     `json:"anlagenname,omitempty"`
	Energierichtung string     `json:"energierichtung"`
	GenerationType  *string    `json:"generation_type,omitempty"`
	RegistriertSeit *time.Time `json:"registriert_seit,omitempty"`
	AbgemeldetAm    *time.Time `json:"abgemeldet_am,omitempty"`
}

// AnnualReportMember is one member row in the annual report.
type AnnualReportMember struct {
	MemberID       uuid.UUID                `json:"member_id"`
	MitgliedsNr    string                   `json:"mitglieds_nr"`
	Name           string                   `json:"name"`
	Email          string                   `json:"email"`
	Strasse        string                   `json:"strasse"`
	Plz            string                   `json:"plz"`
	Ort            string                   `json:"ort"`
	MemberType     string                   `json:"member_type"`
	BeitrittsDatum *time.Time               `json:"beitritts_datum,omitempty"`
	AustrittsDatum *time.Time               `json:"austritts_datum,omitempty"`
	Zaehlpunkte    []AnnualReportMeterPoint `json:"zaehlpunkte"`
	WhConsumption  float64                  `json:"wh_consumption"`
	WhGeneration   float64                  `json:"wh_generation"`
	WhCommunity    float64                  `json:"wh_community"`
	Invoiced       float64                  `json:"invoiced"`
	Credited       float64                  `json:"credited"`
	InvoiceCount   int                      `json:"invoice_count"`
}

// EnergySummaryRow holds raw energy metrics aggregated from energy_readings for a time bucket.
type EnergySummaryRow struct {
	Period             time.Time `json:"period"`
	WhSelf             float64   `json:"wh_self"`              // EEG share consumed (CONSUMPTION wh_self)
	WhCommunity        float64   `json:"wh_community"`         // EEG share fed in (GENERATION wh_community)
	WhTotalConsumption float64   `json:"wh_total_consumption"` // total consumption (CONSUMPTION wh_total)
	WhTotalGeneration  float64   `json:"wh_total_generation"`  // total generation (GENERATION wh_total)
	WhRestbedarf       float64   `json:"wh_restbedarf"`        // grid demand = wh_total_consumption - wh_self
	WhResteinspeisung  float64   `json:"wh_resteinspeisung"`   // grid export  = wh_total_generation - wh_community
}

// EDAProcess tracks an open EDA protocol process (Anmeldung, Abmeldung, Teilnahmefaktor).
type EDAProcess struct {
	ID                  uuid.UUID  `json:"id"`
	EegID               uuid.UUID  `json:"eeg_id"`
	MeterPointID        *uuid.UUID `json:"meter_point_id,omitempty"`
	ProcessType         string     `json:"process_type"`    // EC_REQ_ONL, EC_REQ_OFF, CM_REV_SP, EC_PRTFACT_CHG, CR_REQ_PT
	Status              string     `json:"status"`          // pending, sent, first_confirmed, confirmed, completed, rejected, error
	ConversationID      string     `json:"conversation_id"` // links outbound to inbound confirmations
	Zaehlpunkt          string     `json:"zaehlpunkt"`
	ValidFrom           *time.Time `json:"valid_from,omitempty"`
	ParticipationFactor *float64   `json:"participation_factor,omitempty"`
	ShareType           string     `json:"share_type"` // GC, RC_R, RC_L, CC, NONE, MULTI
	// ECMPList-specific fields (EC_PRTFACT_CHG)
	ECDisModel              string     `json:"ec_dis_model"`       // S = statisch, D = dynamisch
	DateTo                  *time.Time `json:"date_to,omitempty"`  // ECMPList DateTo
	EnergyDirection         string     `json:"energy_direction"`   // CONSUMPTION or GENERATION
	ECShare                 *float64   `json:"ec_share,omitempty"` // optional share % in static model
	InitiatedAt             time.Time  `json:"initiated_at"`
	DeadlineAt              *time.Time `json:"deadline_at,omitempty"` // 2 months for ANM (EAG §16e)
	CompletedAt             *time.Time `json:"completed_at,omitempty"`
	ErrorMsg                string     `json:"error_msg"`
	ErrorNotificationSentAt *time.Time `json:"error_notification_sent_at,omitempty"`
	// Response info from inbound CMNotification (populated by worker on ANTWORT/ZUSTIMMUNG_ECON).
	ResponseCodes      []string   `json:"response_codes"`
	MeterOwnerName     string     `json:"meter_owner_name"`
	PortalApprovalURL  string     `json:"portal_approval_url"`
	CustomerNotifiedAt *time.Time `json:"customer_notified_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	// Joined field — only populated by ListByEEG, empty in other queries.
	MemberName string `json:"member_name,omitempty"`
}

// Job represents an async job.
type Job struct {
	ID        uuid.UUID `json:"id"`
	Type      string    `json:"type"`
	Payload   []byte    `json:"payload"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OnboardingMeterPoint is a meter point entry in an onboarding request.
type OnboardingMeterPoint struct {
	Zaehlpunkt          string  `json:"zaehlpunkt"`
	Direction           string  `json:"direction"`                      // CONSUMPTION or GENERATION
	GenerationType      string  `json:"generation_type,omitempty"`      // PV | Windkraft | Wasserkraft | Biomasse | Sonstige — only for GENERATION
	ParticipationFactor float64 `json:"participation_factor,omitempty"` // 0..100; 0 means default (100)
	Strasse             string  `json:"strasse,omitempty"`              // optional Standort-Adresse
	Plz                 string  `json:"plz,omitempty"`
	Ort                 string  `json:"ort,omitempty"`
	Anlagenname         string  `json:"anlagenname,omitempty"` // optional name of the Zählpunkt/plant
}

// OnboardingRequest tracks a new member signing up for an EEG.
// Status flow: pending → converted (approve triggers member creation) or rejected.
type OnboardingRequest struct {
	ID                  uuid.UUID              `json:"id"`
	EegID               uuid.UUID              `json:"eeg_id"`
	Status              string                 `json:"status"`
	Name1               string                 `json:"name1"`
	Name2               string                 `json:"name2"`
	Email               string                 `json:"email"`
	Phone               string                 `json:"phone"`
	Strasse             string                 `json:"strasse"`
	PLZ                 string                 `json:"plz"`
	Ort                 string                 `json:"ort"`
	IBAN                string                 `json:"iban"`
	BIC                 string                 `json:"bic"`
	MemberType          string                 `json:"member_type"`   // CONSUMER | PRODUCER | PROSUMER
	BusinessRole        string                 `json:"business_role"` // privat | kleinunternehmer | ...
	UidNummer           string                 `json:"uid_nummer"`
	UseVat              bool                   `json:"use_vat"`
	MeterPoints         []OnboardingMeterPoint `json:"meter_points"`
	BeitrittsDatum      *time.Time             `json:"beitritts_datum,omitempty"` // desired join date from applicant
	ContractAcceptedAt  *time.Time             `json:"contract_accepted_at,omitempty"`
	ContractIP          string                 `json:"contract_ip"`
	MagicToken          string                 `json:"-"`
	MagicTokenExpiresAt time.Time              `json:"-"`
	AdminNotes          string                 `json:"admin_notes"`
	ReferralSource      string                 `json:"referral_source"`      // optional: how the applicant heard about the EEG
	ReferralSourceNote  string                 `json:"referral_source_note"` // optional free text, only meaningful when ReferralSource == "Sonstiges"
	// ReferredByMemberID is resolved server-side from an optional referral code
	// submitted with the application (never trusted/shown back to the applicant —
	// see handler.SubmitOnboarding). Nil when no valid code was given.
	ReferredByMemberID *uuid.UUID `json:"referred_by_member_id,omitempty"`
	// ReferredByName/Code are display-only (filled by the admin handlers, not stored):
	// the referring member's name and their code, so the admin sees who recruited the applicant.
	ReferralCodeEntered string     `json:"referral_code_entered,omitempty"` // code the applicant typed (normalized), even if not counted
	ReferredByName      string     `json:"referred_by_name,omitempty"`
	ReferredByCode      string     `json:"referred_by_code,omitempty"`
	ConvertedMemberID   *uuid.UUID `json:"converted_member_id,omitempty"`
	ReminderSentAt      *time.Time `json:"reminder_sent_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// StammdatenRow holds parsed data from a single Stammdaten XLSX row.
type StammdatenRow struct {
	Netzbetreiber       string
	GemeinschaftID      string
	Zaehlpunkt          string
	Energierichtung     string
	Verteilungsmodell   string
	ZugeteilteMenugePct float64
	Name1               string
	Name2               string
	Email               string
	IBAN                string
	BusinessRole        string
	Strasse             string
	Plz                 string
	Ort                 string
	MitgliedsNr         string
	Zaehlpunktstatus    string
	RegistriertSeit     string
	MPStrasse           string // optional Standort-Adresse des Zählpunkts
	MPPlz               string
	MPOrt               string
	// Optionale Zusatzspalten des internen Formats (leer = unverändert, nie löschend).
	Titel           string
	Telefon         string
	Kontoinhaber    string
	Bankname        string
	SepaMandatDatum string // Datum des Papier-/Altsystem-Mandats; nur übernommen, wenn noch keins existiert
	BeitrittsDatum  string // Beitritt des Mitglieds; leer = gespeichertes Datum bleibt
	MPNotiz         string // Zusatz für die Notiz des Zählpunkts (eegfaktura: Zählernummer, Wechselrichter); wird ergänzt, nie ersetzt
	// ParticipationFactor: Teilnahmefaktor in %, der als Mehrfachteilnahme erfasst wird
	// (nur eegfaktura; 0 oder 100 = kein Eintrag nötig).
	ParticipationFactor float64
	MPUmspannwerk       string
	MPAnlagenname       string
}

// EnergyRow holds a single parsed row from an energy XLSX.
type EnergyRow struct {
	MeterID     string
	Ts          time.Time
	WhTotal     float64
	WhCommunity float64
	WhSelf      float64
	Quality     string // L0/L1/L2/L3, from the "MM" quality column paired with the value column; "" if the file carries none
}

// CampaignAttachment holds metadata for an email attachment.
type CampaignAttachment struct {
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
	FilePath string `json:"-"`
}

// MemberEmailCampaign records a bulk email sent to all EEG members.
type MemberEmailCampaign struct {
	ID             uuid.UUID            `json:"id"`
	EegID          uuid.UUID            `json:"eeg_id"`
	Subject        string               `json:"subject"`
	HtmlBody       string               `json:"html_body"`
	RecipientCount int                  `json:"recipient_count"`
	Attachments    []CampaignAttachment `json:"attachments"`
	CreatedAt      time.Time            `json:"created_at"`
}

// EEGDocument is a file downloadable by members in the portal.
type EEGDocument struct {
	ID               uuid.UUID `json:"id"`
	EegID            uuid.UUID `json:"eeg_id"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	Filename         string    `json:"filename"`
	FilePath         string    `json:"-"` // server-side path, not exposed
	MimeType         string    `json:"mime_type"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	SortOrder        int       `json:"sort_order"`
	ShowInOnboarding bool      `json:"show_in_onboarding"`
	CreatedAt        time.Time `json:"created_at"`
}

// TariffSchedule is a named pricing model with time-varying entries.
// A schedule with MemberID == nil is the EEG-wide default; one with MemberID set
// is a member-specific Individualtarif that overrides individual EEG fee fields when
// the corresponding *Override pointer is non-nil (nil = fall back to the EEG default).
type TariffSchedule struct {
	ID          uuid.UUID  `json:"id"`
	EegID       uuid.UUID  `json:"eeg_id"`
	MemberID    *uuid.UUID `json:"member_id,omitempty"`
	Name        string     `json:"name"`
	Granularity string     `json:"granularity"` // annual | monthly | daily | quarter_hour
	// IsActive on an EEG-wide plan means "released/assignable" (several may be active in parallel);
	// on an Individualtarif it means "currently applied" (at most one per member).
	IsActive bool `json:"is_active"`
	// IsDefault marks the EEG-wide Standardtarif (exactly one per EEG, always active).
	IsDefault bool `json:"is_default"`
	// AssignedMemberCount is the number of members explicitly assigned to this EEG-wide plan.
	AssignedMemberCount int           `json:"assigned_member_count"`
	EntryCount          int           `json:"entry_count,omitempty"`
	Entries             []TariffEntry `json:"entries,omitempty"`
	CreatedAt           time.Time     `json:"created_at"`

	// Member-specific overrides (only meaningful when MemberID != nil). nil = use EEG default.
	FreeKwhOverride             *float64 `json:"free_kwh_override,omitempty"`
	DiscountPctOverride         *float64 `json:"discount_pct_override,omitempty"`
	MeterFeeEurOverride         *float64 `json:"meter_fee_eur_override,omitempty"`
	ParticipationFeeEurOverride *float64 `json:"participation_fee_eur_override,omitempty"`
	ZaehlpunktsGebuehrOverride  *float64 `json:"zaehlpunkts_gebuehr_eur_override,omitempty"`
	// nil = EEG default rate, 0 = member is exempt from this service fee, otherwise a custom rate.
	ServicegebuehrBezugCtKwhOverride       *float64 `json:"servicegebuehr_bezug_ct_kwh_override,omitempty"`
	ServicegebuehrEinspeisungCtKwhOverride *float64 `json:"servicegebuehr_einspeisung_ct_kwh_override,omitempty"`
}

// TariffEntry is a price valid within a time range.
type TariffEntry struct {
	ID            uuid.UUID `json:"id"`
	ScheduleID    uuid.UUID `json:"schedule_id"`
	ValidFrom     time.Time `json:"valid_from"`
	ValidUntil    time.Time `json:"valid_until"`
	EnergyPrice   float64   `json:"energy_price"`   // ct/kWh
	ProducerPrice float64   `json:"producer_price"` // ct/kWh
	CreatedAt     time.Time `json:"created_at"`
}

// EmailLogEntry records one outgoing email attempt.
type EmailLogEntry struct {
	ID        uuid.UUID  `json:"id"`
	EegID     uuid.UUID  `json:"eeg_id"`
	EmailType string     `json:"email_type"`
	ToAddress string     `json:"to_address"`
	Subject   string     `json:"subject"`
	Status    string     `json:"status"` // sent | failed
	ErrorMsg  string     `json:"error_msg,omitempty"`
	MemberID  *uuid.UUID `json:"member_id,omitempty"`
	InvoiceID *uuid.UUID `json:"invoice_id,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Gemeinschaftstypen. The Marktpartner-ID prefix of the EDA participant
// depends on the type (see MarktpartnerPrefix).
const (
	GemeinschaftEEG = "EEG" // Erneuerbare-Energie-Gemeinschaft (§79 EAG), RC
	GemeinschaftGEA = "GEA" // Gemeinschaftliche Erzeugungsanlage (§16c ElWOG), GC
	GemeinschaftBEG = "BEG" // Bürgerenergiegemeinschaft (§16a ElWOG), CC
	GemeinschaftP2P = "P2P" // Peer-to-Peer (ElWG-Novelle 2026), Präfix PP
	GemeinschaftEVA = "EVA" // Eigenversorgungsanlage (ElWG-Novelle 2026), Präfix SC
)

// MarktpartnerPrefix returns the two-letter Marktpartner-ID prefix for a
// Gemeinschaftstyp and whether the type is known.
func MarktpartnerPrefix(typ string) (string, bool) {
	switch typ {
	case GemeinschaftEEG:
		return "RC", true
	case GemeinschaftGEA:
		return "GC", true
	case GemeinschaftBEG:
		return "CC", true
	case GemeinschaftP2P:
		return "PP", true
	case GemeinschaftEVA:
		return "SC", true
	}
	return "", false
}

// ShareTypeFor returns the ECType/ShareType (GC, RC_R, RC_L, CC) the community
// is registered with at the Netzbetreiber. override is eegs.eda_share_type: only an
// EEG may set it (RC_R or RC_L, see ValidShareTypeOverride); otherwise the type
// decides: EEG → RC_R (regional), GEA → GC, BEG → CC. P2P/EVA keep the previous
// default GC until their EDA details are implemented.
func ShareTypeFor(gemeinschaftTyp, override string) string {
	if gemeinschaftTyp == GemeinschaftEEG && (override == "RC_R" || override == "RC_L") {
		return override
	}
	switch gemeinschaftTyp {
	case GemeinschaftEEG:
		return "RC_R"
	case GemeinschaftBEG:
		return "CC"
	default:
		return "GC"
	}
}

// ValidShareTypeOverride reports whether override may be stored in
// eegs.eda_share_type for a community of this type: empty (automatic) always,
// RC_R/RC_L only for an EEG.
func ValidShareTypeOverride(gemeinschaftTyp, override string) bool {
	if override == "" {
		return true
	}
	return gemeinschaftTyp == GemeinschaftEEG && (override == "RC_R" || override == "RC_L")
}

// ValidGemeinschaftTyp reports whether typ is a known Gemeinschaftstyp.
func ValidGemeinschaftTyp(typ string) bool {
	_, ok := MarktpartnerPrefix(typ)
	return ok
}

// AllowsMultiNetzbetreiber reports whether a community of this type may span
// several Netzbetreiber: no single eda_netzbetreiber_id is required and the
// target NB is derived per Zählpunkt (BEG; P2P/EVA from 2026-10 — initially only
// within one NB, multi-NB expected ~April 2027).
func AllowsMultiNetzbetreiber(typ string) bool {
	switch typ {
	case GemeinschaftBEG, GemeinschaftP2P, GemeinschaftEVA:
		return true
	}
	return false
}

// InvoiceLine ist eine strukturierte Position einer Rechnung/Gutschrift (Migration 20261105120000).
// Gutschrift-Positionen (Einspeisung, Werbebonus) tragen negative Beträge; die Summe aller
// net_amount-Werte einer Rechnung entspricht invoices.net_amount. Altrechnungen haben keine Positionen.
type InvoiceLine struct {
	ID            uuid.UUID      `json:"id"`
	InvoiceID     uuid.UUID      `json:"invoice_id"`
	Pos           int            `json:"pos"`
	Kind          string         `json:"kind"`
	Side          string         `json:"side"` // consumption | generation | other
	Description   string         `json:"description"`
	Quantity      *float64       `json:"quantity,omitempty"`
	Unit          string         `json:"unit"`
	UnitPrice     *float64       `json:"unit_price,omitempty"`
	UnitPriceUnit string         `json:"unit_price_unit"`
	NetAmount     float64        `json:"net_amount"`
	VatPct        float64        `json:"vat_pct"`
	VatAmount     float64        `json:"vat_amount"`
	PeriodFrom    *time.Time     `json:"period_from,omitempty"`
	PeriodTo      *time.Time     `json:"period_to,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}
