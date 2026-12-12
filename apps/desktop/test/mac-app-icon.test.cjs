const test = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { installMacAppIcon } = require("../scripts/mac-app-icon.cjs");

// Decode the actual stack input with AppKit rather than comparing filenames alone.
function inspectPng(path) {
  const script = `ObjC.import("AppKit");
    function run([path]) {
      const rep = $.NSBitmapImageRep.imageRepWithData($.NSData.dataWithContentsOfFile(path));
      const width = Number(rep.pixelsWide), height = Number(rep.pixelsHigh);
      const corners = [[0, 0], [width-1, 0], [0, height-1], [width-1, height-1]].map(([x, y]) => {
        const c = rep.colorAtXY(x, y);
        return [c.redComponent, c.greenComponent, c.blueComponent].map(v => Math.round(v * 255));
      });
      return JSON.stringify({width, height, hasAlpha: rep.hasAlpha, corners});
    }`;
  return JSON.parse(execFileSync("/usr/bin/osascript", ["-l", "JavaScript", "-e", script, path]));
}

test("packages opaque full-bleed native AppIcon layers and a padded light ICNS fallback", {skip: process.platform !== "darwin"}, () => {
  const stage = mkdtempSync(join(tmpdir(), "paico-appicon-"));
  try {
    const contents = join(stage, "派派协作.app/Contents"), res = join(contents, "Resources"), plist = join(contents, "Info.plist");
    mkdirSync(res, {recursive: true});
    writeFileSync(plist, '<?xml version="1.0"?><plist version="1.0"><dict><key>LSMinimumSystemVersion</key><string>13.0</string></dict></plist>');
    const assets = join(__dirname, "../assets");
    installMacAppIcon(stage, contents, assets);
    execFileSync("plutil", ["-lint", plist]);
    for (const [key, value] of [["CFBundleIconFile", "icon.icns"], ["CFBundleIconName", "AppIcon"]])
      assert.equal(execFileSync("plutil", ["-extract", key, "raw", plist], {encoding: "utf8"}).trim(), value);
    assert.deepEqual(readFileSync(join(res, "icon.icns")), readFileSync(join(assets, "icon-light.icns")));

    const catalog = JSON.parse(execFileSync("xcrun", ["assetutil", "--info", join(res, "Assets.car")]));
    for (const [appearance, variant, rgb] of [
      ["NSAppearanceNameAqua", "light", [248, 249, 253]],
      ["NSAppearanceNameDarkAqua", "dark", [18, 20, 30]],
    ]) {
      const padded = `icon-${variant}.png`, fullbleed = `icon-fullbleed-${variant}`;
      assert.deepEqual(readFileSync(join(stage, "Icons.xcassets/AppIcon.appiconset", padded)), readFileSync(join(assets, padded)));
      const input = inspectPng(join(stage, "AppIcon.icon/Assets", fullbleed + ".png"));
      assert.deepEqual(input, {width: 1024, height: 1024, hasAlpha: false, corners: [rgb, rgb, rgb, rgb]});

      const stack = catalog.find(r => r.Name === "AppIcon" && r.AssetType === "IconImageStack" && r.Appearance === appearance);
      assert.ok(stack, appearance);
      const fill = stack.Layers.find(r => r.AssetType === "Color");
      assert.deepEqual(fill["Color components"].map(v => Math.round(v * 255)), [...rgb, 255]);
      const groupRef = stack.Layers.find(r => r.AssetType === "IconGroup" && r.Appearance === appearance);
      const group = catalog.find(r => r.Name === groupRef.Name && r.Appearance === appearance && r.AssetType === "IconGroup");
      const visible = group.Layers.filter(r => r.LayerOpacity > 0);
      assert.equal(visible.length, 1, appearance);
      const [layer] = visible;
      assert.equal(layer.Name, `AppIcon_Assets/${fullbleed}`);
      assert.equal(layer.Opaque, true);
      assert.equal(layer.LayerOpacity, 1);
      assert.equal(layer.LayerPosition, "0,0");
      assert.equal(layer.LayerSize, "1024,1024");
    }
  } finally { rmSync(stage, {recursive: true, force: true}); }
});
