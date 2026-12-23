// Import the approved icon pack without redrawing or modifying its source.
// Usage: npm run icons:mac -- /absolute/path/to/paico-icons [--verify-only]
const { createHash } = require("node:crypto");
const { readFileSync, writeFileSync } = require("node:fs");
const { resolve } = require("node:path");

const pack = process.argv[2];
const verifyOnly = process.argv[3] === "--verify-only";
if (!pack || (process.argv.length !== 3 && !(process.argv.length === 4 && verifyOnly)))
  throw Error("Usage: npm run icons:mac -- <icon-pack-path> [--verify-only]");
const manifest = JSON.parse(readFileSync(resolve(pack, "manifest.json"), "utf8"));
if (manifest.version !== "4.0.0") throw Error("Expected icon pack manifest version 4.0.0");
const web = resolve(__dirname, "../../web/public");
const desktop = resolve(__dirname, "../assets");
const webAssets = {
  "icon.svg": "svg/skiff-icon-light-squircle.svg",
  "icon-dark.svg": "svg/skiff-icon-dark-squircle.svg",
  "icon-light.svg": "svg/skiff-icon-light-squircle.svg",
  "icon-192.png": "web/icon-192-light.png",
  "icon-512.png": "web/icon-512-light.png",
  "icon-dark-192.png": "web/icon-192-dark.png",
  "icon-dark-512.png": "web/icon-512-dark.png",
  "icon-light-192.png": "web/icon-192-light.png",
  "icon-light-512.png": "web/icon-512-light.png",
  "apple-touch-icon.png": "web/apple-touch-icon-light.png",
  "apple-touch-icon-dark.png": "web/apple-touch-icon-dark.png",
  "apple-touch-icon-light.png": "web/apple-touch-icon-light.png",
  "icon-maskable-192.png": "web/icon-maskable-192-light.png",
  "icon-maskable-512.png": "web/icon-maskable-512-light.png",
  "icon-maskable-192-dark.png": "web/icon-maskable-192-dark.png",
  "icon-maskable-512-dark.png": "web/icon-maskable-512-dark.png",
  "icon-maskable-192-light.png": "web/icon-maskable-192-light.png",
  "icon-maskable-512-light.png": "web/icon-maskable-512-light.png",
};
const desktopAssets = {
  "icon.icns": "macos/skiff-light.icns",
  "icon-light.icns": "macos/skiff-light.icns",
  "icon.png": "macos/icon-1024-light.png",
  "icon-dark.png": "macos/icon-1024-dark.png",
  "icon-light.png": "macos/icon-1024-light.png",
  "icon-fullbleed-light.png": "ios/AppIcon-1024-light.png",
  "icon-fullbleed-dark.png": "ios/AppIcon-1024-dark.png",
  "icon.ico": "windows/skiff-light.ico",
  "icon-dark.ico": "windows/skiff-dark.ico",
  "icon-light.ico": "windows/skiff-light.ico",
  "icon-linux.png": "png/light/icon-512.png",
  "icon-linux-dark.png": "png/dark/icon-512.png",
  "icon-linux-light.png": "png/light/icon-512.png",
  "trayTemplate.png": "tray/trayTemplate.png",
  "trayTemplate@2x.png": "tray/trayTemplate@2x.png",
  "tray-color.ico": "tray/tray-color.ico",
  "tray-color.png": "tray/tray-color-24.png",
  "tray-color@2x.png": "tray/tray-color-48.png",
};
const sha256 = buffer => createHash("sha256").update(buffer).digest("hex");
// Check every source BEFORE writing any destination, including aliases.
const verified = [ [web, webAssets], [desktop, desktopAssets] ].flatMap(([root, mapping]) =>
  Object.entries(mapping).map(([target, source]) => {
    const bytes = readFileSync(resolve(pack, source));
    const expected = manifest.files?.[source];
    if (expected?.sha256 !== sha256(bytes) || expected.bytes !== bytes.length)
      throw Error("Icon pack manifest mismatch: " + source);
    return { destination: resolve(root, target), bytes, hash: expected.sha256, source };
  }));
const bytesFor = path => verified.find(file=>file.destination===path).bytes;
const favicons = require("./favicon-assets.cjs").faviconAssets(bytesFor(resolve(web,"icon-light.svg")),
  bytesFor(resolve(web,"icon-dark.svg")), bytesFor(resolve(desktop,"icon-light.ico")));
for (const [name, bytes] of Object.entries(favicons)) {
  verified.push({destination:resolve(web,name),bytes,hash:sha256(bytes),source:"approved icon variants"});
}
// The edge serves 404.html without the Web asset routes. Keep the mark inline.
const missing = resolve(web, "404.html");
const mark = bytesFor(resolve(web, "icon-light.svg")).toString().trim()
  .replace('width="256" height="256"', 'width="56" height="56" aria-hidden="true"');
const page = readFileSync(missing, "utf8");
if (!page.includes("<svg ")) throw Error("Missing inline 404 mark");
const html = Buffer.from(page.replace(/<svg [\s\S]*?<\/svg>/, mark));
verified.push({destination:missing,bytes:html,hash:sha256(html),source:"inline 404 icon"});
for (const { destination, bytes, hash, source } of verified) {
  if (!verifyOnly) writeFileSync(destination, bytes);
  const actual = readFileSync(destination);
  if (actual.length !== bytes.length || sha256(actual) !== hash) throw Error("Asset copy mismatch: " + destination);
  console.log(hash + "  " + destination + " ← " + source);
}
console.log("Verified " + verified.length + " icon assets" + (verifyOnly ? "." : " and synchronized them."));
