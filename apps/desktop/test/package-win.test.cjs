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
