// Tests für lib/portal-extensions.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/portal-extensions.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  describeRelease,
  extensionOrigin,
  frameAllowed,
  isTokenRequest,
  parseMemberNumbers,
  resolveExtensionTab,
} from "./portal-extensions.ts";

test("extensionOrigin: nur https, mit Port, ohne Pfad", () => {
  assert.equal(extensionOrigin("https://chat.example.at/app?x=1"), "https://chat.example.at");
  assert.equal(extensionOrigin("https://chat.example.at:8443/"), "https://chat.example.at:8443");
  assert.equal(extensionOrigin("http://chat.example.at/"), "");
  assert.equal(extensionOrigin("kein url"), "");
});

test("isTokenRequest erkennt nur die Token-Anfrage", () => {
  assert.equal(isTokenRequest({ type: "eeg-portal:token-request" }), true);
  assert.equal(isTokenRequest({ type: "eeg-portal:token" }), false);
  assert.equal(isTokenRequest("eeg-portal:token-request"), false);
  assert.equal(isTokenRequest(null), false);
});

test("parseMemberNumbers trennt, kürzt und entfernt Doppelte", () => {
  assert.deepEqual(parseMemberNumbers(" 0001, 0002;0003\n0001  0004 "), ["0001", "0002", "0003", "0004"]);
  assert.deepEqual(parseMemberNumbers("  "), []);
});

test("describeRelease", () => {
  assert.equal(describeRelease(null), "alle Mitglieder");
  assert.equal(describeRelease(["0001"]), "1 Mitglied: 0001");
  assert.equal(describeRelease(["1", "2", "3", "4", "5", "6"]), "6 Mitglieder: 1, 2, 3, 4, 5, …");
});

test("frameAllowed: nicht die Herkunft des Portals", () => {
  assert.equal(frameAllowed("https://chat.example.at/", "https://portal.example.at"), true);
  assert.equal(frameAllowed("https://portal.example.at/x", "https://portal.example.at"), false);
  assert.equal(frameAllowed("http://chat.example.at/", "https://portal.example.at"), false);
});

test("resolveExtensionTab fällt bei verschwundener Erweiterung zurück", () => {
  assert.equal(resolveExtensionTab("ext:a", ["a", "b"], "energy"), "ext:a");
  assert.equal(resolveExtensionTab("ext:c", ["a", "b"], "energy"), "energy");
  assert.equal(resolveExtensionTab("invoices", [], "energy"), "invoices");
});
