// Typed API client for eegabrechnung backend

export interface EEG {
  id: string;
  gemeinschaft_id: string;
  gemeinschaft_typ: string; // "EEG" | "GEA" | "BEG" | "P2P" | "EVA"
  netzbetreiber: string;
  name: string;
  display_name?: string; // optional alias shown everywhere except legal documents (invoices, SEPA, onboarding declaration); empty = fall back to name
  energy_price: number;        // ct/kWh
  producer_price: number;      // ct/kWh
  use_vat: boolean;
  vat_pct: number;
  meter_fee_eur: number;
  free_kwh: number;
  discount_pct: number;
  participation_fee_eur: number;
  zaehlpunkts_gebuehr_eur: number; // fee per active meter point per member per period
  servicegebuehr_bezug_ct_kwh: number; // ct/kWh, optional service fee on consumption, own invoice line
  servicegebuehr_einspeisung_ct_kwh: number; // ct/kWh, optional service fee on generation, own invoice line
  min_invoice_amount_eur?: number; // Mindestbetrag je Rechnung (portal open-balance card), 0 = off
  referral_bonus_eur: number; // default "Mitglieder werben Mitglieder" bonus amount, editable per grant
  referral_enabled: boolean;
  billing_period: string;      // monthly|quarterly|semiannual|annual
  invoice_number_prefix: string;
  invoice_number_digits: number;
  invoice_number_start: number;
  kundenkonto_start?: number; // per-EEG floor/suggestion for the freely-editable member Kundenkonto field; no cross-EEG sequence
  invoice_pre_text: string;
  invoice_post_text: string;
  invoice_footer_text: string;
  invoice_footer_mode?: string; // "individuell" design only: inline (default, once after content) | page (fixed on every page)
  invoice_payment_notice_mode: string; // sepa_lastschrift | ueberweisung | custom | none
  invoice_payment_notice_text: string; // used when invoice_payment_notice_mode === "custom"; placeholders: {betrag} {iban} {eeg_iban} {eeg_bic} {datum}
  invoice_email_subject: string; // custom Rechnungsversand-Betreff-Template; "" = Standardtext
  invoice_email_body: string; // custom Rechnungsversand-Body-Template; "" = Standardtext
  fee_billing_mode: string; // per_month | per_invoice
  logo_path: string;
  generate_credit_notes: boolean;
  credit_note_number_prefix: string;
  credit_note_number_digits: number;
  iban: string;
  bic: string;
  sepa_creditor_id: string;
  sepa_pre_notification_days?: number; // SEPA pre-notification period in days (default 14)
  // EDA communication settings
  eda_marktpartner_id: string;
  eda_netzbetreiber_id: string;
  eda_transition_date?: string; // ISO date string YYYY-MM-DD
  eda_dis_model: string; // S (statisch) | D (dynamisch) — ECDisModel, für die ganze Gemeinschaft festgelegt
  // Accounting / DATEV
  accounting_revenue_account: number;
  accounting_expense_account: number;
  accounting_debitor_prefix: number;
  datev_consultant_nr: string;
  datev_client_nr: string;
  // Rechnungssteller address (§11 UStG)
  strasse: string;
  plz: string;
  ort: string;
  uid_nummer: string;
  gruendungsdatum?: string; // ISO date string YYYY-MM-DD
  onboarding_contract_text?: string;
  referral_options?: string[];
  is_demo?: boolean;
  // Auto-billing
  auto_billing_enabled?: boolean;
  auto_billing_day_of_month?: number; // 1–28, 0 = not set
  auto_billing_period?: string;       // "monthly"|"quarterly"
  auto_billing_last_run_at?: string;  // ISO datetime
  // Gap alert
  gap_alert_enabled?: boolean;
  gap_alert_threshold_days?: number;  // default 5
  // Onboarding reminders (72h follow-ups), default true
  onboarding_reminder_enabled?: boolean;
  // Energy imbalance warning (generation vs. consumption balance on billing runs)
  energy_imbalance_threshold_promille?: number; // ‰, default 1
  // Member portal
  portal_show_full_energy?: boolean;
  portal_show_community_stats?: boolean;
  // Invoice visual design ("standard" | "individuell")
  invoice_design?: string;
  invoice_accent_color?: string; // hex, e.g. "#c9b89a"
  invoice_logo_left?: boolean;
  invoice_font_family?: string; // dejavu | roboto | opensans | ptserif
  invoice_font_size?: number;   // pt, 8-12
  invoice_row_spacing?: number; // scale factor, 0.7-1.3, default 1.0
  invoice_energy_label_zeitraum_von?: string;
  invoice_energy_label_zeitraum_bis?: string;
  invoice_energy_label_gesamtverbrauch?: string;
  invoice_energy_label_netzbezug?: string;
  invoice_energy_label_community_verbrauch?: string;
  invoice_energy_label_gesamteinspeisung?: string;
  invoice_energy_label_abnahme_energiegemeinschaft?: string;
  invoice_energy_label_resteinspeisung?: string;
  invoice_show_zero_fee_fixgebuehr?: boolean;
  invoice_show_zero_fee_zaehlpunktsgebuehr?: boolean;
  invoice_show_zero_fee_servicegebuehr_bezug?: boolean;
  invoice_show_zero_fee_servicegebuehr_einspeisung?: boolean;
  // "individuell" design: list every calendar month individually on multi-month
  // invoices vs. collapse to the period total per Zählpunkt/direction (default true)
  invoice_show_monthly_breakdown?: boolean;
  invoice_logo_scale?: number; // scale factor, 0.5-1.5, default 1.0
  invoice_always_show_zaehlpunkt?: boolean;
  invoice_compact_ku_amount?: boolean;
  invoice_chart_type?: string; // absolute | percentage, default absolute
  invoice_chart_title?: string; // custom chart title; empty = chart type's built-in default
  invoice_chart_color_community_bezug?: string; // hex; percentage chart only
  invoice_chart_color_netzbezug?: string; // hex; percentage chart only
  invoice_chart_color_community_einspeisung?: string; // hex; percentage chart only
  invoice_chart_color_resteinspeisung?: string; // hex; percentage chart only
  // Legend/axis label overrides for the chart; empty = hardcoded German default
  invoice_chart_label_community?: string; // percentage chart, same-color case
  invoice_chart_label_community_bezug?: string; // percentage chart
  invoice_chart_label_community_einspeisung?: string; // percentage chart
  invoice_chart_label_netzbezug?: string; // percentage chart
  invoice_chart_label_resteinspeisung?: string; // percentage chart
  invoice_chart_label_bezug?: string; // absolute chart
  invoice_chart_label_einspeisung?: string; // absolute chart
  // Web reports page chart colors (hex) — independent of the invoice_chart_color_* fields above
  report_chart_color_ausgetauscht?: string;
  report_chart_color_restbedarf?: string;
  report_chart_color_einspeisung_eeg?: string;
  report_chart_color_resteinspeisung?: string;
  report_chart_color_billed_einspeisung?: string;
  report_chart_color_billed_bezug?: string;
  report_chart_color_einnahmen?: string;
  report_chart_color_gutschriften?: string;
  report_chart_color_member_einspeisung?: string;
  report_chart_color_member_bezug?: string;
  // Zusatzzähler feature toggle — manually-read submeters (e.g. Wärmepumpe), default off
  extra_meters_enabled?: boolean;
  created_at?: string;
  // Per-EEG EDA credentials (passwords omitted from API responses)
  eda_imap_host?: string;
  eda_imap_user?: string;
  eda_smtp_host?: string;
  eda_smtp_user?: string;
  eda_smtp_from?: string;
  // Per-EEG invoice SMTP credentials (passwords omitted from API responses)
  smtp_host?: string;
  smtp_user?: string;
  smtp_from?: string;
  // Read-only: whether an encrypted password is stored (the secret itself is never returned)
  has_eda_imap_password?: boolean;
  has_eda_smtp_password?: boolean;
  has_smtp_password?: boolean;
}

