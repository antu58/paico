const { test } = require("node:test");
const assert = require("node:assert/strict");
const { execFile } = require("node:child_process");
const { createServer } = require("node:http");
const { createHash } = require("node:crypto");
const { rmSync } = require("node:fs");
const { dirname, join } = require("node:path");
const { promisify } = require("node:util");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { AppUpdater } = require("../dist/app-updater");
const { downloadPage, NativeUpdates } = require("../dist/native-updates");
const { trayMenuTemplate } = require("../dist/branding");

const origin = "https://gateway.example.org";
const current = { version: "1.0.2", build_number: 1 };
const id = "2".repeat(32);
const path = `/release/v1/public/apps/paico/artifacts/${id}/download`;
const release = { has_update: true, latest: { platform:"windows", arch:"x64", version: "1.1.0", build_number: 2, release_id: "r2", channel: "stable",
  release_notes: "Faster startup", artifacts: [{ id, kind:"zip", filename: "PaiCo.zip", arch: "x64", download_url: path, size_bytes: 1, sha256: "0".repeat(64) }] } };

function setup(t, actions = [], platform = "windows") {
  const { userData, cleanup } = resolveDesktopTestUserData();
  t.after(cleanup);
  const boxes = [], links = [], notices = [], requests = [];
  const config = { canInstall:Promise.resolve(true), gateway: () => origin, current, platform, arch: "x64", settings: join(userData, "settings.json"),
    target: { packaged: false }, publish: () => native.sync(), notify: item => { notices.push(item); return true; },
    request: async (url, init) => {
      requests.push({url, init});
      return url.endsWith(path) ? new Response("x") : Response.json({...release, latest:{...release.latest, platform}});
    } };
  const updater = new AppUpdater(config);
  const ui = { dialog: { showMessageBox: async box => { boxes.push(box); return { response: await actions.shift() }; } },
    shell: { openExternal: async url => links.push(url), showItemInFolder: path => links.push(path) } };
  const native = new NativeUpdates(updater, () => "en", current.version, ui);
  return { updater, native, config, requests, boxes, links, notices };
}

test("742: website is the configured official origin only, never the release URL", () => {
  for (const site of [origin, "https://commercial.example.org:8443", "http://127.0.0.1:9000"])
    assert.equal(downloadPage(site), site + "/download");
  for (const site of ["file:///tmp", "javascript:alert(1)", "http://gateway.example.org", "https://user@gateway.example.org",
    origin + "/evil", origin + "?redirect=https://bad.example", origin + "#bad", "//evil.example", "https://evil.example\\@gateway.example.org"])
    assert.throws(() => downloadPage(site));
});

for (const platform of ["macos", "windows"]) test(`742: ${platform} tray shares the anonymous check and follows the release`, async t => {
  const { updater, native, requests, boxes, links, notices } = setup(t, [1, 2], platform);
  const menu = () => trayMenuTemplate("en", {}, () => {}, () => {}, native.menuItem())[2];
  assert.equal(menu().label, "Check for Updates…");
  const startup = updater.check();
  menu().click();
  menu().click();
  await startup;
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(requests.length, 1);
  assert.equal(new URL(requests[0].url).searchParams.get("platform"), platform);
  assert.equal(requests[0].init.credentials, "omit");
  assert.equal(menu().label, "Update to 1.1.0 (2)…");
  assert.deepEqual(notices, []);
  assert.equal(boxes.length, 1);
  assert.equal(boxes[0].detail, "Faster startup");
  assert.deepEqual(boxes[0].buttons, ["Update Now", "Download from Website", "Later"]);
  assert.deepEqual(links, [origin + "/download"]);
  updater.dismiss("r2");
  assert.equal(menu().label, "Check for Updates…");
  await native.show(true);
  assert.equal(boxes.length, 2, "an explicit check overrides dismissal");
});

test("742: manual network errors retry, report current, and never offer a stale download", async t => {
  const { native, config, boxes, links } = setup(t, [2, 0, 0, 1]);
  await native.show(true);
  let tries = 0;
  config.request = async () => {
    if (++tries === 2) return Response.json({has_update:false});
    throw Error("offline");
  };
  await native.show(true);
  assert.deepEqual(boxes[1].buttons, ["Retry", "Download from Website", "Cancel"]);
  assert.match(boxes[2].message, /1\.0\.2 is up to date/);
  await native.show(true);
  assert.deepEqual(links, [origin + "/download"]);
});

test("757: a channel change invalidates native confirmation and website actions", async t => {
  for (const action of [0, 1]) {
    const confirmation = Promise.withResolvers();
    const {native, updater, requests, links, boxes} = setup(t, [confirmation.promise]);
    const pending = native.show(true);
    await new Promise(resolve => setImmediate(resolve));
    assert.match(boxes[0].message, /Stable/);
    updater.setBeta(true);
    await updater.check();
    confirmation.resolve(action);
    await pending;
    assert.equal(links.length, 0);
    assert.equal(requests.length, 3);
    assert.equal(updater.state.beta, true);
    assert.equal(updater.state.release.channel, "stable");
  }
});

