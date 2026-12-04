"use server";

import { auth } from "@/lib/auth";
import { redirect } from "next/navigation";
import { getEEG, updateEEG, UpdateEEGRequest } from "@/lib/api";
import { eegDisplayName } from "@/lib/eeg-display-name";
import { ValidatedInput } from "@/components/validated-input";
import { BackupRestoreSection } from "@/components/backup-restore-section";
import { getMailSettings, updateMailSettings, getEdaShareType, updateEdaShareType, getEdaTransport, updateEdaTransport, getSmtpAuth, updateSmtpAuth, testSmtpAuth } from "@/lib/api";
import { getNowcastStammdaten, updateNowcastStandort, getNowcastFreigabe } from "@/lib/api";
import { parseDecimalInput } from "@/lib/decimal-input";
import { DeleteEEGSection } from "@/components/delete-eeg-section";
import LogoUpload from "./LogoUpload";
import NowcastFreigabe from "./NowcastFreigabe";
import { getLoadPeakSettings, listPortalExtensions, updateLoadPeakSettings } from "@/lib/api";
import PortalExtensions from "./PortalExtensions";
import InvoiceDesignPreview from "./InvoiceDesignPreview";
import InvoiceEmailTextFields from "./InvoiceEmailTextFields";
import Link from "next/link";
import { revalidatePath } from "next/cache";

interface Props {
  params: Promise<{ eegId: string }>;
  searchParams: Promise<{ success?: string; error?: string; tab?: string; smtp_test?: string; smtp_test_error?: string }>;
}

const TABS = [
  { key: "allgemein", label: "Allgemein" },
  { key: "rechnungen", label: "Rechnungen" },
  { key: "rechnungsdesign", label: "Rechnungsdesign" },
  { key: "email", label: "Rechnungs-E-Mail" },
  { key: "sepa", label: "SEPA" },
  { key: "eda", label: "EDA" },
  { key: "onboarding", label: "Onboarding" },
  { key: "abrechnung", label: "Auto-Abrechnung" },
  { key: "luecken", label: "Lücken-Alarm" },
  { key: "portal", label: "Mitgliederportal" },
  { key: "auswertungen", label: "Auswertungen" },
  { key: "nowcast", label: "Now-Cast" },
  { key: "system", label: "System" },
] as const;

type TabKey = (typeof TABS)[number]["key"];

function ColorField({ name, defaultValue, label }: { name: string; defaultValue: string; label: string }) {
  return (
    <div className="flex items-center gap-3 p-3 bg-slate-50 rounded-lg border border-slate-200">
      <input
        type="color"
        name={name}
        defaultValue={defaultValue}
        className="h-9 w-14 rounded border border-slate-300 cursor-pointer bg-white"
      />
      <span className="text-sm text-slate-700">{label}</span>
    </div>
  );
}

function fmtZahl(v: number, stellen: number): string {
  return v.toLocaleString("de-AT", { minimumFractionDigits: 0, maximumFractionDigits: stellen });
}

function Kennzahl({ label, value }: { label: string; value: string }) {
  return (
    <div className="p-3 bg-slate-50 rounded-lg border border-slate-200">
      <dt className="text-xs text-slate-500">{label}</dt>
      <dd className="text-lg font-semibold text-slate-900 mt-0.5">{value}</dd>
    </div>
  );
}

function ShowZeroFeeCheckbox({ name, checked, label }: { name: string; checked: boolean; label: string }) {
  return (
    <label className="flex items-center gap-2 mt-1.5 text-xs text-slate-600">
      <input
        type="checkbox"
        name={name}
        defaultChecked={checked}
        className="h-3.5 w-3.5 rounded border-slate-300 text-blue-700 focus:ring-blue-500"
      />
      {label}
    </label>
  );
}

