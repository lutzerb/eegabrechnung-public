// Zahlenformat für Diagrammachsen (Recharts tickFormatter), de-AT.
//
// Höchstens `decimals` Nachkommastellen, ohne Nullen am Ende („0", „0,5", „1.000").
// Ließe sich ein Achsenwert mit `decimals` Stellen nicht unterscheiden (z. B. 0,25 bei
// 1 Stelle oder 0,5 MWh bei 0 Stellen), werden bis zu 3 Stellen gezeigt — sonst stünden
// zwei gleiche Beschriftungen an der Achse. Werte werden vorher auf 3 Stellen begrenzt,
// damit Float-Rauschen (0,30000000000000004) nie sichtbar wird.
export function fmtAxisNumber(v: number, decimals: number): string {
  if (!Number.isFinite(v)) return "";
  let w = Math.round(v * 1000) / 1000;
  if (w === 0) w = 0; // -0 vermeiden
  let d = Math.max(0, decimals);
  while (d < 3 && Math.abs(w * 10 ** d - Math.round(w * 10 ** d)) > 1e-6) d++;
  return new Intl.NumberFormat("de-AT", { maximumFractionDigits: d }).format(w);
}

// Zwischen Zahl und Einheit steht ein geschütztes Leerzeichen: Recharts bricht Achsentexte
// an normalen Leerzeichen um, „1,4 MWh" landete sonst zweizeilig an der Achse.
export const UNIT_SPACE = "\u00a0";

// kWh-Achse mit Einheit, z. B. im Mitgliederportal („0,02 kWh", „2,5 kWh", „1.000 kWh").
export function fmtAxisKwh(v: number, decimals: number): string {
  return `${fmtAxisNumber(v, decimals)}${UNIT_SPACE}kWh`;
}

// kWh-Achse, die ab `mwhFrom` kWh auf MWh umschaltet (wie bisher in energy-charts.tsx).
export function fmtAxisEnergy(
  v: number,
  opts: { kwhDecimals: number; mwhDecimals: number; mwhFrom?: number; kwhUnit?: boolean },
): string {
  const from = opts.mwhFrom ?? 1000;
  if (Math.abs(v) >= from) return `${fmtAxisNumber(v / 1000, opts.mwhDecimals)}${UNIT_SPACE}MWh`;
  const n = fmtAxisNumber(v, opts.kwhDecimals);
  return opts.kwhUnit ? `${n}${UNIT_SPACE}kWh` : n;
}
