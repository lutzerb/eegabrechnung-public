"use client";

import { useEffect, useState, Suspense } from "react";
import { useSearchParams } from "next/navigation";

type Info = { eeg_name: string; zaehlpunkt: string; participation_factor?: number; reason?: string };
type Status = "loading" | "ready" | "submitting" | "done" | "error";

function Form() {
  const token = useSearchParams().get("token");
  const [status, setStatus] = useState<Status>("loading");
  const [info, setInfo] = useState<Info | null>(null);
  const [message, setMessage] = useState("");
  const [factor, setFactor] = useState("");

  useEffect(() => {
    if (!token) {
      setStatus("error");
      setMessage("Kein Link angegeben.");
      return;
    }
    fetch(`/api/portal/reregistration?token=${encodeURIComponent(token)}`)
      .then(async res => {
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          setStatus("error");
          setMessage((data as { error?: string }).error || "Link ungültig.");
          return;
        }
        setInfo(data as Info);
        const f = (data as Info).participation_factor;
        setFactor(f != null ? String(f).replace(".", ",") : "100");
        setStatus("ready");
      })
      .catch(() => {
        setStatus("error");
        setMessage("Netzwerkfehler. Bitte versuchen Sie es erneut.");
      });
  }, [token]);

  const factorNum = Number(factor.replace(",", "."));
  const optOut = info?.reason === "opt_out";
  const factorValid = optOut || factor.trim() !== "" && Number.isFinite(factorNum) && factorNum >= 1 && factorNum <= 100;

  async function submit() {
    if (!factorValid) return;
    setStatus("submitting");
    try {
      const res = await fetch("/api/portal/reregistration", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token, participation_factor: optOut ? undefined : factorNum }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setStatus("error");
        setMessage((data as { error?: string }).error || "Die Anmeldung konnte nicht ausgelöst werden.");
        return;
      }
      setStatus("done");
    } catch {
      setStatus("error");
      setMessage("Netzwerkfehler. Bitte versuchen Sie es erneut.");
    }
  }

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center px-4">
      <div className="bg-white rounded-2xl shadow-sm border border-slate-200 p-8 max-w-md w-full text-center">
        {status === "loading" && <p className="text-slate-500 text-sm">Wird geladen…</p>}
        {(status === "ready" || status === "submitting") && info && (
          <>
            <h1 className="text-xl font-bold text-slate-900 mb-2">Erneut anmelden</h1>
            <p className="text-slate-500 text-sm mb-4">
              Zählpunkt <span className="font-mono">{info.zaehlpunkt}</span> bei {info.eeg_name}
            </p>
            {optOut ? (
              <p className="text-slate-500 text-sm mb-6">
                Bitte klicken Sie nur, wenn Ihr Netzbetreiber das Opt-out für diesen Zählpunkt bereits aufgehoben hat.
              </p>
            ) : (
              <>
            <label className="block text-left text-sm text-slate-700 mb-1" htmlFor="factor">
              Teilnahmefaktor für die neue Anmeldung (1–100 %)
            </label>
            <input
              id="factor"
              inputMode="decimal"
              value={factor}
              onChange={e => setFactor(e.target.value)}
              className="w-full border border-slate-300 rounded-lg px-3 py-2 text-sm mb-1"
            />
            <p className="text-left text-xs text-slate-500 mb-4">
              Sie können hier einen anderen Wert wählen als ursprünglich angefragt
              {info.participation_factor != null && <> ({String(info.participation_factor).replace(".", ",")} %)</>}.
              Er muss in die Summe aller Ihrer Teilnahmefaktoren (höchstens 100 %) passen.
            </p>
            <p className="text-slate-500 text-sm mb-6">
              Bitte klicken Sie nur, wenn Sie den Teilnahmefaktor bei Ihren bisherigen Energiegemeinschaften bereits
              angepasst haben.
            </p>
              </>
            )}
            <button
              onClick={submit}
              disabled={status === "submitting" || !factorValid}
              className="bg-blue-800 text-white font-semibold rounded-lg px-5 py-2.5 text-sm disabled:opacity-50"
            >
              {status === "submitting" ? "Wird gesendet…" : "Ich habe meine Anpassungen durchgeführt – erneut anmelden"}
            </button>
          </>
        )}
        {status === "done" && (
          <>
            <h1 className="text-xl font-bold text-slate-900 mb-2">Anmeldung erneut gesendet</h1>
            <p className="text-slate-500 text-sm">
              Wir haben Ihre Anmeldung erneut an den Netzbetreiber übermittelt. Sie hören von uns, sobald es eine Rückmeldung gibt.
              Sie können dieses Fenster schließen.
            </p>
          </>
        )}
        {status === "error" && (
          <>
            <h1 className="text-xl font-bold text-slate-900 mb-2">Nicht möglich</h1>
            <p className="text-slate-500 text-sm">{message}</p>
          </>
        )}
      </div>
    </div>
  );
}

export default function Page() {
  return (
    <Suspense>
      <Form />
    </Suspense>
  );
}
