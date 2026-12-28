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

for (const [flag, env, message] of [
  ["--distribution", { PAICO_MAC_ARCH: "universal", SKIFF_MAC_SIGN_IDENTITY: "-" }, /PAICO_MAC_ARCH/],
  ["--distribution", { SKIFF_MAC_SIGN_IDENTITY: "-" }, /正式打包需要 Developer ID Application/],
  ["--notarize", { PAICO_NOTARY_PROFILE: "" }, /PAICO_NOTARY_PROFILE/],
]) {
  test(`${flag} rejects ${message.source} before building`, { skip: process.platform !== "darwin" }, () => {
    const { spawnSync } = require("node:child_process");
    const result = spawnSync(process.execPath, [require.resolve("../scripts/package-mac.cjs"), flag], {
      env: { ...process.env, ...env }, encoding: "utf8",
    });
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, message);
  });
}

test("signed distribution has matching architecture and hardened nested code", {
  skip: !process.env.PAICO_TEST_MAC_APP,
}, () => {
  const { execFileSync } = require("node:child_process");
  const { join } = require("node:path");
  const arch = process.env.PAICO_MAC_ARCH || process.arch;
  const contents = join(process.env.PAICO_TEST_MAC_APP, "Contents");
  const resources = join(contents, "Resources");
  execFileSync("codesign", ["--verify", "--strict", "--deep", process.env.PAICO_TEST_MAC_APP]);
  for (const file of ["MacOS/Skiff", "Frameworks/Squirrel.framework/Resources/ShipIt",
    "Resources/node", "Resources/node-runner"]) {
    execFileSync("lipo", [join(contents, file), "-verify_arch", arch === "x64" ? "x86_64" : arch]);
    const result = require("node:child_process").spawnSync("codesign", ["-dvvv", join(contents, file)], { encoding: "utf8" });
    assert.equal(result.status, 0, file);
    for (const pattern of [/Authority=Developer ID Application:/, /Timestamp=/, /flags=.*runtime/])
      assert.ok(pattern.test(result.stderr), `${file}: missing ${pattern}`);
  }
  if (arch !== process.arch) return;
  execFileSync(join(resources, "node"), [join(resources, "runtime/bot-runtime/host.mjs"), "--check"]);
  execFileSync(join(contents, "MacOS/Skiff"), ["-e", "process.exit(process.versions.electron ? 0 : 1)"], {
    env: { ...process.env, ELECTRON_RUN_AS_NODE: "1" }, timeout: 15000,
  });
});

test("distribution ZIP excludes AppleDouble files inside signed frameworks", {
  skip: !process.env.PAICO_TEST_MAC_ZIP,
}, () => {
  const entries = require("node:child_process").execFileSync("/usr/bin/unzip",
    ["-Z1", process.env.PAICO_TEST_MAC_ZIP], { encoding: "utf8" });
  assert.match(entries, /\.app\/Contents\/Frameworks\//);
  assert.doesNotMatch(entries, /\.framework\/(?:[^\n]*\/)?\._/);
});
