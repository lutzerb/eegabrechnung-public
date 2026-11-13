"use client";

// Tab „App verbinden“: QR-Code und Kurzcode, mit denen sich die Mitglieder-App anmeldet.
// Ein abgelaufener Code wird bewusst nicht automatisch ersetzt („Neu laden“), damit ein
// gerade gescannter Code nicht still ungültig wird.

import { useCallback, useEffect, useRef, useState } from "react";
import {
  deviceKind,
  formatDateTime,
  formatPairingCode,
  formatRemaining,
  parseAppConnect,
  remainingSeconds,
  type AppConnectData,
  type DeviceKind,
  type PortalDevice,
  type PortalPairing,
} from "@/lib/portal-app";

// Geräteverwaltung über das App-Backend: "off" = nicht eingerichtet (404), "down" = nicht erreichbar.
type Mgmt = "loading" | "on" | "off" | "down";

export default function PortalAppConnect() {
  const [data, setData] = useState<AppConnectData | null>(null);
  // Ablaufzeitpunkt (ms seit Epoch) statt eines heruntergezählten Werts: Timer im
  // Hintergrund-Tab werden gedrosselt, die Restzeit bleibt so trotzdem richtig.
  const [deadline, setDeadline] = useState(0);
  const [remaining, setRemaining] = useState(0);
  // Nur die Antwort des zuletzt gestarteten Abrufs zählt; ältere werden abgebrochen.
  const pending = useRef<AbortController | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [device, setDevice] = useState<DeviceKind>("desktop");
  const [mgmt, setMgmt] = useState<Mgmt>("loading");
  const [pairings, setPairings] = useState<PortalPairing[]>([]);
  const [devices, setDevices] = useState<PortalDevice[]>([]);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ ok: boolean; text: string } | null>(null);
  const [confirmRevoke, setConfirmRevoke] = useState<string | null>(null);

  const loadDevices = useCallback(async () => {
    try {
      const res = await fetch("/api/portal/app/devices", { cache: "no-store" });
      if (res.status === 404) {
        setMgmt("off");
        return;
      }
      if (!res.ok) {
        setMgmt("down");
        return;
      }
      setDevices((await res.json()) as PortalDevice[]);
      setMgmt("on");
    } catch {
      setMgmt("down");
    }
  }, []);

  const loadPairings = useCallback(async () => {
    try {
      const res = await fetch("/api/portal/app/pairings", { cache: "no-store" });
      if (res.ok) setPairings((await res.json()) as PortalPairing[]);
    } catch {
      // nächster Versuch beim nächsten Intervall
    }
  }, []);

  useEffect(() => {
    loadDevices();
  }, [loadDevices]);

  // Verbindungswünsche alle 3 s abfragen, solange die Geräteverwaltung erreichbar ist.
  useEffect(() => {
    if (mgmt !== "on") return;
    loadPairings();
    const id = setInterval(loadPairings, 3000);
    return () => clearInterval(id);
  }, [mgmt, loadPairings]);

  const respond = useCallback(
    async (p: PortalPairing, action: "confirm" | "reject") => {
      setBusyId(p.id);
      setNotice(null);
      try {
        const res = await fetch(`/api/portal/app/pairings/${encodeURIComponent(p.id)}/${action}`, { method: "POST" });
        if (res.status === 204) {
          setPairings((prev) => prev.filter((x) => x.id !== p.id));
          setNotice({
            ok: true,
            text: action === "confirm" ? `„${p.device_label || "Gerät"}“ ist jetzt verbunden.` : "Die Anfrage wurde abgelehnt.",
          });
          if (action === "confirm") loadDevices();
        } else if (res.status === 410) {
          setNotice({ ok: false, text: "Die Anfrage ist abgelaufen. Starten Sie die Verbindung in der App neu." });
          loadPairings();
        } else if (res.status === 503) {
          setNotice({ ok: false, text: "Die Geräteverwaltung ist gerade nicht erreichbar. Bitte später erneut versuchen." });
        } else {
          setNotice({ ok: false, text: "Die Anfrage ist nicht mehr offen." });
          loadPairings();
        }
      } finally {
        setBusyId(null);
      }
    },
    [loadDevices, loadPairings],
  );

  const revoke = useCallback(
    async (d: PortalDevice) => {
      setBusyId(d.id);
      setNotice(null);
      try {
        const res = await fetch(`/api/portal/app/devices/${encodeURIComponent(d.id)}`, { method: "DELETE" });
        if (res.status === 204) {
          setDevices((prev) => prev.filter((x) => x.id !== d.id));
          setNotice({ ok: true, text: `„${d.device_label || "Gerät"}“ wurde getrennt.` });
        } else {
          setNotice({ ok: false, text: "Das Gerät konnte nicht getrennt werden. Bitte später erneut versuchen." });
          loadDevices();
        }
      } finally {
        setBusyId(null);
        setConfirmRevoke(null);
      }
    },
    [loadDevices],
  );

  useEffect(() => {
    setDevice(deviceKind(navigator.userAgent));
  }, []);

  const load = useCallback(async () => {
    pending.current?.abort();
    const ctrl = new AbortController();
    pending.current = ctrl;
    setLoading(true);
    setError(null);
    try {
      const res = await fetch("/api/portal/app/connect", { method: "POST", cache: "no-store", signal: ctrl.signal });
      const parsed = res.ok ? parseAppConnect(await res.json().catch(() => null)) : null;
      if (ctrl.signal.aborted) return;
      if (!parsed) {
        setData(null);
        setError(res.status === 429 ? "Zu viele Versuche. Bitte in einer Minute erneut laden." : "Der Code konnte nicht geladen werden.");
        return;
      }
      const until = Date.now() + parsed.expires_in * 1000;
      setData(parsed);
      setDeadline(until);
      setRemaining(remainingSeconds(until, Date.now()));
    } catch {
      if (ctrl.signal.aborted) return;
      setData(null);
      setError("Der Code konnte nicht geladen werden.");
    } finally {
      if (pending.current === ctrl) {
        pending.current = null;
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    load();
    return () => pending.current?.abort();
  }, [load]);

  useEffect(() => {
    if (!data || deadline === 0) return;
    const tick = () => setRemaining(remainingSeconds(deadline, Date.now()));
    tick();
    const id = setInterval(tick, 1000);
    // Beim Zurückkehren in den Tab sofort neu rechnen.
    document.addEventListener("visibilitychange", tick);
    return () => {
      clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [data, deadline]);

  const expired = data !== null && remaining <= 0;

  return (
    <div className="max-w-md space-y-5">
      <div>
        <h2 className="text-lg font-semibold text-slate-900">App verbinden</h2>
        <p className="text-sm text-slate-500 mt-1">
          Scannen Sie den Code mit der App oder geben Sie den Kurzcode in der App ein. Danach sehen Sie Ihre Daten
          auch in der App.
        </p>
      </div>

      {notice && (
        <p className={`text-sm rounded-lg px-4 py-2 ${notice.ok ? "bg-green-50 text-green-800" : "bg-amber-50 text-amber-800"}`}>
          {notice.text}
        </p>
      )}

      {pairings.map((p) => (
        <div key={p.id} className="rounded-xl border-2 border-amber-300 bg-amber-50 p-5 space-y-3">
          <p className="text-sm font-semibold text-slate-900">
            Verbindungsanfrage von „{p.device_label || "Unbekanntes Gerät"}“
          </p>
          {p.pairing_code && (
            <p className="text-sm text-slate-700">
              Code in der App: <span className="font-mono font-bold tracking-widest">{p.pairing_code}</span>
            </p>
          )}
          <p className="text-sm text-slate-700">
            Bestätigen Sie nur, wenn Sie gerade <strong>selbst</strong> die App verbinden und dort derselbe Code steht.
            Ihre Energiegemeinschaft fragt Sie nie am Telefon nach einem Code.
          </p>
          <div className="flex gap-2">
            <button
              type="button"
              disabled={busyId === p.id}
              onClick={() => respond(p, "confirm")}
              className="px-4 py-2 text-sm font-medium rounded-lg bg-slate-900 text-white hover:bg-slate-800 disabled:opacity-50"
            >
              Bestätigen
            </button>
            <button
              type="button"
              disabled={busyId === p.id}
              onClick={() => respond(p, "reject")}
              className="px-4 py-2 text-sm font-medium rounded-lg border border-slate-300 text-slate-700 bg-white hover:bg-slate-50 disabled:opacity-50"
            >
              Ablehnen
            </button>
          </div>
        </div>
      ))}

      {loading && !data && <p className="text-sm text-slate-500">Wird geladen …</p>}

      {error && (
        <div className="space-y-2">
          <p className="text-sm text-red-600">{error}</p>
          <button
            type="button"
            onClick={load}
            className="px-4 py-2 text-sm font-medium rounded-lg bg-slate-900 text-white hover:bg-slate-800 transition-colors"
          >
            Erneut versuchen
          </button>
        </div>
      )}

      {data && expired && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 space-y-3 text-center">
          <p className="text-sm text-slate-700">Der Code ist aus Sicherheitsgründen abgelaufen.</p>
          <button
            type="button"
            onClick={load}
            disabled={loading}
            className="px-4 py-2 text-sm font-medium rounded-lg bg-slate-900 text-white hover:bg-slate-800 transition-colors disabled:opacity-50"
          >
            Neu laden
          </button>
        </div>
      )}

      {data && !expired && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 flex flex-col items-center gap-4">
          {device === "android" && (
            <a
              href={data.app_link}
              className="w-full text-center px-4 py-3 text-sm font-semibold rounded-lg bg-slate-900 text-white hover:bg-slate-800 transition-colors"
            >
              In der App öffnen
            </a>
          )}
          {device === "ios" && (
            <p className="w-full rounded-lg border border-slate-200 bg-slate-50 px-4 py-3 text-sm text-slate-700">
              Am iPhone: Öffnen Sie die App und geben Sie dort den Kurzcode unten ein.
            </p>
          )}
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src={data.qr}
            alt="QR-Code zum Verbinden der App"
            className="w-64 h-64 max-w-full rounded-lg border border-slate-200 bg-white p-2"
          />
          <div className="text-center">
            <p className="text-xs text-slate-500 mb-1">Kamera geht nicht? Diesen Code in der App eingeben:</p>
            <p className="font-mono text-2xl font-bold tracking-widest text-slate-900">{formatPairingCode(data.pairing_code)}</p>
          </div>
          <p className="text-xs text-slate-500 text-center">
            Gültig noch <span className="font-medium text-slate-700 tabular-nums">{formatRemaining(remaining)}</span>.
            Geben Sie den Code an niemanden weiter.
          </p>
          {(data.ios_url || data.android_url) && (
            <div className="flex flex-wrap justify-center gap-3">
              {data.ios_url && device !== "android" && (
                <a
                  href={data.ios_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="px-4 py-2 text-sm font-medium rounded-lg border border-slate-300 text-slate-700 hover:bg-slate-50"
                >
                  App für iPhone laden
                </a>
              )}
              {data.android_url && device !== "ios" && (
                <a
                  href={data.android_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="px-4 py-2 text-sm font-medium rounded-lg border border-slate-300 text-slate-700 hover:bg-slate-50"
                >
                  App für Android laden
                </a>
              )}
            </div>
          )}
        </div>
      )}

      {mgmt === "down" && (
        <p className="text-sm text-slate-500">Die Geräteverwaltung ist gerade nicht erreichbar. Das Portal funktioniert weiter.</p>
      )}

      {mgmt === "on" && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 space-y-3">
          <h3 className="text-sm font-semibold text-slate-900">Verbundene Geräte</h3>
          {devices.length === 0 ? (
            <p className="text-sm text-slate-500">Noch kein Gerät verbunden.</p>
          ) : (
            <ul className="divide-y divide-slate-100">
              {devices.map((d) => (
                <li key={d.id} className="py-2 flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-sm font-medium text-slate-900">{d.device_label || "Unbekanntes Gerät"}</p>
                    <p className="text-xs text-slate-500">
                      verbunden {formatDateTime(d.created_at)} · zuletzt genutzt {formatDateTime(d.last_used_at)}
                    </p>
                  </div>
                  {confirmRevoke === d.id ? (
                    <span className="text-xs text-slate-600 shrink-0 text-right">
                      Gerät wird sofort abgemeldet.{" "}
                      <button type="button" disabled={busyId === d.id} onClick={() => revoke(d)} className="text-red-700 underline">
                        Trennen
                      </button>{" "}
                      <button type="button" onClick={() => setConfirmRevoke(null)} className="underline">
                        Abbrechen
                      </button>
                    </span>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setConfirmRevoke(d.id)}
                      className="text-sm text-red-600 hover:underline shrink-0"
                    >
                      Trennen
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}
