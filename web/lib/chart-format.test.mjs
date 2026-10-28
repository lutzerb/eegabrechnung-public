// Tests für lib/chart-format.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/chart-format.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { fmtAxisEnergy, fmtAxisKwh, fmtAxisNumber } from "./chart-format.ts";

// Tausendertrennzeichen hängt an der ICU-Version (de-AT: geschütztes Leerzeichen bzw. Punkt).
const g = (s) => s.replace(/[\u00a0\u202f .](?=\d{3}(?!\d))/g, "").replace(/\u00a0/g, " ");

test("de-AT-Komma statt Punkt, kein Float-Rauschen", () => {
  assert.equal(fmtAxisNumber(0.30000000000000004, 2), "0,3");
  assert.equal(fmtAxisNumber(0.1 + 0.2, 0), "0,3");
  assert.equal(fmtAxisNumber(2.5, 1), "2,5");
  assert.equal(fmtAxisNumber(0, 2), "0");
  assert.equal(fmtAxisNumber(-0.0001, 2), "0");
  assert.equal(g(fmtAxisNumber(1500, 0)), "1500");
  assert.equal(fmtAxisNumber(NaN, 1), "");
});

test("keine doppelten Beschriftungen bei kleinen Werten", () => {
  const t1 = [0, 0.25, 0.5, 0.75, 1].map((v) => fmtAxisNumber(v, 1));
  assert.deepEqual(t1, ["0", "0,25", "0,5", "0,75", "1"]);
  const t0 = [0, 0.5, 1, 1.5, 2].map((v) => fmtAxisNumber(v, 0));
  assert.deepEqual(t0, ["0", "0,5", "1", "1,5", "2"]);
});

test("kWh-Achse im Portal", () => {
  assert.equal(g(fmtAxisKwh(0.30000000000000004, 2)), "0,3 kWh");
  assert.equal(g(fmtAxisKwh(0.05, 2)), "0,05 kWh");
  assert.equal(g(fmtAxisKwh(0, 2)), "0 kWh");
  assert.equal(g(fmtAxisKwh(1000, 1)), "1000 kWh");
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((v) => g(fmtAxisKwh(v, 1)));
  assert.deepEqual(ticks, ["0 kWh", "0,25 kWh", "0,5 kWh", "0,75 kWh", "1 kWh"]);
});

test("Umschalten auf MWh ab 1000 kWh wie bisher", () => {
  assert.equal(g(fmtAxisEnergy(1500, { kwhDecimals: 0, mwhDecimals: 0 })), "1,5 MWh");
  assert.equal(g(fmtAxisEnergy(2000, { kwhDecimals: 0, mwhDecimals: 0 })), "2 MWh");
  assert.equal(g(fmtAxisEnergy(1250, { kwhDecimals: 2, mwhDecimals: 2 })), "1,25 MWh");
  assert.equal(g(fmtAxisEnergy(800, { kwhDecimals: 0, mwhDecimals: 1, kwhUnit: true })), "800 kWh");
  assert.equal(g(fmtAxisEnergy(0.4, { kwhDecimals: 0, mwhDecimals: 0 })), "0,4");
  assert.equal(g(fmtAxisEnergy(0.75, { kwhDecimals: 2, mwhDecimals: 2 })), "0,75");
  assert.equal(g(fmtAxisEnergy(500, { kwhDecimals: 0, mwhDecimals: 0, mwhFrom: 0 })), "0,5 MWh");
});

test("Einheit mit geschütztem Leerzeichen (kein Umbruch an der Achse)", () => {
  assert.equal(fmtAxisKwh(2.5, 1), "2,5\u00a0kWh");
  assert.equal(fmtAxisEnergy(1400, { kwhDecimals: 0, mwhDecimals: 0 }), "1,4\u00a0MWh");
});
