"use client";

// Einstellungen › Mitgliederportal › Portal-Erweiterungen: zusätzliche Tabs, die eine
// externe Seite einbetten. Ändern nur für Admins; der Signaturschlüssel erscheint nur
// direkt nach dem Anlegen bzw. Erneuern.

import { useState } from "react";
import { useRouter } from "next/navigation";
import type { PortalExtension } from "@/lib/api";
import { describeRelease, parseMemberNumbers } from "@/lib/portal-extensions";

const inputClass =
  "w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent";
const labelClass = "block text-sm font-medium text-slate-700 mb-1.5";

type Draft = {
  id: string | null;
  title: string;
  url: string;
  allMembers: boolean;
  memberText: string;
  sortOrder: string;
  enabled: boolean;
};

const emptyDraft: Draft = { id: null, title: "", url: "", allMembers: false, memberText: "", sortOrder: "0", enabled: true };

function draftFrom(e: PortalExtension): Draft {
  return {
    id: e.id,
    title: e.title,
    url: e.url,
    allMembers: e.member_numbers === null,
    memberText: (e.member_numbers ?? []).join(", "),
    sortOrder: String(e.sort_order),
    enabled: e.enabled,
  };
}

async function errorText(res: Response): Promise<string> {
  const body = await res.json().catch(() => null);
  return (body && (body.error || body.message)) || `Fehler ${res.status}`;
}

