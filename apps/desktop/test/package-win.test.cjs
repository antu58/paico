const { test } = require("node:test");
const assert = require("node:assert/strict");
const { resolve } = require("node:path");
const { releasePath, verifyEntries } = require("../scripts/package-win.cjs");
const pkg = require("../package.json");

test("Windows release uses the package version or a safe filename override", () => {
  assert.equal(releasePath({}), resolve(__dirname, "../release", `PaiCo-${pkg.version}-Windows-x64.zip`));
  const dir = resolve(__dirname, "test release");
  assert.equal(releasePath({ PAICO_RELEASE_DIR: dir, PAICO_PACKAGE_VERSION: "1.2.3-rc.1" }),
    resolve(dir, "PaiCo-1.2.3-rc.1-Windows-x64.zip"));
  for (const value of ["../escape", "a\\b", "a:b"])
    assert.throws(() => releasePath({ PAICO_PACKAGE_VERSION: value }), /PAICO_PACKAGE_VERSION/);
});

const layout = [
  "PaiCo/PaiCo.exe",
  "PaiCo/resources/node-runner.exe",
  "PaiCo/resources/node.exe",
  "PaiCo/resources/runtime/bot-runtime/host.mjs",
  "PaiCo/resources/runtime/bot-runtime/actions/catalog.json",
  "PaiCo/resources/skiff-build-config.json",
  "PaiCo/resources/web/index.html",
  "PaiCo/resources/app/package.json",
  "PaiCo/resources/app/package-lock.json",
  "PaiCo/resources/app/" + pkg.main,
  "PaiCo/resources/app/dist/preload.js",
  "PaiCo/resources/app/assets/icon-light.ico",
  "PaiCo/resources/app/assets/icon-dark.ico",
];

test("Windows zip requires the launcher, runner, remote page and complete app layout", () => {
  verifyEntries(layout);
  for (const entry of layout)
    assert.throws(() => verifyEntries(layout.filter(file => file !== entry)), /缺少/, entry);
});

test("Windows zip rejects unsafe paths, metadata, default app, native addons and bundled Pi", () => {
  for (const entry of [
    "__MACOSX/PaiCo", "PaiCo/.DS_Store", "PaiCo/../outside", "PaiCo/resources\\web",
    "PaiCo/electron.exe", "PaiCo/resources/default_app.asar", "PaiCo/resources/skiff.local.json",
    "PaiCo/resources/app/node_modules/.package-lock.json", "PaiCo/resources/app/node_modules/binding.node",
    "PaiCo/resources/builtin-pi/index.js", "PaiCo/resources/app/node_modules/agent/pi-coding-agent/index.js",
  ]) assert.throws(() => verifyEntries([...layout, entry]), /多余文件/, entry);
});

test("Explorer receives every PaiCo icon size in the original EXE resource group", t => {
  const { NtExecutable, NtExecutableResource, Resource, Data } = require("resedit");
  const { mkdtempSync, readFileSync, rmSync, writeFileSync } = require("node:fs");
  const folder = mkdtempSync(resolve(require("node:os").tmpdir(), "paico-win-icon-"));
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  const file = resolve(folder, "PaiCo.exe");
  const frames = variant => Data.IconFile.from(readFileSync(resolve(__dirname, "../assets/icon-" + variant + ".ico"))).icons;
  const exe = NtExecutable.createEmpty(false, false);
  const resources = NtExecutableResource.from(exe);
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, 1, 1033, [frames("dark")[0].data]);
  resources.outputResource(exe);
  writeFileSync(file, Buffer.from(exe.generate()));
  require("../scripts/package-win.cjs").installWindowsIcon(file);
  const { entries } = NtExecutableResource.from(NtExecutable.from(readFileSync(file)));
  const [group] = Resource.IconGroupEntry.fromEntries(entries);
  assert.deepEqual([group.id, group.lang], [1, 1033]);
  assert.deepEqual(group.getIconItemsFromEntries(entries).map(item => item.bin), frames("light").map(item => item.data.bin));
});
