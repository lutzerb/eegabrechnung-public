// Tests für lib/decimal-input.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/decimal-input.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { parseDecimalInput } from "./decimal-input.ts";

test("leer oder kein Text ist null", () => {
  assert.equal(parseDecimalInput("", "X"), null);
  assert.equal(parseDecimalInput("   ", "X"), null);
  assert.equal(parseDecimalInput(null, "X"), null);
  assert.equal(parseDecimalInput(undefined, "X"), null);
});

test("Komma oder Punkt als Dezimaltrennzeichen", () => {
  assert.equal(parseDecimalInput("9,8", "X"), 9.8);
  assert.equal(parseDecimalInput("9.8", "X"), 9.8);
  assert.equal(parseDecimalInput(" 48.21 ", "X"), 48.21);
  assert.equal(parseDecimalInput("-16,37", "X"), -16.37);
  assert.equal(parseDecimalInput("0", "X"), 0);
  assert.equal(parseDecimalInput(",5", "X"), 0.5);
});

test("Tausendertrennzeichen", () => {
  assert.equal(parseDecimalInput("1.234,5", "X"), 1234.5);
  assert.equal(parseDecimalInput("1,234.5", "X"), 1234.5);
  assert.equal(parseDecimalInput("1 234,5", "X"), 1234.5);
  assert.equal(parseDecimalInput("1 234", "X"), 1234);
});

test("ungültige Eingaben werfen mit Feldnamen", () => {
  assert.throws(() => parseDecimalInput("abc", "PV-Leistung"), /^Error: PV-Leistung: „abc“ ist keine gültige Zahl\.$/);
  assert.throws(() => parseDecimalInput("1.234.567", "X"), /keine gültige Zahl/);
  assert.throws(() => parseDecimalInput("1,2,3", "X"), /keine gültige Zahl/);
  assert.throws(() => parseDecimalInput("9,8 kWp", "X"), /keine gültige Zahl/);
  assert.throws(() => parseDecimalInput("1e3", "X"), /keine gültige Zahl/);
});
