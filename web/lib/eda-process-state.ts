// Einheitliche Definition von "offen", "dringend" und "überfällig" für EDA-Prozesse.
//
// Vorher stand dieselbe Idee an drei Stellen — mit drei verschiedenen Ergebnissen:
// die EEG-Übersicht zählte `confirmed` als offen, die EDA-Seite als erledigt, und die
// Prozess-Tabelle spiegelte die Übersichtsvariante. Für EEG Bad Vöslau standen deshalb
// am 20.08.2026 gleichzeitig "5 offene EDA-Prozesse" (Übersicht) und "3 laufende
// Prozesse" (EDA-Seite) auf dem Schirm — ohne eine einzige gemeinsame Zeile.
//
// Maßgeblich ist `completed_at`, nicht die Status-Aufzählung: der Worker stempelt es bei
// jedem Abschluss mit (`processCPDocument`, `processECMPList`). `deadline_at` dagegen
// wird beim Anlegen einer Anmeldung auf initiated_at + 2 Monate gesetzt (EAG §16e Abs. 1)
// und danach nie geleert. Ohne die `completed_at`-Prüfung rutscht deshalb jede jemals
// bestätigte Anmeldung sieben Tage vor ihrer Frist in den Fristen-Alert und bleibt dort,
// weil die Schwelle nach unten offen ist — der Zähler kann dann nur noch wachsen.

import type { EDAProcess } from "@/lib/api";

/** Frist gilt als "läuft ab", wenn sie weniger als so viele Tage entfernt ist. */
export const URGENT_DAYS_THRESHOLD = 7;

/**
 * Endstatus. `error` zählt bewusst dazu: der Prozess ist gescheitert, nicht laufend.
 * Solche Fälle brauchen eine eigene Anzeige (Tab "Fehler"), nicht die Laufend-Zahl.
 */
const TERMINAL_STATUSES = new Set(["completed", "rejected", "error"]);

/** Läuft der Prozess noch? `completed_at` schlägt den Status. */
export function isOpenProcess(proc: EDAProcess): boolean {
  if (proc.completed_at) return false;
  return !TERMINAL_STATUSES.has(proc.status);
}

function daysUntilDeadline(proc: EDAProcess, now: Date): number | null {
  if (!proc.deadline_at) return null;
  return (new Date(proc.deadline_at).getTime() - now.getTime()) / (1000 * 60 * 60 * 24);
}

/** Offener Prozess, dessen Frist in weniger als 7 Tagen abläuft — oder schon abgelaufen ist. */
export function isUrgentProcess(proc: EDAProcess, now: Date = new Date()): boolean {
  if (!isOpenProcess(proc)) return false;
  const days = daysUntilDeadline(proc, now);
  return days !== null && days < URGENT_DAYS_THRESHOLD;
}

/** Offener Prozess, dessen Frist bereits verstrichen ist. */
export function isOverdueProcess(proc: EDAProcess, now: Date = new Date()): boolean {
  if (!isOpenProcess(proc)) return false;
  const days = daysUntilDeadline(proc, now);
  return days !== null && days < 0;
}
