"use client";

import { useState } from "react";
import { useSession } from "next-auth/react";
import { useRouter } from "next/navigation";
import { type BillingRun, type Member } from "@/lib/api";

type PreviewInvoice = { total_amount: number; generation_vat_pct?: number; generation_vat_amount?: number; consumption_kwh: number; generation_kwh: number; member_id: string };
const previewZahlBetrag = (inv: PreviewInvoice) =>
  (inv.generation_vat_pct ?? 0) >= 20 && (inv.generation_vat_amount ?? 0) > 0
    ? inv.total_amount + (inv.generation_vat_amount ?? 0)
    : inv.total_amount;

interface BillingRunFormProps {
  eegId: string;
  members: Member[];
}

interface OverlapInfo {
  existing_run_id: string;
  existing_period_start: string;
  existing_period_end: string;
}

interface GapDetail {
  zaehlpunkt: string;
  missing_days: string[]; // YYYY-MM-DD
}

interface DataGapInfo {
  details: GapDetail[];
}

// Rohmesswerte je Mitglied (GET /energy/members) — Basis für die EEG-Deckung.
// consumption_kwh = Bezug EEG (wh_self), consumption_total_kwh = Gesamtverbrauch (wh_total).
interface MemberEnergyRow {
  member_id: string;
  consumption_kwh: number;
  consumption_total_kwh: number;
}

type MemberCoverage = { eegKwh: number; totalKwh: number };

interface ImbalanceWarningInfo {
  consumption_kwh: number;
  generation_kwh: number;
  diff_promille: number;
  threshold_promille: number;
}

function formatMissingDays(days: string[]): string {
  if (days.length === 0) return "";
  const fmt = (iso: string) => {
    const [, m, d] = iso.split("-");
    return `${parseInt(d)}.${parseInt(m)}.`;
  };
  // Collapse consecutive days into ranges
  const ranges: string[] = [];
  let rangeStart = days[0];
  let prev = days[0];
  for (let i = 1; i < days.length; i++) {
    const cur = days[i];
    const prevDate = new Date(prev);
    const curDate = new Date(cur);
    const diffDays = (curDate.getTime() - prevDate.getTime()) / 86400000;
    if (diffDays === 1) {
      prev = cur;
    } else {
      ranges.push(rangeStart === prev ? fmt(rangeStart) : `${fmt(rangeStart)}–${fmt(prev)}`);
      rangeStart = cur;
      prev = cur;
    }
  }
  ranges.push(rangeStart === prev ? fmt(rangeStart) : `${fmt(rangeStart)}–${fmt(prev)}`);
  return ranges.join(", ");
}

