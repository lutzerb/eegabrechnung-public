// Einstellungen › Now-Cast: Mindestgröße, Freigabe der Gemeinschaftsdaten und
// AV-Vertrag. Server-Komponente; Annehmen und Widerrufen über Server Actions.

import type { NowcastAnnahme, NowcastFreigabeStatus, NowcastRichtung, NowcastTextStatus } from "@/lib/api";
import { nowcastFreigabeWiderrufen, nowcastTextAnnehmen } from "./nowcast-actions";

const inputClass =
  "w-full px-3 py-2 border border-slate-300 rounded-lg text-slate-900 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent";
const labelClass = "block text-sm font-medium text-slate-700 mb-1.5";

function prozent(v: number): string {
  return `${(v * 100).toLocaleString("de-AT", { maximumFractionDigits: 1 })} %`;
}

function datum(isoTag: string): string {
  return isoTag.split("-").reverse().join(".");
}

function zeitpunkt(iso: string): string {
  return new Date(iso).toLocaleString("de-AT", { timeZone: "Europe/Vienna", dateStyle: "medium", timeStyle: "short" });
}

const ART_TITEL: Record<NowcastAnnahme["art"], string> = {
  freigabe: "Freigabe",
  avv: "AV-Vertrag",
};

function RichtungZeile({ label, r }: { label: string; r: NowcastRichtung }) {
  return (
    <tr className="border-t border-slate-100">
      <td className="py-2 pr-4 text-slate-700">{label}</td>
      <td className="py-2 pr-4 text-slate-900">{r.mitglieder}</td>
      <td className="py-2 pr-4 text-slate-900">{r.mitglieder > 0 ? prozent(r.max_anteil) : "–"}</td>
      <td className={`py-2 font-medium ${r.erfuellt ? "text-green-700" : "text-amber-700"}`}>{r.erfuellt ? "erfüllt" : "nicht erfüllt"}</td>
    </tr>
  );
}

function TextKarte({
  eegId,
  titel,
  knopf,
  st,
  verantwortung,
  gesperrt,
  istAdmin,
}: {
  eegId: string;
  titel: string;
  knopf: string;
  st: NowcastTextStatus;
  verantwortung: boolean;
  gesperrt: boolean;
  istAdmin: boolean;
}) {
  const l = st.laufend;
  return (
    <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
      <h2 className="text-base font-semibold text-slate-900">{titel}</h2>

      {l && st.aktuell && (
        <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
          Angenommen am {zeitpunkt(l.angenommen_am)} von {l.angenommen_name} ({l.angenommen_funktion}), Fassung {l.fassung}.
        </div>
      )}
      {l && !st.aktuell && (
        <div className="p-3 bg-amber-50 border border-amber-200 rounded-lg text-sm text-amber-800">
          Angenommen ist Fassung {l.fassung}. Fassung {st.text.fassung} liegt zur Annahme vor; bis dahin ruht die Übermittlung.
        </div>
      )}

      <details open={!st.aktuell} className="group">
        <summary className="cursor-pointer text-sm font-medium text-blue-700">Text lesen (Fassung {st.text.fassung})</summary>
        <div className="mt-3 max-h-96 overflow-y-auto whitespace-pre-line text-sm text-slate-700 bg-slate-50 border border-slate-200 rounded-lg p-4">
          {st.text.inhalt}
        </div>
        <p className="text-xs text-slate-400 mt-1 break-all">Prüfsumme (SHA-256): {st.text.pruefsumme}</p>
      </details>

      {!st.aktuell && gesperrt && <p className="text-sm text-slate-500">Bitte zuerst die Freigabe erteilen.</p>}
      {!st.aktuell && !gesperrt && !istAdmin && (
        <p className="text-sm text-slate-500">Annehmen können nur Administratoren.</p>
      )}
      {!st.aktuell && !gesperrt && istAdmin && (
        <form action={nowcastTextAnnehmen} className="space-y-4 border-t border-slate-100 pt-4">
          <input type="hidden" name="eeg_id" value={eegId} />
          <input type="hidden" name="art" value={st.text.art} />
          <input type="hidden" name="fassung" value={st.text.fassung} />
          <input type="hidden" name="pruefsumme" value={st.text.pruefsumme} />
          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className={labelClass} htmlFor={`${st.text.art}_name`}>Name</label>
              <input type="text" id={`${st.text.art}_name`} name="name" required maxLength={200} className={inputClass} />
            </div>
            <div>
              <label className={labelClass} htmlFor={`${st.text.art}_funktion`}>Funktion in der EEG</label>
              <input
                type="text"
                id={`${st.text.art}_funktion`}
                name="funktion"
                required
                maxLength={200}
                placeholder="z. B. Obfrau, Geschäftsführer"
                className={inputClass}
              />
            </div>
          </div>
          {verantwortung && (
            <label className="flex items-start gap-2 text-sm text-slate-700">
              <input type="checkbox" name="verantwortung" required className="mt-0.5 h-4 w-4 rounded border-slate-300" />
              <span>
                Die Energiegemeinschaft ist dafür verantwortlich, dass sie diese Daten weitergeben darf (insbesondere
                Rechtsgrundlage und Information der Mitglieder).
              </span>
            </label>
          )}
          <label className="flex items-start gap-2 text-sm text-slate-700">
            <input type="checkbox" name="vertretung" required className="mt-0.5 h-4 w-4 rounded border-slate-300" />
            <span>Ich habe den Text gelesen und bin berechtigt, die Energiegemeinschaft zu vertreten.</span>
          </label>
          <button
            type="submit"
            className="px-6 py-2.5 bg-blue-700 text-white font-medium rounded-lg hover:bg-blue-800 transition-colors focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-2"
          >
            {knopf}
          </button>
        </form>
      )}
    </div>
  );
}

