// Ausweichseite /app/pair: Hilfsfunktionen.

// Roh-Token (base64url) oder QR-JWT (mit Punkten).
const TOKEN_RE = /^[A-Za-z0-9_.-]{32,512}$/;
const HOST_RE = /^[a-z0-9.-]+(:\d{1,5})?$/i;
const PACKAGE_RE = /^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$/;

export function validPairToken(t: unknown): string | null {
  return typeof t === "string" && TOKEN_RE.test(t) ? t : null;
}

// intent://-Link, der unter Android die App mit demselben https-Link öffnet; ohne
// installierte App führt fallbackUrl (Store) weiter. null bei ungültigen Angaben.
export function androidIntentUrl(host: string, token: string, androidPackage: string, fallbackUrl: string): string | null {
  if (!HOST_RE.test(host) || !PACKAGE_RE.test(androidPackage) || !validPairToken(token)) return null;
  const fallback = fallbackUrl.startsWith("https://") ? `S.browser_fallback_url=${encodeURIComponent(fallbackUrl)};` : "";
  return `intent://${host}/app/pair?t=${token}#Intent;scheme=https;package=${androidPackage};${fallback}end`;
}
