"use client";

import { useState, useEffect, useCallback } from "react";
import { zaehlpunktLabel } from "@/lib/zaehlpunkt-label";
import { useSession } from "next-auth/react";
import { useParams } from "next/navigation";
import Link from "next/link";
import {
  EnergySummaryChart,
  EnergyFlowChart,
  FinancialChart,
  MemberEnergyChart,
} from "@/components/energy-charts";
import type { ForecastDayTotal } from "@/components/energy-charts";
import type {
  EnergySummaryRow,
  MonthlyEnergyRow,
  MemberStat,
  Member,
  EEG,
} from "@/lib/api";
import MemberCombobox from "@/components/member-combobox";
import { eegDisplayName } from "@/lib/eeg-display-name";

interface Props {
  params: { eegId: string };
}

type PeriodMode = "year" | "month" | "day" | "custom";
type DataSource = "raw" | "billed";
type Granularity = "day" | "month" | "year" | "15min";

function formatCurrency(amount: number): string {
  return new Intl.NumberFormat("de-AT", { style: "currency", currency: "EUR" }).format(amount);
}

function formatKwh(kwh: number, decimals = 1): string {
  if (kwh >= 100000) {
    return (
      new Intl.NumberFormat("de-AT", { maximumFractionDigits: decimals }).format(kwh / 1000) + " MWh"
    );
  }
  return (
    new Intl.NumberFormat("de-AT", { maximumFractionDigits: decimals }).format(kwh) + " kWh"
  );
}

function KpiCard({ label, value, sub, accent }: { label: string; value: string; sub?: string; accent?: string }) {
  return (
    <div className="bg-white rounded-xl border border-slate-200 p-5">
      <p className="text-xs font-medium text-slate-500 uppercase tracking-wide">{label}</p>
      <p className={`text-2xl font-bold mt-1 ${accent ?? "text-slate-900"}`}>{value}</p>
      {sub && <p className="text-xs text-slate-400 mt-0.5">{sub}</p>}
    </div>
  );
}

function memberRole(s: MemberStat): "Produzent" | "Konsument" | "Prosument" {
  if (s.generation_kwh > 0 && s.consumption_kwh === 0) return "Produzent";
  if (s.generation_kwh > 0 && s.consumption_kwh > 0) return "Prosument";
  return "Konsument";
}