export interface EDAProcess {
  id: string;
  eeg_id: string;
  meter_point_id?: string;
  process_type: string;         // EC_REQ_ONL | EC_REQ_OFF | CM_REV_SP | EC_PRTFACT_CHG | CR_REQ_PT
  status: string;               // pending | sent | first_confirmed | confirmed | completed | rejected | error
  conversation_id: string;
  zaehlpunkt: string;
  valid_from?: string;
  participation_factor?: number;
  share_type?: string;
  initiated_at: string;
  deadline_at?: string;
  completed_at?: string;
  error_msg?: string;
  created_at: string;
  member_name?: string;
}

export interface CreateEEGRequest {
  gemeinschaft_id: string;
  netzbetreiber: string;
  name: string;
  energy_price: number;
  producer_price?: number;
  use_vat?: boolean;
  vat_pct?: number;
  meter_fee_eur?: number;
  free_kwh?: number;
  discount_pct?: number;
  participation_fee_eur?: number;
  zaehlpunkts_gebuehr_eur?: number;
  servicegebuehr_bezug_ct_kwh?: number;
  servicegebuehr_einspeisung_ct_kwh?: number;
  billing_period?: string;
}

export interface UpdateEEGRequest {
  name?: string;
  display_name?: string;
  netzbetreiber?: string;
  energy_price: number;
  producer_price: number;
  use_vat: boolean;
  vat_pct: number;
  meter_fee_eur: number;
  free_kwh: number;
  discount_pct: number;
  participation_fee_eur: number;
  zaehlpunkts_gebuehr_eur: number;
  servicegebuehr_bezug_ct_kwh: number;
  servicegebuehr_einspeisung_ct_kwh: number;
  min_invoice_amount_eur?: number; // Mindestbetrag je Rechnung, 0 = off
  referral_bonus_eur?: number;
  billing_period: string;
  invoice_number_prefix?: string;
  invoice_number_digits?: number;
  invoice_number_start?: number;
  kundenkonto_start?: number;
  invoice_pre_text?: string;
  invoice_post_text?: string;
  invoice_footer_text?: string;
  invoice_footer_mode?: string;
  invoice_payment_notice_mode?: string;
  invoice_payment_notice_text?: string;
  invoice_email_subject?: string;
  invoice_email_body?: string;
  fee_billing_mode?: string;
  generate_credit_notes?: boolean;
  credit_note_number_prefix?: string;
  credit_note_number_digits?: number;
  iban?: string;
  bic?: string;
  sepa_creditor_id?: string;
  sepa_pre_notification_days?: number;
  gemeinschaft_id?: string;
  eda_marktpartner_id?: string;
  eda_netzbetreiber_id?: string;
  eda_transition_date?: string;
  eda_dis_model?: string;
  gruendungsdatum?: string;
  accounting_revenue_account?: number;
  accounting_expense_account?: number;
  accounting_debitor_prefix?: number;
  datev_consultant_nr?: string;
  datev_client_nr?: string;
  strasse?: string;
  plz?: string;
  ort?: string;
  uid_nummer?: string;
  onboarding_contract_text?: string;
  referral_options?: string[];
  // Per-EEG EDA credentials (send only when changing; empty = keep existing)
  eda_imap_host?: string;
  eda_imap_user?: string;
  eda_imap_password?: string;
  eda_smtp_host?: string;
  eda_smtp_user?: string;
  eda_smtp_password?: string;
  eda_smtp_from?: string;
  // Per-EEG invoice SMTP credentials
  smtp_host?: string;
  smtp_user?: string;
  smtp_password?: string;
  smtp_from?: string;
  // Auto-billing
  auto_billing_enabled?: boolean;
  auto_billing_day_of_month?: number;
  auto_billing_period?: string;
  // Gap alert
  gap_alert_enabled?: boolean;
  gap_alert_threshold_days?: number;
  // Onboarding reminders
  onboarding_reminder_enabled?: boolean;
  // Energy imbalance warning
  energy_imbalance_threshold_promille?: number;
  // Member portal
  portal_show_full_energy?: boolean;
  portal_show_community_stats?: boolean;
  // Invoice visual design
  invoice_design?: string;
  invoice_accent_color?: string;
  invoice_logo_left?: boolean;
  invoice_font_family?: string;
  invoice_font_size?: number;
  invoice_row_spacing?: number;
  invoice_energy_label_zeitraum_von?: string;
  invoice_energy_label_zeitraum_bis?: string;
  invoice_energy_label_gesamtverbrauch?: string;
  invoice_energy_label_netzbezug?: string;
  invoice_energy_label_community_verbrauch?: string;
  invoice_energy_label_gesamteinspeisung?: string;
  invoice_energy_label_abnahme_energiegemeinschaft?: string;
  invoice_energy_label_resteinspeisung?: string;
  invoice_show_zero_fee_fixgebuehr?: boolean;
  invoice_show_zero_fee_zaehlpunktsgebuehr?: boolean;
  invoice_show_zero_fee_servicegebuehr_bezug?: boolean;
  invoice_show_zero_fee_servicegebuehr_einspeisung?: boolean;
  invoice_show_monthly_breakdown?: boolean;
  invoice_logo_scale?: number;
  invoice_always_show_zaehlpunkt?: boolean;
  invoice_compact_ku_amount?: boolean;
  invoice_chart_type?: string;
  invoice_chart_title?: string;
  invoice_chart_color_community_bezug?: string;
  invoice_chart_color_netzbezug?: string;
  invoice_chart_color_community_einspeisung?: string;
  invoice_chart_color_resteinspeisung?: string;
  invoice_chart_label_community?: string;
  invoice_chart_label_community_bezug?: string;
  invoice_chart_label_community_einspeisung?: string;
  invoice_chart_label_netzbezug?: string;
  invoice_chart_label_resteinspeisung?: string;
  invoice_chart_label_bezug?: string;
  invoice_chart_label_einspeisung?: string;
  report_chart_color_ausgetauscht?: string;
  report_chart_color_restbedarf?: string;
  report_chart_color_einspeisung_eeg?: string;
  report_chart_color_resteinspeisung?: string;
  report_chart_color_billed_einspeisung?: string;
  report_chart_color_billed_bezug?: string;
  report_chart_color_einnahmen?: string;
  report_chart_color_gutschriften?: string;
  report_chart_color_member_einspeisung?: string;
  report_chart_color_member_bezug?: string;
  extra_meters_enabled?: boolean;
}

export interface MeterPoint {
  id: string;
  meter_id: string;
  direction: string;
  generation_type?: string; // PV | Windkraft | Wasserkraft
  name?: string;
  participation_factor?: number; // 0.0001–100; from confirmed EC_REQ_ONL EDA process
  factor_valid_from?: string;    // ISO date; valid_from of the EDA process that set the factor
  registriert_seit?: string; // ISO date, NB-confirmed activation date
  abgemeldet_am?: string;    // ISO date, NB-confirmed deregistration date
  anmeldung_status?: string; // latest EC_REQ_ONL process status
  abmeldung_status?: string; // latest CM_REV_SP process status
  gap_alert_sent_at?: string; // ISO datetime when gap alert was sent; set = no recent readings
  strasse?: string; // optional Standort-Adresse
  plz?: string;
  ort?: string;
  umspannwerk?: string; // optional, informational
  anlagenname?: string; // vom Mitglied vergebener Name des Zählpunkts
}

export interface MeterPointGap {
  id: string;
  zaehlpunkt: string;
  member_id: string;
  member_name: string;
  gap_alert_sent_at: string;
  last_reading_at?: string;
}

