import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync, readdirSync } from "node:fs";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
// Historical aliases and legacy PNG paths must keep working.
import "../soft-avatars/verify-assets.mjs";

const root = new URL("./", import.meta.url);
const read = (path, base = root) => readFileSync(new URL(path, base));
const json = (path, base = root) => JSON.parse(read(path, base));
const sha = bytes => createHash("sha256").update(bytes).digest("hex");
const manifest = json("manifest.json");
const soft = json("../soft-avatars/manifest.json");
const replicas = [
  new URL("../../apps/mobile/ios/PaiCo/Resources/FlatAvatars/", root),
  new URL("../../apps/mobile/android/app/src/main/assets/flat-avatars/", root),
];
const seeds = new URL("../../server/assets/flat-bot-avatars/", root);
const {avatars, exclusiveAvatar, retiredAvatars, files} = manifest;
assert.equal(manifest.schemaVersion, 3);
assert.equal(manifest.count, 26);
assert.equal(avatars.length, manifest.count);
assert.equal(exclusiveAvatar.exclusiveTo, "ella");
assert.equal(manifest.paiScale, 1.18);
assert.equal(manifest.headphoneScale, 1.12);
const all = [exclusiveAvatar, ...avatars, ...retiredAvatars];
const fallback = json("fallback.json");
assert.deepEqual(Object.keys(fallback), all.map(a => "mascot:" + a.id));
assert.equal(new Set(Object.values(fallback)).size, all.length);
assert(read("fallback.json").length <= 100 * 1024);
for (const url of Object.values(fallback)) {
  assert.match(url, /^data:image\/webp;base64,/);
  const bytes = Buffer.from(url.split(",")[1], "base64");
  assert.equal(bytes.toString("ascii",8,16), "WEBPVP8X");
  assert(bytes[20] & 0x10);
  assert.equal(bytes.readUIntLE(24,3)+1, 96);
  assert.equal(bytes.readUIntLE(27,3)+1, 96);
}
const photos = json("../../server/assets/default-photos.json");
for (const a of [exclusiveAvatar, ...avatars]) {
  assert(photos["mascot:" + a.id].startsWith(`jelly:1:${a.color.slice(1)}:${a.ornament}:-3300:-1600:`), a.id);
}
assert(!readdirSync(root).includes("svg"), "retired flat sprites still present");
assert.equal(new Set(all.map(a => a.id)).size, 32);
const editor = read("../jelly-avatar/editor.html").toString();
const presets = JSON.parse(editor.match(/^const presets=(.*);$/m)[1]);
assert.equal(exclusiveAvatar.color, "#6068DE");
assert.equal(new Set(all.map(a => a.color + a.ornament)).size, 32);
assert.equal(new Set(all.map(a => files[a.png256].sha256)).size, 32);
for (const a of all) {
  assert(a.name && a.nameEn && /^#[0-9A-F]{6}$/.test(a.color));
  assert(Number.isInteger(a.ornament) && a.ornament >= 0 && a.ornament <= 8);
  assert.equal(a.color === exclusiveAvatar.color, a === exclusiveAvatar);
  assert.deepEqual(presets["mascot:" + a.id], [a.color, a.ornament]);
  const old = soft.avatars.find(v => v.id === a.id);
  if (old) {
    assert.equal(sha(read("../soft-avatars/" + old.png)), files[a.png256].sha256);
    assert.equal(sha(read("../soft-avatars/" + old.png512)), files[a.png512].sha256);
  }
}
for (const [alias,id] of Object.entries(json("../soft-avatars/legacy-mapping.json").legacyToCanonical)) {
  assert.deepEqual(presets[alias], presets[id]);
}
assert.deepEqual(all.filter(a => a.group === "pai").map(a => [a.index, a.id]), [
  [0,"ella"], [1,"product"], [2,"design"], [3,"development"], [4,"operations"], [5,"data"], [6,"content"], [8,"video"]
]);
assert.deepEqual(retiredAvatars.map(a => a.id), ["scallop","shroom","flutter","wisp","seraph"]);
assert.deepEqual(all.filter(a => a.group === "spirit").sort((a,b) => a.index-b.index).map(a => [a.index,a.id]),
  soft.avatars.map(a => [a.index,a.id]));
assert.equal(Object.keys(files).length, all.length * 2);
assert.deepEqual(readdirSync(seeds).sort(), all.map(a => a.id + ".png").sort());
for (const folder of replicas) {
  assert.deepEqual(readdirSync(folder).sort(), ["fallback.json", "manifest.json", "png-256", "png-512"]);
  assert.equal(sha(read("fallback.json",folder)), sha(read("fallback.json")));
}
for (const dist of process.argv.slice(2)) {
  const folder = pathToFileURL(resolve(dist, "flat-avatars") + "/");
  assert.deepEqual(readdirSync(folder).sort(), ["manifest.json", "png-256", "png-512"]);
  replicas.push(folder);
}
for (const folder of replicas) {
  assert.equal(sha(read("manifest.json",folder)), sha(read("manifest.json")));
}
for (const size of [256,512]) {
  const dir = "png-" + size;
  const names = all.map(a => String(a.index).padStart(2,"0") + "-" + a.id + ".png");
  for (const folder of [root,...replicas]) {
    assert.deepEqual(readdirSync(new URL(dir+"/",folder)).sort(), [...names].sort());
  }
  for (const [i,avatar] of all.entries()) {
    const path = dir + "/" + names[i];
    assert.equal(avatar["png"+size], path);
    const bytes = read(path);
    assert.equal(bytes.subarray(12,16).toString(), "IHDR");
    assert.equal(bytes.readUInt32BE(16), size, path);
    assert.equal(bytes.readUInt32BE(20), size, path);
    assert.deepEqual([...bytes.subarray(24,26)], [8,6], path);
    assert.deepEqual(files[path], {bytes:bytes.length, sha256:sha(bytes)}, path);
    for (const folder of replicas) assert.equal(sha(read(path,folder)), files[path].sha256, folder+path);
    if (size === 256) assert.equal(sha(read(avatar.id+".png",seeds)), files[path].sha256, avatar.id);
  }
}
console.log("Verified 27 selectable avatars, 5 read-only presets, 32 server seeds and", replicas.length, "client bundles.");
