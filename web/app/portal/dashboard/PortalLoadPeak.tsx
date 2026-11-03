"use client";

// Tab „Lastspitze". Ab 2027 enthält das Netzentgelt einen
// Leistungspreis, bemessen an der höchsten Viertelstunde jedes Kalendermonats —
// bis 10 kW günstiger, darüber teurer, mindestens 2 kW. Der Tab zeigt die
// Monatsspitzen der letzten 12 Monate und, je Monat, jede Viertelstunde. Preise
// bewusst nicht: die verbindlichen Werte kommen erst mit der Tarifverordnung.
// Daten werden erst beim Öffnen des Tabs geladen.

import { useEffect, useMemo, useState } from "react";

interface LoadPeakMonth {
  month: string; // YYYY-MM
  peak_kw: number | null;
  peak_at?: string;
  qh_over_threshold: number;
  days_over_threshold: number;
  slots: number;
  expected_slots: number;
  complete: boolean;
  current: boolean;
}

interface LoadPeakMeterPoint {
  meter_point_id: string;
  zaehlpunkt: string;
  months: LoadPeakMonth[];
}

interface LoadPeaks {
  threshold_kw: number;
  min_kw: number;
  meter_points: LoadPeakMeterPoint[];
}

interface LoadPeakDetail {
  month: string;
  threshold_kw: number;
  days: { date: string; kw: (number | null)[] }[];
  top: { at: string; kw: number }[];
}

const TZ = "Europe/Vienna";
const OVER = "#ea580c"; // Teil über der Schwelle (Füllung)
const OVER_TEXT = "#9a3412"; // dasselbe als Text, kontraststark
const BELOW = "#3b82f6";
const CHART_H = 220;