export interface Member {
  id: string;
  name: string;
  name1?: string;
  name2?: string;
  email?: string;
  member_number?: string;
  mitglieds_nr?: string;
  // Freely editable customer account number, independent of mitglieds_nr; "" = not assigned yet
  kundenkonto?: string;
  // "Mitglieder werben Mitglieder" code (only present when the feature is enabled for the EEG)
  referral_code?: string;
  titel?: string;   // akademischer Titel, informativ
  telefon?: string;
  iban?: string;
  kontoinhaber?: string; // "" = Mitglied selbst ist Kontoinhaber
  bankname?: string;
  // SEPA-Mandat: Unterschriftsdatum (ISO) und Herkunft ("" = online, "manuell" = von der Verwaltung erfasst)
  sepa_mandate_signed_at?: string | null;
  sepa_mandate_quelle?: string;
  strasse?: string;
  plz?: string;
  ort?: string;
  business_role?: string;
  uid_nummer?: string;
  // null = inherit from EEG, true/false = explicit override
  use_vat?: boolean | null;
  vat_pct?: number | null;
  // ACTIVE | REGISTERED | NEW | INACTIVE
  status?: string;
  // ISO date strings (YYYY-MM-DD)
  beitritts_datum?: string | null;
  austritts_datum?: string | null;
  meter_points: MeterPoint[];
  // Explicitly assigned EEG-wide tariff plan (absent = Standardtarif)
  tariff_schedule_id?: string | null;
  // Tariff plan that is valid right now (Individualtarif > assigned > Standardtarif)
  effective_tariff?: EffectiveTariff | null;
  // Number of Zusatzzähler (manually-read submeters, any status) the member has
  extra_meters_count?: number;
}

export interface EffectiveTariff {
  schedule_id?: string;
  name: string;
  // "none" = no plan applies, flat EEG prices
  source: "individual" | "assigned" | "default" | "none";
}

export async function searchMembers(
  token: string,
  eegId: string,
  q?: string,
  status?: string
): Promise<Member[]> {
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (status) params.set("status", status);
  const qs = params.toString() ? `?${params}` : "";
  return apiFetch<Member[]>(`/eegs/${eegId}/members${qs}`, token);
}

export interface ImportResult {
  members_imported?: number;
  meter_points_imported?: number;
  rows_imported?: number;
  message?: string;
  errors?: string[];
}

export interface BillingRunRequest {
  period_start: string; // YYYY-MM-DD
  period_end: string;   // YYYY-MM-DD
}

export interface BillingRun {
  id: string;
  eeg_id: string;
  period_start: string;
  period_end: string;
  status: string;
  invoice_count: number;
  total_amount: number;
  created_at?: string;
}

export interface Invoice {
  id: string;
  member_id: string;
  eeg_id: string;
  period_start: string;
  period_end: string;
  total_kwh: number;
  total_amount: number;
  net_amount?: number;
  vat_amount?: number;
  consumption_kwh?: number;
  generation_kwh?: number;
  generation_vat_pct?: number;
  generation_vat_amount?: number;
  consumption_net_amount?: number;
  consumption_vat_amount?: number;
  pdf_path?: string;
  storno_pdf_path?: string;
  sent_at?: string;
  status: string;
  document_type?: string; // "invoice" | "credit_note"
  invoice_number?: number;
  billing_run_id?: string;
  created_at?: string;
  // SEPA return (Rücklastschrift) tracking
  sepa_return_at?: string;
  sepa_return_reason?: string;
  sepa_return_note?: string;
}

/** Returns the actual cash transfer amount for an invoice.
 *  For Reverse Charge generation (§ 19 Abs. 1 UStG) the EEG remits the generation
 *  VAT to the Finanzamt — only the net flows to/from the member.
 *  Formula: total_amount + generation_vat_amount (= consumptionGross − generationNet).
 *  For Landwirt (13 %) and all non-RC cases: total_amount is unchanged. */
export function invoiceZahlBetrag(inv: Invoice): number {
  if ((inv.generation_vat_pct ?? 0) >= 20 && (inv.generation_vat_amount ?? 0) > 0) {
    return (inv.total_amount ?? 0) + (inv.generation_vat_amount ?? 0);
  }
  return inv.total_amount ?? 0;
}

export interface ApiError {
  message: string;
  status: number;
}

function getApiBaseUrl(): string {
  // Server-side: use internal URL if available
  if (typeof window === "undefined") {
    return process.env.API_INTERNAL_URL || process.env.API_URL_INTERNAL || process.env.NEXT_PUBLIC_API_URL || "http://localhost:8101";
  }
  // Client-side: use public URL
  return process.env.NEXT_PUBLIC_API_URL || "http://localhost:8101";
}

async function apiFetch<T>(
  path: string,
  token: string,
  options: RequestInit = {}
): Promise<T> {
  const baseUrl = getApiBaseUrl();
  const url = `${baseUrl}/api/v1${path}`;

  const headers: Record<string, string> = {
    Authorization: `Bearer ${token}`,
    ...(options.headers as Record<string, string>),
  };

  // Only set Content-Type to JSON if not sending FormData
  if (!(options.body instanceof FormData)) {
    headers["Content-Type"] = "application/json";
  }

  const res = await fetch(url, {
    ...options,
    headers,
  });

  if (!res.ok) {
    // Client-side 401: redirect to sign-in (session/token expired)
    if (res.status === 401 && typeof window !== "undefined") {
      window.location.href = "/auth/signin";
    }
    let message = `HTTP ${res.status}`;
    try {
      const body = await res.json();
      message = body.message || body.error || message;
    } catch {
      // ignore parse error
    }
    const err: ApiError = { message, status: res.status };
    throw err;
  }

  // 204 No Content
  if (res.status === 204) {
    return {} as T;
  }

  return res.json() as Promise<T>;
}

// EEG endpoints

export async function listEEGs(token: string): Promise<EEG[]> {
  return apiFetch<EEG[]>("/eegs", token);
}

export async function createEEG(
  token: string,
  data: CreateEEGRequest
): Promise<EEG> {
  return apiFetch<EEG>("/eegs", token, {
    method: "POST",
    body: JSON.stringify(data),
  });
}

// Grußformel der Portal-Mails (eegs.mail_signature); "" = default_signature.
export interface MailSettings {
  signature: string;
  default_signature: string;
}

export async function getMailSettings(token: string, eegId: string): Promise<MailSettings> {
  return apiFetch<MailSettings>(`/eegs/${eegId}/mail-settings`, token);
}

export async function updateMailSettings(token: string, eegId: string, signature: string): Promise<MailSettings> {
  return apiFetch<MailSettings>(`/eegs/${eegId}/mail-settings`, token, {
    method: "PUT",
    body: JSON.stringify({ signature }),
  });
}

// Authentifizierung des Rechnungs-SMTP: Passwort oder Microsoft-365-OAuth (Client-Credentials).
// Das Client-Secret wird nie zurückgegeben, nur ob eines gespeichert ist.
export interface SmtpAuthSettings {
  auth_mode: "password" | "microsoft_oauth";
  tenant_id: string;
  client_id: string;
  has_client_secret: boolean;
  client_secret_expires_at: string | null; // YYYY-MM-DD
  mailbox: string;
}

export async function getSmtpAuth(token: string, eegId: string): Promise<SmtpAuthSettings> {
  return apiFetch<SmtpAuthSettings>(`/eegs/${eegId}/smtp-auth`, token);
}

