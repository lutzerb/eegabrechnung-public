// Tests für lib/onboarding-meter-points.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/onboarding-meter-points.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { alignMeterPointDirections, countChangedFilledRows } from "./onboarding-meter-points.ts";

const row = (direction, generationType = "", zaehlpunkt = "") => ({
  zaehlpunkt,
  direction,
  generationType,
  participationFactor: 100,
});

test("Verbraucher → Erzeuger: Startzeile wird Einspeisung", () => {
  const out = alignMeterPointDirections("PRODUCER", [row("CONSUMPTION")]);
  assert.deepEqual(out.map((m) => m.direction), ["GENERATION"]);
  assert.equal(out[0].participationFactor, 100);
});

test("Erzeuger → Verbraucher: Einspeisung wird Bezug, Erzeugungsart geleert", () => {
  const out = alignMeterPointDirections("CONSUMER", [row("GENERATION", "PV")]);
  assert.deepEqual(out, [row("CONSUMPTION")]);
});

test("Prosumer mit Einspeisezeile → Verbraucher: alle Zeilen Bezug", () => {
  const out = alignMeterPointDirections("CONSUMER", [row("CONSUMPTION"), row("GENERATION", "PV")]);
  assert.deepEqual(out.map((m) => [m.direction, m.generationType]), [["CONSUMPTION", ""], ["CONSUMPTION", ""]]);
});

test("wiederhergestellter Entwurf {Erzeuger, Bezug} heilt", () => {
  const draft = { memberType: "PRODUCER", meterPoints: [row("CONSUMPTION", "", "AT0000000000000000000000000000001")] };
  const out = alignMeterPointDirections(draft.memberType, draft.meterPoints);
  assert.equal(out[0].direction, "GENERATION");
  assert.equal(out[0].zaehlpunkt, draft.meterPoints[0].zaehlpunkt);
});

test("Prosumer bleibt unverändert, auch gemischt", () => {
  const mps = [row("CONSUMPTION"), row("GENERATION", "PV")];
  assert.equal(alignMeterPointDirections("PROSUMER", mps), mps);
});

test("ohne Änderung kommt dasselbe Array zurück", () => {
  const prod = [row("GENERATION", "PV")];
  assert.equal(alignMeterPointDirections("PRODUCER", prod), prod);
  const cons = [row("CONSUMPTION")];
  assert.equal(alignMeterPointDirections("CONSUMER", cons), cons);
});

test("Erzeuger behält eine gewählte Erzeugungsart", () => {
  const out = alignMeterPointDirections("PRODUCER", [row("GENERATION", "PV"), row("CONSUMPTION")]);
  assert.deepEqual(out.map((m) => [m.direction, m.generationType]), [["GENERATION", "PV"], ["GENERATION", ""]]);
});

test("Hinweis: Prosumer mit ausgefüllter Einspeisezeile → Verbraucher zählt 1", () => {
  const before = [row("CONSUMPTION", "", "AT0000000000000000000000000000001"), row("GENERATION", "PV", "AT0000000000000000000000000000002")];
  assert.equal(countChangedFilledRows(before, alignMeterPointDirections("CONSUMER", before)), 1);
});

test("kein Hinweis für leere Zeilen und ohne Richtungswechsel", () => {
  const empty = [row("CONSUMPTION")];
  assert.equal(countChangedFilledRows(empty, alignMeterPointDirections("PRODUCER", empty)), 0);
  const prosumer = [row("CONSUMPTION", "", "AT0000000000000000000000000000001"), row("GENERATION", "PV", "AT0000000000000000000000000000002")];
  assert.equal(countChangedFilledRows(prosumer, alignMeterPointDirections("PROSUMER", prosumer)), 0);
});
