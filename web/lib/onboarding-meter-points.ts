// Energierichtung der Zählpunkt-Zeilen im Beitrittsformular passend zum Mitgliedstyp
// halten.
//
// Das Richtungs-Select bietet bei „Erzeuger“ nur „Einspeisung“ und bei „Verbraucher“ nur
// „Bezug“ an. Steht eine Zeile noch auf der anderen Richtung (Startzustand „Bezug“, dann
// Wechsel auf „Erzeuger“), zeigt der Browser die einzige Option an, der State bleibt aber
// stehen — und lässt sich über das Select nicht ändern, weil die einzige Option kein
// onChange auslöst. Die Prüfung in Schritt 3 zählt dann keinen Einspeisezählpunkt.
//
// Regel: Erzeuger → alle Zeilen „Einspeisung“; Verbraucher → alle Zeilen „Bezug“, die
// Erzeugungsart wird geleert; Prosumer → unverändert. Ohne Änderung kommt dasselbe Array
// zurück, damit React nicht unnötig neu rendert und das Autosave nicht unnötig schreibt.

export interface MeterPointDirectionFields {
  direction: string;
  generationType: string;
}

export function alignMeterPointDirections<T extends MeterPointDirectionFields>(
  memberType: string,
  meterPoints: T[],
): T[] {
  const target =
    memberType === "PRODUCER" ? "GENERATION" : memberType === "CONSUMER" ? "CONSUMPTION" : null;
  if (!target) return meterPoints;
  let changed = false;
  const aligned = meterPoints.map((mp) => {
    const generationType = target === "GENERATION" ? mp.generationType : "";
    if (mp.direction === target && mp.generationType === generationType) return mp;
    changed = true;
    return { ...mp, direction: target, generationType };
  });
  return changed ? aligned : meterPoints;
}

// Zählt die ausgefüllten Zeilen, deren Richtung die Angleichung geändert hat. Daran hängt
// der Hinweis im Formular: Wer etwa als Prosumer einen Einspeisezählpunkt eingetragen hat
// und auf „Verbraucher“ wechselt, hat danach zwei Bezugszeilen und soll die falsche entfernen.
export function countChangedFilledRows<T extends MeterPointDirectionFields & { zaehlpunkt: string }>(
  before: T[],
  after: T[],
): number {
  return after.filter((mp, i) => mp.zaehlpunkt.trim() !== "" && before[i] !== undefined && before[i].direction !== mp.direction).length;
}