export async function updateSmtpAuth(
  token: string,
  eegId: string,
  data: {
    auth_mode: string;
    tenant_id?: string;
    client_id?: string;
    client_secret?: string; // leer = gespeichertes beibehalten
    client_secret_expires_at?: string; // "" = löschen, weggelassen = unverändert
  },
): Promise<{ auth_mode: string }> {
  return apiFetch<{ auth_mode: string }>(`/eegs/${eegId}/smtp-auth`, token, {
    method: "PUT",
    body: JSON.stringify(data),
  });
}

export async function testSmtpAuth(token: string, eegId: string): Promise<{ ok: boolean; error?: string }> {
  return apiFetch<{ ok: boolean; error?: string }>(`/eegs/${eegId}/smtp-auth/test`, token, { method: "POST" });
}

// ECType/ShareType gegenüber dem Netzbetreiber (eegs.eda_share_type); "" = automatisch.
export interface EdaShareTypeSettings {
  share_type: string;
  effective: string;
  selectable: string[];
}

export async function getEdaShareType(token: string, eegId: string): Promise<EdaShareTypeSettings> {
  return apiFetch<EdaShareTypeSettings>(`/eegs/${eegId}/eda-share-type`, token);
}

export async function updateEdaShareType(token: string, eegId: string, shareType: string): Promise<EdaShareTypeSettings> {
  return apiFetch<EdaShareTypeSettings>(`/eegs/${eegId}/eda-share-type`, token, {
    method: "PUT",
    body: JSON.stringify({ share_type: shareType }),
  });
}

// Übertragungsweg der EDA-Nachrichten je EEG (eegs.eda_transport): MAIL = edanet-Gateway,
// PONTON = PONTON X/P Messenger.
export interface EdaTransportSettings {
  transport: "MAIL" | "PONTON";
  selectable: string[];
}

export async function getEdaTransport(token: string, eegId: string): Promise<EdaTransportSettings> {
  return apiFetch<EdaTransportSettings>(`/eegs/${eegId}/eda-transport`, token);
}

export async function updateEdaTransport(token: string, eegId: string, transport: string): Promise<EdaTransportSettings> {
  return apiFetch<EdaTransportSettings>(`/eegs/${eegId}/eda-transport`, token, {
    method: "PUT",
    body: JSON.stringify({ transport }),
  });
}

// Now-Cast-Stammdaten: Wetterstandort der EEG (Gemeindeebene, zwei Nachkommastellen)
// und Anlagendaten je Erzeugungszählpunkt (kWp, Speicher). null = nicht gesetzt.
export interface KapazitaetTag {
  tag: string;
  pv_kwp: number;
  pv_zaehlpunkte: number;
  ohne_kwp: number;
  speicher: number;
  speicher_kwh: number;
}

export interface NowcastStammdaten {
  wetter_lat: number | null;
  wetter_lon: number | null;
  heute: KapazitaetTag;
}

export async function getNowcastStammdaten(token: string, eegId: string): Promise<NowcastStammdaten> {
  return apiFetch<NowcastStammdaten>(`/eegs/${eegId}/nowcast/stammdaten`, token);
}

export async function updateNowcastStandort(
  token: string,
  eegId: string,
  lat: number | null,
  lon: number | null,
): Promise<NowcastStammdaten> {
  return apiFetch<NowcastStammdaten>(`/eegs/${eegId}/nowcast/standort`, token, {
    method: "PUT",
    body: JSON.stringify({ wetter_lat: lat, wetter_lon: lon }),
  });
}

export interface MeterPointAnlage {
  pv_kwp: number | null;
  speicher_kwh: number | null;
}

export async function getMeterPointAnlage(token: string, eegId: string, meterPointId: string): Promise<MeterPointAnlage> {
  return apiFetch<MeterPointAnlage>(`/eegs/${eegId}/meter-points/${meterPointId}/anlage`, token);
}

export async function updateMeterPointAnlage(
  token: string,
  eegId: string,
  meterPointId: string,
  anlage: MeterPointAnlage,
): Promise<MeterPointAnlage> {
  return apiFetch<MeterPointAnlage>(`/eegs/${eegId}/meter-points/${meterPointId}/anlage`, token, {
    method: "PUT",
    body: JSON.stringify(anlage),
  });
}

// Now-Cast-Freigabe: Mindestgröße der EEG (letzte 30 Tage) und angenommene Texte
// (Freigabe der Gemeinschaftsdaten, AV-Vertrag). Annehmen und Widerrufen nur für Admins.
export interface NowcastRichtung {
  mitglieder: number;
  summe_kwh: number;
  max_anteil: number;
  erfuellt: boolean;
}

export interface NowcastMindestgroesse {
  von: string;
  bis: string;
  bezug: NowcastRichtung;
  einspeisung: NowcastRichtung;
  mindest_mitglieder: number;
  max_anteil_grenze: number;
  erfuellt: boolean;
}

export interface NowcastText {
  art: "freigabe" | "avv";
  fassung: string;
  inhalt: string;
  pruefsumme: string;
}

export interface NowcastAnnahme {
  id: string;
  art: "freigabe" | "avv";
  fassung: string;
  pruefsumme: string;
  eeg_bezeichnung: string;
  angenommen_name: string;
  angenommen_funktion: string;
  angenommen_am: string;
  ende_am?: string;
  ende_grund?: "widerruf" | "neue_fassung";
  ende_name?: string;
}

export interface NowcastTextStatus {
  text: NowcastText;
  laufend: NowcastAnnahme | null;
  aktuell: boolean;
}

export interface NowcastFreigabeStatus {
  mindestgroesse: NowcastMindestgroesse;
  standort_gesetzt: boolean;
  freigabe: NowcastTextStatus;
  avv: NowcastTextStatus;
  avv_erforderlich: boolean;
  uebermittlung_erlaubt: boolean;
  historie: NowcastAnnahme[];
}

export interface NowcastAnnahmeRequest {
  art: "freigabe" | "avv";
  fassung: string;
  pruefsumme: string;
  name: string;
  funktion: string;
  vertretung_bestaetigt: boolean;
  verantwortung_bestaetigt: boolean;
}

export async function getNowcastFreigabe(token: string, eegId: string): Promise<NowcastFreigabeStatus> {
  return apiFetch<NowcastFreigabeStatus>(`/eegs/${eegId}/nowcast/freigabe`, token);
}

export async function annehmenNowcastText(
  token: string,
  eegId: string,
  annahme: NowcastAnnahmeRequest,
): Promise<NowcastFreigabeStatus> {
  return apiFetch<NowcastFreigabeStatus>(`/eegs/${eegId}/nowcast/freigabe`, token, {
    method: "POST",
    body: JSON.stringify(annahme),
  });
}

export async function widerrufenNowcastFreigabe(token: string, eegId: string): Promise<NowcastFreigabeStatus> {
  return apiFetch<NowcastFreigabeStatus>(`/eegs/${eegId}/nowcast/freigabe`, token, { method: "DELETE" });
}

export async function getEEG(token: string, eegId: string): Promise<EEG> {
  return apiFetch<EEG>(`/eegs/${eegId}`, token);
}

export async function updateEEG(token: string, eegId: string, data: UpdateEEGRequest): Promise<EEG> {
  return apiFetch<EEG>(`/eegs/${eegId}`, token, {
    method: "PUT",
    body: JSON.stringify(data),
  });
}

export interface EEGStats {
  member_count: number;
  meter_point_count: number;
  invoice_count: number;
  billing_run_count: number;
  total_kwh: number;
  total_revenue: number;
  last_billing_run?: string;
}

export async function getStats(token: string, eegId: string): Promise<EEGStats> {
  return apiFetch<EEGStats>(`/eegs/${eegId}/stats`, token);
}

export async function listGapAlerts(token: string, eegId: string): Promise<MeterPointGap[]> {
  return apiFetch<MeterPointGap[]>(`/eegs/${eegId}/gap-alerts`, token);
}