export default async function EEGSettingsPage({ params, searchParams }: Props) {
  const session = await auth();
  if (!session) redirect("/auth/signin");

  const { eegId } = await params;
  const { tab, success: successParam, error: errorParam, smtp_test: smtpTest, smtp_test_error: smtpTestError } = await searchParams;
  const activeTab: TabKey = (tab as TabKey) || "allgemein";

  let loadPeakPortalEnabled = false;
  let loadPeakInfoUrl = "";
  let eeg = null;
  let loadError: string | null = null;

  try {
    const loadPeakSettings = await getLoadPeakSettings(session.accessToken!, eegId).catch(() => ({ enabled: false, info_url: "" }));
    loadPeakPortalEnabled = loadPeakSettings.enabled;
    loadPeakInfoUrl = loadPeakSettings.info_url ?? "";
    eeg = await getEEG(session.accessToken!, eegId);
  } catch (err: unknown) {
    const apiError = err as { message?: string };
    loadError = apiError.message || "Fehler beim Laden der Energiegemeinschaft.";
  }

  if (loadError || !eeg) {
    return (
      <div className="p-8">
        <div className="p-4 bg-red-50 border border-red-200 rounded-lg text-red-700">
          <p className="font-medium">Fehler</p>
          <p className="text-sm mt-1">{loadError}</p>
        </div>
      </div>
    );
  }

  const mailSettings = await getMailSettings(session.accessToken!, eegId).catch(() => ({
    signature: "",
    default_signature: "Ihr EEG-Team",
  }));

  const smtpAuth = await getSmtpAuth(session.accessToken!, eegId).catch(() => ({
    auth_mode: "password" as const,
    tenant_id: "",
    client_id: "",
    has_client_secret: false,
    client_secret_expires_at: null as string | null,
    mailbox: "",
  }));

  const edaShareType = await getEdaShareType(session.accessToken!, eegId).catch(() => ({
    share_type: "",
    effective: "",
    selectable: [] as string[],
  }));

  const edaTransport = await getEdaTransport(session.accessToken!, eegId).catch(() => ({
    transport: "MAIL" as const,
    selectable: [] as string[],
  }));

  const nowcast = await getNowcastStammdaten(session.accessToken!, eegId).catch(() => null);
  const nowcastFreigabe =
    activeTab === "nowcast" ? await getNowcastFreigabe(session.accessToken!, eegId).catch(() => null) : null;
  let portalExtensions: Awaited<ReturnType<typeof listPortalExtensions>> | null = null;
  let portalExtensionsError = false;
  if (activeTab === "portal") {
    try {
      portalExtensions = await listPortalExtensions(session.accessToken!, eegId);
    } catch {
      portalExtensionsError = true;
    }
  }

  // Prüft die gespeicherten SMTP-Einstellungen (Token holen + Anmeldung am SMTP-Server, ohne Mail).
  async function testSmtpLogin() {
    "use server";
    const session = await auth();
    if (!session) redirect("/auth/signin");
    let result: { ok: boolean; error?: string };
    try {
      result = await testSmtpAuth(session.accessToken!, eegId);
    } catch (err: unknown) {
      result = { ok: false, error: (err as { message?: string }).message || "Test fehlgeschlagen." };
    }
    const base = `/eegs/${eegId}/settings?tab=system`;
    redirect(result.ok ? `${base}&smtp_test=ok` : `${base}&smtp_test=error&smtp_test_error=${encodeURIComponent(result.error || "unbekannter Fehler")}`);
  }

  async function saveSettings(formData: FormData) {
    "use server";
    const session = await auth();
    if (!session) return;

    const tab = formData.get("_tab") as string || "allgemein";

    const data: UpdateEEGRequest = {
      name: formData.get("name") as string || undefined,
      display_name: (formData.get("display_name") as string || "").trim(),
      netzbetreiber: formData.get("netzbetreiber") as string || undefined,
      energy_price: parseFloat(formData.get("energy_price") as string) || 0,
      producer_price: parseFloat(formData.get("producer_price") as string) || 0,
      use_vat: formData.get("use_vat") === "yes",
      vat_pct: parseFloat(formData.get("vat_pct") as string) || 20,
      meter_fee_eur: parseFloat(formData.get("meter_fee_eur") as string) || 0,
      free_kwh: parseFloat(formData.get("free_kwh") as string) || 0,
      discount_pct: parseFloat(formData.get("discount_pct") as string) || 0,
      participation_fee_eur: parseFloat(formData.get("participation_fee_eur") as string) || 0,
      zaehlpunkts_gebuehr_eur: parseFloat(formData.get("zaehlpunkts_gebuehr_eur") as string) || 0,
      servicegebuehr_bezug_ct_kwh: parseFloat(formData.get("servicegebuehr_bezug_ct_kwh") as string) || 0,
      servicegebuehr_einspeisung_ct_kwh: parseFloat(formData.get("servicegebuehr_einspeisung_ct_kwh") as string) || 0,
      min_invoice_amount_eur: parseFloat(formData.get("min_invoice_amount_eur") as string) || 0,
      billing_period: formData.get("billing_period") as string || "monthly",
      invoice_number_prefix: (formData.get("invoice_number_prefix") as string) || "INV",
      invoice_number_digits: parseInt(formData.get("invoice_number_digits") as string) || 5,
      invoice_number_start: parseInt(formData.get("invoice_number_start") as string) || 1,
      kundenkonto_start: parseInt(formData.get("kundenkonto_start") as string) || 0,
      invoice_pre_text: (formData.get("invoice_pre_text") as string) || "",
      invoice_post_text: (formData.get("invoice_post_text") as string) || "",
      invoice_footer_text: (formData.get("invoice_footer_text") as string) || "",
      invoice_footer_mode: (formData.get("invoice_footer_mode") as string) || "inline",
      invoice_payment_notice_mode: (formData.get("invoice_payment_notice_mode") as string) || "sepa_lastschrift",
      invoice_payment_notice_text: (formData.get("invoice_payment_notice_text") as string) || "",
      invoice_email_subject: (formData.get("invoice_email_subject") as string) || "",
      invoice_email_body: (formData.get("invoice_email_body") as string) || "",
      fee_billing_mode: (formData.get("fee_billing_mode") as string) || "per_month",
      generate_credit_notes: formData.get("generate_credit_notes") === "on",
      credit_note_number_prefix: (formData.get("credit_note_number_prefix") as string) || "GS",
      credit_note_number_digits: parseInt(formData.get("credit_note_number_digits") as string) || 5,
      iban: (formData.get("iban") as string) || "",
      bic: (formData.get("bic") as string) || "",
      sepa_creditor_id: (formData.get("sepa_creditor_id") as string) || "",
      sepa_pre_notification_days: parseInt(formData.get("sepa_pre_notification_days") as string) || 14,
      gemeinschaft_id: (formData.get("gemeinschaft_id") as string) || "",
      eda_marktpartner_id: (formData.get("eda_marktpartner_id") as string) || "",
      eda_netzbetreiber_id: (formData.get("eda_netzbetreiber_id") as string) || "",
      eda_transition_date: (formData.get("eda_transition_date") as string) || undefined,
      eda_dis_model: (formData.get("eda_dis_model") as string) || "D",
      accounting_revenue_account: parseInt(formData.get("accounting_revenue_account") as string) || 4000,
      accounting_expense_account: parseInt(formData.get("accounting_expense_account") as string) || 5000,
      accounting_debitor_prefix: parseInt(formData.get("accounting_debitor_prefix") as string) || 10000,
      datev_consultant_nr: (formData.get("datev_consultant_nr") as string) || "",
      datev_client_nr: (formData.get("datev_client_nr") as string) || "",
      strasse: (formData.get("strasse") as string) || "",
      plz: (formData.get("plz") as string) || "",
      ort: (formData.get("ort") as string) || "",
      uid_nummer: (formData.get("uid_nummer") as string) || "",
      gruendungsdatum: (formData.get("gruendungsdatum") as string) || undefined,
      onboarding_contract_text: (formData.get("onboarding_contract_text") as string) || "",
      referral_options: ((formData.get("referral_options") as string) || "")
        .split("\n").map((s) => s.trim()).filter(Boolean),
      // Per-EEG credentials — only sent when non-empty (empty = keep existing)
      eda_imap_host: (formData.get("eda_imap_host") as string) || undefined,
      eda_imap_user: (formData.get("eda_imap_user") as string) || undefined,
      eda_imap_password: (formData.get("eda_imap_password") as string) || undefined,
      eda_smtp_host: (formData.get("eda_smtp_host") as string) || undefined,
      eda_smtp_user: (formData.get("eda_smtp_user") as string) || undefined,
      eda_smtp_password: (formData.get("eda_smtp_password") as string) || undefined,
      eda_smtp_from: (formData.get("eda_smtp_from") as string) || undefined,
      smtp_host: (formData.get("smtp_host") as string) || undefined,
      smtp_user: (formData.get("smtp_user") as string) || undefined,
      smtp_password: (formData.get("smtp_password") as string) || undefined,
      smtp_from: (formData.get("smtp_from") as string) || undefined,
      // Auto-billing
      auto_billing_enabled: formData.get("auto_billing_enabled") === "on",
      auto_billing_day_of_month: parseInt(formData.get("auto_billing_day_of_month") as string) || 0,
      auto_billing_period: (formData.get("auto_billing_period") as string) || "monthly",
      // Gap alert
      gap_alert_enabled: formData.get("gap_alert_enabled") === "on",
      gap_alert_threshold_days: parseInt(formData.get("gap_alert_threshold_days") as string) || 5,
      // Onboarding reminders
      onboarding_reminder_enabled: formData.get("onboarding_reminder_enabled") === "on",
      // Energy imbalance warning
      energy_imbalance_threshold_promille: parseFloat(formData.get("energy_imbalance_threshold_promille") as string) || 1,
      // Member portal
      portal_show_full_energy: formData.get("portal_show_full_energy") === "on",
      portal_show_community_stats: formData.get("portal_show_community_stats") === "on",
      // Invoice visual design
      invoice_design: (formData.get("invoice_design") as string) || "standard",
      invoice_accent_color: (formData.get("invoice_accent_color") as string) || "#c9b89a",
      invoice_logo_left: formData.get("invoice_logo_left") !== "false",
      invoice_font_family: (formData.get("invoice_font_family") as string) || "dejavu",
      invoice_font_size: parseInt(formData.get("invoice_font_size") as string) || 10,
      invoice_row_spacing: parseFloat(formData.get("invoice_row_spacing") as string) || 1.0,
      invoice_energy_label_zeitraum_von: (formData.get("invoice_energy_label_zeitraum_von") as string) || "Zeitraum von",
      invoice_energy_label_zeitraum_bis: (formData.get("invoice_energy_label_zeitraum_bis") as string) || "Zeitraum bis",
      invoice_energy_label_gesamtverbrauch: (formData.get("invoice_energy_label_gesamtverbrauch") as string) || "Gesamtverbrauch kWh",
      invoice_energy_label_netzbezug: (formData.get("invoice_energy_label_netzbezug") as string) || "Netzbezug kWh",
      invoice_energy_label_community_verbrauch: (formData.get("invoice_energy_label_community_verbrauch") as string) || "Community-Verbrauch kWh",
      invoice_energy_label_gesamteinspeisung: (formData.get("invoice_energy_label_gesamteinspeisung") as string) || "Gesamteinspeisung kWh",
      invoice_energy_label_abnahme_energiegemeinschaft: (formData.get("invoice_energy_label_abnahme_energiegemeinschaft") as string) || "Abnahme durch Energiegemeinschaft kWh",
      invoice_energy_label_resteinspeisung: (formData.get("invoice_energy_label_resteinspeisung") as string) || "Resteinspeisung kWh",
      invoice_show_zero_fee_fixgebuehr: formData.get("invoice_show_zero_fee_fixgebuehr") === "on",
      invoice_show_zero_fee_zaehlpunktsgebuehr: formData.get("invoice_show_zero_fee_zaehlpunktsgebuehr") === "on",
      invoice_show_zero_fee_servicegebuehr_bezug: formData.get("invoice_show_zero_fee_servicegebuehr_bezug") === "on",
      invoice_show_zero_fee_servicegebuehr_einspeisung: formData.get("invoice_show_zero_fee_servicegebuehr_einspeisung") === "on",
      invoice_show_monthly_breakdown: formData.get("invoice_show_monthly_breakdown") === "on",
      invoice_logo_scale: parseFloat(formData.get("invoice_logo_scale") as string) || 1.0,
      invoice_always_show_zaehlpunkt: formData.get("invoice_always_show_zaehlpunkt") === "on",
      invoice_compact_ku_amount: formData.get("invoice_compact_ku_amount") === "on",
      invoice_chart_type: (formData.get("invoice_chart_type") as string) || "absolute",
      invoice_chart_title: (formData.get("invoice_chart_title") as string) || "",
      invoice_chart_color_community_bezug: (formData.get("invoice_chart_color_community_bezug") as string) || "#22c55e",
      invoice_chart_color_netzbezug: (formData.get("invoice_chart_color_netzbezug") as string) || "#f59e0b",
      invoice_chart_color_community_einspeisung:
        (formData.get("invoice_chart_color_community_einspeisung") as string) || "#22c55e",
      invoice_chart_color_resteinspeisung: (formData.get("invoice_chart_color_resteinspeisung") as string) || "#3b82f6",
      invoice_chart_label_community: (formData.get("invoice_chart_label_community") as string) || "",
      invoice_chart_label_community_bezug: (formData.get("invoice_chart_label_community_bezug") as string) || "",
      invoice_chart_label_community_einspeisung: (formData.get("invoice_chart_label_community_einspeisung") as string) || "",
      invoice_chart_label_netzbezug: (formData.get("invoice_chart_label_netzbezug") as string) || "",
      invoice_chart_label_resteinspeisung: (formData.get("invoice_chart_label_resteinspeisung") as string) || "",
      invoice_chart_label_bezug: (formData.get("invoice_chart_label_bezug") as string) || "",
      invoice_chart_label_einspeisung: (formData.get("invoice_chart_label_einspeisung") as string) || "",
      extra_meters_enabled: formData.get("extra_meters_enabled") === "on",
      // Web reports page chart colors
      report_chart_color_ausgetauscht: (formData.get("report_chart_color_ausgetauscht") as string) || "#10b981",
      report_chart_color_restbedarf: (formData.get("report_chart_color_restbedarf") as string) || "#fbbf24",
      report_chart_color_einspeisung_eeg: (formData.get("report_chart_color_einspeisung_eeg") as string) || "#6366f1",
      report_chart_color_resteinspeisung: (formData.get("report_chart_color_resteinspeisung") as string) || "#c4b5fd",
      report_chart_color_billed_einspeisung: (formData.get("report_chart_color_billed_einspeisung") as string) || "#10b981",
      report_chart_color_billed_bezug: (formData.get("report_chart_color_billed_bezug") as string) || "#3b82f6",
      report_chart_color_einnahmen: (formData.get("report_chart_color_einnahmen") as string) || "#3b82f6",
      report_chart_color_gutschriften: (formData.get("report_chart_color_gutschriften") as string) || "#f59e0b",
      report_chart_color_member_einspeisung: (formData.get("report_chart_color_member_einspeisung") as string) || "#6366f1",
      report_chart_color_member_bezug: (formData.get("report_chart_color_member_bezug") as string) || "#10b981",
    };

    let saveError: string | null = null;
    try {
      if (tab === "nowcast" && formData.has("wetter_lat")) {
        const lat = parseDecimalInput(formData.get("wetter_lat"), "Breite");
        const lon = parseDecimalInput(formData.get("wetter_lon"), "Länge");
        if ((lat === null) !== (lon === null)) {
          throw new Error("Wetterstandort: Breite und Länge beide ausfüllen oder beide leer lassen.");
        }
        await updateNowcastStandort(session.accessToken!, eegId, lat, lon);
      }
      await updateLoadPeakSettings(
        session.accessToken!,
        eegId,
        formData.get("load_peak_portal_enabled") === "on",
        ((formData.get("load_peak_info_url") as string | null) ?? undefined)?.trim(),
      );
      await updateEEG(session.accessToken!, eegId, data);
      // Anmeldeverfahren des Rechnungs-SMTP (nur wenn das Formular das Feld enthält, also im System-Tab);
      // muss nach updateEEG laufen, weil die API Host/Benutzer/Absender prüft.
      const smtpAuthMode = formData.get("smtp_auth_mode") as string | null;
      if (smtpAuthMode) {
        await updateSmtpAuth(session.accessToken!, eegId, {
          auth_mode: smtpAuthMode,
          tenant_id: ((formData.get("smtp_oauth_tenant_id") as string) || "").trim(),
          client_id: ((formData.get("smtp_oauth_client_id") as string) || "").trim(),
          client_secret: ((formData.get("smtp_oauth_client_secret") as string) || "").trim() || undefined,
          client_secret_expires_at: (formData.get("smtp_oauth_secret_expires_at") as string) || "",
        });
      }
      revalidatePath(`/eegs/${eegId}/settings`);
      revalidatePath(`/eegs/${eegId}`);
      await updateMailSettings(session.accessToken!, eegId, (formData.get("mail_signature") as string) || "");
      const edaTransportValue = formData.get("eda_transport") as string | null;
      if (edaTransportValue && edaTransportValue !== edaTransport.transport) {
        await updateEdaTransport(session.accessToken!, eegId, edaTransportValue);
      }
      if (edaShareType.selectable.length > 0) {
        await updateEdaShareType(session.accessToken!, eegId, (formData.get("eda_share_type") as string) || "");
      }
    } catch (err: unknown) {
      saveError = (err as { message?: string }).message || "Speichern fehlgeschlagen.";
    }
    if (saveError) {
      redirect(`/eegs/${eegId}/settings?tab=${tab}&error=${encodeURIComponent(saveError)}`);
    }
    redirect(`/eegs/${eegId}/settings?tab=${tab}&success=1`);
  }

  const inputClass =
    "w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent";
  const labelClass = "block text-sm font-medium text-slate-700 mb-1.5";

  const tabHref = (key: string) =>
    `/eegs/${eegId}/settings?tab=${key}`;

  return (
    <div className="p-8">
      {/* Breadcrumb */}
      <div className="mb-6">
        <Link href="/eegs" className="text-sm text-slate-500 hover:text-slate-700">
          Energiegemeinschaften
        </Link>
        <span className="text-slate-400 mx-2">/</span>
        <Link
          href={`/eegs/${eegId}`}
          className="text-sm text-slate-500 hover:text-slate-700"
        >
          {eegDisplayName(eeg)}
        </Link>
        <span className="text-slate-400 mx-2">/</span>
        <span className="text-sm text-slate-900 font-medium">Einstellungen</span>
      </div>

      {/* Header */}
      <div className="mb-6">
        <h1 className="text-2xl font-bold text-slate-900">Einstellungen</h1>
        <p className="text-slate-500 mt-1">
          Abrechnungsparameter für {eegDisplayName(eeg)} bearbeiten.
        </p>
      </div>

      {/* Success / Error feedback */}
      {successParam && (
        <div className="mb-6 p-4 bg-green-50 border border-green-200 rounded-lg text-green-700">
          <p className="font-medium">Gespeichert</p>
          <p className="text-sm mt-1">Die Einstellungen wurden erfolgreich gespeichert.</p>
        </div>
      )}
      {errorParam && (
        <div className="mb-6 p-4 bg-red-50 border border-red-200 rounded-lg text-red-700">
          <p className="font-medium">Fehler</p>
          <p className="text-sm mt-1">{decodeURIComponent(errorParam)}</p>
        </div>
      )}

      {/* Tab bar */}
      <div className="flex gap-1 mb-6 border-b border-slate-200">
        {TABS.filter((tab) => tab.key !== "nowcast" || nowcast).map((tab) => (
          <Link
            key={tab.key}
            href={tabHref(tab.key)}
            className={`px-4 py-2 text-sm font-medium rounded-t-lg transition-colors border-b-2 -mb-px ${
              activeTab === tab.key
                ? "border-blue-600 text-blue-700 bg-white"
                : "border-transparent text-slate-500 hover:text-slate-700 hover:bg-slate-50"
            }`}
          >
            {tab.label}
          </Link>
        ))}
      </div>

      <form action={saveSettings} className={activeTab === "rechnungsdesign" ? "max-w-5xl space-y-6" : "max-w-2xl space-y-6"}>
        {/* Hidden field to track active tab */}
        <input type="hidden" name="_tab" value={activeTab} />

        {/* Hidden fields for values not in current tab */}
        {activeTab !== "allgemein" && (
          <>
            <input type="hidden" name="name" value={eeg.name} />
            <input type="hidden" name="display_name" value={eeg.display_name || ""} />
            <input type="hidden" name="netzbetreiber" value={eeg.netzbetreiber || ""} />
            <input type="hidden" name="gruendungsdatum" value={eeg.gruendungsdatum ? eeg.gruendungsdatum.substring(0, 10) : ""} />
            <input type="hidden" name="strasse" value={eeg.strasse || ""} />
            <input type="hidden" name="plz" value={eeg.plz || ""} />
            <input type="hidden" name="ort" value={eeg.ort || ""} />
            <input type="hidden" name="uid_nummer" value={eeg.uid_nummer || ""} />
            <input type="hidden" name="billing_period" value={eeg.billing_period || "monthly"} />
            <input type="hidden" name="accounting_revenue_account" value={String((eeg as any).accounting_revenue_account || 4000)} />
            <input type="hidden" name="accounting_expense_account" value={String((eeg as any).accounting_expense_account || 5000)} />
            <input type="hidden" name="accounting_debitor_prefix" value={String((eeg as any).accounting_debitor_prefix || 10000)} />
            <input type="hidden" name="datev_consultant_nr" value={(eeg as any).datev_consultant_nr || ""} />
            <input type="hidden" name="datev_client_nr" value={(eeg as any).datev_client_nr || ""} />
          </>
        )}
        {activeTab !== "rechnungen" && (
          <>
            <input type="hidden" name="use_vat" value={eeg.use_vat ? "yes" : "no"} />
            <input type="hidden" name="vat_pct" value={String(eeg.vat_pct)} />
            <input type="hidden" name="meter_fee_eur" value={String(eeg.meter_fee_eur)} />
            <input type="hidden" name="free_kwh" value={String(eeg.free_kwh)} />
            <input type="hidden" name="discount_pct" value={String(eeg.discount_pct)} />
            <input type="hidden" name="participation_fee_eur" value={String(eeg.participation_fee_eur)} />
            <input type="hidden" name="zaehlpunkts_gebuehr_eur" value={String(eeg.zaehlpunkts_gebuehr_eur ?? 0)} />
            <input type="hidden" name="servicegebuehr_bezug_ct_kwh" value={String(eeg.servicegebuehr_bezug_ct_kwh ?? 0)} />
            <input type="hidden" name="servicegebuehr_einspeisung_ct_kwh" value={String(eeg.servicegebuehr_einspeisung_ct_kwh ?? 0)} />
            <input type="hidden" name="min_invoice_amount_eur" value={String(eeg.min_invoice_amount_eur ?? 0)} />
            <input type="hidden" name="invoice_number_prefix" value={eeg.invoice_number_prefix || "INV"} />
            <input type="hidden" name="invoice_number_digits" value={String(eeg.invoice_number_digits || 5)} />
            <input type="hidden" name="invoice_number_start" value={String(eeg.invoice_number_start || 1)} />
            <input type="hidden" name="kundenkonto_start" value={String((eeg as any).kundenkonto_start || 0)} />
            <input type="hidden" name="invoice_payment_notice_mode" value={eeg.invoice_payment_notice_mode || "sepa_lastschrift"} />
            <input type="hidden" name="invoice_payment_notice_text" value={(eeg as any).invoice_payment_notice_text || ""} />
            <input type="hidden" name="generate_credit_notes" value={eeg.generate_credit_notes ? "on" : "off"} />
            <input type="hidden" name="credit_note_number_prefix" value={eeg.credit_note_number_prefix || "GS"} />
            <input type="hidden" name="credit_note_number_digits" value={String(eeg.credit_note_number_digits || 5)} />
            <input type="hidden" name="energy_imbalance_threshold_promille" value={String((eeg as any).energy_imbalance_threshold_promille ?? 1)} />
          </>
        )}
        {activeTab !== "rechnungsdesign" && (
          <>
            <input type="hidden" name="invoice_footer_text" value={eeg.invoice_footer_text || ""} />
            <input type="hidden" name="invoice_footer_mode" value={(eeg as any).invoice_footer_mode || "inline"} />
            <input type="hidden" name="invoice_pre_text" value={eeg.invoice_pre_text || ""} />
            <input type="hidden" name="invoice_post_text" value={eeg.invoice_post_text || ""} />
            <input type="hidden" name="invoice_energy_label_zeitraum_von" value={(eeg as any).invoice_energy_label_zeitraum_von || "Zeitraum von"} />
            <input type="hidden" name="invoice_energy_label_zeitraum_bis" value={(eeg as any).invoice_energy_label_zeitraum_bis || "Zeitraum bis"} />
            <input type="hidden" name="invoice_energy_label_gesamtverbrauch" value={(eeg as any).invoice_energy_label_gesamtverbrauch || "Gesamtverbrauch kWh"} />
            <input type="hidden" name="invoice_energy_label_netzbezug" value={(eeg as any).invoice_energy_label_netzbezug || "Netzbezug kWh"} />
            <input type="hidden" name="invoice_energy_label_community_verbrauch" value={(eeg as any).invoice_energy_label_community_verbrauch || "Community-Verbrauch kWh"} />
            <input type="hidden" name="invoice_energy_label_gesamteinspeisung" value={(eeg as any).invoice_energy_label_gesamteinspeisung || "Gesamteinspeisung kWh"} />
            <input type="hidden" name="invoice_energy_label_abnahme_energiegemeinschaft" value={(eeg as any).invoice_energy_label_abnahme_energiegemeinschaft || "Abnahme durch Energiegemeinschaft kWh"} />
            <input type="hidden" name="invoice_energy_label_resteinspeisung" value={(eeg as any).invoice_energy_label_resteinspeisung || "Resteinspeisung kWh"} />
          </>
        )}
        {activeTab !== "rechnungen" && (
          <>
            <input type="hidden" name="invoice_show_zero_fee_fixgebuehr" value={(eeg as any).invoice_show_zero_fee_fixgebuehr ? "on" : ""} />
            <input type="hidden" name="invoice_show_zero_fee_zaehlpunktsgebuehr" value={(eeg as any).invoice_show_zero_fee_zaehlpunktsgebuehr ? "on" : ""} />
            <input type="hidden" name="invoice_show_zero_fee_servicegebuehr_bezug" value={(eeg as any).invoice_show_zero_fee_servicegebuehr_bezug ? "on" : ""} />
            <input type="hidden" name="invoice_show_zero_fee_servicegebuehr_einspeisung" value={(eeg as any).invoice_show_zero_fee_servicegebuehr_einspeisung ? "on" : ""} />
            <input type="hidden" name="extra_meters_enabled" value={(eeg as any).extra_meters_enabled ? "on" : ""} />
          </>
        )}
        {activeTab !== "email" && (
          <>
            <input type="hidden" name="invoice_email_subject" value={(eeg as any).invoice_email_subject || ""} />
            <input type="hidden" name="invoice_email_body" value={(eeg as any).invoice_email_body || ""} />
          </>
        )}
        {activeTab !== "sepa" && (
          <>
            <input type="hidden" name="iban" value={eeg.iban || ""} />
            <input type="hidden" name="bic" value={eeg.bic || ""} />
            <input type="hidden" name="sepa_creditor_id" value={eeg.sepa_creditor_id || ""} />
            <input type="hidden" name="sepa_pre_notification_days" value={String(eeg.sepa_pre_notification_days ?? 14)} />
          </>
        )}
        {activeTab !== "eda" && (
          <>
            <input type="hidden" name="gemeinschaft_id" value={eeg.gemeinschaft_id || ""} />
            <input type="hidden" name="eda_marktpartner_id" value={eeg.eda_marktpartner_id || ""} />
            <input type="hidden" name="eda_netzbetreiber_id" value={eeg.eda_netzbetreiber_id || ""} />
            <input type="hidden" name="eda_transition_date" value={eeg.eda_transition_date ? eeg.eda_transition_date.substring(0, 10) : ""} />
            <input type="hidden" name="eda_share_type" value={edaShareType.share_type} />
          </>
        )}
        {activeTab !== "onboarding" && (
          <>
            <input type="hidden" name="onboarding_contract_text" value={eeg.onboarding_contract_text || ""} />
            <input type="hidden" name="referral_options" value={(eeg.referral_options || []).join("\n")} />
            <input type="hidden" name="onboarding_reminder_enabled" value={eeg.onboarding_reminder_enabled !== false ? "on" : ""} />
          </>
        )}
        {activeTab !== "abrechnung" && (
          <>
            <input type="hidden" name="auto_billing_enabled" value={eeg.auto_billing_enabled ? "on" : ""} />
            <input type="hidden" name="auto_billing_day_of_month" value={String(eeg.auto_billing_day_of_month ?? 0)} />
            <input type="hidden" name="auto_billing_period" value={eeg.auto_billing_period || "monthly"} />
          </>
        )}
        {activeTab !== "luecken" && (
          <>
            <input type="hidden" name="gap_alert_enabled" value={(eeg as any).gap_alert_enabled !== false ? "on" : ""} />
            <input type="hidden" name="gap_alert_threshold_days" value={String((eeg as any).gap_alert_threshold_days ?? 5)} />
          </>
        )}
        {activeTab !== "portal" && (
          <input type="hidden" name="mail_signature" value={mailSettings.signature} />
        )}
        {activeTab !== "portal" && (
          <>
            <input type="hidden" name="load_peak_portal_enabled" value={loadPeakPortalEnabled ? "on" : ""} />
            <input type="hidden" name="load_peak_info_url" value={loadPeakInfoUrl} />
            <input type="hidden" name="portal_show_full_energy" value={(eeg as any).portal_show_full_energy !== false ? "on" : ""} />
            <input type="hidden" name="portal_show_community_stats" value={(eeg as any).portal_show_community_stats === true ? "on" : ""} />
          </>
        )}
        {activeTab !== "auswertungen" && (
          <>
            <input type="hidden" name="report_chart_color_ausgetauscht" value={(eeg as any).report_chart_color_ausgetauscht || "#10b981"} />
            <input type="hidden" name="report_chart_color_restbedarf" value={(eeg as any).report_chart_color_restbedarf || "#fbbf24"} />
            <input type="hidden" name="report_chart_color_einspeisung_eeg" value={(eeg as any).report_chart_color_einspeisung_eeg || "#6366f1"} />
            <input type="hidden" name="report_chart_color_resteinspeisung" value={(eeg as any).report_chart_color_resteinspeisung || "#c4b5fd"} />
            <input type="hidden" name="report_chart_color_billed_einspeisung" value={(eeg as any).report_chart_color_billed_einspeisung || "#10b981"} />
            <input type="hidden" name="report_chart_color_billed_bezug" value={(eeg as any).report_chart_color_billed_bezug || "#3b82f6"} />
            <input type="hidden" name="report_chart_color_einnahmen" value={(eeg as any).report_chart_color_einnahmen || "#3b82f6"} />
            <input type="hidden" name="report_chart_color_gutschriften" value={(eeg as any).report_chart_color_gutschriften || "#f59e0b"} />
            <input type="hidden" name="report_chart_color_member_einspeisung" value={(eeg as any).report_chart_color_member_einspeisung || "#6366f1"} />
            <input type="hidden" name="report_chart_color_member_bezug" value={(eeg as any).report_chart_color_member_bezug || "#10b981"} />
          </>
        )}
        {activeTab !== "rechnungsdesign" && (
          <>
            <input type="hidden" name="invoice_design" value={(eeg as any).invoice_design || "standard"} />
            <input type="hidden" name="invoice_accent_color" value={(eeg as any).invoice_accent_color || "#c9b89a"} />
            <input type="hidden" name="invoice_logo_left" value={(eeg as any).invoice_logo_left !== false ? "true" : "false"} />
            <input type="hidden" name="invoice_font_family" value={(eeg as any).invoice_font_family || "dejavu"} />
            <input type="hidden" name="invoice_font_size" value={String((eeg as any).invoice_font_size || 10)} />
            <input type="hidden" name="invoice_row_spacing" value={String((eeg as any).invoice_row_spacing || 1.0)} />
            <input
              type="hidden"
              name="invoice_show_monthly_breakdown"
              value={(eeg as any).invoice_show_monthly_breakdown !== false ? "on" : ""}
            />
            <input type="hidden" name="invoice_logo_scale" value={String((eeg as any).invoice_logo_scale || 1.0)} />
            <input
              type="hidden"
              name="invoice_always_show_zaehlpunkt"
              value={(eeg as any).invoice_always_show_zaehlpunkt ? "on" : ""}
            />
            <input
              type="hidden"
              name="invoice_compact_ku_amount"
              value={(eeg as any).invoice_compact_ku_amount ? "on" : ""}
            />
            <input type="hidden" name="invoice_chart_type" value={(eeg as any).invoice_chart_type || "absolute"} />
            <input type="hidden" name="invoice_chart_title" value={(eeg as any).invoice_chart_title || ""} />
            <input
              type="hidden"
              name="invoice_chart_color_community_bezug"
              value={(eeg as any).invoice_chart_color_community_bezug || "#22c55e"}
            />
            <input
              type="hidden"
              name="invoice_chart_color_netzbezug"
              value={(eeg as any).invoice_chart_color_netzbezug || "#f59e0b"}
            />
            <input
              type="hidden"
              name="invoice_chart_color_community_einspeisung"
              value={(eeg as any).invoice_chart_color_community_einspeisung || "#22c55e"}
            />
            <input
              type="hidden"
              name="invoice_chart_color_resteinspeisung"
              value={(eeg as any).invoice_chart_color_resteinspeisung || "#3b82f6"}
            />
            <input type="hidden" name="invoice_chart_label_community" value={(eeg as any).invoice_chart_label_community || ""} />
            <input
              type="hidden"
              name="invoice_chart_label_community_bezug"
              value={(eeg as any).invoice_chart_label_community_bezug || ""}
            />
            <input
              type="hidden"
              name="invoice_chart_label_community_einspeisung"
              value={(eeg as any).invoice_chart_label_community_einspeisung || ""}
            />
            <input type="hidden" name="invoice_chart_label_netzbezug" value={(eeg as any).invoice_chart_label_netzbezug || ""} />
            <input
              type="hidden"
              name="invoice_chart_label_resteinspeisung"
              value={(eeg as any).invoice_chart_label_resteinspeisung || ""}
            />
            <input type="hidden" name="invoice_chart_label_bezug" value={(eeg as any).invoice_chart_label_bezug || ""} />
            <input type="hidden" name="invoice_chart_label_einspeisung" value={(eeg as any).invoice_chart_label_einspeisung || ""} />
          </>
        )}
        {/* energy_price / producer_price always hidden (managed in tariffs) */}
        <input type="hidden" name="energy_price" value={String(eeg.energy_price)} />
        <input type="hidden" name="producer_price" value={String(eeg.producer_price)} />

        {/* ── TAB: ALLGEMEIN ─────────────────────────────────────── */}
        {activeTab === "allgemein" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-4">Allgemein</h2>
              <div className="space-y-4">
                <div>
                  <label className={labelClass}>Name der Energiegemeinschaft</label>
                  <input type="text" name="name" defaultValue={eeg.name} className={inputClass} />
                </div>
                <div>
                  <label className={labelClass}>Anzeigename (optional)</label>
                  <input type="text" name="display_name" defaultValue={eeg.display_name || ""} className={inputClass} placeholder={eeg.name} />
                  <p className="text-xs text-slate-500 mt-1">
                    Wird überall angezeigt (Navigation, Listen, E-Mails, Portal) statt des Namens oben. Auf Rechnungen, SEPA-Dokumenten und der Beitrittserklärung bleibt weiterhin der Name der Energiegemeinschaft oben maßgeblich.
                  </p>
                </div>
                <div>
                  <label className={labelClass}>Netzbetreiber</label>
                  <input type="text" name="netzbetreiber" defaultValue={eeg.netzbetreiber} className={inputClass} />
                </div>
                <div>
                  <label className={labelClass}>Gründungsdatum</label>
                  <input
                    type="date"
                    name="gruendungsdatum"
                    defaultValue={eeg.gruendungsdatum ? eeg.gruendungsdatum.substring(0, 10) : ""}
                    max={new Date().toISOString().substring(0, 10)}
                    className={inputClass}
                  />
                  <p className="text-xs text-slate-400 mt-1">
                    Tage vor diesem Datum werden in der Datenverfügbarkeit nicht als fehlend gewertet.
                  </p>
                </div>
                <div>
                  <label className={labelClass}>Abrechnungsperiode</label>
                  <select name="billing_period" defaultValue={eeg.billing_period} className={inputClass}>
                    <option value="monthly">Monatlich</option>
                    <option value="quarterly">Vierteljährlich</option>
                    <option value="semiannual">Halbjährlich</option>
                    <option value="annual">Jährlich</option>
                  </select>
                </div>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Rechnungssteller (§11 UStG)</h2>
              <p className="text-xs text-slate-500 mb-4">
                Adresse und UID-Nummer der EEG — erscheint auf allen Rechnungen und Gutschriften.
              </p>
              <div className="space-y-4">
                <div>
                  <label className={labelClass}>Straße und Hausnummer</label>
                  <input type="text" name="strasse" defaultValue={eeg.strasse || ""} placeholder="Musterstraße 1" className={inputClass} />
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <label className={labelClass}>PLZ</label>
                    <input type="text" name="plz" defaultValue={eeg.plz || ""} placeholder="1010" className={inputClass} />
                  </div>
                  <div>
                    <label className={labelClass}>Ort</label>
                    <input type="text" name="ort" defaultValue={eeg.ort || ""} placeholder="Wien" className={inputClass} />
                  </div>
                </div>
                <div>
                  <label className={labelClass}>UID-Nummer (optional)</label>
                  <input type="text" name="uid_nummer" defaultValue={eeg.uid_nummer || ""} placeholder="ATU12345678" className={inputClass} />
                  <p className="text-xs text-slate-400 mt-1">
                    Nur ausfüllen wenn die EEG umsatzsteuerrechtlich registriert ist.
                  </p>
                </div>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Buchhaltung / DATEV</h2>
              <p className="text-xs text-slate-500 mb-4">
                Kontonummern für den{" "}
                <a href={`/eegs/${eegId}/accounting`} className="text-blue-600 hover:underline">Buchhaltungsexport</a>.
              </p>
              <div className="space-y-4">
                <div className="grid grid-cols-3 gap-4">
                  <div>
                    <label className={labelClass}>Erlöskonto</label>
                    <input type="number" name="accounting_revenue_account" defaultValue={(eeg as any).accounting_revenue_account || 4000} className={inputClass} />
                    <p className="text-xs text-slate-400 mt-1">Verbrauchsrechnungen</p>
                  </div>
                  <div>
                    <label className={labelClass}>Aufwandskonto</label>
                    <input type="number" name="accounting_expense_account" defaultValue={(eeg as any).accounting_expense_account || 5000} className={inputClass} />
                    <p className="text-xs text-slate-400 mt-1">Gutschriften Einspeisung</p>
                  </div>
                  <div>
                    <label className={labelClass}>Debitorenbasis</label>
                    <input type="number" name="accounting_debitor_prefix" defaultValue={(eeg as any).accounting_debitor_prefix || 10000} className={inputClass} />
                    <p className="text-xs text-slate-400 mt-1">+ Mitgliedsnummer</p>
                  </div>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <label className={labelClass}>DATEV Beraternummer</label>
                    <input type="text" name="datev_consultant_nr" defaultValue={(eeg as any).datev_consultant_nr || ""} placeholder="z.B. 12345" className={inputClass} />
                  </div>
                  <div>
                    <label className={labelClass}>DATEV Mandantennummer</label>
                    <input type="text" name="datev_client_nr" defaultValue={(eeg as any).datev_client_nr || ""} placeholder="z.B. 1" className={inputClass} />
                  </div>
                </div>
              </div>
            </div>
          </>
        )}

        {/* ── TAB: RECHNUNGEN ────────────────────────────────────── */}
        {activeTab === "rechnungen" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-4">Abrechnungsgebühren</h2>
              <p className="text-xs text-slate-500 mb-4">
                Arbeitspreise (Bezug/Einspeisung) werden im{" "}
                <a href={`/eegs/${eegId}/tariffs`} className="text-blue-600 hover:underline">Tarifplan</a>{" "}
                festgelegt.
              </p>
              <div className="space-y-4">
                <div>
                  <label className={labelClass}>Freikontingent (kWh/Periode)</label>
                  <div className="relative">
                    <input type="number" name="free_kwh" step="0.1" min="0" defaultValue={eeg.free_kwh} className={`${inputClass} pr-12`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">kWh</span>
                  </div>
                </div>
                <div>
                  <label className={labelClass}>Rabatt (%)</label>
                  <div className="relative">
                    <input type="number" name="discount_pct" step="0.1" min="0" max="100" defaultValue={eeg.discount_pct} className={`${inputClass} pr-8`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">%</span>
                  </div>
                </div>
                <div>
                  <label className={labelClass}>Fixgebühr (EUR/Periode)</label>
                  <div className="relative">
                    <input type="number" name="meter_fee_eur" step="0.01" min="0" defaultValue={eeg.meter_fee_eur} className={`${inputClass} pr-12`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">EUR</span>
                  </div>
                </div>
                <div>
                  <label className={labelClass}>Mitgliedsbeitrag (EUR/Periode)</label>
                  <div className="relative">
                    <input type="number" name="participation_fee_eur" step="0.01" min="0" defaultValue={eeg.participation_fee_eur} className={`${inputClass} pr-12`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">EUR</span>
                  </div>
                  <ShowZeroFeeCheckbox
                    name="invoice_show_zero_fee_fixgebuehr"
                    checked={(eeg as any).invoice_show_zero_fee_fixgebuehr === true}
                    label="Fixgebühr/Mitgliedsbeitrag auch anzeigen, wenn 0,00 €"
                  />
                </div>
                <div>
                  <label className={labelClass}>Zählpunktsgebühr (EUR je aktivem Zählpunkt/Periode)</label>
                  <div className="relative">
                    <input type="number" name="zaehlpunkts_gebuehr_eur" step="0.01" min="0" defaultValue={eeg.zaehlpunkts_gebuehr_eur ?? 0} className={`${inputClass} pr-12`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">EUR</span>
                  </div>
                  <ShowZeroFeeCheckbox
                    name="invoice_show_zero_fee_zaehlpunktsgebuehr"
                    checked={(eeg as any).invoice_show_zero_fee_zaehlpunktsgebuehr === true}
                    label="Zählpunktsgebühr auch anzeigen, wenn 0,00 €"
                  />
                </div>
                <div className="pt-2 border-t border-slate-100">
                  <p className="text-sm font-medium text-slate-700 mb-2">Servicegebühren (pro kWh, eigene Rechnungsposition)</p>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                    <div>
                      <label className={labelClass}>Servicegebühr Bezug (ct/kWh)</label>
                      <div className="relative">
                        <input type="number" name="servicegebuehr_bezug_ct_kwh" step="0.01" min="0" defaultValue={eeg.servicegebuehr_bezug_ct_kwh ?? 0} className={`${inputClass} pr-16`} />
                        <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">ct/kWh</span>
                      </div>
                      <ShowZeroFeeCheckbox
                        name="invoice_show_zero_fee_servicegebuehr_bezug"
                        checked={(eeg as any).invoice_show_zero_fee_servicegebuehr_bezug === true}
                        label="Auch anzeigen, wenn 0,00 €"
                      />
                    </div>
                    <div>
                      <label className={labelClass}>Servicegebühr Einspeisung (ct/kWh)</label>
                      <div className="relative">
                        <input type="number" name="servicegebuehr_einspeisung_ct_kwh" step="0.01" min="0" defaultValue={eeg.servicegebuehr_einspeisung_ct_kwh ?? 0} className={`${inputClass} pr-16`} />
                        <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">ct/kWh</span>
                      </div>
                      <ShowZeroFeeCheckbox
                        name="invoice_show_zero_fee_servicegebuehr_einspeisung"
                        checked={(eeg as any).invoice_show_zero_fee_servicegebuehr_einspeisung === true}
                        label="Auch anzeigen, wenn 0,00 €"
                      />
                    </div>
                  </div>
                  <p className="text-xs text-slate-500 mt-1">
                    Nicht jedes Mitglied muss zahlen: Ausnahmen (oder abweichende Sätze) lassen sich pro Mitglied im Individualtarif setzen.
                  </p>
                </div>
                <p className="text-xs text-slate-500 pt-2 border-t border-slate-100">
                  Standard: eine Rechnungszeile mit 0,00&nbsp;€ wird weggelassen statt angezeigt — je Gebührenart oben einzeln umschaltbar.
                </p>
                <div className="flex items-center gap-3 pt-2 border-t border-slate-100">
                  <input
                    type="checkbox"
                    id="extra_meters_enabled"
                    name="extra_meters_enabled"
                    defaultChecked={(eeg as any).extra_meters_enabled === true}
                    className="h-4 w-4 rounded border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <label htmlFor="extra_meters_enabled" className="text-sm text-slate-700">
                    Zusatzzähler aktivieren
                    <span className="block text-xs text-slate-500 mt-0.5">
                      Erlaubt manuell abgelesene Nebenzähler (z.B. Wärmepumpe) pro Mitglied, deren Verbrauch als
                      eigene Zeile auf der Rechnung ausgewiesen wird. Standard: aus.
                    </span>
                  </label>
                </div>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Umsatzsteuer der EEG</h2>
              <p className="text-xs text-slate-500 mb-4">Betrifft die Verbrauchsrechnungen an Mitglieder. Gutschriften an Erzeuger folgen immer den individuellen Regeln des Mitglieds (§ 6, § 19, § 22 UStG).</p>
              <div className="space-y-3">
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="use_vat"
                    value="no"
                    defaultChecked={!eeg.use_vat}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Kleinunternehmer gem. § 6 Abs. 1 Z 27 UStG</p>
                    <p className="text-xs text-slate-500 mt-0.5">Keine USt auf Verbrauchsrechnungen — Hinweis &ldquo;steuerbefreit gem. § 6 UStG&rdquo; wird ausgewiesen.</p>
                  </div>
                </label>
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="use_vat"
                    value="yes"
                    defaultChecked={eeg.use_vat}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Regelbesteuerung — USt-pflichtig</p>
                    <p className="text-xs text-slate-500 mt-0.5">MwSt. wird auf Verbrauchsrechnungen ausgewiesen und abgeführt.</p>
                  </div>
                </label>
                <div className="pl-7">
                  <label className={labelClass}>MwSt.-Satz (%)</label>
                  <div className="relative max-w-xs">
                    <input type="number" name="vat_pct" step="0.1" min="0" max="100" defaultValue={eeg.vat_pct || 20} className={`${inputClass} pr-8`} />
                    <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">%</span>
                  </div>
                  <p className="text-xs text-slate-400 mt-1">Nur relevant bei Regelbesteuerung. Standardwert: 20 %</p>
                </div>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-4">Rechnungsnummern</h2>
              <div className="space-y-4">
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <label className={labelClass}>Rechnungsnummer-Präfix</label>
                    <input type="text" name="invoice_number_prefix" defaultValue={eeg.invoice_number_prefix || "INV"} placeholder="INV" className={inputClass} />
                  </div>
                  <div>
                    <label className={labelClass}>Stellen</label>
                    <input type="number" name="invoice_number_digits" min="1" max="10" defaultValue={eeg.invoice_number_digits || 5} className={inputClass} />
                    <p className="text-xs text-slate-400 mt-1">Anzahl der Ziffern in der Rechnungsnummer</p>
                  </div>
                  <div>
                    <label className={labelClass}>Startnummer</label>
                    <input type="number" name="invoice_number_start" min="1" defaultValue={eeg.invoice_number_start || 1} className={inputClass} />
                    <p className="text-xs text-slate-400 mt-1">Erste Rechnungsnummer dieser EEG</p>
                  </div>
                </div>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-4">Kundenkonto</h2>
              <div>
                <label className={labelClass}>Kundenkonto-Startnummer</label>
                <input type="number" name="kundenkonto_start" min="0" defaultValue={(eeg as any).kundenkonto_start || 0} className={inputClass} />
                <p className="text-xs text-slate-400 mt-1">
                  Erste vorgeschlagene Kundenkonto-Nummer dieser EEG (0 = einfache Zählung). Gilt nur für diese
                  Energiegemeinschaft — bei mehreren EEGs selbst unterschiedliche Startwerte vergeben, um
                  Überlappungen zu vermeiden.
                </p>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Rechnungstexte</h2>
              <p className="text-xs text-slate-500">
                Text vor/nach Positionen und Fußzeile werden im Tab{" "}
                <a href={`/eegs/${eegId}/settings?tab=rechnungsdesign`} className="text-blue-600 hover:underline">
                  Rechnungsdesign
                </a>{" "}
                bearbeitet (dort mit Live-Vorschau).
              </p>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Zahlungshinweis</h2>
              <p className="text-xs text-slate-500 mb-4">Steuert den Absatz auf der Rechnung (und, sofern nicht "Kein Zahlungshinweis", auch die "Auszahlung"-Zeile auf der Gutschrift), der beschreibt, wie der Betrag beglichen wird.</p>
              <div className="space-y-3">
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="invoice_payment_notice_mode"
                    value="sepa_lastschrift"
                    defaultChecked={!eeg.invoice_payment_notice_mode || eeg.invoice_payment_notice_mode === "sepa_lastschrift"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">SEPA-Lastschrift</p>
                    <p className="text-xs text-slate-500 mt-0.5">Rechnung weist darauf hin, dass der Betrag automatisch per Lastschrift eingezogen wird (Standard).</p>
                  </div>
                </label>
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="invoice_payment_notice_mode"
                    value="ueberweisung"
                    defaultChecked={eeg.invoice_payment_notice_mode === "ueberweisung"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Überweisungshinweis</p>
                    <p className="text-xs text-slate-500 mt-0.5">Rechnung zeigt stattdessen die IBAN (und BIC) der Energiegemeinschaft für eine manuelle Überweisung durch das Mitglied.</p>
                  </div>
                </label>
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="invoice_payment_notice_mode"
                    value="custom"
                    defaultChecked={eeg.invoice_payment_notice_mode === "custom"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Individueller Text</p>
                    <p className="text-xs text-slate-500 mt-0.5">Frei formulierbarer Text (siehe Feld unten) statt der automatisch generierten Formulierung.</p>
                  </div>
                </label>
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="invoice_payment_notice_mode"
                    value="none"
                    defaultChecked={eeg.invoice_payment_notice_mode === "none"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Kein Zahlungshinweis</p>
                    <p className="text-xs text-slate-500 mt-0.5">Der Abschnitt entfällt komplett auf Rechnung und in der E-Mail.</p>
                  </div>
                </label>
              </div>
              <div className="mt-4">
                <label className={labelClass}>Individueller Text (nur bei Auswahl "Individueller Text" oben verwendet)</label>
                <textarea
                  name="invoice_payment_notice_text"
                  rows={3}
                  defaultValue={(eeg as any).invoice_payment_notice_text || ""}
                  placeholder="Der Rechnungsbetrag von {betrag} wird bis {datum} auf das Konto {eeg_iban} überwiesen."
                  className={inputClass}
                />
                <p className="text-xs text-slate-500 mt-1.5">
                  Platzhalter: <code className="bg-slate-100 px-1 rounded">{"{betrag}"}</code>{" "}
                  <code className="bg-slate-100 px-1 rounded">{"{iban}"}</code> (Mitglied){" "}
                  <code className="bg-slate-100 px-1 rounded">{"{eeg_iban}"}</code>{" "}
                  <code className="bg-slate-100 px-1 rounded">{"{eeg_bic}"}</code>{" "}
                  <code className="bg-slate-100 px-1 rounded">{"{datum}"}</code>
                </p>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Fixgebühren-Abrechnung</h2>
              <p className="text-xs text-slate-500 mb-4">Steuert, wie Fixgebühr, Teilnahmegebühr und Zählpunktsgebühr bei Abrechnungsläufen über mehrere Monate berechnet werden.</p>
              <div className="space-y-3">
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="fee_billing_mode"
                    value="per_month"
                    defaultChecked={!eeg.fee_billing_mode || eeg.fee_billing_mode === "per_month"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Pro Monat</p>
                    <p className="text-xs text-slate-500 mt-0.5">Gebühren werden je angefangenem Kalendermonat des Abrechnungszeitraums berechnet — eine Quartalsabrechnung enthält 3 Monatsgebühren (Standard).</p>
                  </div>
                </label>
                <label className="flex items-start gap-3 p-3 rounded-lg border border-slate-200 cursor-pointer has-[:checked]:border-blue-500 has-[:checked]:bg-blue-50">
                  <input
                    type="radio"
                    name="fee_billing_mode"
                    value="per_invoice"
                    defaultChecked={eeg.fee_billing_mode === "per_invoice"}
                    className="mt-0.5 h-4 w-4 border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <div>
                    <p className="text-sm font-medium text-slate-800">Pro Abrechnungslauf</p>
                    <p className="text-xs text-slate-500 mt-0.5">Gebühren werden genau einmal pro Abrechnungslauf berechnet, unabhängig von der Länge des Zeitraums.</p>
                  </div>
                </label>
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Mindestbetrag je Rechnung</h2>
              <p className="text-xs text-slate-500 mb-4">
                Ein Mitglied wird erst abgerechnet, wenn sein Bruttosaldo seit der letzten Rechnung (Bezug minus Einspeisung, inklusive Gebühren) diesen Betrag erreicht. Das Mitgliederportal zeigt im Tab „Rechnungen“ den bisher offenen Betrag und den Fortschritt bis zur Schwelle. Bei 0 € ist die Anzeige aus. Die Auswahl der Mitglieder im Abrechnungslauf bleibt Ihre Entscheidung.
              </p>
              <div className="w-48">
                <label className={labelClass}>Mindestbetrag (€)</label>
                <input
                  type="number"
                  name="min_invoice_amount_eur"
                  step="0.01"
                  min="0"
                  defaultValue={eeg.min_invoice_amount_eur ?? 0}
                  className={inputClass}
                />
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Erzeugung/Verbrauch-Warnung</h2>
              <p className="text-xs text-slate-500 mb-4">
                Bei einem vollständigen Abrechnungslauf (alle Mitglieder, Bezug &amp; Einspeisung) wird gewarnt, wenn die Summe aus Bezug und die Summe aus Einspeisung stärker als dieser Toleranzwert voneinander abweichen — ein Hinweis auf fehlende Messdaten oder eine fehlerhafte NB-Zuteilung. Die Warnung blockiert die Abrechnung nicht.
              </p>
              <div className="w-48">
                <label className={labelClass}>Toleranz (‰)</label>
                <input
                  type="number"
                  name="energy_imbalance_threshold_promille"
                  step="0.1"
                  min="0"
                  defaultValue={(eeg as any).energy_imbalance_threshold_promille ?? 1}
                  className={inputClass}
                />
              </div>
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Gutschriften (Produzenten)</h2>
              <p className="text-xs text-slate-500 mb-4">
                Wenn aktiviert, erhalten reine Produzenten ein separates Gutschrift-PDF.
              </p>
              <div className="space-y-4">
                <div className="flex items-center gap-3">
                  <input
                    type="checkbox"
                    id="generate_credit_notes"
                    name="generate_credit_notes"
                    defaultChecked={eeg.generate_credit_notes}
                    className="h-4 w-4 rounded border-slate-300 text-blue-700 focus:ring-blue-500"
                  />
                  <label htmlFor="generate_credit_notes" className="text-sm font-medium text-slate-700">
                    Gutschriften für Produzenten generieren
                  </label>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <label className={labelClass}>Gutschrift-Präfix</label>
                    <input type="text" name="credit_note_number_prefix" defaultValue={eeg.credit_note_number_prefix || "GS"} placeholder="GS" className={inputClass} />
                  </div>
                  <div>
                    <label className={labelClass}>Stellen</label>
                    <input type="number" name="credit_note_number_digits" min="1" max="10" defaultValue={eeg.credit_note_number_digits || 5} className={inputClass} />
                  </div>
                </div>
              </div>
            </div>
          </>
        )}

        {/* ── TAB: RECHNUNGSDESIGN ───────────────────────────────── */}
        {activeTab === "rechnungsdesign" && (
          <InvoiceDesignPreview
            eegId={eegId}
            initialDesign={(eeg as any).invoice_design || "standard"}
            initialAccentColor={(eeg as any).invoice_accent_color || "#c9b89a"}
            initialLogoLeft={(eeg as any).invoice_logo_left !== false}
            initialFontFamily={(eeg as any).invoice_font_family || "dejavu"}
            initialFontSize={(eeg as any).invoice_font_size || 10}
            initialRowSpacing={(eeg as any).invoice_row_spacing || 1.0}
            initialFooterText={eeg.invoice_footer_text || ""}
            initialFooterMode={(eeg as any).invoice_footer_mode || "inline"}
            initialPreText={eeg.invoice_pre_text || ""}
            initialPostText={eeg.invoice_post_text || ""}
            initialLabelZeitraumVon={(eeg as any).invoice_energy_label_zeitraum_von || "Zeitraum von"}
            initialLabelZeitraumBis={(eeg as any).invoice_energy_label_zeitraum_bis || "Zeitraum bis"}
            initialLabelGesamtverbrauch={(eeg as any).invoice_energy_label_gesamtverbrauch || "Gesamtverbrauch kWh"}
            initialLabelNetzbezug={(eeg as any).invoice_energy_label_netzbezug || "Netzbezug kWh"}
            initialLabelCommunityVerbrauch={(eeg as any).invoice_energy_label_community_verbrauch || "Community-Verbrauch kWh"}
            initialLabelGesamteinspeisung={(eeg as any).invoice_energy_label_gesamteinspeisung || "Gesamteinspeisung kWh"}
            initialLabelAbnahmeEnergiegemeinschaft={(eeg as any).invoice_energy_label_abnahme_energiegemeinschaft || "Abnahme durch Energiegemeinschaft kWh"}
            initialLabelResteinspeisung={(eeg as any).invoice_energy_label_resteinspeisung || "Resteinspeisung kWh"}
            initialShowMonthlyBreakdown={(eeg as any).invoice_show_monthly_breakdown !== false}
            initialLogoScale={(eeg as any).invoice_logo_scale || 1.0}
            initialAlwaysShowZaehlpunkt={(eeg as any).invoice_always_show_zaehlpunkt === true}
            initialCompactKuAmount={(eeg as any).invoice_compact_ku_amount === true}
            isKleinunternehmer={!eeg.use_vat}
            initialChartType={(eeg as any).invoice_chart_type || "absolute"}
            initialChartTitle={(eeg as any).invoice_chart_title || ""}
            initialChartColorCommunityBezug={(eeg as any).invoice_chart_color_community_bezug || "#22c55e"}
            initialChartColorNetzbezug={(eeg as any).invoice_chart_color_netzbezug || "#f59e0b"}
            initialChartColorCommunityEinspeisung={(eeg as any).invoice_chart_color_community_einspeisung || "#22c55e"}
            initialChartColorResteinspeisung={(eeg as any).invoice_chart_color_resteinspeisung || "#3b82f6"}
            initialChartLabelCommunity={(eeg as any).invoice_chart_label_community || ""}
            initialChartLabelCommunityBezug={(eeg as any).invoice_chart_label_community_bezug || ""}
            initialChartLabelCommunityEinspeisung={(eeg as any).invoice_chart_label_community_einspeisung || ""}
            initialChartLabelNetzbezug={(eeg as any).invoice_chart_label_netzbezug || ""}
            initialChartLabelResteinspeisung={(eeg as any).invoice_chart_label_resteinspeisung || ""}
            initialChartLabelBezug={(eeg as any).invoice_chart_label_bezug || ""}
            initialChartLabelEinspeisung={(eeg as any).invoice_chart_label_einspeisung || ""}
          />
        )}

        {/* ── TAB: RECHNUNGS-E-MAIL ──────────────────────────────── */}
        {activeTab === "email" && (
          <InvoiceEmailTextFields
            initialSubject={(eeg as any).invoice_email_subject || ""}
            initialBody={(eeg as any).invoice_email_body || ""}
          />
        )}

        {/* ── TAB: SEPA ──────────────────────────────────────────── */}
        {activeTab === "sepa" && (
          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">SEPA Bankverbindung</h2>
            <p className="text-xs text-slate-500 mb-4">
              Für die Erzeugung von pain.001 (Gutschriften) und pain.008 (Lastschriften) Zahlungsdateien.
            </p>
            <div className="space-y-4">
              <div>
                <label className={labelClass}>IBAN der Gemeinschaft</label>
                <ValidatedInput
                  name="iban"
                  defaultValue={eeg.iban || ""}
                  placeholder="AT12 3456 7890 1234 5678"
                  validatorName="iban"
                  inputClassName={inputClass}
                />
              </div>
              <div>
                <label className={labelClass}>BIC (optional)</label>
                <ValidatedInput
                  name="bic"
                  defaultValue={eeg.bic || ""}
                  placeholder="RLNWATWWXXX"
                  validatorName="bic"
                  inputClassName={inputClass}
                />
              </div>
              <div>
                <label className={labelClass}>SEPA Gläubiger-ID</label>
                <ValidatedInput
                  name="sepa_creditor_id"
                  defaultValue={eeg.sepa_creditor_id || ""}
                  placeholder="AT00ZZZ00000000001"
                  validatorName="sepa_creditor_id"
                  inputClassName={inputClass}
                />
                <p className="text-xs text-slate-400 mt-1">
                  Erforderlich für pain.008 (Lastschriften). Ausgestellt von der Hausbank.
                </p>
              </div>
              <div>
                <label className={labelClass}>Voranmeldungsfrist (Tage)</label>
                <input
                  type="number"
                  name="sepa_pre_notification_days"
                  defaultValue={eeg.sepa_pre_notification_days ?? 14}
                  min={1}
                  max={90}
                  className={inputClass}
                />
                <p className="text-xs text-slate-400 mt-1">
                  Tage zwischen Rechnungsdatum und frühestem SEPA-Einzug (SEPA-Regelwerk: mind. 14 Tage).
                  Erscheint als „Der Betrag wird frühestens am XX fällig" auf der Rechnung.
                </p>
              </div>
            </div>
          </div>
        )}

        {/* ── TAB: EDA ───────────────────────────────────────────── */}
        {activeTab === "eda" && (
          <>
          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">EDA Kommunikation</h2>
            <p className="text-xs text-slate-500 mb-4">
              Österreichische Marktkommunikation (MaKo) — Elektronischer Datenaustausch mit dem Netzbetreiber.
            </p>
            <div className="space-y-4">
              <div>
                <label className={labelClass}>Gemeinschafts-ID (ECID)</label>
                <input type="text" name="gemeinschaft_id" defaultValue={eeg.gemeinschaft_id || ""} placeholder="AT00200000000RC1059700000000XXXXX" className={inputClass} />
                <p className="text-xs text-slate-400 mt-1">
                  Lange EC-Nummer (ECID) der Energiegemeinschaft — wird im XML-Body aller EDA-Nachrichten verwendet.
                </p>
              </div>
              <div>
                <label className={labelClass}>Marktpartner-ID (kurze EC-Nummer)</label>
                <input type="text" name="eda_marktpartner_id" defaultValue={eeg.eda_marktpartner_id || ""} placeholder="RC..." className={inputClass} />
                <p className="text-xs text-slate-400 mt-1">
                  Kurze EC-Nummer für SMTP-Routing und als Absender in EDA-Nachrichten.
                </p>
              </div>
              <div>
                <label className={labelClass}>Netzbetreiber-ID (EC-Nummer des Netzbetreibers)</label>
                <input type="text" name="eda_netzbetreiber_id" defaultValue={eeg.eda_netzbetreiber_id || ""} placeholder="AT..." className={inputClass} />
                <p className="text-xs text-slate-400 mt-1">
                  An diese Adresse werden EDA-Nachrichten gesendet.
                </p>
              </div>
              <div>
                <label className={labelClass}>EDA Umstellungsdatum</label>
                <input
                  type="date"
                  name="eda_transition_date"
                  defaultValue={eeg.eda_transition_date ? eeg.eda_transition_date.substring(0, 10) : ""}
                  className={inputClass}
                />
                <p className="text-xs text-slate-400 mt-1">
                  Ab diesem Datum ersetzt der EDA-E-Mail-Empfang den manuellen XLSX-Import (optional).
                </p>
              </div>
              <div>
                <label className={labelClass}>Verteilungsmodell</label>
                <select name="eda_dis_model" defaultValue={eeg.eda_dis_model || "D"} className={inputClass}>
                  <option value="D">D — Dynamisch</option>
                  <option value="S">S — Statisch</option>
                </select>
                <p className="text-xs text-slate-400 mt-1">
                  Wird vorab für die gesamte Gemeinschaft festgelegt und in Anmeldung sowie Teilnahmefaktor-Änderungen an den Netzbetreiber übermittelt.
                </p>
              </div>
              {edaTransport.selectable.length > 0 && (
                <div>
                  <label className={labelClass}>Übertragungsweg der EDA-Nachrichten</label>
                  <select name="eda_transport" defaultValue={edaTransport.transport} className={inputClass}>
                    <option value="MAIL">E-Mail (edanet-Gateway, Standard)</option>
                    <option value="PONTON">PONTON X/P Messenger</option>
                  </select>
                  <p className="text-xs text-slate-400 mt-1">
                    Nur umstellen, wenn der PONTON X/P Messenger eingerichtet ist und die Marktpartner-ID dieser EEG dort als lokaler Partner hinterlegt wurde.
                    Das Postfach unten wird dann für diese EEG nicht mehr abgefragt, ausgehende Nachrichten gehen über den Messenger.
                  </p>
                </div>
              )}
              {edaShareType.selectable.length > 0 && (
                <div>
                  <label className={labelClass}>Gemeinschaftsart gegenüber dem Netzbetreiber (ECType)</label>
                  <select name="eda_share_type" defaultValue={edaShareType.share_type} className={inputClass}>
                    <option value="">Automatisch ({edaShareType.effective || "RC_R"})</option>
                    <option value="RC_R">RC_R — regionale Energiegemeinschaft</option>
                    <option value="RC_L">RC_L — lokale Energiegemeinschaft</option>
                  </select>
                  <p className="text-xs text-slate-400 mt-1">
                    Wird in der Teilnahmefaktor-Änderung als ECType gesendet. Standard ist RC_R; nur ändern, wenn der Netzbetreiber die Gemeinschaft als lokal führt.
                  </p>
                </div>
              )}
            </div>
          </div>

          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">EDA Postfach (IMAP)</h2>
            <p className="text-xs text-slate-500 mb-4">
              edanet.at Postfach zum Empfang eingehender EDA-Nachrichten (Bestätigungen, Energiedaten).
              Passwort leer lassen um das bestehende beizubehalten.
            </p>
            <div className="space-y-4">
              <div>
                <label className={labelClass}>IMAP Host:Port</label>
                <input type="text" name="eda_imap_host" defaultValue={(eeg as any).eda_imap_host || ""} placeholder="mail.edanet.at:993" className={inputClass} />
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className={labelClass}>Benutzername</label>
                  <input type="text" name="eda_imap_user" defaultValue={(eeg as any).eda_imap_user || ""} placeholder="rc105970" className={inputClass} />
                </div>
                <div>
                  <label className={labelClass}>Passwort</label>
                  <input type="password" name="eda_imap_password" placeholder={eeg.has_eda_imap_password ? "••••••••  (gesetzt — leer lassen zum Beibehalten)" : "kein Passwort gesetzt"} className={inputClass} autoComplete="new-password" />
                </div>
              </div>
            </div>
          </div>

          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">EDA Ausgang (SMTP)</h2>
            <p className="text-xs text-slate-500 mb-4">
              edanet.at Postfach zum Versand ausgehender EDA-Nachrichten (Anmeldungen, Anforderungen).
              Passwort leer lassen um das bestehende beizubehalten.
            </p>
            <div className="space-y-4">
              <div>
                <label className={labelClass}>SMTP Host:Port</label>
                <input type="text" name="eda_smtp_host" defaultValue={(eeg as any).eda_smtp_host || ""} placeholder="mail.edanet.at:465" className={inputClass} />
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className={labelClass}>Benutzername</label>
                  <input type="text" name="eda_smtp_user" defaultValue={(eeg as any).eda_smtp_user || ""} placeholder="rc105970" className={inputClass} />
                </div>
                <div>
                  <label className={labelClass}>Passwort</label>
                  <input type="password" name="eda_smtp_password" placeholder={eeg.has_eda_smtp_password ? "••••••••  (gesetzt — leer lassen zum Beibehalten)" : "kein Passwort gesetzt"} className={inputClass} autoComplete="new-password" />
                </div>
              </div>
              <div>
                <label className={labelClass}>Absender-Adresse (From)</label>
                <input type="text" name="eda_smtp_from" defaultValue={(eeg as any).eda_smtp_from || ""} placeholder="rc105970@edanet.at" className={inputClass} />
              </div>
            </div>
          </div>
          </>
        )}

        {/* ── TAB: ONBOARDING ────────────────────────────────────── */}
        {activeTab === "onboarding" && (
          <>
          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">Vertragstext (Beitrittserklärung)</h2>
            <p className="text-xs text-slate-500 mb-4">
              Dieser Text wird neuen Mitgliedern im Onboarding-Formular zur Unterzeichnung vorgelegt.
              Verfügbare Platzhalter: <code className="bg-slate-100 px-1 rounded">{"{iban}"}</code> (IBAN des Antragstellers),{" "}
              <code className="bg-slate-100 px-1 rounded">{"{datum}"}</code> (heutiges Datum).
              Wenn leer, wird ein Standard-Vertragstext verwendet.
            </p>
            <textarea
              name="onboarding_contract_text"
              rows={18}
              defaultValue={eeg.onboarding_contract_text || ""}
              placeholder={`BEITRITTSERKLÄRUNG ZUR ENERGIEGEMEINSCHAFT\n\nHiermit erkläre ich/wir den Beitritt zur Energiegemeinschaft ...\n\nKontoverbindung: IBAN: {iban}\n\nDatum: {datum}`}
              className={`${inputClass} font-mono text-xs`}
            />

            <div className="mt-6 pt-6 border-t border-slate-200">
              <h2 className="text-base font-semibold text-slate-900 mb-1">
                Auswahlmöglichkeiten &quot;Wie sind Sie auf uns aufmerksam geworden?&quot;
              </h2>
              <p className="text-xs text-slate-500 mb-4">
                Eine Option pro Zeile. Wird als optionale Auswahl im öffentlichen Antragsformular angezeigt
                (zusätzlich zu &quot;Sonstiges&quot; mit Freitext, das immer verfügbar ist).
              </p>
              <textarea
                name="referral_options"
                rows={4}
                defaultValue={(eeg.referral_options || []).join("\n")}
                placeholder={"Empfehlung von einem Mitglied\nInternet\nZeitung"}
                className={inputClass}
              />
            </div>
          </div>
          <div className="bg-white rounded-xl border border-slate-200 p-6 mt-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">Beitritts-Erinnerungen</h2>
            <p className="text-xs text-slate-500 mb-4">
              Erinnert Antragsteller nach 72 Stunden per E-Mail, ihren Beitritt abzuschließen (offene Anmeldung beim
              Netzbetreiber bzw. abgebrochenes Antragsformular). Deaktivieren, wenn Mitglieder extern bestätigt werden
              und keine Erinnerungen erhalten sollen.
            </p>
            <div className="flex items-center gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
              <input
                type="checkbox"
                name="onboarding_reminder_enabled"
                id="onboarding_reminder_enabled"
                defaultChecked={eeg.onboarding_reminder_enabled !== false}
                className="h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
              />
              <label htmlFor="onboarding_reminder_enabled" className="text-sm font-medium text-slate-700 cursor-pointer">
                72h-Beitritts-Erinnerungen senden
              </label>
            </div>
          </div>
          </>
        )}

        {/* ── TAB: AUTO-ABRECHNUNG ──────────────────────────────── */}
        {activeTab === "abrechnung" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-5">
              <div>
                <h2 className="text-base font-semibold text-slate-900 mb-1">Automatische Abrechnung</h2>
                <p className="text-sm text-slate-500">
                  Erstellt automatisch einen Abrechnungsentwurf an einem festgelegten Tag des Monats.
                  Der Entwurf bleibt im Status <strong>Entwurf</strong> — Sie erhalten eine E-Mail zur manuellen Prüfung und Freigabe.
                </p>
              </div>

              <div className="flex items-center gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
                <input
                  type="checkbox"
                  name="auto_billing_enabled"
                  id="auto_billing_enabled"
                  defaultChecked={!!eeg.auto_billing_enabled}
                  className="h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
                <label htmlFor="auto_billing_enabled" className="text-sm font-medium text-slate-700 cursor-pointer">
                  Automatische Abrechnung aktivieren
                </label>
              </div>

              <div className="grid grid-cols-2 gap-4">
                <div>
                  <label className={labelClass}>Tag des Monats (1–28)</label>
                  <select
                    name="auto_billing_day_of_month"
                    defaultValue={eeg.auto_billing_day_of_month ?? 5}
                    className={inputClass}
                  >
                    {Array.from({ length: 28 }, (_, i) => i + 1).map((d) => (
                      <option key={d} value={d}>{d}.</option>
                    ))}
                  </select>
                  <p className="text-xs text-slate-400 mt-1">
                    An diesem Tag wird geprüft ob ein neuer Abrechnungslauf erstellt werden soll.
                  </p>
                </div>
                <div>
                  <label className={labelClass}>Abrechnungsperiode</label>
                  <select
                    name="auto_billing_period"
                    defaultValue={eeg.auto_billing_period || "monthly"}
                    className={inputClass}
                  >
                    <option value="monthly">Monatlich (Vormonat)</option>
                    <option value="quarterly">Quartalsweise (Vorquartal)</option>
                  </select>
                </div>
              </div>

              <div className="p-4 bg-amber-50 border border-amber-200 rounded-lg text-sm text-amber-800 space-y-1">
                <p className="font-medium">Hinweise:</p>
                <ul className="list-disc list-inside space-y-0.5 text-amber-700">
                  <li>Der Lauf wird <strong>nur erstellt wenn alle Readings lückenlos vorhanden sind</strong>. Bei fehlenden Daten erhalten Sie stattdessen eine Warn-E-Mail.</li>
                  <li>Voraussetzung: SMTP-Zugangsdaten müssen im Tab „System" konfiguriert sein (für E-Mail-Benachrichtigungen).</li>
                  <li>Laufzeit-Prüfung erfolgt täglich um 06:00 Uhr (Vienna-Zeit).</li>
                </ul>
              </div>

              {eeg.auto_billing_last_run_at && (
                <p className="text-xs text-slate-400">
                  Letzter automatischer Lauf: {new Date(eeg.auto_billing_last_run_at).toLocaleString("de-AT")}
                </p>
              )}
            </div>
          </>
        )}

        {/* ── TAB: LÜCKEN-ALARM ──────────────────────────────────── */}
        {activeTab === "luecken" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-5">
              <div>
                <h2 className="text-base font-semibold text-slate-900 mb-1">Datenlücken-Alarm</h2>
                <p className="text-sm text-slate-500">
                  Erkennt registrierte Zählpunkte, die über einen festgelegten Zeitraum keine Energiedaten liefern,
                  und benachrichtigt per E-Mail.
                </p>
              </div>

              <div className="flex items-center gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
                <input
                  type="checkbox"
                  name="gap_alert_enabled"
                  id="gap_alert_enabled"
                  defaultChecked={(eeg as any).gap_alert_enabled !== false}
                  className="h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
                <label htmlFor="gap_alert_enabled" className="text-sm font-medium text-slate-700 cursor-pointer">
                  Lücken-Alarm aktivieren
                </label>
              </div>

              <div className="max-w-xs">
                <label className={labelClass}>Schwellenwert (Tage)</label>
                <div className="relative">
                  <input
                    type="number"
                    name="gap_alert_threshold_days"
                    min="1"
                    max="30"
                    defaultValue={(eeg as any).gap_alert_threshold_days ?? 5}
                    className={`${inputClass} pr-14`}
                  />
                  <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">Tage</span>
                </div>
                <p className="text-xs text-slate-400 mt-1">
                  Alarm wird ausgelöst wenn ein aktiver Zählpunkt länger als N Tage kein Reading liefert (Standard: 5).
                </p>
              </div>

              <div className="p-4 bg-amber-50 border border-amber-200 rounded-lg text-sm text-amber-800 space-y-1">
                <p className="font-medium">Hinweise:</p>
                <ul className="list-disc list-inside space-y-0.5 text-amber-700">
                  <li>Nur aktive (EDA-registrierte) Zählpunkte werden geprüft — abgemeldete werden ignoriert.</li>
                  <li>Ein Alarm wird pro Zählpunkt nur einmal gesendet. Sobald wieder Readings vorhanden sind, wird der Alarm automatisch zurückgesetzt.</li>
                  <li>Voraussetzung: SMTP-Zugangsdaten müssen im Tab „System" konfiguriert sein.</li>
                  <li>Prüfung erfolgt stündlich.</li>
                </ul>
              </div>
            </div>
          </>
        )}

        {/* ── TAB: MITGLIEDERPORTAL ──────────────────────────────── */}
        {activeTab === "portal" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-5">
              <div>
                <h2 className="text-base font-semibold text-slate-900 mb-1">Mitgliederportal</h2>
                <p className="text-sm text-slate-500">
                  Steuert, welche Energiedaten Mitglieder im Self-Service-Portal sehen können.
                </p>
              </div>

              <div className="flex items-start gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
                <input
                  type="checkbox"
                  name="load_peak_portal_enabled"
                  id="load_peak_portal_enabled"
                  defaultChecked={loadPeakPortalEnabled}
                  className="mt-0.5 h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
                <div>
                  <label htmlFor="load_peak_portal_enabled" className="text-sm font-medium text-slate-700 cursor-pointer">
                    Tab „Lastspitze“ anzeigen
                  </label>
                  <p className="text-xs text-slate-500 mt-0.5">
                    Zeigt Mitgliedern mit Verbrauchs-Zählpunkt die höchste Viertelstunden-Leistung je Monat der
                    letzten 12 Monate und jede Viertelstunde eines Monats. Ab 2027 bemisst sich daran der
                    Leistungspreis im Netzentgelt (günstiger bis 10 kW, mindestens 2 kW). Ohne Preise, solange die
                    Tarifverordnung fehlt.
                  </p>
                  <label htmlFor="load_peak_info_url" className="block text-xs font-medium text-slate-700 mt-3">
                    Link „Was die Lastspitze ab 2027 bedeutet“ (optional)
                  </label>
                  <input
                    type="url"
                    name="load_peak_info_url"
                    id="load_peak_info_url"
                    maxLength={500}
                    placeholder="https://…"
                    defaultValue={loadPeakInfoUrl}
                    className={`${inputClass} mt-1`}
                  />
                  <p className="text-xs text-slate-500 mt-1">
                    Erscheint im Erklärkasten des Tabs und öffnet eine eigene Seite, die die Lastspitze erklärt. Nur
                    https-Adressen; leer lassen für keinen Link.
                  </p>
                </div>
              </div>

              <div className="flex items-start gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
                <input
                  type="checkbox"
                  name="portal_show_full_energy"
                  id="portal_show_full_energy"
                  defaultChecked={(eeg as any).portal_show_full_energy !== false}
                  className="mt-0.5 h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
                <div>
                  <label htmlFor="portal_show_full_energy" className="text-sm font-medium text-slate-700 cursor-pointer">
                    Gesamtverbrauch und Reststrom anzeigen
                  </label>
                  <p className="text-xs text-slate-500 mt-0.5">
                    Wenn aktiviert, sehen Mitglieder im Portal neben dem EEG-Anteil auch ihren Gesamtbezug,
                    Restbezug, Gesamteinspeisung und Resteinspeisung. Wenn deaktiviert, werden ausschließlich
                    die über die Energiegemeinschaft verrechneten Anteile angezeigt.
                  </p>
                </div>
              </div>

              <div className="p-4 bg-slate-50 rounded-lg border border-slate-200">
                <label htmlFor="mail_signature" className="text-sm font-medium text-slate-700">
                  Grußformel der Portal-Mails
                </label>
                <input
                  type="text"
                  name="mail_signature"
                  id="mail_signature"
                  maxLength={200}
                  defaultValue={mailSettings.signature}
                  placeholder={mailSettings.default_signature}
                  className={`${inputClass} mt-1`}
                />
                <p className="text-xs text-slate-500 mt-1">
                  Letzte Zeile unter „Mit freundlichen Grüßen“ in den Mails des Mitgliederportals (Login-Link,
                  IBAN-Änderung, Änderung der E-Mail-Adresse). Leer lassen für „{mailSettings.default_signature}“.
                </p>
              </div>

              <div className="flex items-start gap-3 p-4 bg-slate-50 rounded-lg border border-slate-200">
                <input
                  type="checkbox"
                  name="portal_show_community_stats"
                  id="portal_show_community_stats"
                  defaultChecked={(eeg as any).portal_show_community_stats === true}
                  className="mt-0.5 h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
                <div>
                  <label htmlFor="portal_show_community_stats" className="text-sm font-medium text-slate-700 cursor-pointer">
                    Gemeinschaftsübersicht (EEG-weite Kennzahlen) anzeigen
                  </label>
                  <p className="text-xs text-slate-500 mt-0.5">
                    Wenn aktiviert, sehen Mitglieder im Portal zusätzlich eine „Übersicht Gemeinschaft" mit
                    EEG-weiten Kennzahlen (Gesamterzeugung, Autarkiegrad, Eigenverbrauchsanteil u.&nbsp;a.) und
                    einem Vergleichsdiagramm über alle Mitglieder hinweg. Standardmäßig deaktiviert, da diese
                    Daten aggregierte Werte anderer Mitglieder offenlegen.
                  </p>
                </div>
              </div>
            </div>
          </>
        )}

        {/* ── TAB: AUSWERTUNGEN ──────────────────────────────────── */}
        {activeTab === "auswertungen" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-6">
              <div>
                <h2 className="text-base font-semibold text-slate-900 mb-1">Diagrammfarben</h2>
                <p className="text-sm text-slate-500">
                  Farben für die Diagramme auf der Auswertungen-Seite. Wirkt sich nicht auf Rechnungs-PDFs aus
                  (siehe Tab „Rechnungsdesign&quot;).
                </p>
              </div>

              <div>
                <h3 className="text-sm font-semibold text-slate-700 mb-2">Energiefluss (Hauptdiagramm)</h3>
                <div className="grid grid-cols-2 gap-3">
                  <ColorField
                    name="report_chart_color_ausgetauscht"
                    defaultValue={(eeg as any).report_chart_color_ausgetauscht || "#10b981"}
                    label="Ausgetauscht (EEG-Anteil)"
                  />
                  <ColorField
                    name="report_chart_color_restbedarf"
                    defaultValue={(eeg as any).report_chart_color_restbedarf || "#fbbf24"}
                    label="Restbedarf (aus dem Netz)"
                  />
                  <ColorField
                    name="report_chart_color_einspeisung_eeg"
                    defaultValue={(eeg as any).report_chart_color_einspeisung_eeg || "#6366f1"}
                    label="Einspeisung EEG"
                  />
                  <ColorField
                    name="report_chart_color_resteinspeisung"
                    defaultValue={(eeg as any).report_chart_color_resteinspeisung || "#c4b5fd"}
                    label="Resteinspeisung"
                  />
                </div>
              </div>

              <div>
                <h3 className="text-sm font-semibold text-slate-700 mb-2">Abgerechnet — Bezug/Einspeisung &amp; Finanzen</h3>
                <div className="grid grid-cols-2 gap-3">
                  <ColorField
                    name="report_chart_color_billed_einspeisung"
                    defaultValue={(eeg as any).report_chart_color_billed_einspeisung || "#10b981"}
                    label="Einspeisung"
                  />
                  <ColorField
                    name="report_chart_color_billed_bezug"
                    defaultValue={(eeg as any).report_chart_color_billed_bezug || "#3b82f6"}
                    label="Bezug"
                  />
                  <ColorField
                    name="report_chart_color_einnahmen"
                    defaultValue={(eeg as any).report_chart_color_einnahmen || "#3b82f6"}
                    label="Einnahmen"
                  />
                  <ColorField
                    name="report_chart_color_gutschriften"
                    defaultValue={(eeg as any).report_chart_color_gutschriften || "#f59e0b"}
                    label="Gutschriften"
                  />
                </div>
              </div>

              <div>
                <h3 className="text-sm font-semibold text-slate-700 mb-2">Mitglieder — Energiemengen</h3>
                <div className="grid grid-cols-2 gap-3">
                  <ColorField
                    name="report_chart_color_member_einspeisung"
                    defaultValue={(eeg as any).report_chart_color_member_einspeisung || "#6366f1"}
                    label="Einspeisung"
                  />
                  <ColorField
                    name="report_chart_color_member_bezug"
                    defaultValue={(eeg as any).report_chart_color_member_bezug || "#10b981"}
                    label="Bezug"
                  />
                </div>
              </div>
            </div>
          </>
        )}

        {/* ── TAB: NOW-CAST ──────────────────────────────────────── */}
        {activeTab === "nowcast" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-5">
              <div>
                <h2 className="text-base font-semibold text-slate-900 mb-1">Wetterstandort</h2>
                <p className="text-sm text-slate-500">
                  Ort, dessen Wetter- und Strahlungsdaten eine Kurzfristprognose (Now-Cast) für die Gemeinschaft
                  verwendet — in der Regel die Ortsmitte der Gemeinde. In dieser Version werden die Angaben nur
                  gespeichert und nicht weitergegeben.
                </p>
              </div>

              {nowcast ? (
                <>
                  <div className="grid grid-cols-2 gap-4">
                    <div>
                      <label className={labelClass} htmlFor="wetter_lat">Breite (°N)</label>
                      <input
                        type="text"
                        inputMode="decimal"
                        id="wetter_lat"
                        name="wetter_lat"
                        defaultValue={nowcast.wetter_lat == null ? "" : nowcast.wetter_lat.toFixed(2)}
                        placeholder="z. B. 48.21"
                        className={inputClass}
                      />
                    </div>
                    <div>
                      <label className={labelClass} htmlFor="wetter_lon">Länge (°O)</label>
                      <input
                        type="text"
                        inputMode="decimal"
                        id="wetter_lon"
                        name="wetter_lon"
                        defaultValue={nowcast.wetter_lon == null ? "" : nowcast.wetter_lon.toFixed(2)}
                        placeholder="z. B. 16.37"
                        className={inputClass}
                      />
                    </div>
                  </div>
                  <p className="text-xs text-slate-400">
                    Gespeichert wird auf zwei Nachkommastellen gerundet (etwa 1 km), also auf Gemeindeebene. Bitte nicht
                    die Adresse eines Mitglieds eintragen. Beide Felder leer = kein Standort.
                  </p>
                </>
              ) : (
                <p className="text-sm text-red-700">
                  Now-Cast ist in dieser Installation nicht eingeschaltet oder gerade nicht erreichbar.
                </p>
              )}
            </div>

            {nowcast && (
              <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
                <div>
                  <h2 className="text-base font-semibold text-slate-900 mb-1">Anlagen der Gemeinschaft (heute)</h2>
                  <p className="text-sm text-slate-500">
                    Summe über die heute angemeldeten Einspeise-Zählpunkte. PV-Leistung und Speicher werden je
                    Zählpunkt unter „Zählpunkt bearbeiten“ gepflegt.
                  </p>
                </div>
                <dl className="grid grid-cols-2 gap-4">
                  <Kennzahl label="PV-Zählpunkte" value={fmtZahl(nowcast.heute.pv_zaehlpunkte, 0)} />
                  <Kennzahl label="Installierte PV-Leistung" value={`${fmtZahl(nowcast.heute.pv_kwp, 2)} kWp`} />
                  <Kennzahl label="Zählpunkte mit Speicher" value={fmtZahl(nowcast.heute.speicher, 0)} />
                  <Kennzahl label="Speicherkapazität" value={`${fmtZahl(nowcast.heute.speicher_kwh, 2)} kWh`} />
                </dl>
                {nowcast.heute.ohne_kwp > 0 && (
                  <div className="p-4 bg-amber-50 border border-amber-200 rounded-lg text-sm text-amber-800">
                    Bei {fmtZahl(nowcast.heute.ohne_kwp, 0)} von {fmtZahl(nowcast.heute.pv_zaehlpunkte, 0)} PV-Zählpunkten
                    fehlt die kWp-Angabe; die Summe ist daher zu niedrig.
                  </div>
                )}
              </div>
            )}
          </>
        )}

        {/* ── TAB: SYSTEM ────────────────────────────────────────── */}
        {activeTab === "system" && (
          <>
            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">Firmenlogo</h2>
              <p className="text-xs text-slate-500 mb-4">
                Logo wird oben rechts auf Rechnungen und Gutschriften eingebettet (JPEG oder PNG, max. 4 MB).
              </p>
              <LogoUpload eegId={eegId} currentLogoPath={eeg.logo_path} />
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-6">
              <h2 className="text-base font-semibold text-slate-900 mb-1">E-Mail Versand (Rechnungen)</h2>
              <p className="text-xs text-slate-500 mb-4">
                SMTP-Zugangsdaten für den Versand von Rechnungen, Gutschriften und Kommunikations-Mails an Mitglieder.
                Passwort leer lassen um das bestehende beizubehalten.
              </p>
              <div className="space-y-4">
                <div>
                  <label className={labelClass}>SMTP Host:Port</label>
                  <input type="text" name="smtp_host" defaultValue={(eeg as any).smtp_host || ""} placeholder="smtp.resend.com:587" className={inputClass} />
                </div>
                <div>
                  <label className={labelClass}>Anmeldeverfahren</label>
                  <select name="smtp_auth_mode" defaultValue={smtpAuth.auth_mode} className={inputClass}>
                    <option value="password">Benutzername + Passwort / API-Key</option>
                    <option value="microsoft_oauth">Microsoft 365 (OAuth 2.0)</option>
                  </select>
                  <p className="text-xs text-slate-400 mt-1">
                    Microsoft 365 meldet sich mit einer eigenen App-Registrierung an (siehe unten). Das Passwort wird dann nicht verwendet.
                  </p>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <label className={labelClass}>Benutzername / Postfach</label>
                    <input type="text" name="smtp_user" defaultValue={(eeg as any).smtp_user || ""} placeholder="resend" className={inputClass} />
                  </div>
                  <div>
                    <label className={labelClass}>Passwort / API-Key</label>
                    <input type="password" name="smtp_password" placeholder={eeg.has_smtp_password ? "••••••••  (gesetzt — leer lassen zum Beibehalten)" : "kein Passwort gesetzt"} className={inputClass} autoComplete="new-password" />
                  </div>
                </div>
                <div>
                  <label className={labelClass}>Absender-Adresse (From)</label>
                  <input type="text" name="smtp_from" defaultValue={(eeg as any).smtp_from || ""} placeholder="kontakt@energiegemeinschaft.at" className={inputClass} />
                  <p className="text-xs text-slate-400 mt-1">
                    Muss mit der Domain des SMTP-Anbieters verifiziert sein.
                  </p>
                </div>

                <details open={smtpAuth.auth_mode === "microsoft_oauth"} className="rounded-lg border border-slate-200 p-4">
                  <summary className="cursor-pointer text-sm font-medium text-slate-800">Microsoft 365 (OAuth 2.0)</summary>
                  <div className="space-y-4 mt-4">
                    <p className="text-xs text-slate-500">
                      Host <code>smtp.office365.com:587</code>; als Benutzername und Absender wird das Postfach eingetragen.
                      Die App wird im eigenen Microsoft-Mandanten der Energiegemeinschaft angelegt — es ist keine Registrierung bei uns nötig.
                    </p>
                    <div className="grid grid-cols-2 gap-4">
                      <div>
                        <label className={labelClass}>Verzeichnis-ID (Mandant)</label>
                        <input type="text" name="smtp_oauth_tenant_id" defaultValue={smtpAuth.tenant_id} placeholder="00000000-0000-0000-0000-000000000000" className={inputClass} autoComplete="off" />
                      </div>
                      <div>
                        <label className={labelClass}>Anwendungs-ID (Client)</label>
                        <input type="text" name="smtp_oauth_client_id" defaultValue={smtpAuth.client_id} placeholder="00000000-0000-0000-0000-000000000000" className={inputClass} autoComplete="off" />
                      </div>
                    </div>
                    <div className="grid grid-cols-2 gap-4">
                      <div>
                        <label className={labelClass}>Client-Secret</label>
                        <input type="password" name="smtp_oauth_client_secret" placeholder={smtpAuth.has_client_secret ? "••••••••  (gesetzt — leer lassen zum Beibehalten)" : "kein Secret gesetzt"} className={inputClass} autoComplete="new-password" />
                      </div>
                      <div>
                        <label className={labelClass}>Secret läuft ab am</label>
                        <input type="date" name="smtp_oauth_secret_expires_at" defaultValue={smtpAuth.client_secret_expires_at || ""} className={inputClass} />
                        {smtpAuth.client_secret_expires_at && smtpAuth.auth_mode === "microsoft_oauth" && (() => {
                          const days = Math.ceil((new Date(smtpAuth.client_secret_expires_at + "T00:00:00Z").getTime() - Date.now()) / 86400000);
                          if (days < 0) return <p className="text-xs text-red-700 mt-1">Das Secret ist abgelaufen — der Versand schlägt fehl, bis ein neues eingetragen ist.</p>;
                          if (days <= 30) return <p className="text-xs text-amber-700 mt-1">Das Secret läuft in {days} Tag(en) ab.</p>;
                          return null;
                        })()}
                      </div>
                    </div>
                    <div className="flex items-center gap-3">
                      <button
                        type="submit"
                        formAction={testSmtpLogin}
                        className="px-4 py-2 border border-slate-300 text-slate-700 text-sm font-medium rounded-lg hover:bg-slate-50 transition-colors"
                      >
                        Verbindung testen
                      </button>
                      <span className="text-xs text-slate-400">Prüft die zuletzt gespeicherten Einstellungen (zuerst speichern).</span>
                    </div>
                    {smtpTest === "ok" && (
                      <p className="text-sm text-green-700">Anmeldung am SMTP-Server erfolgreich.</p>
                    )}
                    {smtpTest === "error" && (
                      <p className="text-sm text-red-700 break-words">Test fehlgeschlagen: {smtpTestError}</p>
                    )}
                    <details className="text-xs text-slate-600">
                      <summary className="cursor-pointer font-medium text-slate-700">Einrichtung im eigenen Microsoft-Mandanten</summary>
                      <ol className="list-decimal ml-5 mt-2 space-y-1.5">
                        <li>Im Entra-Admin-Center unter „App-Registrierungen“ eine neue App anlegen (nur dieses Verzeichnis) und unter „Zertifikate &amp; Geheimnisse“ ein Client-Secret erzeugen. Verzeichnis-ID und Anwendungs-ID stehen auf der Übersichtsseite.</li>
                        <li>Unter „API-Berechtigungen“ → „APIs, die von meiner Organisation verwendet werden“ → <em>Office 365 Exchange Online</em> → Anwendungsberechtigungen → <code>SMTP.SendAsApp</code> hinzufügen und die Administratorzustimmung erteilen.</li>
                        <li>In Exchange Online PowerShell den Dienstprinzipal registrieren und dem Postfach Zugriff geben (<code>&lt;Objekt-ID&gt;</code> = Objekt-ID der <em>Unternehmensanwendung</em> unter Entra → Unternehmensanwendungen, nicht der App-Registrierung):
                          <pre className="mt-1 p-2 bg-slate-50 border border-slate-200 rounded overflow-x-auto">{`Connect-ExchangeOnline
New-ServicePrincipal -AppId <Anwendungs-ID> -ObjectId <Objekt-ID>
Add-MailboxPermission -Identity "rechnung@beispiel.at" -User <Objekt-ID> -AccessRights FullAccess
Set-CASMailbox -Identity "rechnung@beispiel.at" -SmtpClientAuthenticationDisabled $false`}</pre>
                        </li>
                        <li>SMTP AUTH im Mandanten zulassen (in neuen Mandanten aus): im Exchange Admin Center unter Einstellungen → E-Mail-Fluss den Haken „SMTP AUTH-Protokoll für Ihre Organisation deaktivieren“ entfernen, oder per PowerShell:
                          <pre className="mt-1 p-2 bg-slate-50 border border-slate-200 rounded overflow-x-auto">{`Set-TransportConfig -SmtpClientAuthenticationDisabled $false`}</pre>
                          Zeigt <code>Get-OrganizationConfig | Format-List IsDehydrated</code> den Wert <code>True</code>, zuerst <code>Enable-OrganizationCustomization</code> ausführen, sonst wird die Änderung nicht wirksam.
                        </li>
                        <li>Hier Host <code>smtp.office365.com:587</code>, das Postfach als Benutzername und Absender, die IDs und das Secret eintragen, speichern und „Verbindung testen“ drücken. Änderungen in Exchange können einige Minuten, in Einzelfällen länger brauchen.</li>
                        <li>Typische Meldungen: <code>5.7.139 … disabled for the Tenant</code> = Schritt 4 fehlt; <code>5.7.3 Authentication unsuccessful</code> = Schritte 2 und 3 (Zustimmung, Service Principal, Postfachrecht) fehlen oder sind noch nicht wirksam; <code>AADSTS7000215</code> = Secret falsch oder abgelaufen.</li>
                      </ol>
                    </details>
                  </div>
                </details>
              </div>
            </div>
          </>
        )}

        {/* Actions — always show save button (system tab now has SMTP fields) */}
        {true && (
          <div className="flex gap-3">
            <button
              type="submit"
              className="px-6 py-2.5 bg-blue-700 text-white font-medium rounded-lg hover:bg-blue-800 transition-colors focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-2"
            >
              Einstellungen speichern
            </button>
            <Link
              href={`/eegs/${eegId}`}
              className="px-6 py-2.5 border border-slate-300 text-slate-700 font-medium rounded-lg hover:bg-slate-50 transition-colors"
            >
              Abbrechen
            </Link>
          </div>
        )}
      </form>

      {activeTab === "nowcast" && nowcast && (
        <NowcastFreigabe eegId={eegId} status={nowcastFreigabe} istAdmin={session.role === "admin"} />
      )}

      {activeTab === "portal" && portalExtensions && (
        <PortalExtensions eegId={eegId} extensions={portalExtensions} isAdmin={session.role === "admin"} />
      )}
      {activeTab === "portal" && portalExtensionsError && (
        <div className="mt-6 max-w-2xl p-4 rounded-lg bg-red-50 border border-red-200 text-sm text-red-800">
          Portal-Erweiterungen konnten nicht geladen werden. Bitte die Seite neu laden.
        </div>
      )}

      {/* Backup & Wiederherstellung — only in system tab */}
      {activeTab === "system" && (
        <>
          <BackupRestoreSection eegId={eegId} eegName={eeg.name} displayName={eeg.display_name} />

          {/* Email log link */}
          <div className="mt-8 p-6 bg-white rounded-xl border border-slate-200">
            <h3 className="text-base font-semibold text-slate-900 mb-1">E-Mail-Protokoll</h3>
            <p className="text-sm text-slate-500 mb-4">
              Liste aller versendeten und fehlgeschlagenen E-Mails (Rechnungen, Kampagnen, EDA-Benachrichtigungen, Onboarding …)
            </p>
            <Link
              href={`/eegs/${eegId}/settings/email-log`}
              className="inline-flex items-center gap-2 px-4 py-2 bg-slate-800 text-white text-sm font-medium rounded-lg hover:bg-slate-700 transition-colors"
            >
              E-Mail-Protokoll öffnen
            </Link>
          </div>

          {/* Readings debug link */}
          <div className="mt-8 p-6 bg-white rounded-xl border border-slate-200">
            <h3 className="text-base font-semibold text-slate-900 mb-1">Messwerte-Debug</h3>
            <p className="text-sm text-slate-500 mb-4">
              Rohdaten aus energy_readings inkl. OBIS-Code-Aufschlüsselung für einen einzelnen Zählpunkt einsehen (15-Minuten-Werte).
            </p>
            <Link
              href={`/eegs/${eegId}/settings/readings-debug`}
              className="inline-flex items-center gap-2 px-4 py-2 bg-slate-800 text-white text-sm font-medium rounded-lg hover:bg-slate-700 transition-colors"
            >
              Messwerte-Debug öffnen
            </Link>
          </div>

          <DeleteEEGSection eegId={eegId} eegName={eeg.name} displayName={eeg.display_name} />
        </>
      )}
    </div>
  );
}
