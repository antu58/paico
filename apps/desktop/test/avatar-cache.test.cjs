const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { createHash } = require("node:crypto");
const { readAvatarCache, writeAvatarCache, readUserAvatarCache, writeUserAvatarCache, clearUserAvatarCache } = require("../dist/avatar-cache");

test("system avatar cache persists by content-addressed filename", () => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  try {
    const image = Buffer.concat([readFileSync(join(__dirname, "../../../packages/soft-avatars/avatars-512/07-flutter.png")), Buffer.alloc(65536)]);
    const name = "flutter-" + createHash("sha256").update(image).digest("hex") + ".png";
    assert.ok(image.length > 65536);
    assert.equal(readAvatarCache(root, name), null);
    assert.equal(writeAvatarCache(root, name, image), true);
    assert.deepEqual(Buffer.from(readAvatarCache(root, name)), image);
    assert.equal(readAvatarCache(root, "../" + name), null);
    assert.equal(writeAvatarCache(root, name + "\n", image), false);
    assert.equal(writeAvatarCache(root, name, Buffer.from("invalid")), false);
    const corrupt = Buffer.from(image); corrupt[corrupt.length - 1] ^= 1;
    assert.equal(writeAvatarCache(root, name, corrupt), false);
    assert.equal(writeAvatarCache(root, name, Buffer.alloc(262145)), false);
    const wrongMagic = Buffer.from("not png");
    assert.equal(writeAvatarCache(root, "flutter-" + createHash("sha256").update(wrongMagic).digest("hex") + ".png", wrongMagic), false);
    const oldWebp = Buffer.from("RIFF1234WEBPlegacy");
    const oldName = "A1-" + createHash("sha256").update(oldWebp).digest("hex") + ".webp";
    assert.equal(writeAvatarCache(root, oldName, oldWebp), true);
    assert.deepEqual(Buffer.from(readAvatarCache(root, oldName)), oldWebp);
    assert.deepEqual(Buffer.from(readAvatarCache(root, name)), image);
  } finally { cleanup(); }
});

test("private user avatar cache isolates by userId+sha256 and clears old/signed-out data", () => {
  const { userData: root, cleanup } = resolveDesktopTestUserData();
  try {
    const img1 = readFileSync(join(__dirname, "../../../packages/soft-avatars/avatars-512/07-flutter.png"));
    const img2 = readFileSync(join(__dirname, "../../../packages/soft-avatars/avatars-512/01-cloudlet.png"));
    const sha1 = createHash("sha256").update(img1).digest("hex");
    const sha2 = createHash("sha256").update(img2).digest("hex");
    assert.equal(readUserAvatarCache(root, "user_a", sha1), null);
    assert.equal(writeUserAvatarCache(root, "../evil", sha1, img1), false);
    assert.equal(writeUserAvatarCache(root, "user_a", "not-a-sha", img1), false);
    assert.equal(writeUserAvatarCache(root, "user_a", sha1, img2), false);
    assert.equal(writeUserAvatarCache(root, "user_a", sha1, Buffer.alloc(524289)), false);
    assert.equal(writeUserAvatarCache(root, "user_a", sha1, img1), true);
    assert.deepEqual(Buffer.from(readUserAvatarCache(root, "user_a", sha1)), img1);
    assert.equal(readUserAvatarCache(root, "user_b", sha1), null);
    // Writing a new fingerprint for the same user automatically retires the old one.
    assert.equal(writeUserAvatarCache(root, "user_a", sha2, img2), true);
    assert.equal(readUserAvatarCache(root, "user_a", sha1), null);
    assert.deepEqual(Buffer.from(readUserAvatarCache(root, "user_a", sha2)), img2);
    assert.equal(writeUserAvatarCache(root, "user_b", sha1, img1), true);
    assert.equal(clearUserAvatarCache(root, "user_a"), true);
    assert.equal(readUserAvatarCache(root, "user_a", sha2), null);
    assert.deepEqual(Buffer.from(readUserAvatarCache(root, "user_b", sha1)), img1);
    // Global sign-out wipe removes every account's private avatar cache.
    assert.equal(clearUserAvatarCache(root), true);
    assert.equal(readUserAvatarCache(root, "user_b", sha1), null);
  } finally { cleanup(); }
});