export interface EEGMeterParticipation {
  id: string;
  eeg_id: string;
  meter_point_id: string;
  participation_factor: number; // 0.0001–100
  share_type: string;           // GC | RC_R | RC_L | CC
  valid_from: string;           // YYYY-MM-DD
  valid_until?: string;         // YYYY-MM-DD | undefined (open-ended)
  notes: string;
  created_at: string;
}

export async function listParticipations(token: string, eegId: string): Promise<EEGMeterParticipation[]> {
  return apiFetch<EEGMeterParticipation[]>(`/eegs/${eegId}/participations`, token);
}

// Member endpoints

export async function listMembers(
  token: string,
  eegId: string,
  stichtag?: string
): Promise<Member[]> {
  const qs = stichtag ? `?stichtag=${encodeURIComponent(stichtag)}` : "";
  return apiFetch<Member[]>(`/eegs/${eegId}/members${qs}`, token);
}

// Import endpoints

export async function importStammdaten(
  token: string,
  eegId: string,
  file: File
): Promise<ImportResult> {
  const formData = new FormData();
  formData.append("file", file);
  return apiFetch<ImportResult>(`/eegs/${eegId}/import/stammdaten`, token, {
    method: "POST",
    body: formData,
  });
}

export async function importEnergiedaten(
  token: string,
  eegId: string,
  file: File
): Promise<ImportResult> {
  const formData = new FormData();
  formData.append("file", file);
  return apiFetch<ImportResult>(`/eegs/${eegId}/import/energiedaten`, token, {
    method: "POST",
    body: formData,
  });
}

// Billing endpoints

export async function runBilling(
  token: string,
  eegId: string,
  request: BillingRunRequest
): Promise<{ billing_run: BillingRun; invoices_created: number }> {
  return apiFetch(`/eegs/${eegId}/billing/run`, token, {
    method: "POST",
    body: JSON.stringify(request),
  });
}

export async function listBillingRuns(
  token: string,
  eegId: string
): Promise<BillingRun[]> {
  return apiFetch<BillingRun[]>(`/eegs/${eegId}/billing/runs`, token);
}

export async function listInvoicesByBillingRun(
  token: string,
  eegId: string,
  runId: string
): Promise<Invoice[]> {
  return apiFetch<Invoice[]>(`/eegs/${eegId}/billing/runs/${runId}/invoices`, token);
}

export async function listInvoices(
  token: string,
  eegId: string
): Promise<Invoice[]> {
  return apiFetch<Invoice[]>(`/eegs/${eegId}/invoices`, token);
}

export async function listSepaReturns(
  token: string,
  eegId: string
): Promise<Invoice[]> {
  return apiFetch<Invoice[]>(`/eegs/${eegId}/invoices?sepa_returned=true`, token);
}

export async function countSepaReturns(
  token: string,
  eegId: string
): Promise<number> {
  const invoices = await listSepaReturns(token, eegId);
  return invoices.length;
}

export async function setSepaReturn(
  token: string,
  eegId: string,
  invoiceId: string,
  data: { return_at?: string; reason?: string; note?: string }
): Promise<Invoice> {
  return apiFetch<Invoice>(`/eegs/${eegId}/invoices/${invoiceId}/sepa-return`, token, {
    method: "PATCH",
    body: JSON.stringify(data),
  });
}

export interface Camt054ImportResult {
  matched: number;
  not_found: number;
  already_returned: number;
}

export async function importCamt054(
  token: string,
  eegId: string,
  file: File
): Promise<Camt054ImportResult> {
  const formData = new FormData();
  formData.append("file", file);
  return apiFetch<Camt054ImportResult>(`/eegs/${eegId}/sepa/camt054`, token, {
    method: "POST",
    body: formData,
  });
}

// Member CRUD

export interface CreateMemberRequest {
  mitglieds_nr?: string;
  // Freely editable customer account number, independent of mitglieds_nr; "" = not assigned yet
  kundenkonto?: string;
  name1: string;
  name2?: string;
  email?: string;
  iban?: string;
  strasse?: string;
  plz?: string;
  ort?: string;
  // optional, informational; on update undefined = unchanged, "" = clear
  titel?: string;
  telefon?: string;
  kontoinhaber?: string; // "" = Mitglied selbst ist Kontoinhaber
  bankname?: string;
  // YYYY-MM-DD; nur übernommen, wenn abweichend vom gespeicherten Datum; "" = Datum entfernen
  sepa_mandat_datum?: string;
  // "privat" | "kleinunternehmer" | "landwirt_pauschaliert" | "landwirt" |
  // "unternehmen" | "gemeinde_bga" | "gemeinde_hoheitlich"
  business_role?: string;
  // UID-Nummer (VAT ID): determines Reverse Charge on credit notes
  uid_nummer?: string;
  // reserved for future manual override on credit notes (NOT applied to consumer invoices)
  use_vat?: boolean | null;
  vat_pct?: number | null;
  // "ACTIVE" | "REGISTERED" | "INACTIVE"
  status?: string;
  // ISO date strings YYYY-MM-DD (optional)
  beitritts_datum?: string;
  austritts_datum?: string;
  // Assigned EEG-wide tariff plan; null/omitted = Standardtarif
  tariff_schedule_id?: string | null;
}

export async function createMember(
  token: string,
  eegId: string,
  data: CreateMemberRequest
): Promise<Member> {
  return apiFetch<Member>(`/eegs/${eegId}/members`, token, {
    method: "POST",
    body: JSON.stringify(data),
  });
}

export async function getMember(
  token: string,
  eegId: string,
  memberId: string
): Promise<Member> {
  return apiFetch<Member>(`/eegs/${eegId}/members/${memberId}`, token);
}

export async function updateMember(
  token: string,
  eegId: string,
  memberId: string,
  data: CreateMemberRequest
): Promise<Member> {
  return apiFetch<Member>(`/eegs/${eegId}/members/${memberId}`, token, {
    method: "PUT",
    body: JSON.stringify(data),
  });
}

export async function deleteMember(
  token: string,
  eegId: string,
  memberId: string
): Promise<void> {
  await apiFetch<void>(`/eegs/${eegId}/members/${memberId}`, token, {
    method: "DELETE",
  });
}

// Kundenkonto (per-member customer account number)

export async function getNextKundenkonto(
  token: string,
  eegId: string
): Promise<{ kundenkonto: string }> {
  return apiFetch(`/eegs/${eegId}/members/next-kundenkonto`, token);
}

export async function bulkAssignKundenkonto(
  token: string,
  eegId: string,
  memberIds?: string[]
): Promise<{ assigned: Member[]; assigned_count: number }> {
  return apiFetch(`/eegs/${eegId}/members/bulk-kundenkonto`, token, {
    method: "POST",
    body: JSON.stringify(memberIds?.length ? { member_ids: memberIds } : {}),
  });
}

// Meter Points

export interface MeterPointFull {
  id: string;
  member_id: string;
  eeg_id: string;
  zaehlpunkt: string;
  energierichtung: string;
  verteilungsmodell: string;
  zugeteilte_menge_pct: number;
  status: string;
  registriert_seit?: string;
  abgemeldet_am?: string;
  consent_id?: string;
  generation_type?: string; // PV | Windkraft | Wasserkraft
  notes?: string;
  strasse?: string;
  plz?: string;
  ort?: string;
  umspannwerk?: string;
  anlagenname?: string;
}

export interface MeterPointRegistrationPeriod {
  id: string;
  eeg_id: string;
  zaehlpunkt: string;
  meter_point_id?: string;
  registriert_seit: string;
  abgemeldet_am?: string;
  consent_id: string;
  source: string; // eda | manual | backfill
  reason: string;
  created_at: string;
}

