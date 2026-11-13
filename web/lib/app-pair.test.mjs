// Tests für lib/app-pair.ts. Ausführen mit:
//   node --experimental-strip-types --test lib/app-pair.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { androidIntentUrl, validPairToken } from "./app-pair.ts";

const tok = "a".repeat(43);

test("validPairToken", () => {
  assert.equal(validPairToken(tok), tok);
  assert.equal(validPairToken("eyJhbGci.eyJ0b2si.c2lnbmF0dXJlLXNpZ25hdHVyZQ"), "eyJhbGci.eyJ0b2si.c2lnbmF0dXJlLXNpZ25hdHVyZQ");
  assert.equal(validPairToken("kurz"), null);
  assert.equal(validPairToken(tok + "<script>"), null);
  assert.equal(validPairToken(["x"]), null);
});

test("androidIntentUrl", () => {
  assert.equal(
    androidIntentUrl("portal.example.at", tok, "at.example.app", "https://play.example/app?id=1"),
    `intent://portal.example.at/app/pair?t=${tok}#Intent;scheme=https;package=at.example.app;S.browser_fallback_url=https%3A%2F%2Fplay.example%2Fapp%3Fid%3D1;end`,
  );
  assert.equal(androidIntentUrl("portal.example.at", tok, "at.example.app", ""), `intent://portal.example.at/app/pair?t=${tok}#Intent;scheme=https;package=at.example.app;end`);
  assert.equal(androidIntentUrl("evil.example/x", tok, "at.example.app", ""), null);
  assert.equal(androidIntentUrl("portal.example.at", tok, "kein-paket", ""), null);
  assert.equal(androidIntentUrl("portal.example.at", "zu-kurz", "at.example.app", ""), null);
});
