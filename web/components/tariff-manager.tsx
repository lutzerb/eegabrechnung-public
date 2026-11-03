"use client";

import { useState, useEffect, useCallback } from "react";
import TariffMemberAssign from "./tariff-member-assign";
import { useSession } from "next-auth/react";

interface OemagMonthPrice { month: number; pv_price: number; wind_price: number; }
interface OemagYearPrices { year: number; prices: OemagMonthPrice[]; static: boolean; }
interface OemagData { years: OemagYearPrices[]; scraped_at: string; }

interface TariffEntry {
  id?: string;
  valid_from: string;
  valid_until: string;
  energy_price: number;
  producer_price: number;
}

interface TariffSchedule {
  id: string;
  name: string;
  granularity: "annual" | "monthly" | "daily" | "quarter_hour";
  is_active: boolean;
  // Standardtarif der EEG (genau ein EEG-weiter Plan); gilt für Mitglieder ohne Zuweisung
  is_default?: boolean;
  // Anzahl der Mitglieder, denen dieser EEG-weite Plan zugewiesen ist
  assigned_member_count?: number;
  entry_count: number;
  entries?: TariffEntry[];
  // Gebühren-Overrides (Individualtarif oder EEG-weiter Plan, nicht beim Standardtarif) — null/undefined = "EEG-Standard verwenden"
  free_kwh_override?: number | null;
  discount_pct_override?: number | null;
  meter_fee_eur_override?: number | null;
  participation_fee_eur_override?: number | null;
  zaehlpunkts_gebuehr_eur_override?: number | null;
  servicegebuehr_bezug_ct_kwh_override?: number | null;
  servicegebuehr_einspeisung_ct_kwh_override?: number | null;
}

const OVERRIDE_FIELDS: Array<{
  key: "free_kwh_override" | "discount_pct_override" | "meter_fee_eur_override" | "participation_fee_eur_override" | "zaehlpunkts_gebuehr_eur_override" | "servicegebuehr_bezug_ct_kwh_override" | "servicegebuehr_einspeisung_ct_kwh_override";
  label: string;
  unit: string;
  step: string;
}> = [
  { key: "free_kwh_override", label: "Freikontingent", unit: "kWh", step: "0.1" },
  { key: "discount_pct_override", label: "Rabatt", unit: "%", step: "0.1" },
  { key: "meter_fee_eur_override", label: "Fixgebühr", unit: "EUR", step: "0.01" },
  { key: "participation_fee_eur_override", label: "Mitgliedsbeitrag", unit: "EUR", step: "0.01" },
  { key: "zaehlpunkts_gebuehr_eur_override", label: "Zählpunktsgebühr", unit: "EUR/ZP", step: "0.01" },
  { key: "servicegebuehr_bezug_ct_kwh_override", label: "Servicegebühr Bezug", unit: "ct/kWh", step: "0.001" },
  { key: "servicegebuehr_einspeisung_ct_kwh_override", label: "Servicegebühr Einspeisung", unit: "ct/kWh", step: "0.001" },
];

const MONTH_NAMES = ["Jänner","Februar","März","April","Mai","Juni","Juli","August","September","Oktober","November","Dezember"];
const GRANULARITY_LABELS: Record<string, string> = {
  annual: "Jährlich", monthly: "Monatlich", daily: "Täglich", quarter_hour: "15-Minuten",
};

// Billing periods are computed Vienna-local (viennaLoc in billing.go), so tariff
// entry boundaries must be too — a literal UTC calendar boundary (e.g.
// "2026-08-01T00:00:00Z") is 1-2 hours (DST) off from true Vienna midnight,
// which mis-prices the first hour(s) of every month/year with the previous
// entry's price.
function viennaOffsetMinutes(utcGuess: Date): number {
  const dtf = new Intl.DateTimeFormat("en-US", {
    timeZone: "Europe/Vienna",
    hourCycle: "h23",
    year: "numeric", month: "2-digit", day: "2-digit",
    hour: "2-digit", minute: "2-digit", second: "2-digit",
  });
  const parts = Object.fromEntries(dtf.formatToParts(utcGuess).map((p) => [p.type, p.value]));
  const asUTC = Date.UTC(
    Number(parts.year), Number(parts.month) - 1, Number(parts.day),
    Number(parts.hour), Number(parts.minute), Number(parts.second)
  );
  return (asUTC - utcGuess.getTime()) / 60000;
}

// UTC ISO instant corresponding to Vienna-local midnight on the given calendar date.
function viennaMidnightISO(year: number, month: number, day = 1): string {
  const utcGuess = new Date(Date.UTC(year, month - 1, day, 0, 0, 0));
  const offsetMin = viennaOffsetMinutes(utcGuess);
  return new Date(utcGuess.getTime() - offsetMin * 60000).toISOString();
}

// {year, month} of the Vienna-local calendar date a stored UTC instant falls on.
function viennaYearMonth(iso: string): { year: number; month: number } {
  const dtf = new Intl.DateTimeFormat("en-US", {
    timeZone: "Europe/Vienna", year: "numeric", month: "2-digit",
  });
  const parts = Object.fromEntries(dtf.formatToParts(new Date(iso)).map((p) => [p.type, p.value]));
  return { year: Number(parts.year), month: Number(parts.month) };
}

