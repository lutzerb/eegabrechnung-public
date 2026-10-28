// Zahleneingaben aus Formularen (Server Actions). Gelesen werden "9,8", "9.8",
// "1.234,5" und "1 234,5"; ein einzelner Punkt gilt als Dezimaltrennzeichen
// (Koordinaten werden meist so eingegeben). Leer = null. Ungültige Eingaben
// werfen einen Fehler mit dem Feldnamen, den die Action als Meldung anzeigt.
export function parseDecimalInput(raw: unknown, feld: string): number | null {
  if (typeof raw !== "string") return null;
  let s = raw.replace(/[\s  ']/g, "");
  if (s === "") return null;
  const komma = s.lastIndexOf(",");
  const punkt = s.lastIndexOf(".");
  if (komma >= 0 && punkt >= 0) {
    s = komma > punkt ? s.replace(/\./g, "").replace(",", ".") : s.replace(/,/g, "");
  } else if (komma >= 0) {
    s = s.replace(",", ".");
  }
  if (!/^[+-]?(\d+(\.\d*)?|\.\d+)$/.test(s)) {
    throw new Error(`${feld}: „${raw.trim()}“ ist keine gültige Zahl.`);
  }
  return Number(s);
}