function isoDate(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

function shiftMonth(ym: string, delta: number): string {
  const [y, m] = ym.split("-").map(Number);
  const d = new Date(y, m - 1 + delta, 1);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
}

function shiftDay(iso: string, delta: number): string {
  const [y, m, d] = iso.split("-").map(Number);
  const result = new Date(y, m - 1, d + delta);
  return isoDate(result);
}

function PeriodStepButton({ direction, onClick, title }: { direction: "prev" | "next"; onClick: () => void; title: string }) {
  return (
    <button
      type="button"
      onClick={onClick}
      title={title}
      className="p-1.5 border border-slate-200 rounded-lg text-slate-500 hover:bg-slate-50 hover:text-slate-700 transition-colors"
    >
      <svg className="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}>
        {direction === "prev" ? (
          <path strokeLinecap="round" strokeLinejoin="round" d="M15.75 19.5 8.25 12l7.5-7.5" />
        ) : (
          <path strokeLinecap="round" strokeLinejoin="round" d="M8.25 4.5 15.75 12l-7.5 7.5" />
        )}
      </svg>
    </button>
  );
}

// ── Download helpers ───────────────────────────────────────────────────────

function triggerCSVDownload(rows: (string | number)[][], filename: string) {
  const content = rows
    .map((r) => r.map((c) => `"${String(c).replace(/"/g, '""')}"`).join(";"))
    .join("\r\n");
  const blob = new Blob(["\ufeff" + content], { type: "text/csv;charset=utf-8;" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

async function triggerXLSXDownload(sheets: { name: string; rows: (string | number)[][] }[], filename: string) {
  // Dynamic import to keep initial bundle lean
  const ExcelJS = await import("exceljs");
  const wb = new ExcelJS.Workbook();
  for (const { name, rows } of sheets) {
    const ws = wb.addWorksheet(name);
    for (const row of rows) {
      ws.addRow(row);
    }
  }
  const data = await wb.xlsx.writeBuffer();
  const blob = new Blob([data], {
    type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

function formatPeriodLabel(iso: string, granularity: Granularity): string {
  if (granularity === "15min") {
    const d = new Date(iso);
    return `${d.toISOString().slice(0, 10)} ${String(d.getUTCHours()).padStart(2, "0")}:${String(d.getUTCMinutes()).padStart(2, "0")}`;
  }
  if (granularity === "day") return iso.slice(0, 10);
  if (granularity === "month") return iso.slice(0, 7);
  return iso.slice(0, 4);
}

function DownloadButtons({
  onCSV,
  onXLSX,
}: {
  onCSV: () => void;
  onXLSX: () => void;
}) {
  return (
    <div className="flex items-center gap-1.5">
      <span className="text-xs text-slate-400 mr-0.5">Export:</span>
      <button
        onClick={onCSV}
        className="px-2.5 py-1 text-xs font-medium border border-slate-200 rounded text-slate-600 hover:bg-slate-50 transition-colors"
      >
        CSV
      </button>
      <button
        onClick={onXLSX}
        className="px-2.5 py-1 text-xs font-medium border border-slate-200 rounded text-slate-600 hover:bg-slate-50 transition-colors"
      >
        XLSX
      </button>
    </div>
  );
}

// ── Main page ──────────────────────────────────────────────────────────────

export default function ReportsPage() {
  const { eegId } = useParams<{ eegId: string }>();
  const { data: session } = useSession();

  // Period state
  const currentYear = new Date().getFullYear();
  const [periodMode, setPeriodMode] = useState<PeriodMode>("year");
  const [selectedYear, setSelectedYear] = useState(currentYear);
  const [selectedMonth, setSelectedMonth] = useState(() => {
    const now = new Date();
    return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
  });
  const [selectedDay, setSelectedDay] = useState(isoDate(new Date()));
  const [customFrom, setCustomFrom] = useState(isoDate(new Date(currentYear, 0, 1)));
  const [customTo, setCustomTo] = useState(isoDate(new Date(currentYear, 11, 31)));

  // Source toggle
  const [dataSource, setDataSource] = useState<DataSource>("raw");

  // Member + meter point filter
  const [selectedMemberId, setSelectedMemberId] = useState<string>("");
  const [selectedZaehlpunkt, setSelectedZaehlpunkt] = useState<string>("");
  const [includeL3, setIncludeL3] = useState(false);
  const [members, setMembers] = useState<Member[]>([]);

  // Data
  const [summaryData, setSummaryData] = useState<EnergySummaryRow[]>([]);
  const [monthlyBilled, setMonthlyBilled] = useState<MonthlyEnergyRow[]>([]);
  const [memberStats, setMemberStats] = useState<MemberStat[]>([]);
  const [memberNames, setMemberNames] = useState<Record<string, string>>({});
  const [eegName, setEegName] = useState("");
  const [eeg, setEeg] = useState<EEG | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Forecast (auto-loaded for month view when current/future month is selected)
  const [forecastDailyTotals, setForecastDailyTotals] = useState<ForecastDayTotal[]>([]);

  // Always includes selectedYear so the dropdown stays in sync after navigating
  // outside the default 5-year window via the prev/next buttons.
  const availableYears = Array.from(
    new Set([...Array.from({ length: 5 }, (_, i) => currentYear - i), selectedYear])
  ).sort((a, b) => b - a);

  // Compute date range and granularity from period state
  const getRange = useCallback((): { from: string; to: string; granularity: Granularity } => {
    if (periodMode === "year") {
      return {
        from: `${selectedYear}-01-01`,
        to: `${selectedYear}-12-31`,
        granularity: "month",
      };
    }
    if (periodMode === "month") {
      const [y, m] = selectedMonth.split("-").map(Number);
      const lastDay = new Date(y, m, 0).getDate();
      return {
        from: `${selectedMonth}-01`,
        to: `${selectedMonth}-${String(lastDay).padStart(2, "0")}`,
        granularity: "day",
      };
    }
    if (periodMode === "day") {
      return {
        from: selectedDay,
        to: selectedDay,
        granularity: "15min",
      };
    }
    // custom
    const fromDate = new Date(customFrom);
    const toDate = new Date(customTo);
    const diffDays = (toDate.getTime() - fromDate.getTime()) / (1000 * 60 * 60 * 24);
    const granularity: Granularity = diffDays <= 62 ? "day" : "month";
    return { from: customFrom, to: customTo, granularity };
  }, [periodMode, selectedYear, selectedMonth, selectedDay, customFrom, customTo]);

  const token = session?.accessToken ?? "";
  const authHeaders: Record<string, string> = token
    ? { Authorization: `Bearer ${token}` }
    : {};

  const load = useCallback(async () => {
    if (!session?.accessToken) return;
    setLoading(true);
    setError(null);

    const { from, to, granularity } = getRange();

    try {
      // Always load EEG name + member names (once)
      const [eegRes, membersRes] = await Promise.all([
        fetch(`/api/eegs/${eegId}`, { headers: authHeaders }),
        fetch(`/api/eegs/${eegId}/members`, { headers: authHeaders }),
      ]);
      if (eegRes.ok) {
        const eegData: EEG = await eegRes.json();
        setEeg(eegData);
        setEegName(eegDisplayName(eegData) || "");
      }
      if (membersRes.ok) {
        const memberList: Member[] = await membersRes.json();
        setMembers(memberList);
        setMemberNames(
          Object.fromEntries(
            memberList.map((m) => [m.id, [m.name1, m.name2].filter(Boolean).join(" ")])
          )
        );
      }

      if (dataSource === "raw") {
        const memberParam = selectedMemberId ? `&member_id=${selectedMemberId}` : "";
        const zpParam = selectedZaehlpunkt ? `&zaehlpunkt=${encodeURIComponent(selectedZaehlpunkt)}` : "";
        const l3Param = includeL3 ? "&include_l3=true" : "";
        const [summaryRes, memberStatsRes] = await Promise.all([
          fetch(
            `/api/eegs/${eegId}/energy/summary?from=${from}&to=${to}&granularity=${granularity}${memberParam}${zpParam}${l3Param}`,
            { headers: authHeaders }
          ),
          // Raw mode: use actual readings per member (works for any date range incl. single day)
          fetch(`/api/eegs/${eegId}/energy/members?from=${from}&to=${to}${memberParam}${zpParam}${l3Param}`, {
            headers: authHeaders,
          }),
        ]);
        setSummaryData(summaryRes.ok ? await summaryRes.json() : []);
        setMemberStats(memberStatsRes.ok ? await memberStatsRes.json() : []);
        setMonthlyBilled([]);
      } else {
        // billed — use year view only (invoices are monthly)
        const year = periodMode === "year" ? selectedYear : new Date(from).getFullYear();
        const [energyRes, memberStatsRes] = await Promise.all([
          fetch(`/api/eegs/${eegId}/reports/energy?year=${year}`, { headers: authHeaders }),
          fetch(`/api/eegs/${eegId}/reports/members?from=${from}&to=${to}`, {
            headers: authHeaders,
          }),
        ]);
        setMonthlyBilled(energyRes.ok ? await energyRes.json() : []);
        setMemberStats(memberStatsRes.ok ? await memberStatsRes.json() : []);
        setSummaryData([]);
      }
    } catch (e: unknown) {
      setError((e as Error).message || "Fehler beim Laden der Daten.");
    } finally {
      setLoading(false);
    }
  }, [session, eegId, dataSource, getRange, periodMode, selectedYear, selectedMemberId, selectedZaehlpunkt, includeL3]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    load();
  }, [load]);

  // Auto-fetch forecast when viewing current or future month in raw mode.
  useEffect(() => {
    if (!session?.accessToken || dataSource !== "raw" || periodMode !== "month") {
      setForecastDailyTotals([]);
      return;
    }
    const now = new Date();
    const currentMonthStr = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
    if (selectedMonth < currentMonthStr) {
      setForecastDailyTotals([]);
      return;
    }
    let cancelled = false;
    fetch(`/api/eegs/${eegId}/forecast`, { headers: authHeaders })
      .then((r) => r.json())
      .then((data) => {
        if (cancelled || data.status !== "ok") return;
        // Aggregate hourly entries to daily totals.
        const byDay = new Map<string, { c: number; g: number }>();
        for (const e of data.entries ?? []) {
          const day: string = (e.ts as string).slice(0, 10);
          const acc = byDay.get(day) ?? { c: 0, g: 0 };
          byDay.set(day, {
            c: acc.c + (e.consumption_kwh ?? 0),
            g: acc.g + (e.generation_kwh ?? 0),
          });
        }
        setForecastDailyTotals(
          [...byDay.entries()]
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([day, v]) => ({ day, consumption_kwh: v.c, generation_kwh: v.g }))
        );
      })
      .catch(() => { /* forecast unavailable — silently skip */ });
    return () => { cancelled = true; };
  }, [session, eegId, dataSource, periodMode, selectedMonth]); // eslint-disable-line react-hooks/exhaustive-deps

  const { from, to, granularity } = getRange();

  // Chart colors — per-EEG overrides from settings, falling back to the chart defaults.
  const summaryChartColors = {
    colorAusgetauscht: eeg?.report_chart_color_ausgetauscht || undefined,
    colorRestbedarf: eeg?.report_chart_color_restbedarf || undefined,
    colorEinspeisungEeg: eeg?.report_chart_color_einspeisung_eeg || undefined,
    colorResteinspeisung: eeg?.report_chart_color_resteinspeisung || undefined,
  };
  const flowChartColors = {
    colorEinspeisung: eeg?.report_chart_color_billed_einspeisung || undefined,
    colorBezug: eeg?.report_chart_color_billed_bezug || undefined,
  };
  const financialChartColors = {
    colorEinnahmen: eeg?.report_chart_color_einnahmen || undefined,
    colorGutschriften: eeg?.report_chart_color_gutschriften || undefined,
  };
  const memberChartColors = {
    colorEinspeisung: eeg?.report_chart_color_member_einspeisung || undefined,
    colorBezug: eeg?.report_chart_color_member_bezug || undefined,
  };

  // KPIs from raw summary
  const totalSelf = summaryData.reduce((s, r) => s + r.wh_self, 0);
  const totalCommunity = summaryData.reduce((s, r) => s + r.wh_community, 0);
  const totalConsumption = summaryData.reduce((s, r) => s + r.wh_total_consumption, 0);
  const totalRestbedarf = summaryData.reduce((s, r) => s + r.wh_restbedarf, 0);
  const totalGeneration = summaryData.reduce((s, r) => s + r.wh_total_generation, 0);
  const totalResteinspeisung = summaryData.reduce((s, r) => s + r.wh_resteinspeisung, 0);
  const deckung = totalConsumption > 0 ? (totalSelf / totalConsumption) * 100 : null;

  // KPIs from billed monthly
  const billedConsumption = monthlyBilled.reduce((s, r) => s + r.consumption_kwh, 0);
  const billedGeneration = monthlyBilled.reduce((s, r) => s + r.generation_kwh, 0);
  const billedRevenue = monthlyBilled.reduce((s, r) => s + r.revenue, 0);
  const billedPayouts = monthlyBilled.reduce((s, r) => s + r.payouts, 0);
  const billedSaldo = billedRevenue - billedPayouts;

  // ── Download handlers ──────────────────────────────────────────────────

  function buildEnergyRows(): (string | number)[][] {
    const header = ["Zeitpunkt", "Ausgetauscht (kWh)", "Eingespeist (kWh)", "Gesamtverbrauch (kWh)", "Restbedarf (kWh)"];
    const rows = summaryData.map((r) => [
      formatPeriodLabel(r.period, granularity),
      +r.wh_self.toFixed(3),
      +r.wh_community.toFixed(3),
      +r.wh_total_consumption.toFixed(3),
      +r.wh_restbedarf.toFixed(3),
    ]);
    return [header, ...rows];
  }

  function buildBilledRows(): (string | number)[][] {
    const header = ["Monat", "Bezug (kWh)", "Einspeisung (kWh)", "Einnahmen (€)", "Gutschriften (€)"];
    const rows = monthlyBilled.map((r) => [
      r.month.slice(0, 7),
      +r.consumption_kwh.toFixed(3),
      +r.generation_kwh.toFixed(3),
      +r.revenue.toFixed(2),
      +r.payouts.toFixed(2),
    ]);
    return [header, ...rows];
  }

  function buildMemberRows(): (string | number)[][] {
    const header = dataSource === "billed"
      ? ["Mitglied", "Typ", "Einspeisung (kWh)", "Bezug (kWh)", "Saldo (€)"]
      : ["Mitglied", "Typ", "Bezug EEG (kWh)", "Restbezug (kWh)", "Einsp. EEG (kWh)", "Resteinsp. (kWh)"];
    const rows = displayedMemberStats.map((s) => [
      memberNames[s.member_id] || s.member_id.slice(0, 8),
      memberRole(s),
      ...(dataSource === "billed"
        ? [+s.generation_kwh.toFixed(3), +s.consumption_kwh.toFixed(3), +s.total_amount.toFixed(2)]
        : [
            +s.consumption_kwh.toFixed(3),
            +(s.consumption_total_kwh - s.consumption_kwh).toFixed(3),
            +s.generation_kwh.toFixed(3),
            +(s.generation_total_kwh - s.generation_kwh).toFixed(3),
          ]),
    ]);
    return [header, ...rows];
  }

  const periodLabel = periodMode === "year" ? String(selectedYear)
    : periodMode === "month" ? selectedMonth
    : periodMode === "day" ? selectedDay
    : `${from}_${to}`;

  function handleChartCSV() {
    const rows = dataSource === "raw" ? buildEnergyRows() : buildBilledRows();
    triggerCSVDownload(rows, `energie_${periodLabel}.csv`);
  }

  async function handleChartXLSX() {
    const energyRows = dataSource === "raw" ? buildEnergyRows() : buildBilledRows();
    const sheetName = dataSource === "raw" ? "Energiedaten" : "Abrechnung";
    await triggerXLSXDownload(
      [{ name: sheetName, rows: energyRows }, { name: "Mitglieder", rows: buildMemberRows() }],
      `energie_${periodLabel}.xlsx`
    );
  }

  function handleMemberCSV() {
    triggerCSVDownload(buildMemberRows(), `mitglieder_${periodLabel}.csv`);
  }

  async function handleMemberXLSX() {
    await triggerXLSXDownload(
      [{ name: "Mitglieder", rows: buildMemberRows() }],
      `mitglieder_${periodLabel}.xlsx`
    );
  }

  // In billed mode, filter the member table client-side (raw mode filters via API).
  const displayedMemberStats = dataSource === "billed" && selectedMemberId
    ? memberStats.filter((s) => s.member_id === selectedMemberId)
    : memberStats;

  return (
    <div className="p-8">
      {/* Header */}
      <div className="mb-6">
        <Link href="/eegs" className="text-sm text-slate-500 hover:text-slate-700">
          Energiegemeinschaften
        </Link>
        <span className="text-slate-400 mx-2">/</span>
        <Link href={`/eegs/${eegId}`} className="text-sm text-slate-500 hover:text-slate-700">
          {eegName || eegId}
        </Link>
        <span className="text-slate-400 mx-2">/</span>
        <span className="text-sm text-slate-900 font-medium">Auswertungen</span>
      </div>

      <div className="flex items-start justify-between mb-6 flex-wrap gap-4">
        <div>
          <h1 className="text-2xl font-bold text-slate-900">Auswertungen</h1>
          <p className="text-slate-500 mt-1">
            Energieflüsse für{" "}
            {selectedMemberId && memberNames[selectedMemberId]
              ? memberNames[selectedMemberId]
              : eegName || "diese Energiegemeinschaft"}
          </p>
        </div>

        {/* Source toggle */}
        <div className="flex items-center rounded-lg border border-slate-200 bg-white overflow-hidden text-sm">
          {(["raw", "billed"] as DataSource[]).map((src) => (
            <button
              key={src}
              onClick={() => setDataSource(src)}
              className={`px-4 py-2 font-medium transition-colors ${
                dataSource === src
                  ? "bg-slate-900 text-white"
                  : "text-slate-600 hover:bg-slate-50"
              }`}
            >
              {src === "raw" ? "Ausgetauscht" : "Abgerechnet"}
            </button>
          ))}
        </div>
      </div>

      {/* Period selector */}
      <div className="bg-white border border-slate-200 rounded-xl p-4 mb-6 flex flex-wrap gap-4 items-end">
        {/* Mode tabs */}
        <div className="flex rounded-lg border border-slate-200 overflow-hidden text-sm">
          {(["year", "month", "day", "custom"] as PeriodMode[]).map((mode) => (
            <button
              key={mode}
              onClick={() => setPeriodMode(mode)}
              className={`px-3 py-1.5 font-medium transition-colors ${
                periodMode === mode ? "bg-slate-800 text-white" : "text-slate-600 hover:bg-slate-50"
              }`}
            >
              {mode === "year" ? "Jahr" : mode === "month" ? "Monat" : mode === "day" ? "Tag" : "Zeitraum"}
            </button>
          ))}
        </div>

        {periodMode === "year" && (
          <div className="flex items-center gap-1">
            <PeriodStepButton direction="prev" title="Vorheriges Jahr" onClick={() => setSelectedYear((y) => y - 1)} />
            <select
              value={selectedYear}
              onChange={(e) => setSelectedYear(Number(e.target.value))}
              className="px-3 py-1.5 text-sm border border-slate-200 rounded-lg bg-white text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
            >
              {availableYears.map((y) => (
                <option key={y} value={y}>{y}</option>
              ))}
            </select>
            <PeriodStepButton direction="next" title="Nächstes Jahr" onClick={() => setSelectedYear((y) => y + 1)} />
          </div>
        )}

        {periodMode === "month" && (
          <div className="flex items-center gap-1">
            <PeriodStepButton direction="prev" title="Vorheriger Monat" onClick={() => setSelectedMonth((m) => shiftMonth(m, -1))} />
            <input
              type="month"
              value={selectedMonth}
              onChange={(e) => setSelectedMonth(e.target.value)}
              className="w-40 px-3 py-1.5 text-sm border border-slate-200 rounded-lg text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
            />
            <PeriodStepButton direction="next" title="Nächster Monat" onClick={() => setSelectedMonth((m) => shiftMonth(m, 1))} />
          </div>
        )}

        {periodMode === "day" && (
          <div className="flex items-center gap-2">
            <div className="flex items-center gap-1">
              <PeriodStepButton direction="prev" title="Vorheriger Tag" onClick={() => setSelectedDay((d) => shiftDay(d, -1))} />
              <input
                type="date"
                value={selectedDay}
                onChange={(e) => setSelectedDay(e.target.value)}
                className="px-3 py-1.5 text-sm border border-slate-200 rounded-lg text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
              />
              <PeriodStepButton direction="next" title="Nächster Tag" onClick={() => setSelectedDay((d) => shiftDay(d, 1))} />
            </div>
            <span className="text-xs text-slate-400">15-Minuten-Intervalle</span>
          </div>
        )}

        {periodMode === "custom" && (
          <div className="flex items-center gap-2">
            <input
              type="date"
              value={customFrom}
              onChange={(e) => setCustomFrom(e.target.value)}
              className="px-3 py-1.5 text-sm border border-slate-200 rounded-lg text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
            />
            <span className="text-slate-400 text-sm">bis</span>
            <input
              type="date"
              value={customTo}
              min={customFrom}
              onChange={(e) => setCustomTo(e.target.value)}
              className="px-3 py-1.5 text-sm border border-slate-200 rounded-lg text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
            />
          </div>
        )}

        {/* Member filter */}
        {members.length > 0 && (
          <div className="flex items-center gap-2">
            <label className="text-xs text-slate-500 whitespace-nowrap">Mitglied:</label>
            <MemberCombobox
              members={members}
              value={selectedMemberId}
              onChange={(id) => { setSelectedMemberId(id); setSelectedZaehlpunkt(""); }}
              className="w-56"
            />
            {selectedMemberId && (
              <button
                onClick={() => { setSelectedMemberId(""); setSelectedZaehlpunkt(""); }}
                className="text-xs text-slate-400 hover:text-slate-600"
                title="Filter zurücksetzen"
              >
                ✕
              </button>
            )}
          </div>
        )}

        {/* Meter point filter — only shown when a member with multiple ZPs is selected */}
        {(() => {
          const mp = members.find((m) => m.id === selectedMemberId)?.meter_points ?? [];
          if (!selectedMemberId || mp.length < 2) return null;
          return (
            <div className="flex items-center gap-2">
              <label className="text-xs text-slate-500 whitespace-nowrap">Zählpunkt:</label>
              <select
                value={selectedZaehlpunkt}
                onChange={(e) => setSelectedZaehlpunkt(e.target.value)}
                className="px-3 py-1.5 text-sm border border-slate-200 rounded-lg bg-white text-slate-700 focus:outline-none focus:ring-2 focus:ring-blue-500"
              >
                <option value="">Alle ZP</option>
                {mp.map((p) => (
                  <option key={p.id} value={p.meter_id}>
                    {zaehlpunktLabel(p.meter_id, p.anlagenname)} ({p.direction === "CONSUMPTION" ? "Bezug" : "Einspeisung"})
                  </option>
                ))}
              </select>
              {selectedZaehlpunkt && (
                <button
                  onClick={() => setSelectedZaehlpunkt("")}
                  className="text-xs text-slate-400 hover:text-slate-600"
                  title="ZP-Filter zurücksetzen"
                >
                  ✕
                </button>
              )}
            </div>
          );
        })()}

        {loading && (
          <svg className="animate-spin h-4 w-4 text-slate-400 ml-2" fill="none" viewBox="0 0 24 24">
            <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
            <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
          </svg>
        )}
      </div>

      {error && (
        <div className="mb-6 p-4 bg-red-50 border border-red-200 rounded-lg text-red-700 text-sm">
          {error}
        </div>
      )}

      {/* KPI cards */}
      {dataSource === "raw" ? (
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-7 gap-4 mb-6">
          <KpiCard label="Gesamtverbrauch" value={formatKwh(totalConsumption)} accent="text-blue-700" sub="inkl. Netzanteil" />
          <KpiCard label="Bezug EEG" value={formatKwh(totalSelf)} accent="text-emerald-700" sub="aus EEG-Pool" />
          <KpiCard label="Restbezug" value={formatKwh(totalRestbedarf)} accent="text-amber-700" sub="aus dem Netz" />
          <KpiCard label="EEG-Deckung" value={deckung != null ? `${deckung.toFixed(0)} %` : "—"} sub="Bezug EEG / Gesamt" />
          <KpiCard label="Gesamteinspeisung" value={formatKwh(totalGeneration)} accent="text-indigo-700" sub="physikalisch erzeugt" />
          <KpiCard label="Einspeisung EEG" value={formatKwh(totalCommunity)} accent="text-indigo-600" sub="in EEG-Pool" />
          <KpiCard label="Resteinspeisung" value={formatKwh(totalResteinspeisung)} accent="text-violet-600" sub="ins Netz" />
        </div>
      ) : (
        <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4 mb-6">
          <KpiCard label="Bezug abgr." value={formatKwh(billedConsumption)} accent="text-blue-700" />
          <KpiCard label="Einspeisung abgr." value={formatKwh(billedGeneration)} accent="text-emerald-700" />
          <KpiCard label="Einnahmen" value={formatCurrency(billedRevenue)} accent="text-blue-700" sub="Konsumenten" />
          <KpiCard label="Gutschriften" value={formatCurrency(billedPayouts)} accent="text-amber-700" sub="Produzenten" />
          <KpiCard label="Saldo" value={formatCurrency(billedSaldo)} accent={billedSaldo >= 0 ? "text-emerald-700" : "text-red-600"} sub="Einnahmen − Gutschriften" />
        </div>
      )}

      {/* L3 quality alert */}
      {dataSource === "raw" && (() => {
        const l3Members = displayedMemberStats.filter((s) => s.l3_reading_count > 0);
        if (l3Members.length === 0) return null;
        const names = l3Members
          .map((s) => memberNames[s.member_id] || s.member_id.slice(0, 8))
          .join(", ");
        return (
          <div className="mb-6 flex items-start gap-3 p-4 bg-amber-50 border border-amber-200 rounded-xl text-sm text-amber-800">
            <svg className="w-4 h-4 mt-0.5 shrink-0 text-amber-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126ZM12 15.75h.007v.008H12v-.008Z" />
            </svg>
            <div>
              <p>
                <strong>L3-Messwerte im Zeitraum:</strong> Der Netzbetreiber hat fehlerhafte Messwerte (Qualitätskennzeichen L3) übermittelt — diese werden nicht abgerechnet.
                {" "}Betroffen: {names}.
              </p>
              <label className="mt-2 inline-flex items-center gap-2 cursor-pointer font-medium text-amber-900">
                <input
                  type="checkbox"
                  checked={includeL3}
                  onChange={(e) => setIncludeL3(e.target.checked)}
                  className="h-4 w-4 rounded border-amber-400 text-amber-600 focus:ring-amber-500"
                />
                L3-Werte in dieser Auswertung anzeigen
              </label>
            </div>
          </div>
        );
      })()}

      {/* Main chart */}
      <div className="bg-white rounded-xl border border-slate-200 p-5 mb-6">
        <div className="flex items-center justify-between mb-4 flex-wrap gap-2">
          <h2 className="text-sm font-semibold text-slate-700">
            Energiefluss {periodMode === "year" ? selectedYear : periodMode === "day" ? selectedDay : `${from} – ${to}`}
            {selectedMemberId && memberNames[selectedMemberId] ? ` — ${memberNames[selectedMemberId]}` : ""}
          </h2>
          <DownloadButtons onCSV={handleChartCSV} onXLSX={handleChartXLSX} />
        </div>
        {dataSource === "raw" ? (
          <EnergySummaryChart
            data={summaryData}
            granularity={granularity}
            forecastDailyTotals={forecastDailyTotals}
            from={from}
            to={to}
            {...summaryChartColors}
          />
        ) : (
          <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
            <div>
              <p className="text-xs text-slate-500 mb-2">Bezug / Einspeisung kWh</p>
              <EnergyFlowChart data={monthlyBilled} {...flowChartColors} />
            </div>
            <div>
              <p className="text-xs text-slate-500 mb-2">Finanzen</p>
              <FinancialChart data={monthlyBilled} {...financialChartColors} />
            </div>
          </div>
        )}
      </div>

      {/* Member breakdown */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6 mb-6">
        <div className="bg-white rounded-xl border border-slate-200 p-5 overflow-y-auto" style={{ maxHeight: "400px" }}>
          <h2 className="text-sm font-semibold text-slate-700 mb-4">Mitglieder — Energiemengen</h2>
          <MemberEnergyChart data={displayedMemberStats} memberNames={memberNames} {...memberChartColors} />
        </div>

        <div className="bg-white rounded-xl border border-slate-200 overflow-hidden">
          <div className="px-5 py-4 border-b border-slate-100 flex items-center justify-between">
            <h2 className="text-sm font-semibold text-slate-700">Mitglieder — Details</h2>
            {displayedMemberStats.length > 0 && (
              <DownloadButtons onCSV={handleMemberCSV} onXLSX={handleMemberXLSX} />
            )}
          </div>
          {displayedMemberStats.length === 0 ? (
            <div className="px-5 py-10 text-center text-sm text-slate-400">
              Keine Messdaten für diesen Zeitraum vorhanden.
            </div>
          ) : (
            <div className="overflow-x-auto overflow-y-auto" style={{ maxHeight: "370px" }}>
              <table className="w-full text-sm min-w-[560px]">
                <thead className="sticky top-0 z-10">
                  <tr className="bg-slate-50 border-b border-slate-100">
                    <th className="text-left px-4 py-2.5 text-xs font-medium text-slate-500">Mitglied</th>
                    <th className="text-left px-4 py-2.5 text-xs font-medium text-slate-500">Typ</th>
                    {dataSource === "raw" ? (
                      <>
                        <th className="text-right px-3 py-2.5 text-xs font-medium text-emerald-600">Bezug EEG</th>
                        <th className="text-right px-3 py-2.5 text-xs font-medium text-amber-600">Restbezug</th>
                        <th className="text-right px-3 py-2.5 text-xs font-medium text-indigo-600">Einsp. EEG</th>
                        <th className="text-right px-3 py-2.5 text-xs font-medium text-violet-500">Resteinsp.</th>
                      </>
                    ) : (
                      <>
                        <th className="text-right px-4 py-2.5 text-xs font-medium text-emerald-600">Einspeisung</th>
                        <th className="text-right px-4 py-2.5 text-xs font-medium text-blue-600">Bezug</th>
                        <th className="text-right px-4 py-2.5 text-xs font-medium text-slate-500">Saldo</th>
                      </>
                    )}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-50">
                  {displayedMemberStats.map((s) => (
                    <tr key={s.member_id} className="hover:bg-slate-50 transition-colors">
                      <td className="px-4 py-2.5 font-medium text-slate-800">
                        <span className="flex items-center gap-1.5">
                          {memberNames[s.member_id] || s.member_id.slice(0, 8)}
                          {s.l3_reading_count > 0 && (
                            <span
                              title={`${s.l3_reading_count} L3-Messwert${s.l3_reading_count !== 1 ? "e" : ""} (fehlerhaft, nicht abgerechnet)`}
                              className="text-amber-500 cursor-default"
                            >
                              <svg className="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={2}>
                                <path strokeLinecap="round" strokeLinejoin="round" d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126ZM12 15.75h.007v.008H12v-.008Z" />
                              </svg>
                            </span>
                          )}
                        </span>
                      </td>
                      <td className="px-4 py-2.5">
                        <span className={`text-xs px-1.5 py-0.5 rounded font-medium ${
                          memberRole(s) === "Produzent"
                            ? "bg-emerald-50 text-emerald-700"
                            : memberRole(s) === "Prosument"
                            ? "bg-violet-50 text-violet-700"
                            : "bg-blue-50 text-blue-700"
                        }`}>
                          {memberRole(s)}
                        </span>
                      </td>
                      {dataSource === "raw" ? (
                        <>
                          <td className="px-3 py-2.5 text-right text-emerald-700 font-medium font-mono text-xs">
                            {s.consumption_kwh > 0 ? formatKwh(s.consumption_kwh) : "—"}
                          </td>
                          <td className="px-3 py-2.5 text-right text-amber-600 font-mono text-xs">
                            {s.consumption_total_kwh > 0 ? formatKwh(s.consumption_total_kwh - s.consumption_kwh) : "—"}
                          </td>
                          <td className="px-3 py-2.5 text-right text-indigo-700 font-medium font-mono text-xs">
                            {s.generation_kwh > 0 ? formatKwh(s.generation_kwh) : "—"}
                          </td>
                          <td className="px-3 py-2.5 text-right text-violet-500 font-mono text-xs">
                            {s.generation_total_kwh > 0 ? formatKwh(s.generation_total_kwh - s.generation_kwh) : "—"}
                          </td>
                        </>
                      ) : (
                        <>
                          <td className="px-4 py-2.5 text-right text-emerald-700 font-medium">
                            {s.generation_kwh > 0 ? formatKwh(s.generation_kwh) : "—"}
                          </td>
                          <td className="px-4 py-2.5 text-right text-blue-700 font-medium">
                            {s.consumption_kwh > 0 ? formatKwh(s.consumption_kwh) : "—"}
                          </td>
                          <td className={`px-4 py-2.5 text-right font-medium ${s.total_amount >= 0 ? "text-slate-700" : "text-emerald-700"}`}>
                            {formatCurrency(s.total_amount)}
                          </td>
                        </>
                      )}
                    </tr>
                  ))}
                </tbody>
                <tfoot className="sticky bottom-0 z-10">
                  <tr className="bg-slate-50 border-t border-slate-200">
                    <td colSpan={2} className="px-4 py-2.5 text-xs font-medium text-slate-500">
                      {displayedMemberStats.length} Mitglied{displayedMemberStats.length !== 1 ? "er" : ""}
                    </td>
                    {dataSource === "raw" ? (
                      <>
                        <td className="px-3 py-2.5 text-right text-xs font-bold text-emerald-700">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.consumption_kwh, 0))}
                        </td>
                        <td className="px-3 py-2.5 text-right text-xs font-bold text-amber-600">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.consumption_total_kwh - r.consumption_kwh, 0))}
                        </td>
                        <td className="px-3 py-2.5 text-right text-xs font-bold text-indigo-700">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.generation_kwh, 0))}
                        </td>
                        <td className="px-3 py-2.5 text-right text-xs font-bold text-violet-500">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.generation_total_kwh - r.generation_kwh, 0))}
                        </td>
                      </>
                    ) : (
                      <>
                        <td className="px-4 py-2.5 text-right text-xs font-bold text-emerald-700">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.generation_kwh, 0))}
                        </td>
                        <td className="px-4 py-2.5 text-right text-xs font-bold text-blue-700">
                          {formatKwh(displayedMemberStats.reduce((s, r) => s + r.consumption_kwh, 0))}
                        </td>
                        <td className="px-4 py-2.5 text-right text-xs font-bold text-slate-700">
                          {formatCurrency(displayedMemberStats.reduce((s, r) => s + r.total_amount, 0))}
                        </td>
                      </>
                    )}
                  </tr>
                </tfoot>
              </table>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
