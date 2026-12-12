const assert = require("node:assert/strict");
const { test } = require("node:test");
const { createServer } = require("node:http");
const { createHash } = require("node:crypto");
const { mkdtemp, readdir, readFile, rm, writeFile } = require("node:fs/promises");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { DesktopUpdater, selectArtifact, artifactURL, externalReleaseURL, updateBuild } = require("../dist/updater");
const { trayMenuTemplate } = require("../dist/branding");
const { preventSleepMenuItem } = require("../dist/power-save");

const id = "a".repeat(32);
const bytes = Buffer.from("mock installer content".repeat(100_000));
const digest = createHash("sha256").update(bytes).digest("hex");
const artifact = (kind = "dmg", arch = "arm64", overrides = {}) => ({
  id, filename: "PaiCo." + (kind === "tar_gz" ? "tar.gz" : kind),
  kind, arch, size_bytes: bytes.length, sha256: digest,
  sha512: createHash("sha512").update(bytes).digest("base64"),
  download_url: "/v1/public/apps/skiff/artifacts/" + id + "/download",
  ...overrides,
});
const release = (artifacts = [artifact()], platform = "macos", arch = "arm64") => ({
  release_id: "b".repeat(32), version: "2.1.0", platform, arch, channel: "stable",
  build_number: 12, release_notes: "Release notes", published_at: "2026-12-10T00:00:00Z", artifacts,
});
const result = (latest = release()) => ({ current_version: "2.0.0", has_update: true, force_update: false, latest });

test("localized tray offers exactly open, prevent sleep, check and quit, without stopping the runner", () => {
  for (const [locale, expected] of [
    ["zh", ["打开派派协作", "防止电脑休眠", "检查更新", "退出派派协作"]],
    ["en", ["Open PaiCo", "Prevent Computer Sleep", "Check for Updates", "Quit PaiCo"]],
  ]) {
    let checks = 0;
    const menu = trayMenuTemplate(locale, preventSleepMenuItem({ state: () => ({ preventSleep: false }) }, locale, () => {}), () => {}, () => checks++, () => {});
    assert.deepEqual(menu.filter(item => item.label).map(item => item.label), expected);
    menu[2].click();
    assert.equal(checks, 1);
  }
});

test("desktop installer priority and compatible architecture on all three platforms", () => {
  for (const [platform, kinds] of [
    ["macos", ["dmg", "pkg", "zip"]],
    ["windows", ["exe", "msi", "zip"]],
    ["linux", ["appimage", "deb", "rpm", "tar_gz"]],
  ]) {
    for (let n = 0; n < kinds.length; n++) {
      const values = kinds.slice(n).reverse().map(k => artifact(k, "universal"));
      values.push(artifact(kinds[0], "x64"));
      const exact = artifact(kinds[n], "arm64");
      values.push(exact);
      assert.equal(selectArtifact(release(values, platform, "any"), platform, "arm64"), exact);
    }
    assert.equal(selectArtifact(release([artifact(kinds[0], "x64")], platform, "any"), platform, "arm64"), null);
  }
  assert.equal(selectArtifact(release(), "windows", "arm64"), null);
  assert.equal(updateBuild(7), 7);
  assert.equal(updateBuild(undefined), 0);
  assert.equal(updateBuild(-1), 0);
});

test("artifact paths must stay on the configured release origin and match a safe filename and fingerprint", () => {
  const origin = "https://release.test";
  const expected = origin + "/release" + artifact().download_url;
  assert.equal(artifactURL(origin, artifact()).href, expected);
  assert.equal(artifactURL(origin, artifact("dmg", "arm64", { download_url: expected })).href, expected);
  assert.equal(artifactURL(origin, artifact("dmg", "arm64", { download_url: expected + "/PaiCo.dmg" })).href, expected + "/PaiCo.dmg");
  for (const overrides of [
    { filename: "../PaiCo.dmg" }, { filename: "C:\\PaiCo.dmg" }, { filename: "PaiCo.exe" },
    { download_url: "https://elsewhere.test/release" + artifact().download_url },
    { download_url: origin + "/api/anything" }, { download_url: expected + "?token=x" },
    { sha256: "bad" }, { download_url: expected + "/wrong.dmg" },
    { download_url: expected.replace("/release/", "/%72elease/") + "/PaiCo.dmg" },
    { download_url: expected + "/%ZZ" },
  ]) assert.throws(() => artifactURL(origin, artifact("dmg", "arm64", overrides)), /UPDATE_INVALID_ARTIFACT/);
});

