import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync, readdirSync } from "node:fs";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
// Keep the separate Soft Agents suite, replicas and shader verified too.
import "../soft-avatars/verify-assets.mjs";

const root = new URL("./", import.meta.url);
const read = (path, base = root) => readFileSync(new URL(path, base));
const json = (path, base = root) => JSON.parse(read(path, base));
const sha = bytes => createHash("sha256").update(bytes).digest("hex");
const manifest = json("manifest.json");
const soft = json("../soft-avatars/manifest.json");
const dirs = ["svg", "png-256", "png-512", "opaque-curated-svg", "opaque-curated-png-512"];
const native = [
  new URL("../../apps/mobile/ios/Skiff/Resources/FlatAvatars/", root),
  new URL("../../apps/mobile/android/app/src/main/assets/flat-avatars/", root),
];
const seeds = new URL("../../server/assets/flat-bot-avatars/", root);
assert.equal(manifest.count, 24);
assert.equal(manifest.style, "flat-vector-v1");
assert.deepEqual(manifest.avatars.map(a => [a.index, a.id]), soft.avatars.map(a => [a.index, a.id]));
assert.deepEqual(manifest.containerSpec.light, {defaultBg: "#e2e5ea"});
assert.deepEqual(manifest.containerSpec.dark, {defaultBg: "#23252a"});
assert.equal(manifest.containerSpec.borderRadius, "24%");
assert.equal(manifest.containerSpec.border, "none");

const allAvatars = [...manifest.avatars, manifest.exclusiveAvatar];
assert.equal(manifest.exclusiveAvatar.id, "ella");
assert.equal(manifest.exclusiveAvatar.index, 0);
assert.equal(manifest.exclusiveAvatar.exclusiveTo, "ella");
const paths = allAvatars.flatMap(a => [a.svg, a.png256, a.png512, a.opaqueCuratedSvg, a.opaqueCuratedPng512]);
assert.equal(new Set(paths).size, 125);
const expected = [...paths, "index.html", "preview-flat-final.png", "preview-ella-exclusive.png"].sort();
assert.deepEqual(Object.keys(manifest.files).sort(), expected);
for (const dir of dirs) {
  assert.deepEqual(readdirSync(new URL(dir + "/", root)).sort(), paths.filter(p => p.startsWith(dir + "/")).map(p => p.split("/")[1]).sort());
}
const ellaHashes = {
  "svg/00-ella.svg": [483, "f5553b7236c869360f7da83771164c0d47c55f54fdbce02bc6494ac4ecb3bfcc"],
  "png-256/00-ella.png": [10831, "c3ac0b6b6d37088281d83fdd8dfbb8b5a53fc442718178749faa0375e6860b0b"],
  "png-512/00-ella.png": [23167, "d798ba072e5bc869eb44622696984ac9f0de9c4a4668bb6d6d6c2d8abe753d42"],
  "opaque-curated-svg/00-ella.svg": [533, "916eb19ea86b26a1de1eca10bd9897967507e77bd221326e0214f423eb9ba1bf"],
  "opaque-curated-png-512/00-ella.png": [20464, "580255ec3a01db3d66330d4dd961d8041e5051b6cf0bb82e1246c848cbe5db75"],
};
for (const [path, [bytes, sha256]] of Object.entries(ellaHashes)) assert.deepEqual(manifest.files[path], {bytes, sha256});
for (const path of expected) {
  const bytes = read(path), metadata = manifest.files[path];
  assert.equal(bytes.length, metadata.bytes, path + " bytes");
  assert.equal(sha(bytes), metadata.sha256, path + " SHA-256");
}
for (const a of allAvatars) {
  const basename = String(a.index).padStart(2, "0") + "-" + a.id;
  assert.deepEqual([a.svg,a.png256,a.png512,a.opaqueCuratedSvg,a.opaqueCuratedPng512],
    dirs.map(d => d + "/" + basename + (d.endsWith("svg") ? ".svg" : ".png")));
  for (const [path, size, color] of [[a.png256,256,6],[a.png512,512,6],[a.opaqueCuratedPng512,512,2]]) {
    const bytes = read(path);
    assert.equal(bytes.subarray(12,16).toString(), "IHDR");
    assert.equal(bytes.readUInt32BE(16), size, path);
    assert.equal(bytes.readUInt32BE(20), size, path);
    assert.deepEqual([...bytes.subarray(24,26)], [8,color], path); // RGBA transparent / RGB archive
  }
  for (const folder of native) {
    for (const path of [a.png256,a.png512]) assert.deepEqual([read(path,folder).length, sha(read(path,folder))], [manifest.files[path].bytes, manifest.files[path].sha256], folder + path);
  }
  assert.deepEqual([read(a.id + ".png",seeds).length, sha(read(a.id + ".png",seeds))], [manifest.files[a.png256].bytes, manifest.files[a.png256].sha256], a.id + " server seed");
}
for (const folder of native) {
  for (const dir of ["png-256","png-512"]) {
    assert.deepEqual(readdirSync(new URL(dir+"/",folder)).sort(), readdirSync(new URL(dir+"/",root)).sort());
  }
}
for (const folder of native) assert.equal(sha(read("manifest.json", folder)), sha(read("manifest.json")));
assert.deepEqual(Object.keys(manifest.backgrounds).sort(), allAvatars.map(a => "mascot:" + a.id).sort());
for (const {light, dark} of Object.values(manifest.backgrounds)) {
  assert.match(light, /^#[0-9A-F]{6}$/);
  assert.match(dark, /^#[0-9A-F]{6}$/);
}
assert.deepEqual(readdirSync(seeds).sort(), allAvatars.map(a => a.id + ".png").sort());
for (const dist of process.argv.slice(2)) {
  const folder = pathToFileURL(resolve(dist, "flat-avatars") + "/");
  assert.equal(sha(read("manifest.json", folder)), sha(read("manifest.json")));
  for (const dir of ["svg","png-256","png-512"]) {
    assert.deepEqual(readdirSync(new URL(dir+"/",folder)).sort(), readdirSync(new URL(dir+"/",root)).sort());
    for (const avatar of allAvatars) {
      const path = dir + "/" + (dir === "svg" ? avatar.svg : dir === "png-256" ? avatar.png256 : avatar.png512).split("/")[1];
      const bytes = read(path, folder);
      assert.deepEqual([bytes.length, sha(bytes)], [manifest.files[path].bytes, manifest.files[path].sha256], String(folder)+path);
    }
  }
  assert.deepEqual(readdirSync(folder).sort(), ["manifest.json", "png-256", "png-512", "svg"]);
  console.log("Verified built renderer:", dist);
}
console.log("Verified 128/128 manifest SHA-256 and byte counts (125 artworks + 3 preview files), 100 native replicas and 25 flat server seeds; original 3D assets verified separately.");