export default function NowcastFreigabe({
  eegId,
  status,
  istAdmin,
}: {
  eegId: string;
  status: NowcastFreigabeStatus | null;
  istAdmin: boolean;
}) {
  if (!status) {
    return (
      <div className="max-w-2xl mt-6 p-4 bg-red-50 border border-red-200 rounded-lg text-sm text-red-700">
        Die Freigabe-Daten konnten nicht geladen werden.
      </div>
    );
  }
  const m = status.mindestgroesse;
  const laufend = status.freigabe.laufend || status.avv.laufend;
  const fehlt: string[] = [];
  if (!status.freigabe.aktuell) fehlt.push("die Freigabe in der aktuellen Fassung");
  if (status.avv_erforderlich && !status.avv.aktuell) fehlt.push("der AV-Vertrag in der aktuellen Fassung");
  if (!status.standort_gesetzt) fehlt.push("der Wetterstandort");

  return (
    <div className="max-w-2xl mt-6 space-y-6">
      <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
        <div>
          <h2 className="text-base font-semibold text-slate-900 mb-1">Weitergabe an den Now-Cast-Dienst</h2>
          <p className="text-sm text-slate-500">
            Der Now-Cast-Dienst von OwnYourData.eu berechnet aus den Summenwerten der Gemeinschaft Kurzfristprognosen
            für die Mitglieder-Apps. Dafür braucht es die Freigabe der Energiegemeinschaft. Die Energiegemeinschaft ist
            dafür verantwortlich, dass sie die Daten weitergeben darf. In dieser Version wird noch nichts übermittelt.
          </p>
        </div>
        {status.uebermittlung_erlaubt ? (
          <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
            Alle Voraussetzungen für die Weitergabe sind erfüllt.
          </div>
        ) : (
          <div className="p-3 bg-slate-50 border border-slate-200 rounded-lg text-sm text-slate-700">
            Für die Weitergabe fehlt noch: {fehlt.join(", ")}.
          </div>
        )}
      </div>

      <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
        <div>
          <h2 className="text-base font-semibold text-slate-900 mb-1">Mindestgröße</h2>
          <p className="text-sm text-slate-500">
            Die Summenwerte gelten als ausreichend zusammengefasst, wenn in jeder Richtung mindestens{" "}
            {m.mindest_mitglieder} Mitglieder beteiligt sind und keines mehr als {prozent(m.max_anteil_grenze)} der Summe
            beiträgt. Grundlage sind die Energiedaten vom {datum(m.von)} bis {datum(m.bis)}.
          </p>
        </div>
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-xs text-slate-500">
              <th className="pb-2 pr-4 font-medium">Richtung</th>
              <th className="pb-2 pr-4 font-medium">Mitglieder</th>
              <th className="pb-2 pr-4 font-medium">Größter Anteil</th>
              <th className="pb-2 font-medium">Ergebnis</th>
            </tr>
          </thead>
          <tbody>
            <RichtungZeile label="Bezug" r={m.bezug} />
            <RichtungZeile label="Einspeisung" r={m.einspeisung} />
          </tbody>
        </table>
        {m.erfuellt ? (
          <div className="p-3 bg-green-50 border border-green-200 rounded-lg text-sm text-green-800">
            Mindestgröße erfüllt: Neben der Freigabe ist kein AV-Vertrag nötig.
          </div>
        ) : (
          <div className="p-3 bg-amber-50 border border-amber-200 rounded-lg text-sm text-amber-800">
            Mindestgröße nicht erfüllt: Die Summen lassen sich einzelnen Mitgliedern zuordnen. Neben der Freigabe ist
            daher der AV-Vertrag mit OwnYourData.eu nötig.
          </div>
        )}
      </div>

      <TextKarte
        eegId={eegId}
        titel="Freigabe der Gemeinschaftsdaten"
        knopf="Freigabe erteilen"
        st={status.freigabe}
        verantwortung
        gesperrt={false}
        istAdmin={istAdmin}
      />

      {(status.avv_erforderlich || status.avv.laufend) && (
        <TextKarte
          eegId={eegId}
          titel="AV-Vertrag mit OwnYourData.eu"
          knopf="AV-Vertrag annehmen"
          st={status.avv}
          verantwortung={false}
          gesperrt={!status.freigabe.laufend}
          istAdmin={istAdmin}
        />
      )}

      {laufend && istAdmin && (
        <form action={nowcastFreigabeWiderrufen} className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
          <input type="hidden" name="eeg_id" value={eegId} />
          <div>
            <h2 className="text-base font-semibold text-slate-900 mb-1">Widerruf</h2>
            <p className="text-sm text-slate-500">
              Beendet die Freigabe und einen angenommenen AV-Vertrag. Die Übermittlung endet sofort; OwnYourData.eu löscht
              die übermittelten Daten binnen 30 Tagen.
            </p>
          </div>
          <label className="flex items-start gap-2 text-sm text-slate-700">
            <input type="checkbox" name="bestaetigt" required className="mt-0.5 h-4 w-4 rounded border-slate-300" />
            <span>Ich widerrufe die Freigabe für diese Energiegemeinschaft.</span>
          </label>
          <button
            type="submit"
            className="px-6 py-2.5 bg-red-700 text-white font-medium rounded-lg hover:bg-red-800 transition-colors focus:outline-none focus:ring-2 focus:ring-red-500 focus:ring-offset-2"
          >
            Freigabe widerrufen
          </button>
        </form>
      )}

      {status.historie.length > 0 && (
        <div className="bg-white rounded-xl border border-slate-200 p-6 space-y-3">
          <h2 className="text-base font-semibold text-slate-900">Verlauf</h2>
          <ul className="space-y-2 text-sm text-slate-700">
            {status.historie.map((a) => (
              <li key={a.id} className="border-t border-slate-100 pt-2">
                <span className="font-medium">{ART_TITEL[a.art]}</span>, Fassung {a.fassung}: angenommen am{" "}
                {zeitpunkt(a.angenommen_am)} von {a.angenommen_name} ({a.angenommen_funktion})
                {a.ende_am && (
                  <span className="text-slate-500">
                    {" "}
                    · {a.ende_grund === "widerruf" ? "widerrufen" : "ersetzt durch eine neue Annahme"} am {zeitpunkt(a.ende_am)}
                    {a.ende_name ? ` von ${a.ende_name}` : ""}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