async function fixture(t) {
  const root = await mkdtemp(join(tmpdir(), "paico-update-test-"));
  let check = result();
  let mode = "good";
  const requests = [];
  const server = createServer((req, res) => {
    requests.push({ url: req.url, headers: req.headers, method: req.method });
    if (req.url.startsWith("/release/v1/public/apps/skiff/check?")) {
      if (mode === "hang-check") { res.writeHead(200); res.write("{"); return; }
      if (mode === "network") { req.socket.destroy(); return; }
      if (mode === "404") { res.writeHead(404).end(); return; }
      if (mode === "invalid") { res.writeHead(200).end("{}"); return; }
      res.writeHead(200, { "Content-Type": "application/json", "Set-Cookie": "identity=never-send" }).end(JSON.stringify(check));
      return;
    }
    if (mode === "redirect") { res.writeHead(302, { Location: "/api/forbidden" }).end(); return; }
    res.writeHead(200, { "Content-Length": bytes.length });
    if (mode === "slow") {
      res.write(bytes.subarray(0, 10_000));
      return;
    }
    const data = mode === "tamper" ? Buffer.alloc(bytes.length, 23) : bytes;
    res.write(data.subarray(0, 100_000));
    setTimeout(() => res.end(data.subarray(100_000)), 130);
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = "http://127.0.0.1:" + server.address().port;
  const progress = [], opened = [], external = [];
  const updater = new DesktopUpdater({
    origin: () => origin, version: "2.0.0", build: 7, platform: "macos", arch: "arm64",
    tempRoot: root, progress: event => progress.push(event),
    openPath: async path => { opened.push(path); return ""; },
    openExternal: async url => { external.push(url); },
  });
  t.after(async () => {
    await updater.dispose();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(root, { recursive: true, force: true });
  });
  return { updater, root, requests, progress, opened, external, mode: value => mode = value, check: value => check = value };
}

test("anonymous check uses the exact public query, handles no release, 404 and malformed responses", async t => {
  const f = await fixture(t);
  const found = await f.updater.checkForUpdates();
  assert.deepEqual(found.artifact, artifact());
  const url = new URL(f.requests[0].url, "http://localhost");
  assert.deepEqual(Object.fromEntries(url.searchParams), {
    platform: "macos", arch: "arm64", channel: "stable", current_version: "2.0.0", current_build: "7",
  });
  assert.equal(f.requests[0].method, "GET");
  f.check({ current_version: "2.0.0", has_update: false, force_update: false, latest: null });
  assert.equal((await f.updater.checkForUpdates()).has_update, false);
  for (const request of f.requests) {
    assert.equal(request.headers.authorization, undefined);
    assert.equal(request.headers.cookie, undefined);
  }
  f.mode("404"); await assert.rejects(f.updater.checkForUpdates(), /UPDATE_UNAVAILABLE/);
  f.mode("invalid"); await assert.rejects(f.updater.checkForUpdates(), /UPDATE_INVALID_RESPONSE/);
  f.mode("network"); await assert.rejects(f.updater.checkForUpdates(), /UPDATE_NETWORK/);
  f.mode("good"); f.check({ ...result(), force_update: true });
  assert.equal((await f.updater.checkForUpdates()).force_update, true);
});

test("closing the updater aborts a stalled check", async t => {
  const f = await fixture(t);
  f.mode("hang-check");
  const check = f.updater.checkForUpdates();
  const failed = assert.rejects(check, /UPDATE_TIMEOUT/);
  const deadline = Date.now() + 2000;
  while (!f.requests.length && Date.now() < deadline) await new Promise(resolve => setTimeout(resolve, 10));
  assert.ok(f.requests.length);
  await f.updater.dispose();
  await failed;
});

test("stream download, progress, atomically named verified installer and restricted opening", async t => {
  const f = await fixture(t);
  const found = await f.updater.checkForUpdates();
  await assert.rejects(f.updater.downloadUpdate({ ...found.artifact, sha256: "c".repeat(64) }), /UPDATE_INVALID_ARTIFACT/);
  const { filePath } = await f.updater.downloadUpdate(found.artifact);
  assert.deepEqual(await readFile(filePath), bytes);
  const [directory] = await readdir(f.root);
  assert.deepEqual(await readdir(join(f.root, directory)), ["PaiCo.dmg"]);
  assert.equal(f.progress.at(-1).percent, 100);
  assert.equal(f.progress.at(-1).verifying, true);
  assert.ok(f.progress.some(p => p.received > 0 && p.percent < 100));
  assert.ok(f.requests.every(req => !req.headers.authorization && !req.headers.cookie));
  await assert.rejects(f.updater.openDownloadedUpdate(join(f.root, "other.dmg")), /UPDATE_INVALID_ARTIFACT/);
  await f.updater.openDownloadedUpdate(filePath);
  assert.deepEqual(f.opened, [filePath]);
  await writeFile(filePath, Buffer.alloc(bytes.length));
  await assert.rejects(f.updater.openDownloadedUpdate(filePath), /UPDATE_INTEGRITY/);
  assert.deepEqual(f.opened, [filePath]);
});

test("tampering, redirect and cancellation never retain incomplete files", async t => {
  const f = await fixture(t);
  const { artifact } = await f.updater.checkForUpdates();
  f.mode("tamper");
  await assert.rejects(f.updater.downloadUpdate(artifact), /UPDATE_INTEGRITY/);
  assert.deepEqual(await readdir(f.root), []);
  f.mode("redirect");
  await assert.rejects(f.updater.downloadUpdate(artifact), /UPDATE_DOWNLOAD_FAILED/);
  assert.deepEqual(await readdir(f.root), []);
  assert.ok(!f.requests.some(req => req.url === "/api/forbidden"));
  f.mode("slow");
  f.progress.length = 0;
  const downloading = f.updater.downloadUpdate(artifact);
  const failed = assert.rejects(downloading, /UPDATE_CANCELLED/);
  const deadline = Date.now() + 2000;
  while (!f.progress.some(p => p.received > 0) && Date.now() < deadline) await new Promise(resolve => setTimeout(resolve, 10));
  assert.ok(f.progress.some(p => p.received > 0));
  f.updater.cancelDownload();
  await failed;
  assert.deepEqual(await readdir(f.root), []);
});

test("external release URLs are HTTPS only and never contain credentials", async t => {
  const f = await fixture(t);
  for (const url of ["not a URL", "http://example.com", "file:///tmp/package", "javascript:alert(1)", "https://user:password@example.com"]) {
    assert.throws(() => externalReleaseURL(url), /UPDATE_INVALID_URL/);
    assert.throws(() => f.updater.openExternalReleaseUrl(url), /UPDATE_INVALID_URL/);
  }
  await f.updater.openExternalReleaseUrl("https://example.com/releases");
  assert.deepEqual(f.external, ["https://example.com/releases"]);
});
