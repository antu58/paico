const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { credentialStorage, desktopProfile, localizedAppName, nativeMenuLabel, trayLabels, windowBackgroundColor } = require("../dist/branding");

test("branding selects the existing settings directory without moving files", () => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  try {
    const old = join(root, "@skiff/desktop");
    const skiff = join(root, "Skiff");
    assert.deepEqual(desktopProfile(root), { path: old, storageName: "@skiff/desktop" });
    mkdirSync(skiff);
    writeFileSync(join(skiff, "auth-session.enc"), "fixture");
    assert.deepEqual(desktopProfile(root), { path: skiff, storageName: "Skiff" });
    mkdirSync(old, { recursive: true });
    assert.deepEqual(desktopProfile(root), { path: skiff, storageName: "Skiff" });
    writeFileSync(join(old, "server-settings.json"), "{}");
    assert.deepEqual(desktopProfile(root), { path: old, storageName: "@skiff/desktop" });
    const isolated = join(root, "test-profile");
    assert.deepEqual(desktopProfile(root, isolated), { path: isolated, storageName: "@skiff/desktop" });
    assert.deepEqual(desktopProfile(root, skiff), { path: skiff, storageName: "Skiff" });
  } finally {
    cleanup();
  }
});

test("the npm package directory cannot shadow a signed macOS profile", (t) => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  t.after(cleanup);
  const pkg = require("../package.json");
  assert.equal(pkg.name, "@paico/desktop");
  assert.equal(pkg.productName, "派派协作");
  const legacy = join(root, "@skiff/desktop");
  mkdirSync(legacy, { recursive: true });
  const signing = { certificate: "a".repeat(40) };
  const before = credentialStorage(desktopProfile(root), "darwin", true, signing);
  writeFileSync(before.authFile, "fixture");
  const packageDir = join(root, pkg.name);
  mkdirSync(packageDir, { recursive: true });
  writeFileSync(join(packageDir, "desktop-settings.json"), "{}");
  const profile = desktopProfile(root);
  assert.equal(profile.path, legacy);
  assert.deepEqual(credentialStorage(profile, "darwin", true, signing), before);
});

test("Chinese and English brand names do not affect storage identity", () => {
  for (const locale of ["zh", "zh-CN", "zh-Hans", "zh-TW"]) {
    assert.equal(localizedAppName(locale), "派派协作");
    assert.equal(trayLabels(locale).open, "打开派派协作");
    assert.equal(trayLabels(locale).quit, "退出派派协作");
  }
  for (const locale of ["en", "en-US", "ja-JP", ""]) {
    assert.equal(localizedAppName(locale), "PaiCo");
    assert.equal(trayLabels(locale).open, "Open PaiCo");
    assert.equal(trayLabels(locale).quit, "Quit PaiCo");
  }
});

test("native window background matches the shared Web canvas in either system theme", () => {
  assert.equal(windowBackgroundColor(true), "#08090a");
  assert.equal(windowBackgroundColor(false), "#ffffff");
});

test("native menu labels follow system Chinese or English without changing the native roles", () => {
  for (const [role, en, zh] of [["fileMenu", "File", "文件"], ["quit", "Quit PaiCo", "退出派派协作"], ["about", "About PaiCo", "关于派派协作"], [undefined, "Speech", "朗读"]]) {
    assert.equal(nativeMenuLabel("zh-Hans-CN", role, en), zh);
    assert.equal(nativeMenuLabel("en-US", role, en), en);
  }
  assert.equal(nativeMenuLabel("en-US", "about", "About Skiff"), "About PaiCo");
  assert.equal(nativeMenuLabel("en-US", "hide", "Hide Skiff"), "Hide PaiCo");
  assert.equal(nativeMenuLabel("en-US", "quit", "Quit Skiff"), "Quit PaiCo");
});

test("packaged Windows keeps OS-encrypted sessions without macOS signing metadata", () => {
  const profile = { path: "profile", storageName: "@skiff/desktop" };
  assert.deepEqual(credentialStorage(profile, "win32", true, undefined), {
    storageName: profile.storageName,
    sessionData: profile.path,
    authFile: join(profile.path, "auth-session.enc"),
    ssoPartition: "persist:skiff-sso",
    useMockKeychain: false,
  });
});

test("signed macOS uses a fresh certificate-bound keychain and session namespace without losing settings", () => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  try {
    const profile = desktopProfile(root);
    mkdirSync(profile.path, { recursive: true });
    writeFileSync(join(profile.path, "auth-session.enc"), "legacy cipher");
    writeFileSync(join(profile.path, "server-settings.json"), "{}");
    const fingerprint = "A".repeat(40);
    const signed = credentialStorage(profile, "darwin", true, { certificate: fingerprint });
    assert.equal(profile.path, desktopProfile(root).path);
    assert.notEqual(signed.storageName, profile.storageName);
    assert.notEqual(signed.authFile, join(profile.path, "auth-session.enc"));
    assert.notEqual(signed.sessionData, profile.path);
    assert.equal(signed.useMockKeychain, false);
    assert.equal(signed.storageName, "Skiff Desktop " + fingerprint.toLowerCase());
    assert.equal(signed.authFile, join(profile.path, "auth-session-" + fingerprint.toLowerCase() + ".enc"));
    assert.equal(signed.sessionData, join(profile.path, "signed-sessions", fingerprint.toLowerCase()));
    assert.equal(signed.ssoPartition, "persist:skiff-sso");
    assert.deepEqual(signed, credentialStorage(profile, "darwin", true, { certificate: fingerprint.toLowerCase() }));
    const other = credentialStorage(profile, "darwin", true, { certificate: "B".repeat(40) });
    assert.notEqual(other.storageName, signed.storageName);
    assert.notEqual(other.authFile, signed.authFile);
    assert.notEqual(other.sessionData, signed.sessionData);
    for (const [packaged, signing] of [[false, { certificate: fingerprint }], [true, null], [true, { certificate: null }], [true, { certificate: "../invalid" }]]) {
      const temporary = credentialStorage(profile, "darwin", packaged, signing);
      assert.equal(temporary.useMockKeychain, true);
      assert.equal(temporary.authFile, null);
      assert.equal(temporary.sessionData, null);
      assert.equal(temporary.ssoPartition, "skiff-sso");
      assert.equal(temporary.storageName, "Skiff Desktop Temporary");
    }
    assert.equal(credentialStorage(profile, "linux", false, null).authFile, join(profile.path, "auth-session.enc"));
  } finally {
    cleanup();
  }
});
