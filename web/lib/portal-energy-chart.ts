// Daten und Zahlenformat der Energie-Grafik im Mitgliederportal.
//
// Die Balken bekommen die ungerundeten kWh-Werte (nur auf Wh begrenzt, gegen
// Float-Rauschen). Gerundet wird ausschließlich in der Anzeige — Tooltip (hier) und
// Y-Achse (fmtAxisKwh in lib/chart-format.ts). Vorher rundete das Portal jeden Balken mit Math.round auf ganze kWh:
// In der 15-min-Ansicht wurde damit jede Viertelstunde unter 0,5 kWh zu 0, der
// Grundverbrauch eines Haushalts verschwand aus der Grafik.
//
// Werte sind trotz der Feldnamen wh_* kWh (siehe CLAUDE.md, „Energy Unit Convention").

export type PortalChartMode = "year" | "month" | "day" | "15min";

export interface PortalEnergyChartRow {
  wh_total_consumption: number;
  wh_community: number;
  wh_total_generation: number;
  wh_community_gen: number;
}

export interface PortalChartPoint {
  label: string;
  "Bezug EEG": number;
  "Restbezug"?: number;
  "Einspeisung EEG": number;
  "Resteinspeisung"?: number;
}

// Auf 3 Nachkommastellen (Wh) begrenzen — mehr Auflösung liefert der Netzbetreiber nicht,
// und 0,1 + 0,2 bleibt 0,3 statt 0,30000000000000004.
export function toWh(v: number): number {
  if (!Number.isFinite(v)) return 0;
  const r = Math.round(v * 1000) / 1000;
  return r === 0 ? 0 : r; // -0 vermeiden
}

export function buildPortalChartData<R extends PortalEnergyChartRow & { period: string }>(
  rows: R[],
  showFullEnergy: boolean,
  labelFn: (period: string) => string,
): PortalChartPoint[] {
  return rows.map((row) => ({
    label: labelFn(row.period),
    "Bezug EEG": toWh(row.wh_community),
    ...(showFullEnergy ? { "Restbezug": toWh(Math.max(0, row.wh_total_consumption - row.wh_community)) } : {}),
    "Einspeisung EEG": toWh(row.wh_community_gen),
    ...(showFullEnergy ? { "Resteinspeisung": toWh(Math.max(0, row.wh_total_generation - row.wh_community_gen)) } : {}),
  }));
}

// Nachkommastellen der Anzeige: 15-min-Ansicht 2, sonst 1.
export function chartDecimals(mode: PortalChartMode): number {
  return mode === "15min" ? 2 : 1;
}

// Tooltip: feste Nachkommastellen im de-AT-Format, z. B. „0,03 kWh" bzw. „2,7 kWh".
export function fmtChartTooltip(v: number, decimals: number): string {
  return (
    new Intl.NumberFormat("de-AT", { minimumFractionDigits: decimals, maximumFractionDigits: decimals }).format(toWh(v)) +
    " kWh"
  );
}
