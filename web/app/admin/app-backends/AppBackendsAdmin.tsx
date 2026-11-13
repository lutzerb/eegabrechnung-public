"use client";

// App-Backends verwalten: anlegen, Rückruf-Adresse ändern, API-Schlüssel erneuern,
// widerrufen. Der API-Schlüssel erscheint nur direkt nach dem Anlegen bzw. Erneuern.

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import type { AppBackend } from "@/lib/api";

const inputClass =
  "w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent";
const labelClass = "block text-sm font-medium text-slate-700 mb-1.5";

type Draft = { id: string | null; name: string; callbackUrl: string; callbackToken: string; hasToken: boolean };

async function errorText(res: Response): Promise<string> {
  const body = await res.json().catch(() => null);
  return (body && (body.error || body.message)) || `Fehler ${res.status}`;
}

function datum(iso: string): string {
  return new Date(iso).toLocaleString("de-AT", { timeZone: "Europe/Vienna", dateStyle: "medium", timeStyle: "short" });
}

export default function AppBackendsAdmin({ backends: initial }: { backends: AppBackend[] }) {
  const router = useRouter();
  // Die Liste wird nach jeder Aktion sofort aus der Antwort der API nachgeführt und mit
  // dem Server-Stand abgeglichen, sobald router.refresh() neue Daten liefert.
  const [backends, setBackends] = useState<AppBackend[]>(initial);
  useEffect(() => setBackends(initial), [initial]);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [key, setKey] = useState<{ name: string; value: string } | null>(null);
  const [confirm, setConfirm] = useState<{ id: string; action: "rotate" | "revoke" } | null>(null);
  const [copied, setCopied] = useState(false);

  async function save() {
    if (!draft) return;
    const body: Record<string, string> = { name: draft.name, callback_base_url: draft.callbackUrl };
    // Leeres Feld beim Bearbeiten = gespeicherten Rückruf-Schlüssel behalten.
    if (!draft.id || draft.callbackToken.trim() !== "") body.callback_token = draft.callbackToken;
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(draft.id ? `/api/app-backends/${draft.id}` : "/api/app-backends", {
        method: draft.id ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        setError(await errorText(res));
        return;
      }
      const data = await res.json().catch(() => null);
      if (!draft.id && data?.backend) {
        const created: AppBackend = data.backend;
        setBackends((list) => [created, ...list.filter((x) => x.id !== created.id)]);
        setKey({ name: created.name, value: data.api_key });
        setCopied(false);
      } else if (draft.id && data?.id) {
        const updated: AppBackend = data;
        setBackends((list) => list.map((x) => (x.id === updated.id ? updated : x)));
      }
      setDraft(null);
      router.refresh();
    } finally {
      setBusy(false);
    }
  }

  async function act(b: AppBackend, action: "rotate" | "revoke") {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`/api/app-backends/${b.id}/${action === "rotate" ? "rotate-key" : "revoke"}`, { method: "POST" });
      if (!res.ok && res.status !== 204) {
        setError(await errorText(res));
        return;
      }
      if (action === "rotate") {
        const data = await res.json();
        setKey({ name: b.name, value: data.api_key });
        setCopied(false);
      } else {
        const now = new Date().toISOString();
        setBackends((list) => list.map((x) => (x.id === b.id ? { ...x, revoked_at: x.revoked_at ?? now } : x)));
      }
      setConfirm(null);
      router.refresh();
    } finally {
      setBusy(false);
    }
  }

  async function copyKey() {
    if (!key) return;
    try {
      await navigator.clipboard.writeText(key.value);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div className="space-y-5">
      {error && <div className="p-3 rounded-lg bg-red-50 border border-red-200 text-sm text-red-800">{error}</div>}

      {key && (
        <div className="p-4 rounded-lg bg-green-50 border border-green-200 space-y-2">
          <p className="text-sm font-medium text-green-900">API-Schlüssel für „{key.name}“</p>
          <p className="text-xs text-green-800">
            Wird nur jetzt angezeigt. Im App-Backend als <code>Authorization: Bearer …</code> hinterlegen.
          </p>
          <div className="flex gap-2">
            <code className="flex-1 px-3 py-2 bg-white border border-green-200 rounded text-xs break-all">{key.value}</code>
            <button
              type="button"
              onClick={copyKey}
              className="px-3 py-2 text-sm font-medium text-green-900 bg-white border border-green-300 rounded-lg hover:bg-green-100"
            >
              {copied ? "Kopiert" : "Kopieren"}
            </button>
          </div>
          <button type="button" onClick={() => setKey(null)} className="text-xs text-green-800 underline">
            Ausblenden
          </button>
        </div>
      )}

      {backends.length === 0 ? (
        <p className="text-sm text-slate-500">Noch kein App-Backend angelegt.</p>
      ) : (
        <ul className="divide-y divide-slate-100 bg-white border border-slate-200 rounded-xl">
          {backends.map((b) => {
            const revoked = b.revoked_at !== null;
            return (
              <li key={b.id} className="p-4 flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className="text-sm font-medium text-slate-900">
                    {b.name}{" "}
                    <span
                      className={`ml-1 text-xs px-2 py-0.5 rounded-full ${
                        revoked ? "bg-slate-100 text-slate-600" : "bg-green-100 text-green-800"
                      }`}
                    >
                      {revoked ? "widerrufen" : "aktiv"}
                    </span>
                  </p>
                  <p className="text-xs text-slate-500 break-all">
                    Rückruf: {b.callback_base_url || "–"} · Rückruf-Schlüssel {b.has_callback_token ? "hinterlegt" : "fehlt"}
                  </p>
                  <p className="text-xs text-slate-400">
                    angelegt {datum(b.created_at)}
                    {revoked && b.revoked_at ? ` · widerrufen ${datum(b.revoked_at)}` : ""}
                  </p>
                </div>
                {!revoked && (
                  <div className="flex flex-col items-end gap-1 shrink-0">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        setDraft({ id: b.id, name: b.name, callbackUrl: b.callback_base_url, callbackToken: "", hasToken: b.has_callback_token });
                        setError(null);
                      }}
                      className="text-sm text-blue-600 hover:underline disabled:opacity-50"
                    >
                      Bearbeiten
                    </button>
                    {confirm?.id === b.id ? (
                      <span className="text-xs text-slate-600 text-right">
                        {confirm.action === "rotate" ? "Alter Schlüssel wird sofort ungültig." : "Backend wird sofort gesperrt."}{" "}
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => act(b, confirm.action)}
                          className={confirm.action === "rotate" ? "text-amber-700 underline" : "text-red-700 underline"}
                        >
                          {confirm.action === "rotate" ? "Erneuern" : "Widerrufen"}
                        </button>{" "}
                        <button type="button" onClick={() => setConfirm(null)} className="underline">
                          Abbrechen
                        </button>
                      </span>
                    ) : (
                      <>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => setConfirm({ id: b.id, action: "rotate" })}
                          className="text-sm text-slate-600 hover:underline disabled:opacity-50"
                        >
                          API-Schlüssel erneuern
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => setConfirm({ id: b.id, action: "revoke" })}
                          className="text-sm text-red-600 hover:underline disabled:opacity-50"
                        >
                          Widerrufen
                        </button>
                      </>
                    )}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {!draft && (
        <button
          type="button"
          onClick={() => {
            setDraft({ id: null, name: "", callbackUrl: "", callbackToken: "", hasToken: false });
            setError(null);
          }}
          className="px-4 py-2 text-sm font-medium text-white bg-blue-600 rounded-lg hover:bg-blue-700"
        >
          App-Backend hinzufügen
        </button>
      )}

      {draft && (
        <div className="p-4 bg-white rounded-xl border border-slate-200 space-y-4">
          <p className="text-sm font-medium text-slate-900">{draft.id ? "App-Backend bearbeiten" : "Neues App-Backend"}</p>
          <div>
            <label htmlFor="ab_name" className={labelClass}>Name</label>
            <input
              id="ab_name"
              className={inputClass}
              maxLength={60}
              value={draft.name}
              onChange={(ev) => setDraft({ ...draft, name: ev.target.value })}
            />
          </div>
          <div>
            <label htmlFor="ab_cb" className={labelClass}>Rückruf-Adresse (optional)</label>
            <input
              id="ab_cb"
              type="url"
              className={inputClass}
              maxLength={500}
              placeholder="https://…"
              value={draft.callbackUrl}
              onChange={(ev) => setDraft({ ...draft, callbackUrl: ev.target.value })}
            />
            <p className="text-xs text-slate-500 mt-1">
              Basis für Bestätigungen und Geräteliste im Portal. Nur https auf eine öffentliche Adresse; eine interne
              Adresse im Cluster (auch mit http) nur, wenn der Host beim Betrieb freigegeben ist
              (APP_CALLBACK_ALLOWED_HOSTS).
            </p>
          </div>
          <div>
            <label htmlFor="ab_tok" className={labelClass}>Rückruf-Schlüssel (optional)</label>
            <input
              id="ab_tok"
              type="password"
              autoComplete="off"
              className={inputClass}
              maxLength={512}
              placeholder={draft.id && draft.hasToken ? "hinterlegt – leer lassen zum Behalten" : ""}
              value={draft.callbackToken}
              onChange={(ev) => setDraft({ ...draft, callbackToken: ev.target.value })}
            />
            <p className="text-xs text-slate-500 mt-1">Den sendet der Server bei Rückrufen an das App-Backend mit.</p>
          </div>
          <div className="flex gap-2">
            <button
              type="button"
              disabled={busy}
              onClick={save}
              className="px-4 py-2 text-sm font-medium text-white bg-blue-600 rounded-lg hover:bg-blue-700 disabled:opacity-50"
            >
              {draft.id ? "Speichern" : "Anlegen"}
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setDraft(null);
                setError(null);
              }}
              className="px-4 py-2 text-sm font-medium text-slate-700 bg-white border border-slate-300 rounded-lg hover:bg-slate-50"
            >
              Abbrechen
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