test("742: confirmation and streamed download are single-flight; verification failure falls back to website", async t => {
  const confirm = Promise.withResolvers(), download = Promise.withResolvers();
  const { updater, native, config, requests, boxes, links } = setup(t, [confirm.promise, 1]);
  const pending = native.show(true);
  await new Promise(resolve => setImmediate(resolve));
  await native.show(true);
  assert.equal(boxes.length, 1);
  const request = config.request;
  config.request = async (...args) => { await download.promise; return request(...args); };
  confirm.resolve(0);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(native.menuItem().enabled, false);
  await native.show(true);
  download.resolve();
  await pending;
  assert.equal(requests.length, 2);
  assert.equal(updater.state.error, "checksum");
  assert.match(boxes[1].detail, /verification/);
  assert.deepEqual(links, [origin + "/download"]);
});

test("742: a failed download offers the website; only a verified read-only archive can be revealed", async t => {
  const { native, updater, config, boxes, links } = setup(t, [0, 1, 0, 2]);
  const valid = structuredClone(release);
  valid.latest.artifacts[0].sha256 = createHash("sha256").update("x").digest("hex");
  config.target = { packaged:true, exe:join(dirname(config.settings), "not-an-installed-program") };
  let online = false;
  config.request = async url => url.endsWith(path) ? new Response("x", {status:online ? 200 : 503}) : Response.json(valid);
  await native.show(true);
  assert.equal(updater.state.error, "download");
  assert.deepEqual(boxes[1].buttons, ["Retry", "Download from Website", "Cancel"]);
  online = true;
  await native.show(true);
  const zip = updater.verifiedZip;
  assert.ok(zip);
  t.after(() => rmSync(dirname(zip), {recursive:true, force:true}));
  assert.equal(boxes[3].buttons[2], "Show Download");
  assert.deepEqual(links, [origin + "/download", zip]);
});

test("742: cold start waits for a rendered badge/card, falls back on a missing or lost renderer, and never stacks", async t => {
  t.mock.timers.enable({apis:["setTimeout"]});
  const { updater, native, boxes, notices } = setup(t, [2]);
  await updater.check();
  native.rendererPresented("r2");
  t.mock.timers.tick(6000);
  assert.equal(notices.length, 1);
  assert.equal(boxes.length, 0);
  native.rendererPresented();
  t.mock.timers.tick(6000);
  await native.show();
  await new Promise(resolve => setImmediate(resolve));
  await updater.check();
  t.mock.timers.tick(6000);
  assert.equal(boxes.length, 1);
});

test("742: a Windows release without a compatible zip still offers a manual download on a blank page", async t => {
  t.mock.timers.enable({apis:["setTimeout"]});
  const { updater, config, boxes, links } = setup(t, [0]);
  config.request = async () => Response.json({...release, latest:{...release.latest, artifacts:[]}});
  await updater.check();
  t.mock.timers.tick(6000);
  await new Promise(resolve => setImmediate(resolve));
  assert.match(boxes[0].message, /1\.1\.0/);
  assert.match(boxes[0].detail, /manual download/);
  assert.deepEqual(boxes[0].buttons, ["Download from Website", "Cancel"]);
  assert.equal(boxes[0].type, "info");
  assert.deepEqual(links, [origin + "/download"]);
});

for (const mode of ["force", "426", "no archive"]) test(`742: ${mode} overrides renderer acknowledgement and cannot be deferred`, async t => {
  t.mock.timers.enable({apis:["setTimeout"]});
  const { updater, native, config, boxes, links } = setup(t, [mode === "no archive" ? 0 : 1]);
  config.request = async () => mode === "426" ? new Response(null, { status:426 }) : Response.json({
    ...release, force_update:true, latest:{ ...release.latest, artifacts:mode === "force" ? release.latest.artifacts : [] },
  });
  await updater.check();
  native.rendererPresented("r2");
  t.mock.timers.tick(1);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(boxes.length, 1);
  assert.equal(updater.state.required, true);
  assert.deepEqual(boxes[0].buttons, mode === "no archive" ? ["Download from Website", "Cancel"] : [mode === "force" ? "Update Now" : "Retry", "Download from Website"]);
  assert.deepEqual(links, [origin + "/download"]);
});

test("742: Electron application and tray menus, language switch, notification click and broken renderers", {
  skip: !["darwin", "win32"].includes(process.platform),
}, async () => {
  const { userData, cleanup } = resolveDesktopTestUserData();
  const preview = createServer((_, response) => response.end("<!doctype html><title>Blank</title>"));
  try {
    await new Promise(resolve => preview.listen(0, "127.0.0.1", resolve));
    const env = { ...process.env, SKIFF_WEB_URL: `http://127.0.0.1:${preview.address().port}`, SKIFF_GATEWAY_URL: origin };
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require("electron"), [join(__dirname, "native-updates.fixture.cjs"), "--user-data-dir=" + userData, "--disable-gpu"],
      { env, timeout:30000, killSignal:"SIGKILL" });
  } finally {
    preview.close();
    cleanup();
  }
});
