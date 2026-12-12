const test = require("node:test");
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { readFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { inflateSync } = require("node:zlib");
const { AppIconManager, appIconPath, trayIconPath } = require("../dist/app-icon.js");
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
    assert.equal(trayIconPath(assets, "dark", platform), join(assets, platform === "darwin" ? "trayTemplate.png" : dark));
    assert.equal(trayIconPath(assets, "light", platform), join(assets, platform === "darwin" ? "trayTemplate.png" : light));
    assert.notDeepEqual(readFileSync(join(assets, dark)), readFileSync(join(assets, light)));
  }
  assert.deepEqual(png(join(assets, "icon.png"), 1024), png(appIconPath(assets, "light", "darwin"), 1024));
  png(appIconPath(assets, "light", "darwin"), 1024);
  png(appIconPath(assets, "dark", "linux"), 512);
  png(appIconPath(assets, "light", "linux"), 512);
  for (const variant of ["dark", "light"]) ico(appIconPath(assets, variant, "win32"), [16, 24, 32, 48, 64, 128, 256], true);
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

test("runtime icons and adaptive wrappers match the pinned v3.0.0 artwork hashes and sizes", () => {
  // Pin official digests and lengths for CI without the external design pack.
  const expected = {
    "../assets/icon-fullbleed-light.png": ["624f2657dcad7fc04300482013251925a1729f92b53d1644e184dc0283c81f26", 52690],
    "../assets/icon-fullbleed-dark.png": ["35913f654cddde80c5271af40d6074bb72688a661b61e24fa1915b2ce9a24dd8", 61906],
    "../assets/icon-dark.ico": ["25e885b8a15547d5703864a4696427c3383271c21a3548f814f88fc0421144c0", 54923],
    "../assets/icon-linux-dark.png": ["76d0a372d267455e9e611428e1cc018d148c6e9e88f99e1a97d8b58e9c9d88bb", 61549],
    "../../web/public/favicon.svg": ["0938161ee2751804f6d0973893183337f7d9fe0c8149655912ec7452167386f0", 8089],
    "../../web/public/favicon.ico": ["b24b447bec7293013b9d7ee4584850119347ea27c3b1a0dd9df47ce328ed3125", 54889],
    "../../web/public/favicon-16.png": ["588998929ffd73ae43394fc26b5ceca09049752be16df34c660f6a4535cd357e", 970],
    "../../web/public/favicon-32.png": ["005f068dd27036d5b39d5a87a1a6829db6cbaed8fe9a40d3a23936a3170536bb", 2309],
    "../../web/public/favicon-48.png": ["b3e6c41706dc16abe7ff6cbd4785f8e72754142bc9deb3f3a06a0f71aef4b26a", 4106],
    "../../web/public/icon.svg": ["37e81c540908724d78e1d500fe2cb647857e0bc5eb8f65f412bdc600315c37b8", 4331],
    "../../web/public/icon-dark.svg": ["32494af6b8c0d67179a17b3cde22b121dfe0085decba0bb25ca243528eedf180", 3531],
    "../../web/public/icon-light.svg": ["37e81c540908724d78e1d500fe2cb647857e0bc5eb8f65f412bdc600315c37b8", 4331],
    "../../web/public/icon-192.png": ["a698cec275b3a261038dbc474b70eb316db92a910174ecaee9800466ba15e3a6", 20016],
    "../../web/public/icon-512.png": ["3724caca7df93275b3f8225484eea41d3b7ceadc016b4912d0e584bed0f9f4dc", 62096],
    "../../web/public/icon-dark-192.png": ["f49600230eea084c473792d2a25532011806690ddacc7501d55d7b30c83cc7e7", 19745],
    "../../web/public/icon-dark-512.png": ["76d0a372d267455e9e611428e1cc018d148c6e9e88f99e1a97d8b58e9c9d88bb", 61549],
    "../../web/public/icon-light-192.png": ["a698cec275b3a261038dbc474b70eb316db92a910174ecaee9800466ba15e3a6", 20016],
    "../../web/public/icon-light-512.png": ["3724caca7df93275b3f8225484eea41d3b7ceadc016b4912d0e584bed0f9f4dc", 62096],
    "../../web/public/apple-touch-icon.png": ["ebea9b4f03158f992f916dea58be2e7e017b39860d5c1a16bc67ca7879d09d02", 14249],
    "../../web/public/apple-touch-icon-dark.png": ["0ce0201b24e0add91b21b3ea140720602cf62e92077b0077a19ca3c13ae3729f", 14891],
    "../../web/public/apple-touch-icon-light.png": ["ebea9b4f03158f992f916dea58be2e7e017b39860d5c1a16bc67ca7879d09d02", 14249],
    "../../web/public/icon-maskable-192.png": ["2758e00528a3259dfeb978fe9dee92e2164e90afa5ff3720ed25674ea4357b4d", 11944],
    "../../web/public/icon-maskable-512.png": ["c89076671025130cda751462c6ffc3dac7b664b475b99088d12939a8f8eeb2bf", 37334],
    "../../web/public/icon-maskable-192-dark.png": ["949d24b6ff791c055d2660e56b13784f6f0263481335394cb815eddfdc724548", 12492],
    "../../web/public/icon-maskable-512-dark.png": ["6239bd18d005e952c44ca845d7957f6cfb4837c440962d7a5695b8019ddee430", 40968],
    "../../web/public/icon-maskable-192-light.png": ["2758e00528a3259dfeb978fe9dee92e2164e90afa5ff3720ed25674ea4357b4d", 11944],
    "../../web/public/icon-maskable-512-light.png": ["c89076671025130cda751462c6ffc3dac7b664b475b99088d12939a8f8eeb2bf", 37334],
    "../assets/icon.icns": ["3ca076edfd10ffecb909c9ca83671c82fa458a9859ae3913c9fb23ada291a2b9", 298188],
    "../assets/icon-light.icns": ["3ca076edfd10ffecb909c9ca83671c82fa458a9859ae3913c9fb23ada291a2b9", 298188],
    "../assets/icon.png": ["14076eb3bd581f9f8080f4ec5d54f869eba694dd62c03ee0058fc715df3bde3e", 68262],
    "../assets/icon-dark.png": ["32325fa5404266555f8cfa2602dcf4ec20152790517a67b14d6648267359e321", 73069],
    "../assets/icon-light.png": ["14076eb3bd581f9f8080f4ec5d54f869eba694dd62c03ee0058fc715df3bde3e", 68262],
    "../assets/icon.ico": ["b24b447bec7293013b9d7ee4584850119347ea27c3b1a0dd9df47ce328ed3125", 54889],
    "../assets/icon-light.ico": ["b24b447bec7293013b9d7ee4584850119347ea27c3b1a0dd9df47ce328ed3125", 54889],
    "../assets/icon-linux.png": ["3724caca7df93275b3f8225484eea41d3b7ceadc016b4912d0e584bed0f9f4dc", 62096],
    "../assets/icon-linux-light.png": ["3724caca7df93275b3f8225484eea41d3b7ceadc016b4912d0e584bed0f9f4dc", 62096],
    "../assets/trayTemplate.png": ["3dede3d410b8d2c9b292149d64e214ec46f3c13fa9bdaf6d9a57c7ace86c6b22", 421],
    "../assets/trayTemplate@2x.png": ["a35805dd82eda49642eab395d33d812a67f103122ce07e653de64b36125d91a6", 741],
    "../assets/tray-color.ico": ["e046beb833d9e74af5c1969d7a420466b9180dfdedb40e20661f9bc73e742885", 4890],
    "../assets/tray-color.png": ["5f95527f2e6e31e0da72078ea53a0deca96c2dc55be3cf87349e0ac11e6249e4", 992],
    "../assets/tray-color@2x.png": ["69faa62363faa13aa242e4f7291a596bd1b301f83263ee0b7fcd20fb5d9322e2", 1876],
    "../../../deploy/operations-overlay/brand/favicon.svg": ["0938161ee2751804f6d0973893183337f7d9fe0c8149655912ec7452167386f0", 8089],
    "../../../deploy/operations-overlay/brand/favicon.ico": ["b24b447bec7293013b9d7ee4584850119347ea27c3b1a0dd9df47ce328ed3125", 54889],
  };
  for (const [path, [hash, bytes]] of Object.entries(expected)) {
    const actual = readFileSync(resolve(__dirname, path));
    assert.equal(actual.length, bytes, path);
    assert.equal(createHash("sha256").update(actual).digest("hex"), hash, path);
  }
});
