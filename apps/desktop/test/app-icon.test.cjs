const test = require("node:test");
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { readFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { inflateSync } = require("node:zlib");
const { AppIconManager, appIconPath, trayIconPath } = require("../dist/app-icon.js");
test("Windows taskbar relaunch uses the running package after a portable update", () => {
  const { windowsAppDetails } = require("../dist/app-icon.js");
  const exe = String.raw`C:\Program Files\派派协作\PaiCo.exe`;
  assert.deepEqual(windowsAppDetails(exe, "派派协作"), {
    appId: "com.paico.app", appIconPath: exe, appIconIndex: 0,
    relaunchCommand: `"${exe}"`, relaunchDisplayName: "派派协作",
  });
});

test("uses the light fallback and applies each system appearance transition once", () => {
  const applied = [];
  const manager = new AppIconManager(theme => applied.push(theme));
  assert.equal(manager.getTheme(), "light");
  manager.setSystemTheme("light");
  manager.setSystemTheme("dark");
  manager.setSystemTheme("dark");
  assert.equal(manager.getTheme(), "dark");
  manager.setSystemTheme("light");
  assert.deepEqual(applied, ["light", "dark", "light"]);
});

test("starts with the supplied dark system appearance and retries a failed native update", () => {
  const applied = [];
  let shouldFail = true;
  const manager = new AppIconManager(theme => {
    if (theme === "light" && shouldFail) throw Error("Failed to apply icon");
    applied.push(theme);
  }, "dark");
  assert.equal(manager.getTheme(), "dark");
  assert.throws(() => manager.setSystemTheme("light"), /Failed to apply icon/);
  assert.equal(manager.getTheme(), "dark");
  shouldFail = false;
  manager.setSystemTheme("light");
  assert.equal(manager.getTheme(), "light");
  assert.deepEqual(applied, ["dark", "light"]);
});

test("platform-specific window and tray assets have the expected formats", () => {
  const assets = resolve(__dirname, "../assets");
  const web = resolve(__dirname, "../../web/public");
  const pngBuffer = (buf, size) => {
    assert.equal(buf.subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    assert.equal(buf.readUInt32BE(16), size);
    assert.equal(buf.readUInt32BE(20), size);
    return buf;
  };
  const png = (path, size) => pngBuffer(readFileSync(path), size);
  const ico = (path, sizes, requirePngFrames = false) => {
    const buf = readFileSync(path);
    assert.equal(buf.readUInt16LE(0), 0);
    assert.equal(buf.readUInt16LE(2), 1);
    assert.equal(buf.readUInt16LE(4), sizes.length);
    assert.deepEqual(sizes, sizes.map((_, i) => {
      const offset = 6 + i * 16;
      const width = buf[offset] || 256;
      const height = buf[offset + 1] || 256;
      assert.equal(width, height);
      const length = buf.readUInt32LE(offset + 8);
      const start = buf.readUInt32LE(offset + 12);
      assert.ok(start >= 6 + sizes.length * 16 && start + length <= buf.length);
      if (requirePngFrames) pngBuffer(buf.subarray(start, start + length), width);
      return width;
    }));
    return buf;
  };
  for (const [platform, dark, light] of [
    ["darwin", "icon-dark.png", "icon-light.png"],
    ["win32", "icon-dark.ico", "icon-light.ico"],
    ["linux", "icon-linux-dark.png", "icon-linux-light.png"],
  ]) {
    assert.equal(appIconPath(assets, "dark", platform), join(assets, dark));
    assert.equal(appIconPath(assets, "light", platform), join(assets, light));
    assert.equal(trayIconPath(assets, "dark", platform), join(assets, platform === "darwin" ? "trayTemplate.png" : platform === "win32" ? "tray-color.ico" : dark));
    assert.equal(trayIconPath(assets, "light", platform), join(assets, platform === "darwin" ? "trayTemplate.png" : platform === "win32" ? "tray-color.ico" : light));
    assert.notDeepEqual(readFileSync(join(assets, dark)), readFileSync(join(assets, light)));
  }
  assert.deepEqual(png(join(assets, "icon.png"), 1024), png(appIconPath(assets, "light", "darwin"), 1024));
  png(appIconPath(assets, "light", "darwin"), 1024);
  png(appIconPath(assets, "dark", "linux"), 512);
  png(appIconPath(assets, "light", "linux"), 512);
  for (const variant of ["dark", "light"]) ico(appIconPath(assets, variant, "win32"), [16, 24, 32, 48, 64, 128, 256], true);
  ico(trayIconPath(assets, "dark", "win32"), [16,24,32,48], true);
  png(trayIconPath(assets, "light", "darwin"), 18);
  png(join(assets, "trayTemplate@2x.png"), 36);
  for (const name of ["icon.icns", "icon-light.icns"]) {
    const icns = readFileSync(join(assets, name));
    assert.equal(icns.subarray(0, 4).toString(), "icns");
    assert.equal(icns.readUInt32BE(4), icns.length);
    assert.ok(icns.includes(Buffer.from("ic10")), name + " includes the 1024px image");
  }
  for (const size of [192, 512]) {
    assert.deepEqual(png(join(web, "icon-" + size + ".png"), size), png(join(web, "icon-light-" + size + ".png"), size));
  }
  const dark = readFileSync(join(web, "icon-dark.svg"), "utf8");
  assert.equal(readFileSync(join(web, "icon.svg"), "utf8"), readFileSync(join(web, "icon-light.svg"), "utf8"));
  assert.ok(dark.includes("#12141E"));
  assert.ok(readFileSync(join(web, "icon-light.svg"), "utf8").includes("#F8F9FD"));
  assert.ok(readFileSync(join(web, "favicon.svg"), "utf8").includes("@media(prefers-color-scheme:dark)"));
  const manifest = JSON.parse(readFileSync(join(web, "manifest.webmanifest"), "utf8"));
  assert.deepEqual(manifest.icons, [
    { src: "icon-192.png", sizes: "192x192", type: "image/png", purpose: "any" },
    { src: "icon-512.png", sizes: "512x512", type: "image/png", purpose: "any" },
    { src: "icon-maskable-192.png", sizes: "192x192", type: "image/png", purpose: "maskable" },
    { src: "icon-maskable-512.png", sizes: "512x512", type: "image/png", purpose: "maskable" },
  ]);
  const checkPwaPng = (name, size, transparent) => {
    const buf = png(join(web, name), size);
    assert.equal(buf[24], 8, name + ": 8-bit samples");
    assert.equal(buf[25], transparent ? 6 : 2, name + ": RGBA or opaque RGB");
    const idat = [];
    for (let offset = 8; offset < buf.length;) {
      const length = buf.readUInt32BE(offset);
      const type = buf.subarray(offset + 4, offset + 8).toString();
      assert.notEqual(type, "tRNS", name + ": no keyed transparency");
      if (type === "IDAT") idat.push(buf.subarray(offset + 8, offset + 8 + length));
      offset += 12 + length;
    }
    if (transparent) {
      assert.equal(buf[28], 0, name + ": non-interlaced PNG");
      // For the first pixel on the first row, all PNG filter predictors are
      // zero. An alpha of zero verifies a genuinely transparent corner.
      assert.equal(inflateSync(Buffer.concat(idat))[4], 0, name + ": transparent corner");
    }
  };
  for (const size of [192, 512]) {
    checkPwaPng("icon-" + size + ".png", size, true);
    checkPwaPng("icon-maskable-" + size + ".png", size, false);
    for (const style of ["dark", "light"]) {
      checkPwaPng("icon-" + style + "-" + size + ".png", size, true);
      checkPwaPng("icon-maskable-" + size + "-" + style + ".png", size, false);
    }
  }
  checkPwaPng("apple-touch-icon.png", 180, false);
  for (const style of ["dark", "light"]) checkPwaPng("apple-touch-icon-" + style + ".png", 180, false);
  for (const size of [16, 32, 48]) png(join(web, "favicon-" + size + ".png"), size);
  ico(join(web, "favicon.ico"), [16, 24, 32, 48, 64, 128, 256], true);
});

test("runtime icons and adaptive wrappers match the pinned v4.0.0 artwork hashes and sizes", () => {
  // Pin official digests and lengths for CI without the external design pack.
  const expected = {
    "../assets/icon-fullbleed-light.png": ["6f569769ff293b05dbbd6eb2c1e8aea94cce9cc79137d8458a78038fc7bdce6b", 56959],
    "../assets/icon-fullbleed-dark.png": ["4ec36871d92da774454e73814e1c28b349fcf27fa3beef674ec02763013ddc1e", 59116],
    "../assets/icon-dark.ico": ["c86ec826b5c18809a750bba0984008fa9c2069de874f22f0eb78a5761bd04c0a", 31628],
    "../assets/icon-linux-dark.png": ["4b5246e90fa2649e6c5f48ce698a50e7dc19336fcc657b93e9365391ae3ab73a", 31063],
    "../../web/public/favicon.svg": ["7f4e11c98f90a25e2d40f83c1e473132625484336f27209784de52cdce8ad74f", 8745],
    "../../web/public/favicon.ico": ["58fd327f672221de435c54d9fd1dc08207ab39bab78526e0939397aaada609df", 31887],
    "../../web/public/favicon-16.png": ["a27c8a925ca4815966ad8c77d0c520e66753c31b63f171f843ede938b68ca28d", 715],
    "../../web/public/favicon-32.png": ["ac9fabd22469a840754fbe1f0383bfa6ab16588ef14b100699f0e7355eaf5c57", 1599],
    "../../web/public/favicon-48.png": ["8e50734b847f6ecc86a6745211b750889951208c4b80028c4524ed8319dbb753", 2517],
    "../../web/public/icon.svg": ["ee5dfc18fdad4b503b2400f0b9a8267de00764d598141f1f108365331a79a5b8", 4251],
    "../../web/public/icon-dark.svg": ["6c959ede196ffa5e736d13155d017bf54823d3dbf94439a0fb7eece973249dec", 4247],
    "../../web/public/icon-light.svg": ["ee5dfc18fdad4b503b2400f0b9a8267de00764d598141f1f108365331a79a5b8", 4251],
    "../../web/public/icon-192.png": ["fdbf2df1cffd5a2048eda7c63bfc32024a3a6850f9ddf49bc8d6405dc5eacbcc", 11031],
    "../../web/public/icon-512.png": ["2b7c5e59cb182ee6c4ff762e08e83db1633172e6f23a8498b6c16241237cdaa7", 32088],
    "../../web/public/icon-dark-192.png": ["06563e9e508fb59d1bc17e47cff0907d6d1d926634fc3fda272c3796c945404f", 10927],
    "../../web/public/icon-dark-512.png": ["4b5246e90fa2649e6c5f48ce698a50e7dc19336fcc657b93e9365391ae3ab73a", 31063],
    "../../web/public/icon-light-192.png": ["fdbf2df1cffd5a2048eda7c63bfc32024a3a6850f9ddf49bc8d6405dc5eacbcc", 11031],
    "../../web/public/icon-light-512.png": ["2b7c5e59cb182ee6c4ff762e08e83db1633172e6f23a8498b6c16241237cdaa7", 32088],
    "../../web/public/apple-touch-icon.png": ["401d5d3e7af106b14f2220bf83d796132217b5c86820e97142227feff238ab05", 8783],
    "../../web/public/apple-touch-icon-dark.png": ["a87340a82e4daecf1f46aa6c3788388d8e33a315591e0b76843439d6e1fbb1a8", 9189],
    "../../web/public/apple-touch-icon-light.png": ["401d5d3e7af106b14f2220bf83d796132217b5c86820e97142227feff238ab05", 8783],
    "../../web/public/icon-maskable-192.png": ["c6739fee7b3cf68972a8ad1b8901336ed9c3428cdf097f88acc92718313feb7a", 7404],
    "../../web/public/icon-maskable-512.png": ["8951e4d88c934cd8505a6b75b3ea97e38ad540949eee82da24edce0368726e2e", 21012],
    "../../web/public/icon-maskable-192-dark.png": ["21483450c94f0989c68479207540e61cc3ffe65acba384815b6164217961ffb4", 7746],
    "../../web/public/icon-maskable-512-dark.png": ["146e08a2e6c40a580ba404ec2f5304dd1f98dfdddbb435f94f049d353b996c21", 22008],
    "../../web/public/icon-maskable-192-light.png": ["c6739fee7b3cf68972a8ad1b8901336ed9c3428cdf097f88acc92718313feb7a", 7404],
    "../../web/public/icon-maskable-512-light.png": ["8951e4d88c934cd8505a6b75b3ea97e38ad540949eee82da24edce0368726e2e", 21012],
    "../assets/icon.icns": ["63ac3e9e7f1b2f5ca240369cb7161948c20831de9203959e0160766f79004efb", 265022],
    "../assets/icon-light.icns": ["63ac3e9e7f1b2f5ca240369cb7161948c20831de9203959e0160766f79004efb", 265022],
    "../assets/icon.png": ["dbbf16189f74ddaf45ca45c3084e7150f342ebdf731199069d28190107578bb7", 72054],
    "../assets/icon-dark.png": ["b1e784d8bf49ededea2e9b846b3978f62341c6a65ca8716f957cc17cefa9e877", 67616],
    "../assets/icon-light.png": ["dbbf16189f74ddaf45ca45c3084e7150f342ebdf731199069d28190107578bb7", 72054],
    "../assets/icon.ico": ["58fd327f672221de435c54d9fd1dc08207ab39bab78526e0939397aaada609df", 31887],
    "../assets/icon-light.ico": ["58fd327f672221de435c54d9fd1dc08207ab39bab78526e0939397aaada609df", 31887],
    "../assets/icon-linux.png": ["2b7c5e59cb182ee6c4ff762e08e83db1633172e6f23a8498b6c16241237cdaa7", 32088],
    "../assets/icon-linux-light.png": ["2b7c5e59cb182ee6c4ff762e08e83db1633172e6f23a8498b6c16241237cdaa7", 32088],
    "../assets/trayTemplate.svg": ["d966c0b8b2646df84b1d9e32add231f978ccf27958560e2b7021320198908c75", 734],
    "../assets/trayTemplate.png": ["2ddfb5614d17ff552e850056aa85b662ae142b6108b4f060cd211aea4c87ef9c", 355],
    "../assets/trayTemplate@2x.png": ["644bb6cc0b7ef14ab8a4054764fc99c5934a6ee89f519ca4f5165559b20f8ca1", 657],
    "../assets/tray-color.ico": ["e4dd1f3b846bcfac5ca28491c17bdc8d3c83ae9271c8b8f5b1fe09119865a2d3", 6115],
    "../assets/tray-color.png": ["860bc04f93b1a92584bb1582b38e2f86cb836e2c60b73c8f875d9324d7facd3f", 1214],
    "../assets/tray-color@2x.png": ["8e50734b847f6ecc86a6745211b750889951208c4b80028c4524ed8319dbb753", 2517],
  };
  for (const [path, [hash, bytes]] of Object.entries(expected)) {
    const actual = readFileSync(resolve(__dirname, path));
    assert.equal(actual.length, bytes, path);
    assert.equal(createHash("sha256").update(actual).digest("hex"), hash, path);
  }
});