export interface EDAProcessEvent {
  id: string;
  eeg_id: string;
  meter_point_id?: string;
  process_type: string; // EC_REQ_ONL | CM_REV_SP
  status: string; // pending | sent | first_confirmed | confirmed | completed | rejected | error
  zaehlpunkt: string;
  valid_from?: string;
  participation_factor?: number;
  initiated_at: string;
  completed_at?: string;
  error_msg: string;
}

export interface MeterPointHistory {
  periods: MeterPointRegistrationPeriod[];
  processes: EDAProcessEvent[];
}

// no_data = keine Messwerte jeglicher Qualität; l3_only = nur fehlerhafte
// (L3, von der Abrechnung ausgeschlossene) Messwerte; partial = einzelne
// L1/L2-Werte vorhanden, aber unvollständig.
export type FehlendeDatenCategory = "no_data" | "l3_only" | "partial";

export interface FehlendeDatenRange {
  from: string; // YYYY-MM-DD
  to: string; // YYYY-MM-DD
  category: FehlendeDatenCategory;
}

export interface FehlendeDatenPreviewItem {
  zaehlpunkt: string;
  member_name: string;
  period_id: string;
  registriert_seit: string;
  abgemeldet_am?: string;
  missing_ranges: FehlendeDatenRange[];
  in_flight: boolean;
}

export interface FehlendeDatenPreviewResponse {
  items: FehlendeDatenPreviewItem[];
  total_ranges: number;
}

// Teilnahmefaktor-/Zählpunktdaten-Abgleich (EC_PODLIST / Zählpunktliste) ───────
// field: "participation_factor" | "energy_direction" | "consent_id" | "generation_type"
//        | "registriert_seit" | "abgemeldet_am"
export interface PodlistFieldDiff {
  field: string;
  label: string;
  our_value: string;
  nb_value: string;
  applicable: boolean; // true = übernehmbar per POST .../apply; false = nur zur Anzeige
}

export interface PodlistReconcileRow {
  meter_point_id: string;
  zaehlpunkt: string;
  member_name: string;
  diffs: PodlistFieldDiff[];
  effective_from: string; // YYYY-MM-DD
  source_message_id: string;
}

export interface PodlistUnknownZaehlpunkt {
  zaehlpunkt: string;
  reported_factor: number;
  source_message_id: string;
}

export interface PodlistNoNBData {
  meter_point_id: string;
  zaehlpunkt: string;
  member_name: string;
}

export interface PodlistNBFreshness {
  netzbetreiber_id: string;
  netzbetreiber_name: string;
  last_received_at: string | null;
}

export interface PodlistReconcileResponse {
  mismatches: PodlistReconcileRow[];
  unknown_zaehlpunkte: PodlistUnknownZaehlpunkt[];
  no_nb_data: PodlistNoNBData[];
  has_any_data: boolean;
  podlist_freshness: PodlistNBFreshness[];
}

export interface PodlistApplyResultItem {
  meter_point_id: string;
  success: boolean;
  error?: string;
}

export interface CreateMeterPointRequest {
  zaehlpunkt: string;
  energierichtung: string; // "CONSUMPTION" | "GENERATION"
  verteilungsmodell?: string; // "DYNAMIC" | "STATIC"
  zugeteilte_menge_pct?: number;
  status?: string;
  registriert_seit?: string; // YYYY-MM-DD
  abgemeldet_am?: string;   // YYYY-MM-DD or "clear" to unset
  generation_type?: string;
  notes?: string;
  strasse?: string; // optional Standort-Adresse; on update undefined = unchanged, "" = clear
  plz?: string;
  ort?: string;
  umspannwerk?: string; // optional; on update undefined = unchanged, "" = clear
  anlagenname?: string; // optional; on update undefined = unchanged, "" = clear
}

export async function createMeterPoint(
  token: string,
  eegId: string,
  memberId: string,
  data: CreateMeterPointRequest
): Promise<MeterPointFull> {
  return apiFetch<MeterPointFull>(
    `/eegs/${eegId}/members/${memberId}/meter-points`,
    token,
    {
      method: "POST",
      body: JSON.stringify(data),
    }
  );
}

export async function updateMeterPoint(
  token: string,
  eegId: string,
  meterPointId: string,
  data: CreateMeterPointRequest
): Promise<MeterPointFull> {
  return apiFetch<MeterPointFull>(
    `/eegs/${eegId}/meter-points/${meterPointId}`,
    token,
    {
      method: "PUT",
      body: JSON.stringify(data),
    }
  );
}

export async function getMeterPoint(
  token: string,
  eegId: string,
  meterPointId: string
): Promise<MeterPointFull> {
  return apiFetch<MeterPointFull>(
    `/eegs/${eegId}/meter-points/${meterPointId}`,
    token
  );
}

export async function getMeterPointHistory(
  token: string,
  eegId: string,
  meterPointId: string
): Promise<MeterPointHistory> {
  return apiFetch<MeterPointHistory>(
    `/eegs/${eegId}/meter-points/${meterPointId}/history`,
    token
  );
}

export interface SepaMandateHistoryEntry {
  id: string;
  member_id: string;
  eeg_id: string;
  iban: string;
  signed_at?: string;
  signed_ip: string;
  signed_text: string;
  archived_at: string;
  reason: string;
}

export async function getMemberSepaMandateHistory(
  token: string,
  eegId: string,
  memberId: string
): Promise<SepaMandateHistoryEntry[]> {
  return apiFetch<SepaMandateHistoryEntry[]>(
    `/eegs/${eegId}/members/${memberId}/sepa-mandat/history`,
    token
  );
}

export async function deleteMeterPoint(
  token: string,
  eegId: string,
  meterPointId: string
): Promise<void> {
  await apiFetch<void>(`/eegs/${eegId}/meter-points/${meterPointId}`, token, {
    method: "DELETE",
  });
}

// Invoice status

export async function updateInvoiceStatus(
  token: string,
  eegId: string,
  invoiceId: string,
  status: string
): Promise<void> {
  await apiFetch<void>(`/eegs/${eegId}/invoices/${invoiceId}/status`, token, {
    method: "PATCH",
    body: JSON.stringify({ status }),
  });
}

export interface SendAllResult {
  sent: number;
  queued?: number;
  skipped: number;
  failed: number;
  errors?: string[];
}

export async function sendAllInvoices(
  token: string,
  eegId: string
): Promise<SendAllResult> {
  return apiFetch<SendAllResult>(`/eegs/${eegId}/invoices/send-all`, token, {
    method: "POST",
  });
}

export async function sendAllInvoicesByRun(
  token: string,
  eegId: string,
  runId: string,
  note?: string
): Promise<SendAllResult> {
  return apiFetch<SendAllResult>(
    `/eegs/${eegId}/billing/runs/${runId}/send-all`,
    token,
    { method: "POST", body: JSON.stringify({ note: note ?? "" }) }
  );
}

export async function finalizeBillingRun(
  token: string,
  eegId: string,
  runId: string
): Promise<BillingRun> {
  return apiFetch<BillingRun>(
    `/eegs/${eegId}/billing/runs/${runId}/finalize`,
    token,
    { method: "POST" }
  );
}

export async function deleteBillingRun(
  token: string,
  eegId: string,
  runId: string
): Promise<void> {
  await apiFetch<void>(
    `/eegs/${eegId}/billing/runs/${runId}`,
    token,
    { method: "DELETE" }
  );
}

export async function cancelBillingRun(
  token: string,
  eegId: string,
  runId: string
): Promise<BillingRun> {
  return apiFetch<BillingRun>(
    `/eegs/${eegId}/billing/runs/${runId}/cancel`,
    token,
    { method: "POST" }
  );
}

