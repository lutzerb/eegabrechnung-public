"use client";

// „Bisher offener Betrag" im Tab Rechnungen. Die Gemeinschaft
// rechnet erst ab, wenn der Bruttosaldo seit der letzten Rechnung den Mindestbetrag
// der EEG erreicht. Wird erst beim Öffnen des Tabs geladen — die Berechnung läuft
// über die Abrechnungslogik und soll den Seitenaufbau nicht verzögern.

import { useEffect, useState } from "react";

interface OpenBalance {
  enabled: boolean;
  threshold_eur: number;
  has_data: boolean;
  period_start?: string;
  period_end?: string;
  amount_eur: number;
  consumption_kwh: number;
  generation_kwh: number;
  threshold_reached: boolean;
  last_invoice_end?: string;
  // Austritt — Schlussabrechnung unabhängig vom Mindestbetrag.
  exit_date?: string;
  final_settlement?: boolean;
  fully_settled?: boolean;
}

// Heutiger Kalendertag in Wien als YYYY-MM-DD (sv-SE formatiert genau so).
function todayVienna() {
  return new Intl.DateTimeFormat("sv-SE", { timeZone: "Europe/Vienna" }).format(new Date());
}

function exitSentence(d: OpenBalance) {
  if (!d.exit_date) return "Ihre Mitgliedschaft ist beendet.";
  return d.exit_date >= todayVienna()
    ? `Ihre Mitgliedschaft endet am ${fmtDay(d.exit_date)}.`
    : `Ihre Mitgliedschaft endete am ${fmtDay(d.exit_date)}.`;
}

function fmtEur(v: number) {
  return new Intl.NumberFormat("de-AT", { style: "currency", currency: "EUR" }).format(v);
}

function fmtKwh(v: number) {
  return new Intl.NumberFormat("de-AT", { maximumFractionDigits: 1 }).format(v) + " kWh";
}

// "YYYY-MM-DD" ohne Umweg über Date — sonst verschiebt die Zeitzone den Tag.
function fmtDay(s?: string) {
  if (!s) return "";
  const [y, m, d] = s.split("-");
  return `${d}.${m}.${y}`;
}

export default function PortalOpenBalance() {
  const [data, setData] = useState<OpenBalance | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    fetch("/api/portal/open-balance", { cache: "no-store" })
      .then(res => (res.ok ? res.json() : null))
      .then(d => { if (!cancelled) setData(d); })
      .catch(() => { if (!cancelled) setData(null); })
      .finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, []);

  if (loading) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-5 py-4">
        <div className="h-4 w-48 bg-slate-100 rounded animate-pulse" />
        <div className="h-7 w-32 bg-slate-100 rounded animate-pulse mt-3" />
      </div>
    );
  }
  if (!data || !data.enabled) return null;

  const threshold = fmtEur(data.threshold_eur);
  const final = data.final_settlement === true;

  if (data.fully_settled) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-5 py-4">
        <p className="text-sm font-medium text-slate-900">Seit Ihrer letzten Rechnung</p>
        <p className="text-sm text-slate-500 mt-1">Ihre Mitgliedschaft ist vollständig abgerechnet.</p>
      </div>
    );
  }

  if (!data.has_data && final) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-5 py-4">
        <p className="text-sm font-medium text-slate-900">Seit Ihrer letzten Rechnung</p>
        <p className="text-sm text-slate-500 mt-1">
          {exitSentence(data)} Es sind noch keine neuen Messdaten vom Netzbetreiber eingetroffen. Die
          Schlussabrechnung folgt, unabhängig vom Mindestbetrag.
        </p>
      </div>
    );
  }

  if (!data.has_data) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-5 py-4">
        <p className="text-sm font-medium text-slate-900">Seit Ihrer letzten Rechnung</p>
        <p className="text-sm text-slate-500 mt-1">
          Es sind noch keine neuen Messdaten vom Netzbetreiber eingetroffen. Eine Rechnung wird
          erstellt, sobald der offene Betrag {threshold} erreicht.
        </p>
      </div>
    );
  }

  const isCredit = data.amount_eur < 0;
  const abs = Math.abs(data.amount_eur);
  const pct = data.threshold_eur > 0 ? Math.min(100, (abs / data.threshold_eur) * 100) : 100;

  return (
    <div className="bg-white rounded-xl border border-slate-200 px-5 py-4">
      <div className="flex items-start justify-between gap-4">
        <div>
          <p className="text-sm font-medium text-slate-900">Seit Ihrer letzten Rechnung</p>
          <p className="text-xs text-slate-400 mt-0.5">
            {fmtDay(data.period_start)}&ndash;{fmtDay(data.period_end)} &middot; Datenstand {fmtDay(data.period_end)}
          </p>
        </div>
        <div className="text-right shrink-0">
          <p className={`text-xl font-semibold ${isCredit ? "text-green-700" : "text-slate-900"}`}>{fmtEur(abs)}</p>
          <p className="text-xs text-slate-400">{isCredit ? "Guthaben" : "offen"}</p>
        </div>
      </div>

      {final ? (
        <p className="text-sm text-slate-600 mt-4">
          {exitSentence(data)} Der offene Betrag wird mit der Schlussabrechnung abgerechnet, unabhängig
          vom Mindestbetrag.
        </p>
      ) : (
      <div className="mt-4">
        <div
          className="h-2 w-full bg-slate-100 rounded-full overflow-hidden"
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={data.threshold_eur}
          aria-valuenow={Math.min(abs, data.threshold_eur)}
          aria-label={`Offener Betrag im Verhältnis zum Mindestbetrag von ${threshold}`}
        >
          <div
            className={`h-full rounded-full ${data.threshold_reached ? "bg-green-600" : "bg-blue-600"}`}
            style={{ width: `${pct}%` }}
          />
        </div>
        <p className="text-sm text-slate-600 mt-2">
          {data.threshold_reached
            ? `Der Mindestbetrag von ${threshold} ist erreicht. Der Betrag wird mit der nächsten Abrechnung abgerechnet.`
            : `Eine Rechnung wird erstellt, sobald der offene Betrag ${threshold} erreicht. Bis dahin werden die Monate zusammengezählt.`}
        </p>
      </div>
      )}

      {(data.consumption_kwh > 0 || data.generation_kwh > 0) && (
        <p className="text-xs text-slate-500 mt-3">
          {data.consumption_kwh > 0 && <>Bezug aus der Gemeinschaft {fmtKwh(data.consumption_kwh)}</>}
          {data.consumption_kwh > 0 && data.generation_kwh > 0 && <> &middot; </>}
          {data.generation_kwh > 0 && <>Einspeisung in die Gemeinschaft {fmtKwh(data.generation_kwh)}</>}
        </p>
      )}
      <p className="text-xs text-slate-400 mt-2">
        Vorläufiger Bruttobetrag inklusive Gebühren, berechnet aus den bisher gelieferten Messdaten.
        Verbindlich ist der Betrag auf der Rechnung.
      </p>
    </div>
  );
}
