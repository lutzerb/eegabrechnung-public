// Tests für lib/portal-energy-chart.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/portal-energy-chart.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildPortalChartData,
  chartDecimals,
  fmtChartTooltip,
  toWh,
} from "./portal-energy-chart.ts";

// Nachbau des gemeldeten Tages (Haushalt aus der Mitgliedermeldung, 4.9.2026): 96 Viertelstunden,
// Gesamtbezug 2,703 kWh, davon Bezug EEG 0,711 kWh; 88 Viertelstunden unter 0,05 kWh
// (zusammen 1,610 kWh), die übrigen 8 tagsüber (zusammen 1,093 kWh).
function reportedDay() {
  const rows = [];
  for (let i = 0; i < 96; i++) {
    const hh = String(Math.floor(i / 4)).padStart(2, "0");
    const mm = String((i % 4) * 15).padStart(2, "0");
    rows.push({ period: `2026-09-04 ${hh}:${mm}`, wh_total_consumption: 0, wh_community: 0, wh_total_generation: 0, wh_community_gen: 0 });
  }
  // 88 niedrige Viertelstunden: 62 × 0,018 + 26 × 0,019 = 1,116 + 0,494 = 1,610
  const day = [44, 45, 46, 47, 48, 49, 50, 51]; // 11:00–12:45
  let low = 0;
  rows.forEach((r, i) => {
    if (day.includes(i)) return;
    r.wh_total_consumption = low < 62 ? 0.018 : 0.019;
    low++;
  });
  const dayTotals = [0.12, 0.15, 0.13, 0.14, 0.16, 0.13, 0.14, 0.123]; // Σ 1,093
  const dayEEG = [0.08, 0.1, 0.09, 0.09, 0.1, 0.08, 0.09, 0.081]; // Σ 0,711
  day.forEach((idx, k) => {
    rows[idx].wh_total_consumption = dayTotals[k];
    rows[idx].wh_community = dayEEG[k];
  });
  return rows;
}

const sum = (xs) => xs.reduce((a, b) => a + b, 0);
// Tausendertrennzeichen hängt an der ICU-Version (de-AT: geschütztes Leerzeichen bzw. Punkt).
const g = (s) => s.replace(/[\u00a0\u202f .](?=\d{3}(?!\d))/g, "").replace(/\u00a0/g, " ");
const stackBezug = (p) => (p["Bezug EEG"] ?? 0) + (p["Restbezug"] ?? 0);

test("Nachbau stimmt mit der Meldung überein", () => {
  const rows = reportedDay();
  assert.equal(rows.length, 96);
  assert.equal(toWh(sum(rows.map((r) => r.wh_total_consumption))), 2.703);
  assert.equal(toWh(sum(rows.map((r) => r.wh_community))), 0.711);
  const low = rows.filter((r) => r.wh_total_consumption < 0.05);
  assert.equal(low.length, 88);
  assert.equal(toWh(sum(low.map((r) => r.wh_total_consumption))), 1.61);
});

test("15-min-Ansicht: Summe der Balken = Gesamtbezug, Grundverbrauch bleibt sichtbar", () => {
  const data = buildPortalChartData(reportedDay(), true, (p) => p.split(" ")[1]);
  assert.equal(toWh(sum(data.map(stackBezug))), 2.703);
  assert.equal(toWh(sum(data.map((p) => p["Bezug EEG"]))), 0.711);
  // Jede Viertelstunde hat einen Balken > 0 (vorher: alle 96 auf 0 gerundet).
  assert.equal(data.filter((p) => stackBezug(p) > 0).length, 96);
  assert.equal(data[0].label, "00:00");
  assert.equal(data[0]["Restbezug"], 0.018);
});

test("Altes Verhalten zum Vergleich: Math.round auf ganze kWh ließ den Tag verschwinden", () => {
  const rows = reportedDay();
  const old = sum(rows.map((r) => Math.round(r.wh_community) + Math.round(Math.max(0, r.wh_total_consumption - r.wh_community))));
  assert.equal(old, 0);
});

test("Ansicht „Tag\": 4.9. als Tagesbalken mit 2,703 kWh statt 3", () => {
  const rows = reportedDay();
  const dayRow = {
    period: "2026-09-04",
    wh_total_consumption: sum(rows.map((r) => r.wh_total_consumption)),
    wh_community: sum(rows.map((r) => r.wh_community)),
    wh_total_generation: 0,
    wh_community_gen: 0,
  };
  const [p] = buildPortalChartData([dayRow], true, (x) => x);
  assert.equal(p["Bezug EEG"], 0.711);
  assert.equal(p["Restbezug"], 1.992);
  assert.equal(toWh(stackBezug(p)), 2.703);
  // vorher: Math.round(0,711) + Math.round(1,992) = 1 + 2 = 3
  assert.equal(Math.round(dayRow.wh_community) + Math.round(dayRow.wh_total_consumption - dayRow.wh_community), 3);
  assert.equal(fmtChartTooltip(p["Bezug EEG"], chartDecimals("day")), "0,7 kWh");
  assert.equal(fmtChartTooltip(stackBezug(p), chartDecimals("day")), "2,7 kWh");
});

test("Werte auf Wh begrenzt, kein Float-Rauschen, keine negativen Restwerte", () => {
  const [p] = buildPortalChartData(
    [{ period: "x", wh_total_consumption: 0.1 + 0.2, wh_community: 0.4, wh_total_generation: 0.30000000000000004, wh_community_gen: 0.1 }],
    true,
    (x) => x,
  );
  assert.equal(p["Bezug EEG"], 0.4);
  assert.equal(p["Restbezug"], 0); // Bezug EEG > Gesamt (Datenfehler) → 0, nicht negativ
  assert.equal(p["Einspeisung EEG"], 0.1);
  assert.equal(p["Resteinspeisung"], 0.2);
  assert.ok(!Object.is(toWh(-0.0001), -0));
  assert.equal(toWh(NaN), 0);
});

test("ohne showFullEnergy keine Rest-Serien", () => {
  const [p] = buildPortalChartData([{ period: "x", wh_total_consumption: 2, wh_community: 1, wh_total_generation: 0, wh_community_gen: 0 }], false, (x) => x);
  assert.deepEqual(Object.keys(p).sort(), ["Bezug EEG", "Einspeisung EEG", "label"]);
});

test("Nachkommastellen je Ansicht", () => {
  assert.equal(chartDecimals("15min"), 2);
  assert.equal(chartDecimals("day"), 1);
  assert.equal(chartDecimals("month"), 1);
  assert.equal(chartDecimals("year"), 1);
});

test("Tooltip im de-AT-Format mit festen Nachkommastellen", () => {
  assert.equal(fmtChartTooltip(0.018, 2), "0,02 kWh");
  assert.equal(fmtChartTooltip(0.30000000000000004, 2), "0,30 kWh");
  assert.equal(fmtChartTooltip(2.703, 1), "2,7 kWh");
  assert.equal(g(fmtChartTooltip(1234.56, 1)), "1234,6 kWh");
  assert.equal(fmtChartTooltip(0, 2), "0,00 kWh");
});
