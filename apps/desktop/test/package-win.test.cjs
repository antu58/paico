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
  "PaiCo/resources/runtime/bot-runtime/public.mjs",
  "PaiCo/resources/runtime/bot-runtime/host-context.mjs",
    "PaiCo/resources/runtime/bot-runtime/web/device.mjs", "PaiCo/resources/runtime/bot-runtime/web/extension.mjs", "PaiCo/resources/runtime/bot-runtime/web/managed.mjs", "PaiCo/resources/runtime/bot-runtime/web/worker.mjs",
  "PaiCo/resources/runtime/bot-runtime/actions/catalog.json",
  "PaiCo/resources/skiff-build-config.json",
  "PaiCo/resources/web/index.html",
  "PaiCo/resources/app/package.json",
  "PaiCo/resources/app/package-lock.json",
  "PaiCo/resources/app/" + pkg.main,
  "PaiCo/resources/app/dist/preload.js",
  "PaiCo/resources/app/assets/icon-light.ico",
  "PaiCo/resources/app/assets/icon-dark.ico",
  "PaiCo/resources/app/assets/tray-color.ico",
  "PaiCo/resources/web/icon-light.svg",
  "PaiCo/resources/web/icon-dark.svg",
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
  const { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } = require("node:fs");
  const folder = mkdtempSync(resolve(require("node:os").tmpdir(), "paico-win-icon-"));
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  const file = resolve(folder, "PaiCo.exe");
  const frames = variant => Data.IconFile.from(readFileSync(resolve(__dirname, "../assets/icon-" + variant + ".ico"))).icons;
  const exe = NtExecutable.createEmpty(false, false);
  const resources = NtExecutableResource.from(exe);
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, 1, 1033, [frames("dark")[0].data]);
  resources.outputResource(exe);
  writeFileSync(file, Buffer.from(exe.generate()));
  const assets = resolve(folder, "resources/app/assets");
  const { appIconPath, trayIconPath } = require("../dist/app-icon.js");
  const { installWindowsIcon } = require("../scripts/package-win.cjs");
  installWindowsIcon(file, assets, resolve(__dirname, "../assets"));
  assert.deepEqual(readdirSync(assets).sort(), ["icon-dark.ico", "icon-light.ico", "tray-color.ico"]);
  const { entries } = NtExecutableResource.from(NtExecutable.from(readFileSync(file)));
  const [group] = Resource.IconGroupEntry.fromEntries(entries);
  assert.deepEqual([group.id, group.lang], [1, 1033]);
  const sizes = [16, 24, 32, 48, 64, 128, 256];
  assert.deepEqual(group.icons.map(icon => icon.width || 256), sizes);
  for (const theme of ["light", "dark"]) {
    const source = frames(theme);
    const ico = Data.IconFile.from(readFileSync(appIconPath(assets, theme, "win32")));
    assert.deepEqual(ico.icons.map(icon => icon.width || 256), sizes);
    for (const [i, { data }] of ico.icons.entries()) {
      const size = sizes[i];
      if (size === 256) {
        assert.deepEqual(data.bin, source[i].data.bin);
        continue;
      }
      const png = require("pngjs").PNG.sync.read(Buffer.from(source[i].data.bin));
      const pixels = Buffer.from(data.pixels);
      const mask = Buffer.from(data.masks);
      assert.equal(data.bitmapInfo.height, size * 2);
      for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
        const src = (y * size + x) * 4;
        const row = size - 1 - y;
        const dst = (row * size + x) * 4;
        const [r, g, b, a] = png.data.subarray(src, src + 4);
        assert.equal(pixels.readUInt32LE(dst), b + 256 * g + 65536 * r + 16777216 * a);
        assert.equal(!!(mask[row * Math.ceil(size / 32) * 4 + (x >> 3)] & (128 >> (x % 8))), !a);
      }
    }
    if (theme === "light") {
      const bytes = item => item.isIcon() ? item.generate() : item.bin;
      assert.deepEqual(group.getIconItemsFromEntries(entries).map(bytes), ico.icons.map(icon => bytes(icon.data)));
    }
  }
  const tray = Data.IconFile.from(readFileSync(trayIconPath(assets, "dark", "win32")));
  assert.deepEqual(tray.icons.map(icon => icon.data.bitmapInfo.width), sizes.slice(0,4));
  writeFileSync(resolve(folder, "icon-light.ico"), Buffer.alloc(6));
  assert.throws(() => installWindowsIcon(file, assets, folder), /Invalid ICO/);
});