// Build the 12 monthly entries for a given year
function buildMonthlyEntries(year: number, prices: Array<{ energy_price: number; producer_price: number }>): TariffEntry[] {
  return Array.from({ length: 12 }, (_, m) => ({
    valid_from: viennaMidnightISO(year, m + 1),
    valid_until: m === 11
      ? viennaMidnightISO(year + 1, 1)
      : viennaMidnightISO(year, m + 2),
    energy_price: prices[m]?.energy_price ?? 0,
    producer_price: prices[m]?.producer_price ?? 0,
  }));
}

// Build annual entries for a range of years
function buildAnnualEntries(startYear: number, years: number, prices: Array<{ energy_price: number; producer_price: number }>): TariffEntry[] {
  return Array.from({ length: years }, (_, i) => {
    const y = startYear + i;
    return {
      valid_from: viennaMidnightISO(y, 1),
      valid_until: viennaMidnightISO(y + 1, 1),
      energy_price: prices[i]?.energy_price ?? 0,
      producer_price: prices[i]?.producer_price ?? 0,
    };
  });
}

interface EntryEditorProps {
  schedule: TariffSchedule;
  eegEnergyPrice: number;
  eegProducerPrice: number;
  onSave: (entries: TariffEntry[]) => Promise<void>;
  saving: boolean;
  oemagData: OemagData | null;
}

