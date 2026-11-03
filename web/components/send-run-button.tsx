"use client";

import { useState } from "react";
import { useFormStatus } from "react-dom";

function SubmitButton() {
  const { pending } = useFormStatus();
  return (
    <button
      type="submit"
      disabled={pending}
      className="px-3 py-1.5 text-sm font-medium text-white bg-blue-600 rounded hover:bg-blue-700 transition-colors disabled:opacity-60 disabled:cursor-not-allowed flex items-center gap-1.5"
    >
      {pending && (
        <svg className="animate-spin h-3.5 w-3.5" viewBox="0 0 24 24" fill="none">
          <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
          <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z" />
        </svg>
      )}
      {pending ? "Wird versendet…" : "Jetzt versenden"}
    </button>
  );
}

interface Preview {
  subject: string;
  body: string;
  to: string;
  member_name: string;
  invoice_id: string;
  attachment: string;
  candidates: { invoice_id: string; member_name: string }[];
}

interface SendRunButtonProps {
  eegId: string;
  runId: string;
  sendRunAction: (formData: FormData) => Promise<void>;
}

const MAX_NOTE = 2000;

export default function SendRunButton({ eegId, runId, sendRunAction }: SendRunButtonProps) {
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [loading, setLoading] = useState(false);

  async function loadPreview(invoiceId?: string) {
    setLoading(true);
    setPreviewError("");
    try {
      const res = await fetch(`/api/eegs/${eegId}/billing/runs/${runId}/send-preview`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ note, invoice_id: invoiceId ?? preview?.invoice_id ?? "" }),
      });
      if (!res.ok) {
        const text = await res.text();
        let msg = text;
        try { msg = JSON.parse(text).error || text; } catch {}
        throw new Error(msg || "Vorschau fehlgeschlagen.");
      }
      setPreview(await res.json());
    } catch (e: unknown) {
      setPreview(null);
      setPreviewError((e as { message?: string }).message || "Vorschau fehlgeschlagen.");
    } finally {
      setLoading(false);
    }
  }

  const trimmedNote = note.trim();

  // Highlight the note inside the rendered body.
  function renderBody(body: string) {
    if (!trimmedNote || !body.includes(trimmedNote)) return body;
    const i = body.indexOf(trimmedNote);
    return (
      <>
        {body.slice(0, i)}
        <mark className="bg-yellow-100 text-slate-900 rounded px-0.5">{trimmedNote}</mark>
        {body.slice(i + trimmedNote.length)}
      </>
    );
  }

  return (
    <>
      <button
        type="button"
        onClick={() => {
          setOpen(true);
          void loadPreview();
        }}
        className="px-3 py-1 text-xs font-medium text-white bg-blue-600 rounded hover:bg-blue-700 transition-colors"
      >
        Rechnungen versenden
      </button>

      {open && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4">
          <div className="bg-white rounded-xl shadow-xl w-full max-w-3xl max-h-[90vh] overflow-y-auto p-6">
            <h2 className="text-base font-semibold text-slate-900 mb-1">Rechnungen versenden</h2>
            <p className="text-xs text-slate-500 mb-4">
              Die Anmerkung wird nur für diesen Versand in jede E-Mail eingefügt (vor der Grußformel) und nicht
              gespeichert. Bei einem eigenen E-Mail-Text kann sie mit <code>{"{{anmerkung}}"}</code> platziert werden.
            </p>

            <form action={sendRunAction}>
              <input type="hidden" name="runId" value={runId} />
              <label className="block text-sm font-medium text-slate-700 mb-1.5">
                Anmerkung (optional)
              </label>
              <textarea
                name="note"
                value={note}
                onChange={(e) => setNote(e.target.value)}
                maxLength={MAX_NOTE}
                rows={4}
                placeholder="z. B. Aufgrund einer Datenlücke im Oktober wurden …"
                className="w-full px-3 py-2 border border-slate-300 rounded-lg text-sm text-slate-900 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
              />
              <div className="text-xs text-slate-400 text-right mb-3">{note.length}/{MAX_NOTE}</div>

              <div className="flex items-center justify-between mb-2 gap-2">
                <h3 className="text-sm font-medium text-slate-700">Vorschau</h3>
                <div className="flex items-center gap-2">
                  {preview && preview.candidates.length > 1 && (
                    <select
                      value={preview.invoice_id}
                      onChange={(e) => void loadPreview(e.target.value)}
                      className="text-xs border border-slate-300 rounded px-2 py-1 max-w-[16rem]"
                    >
                      {preview.candidates.map((c) => (
                        <option key={c.invoice_id} value={c.invoice_id}>
                          {c.member_name}
                        </option>
                      ))}
                    </select>
                  )}
                  <button
                    type="button"
                    onClick={() => void loadPreview()}
                    disabled={loading}
                    className="px-2.5 py-1 text-xs border border-slate-300 text-slate-700 font-medium rounded-lg hover:bg-slate-100 transition-colors disabled:opacity-60"
                  >
                    {loading ? "Lädt…" : "Aktualisieren"}
                  </button>
                </div>
              </div>

              {previewError && (
                <div className="text-sm text-red-700 bg-red-50 border border-red-200 rounded-lg p-3 mb-3">
                  {previewError}
                </div>
              )}
              {preview && (
                <div className="border border-slate-200 rounded-lg bg-slate-50 mb-4">
                  <div className="px-3 py-2 border-b border-slate-200 text-xs text-slate-600 space-y-0.5">
                    <div><span className="text-slate-400">An:</span> {preview.member_name} &lt;{preview.to}&gt;</div>
                    <div><span className="text-slate-400">Betreff:</span> {preview.subject}</div>
                    <div><span className="text-slate-400">Anhang:</span> {preview.attachment}</div>
                  </div>
                  <pre className="px-3 py-3 text-xs text-slate-800 whitespace-pre-wrap font-mono">
                    {renderBody(preview.body)}
                  </pre>
                </div>
              )}

              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={() => setOpen(false)}
                  className="px-3 py-1.5 text-sm font-medium text-slate-700 border border-slate-300 rounded hover:bg-slate-100 transition-colors"
                >
                  Abbrechen
                </button>
                <SubmitButton />
              </div>
            </form>
          </div>
        </div>
      )}
    </>
  );
}
