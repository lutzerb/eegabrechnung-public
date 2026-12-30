"use client";

import { useState, useEffect } from "react";
import dynamic from "next/dynamic";
import { useRouter } from "next/navigation";
import { resolveExtensionTab, type PortalExtensionTab } from "@/lib/portal-extensions";
import { eegDisplayName } from "@/lib/eeg-display-name";
import { buildPortalChartData, chartDecimals } from "@/lib/portal-energy-chart";
import PortalEEGSwitcher from "./PortalEEGSwitcher";

const PortalEnergyChart = dynamic(() => import("./PortalEnergyChart"), { ssr: false });
const PortalCommunityStats = dynamic(() => import("./PortalCommunityStats"), { ssr: false });
const PortalOpenBalance = dynamic(() => import("./PortalOpenBalance"), { ssr: false });

const MONTHS = ["Jan","Feb","Mär","Apr","Mai","Jun","Jul","Aug","Sep","Okt","Nov","Dez"];

// Tab „Lastspitze“ (nur, wenn die EEG ihn zeigt und das Mitglied einen Verbrauchs-Zählpunkt hat).
const PortalLoadPeak = dynamic(() => import("./PortalLoadPeak"), { ssr: false });
const PortalExtensionFrame = dynamic(() => import("./PortalExtensionFrame"), { ssr: false });
const PortalAppConnect = dynamic(() => import("./PortalAppConnect"), { ssr: false });

function fmtKwh(v: number) {
  if (v >= 100000) return new Intl.NumberFormat("de-AT", { maximumFractionDigits: 1 }).format(v / 1000) + " MWh";
  return new Intl.NumberFormat("de-AT", { maximumFractionDigits: 1 }).format(v) + " kWh";
}

function fmtEur(v: number) {
  return new Intl.NumberFormat("de-AT", { style: "currency", currency: "EUR" }).format(v);
}