export async function resendInvoice(
  token: string,
  eegId: string,
  invoiceId: string
): Promise<void> {
  await apiFetch<void>(`/eegs/${eegId}/invoices/${invoiceId}/resend`, token, {
    method: "POST",
  });
}

// OeMAG market prices

export interface OemagMonthPrice {
  month: number;      // 1–12
  pv_price: number;   // ct/kWh
  wind_price: number; // ct/kWh
}

export interface OemagYearPrices {
  year: number;
  prices: OemagMonthPrice[];
  static: boolean;
}

export interface OemagMarktpreisResult {
  years: OemagYearPrices[];
  scraped_at: string;
}

export interface OemagNewMonth {
  year: number;
  price: OemagMonthPrice;
}

export interface OemagRefreshResult {
  all: OemagYearPrices[];
  new_months: OemagNewMonth[];
  scraped_at: string;
}

export async function getOemagMarktpreis(token: string): Promise<OemagMarktpreisResult> {
  return apiFetch<OemagMarktpreisResult>("/oemag/marktpreis", token);
}

export async function refreshOemagMarktpreis(token: string): Promise<OemagRefreshResult> {
  return apiFetch<OemagRefreshResult>("/oemag/refresh", token, { method: "POST" });
}

export async function syncOemagPrice(
  token: string,
  eegId: string,
  priceType: "pv" | "wind",
  target: "producer_price" | "energy_price"
): Promise<{ month: number; price: number; target: string; price_type: string }> {
  return apiFetch(`/eegs/${eegId}/oemag/sync`, token, {
    method: "POST",
    body: JSON.stringify({ price_type: priceType, target }),
  });
}

// Stats

export interface EEGStats {
  member_count: number;
  invoice_count: number;
  total_kwh: number;
  last_billing_run?: string;
}

export async function getEEGStats(
  token: string,
  eegId: string
): Promise<EEGStats> {
  return apiFetch<EEGStats>(`/eegs/${eegId}/stats`, token);
}

// EDA Messages

export interface EDAMessage {
  id: string;
  message_id: string;
  direction: string;
  process: string;
  message_type: string;
  subject: string;
  body?: string;
  from_address?: string;
  to_address?: string;
  status: string;
  error_msg?: string;
  processed_at?: string;
  created_at: string;
  eda_process_id?: string;
}

export interface EDAMessageListResponse {
  messages: EDAMessage[];
  total_count: number;
  limit: number;
  offset: number;
}

export async function listEDAMessages(
  token: string,
  eegId: string,
  options?: { limit?: number; offset?: number; direction?: string; process?: string; zaehlpunkt?: string }
): Promise<EDAMessageListResponse> {
  const params = new URLSearchParams();
  if (options?.limit) params.set("limit", String(options.limit));
  if (options?.offset) params.set("offset", String(options.offset));
  if (options?.direction) params.set("direction", options.direction);
  if (options?.process) params.set("process", options.process);
  if (options?.zaehlpunkt) params.set("zaehlpunkt", options.zaehlpunkt);
  const qs = params.toString() ? `?${params.toString()}` : "";
  return apiFetch<EDAMessageListResponse>(`/eegs/${eegId}/eda/messages${qs}`, token);
}

export async function listEDAProcesses(
  token: string,
  eegId: string
): Promise<EDAProcess[]> {
  return apiFetch<EDAProcess[]>(`/eegs/${eegId}/eda/processes`, token);
}

export interface ActiveNetzbetreiber {
  id: string;
  name: string;
  unresolved: boolean;
}

export async function listActiveNetzbetreiber(
  token: string,
  eegId: string
): Promise<ActiveNetzbetreiber[]> {
  return apiFetch<ActiveNetzbetreiber[]>(`/eegs/${eegId}/eda/netzbetreiber`, token);
}

// EDA Errors (dead-letter log)
export interface EDAError {
  id: string;
  eeg_id?: string;
  direction: string;
  message_type: string;
  subject: string;
  raw_content: string;
  error_msg: string;
  created_at: string;
}

export async function listEDAErrors(
  token: string,
  eegId: string
): Promise<EDAError[]> {
  return apiFetch<EDAError[]>(`/eegs/${eegId}/eda/errors`, token);
}

// EDA Worker status
export interface EDAWorkerStatus {
  transport_mode: string;
  last_poll_at?: string;
  last_error: string;
  updated_at: string;
}

export async function getEDAWorkerStatus(token: string): Promise<EDAWorkerStatus> {
  return apiFetch<EDAWorkerStatus>("/eda/worker-status", token);
}

// Reports

export interface MonthlyEnergyRow {
  month: string;
  consumption_kwh: number;
  generation_kwh: number;
  revenue: number;
  payouts: number;
}

export interface MemberStat {
  member_id: string;
  consumption_kwh: number;       // EEG share consumed (wh_self)
  generation_kwh: number;        // EEG share fed in (wh_community)
  consumption_total_kwh: number; // total consumption (wh_total); 0 in billed mode
  generation_total_kwh: number;  // total generation (wh_total); 0 in billed mode
  total_amount: number;
  invoice_count: number;
  l3_reading_count: number;      // L3 (faulty) readings in period; 0 in billed mode
}

export async function getMonthlyEnergy(
  token: string,
  eegId: string,
  year: number
): Promise<MonthlyEnergyRow[]> {
  return apiFetch<MonthlyEnergyRow[]>(`/eegs/${eegId}/reports/energy?year=${year}`, token);
}

export async function getMemberStats(
  token: string,
  eegId: string,
  from?: string,
  to?: string
): Promise<MemberStat[]> {
  const params = new URLSearchParams();
  if (from) params.set("from", from);
  if (to) params.set("to", to);
  const qs = params.toString() ? `?${params}` : "";
  return apiFetch<MemberStat[]>(`/eegs/${eegId}/reports/members${qs}`, token);
}

export interface EnergySummaryRow {
  period: string;
  wh_self: number;               // EEG share consumed (kWh)
  wh_community: number;          // EEG share fed in by generators (kWh)
  wh_total_consumption: number;  // total consumption (kWh)
  wh_total_generation: number;   // total generation (kWh)
  wh_restbedarf: number;         // grid demand = wh_total_consumption - wh_self (kWh)
  wh_resteinspeisung: number;    // grid export  = wh_total_generation - wh_community (kWh)
}

// Admin: User management

export interface AdminUser {
  id: string;
  organization_id: string;
  email: string;
  name: string;
  role: string;
  created_at: string;
}

export async function listUsers(token: string): Promise<AdminUser[]> {
  return apiFetch<AdminUser[]>("/admin/users", token);
}

export async function getUser(token: string, userId: string): Promise<AdminUser> {
  return apiFetch<AdminUser>(`/admin/users/${userId}`, token);
}

export async function createUser(
  token: string,
  data: { name: string; email: string; password: string; role: string }
): Promise<AdminUser> {
  return apiFetch<AdminUser>("/admin/users", token, {
    method: "POST",
    body: JSON.stringify(data),
  });
}

export async function updateUser(
  token: string,
  userId: string,
  data: { name: string; email: string; role: string; password?: string }
): Promise<AdminUser> {
  return apiFetch<AdminUser>(`/admin/users/${userId}`, token, {
    method: "PUT",
    body: JSON.stringify(data),
  });
}

export async function deleteUser(token: string, userId: string): Promise<void> {
  await apiFetch<void>(`/admin/users/${userId}`, token, { method: "DELETE" });
}

export async function getUserEEGs(token: string, userId: string): Promise<string[]> {
  return apiFetch<string[]>(`/admin/users/${userId}/eegs`, token);
}

export async function setUserEEGs(
  token: string,
  userId: string,
  eegIds: string[]
): Promise<void> {
  await apiFetch<void>(`/admin/users/${userId}/eegs`, token, {
    method: "PUT",
    body: JSON.stringify(eegIds),
  });
}

