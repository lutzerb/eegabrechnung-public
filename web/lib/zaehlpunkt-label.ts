// Mirrors domain.ZaehlpunktLabel (API): with an Anlagenname only the last 13
// characters of the Zählpunkt are shown, followed by the full name.
export const ZAEHLPUNKT_SHORT_DIGITS = 13;

export function zaehlpunktLabel(zaehlpunkt: string, anlagenname?: string | null): string {
  const name = (anlagenname ?? "").trim();
  if (!name) return zaehlpunkt;
  const zp = zaehlpunkt.trim();
  const short = zp.length > ZAEHLPUNKT_SHORT_DIGITS ? "…" + zp.slice(-ZAEHLPUNKT_SHORT_DIGITS) : zp;
  return `${short} – ${name}`;
}
