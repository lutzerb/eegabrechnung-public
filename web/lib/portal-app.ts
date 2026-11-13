// Tab „App verbinden“: Hilfsfunktionen für Anzeige und Gerätewahl.

export type AppConnectData = {
  qr: string;
  app_link: string;
  pairing_code: string;
  expires_in: number;
  ios_url: string;
  android_url: string;
};

// "ABCD1234" → "ABCD-1234"
export function formatPairingCode(code: string): string {
  return code.length === 8 ? `${code.slice(0, 4)}-${code.slice(4)}` : code;
}

// 125 → "2:05"
export function formatRemaining(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// Restzeit in ganzen Sekunden bis zu einem Zeitpunkt (ms), nie negativ.
export function remainingSeconds(deadlineMs: number, nowMs: number): number {
  return Math.max(0, Math.ceil((deadlineMs - nowMs) / 1000));
}

export type DeviceKind = "ios" | "android" | "desktop";

export function deviceKind(userAgent: string): DeviceKind {
  if (/iphone|ipad|ipod/i.test(userAgent)) return "ios";
  if (/android/i.test(userAgent)) return "android";
  return "desktop";
}

// Prüft die Antwort von /api/portal/app/connect auf die nötigen Felder.
export function parseAppConnect(d: unknown): AppConnectData | null {
  if (typeof d !== "object" || d === null) return null;
  const o = d as Record<string, unknown>;
  if (typeof o.qr !== "string" || !o.qr.startsWith("data:image/png;base64,")) return null;
  if (typeof o.app_link !== "string" || typeof o.pairing_code !== "string") return null;
  const ttl = Number(o.expires_in);
  return {
    qr: o.qr,
    app_link: o.app_link,
    pairing_code: o.pairing_code,
    expires_in: Number.isFinite(ttl) && ttl > 0 ? ttl : 180,
    ios_url: typeof o.ios_url === "string" ? o.ios_url : "",
    android_url: typeof o.android_url === "string" ? o.android_url : "",
  };
}

export type PortalPairing = { id: string; pairing_code: string; device_label: string; requested_at: string };
export type PortalDevice = { id: string; device_label: string; created_at: string; last_used_at: string };

// ISO-Zeitpunkt → "03.11.2026, 11:15" (Wien); leer oder ungültig → "–".
export function formatDateTime(iso: string): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "–";
  return d.toLocaleString("de-AT", {
    timeZone: "Europe/Vienna",
    day: "2-digit",
    month: "2-digit",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
