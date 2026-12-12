import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync, readdirSync } from 'node:fs';
import { inflateSync } from 'node:zlib';

const root = new URL('./', import.meta.url);
const server = new URL('../../server/assets/bot-avatars/', root);
const ios = new URL('../../apps/mobile/ios/Skiff/Resources/SoftAvatars/', root);
const android = new URL('../../apps/mobile/android/app/src/main/assets/soft-avatars/', root);
const read = (path, base = root) => readFileSync(new URL(path, base));
const readJSON = (path) => JSON.parse(read(path).toString('utf8'));
const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');
const manifest = readJSON('manifest.json');
const mapping = readJSON('legacy-mapping.json');
const checksums = readJSON('checksums.json');
const expectedLegacy = {
  'mascot:A1': 'mascot:cloudlet', 'mascot:B1': 'mascot:seraph',
  'mascot:D1': 'mascot:scallop', 'mascot:E1': 'mascot:lion',
  'mascot:F1': 'mascot:starling', 'mascot:G1': 'mascot:shroom',
  'mascot:H1': 'mascot:cat', 'mascot:H2': 'mascot:narwhal',
  'mascot:I1': 'mascot:snowpuff', 'mascot:J1': 'mascot:jellyfish',
  'mascot:K2': 'mascot:ember', 'mascot:L2': 'mascot:crescent',
  'mascot:M1': 'mascot:cactus', 'mascot:N1': 'mascot:bellflower',
  'mascot:O1': 'mascot:rabbit', 'mascot:P3': 'mascot:octopus',
  'mascot:Q1': 'mascot:hamster', 'mascot:R3': 'mascot:flutter',
  'mascot:S2': 'mascot:sproutling', 'mascot:T1': 'mascot:panda',
};

assert.equal(manifest.schemaVersion, 1);
assert.equal(manifest.renderer, 'skiff-soft-agents-24-v1');
assert.equal(manifest.count, 24);
assert.equal(manifest.avatars.length, 24);
assert.deepEqual(manifest.states.map(({ id, key }) => [id, key]), [
  [0, 'idle'], [1, 'listening'], [2, 'thinking'],
  [3, 'working'], [4, 'idea'], [5, 'complete'],
]);
assert.equal(mapping.schemaVersion, 1);
assert.equal(mapping.defaultId, 'mascot:cloudlet');
assert.equal(mapping.defaultId, mapping.ids[0]);
assert.deepEqual(mapping.ids, manifest.avatars.map(({ id }) => 'mascot:' + id));
assert.equal(new Set(mapping.ids).size, 24);
assert.deepEqual(mapping.legacyToCanonical, expectedLegacy);
assert.equal(new Set(Object.values(mapping.legacyToCanonical)).size, 20);
assert(Object.values(mapping.legacyToCanonical).every(id => mapping.ids.includes(id)));
assert.equal(manifest.shader, 'avatar.frag.glsl');
assert.match(read(manifest.shader).toString('utf8'), /uniform float time, shape, wide, tall, irr, st;/);
const expectedPaths = [
  'manifest.json', 'legacy-mapping.json', manifest.shader,
  ...manifest.avatars.flatMap(avatar => [avatar.png, avatar.png512]),
].sort();
assert.deepEqual(Object.keys(checksums).sort(), expectedPaths);
for (const path of expectedPaths) {
  assert.match(checksums[path], /^[0-9a-f]{64}$/, path);
  assert.equal(sha256(read(path)), checksums[path], path + ': authority checksum mismatch');
}

const signature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
function verifyPNG(bytes, size, name) {
  assert(bytes.subarray(0, 8).equals(signature), name + ': invalid PNG signature');
  assert.equal(bytes.toString('ascii', 12, 16), 'IHDR', name);
  assert.equal(bytes.readUInt32BE(8), 13, name);
  assert.equal(bytes.readUInt32BE(16), size, name);
  assert.equal(bytes.readUInt32BE(20), size, name);
  assert.deepEqual([...bytes.subarray(24, 29)], [8, 6, 0, 0, 0], name + ': expected RGBA PNG');
  const compressed = [];
  let ended = false;
  for (let pos = 8; pos < bytes.length;) {
    const length = bytes.readUInt32BE(pos);
    const type = bytes.toString('ascii', pos + 4, pos + 8);
    const next = pos + length + 12;
    assert(next <= bytes.length, name + ': incomplete chunk');
    if (type === 'IDAT') compressed.push(bytes.subarray(pos + 8, pos + 8 + length));
    if (type === 'IEND') {
      assert.equal(length, 0, name);
      assert.equal(next, bytes.length, name);
      ended = true;
    }
    pos = next;
  }
  assert(ended && compressed.length, name + ': missing image data');
  const decoded = inflateSync(Buffer.concat(compressed), { maxOutputLength: size * (size * 4 + 1) });
  assert.equal(decoded.length, size * (size * 4 + 1), name + ': truncated pixel data');
}

for (const [i, avatar] of manifest.avatars.entries()) {
  assert.equal(avatar.index, i + 1);
  assert.equal(avatar.shape, i);
  assert.match(avatar.id, /^[a-z0-9]+(?:-[a-z0-9]+)*$/);
  assert.match(avatar.code, /^[AC]\d{2}$/);
  assert(avatar.name && avatar.description);
  for (const color of ['color', 'shadow', 'accent', 'blush']) {
    assert.match(avatar[color], /^#[0-9a-fA-F]{6}$/);
  }
  for (const dimension of ['width', 'height', 'irregular']) {
    assert(Number.isFinite(avatar[dimension]) && avatar[dimension] > 0);
  }
  const basename = `${String(i + 1).padStart(2, '0')}-${avatar.id}.png`;
  assert.equal(avatar.png, 'avatars/' + basename);
  assert.equal(avatar.png512, 'avatars-512/' + basename);
  const small = read(avatar.png);
  const large = read(avatar.png512);
  verifyPNG(small, 256, avatar.png);
  verifyPNG(large, 512, avatar.png512);
  const seedName = avatar.id + '.png';
  const seed = read(seedName, server);
  assert.equal(sha256(seed), sha256(small), seedName + ': SHA-256 mismatch');
  assert(small.length <= 262144 && large.length <= 262144, basename + ': too large');
}

function exactFiles(directory, files) {
  assert.deepEqual(readdirSync(directory).sort(), files.sort(), String(directory));
}
function exactPNGs(base) {
  exactFiles(new URL('avatars/', base), manifest.avatars.map(avatar => avatar.png.split('/')[1]));
  exactFiles(new URL('avatars-512/', base), manifest.avatars.map(avatar => avatar.png512.split('/')[1]));
}
exactPNGs(root);
// The seed directory must contain only the 24 canonical PNGs (no legacy WebP).
exactFiles(server, manifest.avatars.map(avatar => avatar.id + '.png'));
for (const [base, includeShader] of [[ios, false], [android, true]]) {
  exactFiles(base, ['avatars', 'avatars-512', 'manifest.json', 'legacy-mapping.json',
    ...(includeShader ? [manifest.shader] : [])]);
  exactPNGs(base);
  for (const path of expectedPaths) {
    if (!includeShader && path === manifest.shader) continue;
    assert.equal(sha256(read(path, base)), checksums[path], new URL(path, base) + ': SHA-256 mismatch');
  }
}
console.log('Verified 24 canonical IDs, 20 unique legacy aliases, 48 RGBA PNGs, 51 authority SHA-256 checksums, 24 identical PNG-only server seeds, 50 identical iOS assets and 51 identical Android assets.');
