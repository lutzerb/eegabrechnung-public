// Portal-Erweiterungen: Hilfsfunktionen für Verwaltung und Einbettung.
//
// Die eingebettete Seite fragt per postMessage {type: "eeg-portal:token-request"} nach
// einem Token; das Portal antwortet nur an die Herkunft der Erweiterung mit
// {type: "eeg-portal:token", token, expires_in} oder {type: "eeg-portal:token-error", status}.

export type PortalExtensionTab = { id: string; title: string; url: string };

export const TOKEN_REQUEST = "eeg-portal:token-request";
export const TOKEN_RESPONSE = "eeg-portal:token";
export const TOKEN_ERROR = "eeg-portal:token-error";

export const EXTENSION_SANDBOX = "allow-scripts allow-same-origin allow-forms allow-popups";

// Herkunft (scheme://host[:port]) einer https-Adresse, sonst "".
export function extensionOrigin(url: string): string {
  try {
    const u = new URL(url);
    return u.protocol === "https:" ? u.origin : "";
  } catch {
    return "";
  }
}

// Darf die Erweiterung eingebettet werden? Nur mit gültiger https-Herkunft, die nicht die
// Herkunft des Portals selbst ist: dort höben allow-scripts und allow-same-origin die
// Sandbox auf (die API lehnt solche Adressen bereits beim Speichern ab).
export function frameAllowed(url: string, portalOrigin: string): boolean {
  const origin = extensionOrigin(url);
  return origin !== "" && origin !== portalOrigin;
}

// Ist der aktive Tab eine Erweiterung, die es (z. B. nach geänderter Freigabe) nicht mehr
// gibt, fällt das Portal auf diesen Standard-Tab zurück.
export function resolveExtensionTab<T extends string>(active: T, extensionIds: string[], fallback: T): T {
  if (!active.startsWith("ext:")) return active;
  return extensionIds.includes(active.slice(4)) ? active : fallback;
}

export function isTokenRequest(data: unknown): boolean {
  return typeof data === "object" && data !== null && (data as { type?: unknown }).type === TOKEN_REQUEST;
}

// Mitgliedsnummern aus einem Freitext (Komma, Strichpunkt, Leerzeichen oder Zeilenumbruch),
// ohne Leereinträge und Doppelte, in der eingegebenen Reihenfolge.
export function parseMemberNumbers(text: string): string[] {
  const out: string[] = [];
  for (const part of text.split(/[\s,;]+/)) {
    const v = part.trim();
    if (v && !out.includes(v)) out.push(v);
  }
  return out;
}

export function describeRelease(memberNumbers: string[] | null): string {
  if (memberNumbers === null) return "alle Mitglieder";
  const n = memberNumbers.length;
  const head = memberNumbers.slice(0, 5).join(", ");
  return `${n} ${n === 1 ? "Mitglied" : "Mitglieder"}: ${head}${n > 5 ? ", …" : ""}`;
}