function fmtDate(s: string) {
  return new Date(s).toLocaleDateString("de-AT");
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function pad(n: number) { return String(n).padStart(2, "0"); }

function maskIban(iban: string): string {
  const clean = iban.replace(/\s+/g, "");
  if (clean.length <= 8) return clean;
  return `${clean.slice(0, 4)} •••• •••• ${clean.slice(-4)}`;
}

type PeriodMode = "year" | "month" | "day" | "15min";

const MODE_LABELS: Record<PeriodMode, string> = {
  year: "Jahr", month: "Monat", day: "Tag", "15min": "15 min",
};

function chartLabel(period: string, mode: PeriodMode): string {
  if (mode === "year") return period;
  if (mode === "month") {
    const [y, m] = period.split("-");
    return `${MONTHS[parseInt(m) - 1]} ${y.slice(2)}`;
  }
  if (mode === "day") {
    const [, m, d] = period.split("-");
    return `${d}.${m}.`;
  }
  // 15min: "2025-01-15 08:15" → "08:15"
  return period.split(" ")[1] || period;
}

function formatPeriodLabel(period: string, mode: PeriodMode): string {
  if (mode === "year") return period;
  if (mode === "month") {
    const [y, m] = period.split("-");
    return `${MONTHS[parseInt(m) - 1]} ${y}`;
  }
  if (mode === "day") {
    const [y, m, d] = period.split("-");
    return `${d}.${m}.${y}`;
  }
  // 15min: "2025-01-15 08:15" → "08:15"
  return period.split(" ")[1] || period;
}

interface PortalEnergyRow {
  period: string;
  wh_total_consumption: number;
  wh_community: number;
  wh_total_generation: number;
  wh_community_gen: number;
}

interface Invoice {
  id: string;
  period_start: string;
  period_end: string;
  total_amount: number;
  total_kwh: number;
  consumption_kwh: number;
  generation_kwh: number;
  document_type: string;
  sent_at: string | null;
}

interface PortalDocument {
  id: string;
  title: string;
  description: string;
  filename: string;
  mime_type: string;
  file_size_bytes: number;
  created_at: string;
}

interface MeterPoint {
  id: string;
  zaehlpunkt: string;
  direction: string;
  status: string;
  participation_factor: number;
  anlagenname?: string;
  factor_change?: FactorChange;
  factor_change_blocked?: string;
}

interface FactorChange {
  status: "in_progress" | "failed" | "completed";
  requested_factor?: number;
  requested_at: string;
  valid_from?: string;
  reasons?: string[];
}

interface ReferralInfo {
  enabled?: boolean;
  code: string;
  share_url: string;
  bonus_eur: number;
}

interface Props {
  member: { id: string; name1: string; name2: string; email: string; mitglieds_nr: string; status: string; iban?: string };
  eeg: { id: string; name: string };
  invoices: Invoice[];
  documents: PortalDocument[];
  meterPoints: MeterPoint[];
  showFullEnergy: boolean;
  showCommunityStats: boolean;
  hasPassword: boolean;
  referral: ReferralInfo | null;
  // eegs.load_peak_portal_enabled — shows the "Lastspitze" tab. Default off.
  loadPeaksEnabled?: boolean;
  // eegs.load_peak_info_url — optional explanation link in that tab.
  loadPeakInfoUrl?: string;
  // Portal-Erweiterungen released for this member (tabs with an embedded page).
  extensions?: PortalExtensionTab[];
  // App-Schnittstelle Stufe 1: tab "App verbinden" (APP_INTERFACE_ENABLED). Default off.
  appConnectEnabled?: boolean;
}

type PortalTab =
  | "energy" | "community" | "lastspitze" | "invoices" | "downloads" | "zaehlpunkte" | "werben" | "app" | "profil"
  | `ext:${string}`;

export default function PortalDashboardClient({ member, eeg, invoices, documents, meterPoints, showFullEnergy, showCommunityStats, hasPassword, referral, loadPeaksEnabled = false, loadPeakInfoUrl = "", extensions = [], appConnectEnabled = false }: Props) {
  const [activeTab, setActiveTab] = useState<PortalTab>("energy");
  const activeExtension = activeTab.startsWith("ext:")
    ? extensions.find((x) => `ext:${x.id}` === activeTab) ?? null
    : null;
  // Gibt es die Erweiterung des aktiven Tabs nicht mehr (Liste neu geladen, Freigabe
  // geändert), zurück auf „Energie“ statt einer leeren Seite.
  const extensionIds = extensions.map((x) => x.id).join(",");
  useEffect(() => {
    setActiveTab((t) => resolveExtensionTab(t, extensionIds ? extensionIds.split(",") : [], "energy"));
  }, [extensionIds]);
  const showLoadPeak = loadPeaksEnabled && meterPoints.some(mp => mp.direction === "CONSUMPTION");
  const [linkCopied, setLinkCopied] = useState(false);
  const [codeCopied, setCodeCopied] = useState(false);
  const [currentIban, setCurrentIban] = useState(member.iban || "");
  const [editingIban, setEditingIban] = useState(false);
  const [newIban, setNewIban] = useState("");
  const [ibanConfirm, setIbanConfirm] = useState(false);
  const [ibanError, setIbanError] = useState<string | null>(null);
  const [ibanSuccess, setIbanSuccess] = useState<string | null>(null);
  const [ibanSubmitting, setIbanSubmitting] = useState(false);
  const [editingEmail, setEditingEmail] = useState(false);
  const [newEmail, setNewEmail] = useState("");
  const [emailError, setEmailError] = useState<string | null>(null);
  const [emailSuccess, setEmailSuccess] = useState<string | null>(null);
  const [emailSubmitting, setEmailSubmitting] = useState(false);
  const [hasPasswordSet, setHasPasswordSet] = useState(hasPassword);
  const [passwordHintDismissed, setPasswordHintDismissed] = useState(() => {
    if (typeof window === "undefined") return false;
    return localStorage.getItem(`portal_password_hint_dismissed_${member.id}`) === "1";
  });
  const [editingPassword, setEditingPassword] = useState(false);
  const [newPassword, setNewPassword] = useState("");
  const [passwordConfirm, setPasswordConfirm] = useState("");
  const [passwordError, setPasswordError] = useState<string | null>(null);
  const [passwordSuccess, setPasswordSuccess] = useState<string | null>(null);
  const [passwordSubmitting, setPasswordSubmitting] = useState(false);
  const [changingFactor, setChangingFactor] = useState<string | null>(null);
  // Zählpunkt-Namen (Selbstbedienung): lokal gespeicherte Änderungen überschreiben die Props
  const [mpNames, setMpNames] = useState<Record<string, string>>({});
  const [editingNameId, setEditingNameId] = useState<string | null>(null);
  const [nameDraft, setNameDraft] = useState("");
  const [nameSaving, setNameSaving] = useState(false);
  const [nameError, setNameError] = useState<string | null>(null);
  const [newFactor, setNewFactor] = useState<string>("");
  const router = useRouter();
  const [factorError, setFactorError] = useState<string | null>(null);
  const [factorSuccess, setFactorSuccess] = useState<string | null>(null);
  const [factorSubmitting, setFactorSubmitting] = useState(false);

  // Energy period state
  const [periodMode, setPeriodMode] = useState<PeriodMode>("month");
  const [navYear, setNavYear] = useState<number>(() => new Date().getFullYear());
  const [navMonth, setNavMonth] = useState<number>(() => new Date().getMonth() + 1);
  const [navDay, setNavDay] = useState<number>(() => new Date().getDate());
  const [energyRows, setEnergyRows] = useState<PortalEnergyRow[]>([]);
  const [energyLoading, setEnergyLoading] = useState(true);
  const [energyError, setEnergyError] = useState<string | null>(null);
  const [includeL3, setIncludeL3] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setEnergyLoading(true);
    setEnergyError(null);

    let from: string, to: string, granularity: string;

    if (periodMode === "year") {
      from = "2000-01-01";
      to = "2100-01-01";
      granularity = "year";
    } else if (periodMode === "month") {
      from = `${navYear}-01-01`;
      to = `${navYear + 1}-01-01`;
      granularity = "month";
    } else if (periodMode === "day") {
      const nextMonth = navMonth === 12 ? 1 : navMonth + 1;
      const nextYear = navMonth === 12 ? navYear + 1 : navYear;
      from = `${navYear}-${pad(navMonth)}-01`;
      to = `${nextYear}-${pad(nextMonth)}-01`;
      granularity = "day";
    } else {
      // 15min
      const nextDate = new Date(navYear, navMonth - 1, navDay + 1);
      from = `${navYear}-${pad(navMonth)}-${pad(navDay)}`;
      to = `${nextDate.getFullYear()}-${pad(nextDate.getMonth() + 1)}-${pad(nextDate.getDate())}`;
      granularity = "15min";
    }

    fetch(`/api/portal/energy?from=${from}&to=${to}&granularity=${granularity}${includeL3 ? "&include_l3=true" : ""}`)
      .then(r => r.json())
      .then(data => {
        if (!cancelled) {
          setEnergyRows(Array.isArray(data) ? data : []);
          setEnergyLoading(false);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setEnergyError("Fehler beim Laden der Energiedaten.");
          setEnergyLoading(false);
        }
      });

    return () => { cancelled = true; };
  }, [periodMode, navYear, navMonth, navDay, includeL3]);

  function navPrev() {
    if (periodMode === "month") {
      setNavYear(y => y - 1);
    } else if (periodMode === "day") {
      if (navMonth === 1) { setNavYear(y => y - 1); setNavMonth(12); }
      else setNavMonth(m => m - 1);
    } else if (periodMode === "15min") {
      const d = new Date(navYear, navMonth - 1, navDay - 1);
      setNavYear(d.getFullYear()); setNavMonth(d.getMonth() + 1); setNavDay(d.getDate());
    }
  }

  function navNext() {
    if (periodMode === "month") {
      setNavYear(y => y + 1);
    } else if (periodMode === "day") {
      if (navMonth === 12) { setNavYear(y => y + 1); setNavMonth(1); }
      else setNavMonth(m => m + 1);
    } else if (periodMode === "15min") {
      const d = new Date(navYear, navMonth - 1, navDay + 1);
      setNavYear(d.getFullYear()); setNavMonth(d.getMonth() + 1); setNavDay(d.getDate());
    }
  }

  function navLabel(): string {
    if (periodMode === "year") return "Alle Jahre";
    if (periodMode === "month") return String(navYear);
    if (periodMode === "day") return `${MONTHS[navMonth - 1]} ${navYear}`;
    return `${pad(navDay)}.${pad(navMonth)}.${navYear}`;
  }

  const memberName = [member.name1, member.name2].filter(Boolean).join(" ");
  const hasGeneration = energyRows.some(r => r.wh_total_generation > 0);

  // Fork (Patch 0062): ungerundete Werte an die Grafik, gerundet wird nur in der Anzeige.
  const chartData = buildPortalChartData(energyRows, showFullEnergy, (p) => chartLabel(p, periodMode));

  async function downloadPDF(invoiceId: string) {
    const res = await fetch(`/api/portal/invoices/${invoiceId}/pdf`);
    if (!res.ok) return;
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    window.open(url, "_blank");
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  }

  async function downloadDocument(docId: string, filename: string) {
    const res = await fetch(`/api/portal/documents/${docId}`);
    if (!res.ok) return;
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
  }

  async function handleLogout() {
    await fetch("/api/portal/logout", { method: "POST" });
    window.location.href = "/portal";
  }

  async function handleSaveMeterPointName(meterPointId: string) {
    setNameSaving(true);
    setNameError(null);
    try {
      const res = await fetch("/api/portal/meter-point-name", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ meter_point_id: meterPointId, anlagenname: nameDraft.trim() }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setNameError((data as { error?: string }).error || "Speichern fehlgeschlagen.");
      } else {
        setMpNames((prev) => ({ ...prev, [meterPointId]: (data as { anlagenname?: string }).anlagenname ?? nameDraft.trim() }));
        setEditingNameId(null);
      }
    } catch {
      setNameError("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    } finally {
      setNameSaving(false);
    }
  }

  async function handleChangeFactor(zaehlpunkt: string) {
    const factor = parseFloat(newFactor);
    if (isNaN(factor) || factor < 1 || factor > 100) {
      setFactorError("Bitte einen Wert zwischen 1 und 100 eingeben.");
      return;
    }
    setFactorSubmitting(true);
    setFactorError(null);
    setFactorSuccess(null);
    try {
      const res = await fetch("/api/portal/change-factor", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ zaehlpunkt, participation_factor: factor }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setFactorError((data as { error?: string }).error || "Fehler beim Senden der Anfrage.");
      } else {
        setFactorSuccess(`Änderungsantrag eingereicht. Der neue Teilnahmefaktor von ${factor}% wird ab morgen aktiv, sobald der Netzbetreiber bestätigt.`);
        setChangingFactor(null);
        setNewFactor("");
        router.refresh(); // Status des Antrags aus der API nachladen
      }
    } catch {
      setFactorError("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    } finally {
      setFactorSubmitting(false);
    }
  }

  async function handleChangeIban() {
    if (!ibanConfirm) {
      setIbanError("Bitte bestätigen Sie das SEPA-Mandat mit der neuen IBAN.");
      return;
    }
    setIbanSubmitting(true);
    setIbanError(null);
    setIbanSuccess(null);
    try {
      const res = await fetch("/api/portal/sepa-mandate", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ iban: newIban.trim(), confirm: true }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setIbanError((data as { error?: string }).error || "Fehler beim Speichern der neuen IBAN.");
      } else {
        setCurrentIban((data as { iban?: string }).iban || newIban.trim());
        setIbanSuccess("Neue IBAN gespeichert und SEPA-Mandat bestätigt. Das bisherige Mandat wurde archiviert.");
        setEditingIban(false);
        setNewIban("");
        setIbanConfirm(false);
      }
    } catch {
      setIbanError("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    } finally {
      setIbanSubmitting(false);
    }
  }

  async function handleChangeEmail() {
    setEmailSubmitting(true);
    setEmailError(null);
    setEmailSuccess(null);
    try {
      const res = await fetch("/api/portal/email-change", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email: newEmail.trim() }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setEmailError((data as { error?: string }).error || "Fehler beim Ändern der E-Mail-Adresse.");
      } else {
        setEmailSuccess(
          `Bestätigungslink wurde an ${(data as { new_email?: string }).new_email || newEmail.trim()} gesendet. Bitte prüfen Sie Ihr Postfach und bestätigen Sie den Link, damit die Änderung wirksam wird.`
        );
        setEditingEmail(false);
        setNewEmail("");
      }
    } catch {
      setEmailError("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    } finally {
      setEmailSubmitting(false);
    }
  }

  async function handleSetPassword() {
    if (newPassword.length < 8) {
      setPasswordError("Das Passwort muss mindestens 8 Zeichen lang sein.");
      return;
    }
    if (newPassword !== passwordConfirm) {
      setPasswordError("Die Passwörter stimmen nicht überein.");
      return;
    }
    setPasswordSubmitting(true);
    setPasswordError(null);
    setPasswordSuccess(null);
    try {
      const res = await fetch("/api/portal/set-password", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: newPassword }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setPasswordError((data as { error?: string }).error || "Fehler beim Speichern des Passworts.");
      } else {
        setHasPasswordSet(true);
        setPasswordSuccess("Passwort gespeichert. Sie können sich damit ab sofort auch ohne Magic Link anmelden.");
        setEditingPassword(false);
        setNewPassword("");
        setPasswordConfirm("");
      }
    } catch {
      setPasswordError("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    } finally {
      setPasswordSubmitting(false);
    }
  }

  function openPasswordSetup() {
    setActiveTab("profil");
    setEditingPassword(true);
    setNewPassword("");
    setPasswordConfirm("");
    setPasswordError(null);
    setPasswordSuccess(null);
  }

  function dismissPasswordHint() {
    localStorage.setItem(`portal_password_hint_dismissed_${member.id}`, "1");
    setPasswordHintDismissed(true);
  }

  return (
    <div className="min-h-screen bg-slate-50">
      {/* Header */}
      <header className="bg-white border-b border-slate-200 px-4 sm:px-8 py-4">
        <div className="max-w-6xl mx-auto flex items-center justify-between gap-4">
          <div>
            <h1 className="text-lg font-bold text-slate-900">{memberName}</h1>
            {member.mitglieds_nr && (
              <p className="text-xs text-slate-400 font-mono">Mitgl.-Nr. {member.mitglieds_nr}</p>
            )}
          </div>
          <div className="flex-1 flex justify-center">
            <PortalEEGSwitcher currentId={eeg.id} currentName={eegDisplayName(eeg)} />
          </div>
          <button
            onClick={handleLogout}
            className="text-sm text-slate-500 hover:text-slate-700 transition-colors"
          >
            Abmelden
          </button>
        </div>
      </header>

      <div className="max-w-6xl mx-auto px-4 sm:px-8 py-6">
        {/* Tabs */}
        <div className="flex gap-1 mb-6 bg-slate-100 rounded-lg p-1 w-fit">
          <button
            onClick={() => setActiveTab("energy")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "energy" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Energiedaten
          </button>
          {showCommunityStats && (
            <button
              onClick={() => setActiveTab("community")}
              className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
                activeTab === "community" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
              }`}
            >
              Gemeinschaft
            </button>
          )}
          {showLoadPeak && (
            <button
              onClick={() => setActiveTab("lastspitze")}
              className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
                activeTab === "lastspitze" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
              }`}
            >
              Lastspitze
            </button>
          )}
          <button
            onClick={() => setActiveTab("invoices")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "invoices" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Rechnungen {invoices.length > 0 && `(${invoices.length})`}
          </button>
          <button
            onClick={() => setActiveTab("downloads")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "downloads" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Downloads {documents.length > 0 && `(${documents.length})`}
          </button>
          <button
            onClick={() => setActiveTab("zaehlpunkte")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "zaehlpunkte" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Zählpunkte
          </button>
          {referral?.enabled !== false && (<button
            onClick={() => setActiveTab("werben")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "werben" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Mitglieder werben
          </button>)}
          {extensions.map((x) => (
            <button
              key={x.id}
              onClick={() => setActiveTab(`ext:${x.id}`)}
              className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
                activeTab === `ext:${x.id}` ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
              }`}
            >
              {x.title}
            </button>
          ))}
          {appConnectEnabled && (
            <button
              onClick={() => setActiveTab("app")}
              className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
                activeTab === "app" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
              }`}
            >
              App verbinden
            </button>
          )}
          <button
            onClick={() => setActiveTab("profil")}
            className={`px-4 py-1.5 text-sm font-medium rounded-md transition-colors ${
              activeTab === "profil" ? "bg-white text-slate-900 shadow-sm" : "text-slate-600 hover:text-slate-900"
            }`}
          >
            Profil
          </button>
        </div>

        {!hasPasswordSet && !passwordHintDismissed && (
          <div className="mb-6 flex items-start gap-3 bg-blue-50 border border-blue-200 rounded-xl p-4">
            <div className="flex-1">
              <p className="text-sm font-medium text-blue-900">
                Möchten Sie sich künftig auch mit einem Passwort anmelden?
              </p>
              <p className="text-xs text-blue-800 mt-1">
                Dann müssen Sie nicht jedes Mal auf einen Magic-Link warten. Sie können jederzeit
                weiterhin auch ohne Passwort einsteigen.
              </p>
              <div className="flex items-center gap-3 mt-3">
                <button
                  onClick={openPasswordSetup}
                  className="px-3 py-1.5 bg-blue-700 text-white text-xs font-medium rounded-md hover:bg-blue-800 transition-colors"
                >
                  Jetzt einrichten
                </button>
                <button
                  onClick={dismissPasswordHint}
                  className="text-xs text-blue-700 hover:text-blue-900"
                >
                  Nicht jetzt
                </button>
              </div>
            </div>
            <button
              onClick={dismissPasswordHint}
              aria-label="Schließen"
              className="text-blue-400 hover:text-blue-600 leading-none text-lg"
            >
              ×
            </button>
          </div>
        )}

        {/* Energy Tab */}
        {activeTab === "energy" && (
          <div className="space-y-4">
            <div className="bg-blue-50 border border-blue-200 rounded-xl p-4 text-sm text-blue-800">
              <p>
                Energiedaten sind in der Regel am nächsten Tag für den Vortag sichtbar.
                In Ausnahmefällen (z.&nbsp;B. bei Verzögerungen des Netzbetreibers) kann es
                mehrere Tage dauern, bis Daten verfügbar sind.
              </p>
            </div>

            {/* Period controls */}
            <div className="flex flex-wrap items-center justify-between gap-3">
              {/* Mode tabs */}
              <div className="flex gap-1 bg-slate-100 rounded-lg p-1">
                {(["year", "month", "day", "15min"] as const).map(mode => (
                  <button
                    key={mode}
                    onClick={() => setPeriodMode(mode)}
                    className={`px-3 py-1 text-xs font-medium rounded-md transition-colors ${
                      periodMode === mode
                        ? "bg-white text-slate-900 shadow-sm"
                        : "text-slate-600 hover:text-slate-900"
                    }`}
                  >
                    {MODE_LABELS[mode]}
                  </button>
                ))}
              </div>

              {/* Navigator (hidden for year mode) */}
              {periodMode !== "year" && (
                <div className="flex items-center gap-1">
                  <button
                    onClick={navPrev}
                    className="p-1.5 rounded-md hover:bg-slate-200 text-slate-600 transition-colors"
                    aria-label="Vorheriger Zeitraum"
                  >
                    <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M15 19l-7-7 7-7" />
                    </svg>
                  </button>
                  <span className="text-sm font-medium text-slate-700 min-w-[110px] text-center">
                    {navLabel()}
                  </span>
                  <button
                    onClick={navNext}
                    className="p-1.5 rounded-md hover:bg-slate-200 text-slate-600 transition-colors"
                    aria-label="Nächster Zeitraum"
                  >
                    <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 5l7 7-7 7" />
                    </svg>
                  </button>
                </div>
              )}
            </div>
            <label className="flex items-center gap-2 text-xs text-slate-500 cursor-pointer select-none">
              <input
                type="checkbox"
                checked={includeL3}
                onChange={(e) => setIncludeL3(e.target.checked)}
                className="h-4 w-4 rounded border-slate-300 text-slate-600 focus:ring-slate-400"
              />
              Fehlerhafte Messwerte (Qualität L3) einbeziehen
            </label>

            {energyLoading ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
                <p className="text-slate-400 text-sm">Wird geladen…</p>
              </div>
            ) : energyError ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-8 text-center">
                <p className="text-red-500 text-sm">{energyError}</p>
              </div>
            ) : energyRows.length === 0 ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
                <p className="text-slate-500">Keine Energiedaten für diesen Zeitraum.</p>
              </div>
            ) : (
              <>
                {/* Chart */}
                <div className="bg-white rounded-xl border border-slate-200 p-6">
                  <PortalEnergyChart data={chartData} hasGeneration={hasGeneration} showFullEnergy={showFullEnergy} decimals={chartDecimals(periodMode)} />
                </div>

                {/* Table */}
                <div className="bg-white rounded-xl border border-slate-200 overflow-hidden">
                  <div
                    className="overflow-x-auto"
                    style={energyRows.length > 20 ? { maxHeight: "400px", overflowY: "auto" } : undefined}
                  >
                    <table className="w-full text-sm min-w-[500px]">
                      <thead className={energyRows.length > 20 ? "sticky top-0 z-10 bg-slate-50" : ""}>
                        <tr className="bg-slate-50 border-b border-slate-200">
                          <th className="px-4 py-3 text-left font-medium text-slate-600">Zeitraum</th>
                          {showFullEnergy && <th className="px-3 py-3 text-right font-medium text-slate-600">Bezug gesamt</th>}
                          <th className="px-3 py-3 text-right font-medium text-blue-600">Bezug EEG</th>
                          {showFullEnergy && <th className="px-3 py-3 text-right font-medium text-slate-500">Restbezug</th>}
                          {hasGeneration && showFullEnergy && <th className="px-3 py-3 text-right font-medium text-emerald-600">Einsp. gesamt</th>}
                          {hasGeneration && <th className="px-3 py-3 text-right font-medium text-emerald-700">Einsp. EEG</th>}
                          {hasGeneration && showFullEnergy && <th className="px-3 py-3 text-right font-medium text-slate-400">Resteinsp.</th>}
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-slate-100">
                        {energyRows.map(row => (
                          <tr key={row.period} className="hover:bg-slate-50">
                            <td className="px-4 py-3 font-medium text-slate-900">{formatPeriodLabel(row.period, periodMode)}</td>
                            {showFullEnergy && <td className="px-3 py-3 text-right text-slate-600 font-mono text-xs">{fmtKwh(row.wh_total_consumption)}</td>}
                            <td className="px-3 py-3 text-right text-blue-600 font-mono text-xs">{fmtKwh(row.wh_community)}</td>
                            {showFullEnergy && <td className="px-3 py-3 text-right text-slate-400 font-mono text-xs">{fmtKwh(Math.max(0, row.wh_total_consumption - row.wh_community))}</td>}
                            {hasGeneration && showFullEnergy && (
                              <td className="px-3 py-3 text-right text-emerald-500 font-mono text-xs">{fmtKwh(row.wh_total_generation)}</td>
                            )}
                            {hasGeneration && (
                              <td className="px-3 py-3 text-right text-emerald-700 font-mono text-xs">{fmtKwh(row.wh_community_gen)}</td>
                            )}
                            {hasGeneration && showFullEnergy && (
                              <td className="px-3 py-3 text-right text-slate-400 font-mono text-xs">{fmtKwh(Math.max(0, row.wh_total_generation - row.wh_community_gen))}</td>
                            )}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              </>
            )}
          </div>
        )}

        {/* Community Tab */}
        {activeTab === "community" && showCommunityStats && (
          <div className="space-y-4">
            <PortalCommunityStats />
          </div>
        )}

        {/* Lastspitze Tab */}
        {activeTab === "lastspitze" && showLoadPeak && <PortalLoadPeak infoUrl={loadPeakInfoUrl} />}

        {activeExtension && <PortalExtensionFrame key={activeExtension.id} extension={activeExtension} />}

        {activeTab === "app" && appConnectEnabled && <PortalAppConnect />}

        {/* Invoices Tab */}
        {activeTab === "invoices" && (
          <div className="space-y-3">
            <PortalOpenBalance />
            {invoices.length === 0 ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
                <p className="text-slate-500">Noch keine Rechnungen vorhanden.</p>
              </div>
            ) : (
              invoices.map(inv => {
                const label = `${fmtDate(inv.period_start)}\u2013${fmtDate(inv.period_end)}`;
                const isCredit = inv.document_type === "credit_note" || inv.total_amount < 0;
                return (
                  <div key={inv.id} className="bg-white rounded-xl border border-slate-200 px-5 py-4 flex items-center justify-between gap-4">
                    <div>
                      <p className="font-medium text-slate-900 text-sm">{label}</p>
                      <p className="text-xs text-slate-400 mt-0.5">
                        {isCredit ? "Gutschrift" : "Rechnung"}{inv.consumption_kwh > 0 ? ` \u00b7 ${inv.consumption_kwh.toLocaleString("de-AT")} kWh` : ""}
                      </p>
                    </div>
                    <div className="flex items-center gap-4">
                      <span className={`text-sm font-semibold ${isCredit ? "text-green-600" : "text-slate-900"}`}>
                        {fmtEur(inv.total_amount)}
                      </span>
                      <button
                        onClick={() => downloadPDF(inv.id)}
                        className="px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors flex items-center gap-1"
                      >
                        <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
                        </svg>
                        PDF
                      </button>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        )}

        {/* Downloads Tab */}
        {activeTab === "downloads" && (
          <div className="space-y-3">
            {documents.length === 0 ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
                <p className="text-slate-500">Keine Dokumente verfügbar.</p>
              </div>
            ) : (
              documents.map(doc => (
                <div
                  key={doc.id}
                  className="bg-white rounded-xl border border-slate-200 px-5 py-4 flex items-center justify-between gap-4"
                >
                  <div className="min-w-0">
                    <p className="font-medium text-slate-900 text-sm truncate">{doc.title}</p>
                    {doc.description && (
                      <p className="text-xs text-slate-500 mt-0.5 truncate">{doc.description}</p>
                    )}
                    <p className="text-xs text-slate-400 mt-0.5">
                      {formatFileSize(doc.file_size_bytes)} &middot; {fmtDate(doc.created_at)}
                    </p>
                  </div>
                  <button
                    onClick={() => downloadDocument(doc.id, doc.filename)}
                    className="flex-shrink-0 px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors flex items-center gap-1"
                  >
                    <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
                    </svg>
                    Herunterladen
                  </button>
                </div>
              ))
            )}
          </div>
        )}

        {/* Zählpunkte Tab */}
        {activeTab === "zaehlpunkte" && (
          <div className="space-y-4">
            <div className="bg-blue-50 border border-blue-200 rounded-xl p-4 text-sm text-blue-800">
              <p className="font-medium mb-1">Was ist der Teilnahmefaktor?</p>
              <p>Der Teilnahmefaktor gibt an, welcher Anteil Ihrer Energie (in %) an der Energiegemeinschaft teilnimmt. Bei <strong>100%</strong> wird Ihr gesamter Verbrauch bzw. Ihre gesamte Einspeisung in der Gemeinschaft verrechnet – das ist der Standardfall. Ein niedrigerer Wert macht Sinn, wenn Sie gleichzeitig in mehreren Energiegemeinschaften Mitglied sind.</p>
            </div>

            {factorSuccess && (
              <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
                {factorSuccess}
              </div>
            )}

            {meterPoints.length === 0 ? (
              <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
                <p className="text-slate-500">Keine Zählpunkte vorhanden.</p>
              </div>
            ) : (
              meterPoints.map(mp => (
                <div key={mp.id} className="bg-white rounded-xl border border-slate-200 p-5">
                  <div className="flex items-start justify-between gap-4">
                    <div>
                      <p className="font-mono text-sm font-medium text-slate-900">{mp.zaehlpunkt}</p>
                      {editingNameId === mp.id ? (
                        <div className="mt-1">
                          <div className="flex items-center gap-2">
                            <input
                              type="text"
                              maxLength={60}
                              value={nameDraft}
                              onChange={(e) => setNameDraft(e.target.value)}
                              placeholder={mp.direction === "GENERATION" ? "z. B. PV Dach Süd" : "z. B. Haushalt, Wärmepumpe"}
                              className="w-56 px-2 py-1 border border-slate-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                            />
                            <button
                              onClick={() => handleSaveMeterPointName(mp.id)}
                              disabled={nameSaving}
                              className="px-3 py-1 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 disabled:opacity-50 transition-colors"
                            >
                              {nameSaving ? "Speichert…" : "Speichern"}
                            </button>
                            <button
                              onClick={() => { setEditingNameId(null); setNameError(null); }}
                              className="px-2 py-1 text-xs text-slate-500 hover:text-slate-700"
                            >
                              Abbrechen
                            </button>
                          </div>
                          {nameError && <p className="mt-1 text-xs text-red-600">{nameError}</p>}
                          <p className="mt-1 text-xs text-slate-400">Erscheint auf Ihren Rechnungen neben der Zählpunktnummer.</p>
                        </div>
                      ) : (
                        <p className="text-sm text-slate-700">
                          {(mpNames[mp.id] ?? mp.anlagenname) || <span className="text-slate-400">Kein Name vergeben</span>}
                          <button
                            onClick={() => { setEditingNameId(mp.id); setNameDraft(mpNames[mp.id] ?? mp.anlagenname ?? ""); setNameError(null); }}
                            className="ml-2 text-xs text-blue-600 hover:text-blue-800"
                          >
                            {(mpNames[mp.id] ?? mp.anlagenname) ? "Name ändern" : "Name vergeben"}
                          </button>
                        </p>
                      )}
                      <p className="text-xs text-slate-500 mt-0.5">
                        {mp.direction === "GENERATION" ? "Einspeisung" : "Verbrauch"} &middot; Status: {mp.status}
                      </p>
                      <p className="text-sm text-slate-700 mt-2">
                        {mp.factor_change_blocked
                          ? <>Teilnahmefaktor: <strong>noch nicht aktiv</strong></>
                          : <>Aktueller Teilnahmefaktor: <strong>{mp.participation_factor}%</strong></>}
                      </p>
                      {mp.factor_change_blocked && (
                        <p className="mt-2 text-xs rounded-md bg-amber-50 border border-amber-200 text-amber-800 px-3 py-2">
                          {mp.factor_change_blocked}
                        </p>
                      )}
                      {mp.factor_change?.status === "in_progress" && (
                        <p className="mt-2 text-xs rounded-md bg-amber-50 border border-amber-200 text-amber-800 px-3 py-2">
                          Änderung{mp.factor_change.requested_factor != null ? ` auf ${mp.factor_change.requested_factor}%` : ""} beantragt am {new Date(mp.factor_change.requested_at).toLocaleDateString("de-AT")} – wartet auf Bestätigung des Netzbetreibers.
                        </p>
                      )}
                      {mp.factor_change?.status === "completed" && (
                        <p className="mt-2 text-xs rounded-md bg-green-50 border border-green-200 text-green-800 px-3 py-2">
                          Die Änderung{mp.factor_change.requested_factor != null ? ` auf ${mp.factor_change.requested_factor}%` : ""} wurde vom Netzbetreiber bestätigt.
                        </p>
                      )}
                      {mp.factor_change?.status === "failed" && (
                        <div className="mt-2 text-xs rounded-md bg-red-50 border border-red-200 text-red-800 px-3 py-2">
                          <p className="font-medium">
                            Die Änderung{mp.factor_change.requested_factor != null ? ` auf ${mp.factor_change.requested_factor}%` : ""} vom {new Date(mp.factor_change.requested_at).toLocaleDateString("de-AT")} konnte nicht durchgeführt werden. Ihr Teilnahmefaktor bleibt unverändert.
                          </p>
                          {mp.factor_change.reasons && mp.factor_change.reasons.length > 0 && (
                            <ul className="mt-1 list-disc pl-4">
                              {mp.factor_change.reasons.map((r, i) => <li key={i}>{r}</li>)}
                            </ul>
                          )}
                          <p className="mt-1">Bei Fragen wenden Sie sich bitte an Ihre Energiegemeinschaft.</p>
                        </div>
                      )}
                    </div>
                    {changingFactor !== mp.zaehlpunkt && !mp.factor_change_blocked && (
                      <button
                        onClick={() => { setChangingFactor(mp.zaehlpunkt); setNewFactor(String(mp.participation_factor)); setFactorError(null); setFactorSuccess(null); }}
                        className="flex-shrink-0 px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors"
                      >
                        Ändern
                      </button>
                    )}
                  </div>

                  {changingFactor === mp.zaehlpunkt && (
                    <div className="mt-4 pt-4 border-t border-slate-100">
                      <p className="text-xs text-slate-500 mb-2">Neuer Teilnahmefaktor (1–100%):</p>
                      <div className="flex items-center gap-2">
                        <input
                          type="number"
                          min="1"
                          max="100"
                          step="0.01"
                          value={newFactor}
                          onChange={e => setNewFactor(e.target.value)}
                          className="w-28 px-3 py-1.5 border border-slate-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                        />
                        <span className="text-sm text-slate-500">%</span>
                        <button
                          onClick={() => handleChangeFactor(mp.zaehlpunkt)}
                          disabled={factorSubmitting}
                          className="px-3 py-1.5 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 disabled:opacity-50 transition-colors"
                        >
                          {factorSubmitting ? "Wird gesendet…" : "EDA-Anfrage senden"}
                        </button>
                        <button
                          onClick={() => { setChangingFactor(null); setFactorError(null); }}
                          className="px-3 py-1.5 text-xs text-slate-500 hover:text-slate-700"
                        >
                          Abbrechen
                        </button>
                      </div>
                      {factorError && (
                        <p className="mt-2 text-xs text-red-600">{factorError}</p>
                      )}
                      <p className="mt-2 text-xs text-slate-400">
                        Die Änderung wird als EDA-Prozess an den Netzbetreiber gesendet und tritt ab morgen in Kraft, sobald dieser bestätigt.
                      </p>
                    </div>
                  )}
                </div>
              ))
            )}
          </div>
        )}

        {/* Profil Tab */}
        {/* Werben Tab */}
        {activeTab === "werben" && referral?.enabled !== false && (
          <div className="space-y-4">
            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="font-medium text-slate-900 text-sm mb-1">Mitglieder werben Mitglieder</p>
              {referral ? (
                <>
                  <p className="text-xs text-slate-500 mb-4">
                    Geben Sie Ihren persönlichen Empfehlungscode weiter. Wenn ein neues Mitglied damit
                    beitritt, kann Ihnen eine Prämie von {fmtEur(referral.bonus_eur)} gutgeschrieben werden.
                  </p>
                  <p className="text-xs font-medium text-slate-700 mb-1">Ihr persönlicher Empfehlungscode</p>
                  <div className="flex items-center gap-2 mb-4">
                    <span className="flex-1 px-3 py-2 border border-slate-300 rounded-md text-lg font-mono tracking-widest text-slate-900 bg-slate-50">
                      {referral.code.length === 8 ? `${referral.code.slice(0, 4)}-${referral.code.slice(4)}` : referral.code}
                    </span>
                    <button
                      onClick={() => {
                        navigator.clipboard.writeText(referral.code).then(() => {
                          setCodeCopied(true);
                          setTimeout(() => setCodeCopied(false), 2000);
                        });
                      }}
                      className="px-3 py-2 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 transition-colors flex-shrink-0"
                    >
                      {codeCopied ? "Kopiert!" : "Code kopieren"}
                    </button>
                  </div>
                  <p className="text-xs text-slate-500 mb-4">
                    Neue Mitglieder können diesen Code beim Beitritt im Feld &bdquo;Empfehlungscode&ldquo; eingeben —
                    oder Sie teilen direkt den Einladungslink:
                  </p>
                  <div className="flex items-center gap-2">
                    <input
                      type="text"
                      readOnly
                      value={referral.share_url}
                      onFocus={(e) => e.target.select()}
                      className="flex-1 px-3 py-1.5 border border-slate-300 rounded-md text-xs font-mono text-slate-700 bg-slate-50"
                    />
                    <button
                      onClick={() => {
                        navigator.clipboard.writeText(referral.share_url).then(() => {
                          setLinkCopied(true);
                          setTimeout(() => setLinkCopied(false), 2000);
                        });
                      }}
                      className="px-3 py-1.5 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 transition-colors flex-shrink-0"
                    >
                      {linkCopied ? "Kopiert!" : "Link kopieren"}
                    </button>
                  </div>
                  <div className="mt-4 p-3 bg-slate-50 border border-slate-200 rounded-md text-xs text-slate-600 space-y-1">
                    <p className="font-medium text-slate-700">Gut zu wissen</p>
                    <ul className="list-disc pl-4 space-y-0.5">
                      <li>Die Prämie wird nicht automatisch vergeben, sondern von der Verwaltung manuell gutgeschrieben.</li>
                      <li>Voraussetzung ist, dass das neue Mitglied beim Netzbetreiber freigeschaltet und aktiv ist.</li>
                      <li>Die Gutschrift erscheint als Abzug am Ende Ihrer nächsten Rechnung, nach der Vergabe.</li>
                      <li>Der Code muss beim Beitritt angegeben werden.</li>
                    </ul>
                  </div>
                </>
              ) : (
                <p className="text-xs text-slate-500">
                  Ihr Einladungslink konnte nicht geladen werden. Bitte versuchen Sie es später erneut.
                </p>
              )}
            </div>
          </div>
        )}

        {activeTab === "profil" && (
          <div className="space-y-4">
            {ibanSuccess && (
              <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
                {ibanSuccess}
              </div>
            )}
            {emailSuccess && (
              <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
                {emailSuccess}
              </div>
            )}
            {passwordSuccess && (
              <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
                {passwordSuccess}
              </div>
            )}

            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="font-medium text-slate-900 text-sm mb-1">E-Mail-Adresse</p>
              <p className="text-xs text-slate-500 mb-4">
                Aktuelle E-Mail: <span className="font-mono">{member.email}</span>
              </p>

              {!editingEmail ? (
                <button
                  onClick={() => { setEditingEmail(true); setNewEmail(""); setEmailError(null); setEmailSuccess(null); }}
                  className="px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors"
                >
                  E-Mail-Adresse ändern
                </button>
              ) : (
                <div className="pt-1 border-t border-slate-100">
                  <p className="text-xs text-slate-500 mb-2 mt-3">Neue E-Mail-Adresse:</p>
                  <input
                    type="email"
                    value={newEmail}
                    onChange={e => setNewEmail(e.target.value)}
                    placeholder="neue@adresse.at"
                    className="w-full px-3 py-1.5 border border-slate-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <p className="mt-2 text-xs text-slate-400">
                    Wir senden einen Bestätigungslink an die neue Adresse. Erst nach Bestätigung wird die Änderung wirksam.
                  </p>
                  <div className="flex items-center gap-2 mt-3">
                    <button
                      onClick={handleChangeEmail}
                      disabled={emailSubmitting || !newEmail.trim()}
                      className="px-3 py-1.5 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 disabled:opacity-50 transition-colors"
                    >
                      {emailSubmitting ? "Wird gesendet…" : "Bestätigungslink senden"}
                    </button>
                    <button
                      onClick={() => { setEditingEmail(false); setEmailError(null); }}
                      className="px-3 py-1.5 text-xs text-slate-500 hover:text-slate-700"
                    >
                      Abbrechen
                    </button>
                  </div>
                  {emailError && <p className="mt-2 text-xs text-red-600">{emailError}</p>}
                </div>
              )}
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="font-medium text-slate-900 text-sm mb-1">SEPA-Lastschriftmandat / IBAN</p>
              <p className="text-xs text-slate-500 mb-4">
                Aktuelle IBAN: <span className="font-mono">{currentIban ? maskIban(currentIban) : "nicht hinterlegt"}</span>
              </p>

              {!editingIban ? (
                <button
                  onClick={() => { setEditingIban(true); setNewIban(""); setIbanConfirm(false); setIbanError(null); setIbanSuccess(null); }}
                  className="px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors"
                >
                  IBAN ändern
                </button>
              ) : (
                <div className="pt-1 border-t border-slate-100">
                  <p className="text-xs text-slate-500 mb-2 mt-3">Neue IBAN:</p>
                  <input
                    type="text"
                    value={newIban}
                    onChange={e => setNewIban(e.target.value)}
                    placeholder="AT12 3456 7890 1234 5678"
                    className="w-full px-3 py-1.5 border border-slate-300 rounded-md text-sm font-mono focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <label className="flex items-start gap-2 mt-3 text-xs text-slate-600">
                    <input
                      type="checkbox"
                      checked={ibanConfirm}
                      onChange={e => setIbanConfirm(e.target.checked)}
                      className="mt-0.5"
                    />
                    <span>
                      Ich erteile der {eeg.name} hiermit ein neues SEPA-Lastschriftmandat für die oben angegebene IBAN.
                      Das bisherige Mandat wird archiviert und verliert seine Gültigkeit.
                    </span>
                  </label>
                  <div className="flex items-center gap-2 mt-3">
                    <button
                      onClick={handleChangeIban}
                      disabled={ibanSubmitting || !newIban.trim()}
                      className="px-3 py-1.5 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 disabled:opacity-50 transition-colors"
                    >
                      {ibanSubmitting ? "Wird gespeichert…" : "Bestätigen"}
                    </button>
                    <button
                      onClick={() => { setEditingIban(false); setIbanError(null); }}
                      className="px-3 py-1.5 text-xs text-slate-500 hover:text-slate-700"
                    >
                      Abbrechen
                    </button>
                  </div>
                  {ibanError && <p className="mt-2 text-xs text-red-600">{ibanError}</p>}
                </div>
              )}
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="font-medium text-slate-900 text-sm mb-1">Passwort</p>
              <p className="text-xs text-slate-500 mb-4">
                {hasPasswordSet
                  ? "Sie haben ein Passwort gesetzt und können sich damit zusätzlich zum Magic Link anmelden."
                  : "Optional: Mit einem Passwort können Sie sich künftig auch ohne Magic Link anmelden. Der Magic-Link-Login funktioniert in jedem Fall weiterhin."}
              </p>

              {!editingPassword ? (
                <button
                  onClick={() => { setEditingPassword(true); setNewPassword(""); setPasswordConfirm(""); setPasswordError(null); setPasswordSuccess(null); }}
                  className="px-3 py-1.5 text-xs font-medium bg-slate-100 text-slate-700 rounded-md hover:bg-slate-200 transition-colors"
                >
                  {hasPasswordSet ? "Passwort ändern" : "Passwort setzen"}
                </button>
              ) : (
                <div className="pt-1 border-t border-slate-100">
                  <p className="text-xs text-slate-500 mb-2 mt-3">Neues Passwort (mind. 8 Zeichen):</p>
                  <input
                    type="password"
                    value={newPassword}
                    onChange={e => setNewPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full px-3 py-1.5 border border-slate-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <p className="text-xs text-slate-500 mb-2 mt-3">Passwort bestätigen:</p>
                  <input
                    type="password"
                    value={passwordConfirm}
                    onChange={e => setPasswordConfirm(e.target.value)}
                    placeholder="••••••••"
                    className="w-full px-3 py-1.5 border border-slate-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <div className="flex items-center gap-2 mt-3">
                    <button
                      onClick={handleSetPassword}
                      disabled={passwordSubmitting || !newPassword || !passwordConfirm}
                      className="px-3 py-1.5 bg-blue-600 text-white text-xs font-medium rounded-md hover:bg-blue-700 disabled:opacity-50 transition-colors"
                    >
                      {passwordSubmitting ? "Wird gespeichert…" : "Speichern"}
                    </button>
                    <button
                      onClick={() => { setEditingPassword(false); setPasswordError(null); }}
                      className="px-3 py-1.5 text-xs text-slate-500 hover:text-slate-700"
                    >
                      Abbrechen
                    </button>
                  </div>
                  {passwordError && <p className="mt-2 text-xs text-red-600">{passwordError}</p>}
                </div>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