// ── Tariff schedules ──────────────────────────────────────────────────────────

export interface TariffEntry {
  id: string;
  schedule_id: string;
  valid_from: string;
  valid_until: string;
  energy_price: number;   // ct/kWh
  producer_price: number; // ct/kWh
  created_at: string;
}

export interface TariffSchedule {
  id: string;
  eeg_id: string;
  member_id?: string; // set for member-specific Individualtarife, absent for the EEG default
  name: string;
  granularity: "annual" | "monthly" | "daily" | "quarter_hour";
  is_active: boolean;
  // EEG-wide Standardtarif (exactly one per EEG, always active)
  is_default?: boolean;
  // Number of members explicitly assigned to this EEG-wide plan
  assigned_member_count?: number;
  entry_count?: number;
  entries?: TariffEntry[];
  created_at: string;
  // Fee overrides (Individualtarif or non-default EEG plan) — null/undefined means "use EEG default"
  free_kwh_override?: number | null;
  discount_pct_override?: number | null;
  meter_fee_eur_override?: number | null;
  participation_fee_eur_override?: number | null;
  zaehlpunkts_gebuehr_eur_override?: number | null;
  servicegebuehr_bezug_ct_kwh_override?: number | null;
  servicegebuehr_einspeisung_ct_kwh_override?: number | null;
}

export async function listTariffs(token: string, eegId: string): Promise<TariffSchedule[]> {
  return apiFetch<TariffSchedule[]>(`/eegs/${eegId}/tariffs`, token);
}

export async function listMemberTariffs(token: string, eegId: string, memberId: string): Promise<TariffSchedule[]> {
  return apiFetch<TariffSchedule[]>(`/eegs/${eegId}/members/${memberId}/tariffs`, token);
}

// Zusatzzähler — manually-read submeters (e.g. Wärmepumpe), not Netzbetreiber smart meters.
export interface ExtraMeter {
  id: string;
  eeg_id: string;
  member_id: string;
  label: string;
  status: "ACTIVE" | "INACTIVE";
  notes: string;
  created_at: string;
}

export interface ExtraMeterReading {
  id: string;
  extra_meter_id: string;
  reading_date: string;
  counter_value: number;
  notes: string;
  created_at: string;
}

export async function listExtraMeters(token: string, eegId: string, memberId: string): Promise<ExtraMeter[]> {
  return apiFetch<ExtraMeter[]>(`/eegs/${eegId}/members/${memberId}/extra-meters`, token);
}

export async function getTariff(token: string, eegId: string, scheduleId: string): Promise<TariffSchedule> {
  return apiFetch<TariffSchedule>(`/eegs/${eegId}/tariffs/${scheduleId}`, token);
}

export async function createTariff(token: string, eegId: string, data: { name: string; granularity: string }): Promise<TariffSchedule> {
  return apiFetch<TariffSchedule>(`/eegs/${eegId}/tariffs`, token, {
    method: "POST",
    body: JSON.stringify(data),
  });
}

export async function updateTariff(token: string, eegId: string, scheduleId: string, data: { name: string; granularity: string }): Promise<TariffSchedule> {
  return apiFetch<TariffSchedule>(`/eegs/${eegId}/tariffs/${scheduleId}`, token, {
    method: "PUT",
    body: JSON.stringify(data),
  });
}

export async function deleteTariff(token: string, eegId: string, scheduleId: string): Promise<void> {
  return apiFetch<void>(`/eegs/${eegId}/tariffs/${scheduleId}`, token, { method: "DELETE" });
}

export async function activateTariff(token: string, eegId: string, scheduleId: string): Promise<void> {
  return apiFetch<void>(`/eegs/${eegId}/tariffs/${scheduleId}/activate`, token, { method: "POST" });
}

export async function deactivateTariff(token: string, eegId: string, scheduleId: string): Promise<void> {
  return apiFetch<void>(`/eegs/${eegId}/tariffs/${scheduleId}/activate`, token, { method: "DELETE" });
}

// ── Onboarding ────────────────────────────────────────────────────────────────

export interface OnboardingMeterPoint {
  zaehlpunkt: string;
  direction: string;
  strasse?: string;
  plz?: string;
  ort?: string;
}

export interface OnboardingRequest {
  id: string;
  eeg_id: string;
  status: string;
  name1: string;
  name2: string;
  email: string;
  phone: string;
  strasse: string;
  plz: string;
  ort: string;
  iban: string;
  bic: string;
  member_type: string;
  meter_points: OnboardingMeterPoint[];
  contract_accepted_at?: string;
  admin_notes: string;
  converted_member_id?: string;
  created_at: string;
  updated_at: string;
  referred_by_name?: string;
  referred_by_code?: string;
}

export async function listOnboardingRequests(
  token: string,
  eegId: string
): Promise<OnboardingRequest[]> {
  return apiFetch<OnboardingRequest[]>(`/eegs/${eegId}/onboarding`, token);
}

export async function updateOnboardingStatus(
  token: string,
  eegId: string,
  requestId: string,
  status: string,
  notes: string
): Promise<OnboardingRequest> {
  return apiFetch<OnboardingRequest>(
    `/eegs/${eegId}/onboarding/${requestId}`,
    token,
    {
      method: "PATCH",
      body: JSON.stringify({ status, admin_notes: notes }),
    }
  );
}

export async function setTariffEntries(
  token: string, eegId: string, scheduleId: string,
  entries: Array<{ valid_from: string; valid_until: string; energy_price: number; producer_price: number }>
): Promise<{ saved: number }> {
  return apiFetch<{ saved: number }>(`/eegs/${eegId}/tariffs/${scheduleId}/entries`, token, {
    method: "PUT",
    body: JSON.stringify(entries),
  });
}

// Lastspitze: per-EEG switch for the member-portal tab (eegs.load_peak_portal_enabled).
// info_url: optional explanation link in the portal's "Lastspitze" tab, "" = none.
export interface LoadPeakSettings {
  enabled: boolean;
  info_url?: string;
}

export async function getLoadPeakSettings(token: string, eegId: string): Promise<LoadPeakSettings> {
  return apiFetch<LoadPeakSettings>(`/eegs/${eegId}/load-peaks/settings`, token);
}

// infoUrl undefined = keep the stored link.
export async function updateLoadPeakSettings(token: string, eegId: string, enabled: boolean, infoUrl?: string): Promise<LoadPeakSettings> {
  return apiFetch<LoadPeakSettings>(`/eegs/${eegId}/load-peaks/settings`, token, {
    method: "PUT",
    body: JSON.stringify(infoUrl === undefined ? { enabled } : { enabled, info_url: infoUrl }),
  });
}

// Portal-Erweiterungen: zusätzliche Tabs im Mitgliederportal mit eingebetteter Seite.
export interface PortalExtension {
  id: string;
  eeg_id: string;
  title: string;
  url: string;
  // null = alle Mitglieder, sonst nur diese Mitgliedsnummern
  member_numbers: string[] | null;
  sort_order: number;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export async function listPortalExtensions(token: string, eegId: string): Promise<PortalExtension[]> {
  return apiFetch<PortalExtension[]>(`/eegs/${eegId}/portal-extensions`, token);
}

// App-Schnittstelle Stufe 1: angebundene App-Backends der Organisation (nur Admins;
// 404, solange APP_INTERFACE_ENABLED an der API nicht gesetzt ist).
export interface AppBackend {
  id: string;
  organization_id: string;
  name: string;
  callback_base_url: string;
  has_callback_token: boolean;
  created_at: string;
  updated_at: string;
  revoked_at: string | null;
}

export async function listAppBackends(token: string): Promise<AppBackend[]> {
  return apiFetch<AppBackend[]>(`/app-backends`, token);
}