const MONTH_NAMES = ["Jänner", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"];
const MONTH_SHORT = ["Jän", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"];

function fmtKw(v: number) {
  return new Intl.NumberFormat("de-AT", { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(v);
}

function monthName(m: string) {
  const [y, mm] = m.split("-");
  return `${MONTH_NAMES[Number(mm) - 1]} ${y}`;
}

function monthShort(m: string) {
  return MONTH_SHORT[Number(m.split("-")[1]) - 1];
}

const dayFmt = new Intl.DateTimeFormat("de-AT", { timeZone: TZ, weekday: "short", day: "2-digit", month: "2-digit" });
const timeFmt = new Intl.DateTimeFormat("de-AT", { timeZone: TZ, hour: "2-digit", minute: "2-digit" });

// Beginn einer Viertelstunde (ISO, UTC) → „So., 13.09., 09:45–10:00 Uhr"
function fmtSlot(iso: string) {
  const a = new Date(iso);
  const b = new Date(a.getTime() + 15 * 60 * 1000);
  return `${dayFmt.format(a)}, ${timeFmt.format(a)}–${timeFmt.format(b)} Uhr`;
}

// Kalendertag ohne Umweg über die Zeitzone: "2026-09-13" → Wochentag + Tag.
function dayLabel(date: string) {
  const [y, m, d] = date.split("-").map(Number);
  const wd = ["So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"][new Date(Date.UTC(y, m - 1, d)).getUTCDay()];
  return { text: `${wd} ${d}.`, weekend: wd === "Sa" || wd === "So" };
}

function slotTime(i: number) {
  const p = (n: number) => String(n).padStart(2, "0");
  const e = i + 1;
  return `${p(Math.floor(i / 4))}:${p((i % 4) * 15)}–${p(Math.floor(e / 4) % 24)}:${p((e % 4) * 15)}`;
}

function cellColor(v: number | null, threshold: number) {
  if (v === null) return "#f8fafc";
  if (v > threshold) return OVER;
  if (v < 1) return "#eff6ff";
  if (v < 2.5) return "#bfdbfe";
  if (v < 5) return "#60a5fa";
  if (v < 7.5) return "#2563eb";
  return "#1e3a8a";
}

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`;
}

// Die Ansicht lässt sich mit anderen Endpunkten im selben Antwortformat wiederverwenden;
// variant „admin“ formuliert die Texte in der dritten Person.
interface PortalLoadPeakProps {
  overviewUrl?: string;
  detailUrl?: string; // Basis-URL, meter_point_id und month werden angehängt
  variant?: "portal" | "admin";
  // Optionaler Erklär-Link der EEG (eegs.load_peak_info_url), nur im Portal.
  infoUrl?: string;
}

export default function PortalLoadPeak({
  overviewUrl = "/api/portal/load-peaks",
  detailUrl = "/api/portal/load-peaks/detail",
  variant = "portal",
  infoUrl = "",
}: PortalLoadPeakProps = {}) {
  const isAdmin = variant === "admin";
  const [data, setData] = useState<LoadPeaks | null>(null);
  const [error, setError] = useState(false);
  const [mpId, setMpId] = useState<string>("");
  const [month, setMonth] = useState<string>("");
  const [detail, setDetail] = useState<LoadPeakDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState(false);

  useEffect(() => {
    let cancelled = false;
    fetch(overviewUrl, { cache: "no-store" })
      .then(r => (r.ok ? r.json() : Promise.reject(r.status)))
      .then((d: LoadPeaks) => {
        if (cancelled) return;
        setData(d);
        const first = d.meter_points[0];
        if (first) setMpId(first.meter_point_id);
      })
      .catch(() => !cancelled && setError(true));
    return () => { cancelled = true; };
  }, [overviewUrl]);

  const mp = data?.meter_points.find(m => m.meter_point_id === mpId) ?? null;

  // Vorauswahl: der jüngste vollständige Monat,
  // sonst der jüngste vergangene Monat mit Daten, sonst der laufende.
  useEffect(() => {
    if (!mp) return;
    const withData = [...mp.months].reverse().filter(m => m.peak_kw !== null);
    const pick = withData.find(m => m.complete) ?? withData.find(m => !m.current) ?? withData[0];
    setMonth(pick ? pick.month : "");
  }, [mp]);

  useEffect(() => {
    if (!mpId || !month) { setDetail(null); return; }
    let cancelled = false;
    setDetailLoading(true);
    setDetailError(false);
    fetch(`${detailUrl}?meter_point_id=${encodeURIComponent(mpId)}&month=${month}`, { cache: "no-store" })
      .then(r => (r.ok ? r.json() : Promise.reject(r.status)))
      .then((d: LoadPeakDetail) => { if (!cancelled) setDetail(d); })
      .catch(() => { if (!cancelled) { setDetail(null); setDetailError(true); } })
      .finally(() => { if (!cancelled) setDetailLoading(false); });
    return () => { cancelled = true; };
  }, [mpId, month, detailUrl]);

  const threshold = data?.threshold_kw ?? 10;
  const minKw = data?.min_kw ?? 2;

  const scale = useMemo(() => {
    const max = Math.max(0, ...(mp?.months.map(m => m.peak_kw ?? 0) ?? [0]));
    return Math.max(16, Math.ceil((max + 1) / 2) * 2);
  }, [mp]);

  if (error) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-6 py-8 text-center">
        <p className="text-red-500 text-sm">Die Lastspitzen konnten nicht geladen werden.</p>
      </div>
    );
  }
  if (!data) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
        <p className="text-slate-400 text-sm">Wird geladen…</p>
      </div>
    );
  }

  const intro = (
    <div className="bg-blue-50 border border-blue-200 rounded-xl p-4 text-sm text-blue-800">
      <p className="font-medium mb-1">Was ist die Lastspitze?</p>
      <p>
        Ab 2027 hängt ein Teil des Netzentgelts von {isAdmin ? "der" : "Ihrer"} <strong>höchsten Viertelstunde im Monat</strong> ab
        (Leistungspreis). Bis {threshold} kW gilt ein günstigerer Preis je kW, für den Teil
        darüber ein höherer; verrechnet werden mindestens {minKw} kW. Strom aus der
        Energiegemeinschaft senkt diesen Wert nach derzeitigem Entwurf nicht.{" "}
        {isAdmin
          ? "Dieselbe Ansicht sieht das Mitglied im Portal im Tab „Lastspitze“."
          : "Hier sehen Sie Ihre Werte schon heute."}
      </p>
      {!isAdmin && infoUrl && (
        <p className="mt-2">
          <a
            href={infoUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-blue-800 underline hover:text-blue-900"
          >
            Was die Lastspitze ab 2027 bedeutet &rsaquo;
          </a>
        </p>
      )}
    </div>
  );

  if (!mp) {
    return (
      <div className="space-y-4">
        {intro}
        <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
          <p className="text-slate-500">{isAdmin ? "Für dieses Mitglied ist kein Verbrauchs-Zählpunkt hinterlegt." : "Für Ihre Mitgliedschaft ist kein Verbrauchs-Zählpunkt hinterlegt."}</p>
        </div>
      </div>
    );
  }

  const months = mp.months;
  const hasAny = months.some(m => m.peak_kw !== null);
  const selIdx = months.findIndex(m => m.month === month);
  const sel = selIdx >= 0 ? months[selIdx] : null;
  const prev = selIdx > 0 ? months[selIdx - 1] : null;
  const yearMax = months.reduce<LoadPeakMonth | null>(
    (best, m) => (m.peak_kw !== null && (best === null || m.peak_kw > (best.peak_kw ?? 0)) ? m : best), null);
  const px = (kw: number) => (kw / scale) * CHART_H;
  const ticks = [0, minKw, 5, threshold, 15, 20, 25, 30].filter((v, i, a) => v <= scale - 1 && a.indexOf(v) === i);

  return (
    <div className="space-y-4">
      {intro}

      <div className="flex flex-wrap items-center justify-between gap-3">
        {data.meter_points.length > 1 ? (
          <div className="flex items-center gap-2">
            <label htmlFor="lastspitze-zp" className="text-sm text-slate-600">Zählpunkt</label>
            <select
              id="lastspitze-zp"
              value={mpId}
              onChange={e => setMpId(e.target.value)}
              className="px-3 py-1.5 border border-slate-300 rounded-md text-sm font-mono bg-white focus:outline-none focus:ring-2 focus:ring-blue-500"
            >
              {data.meter_points.map(m => (
                <option key={m.meter_point_id} value={m.meter_point_id}>{m.zaehlpunkt}</option>
              ))}
            </select>
          </div>
        ) : (
          <p className="text-sm text-slate-600">
            Zählpunkt <span className="font-mono text-slate-900">{mp.zaehlpunkt}</span>
          </p>
        )}
        <p className="text-xs text-slate-500">Viertelstundenwerte {isAdmin ? "des" : "Ihres"} Netzbetreibers · Leistung = Mittelwert der Viertelstunde</p>
      </div>

      {!hasAny ? (
        <div className="bg-white rounded-xl border border-slate-200 px-6 py-16 text-center">
          <p className="text-slate-500">Für diesen Zählpunkt liegen in den letzten 12 Monaten noch keine Viertelstundenwerte vor.</p>
        </div>
      ) : (
        <>
          {/* Kacheln */}
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="text-sm text-slate-500">
                Höchste Viertelstunde · {sel ? monthName(sel.month) : "–"}{sel?.current ? " (bisher)" : ""}
              </p>
              {sel && sel.peak_kw !== null ? (
                <>
                  <p className="mt-1 text-3xl font-bold tracking-tight" style={{ color: sel.peak_kw > threshold ? OVER_TEXT : "#0f172a" }}>
                    {fmtKw(sel.peak_kw)} kW
                  </p>
                  {sel.peak_at && <p className="text-sm text-slate-700">{fmtSlot(sel.peak_at)}</p>}
                  <div className="relative mt-4 h-9" aria-hidden="true">
                    <div className="absolute inset-x-0 top-0 h-2.5 rounded-full bg-slate-200 overflow-hidden flex">
                      <div style={{ width: `${(Math.min(sel.peak_kw, threshold) / scale) * 100}%`, background: BELOW }} />
                      <div style={{ width: `${(Math.max(sel.peak_kw - threshold, 0) / scale) * 100}%`, background: OVER }} />
                    </div>
                    {[minKw, threshold].map(v => (
                      <div key={v}>
                        <div className="absolute -top-1 h-4 w-0.5 bg-slate-600" style={{ left: `${(v / scale) * 100}%` }} />
                        <span className="absolute top-4 -translate-x-1/2 text-[11px] text-slate-600" style={{ left: `${(v / scale) * 100}%` }}>
                          {v === threshold ? `${v} kW` : v}
                        </span>
                      </div>
                    ))}
                  </div>
                  {!sel.complete && !sel.current && (
                    <p className="text-xs text-amber-700">
                      Daten unvollständig ({Math.round((sel.slots / sel.expected_slots) * 100)} % der Viertelstunden)
                    </p>
                  )}
                </>
              ) : (
                <p className="mt-2 text-sm text-slate-500">Keine Daten für diesen Monat.</p>
              )}
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="text-sm text-slate-500">Viertelstunden über {threshold} kW</p>
              <p className="mt-1 text-3xl font-bold tracking-tight" style={{ color: (sel?.qh_over_threshold ?? 0) > 0 ? OVER_TEXT : "#0f172a" }}>
                {sel?.peak_kw !== null && sel ? sel.qh_over_threshold : "–"}
              </p>
              <p className="text-sm text-slate-700">
                {sel && sel.peak_kw !== null
                  ? sel.qh_over_threshold > 0
                    ? `an ${plural(sel.days_over_threshold, "Tag", "Tagen")}`
                    : "Kein einziges Mal."
                  : ""}
              </p>
              {prev && prev.peak_kw !== null && (
                <p className="mt-3 text-xs text-slate-500">
                  {monthName(prev.month)}: {plural(prev.qh_over_threshold, "Viertelstunde", "Viertelstunden")}
                  {prev.qh_over_threshold > 0 ? ` an ${plural(prev.days_over_threshold, "Tag", "Tagen")}` : ""}
                </p>
              )}
            </div>

            <div className="bg-white rounded-xl border border-slate-200 p-5">
              <p className="text-sm text-slate-500">Höchster Wert der letzten 12 Monate</p>
              {yearMax && yearMax.peak_kw !== null && (
                <>
                  <p className="mt-1 text-3xl font-bold tracking-tight" style={{ color: yearMax.peak_kw > threshold ? OVER_TEXT : "#0f172a" }}>
                    {fmtKw(yearMax.peak_kw)} kW
                  </p>
                  <p className="text-sm text-slate-700">{monthName(yearMax.month)}</p>
                  <p className="mt-3 text-xs text-slate-500">
                    {plural(months.filter(m => (m.peak_kw ?? 0) > threshold).length, "Monat", "Monate")} über {threshold} kW
                  </p>
                </>
              )}
            </div>
          </div>

          {/* Monatsspitzen */}
          <section aria-labelledby="lastspitze-verlauf" className="bg-white rounded-xl border border-slate-200 p-5">
            <div className="flex flex-wrap items-baseline justify-between gap-2 mb-4">
              <h2 id="lastspitze-verlauf" className="text-base font-semibold text-slate-900">Monatsspitzen der letzten 12 Monate</h2>
              <div className="flex flex-wrap gap-4 text-xs text-slate-600">
                <span className="inline-flex items-center gap-1.5"><span className="w-2.5 h-2.5 rounded-sm" style={{ background: BELOW }} />bis {threshold} kW</span>
                <span className="inline-flex items-center gap-1.5"><span className="w-2.5 h-2.5 rounded-sm" style={{ background: OVER }} />über {threshold} kW</span>
                <span className="inline-flex items-center gap-1.5"><span className="w-2.5 h-2.5 rounded-sm bg-slate-200" />Mindestleistung {minKw} kW</span>
              </div>
            </div>

            <div className="relative pl-10 [contain:inline-size]">
              <div aria-hidden="true" className="absolute left-0 top-0 w-8" style={{ height: CHART_H }}>
                {ticks.map(v => (
                  <span key={v} className="absolute right-0 text-[11px] text-slate-500" style={{ bottom: px(v) - 7 }}>{v}</span>
                ))}
              </div>
              <div aria-hidden="true" className="absolute left-10 right-0 top-0 pointer-events-none" style={{ height: CHART_H }}>
                <div className="absolute inset-x-0 bottom-0 bg-slate-100" style={{ height: px(minKw) }} />
                <div className="absolute inset-x-0 bottom-0 h-px bg-slate-300" />
              </div>
              <div className="relative z-10 flex gap-1 sm:gap-1.5">
                {months.map(m => {
                  const has = m.peak_kw !== null;
                  const kw = m.peak_kw ?? 0;
                  const selected = m.month === month;
                  const over = Math.max(kw - threshold, 0);
                  return (
                    <button
                      key={m.month}
                      type="button"
                      disabled={!has}
                      onClick={() => setMonth(m.month)}
                      aria-pressed={selected}
                      aria-label={has
                        ? `${monthName(m.month)}: höchste Viertelstunde ${fmtKw(kw)} kW, ${m.qh_over_threshold} Viertelstunden über ${threshold} kW`
                        : `${monthName(m.month)}: keine Daten`}
                      className={`flex-1 min-w-0 flex flex-col items-center rounded-lg pb-1.5 transition-colors ${
                        selected ? "bg-slate-100" : has ? "hover:bg-slate-50" : "cursor-default"
                      }`}
                    >
                      <div className="w-full flex flex-col justify-end items-center" style={{ height: CHART_H }}>
                        {has && (
                          <>
                            <span className={`text-[10px] mb-0.5 ${selected ? "font-bold" : "hidden sm:inline"}`} style={{ color: kw > threshold ? OVER_TEXT : "#475569" }}>
                              {fmtKw(kw)}
                            </span>
                            {over > 0 && <div className="w-3/5 max-w-[40px] rounded-t-sm" style={{ height: px(over), background: OVER }} />}
                            <div
                              className={`w-3/5 max-w-[40px] ${over > 0 ? "" : "rounded-t-sm"}`}
                              style={{ height: px(Math.min(kw, threshold)), background: BELOW, opacity: m.complete || m.current ? 1 : 0.55 }}
                            />
                          </>
                        )}
                      </div>
                      <span className={`mt-1.5 text-[11px] text-slate-700 ${selected ? "font-bold" : ""}`}>{monthShort(m.month)}</span>
                      <span className="text-[10px] text-slate-400">{m.current ? "bisher" : m.month.slice(2, 4)}</span>
                      <span className="mt-0.5 text-[11px] font-semibold" style={{ color: m.qh_over_threshold > 0 ? OVER_TEXT : "#94a3b8" }}>
                        {has ? (m.qh_over_threshold > 0 ? `${m.qh_over_threshold}×` : "–") : ""}
                      </span>
                    </button>
                  );
                })}
              </div>
              <div aria-hidden="true" className="absolute z-20 left-10 right-0 top-0 pointer-events-none" style={{ height: CHART_H }}>
                <div className="absolute inset-x-0 border-t-2 border-dashed" style={{ bottom: px(threshold), borderColor: OVER }} />
                <span className="absolute right-0 bg-white px-1 text-[11px] font-semibold" style={{ bottom: px(threshold) + 3, color: OVER_TEXT }}>
                  {threshold} kW
                </span>
              </div>
            </div>
            <p className="mt-3 text-xs text-slate-500">
              Zahl unter dem Monat: Viertelstunden über {threshold} kW. Blasse Säule: Daten des Monats unvollständig. Monat antippen für die Details.
            </p>
          </section>

          {/* Detail eines Monats */}
          {sel && sel.peak_kw !== null && (
            <section aria-labelledby="lastspitze-detail" className="bg-white rounded-xl border border-slate-200 p-5">
              <div className="flex flex-wrap items-baseline justify-between gap-2 mb-3">
                <h2 id="lastspitze-detail" className="text-base font-semibold text-slate-900">
                  {monthName(sel.month)} – jede Viertelstunde
                </h2>
                <div aria-hidden="true" className="flex items-center gap-1.5 text-[11px] text-slate-600">
                  <span>0</span>
                  {["#eff6ff", "#bfdbfe", "#60a5fa", "#2563eb", "#1e3a8a"].map(c => (
                    <span key={c} className="w-3.5 h-2.5 border border-slate-200" style={{ background: c }} />
                  ))}
                  <span>{threshold} kW</span>
                  <span className="w-3.5 h-2.5 ml-1.5" style={{ background: OVER }} />
                  <span>darüber</span>
                </div>
              </div>

              {detailLoading && !detail ? (
                <p className="py-12 text-center text-sm text-slate-400">Wird geladen…</p>
              ) : detailError || !detail ? (
                <p className="py-12 text-center text-sm text-red-500">Die Viertelstundenwerte konnten nicht geladen werden.</p>
              ) : (
                <div className={`flex flex-wrap gap-6 ${detailLoading ? "opacity-60" : ""}`}>
                  <div className="min-w-0 overflow-x-auto [contain:inline-size]" style={{ flex: "999 1 600px" }}>
                    <div className="w-max">
                      <div aria-hidden="true" className="flex pl-[43px] mb-1 text-[10px] text-slate-500">
                        {[0, 3, 6, 9, 12, 15, 18, 21].map(h => (
                          <span key={h} style={{ width: 96 }}>{h === 0 ? "0 Uhr" : h}</span>
                        ))}
                      </div>
                      <div
                        role="img"
                        aria-label={`Viertelstundenwerte ${monthName(sel.month)}: ${sel.qh_over_threshold} Viertelstunden über ${threshold} kW, Spitze ${fmtKw(sel.peak_kw)} kW`}
                        className="flex flex-col gap-px"
                      >
                        {detail.days.map(d => {
                          const lab = dayLabel(d.date);
                          return (
                            <div key={d.date} className="flex items-center gap-px">
                              <span
                                className={`w-10 mr-[3px] text-right text-[10px] tabular-nums ${lab.weekend ? "font-semibold text-slate-900" : "text-slate-500"}`}
                              >
                                {lab.text}
                              </span>
                              {d.kw.map((v, i) => (
                                <div
                                  key={i}
                                  title={`${lab.text} ${slotTime(i)} · ${v === null ? "kein Wert" : `${fmtKw(v)} kW`}`}
                                  style={{ width: 7, height: 11, background: cellColor(v, threshold) }}
                                />
                              ))}
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  </div>

                  <div className="min-w-0" style={{ flex: "1 1 240px" }}>
                    <h3 className="text-sm font-semibold text-slate-900 mb-2.5">Die 5 höchsten Viertelstunden</h3>
                    <ol className="space-y-1.5">
                      {detail.top.map(t => (
                        <li key={t.at} className="flex items-center justify-between gap-3 px-2.5 py-2 border border-slate-200 rounded-lg text-sm">
                          <span className="text-slate-700">{fmtSlot(t.at).replace(" Uhr", "")}</span>
                          <span className="font-semibold tabular-nums whitespace-nowrap" style={{ color: t.kw > threshold ? OVER_TEXT : "#0f172a" }}>
                            {fmtKw(t.kw)} kW
                          </span>
                        </li>
                      ))}
                    </ol>
                    <p className="mt-3.5 text-xs text-slate-500 leading-relaxed">
                      Für den Leistungspreis zählt nur die höchste Viertelstunde des Monats. Wer sie verschiebt, senkt den Wert.
                    </p>
                  </div>
                </div>
              )}
            </section>
          )}

          <section aria-labelledby="lastspitze-tipps" className="bg-white rounded-xl border border-slate-200 p-5">
            <h2 id="lastspitze-tipps" className="text-base font-semibold text-slate-900 mb-2.5">So bleibt die Spitze klein</h2>
            <ul className="list-disc pl-5 space-y-1 text-sm text-slate-700">
              <li>Große Verbraucher nicht gleichzeitig einschalten, z. B. Backrohr, Geschirrspüler und Waschmaschine.</li>
              <li>Das E-Auto mit geringerer Ladeleistung laden (z. B. 3,7 statt 11 kW). Es dauert länger, die Energiemenge bleibt gleich.</li>
              <li>Heizstab, Durchlauferhitzer und Wärmepumpe zeitlich staffeln.</li>
            </ul>
          </section>
        </>
      )}

      <p className="text-xs text-slate-500 leading-relaxed">
        kW ist Leistung, kWh ist Energie: Eine Viertelstunde mit durchschnittlich 10 kW entspricht 2,5 kWh. Die Werte
        dienen der Information; wie viel der Leistungspreis kostet, legt die Tarifverordnung der E-Control fest.
      </p>
    </div>
  );
}
