const { test } = require("node:test");
const assert = require("node:assert/strict");
const { selectSigningIdentity } = require("../scripts/mac-signing.cjs");
const a = "A".repeat(40), b = "B".repeat(40), c = "C".repeat(40);
const row = (n, hash, name) => `  ${n}) ${hash} "${name}"`;

test("automatic signing prioritizes Developer ID, then stable Apple Development fingerprints", () => {
  const devs = [
    row(1, b, "Apple Development: Test (TWO)"),
    row(2, a, "Apple Development: Test (ONE)"),
  ];
  assert.equal(selectSigningIdentity(devs.join("\n")).hash, a);
  assert.equal(selectSigningIdentity(devs.reverse().join("\n")).hash, a);
  assert.equal(selectSigningIdentity([...devs, row(3, c, "Developer ID Application: Test (TEAM)")].join("\n")).hash, c);
  assert.equal(selectSigningIdentity(row(1, c, "Mac Developer: Test")).hash, c);
  assert.equal(selectSigningIdentity("     0 valid identities found").hash, "-");
});

test("explicit signing identity is validated and disambiguated by SHA-1", () => {
  const output = [
    row(1, b, "Apple Development: Test"),
    row(2, a, "Apple Development: Test"),
    row(3, c, "Developer ID Application: Test (TEAM)"),
  ].join("\n");
  assert.equal(selectSigningIdentity(output, b.toLowerCase()).hash, b);
  assert.equal(selectSigningIdentity(output, "Developer ID Application: Test (TEAM)").hash, c);
  assert.throws(() => selectSigningIdentity(output, "Apple Development: Test"), /SHA-1/);
  assert.throws(() => selectSigningIdentity(output, "F".repeat(40)), /SHA-1/);
  assert.equal(selectSigningIdentity(output, "-").hash, "-");
});