function getDefaultPeriod(): { start: string; end: string } {
  const now = new Date();
  const firstDayLastMonth = new Date(now.getFullYear(), now.getMonth() - 1, 1);
  const lastDayLastMonth = new Date(now.getFullYear(), now.getMonth(), 0);

  const fmt = (d: Date) =>
    `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

  return {
    start: fmt(firstDayLastMonth),
    end: fmt(lastDayLastMonth),
  };
}

export default function BillingRunForm({ eegId, members }: BillingRunFormProps) {
  const { data: session } = useSession();
  const router = useRouter();
  const defaultPeriod = getDefaultPeriod();

  const [periodStart, setPeriodStart] = useState(defaultPeriod.start);
  const [periodEnd, setPeriodEnd] = useState(defaultPeriod.end);
  const [selectedMonth, setSelectedMonth] = useState<string>(() => {
    const now = new Date();
    const y = now.getMonth() === 0 ? now.getFullYear() - 1 : now.getFullYear();
    const m = now.getMonth() === 0 ? 12 : now.getMonth();
    return `${y}-${String(m).padStart(2, "0")}`;
  });
  const [selectedQuarter, setSelectedQuarter] = useState<string>("");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [selectedMemberIds, setSelectedMemberIds] = useState<string[]>(() => members.map((m) => m.id));
  const [billingType, setBillingType] = useState("all");
  const [force, setForce] = useState(false);
  const [loading, setLoading] = useState(false);
  const [success, setSuccess] = useState<BillingRun | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [overlap, setOverlap] = useState<OverlapInfo | null>(null);
  const [dataGap, setDataGap] = useState<DataGapInfo | null>(null);
  const [imbalanceWarning, setImbalanceWarning] = useState<ImbalanceWarningInfo | null>(null);
  const [extraMeterWarnings, setExtraMeterWarnings] = useState<string[]>([]);
  const [previewResult, setPreviewResult] = useState<{ invoices: { member_id: string; total_amount: number; generation_vat_pct?: number; generation_vat_amount?: number; consumption_kwh: number; generation_kwh: number }[]; count: number } | null>(null);
  // EEG-Deckung je Mitglied; null = noch nicht geladen.
  const [coverage, setCoverage] = useState<Map<string, MemberCoverage> | null>(null);
  const [coverageError, setCoverageError] = useState(false);

  const toggleMember = (id: string) => {
    setSelectedMemberIds((prev) =>
      prev.includes(id) ? prev.filter((m) => m !== id) : [...prev, id]
    );
  };

  // EEG-Deckung = Bezug EEG / Gesamtverbrauch. Die Vorschau-Antwort der Abrechnung
  // liefert nur den Bezug EEG; der Gesamtverbrauch kommt aus den Rohmesswerten.
  // Fehlschlag ist nicht fatal: die Spalte zeigt dann "—".
  const loadCoverage = async (from: string, to: string) => {
    if (!session?.accessToken) return;
    try {
      const res = await fetch(
        `/api/eegs/${eegId}/energy/members?from=${from}&to=${to}`,
        { headers: { Authorization: `Bearer ${session.accessToken}` } }
      );
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const rows: unknown = await res.json();
      if (!Array.isArray(rows)) throw new Error("unerwartetes Antwortformat");
      const map = new Map<string, MemberCoverage>();
      for (const row of rows as MemberEnergyRow[]) {
        map.set(row.member_id, {
          eegKwh: row.consumption_kwh ?? 0,
          totalKwh: row.consumption_total_kwh ?? 0,
        });
      }
      setCoverage(map);
    } catch {
      setCoverageError(true);
    }
  };

  const handleSubmit = async (e: React.FormEvent, forceOverride?: boolean, preview = false) => {
    e.preventDefault();
    if (!session?.accessToken) return;

    setLoading(true);
    setError(null);
    setSuccess(null);
    setOverlap(null);
    setDataGap(null);
    setPreviewResult(null);
    setImbalanceWarning(null);
    setExtraMeterWarnings([]);
    setCoverage(null);
    setCoverageError(false);

    try {
      const body: Record<string, unknown> = {
        period_start: periodStart,
        period_end: periodEnd,
        force: forceOverride ?? force,
        preview,
      };
      if (selectedMemberIds.length < members.length) body.member_ids = selectedMemberIds;
      if (billingType !== "all") body.billing_type = billingType;

      const res = await fetch(`/api/eegs/${eegId}/billing/run`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${session.accessToken}`,
        },
        body: JSON.stringify(body),
      });

      if (res.status === 409) {
        const data = await res.json();
        setOverlap({
          existing_run_id: data.existing_run_id,
          existing_period_start: data.existing_period_start,
          existing_period_end: data.existing_period_end,
        });
        return;
      }

      if (res.status === 422) {
        const data = await res.json();
        setDataGap({ details: data.details ?? [] });
        return;
      }

      if (!res.ok) {
        let msg = `HTTP ${res.status}`;
        try {
          const body = await res.json();
          msg = body.message || body.error || msg;
        } catch {
          // ignore
        }
        throw new Error(msg);
      }

      const data = await res.json();
      if (preview) {
        setPreviewResult({ invoices: data.invoices || [], count: data.invoices_created || 0 });
        void loadCoverage(periodStart, periodEnd);
      } else {
        setSuccess(data.billing_run ?? data);
        if (data.imbalance_warning) setImbalanceWarning(data.imbalance_warning);
        if (data.extra_meter_warnings?.length) setExtraMeterWarnings(data.extra_meter_warnings);
        router.refresh();
      }
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Fehler beim Starten der Abrechnung.");
    } finally {
      setLoading(false);
    }
  };

  const handleMonthSelect = (month: string) => {
    setSelectedMonth(month);
    setSelectedQuarter("");
    if (!month) return;
    const [y, m] = month.split("-").map(Number);
    const fmt = (d: Date) =>
      `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    setPeriodStart(fmt(new Date(y, m - 1, 1)));
    setPeriodEnd(fmt(new Date(y, m, 0)));
  };

  const handleQuarterSelect = (quarter: string) => {
    setSelectedQuarter(quarter);
    setSelectedMonth("");
    if (!quarter) return;
    const [yStr, qStr] = quarter.split("-Q");
    const y = Number(yStr);
    const q = Number(qStr);
    const startMonth = (q - 1) * 3;
    const fmt = (d: Date) =>
      `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    setPeriodStart(fmt(new Date(y, startMonth, 1)));
    setPeriodEnd(fmt(new Date(y, startMonth + 3, 0)));
  };

  const quarterOptions = (() => {
    const currentYear = new Date().getFullYear();
    const opts: { value: string; label: string }[] = [];
    for (let year = currentYear; year >= currentYear - 2; year--) {
      for (let q = 4; q >= 1; q--) {
        opts.push({ value: `${year}-Q${q}`, label: `Q${q} ${year}` });
      }
    }
    return opts;
  })();

  const memberLabel = (m: Member) => [m.name1, m.name2].filter(Boolean).join(" ") || m.name || m.id;
  const memberMap = new Map(members.map(m => [m.id, memberLabel(m)]));
  const zaehlpunktMemberMap = new Map(
    members.flatMap((m) => m.meter_points.map((mp) => [mp.meter_id, memberLabel(m)] as const))
  );
  const fmtDate = (d: string) => new Date(d).toLocaleDateString("de-AT");

  const dataGapByMember = dataGap
    ? Array.from(
        dataGap.details
          .reduce((acc, d) => {
            const label = zaehlpunktMemberMap.get(d.zaehlpunkt) ?? "Unbekanntes Mitglied";
            if (!acc.has(label)) acc.set(label, []);
            acc.get(label)!.push(d);
            return acc;
          }, new Map<string, GapDetail[]>())
          .entries()
      ).sort(([a], [b]) => a.localeCompare(b, "de-AT"))
    : [];

  const memberById = new Map(members.map((m) => [m.id, m]));
  // Energierichtung eines Zählpunkts einordnen (gleiche Logik wie Mitglieder-Tabelle).
  const dirIsConsumption = (d: string) =>
    !!d && (d.toLowerCase().includes("consume") || d.toLowerCase() === "bezug" || d === "CONSUMPTION");
  const dirIsGeneration = (d: string) =>
    !!d && (d.toLowerCase().includes("produc") || d.toLowerCase() === "einspeisung" || d === "GENERATION");

  // Typ aus den Zählpunkt-Richtungen ableiten: Bezug + Einspeisung = Prosumer.
  const memberTyp = (m?: Member): string => {
    const mps = m?.meter_points ?? [];
    if (mps.length === 0) return "—";
    const hasC = mps.some((mp) => dirIsConsumption(mp.direction));
    const hasG = mps.some((mp) => dirIsGeneration(mp.direction));
    if (hasC && hasG) return "Prosumer";
    if (hasG) return "Einspeiser";
    return "Verbraucher";
  };

  // Straßenname ohne Hausnummer und ohne Ort/PLZ: alles ab dem ersten " <Ziffer>" abschneiden.
  const streetName = (strasse?: string): string =>
    (strasse ?? "").replace(/\s+\d.*$/, "").trim();

  const memberZaehlpunkte = (m?: Member): string[] =>
    (m?.meter_points ?? []).map((mp) => mp.meter_id).filter(Boolean);

  // Zahl mit Komma-Dezimaltrenner, damit Excel (de) sie beim Einfuegen als Zahl erkennt
  // (statt z. B. "11.25" als Datum zu interpretieren).
  const num2 = (v: number): string => (v ?? 0).toFixed(2).replace(".", ",");
  // Prozentwert mit einer Nachkommastelle, ebenfalls mit Komma-Dezimaltrenner.
  const num1 = (v: number): string => (v ?? 0).toFixed(1).replace(".", ",");

  // EEG-Deckung eines Mitglieds in Prozent; null = unbekannt oder kein Verbrauch.
  const deckungPct = (memberId: string): number | null => {
    const c = coverage?.get(memberId);
    if (!c || c.totalKwh <= 0) return null;
    return (c.eegKwh / c.totalKwh) * 100;
  };

  // Gesamtdeckung ueber die in der Vorschau enthaltenen Mitglieder
  // (Summe Bezug EEG / Summe Gesamtverbrauch, nicht Mittelwert der Einzelquoten).
  const gesamtDeckungPct = (memberIds: string[]): number | null => {
    if (!coverage) return null;
    let eeg = 0;
    let total = 0;
    for (const id of memberIds) {
      const c = coverage.get(id);
      if (!c) continue;
      eeg += c.eegKwh;
      total += c.totalKwh;
    }
    return total > 0 ? (eeg / total) * 100 : null;
  };

  // Mitgliedsnummer (fuer Sortierung).
  const memberNr = (id: string): string => {
    const m = memberById.get(id);
    return m?.member_number || m?.mitglieds_nr || "";
  };

  return (
    <div className="bg-white rounded-xl border border-slate-200 p-6">
      <div className="flex items-start gap-4 mb-5">
        <div className="w-10 h-10 rounded-lg bg-amber-50 flex items-center justify-center flex-shrink-0">
          <svg className="w-5 h-5 text-amber-700" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2}
              d="M9 7h6m0 10v-3m-3 3h.01M9 17h.01M9 14h.01M12 14h.01M15 11h.01M12 11h.01M9 11h.01M7 21h10a2 2 0 002-2V5a2 2 0 00-2-2H7a2 2 0 00-2 2v14a2 2 0 002 2z" />
          </svg>
        </div>
        <div>
          <h3 className="font-semibold text-slate-900">Abrechnung starten</h3>
          <p className="text-sm text-slate-500 mt-0.5">
            Wählen Sie den Abrechnungszeitraum und starten Sie die Abrechnung.
          </p>
        </div>
      </div>

      {success && (
        <div className="mb-5 p-4 bg-green-50 border border-green-200 rounded-lg">
          <div className="flex items-start gap-2">
            <svg className="w-5 h-5 text-green-600 flex-shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
            </svg>
            <div>
              <p className="font-medium text-green-800">Abrechnung erfolgreich gestartet</p>
              <p className="text-sm text-green-700 mt-0.5">
                Abrechnungslauf ID: <span className="font-mono">{success.id}</span>
              </p>
            </div>
          </div>
        </div>
      )}

      {imbalanceWarning && (
        <div className="mb-5 p-4 bg-amber-50 border border-amber-200 rounded-lg">
          <p className="font-medium text-amber-800">Bezug/Einspeisung nicht ausgeglichen</p>
          <p className="text-sm text-amber-700 mt-1">
            Summe Bezug ({imbalanceWarning.consumption_kwh.toFixed(2)} kWh) und Summe Einspeisung ({imbalanceWarning.generation_kwh.toFixed(2)} kWh)
            {" "}weichen um {imbalanceWarning.diff_promille.toFixed(2)} ‰ voneinander ab (Toleranz: {imbalanceWarning.threshold_promille.toFixed(2)} ‰).
          </p>
          <p className="text-xs text-amber-600 mt-1">
            Mögliche Ursache: fehlende Messdaten für einzelne Zählpunkte oder eine abweichende Zuteilung des Netzbetreibers. Die Abrechnung wurde trotzdem durchgeführt.
          </p>
        </div>
      )}

      {extraMeterWarnings.length > 0 && (
        <div className="mb-5 p-4 bg-amber-50 border border-amber-200 rounded-lg">
          <p className="font-medium text-amber-800">Zusatzzähler ohne Ausgangsablesung</p>
          <ul className="text-sm text-amber-700 mt-1 list-disc list-inside">
            {extraMeterWarnings.map((w, i) => (
              <li key={i}>{w}</li>
            ))}
          </ul>
          <p className="text-xs text-amber-600 mt-1">
            Diese Zusatzzähler wurden nicht verrechnet — es fehlt eine Ablesung vor Periodenbeginn.
          </p>
        </div>
      )}

      {previewResult && (
        <div className="mb-5 p-4 bg-blue-50 border border-blue-200 rounded-lg">
          <p className="font-medium text-blue-800 mb-2">Vorschau ({previewResult.count} Rechnungen — nicht gespeichert)</p>
          <div className="overflow-x-auto">
          <table className="w-full text-xs text-blue-900">
            <thead>
              <tr className="border-b border-blue-200">
                <th className="text-left py-1 pr-3">MitgliedsNr</th>
                <th className="text-left py-1 pr-3">Typ</th>
                <th className="text-left py-1 pr-3">Zählpunkt(e)</th>
                <th className="text-left py-1 pr-3">Name &amp; Adresse</th>
                <th className="text-right py-1 pl-3">Bezug kWh</th>
                <th className="text-right py-1 pl-3">Einspeisung kWh</th>
                <th className="text-right py-1 pl-3">Betrag (€)</th>
                <th className="text-right py-1 pl-3" title="Bezug EEG / Gesamtverbrauch im Abrechnungszeitraum">EEG-Deckung (%)</th>
                <th className="text-left py-1 pl-3">E-Mail</th>
              </tr>
            </thead>
            <tbody>
              {[...previewResult.invoices]
                .sort((a, b) => memberNr(a.member_id).localeCompare(memberNr(b.member_id), undefined, { numeric: true }))
                .map((inv, i) => {
                const m = memberById.get(inv.member_id);
                const zps = memberZaehlpunkte(m);
                const strasse = streetName(m?.strasse);
                const cov = coverage?.get(inv.member_id);
                const pct = deckungPct(inv.member_id);
                return (
                  <tr key={i} className="border-b border-blue-100 align-top">
                    <td className="py-1 pr-3 font-mono">{m?.member_number || m?.mitglieds_nr || "—"}</td>
                    <td className="py-1 pr-3">{memberTyp(m)}</td>
                    <td className="py-1 pr-3 font-mono">
                      {zps.length > 0 ? zps.join(", ") : "—"}
                    </td>
                    <td className="py-1 pr-3">
                      <span className="font-medium">{memberMap.get(inv.member_id) ?? inv.member_id.slice(0, 8)}</span>
                      {strasse && <span className="text-blue-700/70"> · {strasse}</span>}
                    </td>
                    <td className="py-1 pl-3 text-right">{num2(inv.consumption_kwh ?? 0)}</td>
                    <td className="py-1 pl-3 text-right">{num2(inv.generation_kwh ?? 0)}</td>
                    <td className="py-1 pl-3 text-right font-medium">{num2(previewZahlBetrag(inv))}</td>
                    <td
                      className="py-1 pl-3 text-right"
                      title={cov ? `${num2(cov.eegKwh)} von ${num2(cov.totalKwh)} kWh Gesamtverbrauch` : undefined}
                    >
                      {pct != null ? num1(pct) : "—"}
                    </td>
                    <td className="py-1 pl-3 break-all">{m?.email?.trim() || "—"}</td>
                  </tr>
                );
              })}
            </tbody>
            <tfoot>
              <tr className="border-t border-blue-300 font-semibold">
                <td className="py-1" colSpan={4}>Gesamt</td>
                <td className="py-1 pl-3 text-right">
                  {num2(previewResult.invoices.reduce((s, inv) => s + (inv.consumption_kwh ?? 0), 0))}
                </td>
                <td className="py-1 pl-3 text-right">
                  {num2(previewResult.invoices.reduce((s, inv) => s + (inv.generation_kwh ?? 0), 0))}
                </td>
                <td className="py-1 pl-3 text-right">
                  {num2(previewResult.invoices.reduce((s, inv) => s + previewZahlBetrag(inv), 0))}
                </td>
                <td className="py-1 pl-3 text-right">
                  {(() => {
                    const g = gesamtDeckungPct(previewResult.invoices.map((inv) => inv.member_id));
                    return g != null ? num1(g) : "—";
                  })()}
                </td>
                <td className="py-1 pl-3" />
              </tr>
            </tfoot>
          </table>
          </div>
          {!coverage && !coverageError && (
            <p className="text-xs text-blue-600 mt-2">EEG-Deckung wird geladen …</p>
          )}
          {coverageError && (
            <p className="text-xs text-amber-700 mt-2">
              EEG-Deckung konnte nicht geladen werden — die Spalte bleibt leer. Die übrigen Werte sind davon nicht betroffen.
            </p>
          )}
          <p className="text-xs text-blue-600 mt-2">Klicken Sie auf &quot;Abrechnung starten&quot; um fortzufahren.</p>
        </div>
      )}

      {overlap && (
        <div className="mb-5 p-4 bg-amber-50 border border-amber-200 rounded-lg">
          <p className="font-medium text-amber-800">Zeitraumüberschneidung</p>
          <p className="text-sm text-amber-700 mt-1">
            Ein bestehender Abrechnungslauf ({fmtDate(overlap.existing_period_start)} – {fmtDate(overlap.existing_period_end)}) überschneidet sich mit dem gewählten Zeitraum.
          </p>
          <button
            onClick={(e) => { e.preventDefault(); setForce(true); setOverlap(null); handleSubmit(new Event("submit") as unknown as React.FormEvent, true); }}
            className="mt-3 px-4 py-1.5 text-sm font-medium text-white bg-amber-600 rounded hover:bg-amber-700 transition-colors"
          >
            Trotzdem ausführen (Überschneidung ignorieren)
          </button>
        </div>
      )}

      {dataGap && (
        <div className="mb-5 p-4 bg-red-50 border border-red-200 rounded-lg">
          <p className="font-medium text-red-800">Unvollständige Messdaten</p>
          <p className="text-sm text-red-700 mt-1">
            Folgende Zählpunkte haben Tage mit fehlenden L1/L2-Werten (weniger als 96 Intervalle):
          </p>
          <div className="mt-3 space-y-4">
            {dataGapByMember.map(([label, details]) => (
              <div key={label}>
                <p className="text-xs font-semibold text-red-900">{label}</p>
                <div className="mt-1 space-y-1.5 pl-2 border-l-2 border-red-200">
                  {details.map((d) => (
                    <div key={d.zaehlpunkt}>
                      <p className="text-xs font-mono font-semibold text-red-800">{d.zaehlpunkt}</p>
                      <p className="text-xs text-red-700 mt-0.5">{formatMissingDays(d.missing_days)}</p>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </div>
          <p className="text-xs text-red-600 mt-3">
            Bitte zuerst die fehlenden Messdaten importieren. Mit &quot;Trotzdem abrechnen&quot; werden vorhandene Werte verwendet — fehlende Intervalle zählen als 0 kWh.
          </p>
          <button
            onClick={(e) => { e.preventDefault(); setDataGap(null); handleSubmit(new Event("submit") as unknown as React.FormEvent, true); }}
            className="mt-3 px-4 py-1.5 text-sm font-medium text-white bg-red-600 rounded hover:bg-red-700 transition-colors"
          >
            Trotzdem abrechnen (Datenlücken ignorieren)
          </button>
        </div>
      )}

      {error && (
        <div className="mb-5 p-4 bg-red-50 border border-red-200 rounded-lg text-red-700">
          <div className="flex items-start gap-2">
            <svg className="w-5 h-5 flex-shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 8v4m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
            </svg>
            <div>
              <p className="font-medium">Fehler bei der Abrechnung</p>
              <p className="text-sm mt-0.5">{error}</p>
            </div>
          </div>
        </div>
      )}

      <form onSubmit={handleSubmit}>
        <div className="flex flex-wrap gap-4 items-end mb-3">
          <div className="w-48">
            <label className="block text-sm font-medium text-slate-700 mb-1.5">Monat</label>
            <input
              type="month"
              value={selectedMonth}
              onChange={(e) => handleMonthSelect(e.target.value)}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 focus:outline-none focus:ring-2 focus:ring-amber-500 focus:border-transparent"
            />
          </div>

          <div className="w-48">
            <label className="block text-sm font-medium text-slate-700 mb-1.5">Quartal</label>
            <select
              value={selectedQuarter}
              onChange={(e) => handleQuarterSelect(e.target.value)}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 focus:outline-none focus:ring-2 focus:ring-amber-500 focus:border-transparent"
            >
              <option value="">– auswählen –</option>
              {quarterOptions.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="flex flex-wrap gap-4 items-end">
          <div className="flex-1 min-w-48">
            <label className="block text-sm font-medium text-slate-700 mb-1.5">Von</label>
            <input
              type="date"
              required
              value={periodStart}
              onChange={(e) => { setPeriodStart(e.target.value); setSelectedMonth(""); setSelectedQuarter(""); }}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 focus:outline-none focus:ring-2 focus:ring-amber-500 focus:border-transparent"
            />
          </div>

          <div className="flex-1 min-w-48">
            <label className="block text-sm font-medium text-slate-700 mb-1.5">Bis</label>
            <input
              type="date"
              required
              value={periodEnd}
              min={periodStart}
              onChange={(e) => { setPeriodEnd(e.target.value); setSelectedMonth(""); setSelectedQuarter(""); }}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 focus:outline-none focus:ring-2 focus:ring-amber-500 focus:border-transparent"
            />
          </div>

          <button
            type="button"
            disabled={loading || !periodStart || !periodEnd || selectedMemberIds.length === 0}
            onClick={(e) => handleSubmit(e as unknown as React.FormEvent, undefined, true)}
            className="px-5 py-2.5 bg-slate-100 text-slate-700 font-medium rounded-lg hover:bg-slate-200 disabled:opacity-50 disabled:cursor-not-allowed transition-colors whitespace-nowrap"
          >
            Vorschau
          </button>
          <button
            type="submit"
            disabled={loading || !periodStart || !periodEnd || selectedMemberIds.length === 0}
            className="px-6 py-2.5 bg-amber-600 text-white font-medium rounded-lg hover:bg-amber-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors focus:outline-none focus:ring-2 focus:ring-amber-500 focus:ring-offset-2 whitespace-nowrap"
          >
            {loading ? (
              <span className="flex items-center gap-2">
                <svg className="animate-spin h-4 w-4" fill="none" viewBox="0 0 24 24">
                  <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                  <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                </svg>
                Abrechnung läuft...
              </span>
            ) : (
              "Abrechnung starten"
            )}
          </button>
        </div>

        {periodStart && periodEnd && (
          <p className="text-xs text-slate-500 mt-2">
            Abrechnungszeitraum: {new Date(periodStart).toLocaleDateString("de-AT")} bis{" "}
            {new Date(periodEnd).toLocaleDateString("de-AT")}
          </p>
        )}

        {/* Advanced options toggle */}
        <button
          type="button"
          onClick={() => setShowAdvanced(!showAdvanced)}
          className="mt-4 text-xs text-slate-500 hover:text-slate-700 flex items-center gap-1 transition-colors"
        >
          <svg
            className={`w-3.5 h-3.5 transition-transform ${showAdvanced ? "rotate-90" : ""}`}
            fill="none" viewBox="0 0 24 24" stroke="currentColor"
          >
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 5l7 7-7 7" />
          </svg>
          Erweiterte Optionen
          {(selectedMemberIds.length < members.length || billingType !== "all") && (
            <span className="ml-1 px-1.5 py-0.5 bg-amber-100 text-amber-700 rounded text-xs">aktiv</span>
          )}
        </button>

        {showAdvanced && (
          <div className="mt-4 space-y-5 border-t border-slate-100 pt-4">
            {/* Billing type */}
            <div>
              <label className="block text-sm font-medium text-slate-700 mb-2">Abrechnungstyp</label>
              <div className="flex flex-wrap gap-3">
                {[
                  { value: "all", label: "Alle (Bezug & Einspeisung)" },
                  { value: "consumption_only", label: "Nur Bezug" },
                  { value: "production_only", label: "Nur Einspeisung" },
                ].map((opt) => (
                  <label key={opt.value} className="flex items-center gap-2 cursor-pointer">
                    <input
                      type="radio"
                      name="billing_type"
                      value={opt.value}
                      checked={billingType === opt.value}
                      onChange={() => setBillingType(opt.value)}
                      className="text-amber-600 focus:ring-amber-500"
                    />
                    <span className="text-sm text-slate-700">{opt.label}</span>
                  </label>
                ))}
              </div>
            </div>

            {/* Member filter */}
            {members.length > 0 && (
              <div>
                <div className="flex items-center justify-between mb-2">
                  <label className="text-sm font-medium text-slate-700">
                    Mitglieder einschränken
                  </label>
                  <div className="flex items-center gap-3">
                    <button
                      type="button"
                      onClick={() => setSelectedMemberIds(members.map((m) => m.id))}
                      className="text-xs text-slate-400 hover:text-slate-600"
                    >
                      Alle markieren
                    </button>
                    <button
                      type="button"
                      onClick={() => setSelectedMemberIds([])}
                      className="text-xs text-slate-400 hover:text-slate-600"
                    >
                      Niemanden markieren
                    </button>
                  </div>
                </div>
                <div className="space-y-1.5 max-h-40 overflow-y-auto border border-slate-200 rounded-lg p-3">
                  {members.map((m) => (
                    <label key={m.id} className="flex items-center gap-2 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={selectedMemberIds.includes(m.id)}
                        onChange={() => toggleMember(m.id)}
                        className="w-4 h-4 rounded border-slate-300 text-amber-600 focus:ring-amber-500"
                      />
                      <span className="text-sm text-slate-700">{memberLabel(m)}</span>
                      {m.business_role && (
                        <span className="text-xs text-slate-400">{m.business_role}</span>
                      )}
                    </label>
                  ))}
                </div>
                {selectedMemberIds.length === 0 ? (
                  <p className="text-xs text-red-600 mt-1">
                    Bitte mindestens ein Mitglied auswählen.
                  </p>
                ) : selectedMemberIds.length < members.length ? (
                  <p className="text-xs text-amber-600 mt-1">
                    {selectedMemberIds.length} von {members.length} Mitgliedern ausgewählt
                  </p>
                ) : null}
              </div>
            )}
          </div>
        )}
      </form>
    </div>
  );
}