function MonthlyEditor({ schedule, eegEnergyPrice, eegProducerPrice, onSave, saving, oemagData }: EntryEditorProps) {
  const currentYear = new Date().getFullYear();
  const [year, setYear] = useState(() => {
    const entries = schedule.entries ?? [];
    if (entries.length > 0) return viennaYearMonth(entries[0].valid_from).year;
    return currentYear;
  });
  // prices[month] = {energy_price, producer_price}
  const [prices, setPrices] = useState<Array<{ energy_price: number; producer_price: number }>>(
    () => Array.from({ length: 12 }, () => ({ energy_price: eegEnergyPrice, producer_price: eegProducerPrice }))
  );

  // Load existing entries for selected year when schedule or year changes
  useEffect(() => {
    const entries = schedule.entries ?? [];
    const newPrices = Array.from({ length: 12 }, (_, m) => {
      const e = entries.find((e) => {
        const ym = viennaYearMonth(e.valid_from);
        return ym.year === year && ym.month === m + 1;
      });
      return e ? { energy_price: e.energy_price, producer_price: e.producer_price }
               : { energy_price: eegEnergyPrice, producer_price: eegProducerPrice };
    });
    setPrices(newPrices);
  }, [schedule.id, year, eegEnergyPrice, eegProducerPrice]); // eslint-disable-line react-hooks/exhaustive-deps

  const [diff, setDiff] = useState<string>("");

  const setPrice = (month: number, field: "energy_price" | "producer_price", val: string) => {
    setPrices((prev) => {
      const next = [...prev];
      next[month] = { ...next[month], [field]: parseFloat(val) || 0 };
      return next;
    });
  };

  // Fill all months with value from month 0
  const fillDown = (field: "energy_price" | "producer_price") => {
    const val = prices[0][field];
    setPrices((prev) => prev.map((p) => ({ ...p, [field]: val })));
  };

  const applyDiff = () => {
    const d = parseFloat(diff);
    if (isNaN(d)) return;
    setPrices((prev) => prev.map((p) => ({ ...p, energy_price: parseFloat((p.producer_price + d).toFixed(3)) })));
  };

  const fillFromOemag = (priceType: "pv" | "wind") => {
    const yearData = oemagData?.years.find((y) => y.year === year);
    if (!yearData) return;
    const d = parseFloat(diff);
    const hasDiff = !isNaN(d);
    setPrices((prev) => prev.map((p, m) => {
      const mp = yearData.prices.find((x) => x.month === m + 1);
      if (!mp) return p;
      const producer = priceType === "pv" ? mp.pv_price : mp.wind_price;
      return {
        ...p,
        producer_price: producer,
        energy_price: hasDiff ? parseFloat((producer + d).toFixed(3)) : p.energy_price,
      };
    }));
  };

  const handleSave = () => {
    const entries = buildMonthlyEntries(year, prices);
    onSave(entries);
  };

  const yearOptions = Array.from({ length: 8 }, (_, i) => currentYear - 2 + i);

  return (
    <div>
      <div className="flex items-center gap-3 mb-4">
        <label className="text-sm font-medium text-slate-700">Jahr:</label>
        <div className="flex items-center gap-1">
          <button onClick={() => setYear((y) => y - 1)} className="p-1 text-slate-400 hover:text-slate-700">&#8249;</button>
          <select value={year} onChange={(e) => setYear(Number(e.target.value))}
            className="px-2 py-1 border border-slate-300 rounded text-sm bg-white">
            {yearOptions.map((y) => <option key={y} value={y}>{y}</option>)}
          </select>
          <button onClick={() => setYear((y) => y + 1)} className="p-1 text-slate-400 hover:text-slate-700">&#8250;</button>
        </div>
      </div>

      <div className="flex items-center gap-2 mb-3 p-3 bg-slate-50 rounded-lg border border-slate-200">
        <span className="text-xs font-medium text-slate-600 whitespace-nowrap">Bezug = Einspeisung +</span>
        <input
          type="number" step="0.001" min="0" value={diff}
          onChange={(e) => setDiff(e.target.value)}
          placeholder="z.B. 3.00"
          className="w-24 px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right"
        />
        <span className="text-xs text-slate-500">ct/kWh</span>
        <button onClick={applyDiff} disabled={diff === "" || isNaN(parseFloat(diff))}
          className="px-3 py-1 text-xs font-medium text-white bg-blue-700 rounded hover:bg-blue-800 disabled:opacity-40 transition-colors">
          Alle Monate setzen
        </button>
      </div>

      {oemagData?.years.find((y) => y.year === year) && (
        <div className="flex items-center gap-2 mb-3 p-3 bg-amber-50 rounded-lg border border-amber-200 flex-wrap">
          <span className="text-xs font-medium text-amber-800 whitespace-nowrap">OeMAG {year} → Einspeisung:</span>
          <button onClick={() => fillFromOemag("pv")}
            className="px-3 py-1 text-xs font-medium text-green-800 bg-green-50 border border-green-200 rounded hover:bg-green-100 transition-colors">
            PV
          </button>
          <button onClick={() => fillFromOemag("wind")}
            className="px-3 py-1 text-xs font-medium text-green-800 bg-green-50 border border-green-200 rounded hover:bg-green-100 transition-colors">
            Wind
          </button>
          {!isNaN(parseFloat(diff)) && (
            <span className="text-xs text-amber-700">+ Bezug wird auto-berechnet</span>
          )}
        </div>
      )}

      <table className="w-full text-sm border border-slate-200 rounded-lg overflow-hidden">
        <thead>
          <tr className="bg-slate-50">
            <th className="text-left px-3 py-2 font-medium text-slate-600 w-32">Monat</th>
            <th className="px-3 py-2 font-medium text-slate-600">
              <div className="flex items-center justify-between">
                <span>Bezug (ct/kWh)</span>
                <button onClick={() => fillDown("energy_price")} title="Alle auf ersten Wert setzen"
                  className="text-xs text-blue-600 hover:text-blue-800 font-normal">&#8595; alle</button>
              </div>
            </th>
            <th className="px-3 py-2 font-medium text-slate-600">
              <div className="flex items-center justify-between">
                <span>Einspeisung (ct/kWh)</span>
                <button onClick={() => fillDown("producer_price")} title="Alle auf ersten Wert setzen"
                  className="text-xs text-blue-600 hover:text-blue-800 font-normal">&#8595; alle</button>
              </div>
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {MONTH_NAMES.map((name, m) => (
            <tr key={m} className="hover:bg-slate-50">
              <td className="px-3 py-2 text-slate-700 font-medium">{name} {year}</td>
              <td className="px-3 py-1.5">
                <input type="number" step="0.001" min="0" value={prices[m].energy_price}
                  onChange={(e) => setPrice(m, "energy_price", e.target.value)}
                  className="w-full px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right" />
              </td>
              <td className="px-3 py-1.5">
                <input type="number" step="0.001" min="0" value={prices[m].producer_price}
                  onChange={(e) => setPrice(m, "producer_price", e.target.value)}
                  className="w-full px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <div className="mt-4 flex items-center justify-between">
        <p className="text-xs text-slate-400">Einträge werden für {year} gespeichert. Andere Jahre bleiben unverändert.</p>
        <button onClick={handleSave} disabled={saving}
          className="px-5 py-2 bg-blue-700 text-white text-sm font-medium rounded-lg hover:bg-blue-800 disabled:opacity-50 transition-colors">
          {saving ? "Speichern..." : `${year} speichern`}
        </button>
      </div>
    </div>
  );
}

function AnnualEditor({ schedule, eegEnergyPrice, eegProducerPrice, onSave, saving, oemagData }: EntryEditorProps) {
  const currentYear = new Date().getFullYear();
  const START_YEAR = currentYear - 3;
  const NUM_YEARS = 8;

  const [prices, setPrices] = useState<Array<{ energy_price: number; producer_price: number }>>(
    () => Array.from({ length: NUM_YEARS }, () => ({ energy_price: eegEnergyPrice, producer_price: eegProducerPrice }))
  );

  useEffect(() => {
    const entries = schedule.entries ?? [];
    const newPrices = Array.from({ length: NUM_YEARS }, (_, i) => {
      const y = START_YEAR + i;
      const e = entries.find((e) => viennaYearMonth(e.valid_from).year === y);
      return e ? { energy_price: e.energy_price, producer_price: e.producer_price }
               : { energy_price: eegEnergyPrice, producer_price: eegProducerPrice };
    });
    setPrices(newPrices);
  }, [schedule.id, eegEnergyPrice, eegProducerPrice]); // eslint-disable-line react-hooks/exhaustive-deps

  const [diff, setDiff] = useState<string>("");

  const setPrice = (i: number, field: "energy_price" | "producer_price", val: string) => {
    setPrices((prev) => {
      const next = [...prev];
      next[i] = { ...next[i], [field]: parseFloat(val) || 0 };
      return next;
    });
  };

  const applyDiff = () => {
    const d = parseFloat(diff);
    if (isNaN(d)) return;
    setPrices((prev) => prev.map((p) => ({ ...p, energy_price: parseFloat((p.producer_price + d).toFixed(3)) })));
  };

  const fillFromOemag = (priceType: "pv" | "wind") => {
    const d = parseFloat(diff);
    const hasDiff = !isNaN(d);
    setPrices((prev) => prev.map((p, i) => {
      const y = START_YEAR + i;
      const yearData = oemagData?.years.find((yd) => yd.year === y);
      if (!yearData || yearData.prices.length === 0) return p;
      const vals = yearData.prices.map((mp) => priceType === "pv" ? mp.pv_price : mp.wind_price);
      const producer = parseFloat((vals.reduce((a, b) => a + b, 0) / vals.length).toFixed(3));
      return {
        ...p,
        producer_price: producer,
        energy_price: hasDiff ? parseFloat((producer + d).toFixed(3)) : p.energy_price,
      };
    }));
  };

  const handleSave = () => onSave(buildAnnualEntries(START_YEAR, NUM_YEARS, prices));

  return (
    <div>
      {oemagData && (
        <div className="flex items-center gap-2 mb-3 p-3 bg-amber-50 rounded-lg border border-amber-200 flex-wrap">
          <span className="text-xs font-medium text-amber-800 whitespace-nowrap">OeMAG Jahresdurchschnitt → Einspeisung:</span>
          <button onClick={() => fillFromOemag("pv")}
            className="px-3 py-1 text-xs font-medium text-green-800 bg-green-50 border border-green-200 rounded hover:bg-green-100 transition-colors">
            PV
          </button>
          <button onClick={() => fillFromOemag("wind")}
            className="px-3 py-1 text-xs font-medium text-green-800 bg-green-50 border border-green-200 rounded hover:bg-green-100 transition-colors">
            Wind
          </button>
          {!isNaN(parseFloat(diff)) && (
            <span className="text-xs text-amber-700">+ Bezug wird auto-berechnet</span>
          )}
        </div>
      )}
      <div className="flex items-center gap-2 mb-3 p-3 bg-slate-50 rounded-lg border border-slate-200">
        <span className="text-xs font-medium text-slate-600 whitespace-nowrap">Bezug = Einspeisung +</span>
        <input
          type="number" step="0.001" min="0" value={diff}
          onChange={(e) => setDiff(e.target.value)}
          placeholder="z.B. 3.00"
          className="w-24 px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right"
        />
        <span className="text-xs text-slate-500">ct/kWh</span>
        <button onClick={applyDiff} disabled={diff === "" || isNaN(parseFloat(diff))}
          className="px-3 py-1 text-xs font-medium text-white bg-blue-700 rounded hover:bg-blue-800 disabled:opacity-40 transition-colors">
          Alle Jahre setzen
        </button>
      </div>

      <table className="w-full text-sm border border-slate-200 rounded-lg overflow-hidden">
        <thead>
          <tr className="bg-slate-50">
            <th className="text-left px-3 py-2 font-medium text-slate-600 w-24">Jahr</th>
            <th className="px-3 py-2 font-medium text-slate-600">Bezug (ct/kWh)</th>
            <th className="px-3 py-2 font-medium text-slate-600">Einspeisung (ct/kWh)</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {Array.from({ length: NUM_YEARS }, (_, i) => {
            const y = START_YEAR + i;
            const isCurrent = y === currentYear;
            return (
              <tr key={y} className={isCurrent ? "bg-blue-50" : "hover:bg-slate-50"}>
                <td className={`px-3 py-2 font-medium ${isCurrent ? "text-blue-700" : "text-slate-700"}`}>
                  {y}{isCurrent && <span className="ml-1 text-xs font-normal text-blue-500">aktuell</span>}
                </td>
                <td className="px-3 py-1.5">
                  <input type="number" step="0.001" min="0" value={prices[i].energy_price}
                    onChange={(e) => setPrice(i, "energy_price", e.target.value)}
                    className="w-full px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right" />
                </td>
                <td className="px-3 py-1.5">
                  <input type="number" step="0.001" min="0" value={prices[i].producer_price}
                    onChange={(e) => setPrice(i, "producer_price", e.target.value)}
                    className="w-full px-2 py-1 border border-slate-300 rounded text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 text-right" />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      <div className="mt-4 flex items-center justify-between">
        <p className="text-xs text-slate-400">Zeigt {START_YEAR}&#8211;{START_YEAR + NUM_YEARS - 1}. Alle Jahre werden zusammen gespeichert.</p>
        <button onClick={handleSave} disabled={saving}
          className="px-5 py-2 bg-blue-700 text-white text-sm font-medium rounded-lg hover:bg-blue-800 disabled:opacity-50 transition-colors">
          {saving ? "Speichern..." : "Alle Jahre speichern"}
        </button>
      </div>
    </div>
  );
}

interface TariffManagerProps {
  eegId: string;
  eegEnergyPrice: number;
  eegProducerPrice: number;
  /** When set, manages Individualtarife (member-specific tariffs) for this member instead of the EEG default. */
  memberId?: string;
}

export default function TariffManager({ eegId, eegEnergyPrice, eegProducerPrice, memberId }: TariffManagerProps) {
  const { data: session } = useSession();
  const [schedules, setSchedules] = useState<TariffSchedule[]>([]);
  const [selected, setSelected] = useState<TariffSchedule | null>(null);
  const [loadingList, setLoadingList] = useState(true);
  const [loadingEntries, setLoadingEntries] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [showCreate, setShowCreate] = useState(false);
  const [newName, setNewName] = useState("");
  const [newGranularity, setNewGranularity] = useState<string>("monthly");
  const [creating, setCreating] = useState(false);
  const [oemagData, setOemagData] = useState<OemagData | null>(null);
  const [oemagRefreshing, setOemagRefreshing] = useState(false);
  const [showOemag, setShowOemag] = useState(false);
  const [overrides, setOverrides] = useState<Record<string, number | null>>({});
  const [savingOverrides, setSavingOverrides] = useState(false);

  const basePath = memberId ? `/api/eegs/${eegId}/members/${memberId}/tariffs` : `/api/eegs/${eegId}/tariffs`;
  const authHeaders = { Authorization: `Bearer ${session?.accessToken ?? ""}`, "Content-Type": "application/json" };

  const fetchOemag = useCallback(async () => {
    if (!session?.accessToken) return;
    try {
      const res = await fetch("/api/oemag/marktpreis", { headers: authHeaders });
      if (res.ok) setOemagData(await res.json());
    } catch { /* ignore */ }
  }, [session?.accessToken]); // eslint-disable-line react-hooks/exhaustive-deps

  const refreshOemag = async () => {
    setOemagRefreshing(true);
    try {
      await fetch("/api/oemag/refresh", { method: "POST", headers: authHeaders });
      await fetchOemag();
    } catch { /* ignore */ }
    finally { setOemagRefreshing(false); }
  };

  useEffect(() => { fetchOemag(); }, [fetchOemag]);

  const fetchSchedules = useCallback(async () => {
    if (!session?.accessToken) return;
    setLoadingList(true);
    try {
      const res = await fetch(basePath, { headers: authHeaders });
      const data = await res.json();
      setSchedules(Array.isArray(data) ? data : []);
    } catch { setError("Fehler beim Laden der Tarifpläne."); }
    finally { setLoadingList(false); }
  }, [basePath, session?.accessToken]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => { fetchSchedules(); }, [fetchSchedules]);

  const selectSchedule = async (s: TariffSchedule) => {
    setLoadingEntries(true);
    setSelected(null);
    setSuccess(null);
    setError(null);
    try {
      const res = await fetch(`${basePath}/${s.id}`, { headers: authHeaders });
      const data = await res.json();
      setSelected(data);
      setOverrides({
        free_kwh_override: data.free_kwh_override ?? null,
        discount_pct_override: data.discount_pct_override ?? null,
        meter_fee_eur_override: data.meter_fee_eur_override ?? null,
        participation_fee_eur_override: data.participation_fee_eur_override ?? null,
        zaehlpunkts_gebuehr_eur_override: data.zaehlpunkts_gebuehr_eur_override ?? null,
        servicegebuehr_bezug_ct_kwh_override: data.servicegebuehr_bezug_ct_kwh_override ?? null,
        servicegebuehr_einspeisung_ct_kwh_override: data.servicegebuehr_einspeisung_ct_kwh_override ?? null,
      });
    } catch { setError("Fehler beim Laden der Einträge."); }
    finally { setLoadingEntries(false); }
  };

  const handleCreate = async () => {
    if (!newName.trim()) return;
    setCreating(true);
    try {
      const res = await fetch(basePath, {
        method: "POST", headers: authHeaders,
        body: JSON.stringify({ name: newName.trim(), granularity: newGranularity }),
      });
      const data = await res.json();
      setSchedules((prev) => [data, ...prev]);
      setNewName(""); setShowCreate(false);
      await selectSchedule(data);
    } catch { setError("Fehler beim Erstellen."); }
    finally { setCreating(false); }
  };

  const apiError = async (res: Response, fallback: string) => {
    try {
      const data = await res.json();
      return data?.error || fallback;
    } catch { return fallback; }
  };

  // Reload the list (activation can change is_default/assigned counts on other plans too)
  // and keep the editor's header badges in sync.
  const reloadList = async () => {
    const res = await fetch(basePath, { headers: authHeaders });
    const data = await res.json();
    const list: TariffSchedule[] = Array.isArray(data) ? data : [];
    setSchedules(list);
    setSelected((prev) => {
      if (!prev) return prev;
      const u = list.find((x) => x.id === prev.id);
      return u ? { ...prev, is_active: u.is_active, is_default: u.is_default, assigned_member_count: u.assigned_member_count } : prev;
    });
  };

  const handleDelete = async (id: string) => {
    if (!confirm("Tarifplan wirklich löschen?")) return;
    setError(null);
    try {
      const res = await fetch(`${basePath}/${id}`, { method: "DELETE", headers: authHeaders });
      if (!res.ok) { setError(await apiError(res, "Löschen fehlgeschlagen.")); return; }
      setSchedules((prev) => prev.filter((s) => s.id !== id));
      if (selected?.id === id) setSelected(null);
    } catch { setError("Löschen fehlgeschlagen."); }
  };

  const handleActivate = async (s: TariffSchedule) => {
    setError(null);
    try {
      const res = await fetch(`${basePath}/${s.id}/activate`, { method: s.is_active ? "DELETE" : "POST", headers: authHeaders });
      if (!res.ok) { setError(await apiError(res, "Fehler beim Aktivieren.")); return; }
      await reloadList();
    } catch { setError("Fehler beim Aktivieren."); }
  };

  const handleSetDefault = async (s: TariffSchedule) => {
    setError(null);
    try {
      const res = await fetch(`${basePath}/${s.id}/default`, { method: "POST", headers: authHeaders });
      if (!res.ok) { setError(await apiError(res, "Fehler beim Setzen des Standardtarifs.")); return; }
      await reloadList();
      if (selected?.id === s.id) await selectSchedule(s);
    } catch { setError("Fehler beim Setzen des Standardtarifs."); }
  };

  const handleSaveEntries = async (entries: TariffEntry[]) => {
    if (!selected) return;
    setSaving(true);
    setError(null);
    setSuccess(null);
    try {
      const res = await fetch(`${basePath}/${selected.id}/entries`, {
        method: "PUT", headers: authHeaders, body: JSON.stringify(entries),
      });
      if (!res.ok) throw new Error("Speichern fehlgeschlagen");
      const data = await res.json();
      setSuccess(`${data.saved} Einträge gespeichert.`);
      // Reload entries so editor stays in sync
      await selectSchedule(selected);
      setSchedules((prev) => prev.map((s) => s.id === selected.id ? { ...s, entry_count: data.saved } : s));
    } catch (e: unknown) { setError((e as Error).message); }
    finally { setSaving(false); }
  };

  const handleSaveOverrides = async () => {
    if (!selected) return;
    setSavingOverrides(true);
    setError(null);
    setSuccess(null);
    try {
      const res = await fetch(`${basePath}/${selected.id}`, {
        method: "PUT", headers: authHeaders,
        body: JSON.stringify({ name: selected.name, granularity: selected.granularity, ...overrides }),
      });
      if (!res.ok) throw new Error(await apiError(res, "Speichern fehlgeschlagen"));
      setSuccess(memberId ? "Individualtarif-Overrides gespeichert." : "Gebühren-Overrides gespeichert.");
      setSelected((prev) => prev ? { ...prev, ...overrides } : null);
      setSchedules((prev) => prev.map((s) => s.id === selected.id ? { ...s, ...overrides } : s));
    } catch (e: unknown) { setError((e as Error).message); }
    finally { setSavingOverrides(false); }
  };

  return (
    <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
      {/* Left: schedule list */}
      <div className="space-y-3">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold text-slate-700 uppercase tracking-wide">Pläne</h2>
          <button onClick={() => setShowCreate(!showCreate)}
            className="px-3 py-1.5 text-xs font-medium text-white bg-blue-700 rounded-lg hover:bg-blue-800 transition-colors">
            + Neu
          </button>
        </div>

        {showCreate && (
          <div className="bg-white rounded-xl border border-slate-200 p-4 space-y-3">
            <p className="text-sm font-medium text-slate-900">Neuer Tarifplan</p>
            <input type="text" placeholder="Name (z.B. Jahrestarif 2026)" value={newName}
              onChange={(e) => setNewName(e.target.value)}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-sm focus:outline-none focus:ring-2 focus:ring-blue-500" />
            <select value={newGranularity} onChange={(e) => setNewGranularity(e.target.value)}
              className="w-full px-3 py-2 border border-slate-300 rounded-lg text-sm bg-white focus:outline-none focus:ring-2 focus:ring-blue-500">
              <option value="monthly">Monatlich</option>
              <option value="annual">Jährlich</option>
              <option value="daily">Täglich (Import)</option>
              <option value="quarter_hour">15-Minuten (Import)</option>
            </select>
            <div className="flex gap-2">
              <button onClick={handleCreate} disabled={!newName.trim() || creating}
                className="flex-1 px-3 py-1.5 text-sm font-medium text-white bg-blue-700 rounded-lg hover:bg-blue-800 disabled:opacity-50 transition-colors">
                {creating ? "Erstelle..." : "Erstellen"}
              </button>
              <button onClick={() => setShowCreate(false)}
                className="px-3 py-1.5 text-sm font-medium text-slate-600 border border-slate-300 rounded-lg hover:bg-slate-50">
                Abbrechen
              </button>
            </div>
          </div>
        )}

        {loadingList ? (
          <div className="text-sm text-slate-400 text-center py-8">Lade...</div>
        ) : schedules.length === 0 ? (
          <div className="bg-white rounded-xl border border-slate-200 px-4 py-8 text-center text-sm text-slate-400">
            Noch keine Tarifpläne. Erstellen Sie Ihren ersten Plan.
          </div>
        ) : (
          schedules.map((s) => (
            <div key={s.id}
              onClick={() => selectSchedule(s)}
              className={`bg-white rounded-xl border cursor-pointer p-4 transition-all ${
                selected?.id === s.id ? "border-blue-400 ring-2 ring-blue-100" : "border-slate-200 hover:border-slate-300"
              }`}>
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <p className="font-medium text-slate-900 text-sm truncate">{s.name}</p>
                  <div className="flex items-center gap-2 mt-1 flex-wrap">
                    <span className="text-xs px-1.5 py-0.5 bg-slate-100 text-slate-600 rounded">
                      {GRANULARITY_LABELS[s.granularity] ?? s.granularity}
                    </span>
                    <span className="text-xs text-slate-400">{s.entry_count ?? 0} Einträge</span>
                    {s.is_default && (
                      <span className="text-xs px-1.5 py-0.5 bg-blue-50 text-blue-700 border border-blue-200 rounded font-medium">
                        Standard
                      </span>
                    )}
                    {s.is_active && (
                      <span className="text-xs px-1.5 py-0.5 bg-emerald-50 text-emerald-700 border border-emerald-200 rounded font-medium">
                        Aktiv
                      </span>
                    )}
                    {!memberId && (s.assigned_member_count ?? 0) > 0 && (
                      <span className="text-xs text-slate-500">
                        {s.assigned_member_count} {s.assigned_member_count === 1 ? "Mitglied" : "Mitglieder"}
                      </span>
                    )}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-1.5 mt-3" onClick={(e) => e.stopPropagation()}>
                {!memberId && !s.is_default && (
                  <button onClick={() => handleSetDefault(s)}
                    title="Gilt für alle Mitglieder ohne eigene Zuweisung"
                    className="px-2 py-1 text-xs font-medium text-blue-700 bg-blue-50 border border-blue-200 rounded hover:bg-blue-100 transition-colors">
                    Als Standard
                  </button>
                )}
                <button onClick={() => handleActivate(s)}
                  disabled={!memberId && !!s.is_default}
                  title={!memberId && s.is_default ? "Der Standardtarif bleibt immer aktiv" : undefined}
                  className={`flex-1 px-2 py-1 text-xs font-medium rounded transition-colors disabled:opacity-50 disabled:cursor-not-allowed ${
                    s.is_active
                      ? "bg-emerald-50 text-emerald-700 border border-emerald-200 hover:bg-emerald-100"
                      : "bg-slate-50 text-slate-600 border border-slate-200 hover:bg-slate-100"
                  }`}>
                  {s.is_active ? "Deaktivieren" : "Aktivieren"}
                </button>
                <button onClick={() => handleDelete(s.id)}
                  className="px-2 py-1 text-xs font-medium text-red-600 bg-red-50 border border-red-200 rounded hover:bg-red-100 transition-colors">
                  Löschen
                </button>
              </div>
            </div>
          ))
        )}
      </div>

      {/* Right: entry editor */}
      <div className="lg:col-span-2">
        {/* OeMAG Panel */}
        {oemagData && (
          <div className="mb-4 bg-amber-50 border border-amber-200 rounded-xl overflow-hidden">
            <button
              onClick={() => setShowOemag((v) => !v)}
              className="w-full flex items-center justify-between px-4 py-3 text-sm font-medium text-amber-900 hover:bg-amber-100 transition-colors"
            >
              <span className="flex items-center gap-2">
                <span>OeMAG Marktpreise</span>
                <span className="text-xs font-normal text-amber-700">
                  Stand {new Date(oemagData.scraped_at).toLocaleDateString("de-AT")}
                </span>
              </span>
              <div className="flex items-center gap-2">
                <button
                  onClick={(e) => { e.stopPropagation(); refreshOemag(); }}
                  disabled={oemagRefreshing}
                  className="px-2.5 py-1 text-xs font-medium bg-white border border-amber-300 text-amber-800 rounded hover:bg-amber-50 disabled:opacity-50 transition-colors"
                >
                  {oemagRefreshing ? "..." : "↻ Aktualisieren"}
                </button>
                <span className="text-amber-500">{showOemag ? "▲" : "▼"}</span>
              </div>
            </button>
            {showOemag && (
              <div className="px-4 pb-4 overflow-x-auto">
                {[...oemagData.years].reverse().map((yp) => (
                  <div key={yp.year} className="mb-3">
                    <p className="text-xs font-semibold text-amber-800 mb-1">{yp.year}{yp.static && " (historisch)"}</p>
                    <table className="text-xs border-collapse">
                      <thead>
                        <tr className="bg-amber-100">
                          <th className="text-left px-2 py-1 font-medium text-amber-800 border border-amber-200">Monat</th>
                          <th className="text-right px-2 py-1 font-medium text-amber-800 border border-amber-200">PV & andere</th>
                          <th className="text-right px-2 py-1 font-medium text-amber-800 border border-amber-200">Wind</th>
                        </tr>
                      </thead>
                      <tbody>
                        {yp.prices.map((p) => (
                          <tr key={p.month}>
                            <td className="px-2 py-1 border border-amber-200 text-amber-900">
                              {["","Jän","Feb","Mär","Apr","Mai","Jun","Jul","Aug","Sep","Okt","Nov","Dez"][p.month]}
                            </td>
                            <td className="px-2 py-1 border border-amber-200 text-right tabular-nums text-amber-900">
                              {p.pv_price.toFixed(3).replace(".", ",")} ct
                            </td>
                            <td className="px-2 py-1 border border-amber-200 text-right tabular-nums text-amber-900">
                              {p.wind_price.toFixed(3).replace(".", ",")} ct
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {(error || success) && (
          <div className={`mb-4 p-3 rounded-lg text-sm ${error ? "bg-red-50 border border-red-200 text-red-700" : "bg-green-50 border border-green-200 text-green-700"}`}>
            {error || success}
          </div>
        )}

        {!selected && !loadingEntries && (
          <div className="bg-white rounded-xl border border-slate-200 p-12 text-center text-slate-400">
            <svg className="mx-auto w-12 h-12 mb-3 text-slate-300" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={1.5}
                d="M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2" />
            </svg>
            <p className="font-medium text-slate-600">Tarifplan auswählen</p>
            <p className="text-sm mt-1">Klicken Sie links auf einen Plan, um die Preiseinträge zu bearbeiten.</p>
          </div>
        )}

        {loadingEntries && (
          <div className="bg-white rounded-xl border border-slate-200 p-12 text-center text-slate-400">
            Lade Einträge...
          </div>
        )}

        {selected && !loadingEntries && (
          <div className="bg-white rounded-xl border border-slate-200 p-6">
            <div className="flex items-center gap-3 mb-6">
              <div>
                <div className="flex items-center gap-2">
                  <h2 className="font-semibold text-slate-900">{selected.name}</h2>
                  {selected.is_default && (
                    <span className="text-xs px-1.5 py-0.5 bg-blue-50 text-blue-700 border border-blue-200 rounded font-medium">
                      Standardtarif &#8212; gilt für alle ohne Zuweisung
                    </span>
                  )}
                  {selected.is_active && !selected.is_default && (
                    <span className="text-xs px-1.5 py-0.5 bg-emerald-50 text-emerald-700 border border-emerald-200 rounded font-medium">
                      {memberId ? "Aktiv \u2014 wird für Abrechnung verwendet" : "Aktiv \u2014 Mitgliedern zuweisbar"}
                    </span>
                  )}
                  {!memberId && !selected.is_active && (
                    <span className="text-xs px-1.5 py-0.5 bg-slate-100 text-slate-500 border border-slate-200 rounded font-medium">
                      Inaktiv &#8212; nicht zuweisbar
                    </span>
                  )}
                </div>
                <p className="text-sm text-slate-500 mt-0.5">
                  {GRANULARITY_LABELS[selected.granularity]} &#183; Preise in ct/kWh (netto)
                </p>
              </div>
            </div>

            {!memberId && (selected.is_active || selected.is_default) && (
              <TariffMemberAssign eegId={eegId} schedule={selected} onAssigned={reloadList} />
            )}

            {(memberId || !selected.is_default) && (
              <div className="mb-6 rounded-lg bg-amber-50 border border-amber-200 p-4">
                <p className="text-sm font-medium text-amber-900 mb-1">
                  {memberId ? "Individualtarif-Overrides" : "Gebühren-Overrides dieses Tarifplans"}
                </p>
                <p className="text-xs text-amber-700 mb-3">
                  Nur angehakte Felder überschreiben den EEG-Standard. Nicht angehakte Felder verwenden weiterhin die EEG-Einstellung.
                  {!memberId && " Gilt für alle Mitglieder, denen dieser Plan zugewiesen ist."}
                </p>
                <div className="space-y-2">
                  {OVERRIDE_FIELDS.map(({ key, label, unit, step }) => {
                    const active = overrides[key] !== null && overrides[key] !== undefined;
                    return (
                      <div key={key} className="flex items-center gap-3">
                        <label className="flex items-center gap-2 w-40 shrink-0 text-sm text-amber-900">
                          <input
                            type="checkbox"
                            checked={active}
                            onChange={(e) => setOverrides((prev) => ({ ...prev, [key]: e.target.checked ? 0 : null }))}
                          />
                          {label}
                        </label>
                        <div className="relative flex-1 max-w-[160px]">
                          <input
                            type="number" step={step} min="0"
                            disabled={!active}
                            value={active ? overrides[key] ?? 0 : ""}
                            placeholder="EEG-Standard"
                            onChange={(e) => setOverrides((prev) => ({ ...prev, [key]: parseFloat(e.target.value) || 0 }))}
                            className={`w-full px-2 py-1 border border-amber-300 rounded text-sm text-right disabled:bg-amber-100/50 disabled:text-amber-400 focus:outline-none focus:ring-1 focus:ring-amber-500 ${active ? "pr-12" : ""}`}
                          />
                          {active && (
                            <span className="absolute right-2 top-1/2 -translate-y-1/2 text-amber-500 text-xs pointer-events-none">{unit}</span>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
                <button onClick={handleSaveOverrides} disabled={savingOverrides}
                  className="mt-3 px-4 py-1.5 text-xs font-medium text-white bg-amber-700 rounded-lg hover:bg-amber-800 disabled:opacity-50 transition-colors">
                  {savingOverrides ? "Speichern..." : "Overrides speichern"}
                </button>
              </div>
            )}

            {selected.granularity === "monthly" && (
              <MonthlyEditor
                schedule={selected}
                eegEnergyPrice={eegEnergyPrice}
                eegProducerPrice={eegProducerPrice}
                onSave={handleSaveEntries}
                saving={saving}
                oemagData={oemagData}
              />
            )}
            {selected.granularity === "annual" && (
              <AnnualEditor
                schedule={selected}
                eegEnergyPrice={eegEnergyPrice}
                eegProducerPrice={eegProducerPrice}
                onSave={handleSaveEntries}
                saving={saving}
                oemagData={oemagData}
              />
            )}
            {(selected.granularity === "daily" || selected.granularity === "quarter_hour") && (
              <div className="rounded-lg bg-slate-50 border border-slate-200 p-6 text-center text-slate-500">
                <p className="font-medium">Import-basierte Granularität</p>
                <p className="text-sm mt-2">
                  {selected.granularity === "daily"
                    ? "Tägliche Preise werden über einen CSV-Import befüllt (in Entwicklung)."
                    : "15-Minuten Dynamikpreise (z.B. OeMAG) werden automatisch synchronisiert (in Entwicklung)."}
                </p>
                {selected.entries && selected.entries.length > 0 && (
                  <p className="text-sm mt-2 text-slate-400">
                    Aktuell {selected.entries.length} Einträge vorhanden.
                  </p>
                )}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
