// Tests für lib/portal-app.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/portal-app.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { deviceKind, formatPairingCode, formatRemaining, parseAppConnect, remainingSeconds } from "./portal-app.ts";

test("formatPairingCode", () => {
  assert.equal(formatPairingCode("ABCD1234"), "ABCD-1234");
  assert.equal(formatPairingCode("ABC"), "ABC");
});

test("formatRemaining", () => {
  assert.equal(formatRemaining(180), "3:00");
  assert.equal(formatRemaining(65), "1:05");
  assert.equal(formatRemaining(-3), "0:00");
});

test("deviceKind", () => {
  assert.equal(deviceKind("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)"), "ios");
  assert.equal(deviceKind("Mozilla/5.0 (Linux; Android 15; Pixel 9)"), "android");
  assert.equal(deviceKind("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0)"), "desktop");
});

test("parseAppConnect", () => {
  const ok = parseAppConnect({ qr: "data:image/png;base64,AAAA", app_link: "https://p.example/app/pair?t=x", pairing_code: "ABCD1234", expires_in: 120, ios_url: "", android_url: 5 });
  assert.equal(ok.expires_in, 120);
  assert.equal(ok.android_url, "");
  assert.equal(parseAppConnect({ qr: "https://evil.example/x.png", app_link: "", pairing_code: "" }), null);
  assert.equal(parseAppConnect(null), null);
  assert.equal(parseAppConnect({ qr: "data:image/png;base64,A", app_link: "x", pairing_code: "y", expires_in: "abc" }).expires_in, 180);
});

test("remainingSeconds rechnet vom Ablaufzeitpunkt", () => {
  assert.equal(remainingSeconds(10_000, 0), 10);
  assert.equal(remainingSeconds(10_000, 9_001), 1);
  assert.equal(remainingSeconds(10_000, 10_000), 0);
  assert.equal(remainingSeconds(10_000, 99_000), 0);
});

test("formatDateTime", async () => {
  const { formatDateTime } = await import("./portal-app.ts");
  assert.match(formatDateTime("2026-11-03T10:15:00Z"), /03\.11\.2026.*11:15/);
  assert.equal(formatDateTime(""), "–");
  assert.equal(formatDateTime("kein Datum"), "–");
});
