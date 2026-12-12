import assert from "node:assert/strict";
import test from "node:test";

const { accessAttributionKind, isAccessSessionAttributed } = await import("./access-attribution.ts");

test("confirmed identity attribution is matched", () => {
  assert.equal(accessAttributionKind("confirmed", "identity_match"), "matched");
  assert.equal(isAccessSessionAttributed("confirmed"), true);
});

test("confirmed operator attribution stays manual", () => {
  assert.equal(accessAttributionKind("confirmed", "operator_attested"), "manual");
});

test("unknown and unattributed states fail closed", () => {
  assert.equal(accessAttributionKind("unattributed", "identity_match"), "unattributed");
  assert.equal(accessAttributionKind(undefined, undefined), "unattributed");
  assert.equal(isAccessSessionAttributed("unattributed"), false);
  assert.equal(isAccessSessionAttributed(undefined), false);
});