export default function PortalExtensions({
  eegId,
  extensions,
  isAdmin,
}: {
  eegId: string;
  extensions: PortalExtension[];
  isAdmin: boolean;
}) {
  const router = useRouter();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [secret, setSecret] = useState<{ title: string; id: string; value: string } | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [confirmRotate, setConfirmRotate] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [unknownMembers, setUnknownMembers] = useState<{ title: string; numbers: string[] } | null>(null);

  const base = `/api/eegs/${eegId}/portal-extensions`;

  async function save() {
    if (!draft) return;
    const memberNumbers = draft.allMembers ? null : parseMemberNumbers(draft.memberText);
    if (memberNumbers !== null && memberNumbers.length === 0) {
      setError("Bitte mindestens eine Mitgliedsnummer angeben oder „Alle Mitglieder“ wählen.");
      return;
    }
    const sortOrder = Number.parseInt(draft.sortOrder || "0", 10);
    const body = {
      title: draft.title,
      url: draft.url,
      member_numbers: memberNumbers,
      sort_order: Number.isFinite(sortOrder) ? sortOrder : 0,
      enabled: draft.enabled,
    };
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(draft.id ? `${base}/${draft.id}` : base, {
        method: draft.id ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        setError(await errorText(res));
        return;
      }
      // Antwort: {extension, secret?, unknown_member_numbers}. Ein Schlüssel kommt beim Anlegen
      // und wenn sich die Herkunft der Adresse geändert hat (der alte gilt dann nicht mehr).
      const data = await res.json().catch(() => null);
      if (data?.extension && typeof data.secret === "string" && data.secret) {
        setSecret({ title: data.extension.title, id: data.extension.id, value: data.secret });
        setCopied(false);
      }
      const unknown: string[] = Array.isArray(data?.unknown_member_numbers) ? data.unknown_member_numbers : [];
      setUnknownMembers(unknown.length > 0 ? { title: data.extension.title, numbers: unknown } : null);
      setDraft(null);
      router.refresh();
    } finally {
      setBusy(false);
    }
  }

  async function rotate(e: PortalExtension) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`${base}/${e.id}/rotate-secret`, { method: "POST" });
      if (!res.ok) {
        setError(await errorText(res));
        return;
      }
      const data = await res.json();
      setSecret({ title: e.title, id: e.id, value: data.secret });
      setCopied(false);
      setConfirmRotate(null);
    } finally {
      setBusy(false);
    }
  }

  async function remove(e: PortalExtension) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`${base}/${e.id}`, { method: "DELETE" });
      if (!res.ok && res.status !== 204) {
        setError(await errorText(res));
        return;
      }
      setConfirmDelete(null);
      if (secret?.id === e.id) setSecret(null);
      router.refresh();
    } finally {
      setBusy(false);
    }
  }

  async function copySecret() {
    if (!secret) return;
    try {
      await navigator.clipboard.writeText(secret.value);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div className="mt-6 max-w-2xl bg-white rounded-xl border border-slate-200 p-6 space-y-5">
      <div>
        <h2 className="text-base font-semibold text-slate-900 mb-1">Portal-Erweiterungen</h2>
        <p className="text-sm text-slate-500">
          Zusätzliche Tabs im Mitgliederportal, die eine externe Seite einbetten. Die Seite erhält auf Anfrage ein
          5 Minuten gültiges, mit dem Schlüssel der Erweiterung signiertes Token (Mitglied, EEG, Mitgliedsnummer, ohne
          Name und Mailadresse). Freigabe für alle Mitglieder oder nur für ausgewählte Mitgliedsnummern.
        </p>
      </div>

      {error && <div className="p-3 rounded-lg bg-red-50 border border-red-200 text-sm text-red-800">{error}</div>}

      {unknownMembers && (
        <div className="p-3 rounded-lg bg-amber-50 border border-amber-200 text-sm text-amber-900">
          Für „{unknownMembers.title}“ freigegeben, aber in dieser EEG nicht vorhanden:{" "}
          {unknownMembers.numbers.join(", ")}. Diese Nummern sehen den Tab nicht.
        </div>
      )}

      {secret && (
        <div className="p-4 rounded-lg bg-green-50 border border-green-200 space-y-2">
          <p className="text-sm font-medium text-green-900">Signaturschlüssel für „{secret.title}“</p>
          <p className="text-xs text-green-800">
            Wird nur jetzt angezeigt. Bei der eingebetteten Seite hinterlegen; sie prüft damit Signatur (HS256),
            <code className="mx-1">aud</code>= <code>{secret.id}</code> und <code>exp</code>.
          </p>
          <div className="flex gap-2">
            <code className="flex-1 px-3 py-2 bg-white border border-green-200 rounded text-xs break-all">{secret.value}</code>
            <button
              type="button"
              onClick={copySecret}
              className="px-3 py-2 text-sm font-medium text-green-900 bg-white border border-green-300 rounded-lg hover:bg-green-100"
            >
              {copied ? "Kopiert" : "Kopieren"}
            </button>
          </div>
          <button type="button" onClick={() => setSecret(null)} className="text-xs text-green-800 underline">
            Ausblenden
          </button>
        </div>
      )}

      {extensions.length === 0 ? (
        <p className="text-sm text-slate-500">Keine Portal-Erweiterungen angelegt.</p>
      ) : (
        <ul className="divide-y divide-slate-100 border border-slate-200 rounded-lg">
          {extensions.map((e) => (
            <li key={e.id} className="p-4 space-y-2">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className="text-sm font-medium text-slate-900">
                    {e.title}{" "}
                    <span
                      className={`ml-1 text-xs px-2 py-0.5 rounded-full ${
                        e.enabled ? "bg-green-100 text-green-800" : "bg-slate-100 text-slate-600"
                      }`}
                    >
                      {e.enabled ? "aktiv" : "aus"}
                    </span>
                  </p>
                  <p className="text-xs text-slate-500 break-all">{e.url}</p>
                  <p className="text-xs text-slate-500">
                    Freigabe: {describeRelease(e.member_numbers)} · Reihenfolge {e.sort_order}
                  </p>
                  <p className="text-xs text-slate-400 break-all">ID: {e.id}</p>
                </div>
                {isAdmin && (
                  <div className="flex flex-col items-end gap-1 shrink-0">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        setDraft(draftFrom(e));
                        setError(null);
                      }}
                      className="text-sm text-blue-600 hover:underline disabled:opacity-50"
                    >
                      Bearbeiten
                    </button>
                    {confirmRotate === e.id ? (
                      <span className="text-xs text-slate-600">
                        Alter Schlüssel wird ungültig.{" "}
                        <button type="button" disabled={busy} onClick={() => rotate(e)} className="text-amber-700 underline">
                          Erneuern
                        </button>{" "}
                        <button type="button" onClick={() => setConfirmRotate(null)} className="underline">
                          Abbrechen
                        </button>
                      </span>
                    ) : (
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => setConfirmRotate(e.id)}
                        className="text-sm text-slate-600 hover:underline disabled:opacity-50"
                      >
                        Schlüssel erneuern
                      </button>
                    )}
                    {confirmDelete === e.id ? (
                      <span className="text-xs text-slate-600">
                        Wirklich entfernen?{" "}
                        <button type="button" disabled={busy} onClick={() => remove(e)} className="text-red-700 underline">
                          Entfernen
                        </button>{" "}
                        <button type="button" onClick={() => setConfirmDelete(null)} className="underline">
                          Abbrechen
                        </button>
                      </span>
                    ) : (
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => setConfirmDelete(e.id)}
                        className="text-sm text-red-600 hover:underline disabled:opacity-50"
                      >
                        Entfernen
                      </button>
                    )}
                  </div>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}

      {isAdmin && !draft && (
        <button
          type="button"
          onClick={() => {
            setDraft({ ...emptyDraft });
            setError(null);
          }}
          className="px-4 py-2 text-sm font-medium text-white bg-blue-600 rounded-lg hover:bg-blue-700"
        >
          Erweiterung hinzufügen
        </button>
      )}

      {isAdmin && draft && (
        <div className="p-4 bg-slate-50 rounded-lg border border-slate-200 space-y-4">
          <p className="text-sm font-medium text-slate-900">{draft.id ? "Erweiterung bearbeiten" : "Neue Erweiterung"}</p>
          <div>
            <label htmlFor="pe_title" className={labelClass}>Titel des Tabs</label>
            <input
              id="pe_title"
              className={inputClass}
              maxLength={40}
              value={draft.title}
              onChange={(ev) => setDraft({ ...draft, title: ev.target.value })}
            />
          </div>
          <div>
            <label htmlFor="pe_url" className={labelClass}>Adresse der Seite</label>
            <input
              id="pe_url"
              type="url"
              className={inputClass}
              maxLength={500}
              placeholder="https://…"
              value={draft.url}
              onChange={(ev) => setDraft({ ...draft, url: ev.target.value })}
            />
            <p className="text-xs text-slate-500 mt-1">
              Nur https und nicht die Adresse des Portals selbst. Die Seite muss das Einbetten im Portal erlauben.
              Ändert sich die Herkunft (Schema, Host, Port), gibt es einen neuen Schlüssel.
            </p>
          </div>
          <fieldset className="space-y-2">
            <legend className={labelClass}>Freigabe</legend>
            <label className="flex items-center gap-2 text-sm text-slate-700">
              <input
                type="radio"
                name="pe_release"
                checked={!draft.allMembers}
                onChange={() => setDraft({ ...draft, allMembers: false })}
              />
              Nur diese Mitgliedsnummern
            </label>
            {!draft.allMembers && (
              <textarea
                className={inputClass}
                rows={2}
                placeholder="z. B. 0001, 0002"
                value={draft.memberText}
                onChange={(ev) => setDraft({ ...draft, memberText: ev.target.value })}
              />
            )}
            <label className="flex items-center gap-2 text-sm text-slate-700">
              <input
                type="radio"
                name="pe_release"
                checked={draft.allMembers}
                onChange={() => setDraft({ ...draft, allMembers: true })}
              />
              Alle Mitglieder
            </label>
          </fieldset>
          <div className="grid grid-cols-2 gap-4">
            <div>
              <label htmlFor="pe_sort" className={labelClass}>Reihenfolge</label>
              <input
                id="pe_sort"
                type="number"
                min={0}
                max={1000}
                className={inputClass}
                value={draft.sortOrder}
                onChange={(ev) => setDraft({ ...draft, sortOrder: ev.target.value })}
              />
            </div>
            <label className="flex items-center gap-2 text-sm text-slate-700 mt-7">
              <input
                type="checkbox"
                checked={draft.enabled}
                onChange={(ev) => setDraft({ ...draft, enabled: ev.target.checked })}
                className="h-4 w-4 rounded border-slate-300 text-blue-600"
              />
              Im Portal anzeigen
            </label>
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
