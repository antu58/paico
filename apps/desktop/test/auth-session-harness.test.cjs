const { test } = require("node:test");
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const { existsSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } = require("node:fs");
const { homedir } = require("node:os");
const { isAbsolute, join, resolve } = require("node:path");
const { runInNewContext } = require("node:vm");
const {
  resolveDesktopTestUserData, assertIsolatedDesktopUserData, assertDesktopUserData,
  detectDesktopAuthState, ensureSignedInOrSkipLogin,
} = require("./auth-session-harness.cjs");

const formalAppData = join(homedir(), "Library", "Application Support");

test("test profiles cannot use official Application Support, other arbitrary paths or traversal", (t) => {
  for (const path of [formalAppData, join(formalAppData, "@paico/desktop"), join(formalAppData, "@skiff/desktop"), join(formalAppData, "Skiff"),
    join(formalAppData, "轻舟"), join(formalAppData, "派派协作"), join(formalAppData, "PaiCo"), join(homedir(), ".config", "Skiff"), resolve(__dirname), "relative/path"]) {
    assert.throws(() => assertIsolatedDesktopUserData(path));
  }
  assert.throws(() => resolveDesktopTestUserData({ mode: "persistent", name: "../../Skiff" }), /Invalid/);
  assert.throws(() => resolveDesktopTestUserData({ mode: "unknown" }), /Invalid/);
  const profile = resolveDesktopTestUserData();
  t.after(profile.cleanup);
  assert.ok(isAbsolute(profile.userData));
  assert.equal(assertIsolatedDesktopUserData(profile.userData), profile.userData);
  assert.ok(!profile.userData.includes("Application Support"));
});

test("a misconfigured system temp path inside Application Support is rejected before creating a profile", (t) => {
  const fixture = resolveDesktopTestUserData();
  t.after(fixture.cleanup);
  const target = join(fixture.userData, "Library", "Application Support", "Skiff");
  const keys = ["TMPDIR", "TEMP", "TMP"];
  const previous = keys.map(key => process.env[key]);
  try {
    for (const key of keys) process.env[key] = target;
    assert.throws(() => resolveDesktopTestUserData(), /Application Support/);
    assert.equal(existsSync(target), false);
  } finally {
    keys.forEach((key, index) => {
      if (previous[index] === undefined) delete process.env[key];
      else process.env[key] = previous[index];
    });
  }
});

test("persistent test profile survives repeated resolution and cleanup does not delete its session", (t) => {
  // A distinct fixture name means the real acceptance profile is never used by npm test.
  const name = "unit-" + randomUUID();
  const first = resolveDesktopTestUserData({ mode: "persistent", name });
  t.after(() => rmSync(assertIsolatedDesktopUserData(first.userData), { recursive: true, force: true }));
  assert.ok(isAbsolute(first.userData));
  assert.ok(!first.userData.includes("Application Support"));
  assert.deepEqual(readdirSync(first.userData), []);
  const fixture = join(first.userData, "session.fixture");
  writeFileSync(fixture, "synthetic login state");
  first.cleanup();
  const second = resolveDesktopTestUserData({ mode: "persistent", name });
  assert.equal(second.userData, first.userData);
  assert.equal(readFileSync(fixture, "utf8"), "synthetic login state");
  second.cleanup();
  assert.ok(existsSync(fixture));
});

test("temporary profiles start empty, are unique and cleanup removes only the owned profile", (t) => {
  const first = resolveDesktopTestUserData();
  const second = resolveDesktopTestUserData({ mode: "temporary" });
  t.after(first.cleanup);
  t.after(second.cleanup);
  assert.notEqual(first.userData, second.userData);
  assert.deepEqual(readdirSync(first.userData), []);
  assert.deepEqual(readdirSync(second.userData), []);
  writeFileSync(join(first.userData, "session.fixture"), "temporary");
  const untouched = join(second.userData, "settings.fixture");
  writeFileSync(untouched, "other test");
  first.cleanup();
  first.cleanup();
  assert.equal(existsSync(first.userData), false);
  assert.equal(readFileSync(untouched, "utf8"), "other test");
});

test("a symlink replacing a temporary profile is rejected before use or cleanup", (t) => {
  const first = resolveDesktopTestUserData();
  const other = resolveDesktopTestUserData();
  t.after(other.cleanup);
  const fixture = join(other.userData, "untouched.fixture");
  writeFileSync(fixture, "keep");
  rmSync(first.userData, { recursive: true });
  symlinkSync(other.userData, first.userData, "junction");
  t.after(() => {
    rmSync(first.userData, { force: true }); // unlink fixture, never its target
    first.cleanup();
  });
  assert.throws(() => assertIsolatedDesktopUserData(first.userData), /symlinks/);
  assert.throws(() => first.cleanup(), /symlinks/);
  assert.equal(readFileSync(fixture, "utf8"), "keep");
});

test("runtime profile assertion fails for unexpected userData or formal sessionData", async (t) => {
  const first = resolveDesktopTestUserData();
  const other = resolveDesktopTestUserData();
  t.after(first.cleanup);
  t.after(other.cleanup);
  const electron = (userData, sessionData) => ({ evaluate: async (fn) => fn({ app: {
    whenReady: async () => {}, getPath: name => ({ userData, sessionData })[name],
  } }) });
  await assertDesktopUserData(electron(first.userData, first.userData), first.userData);
  await assert.rejects(assertDesktopUserData(electron(other.userData, other.userData), first.userData), /isolated test profile/);
  await assert.rejects(assertDesktopUserData(electron(first.userData, other.userData), first.userData), /isolated sessionData/);
  await assert.rejects(assertDesktopUserData(electron(first.userData, join(formalAppData, "Skiff")), first.userData), /Application Support/);
});

// Execute the real renderer predicate with synthetic DOM snapshots. No real
// credentials, browser launch, logout, email or authorization code is needed.
function fakePage(snapshots) {
  return {
    show(...markers) { snapshots = [markers]; },
    async waitForFunction(predicate, args, { timeout }) {
      assert.ok(timeout > 0);
      while (snapshots.length) {
        const current = snapshots.length > 1 ? snapshots.shift() : snapshots[0];
        const state = runInNewContext(`(${predicate})(args)`, {
          args,
          document: {
            querySelectorAll: selector => selector.split(", ").filter(marker => current.includes(marker))
              .map(() => ({ getBoundingClientRect: () => ({ width: 100, height: 100 }) })),
          },
          getComputedStyle: () => ({ visibility: "visible" }),
        });
        if (state) return { jsonValue: async () => state, dispose: async () => {} };
        if (snapshots.length === 1 && current === snapshots[0]) break;
      }
      throw Error("Timeout waiting for auth view");
    },
  };
}

test("detects both auth markers and waits through blank startup instead of declaring logout", async () => {
  for (const marker of [".app-shell", '[data-auth-state="signed-in"]']) {
    assert.equal(await detectDesktopAuthState(fakePage([[], [marker]])), "signed-in");
  }
  for (const marker of [".login-screen", '[data-auth-state="signed-out"]']) {
    assert.equal(await detectDesktopAuthState(fakePage([[], [marker]])), "signed-out");
  }
  await assert.rejects(detectDesktopAuthState(fakePage([[]])), /Timeout/);
  await assert.rejects(detectDesktopAuthState(fakePage([[".app-shell", ".login-screen"]])), /Timeout/);
});

test("an already signed-in profile skips login and goes directly to signed-in business acceptance", async () => {
  const page = fakePage([[".app-shell"]]);
  const calls = [];
  const result = await ensureSignedInOrSkipLogin(page, {
    login: () => { assert.fail("must not sign out or send another login code"); },
    onSignedIn: async actual => { assert.equal(actual, page); calls.push("business"); return "ok"; },
  });
  assert.equal(result, "ok");
  assert.deepEqual(calls, ["business"]);
});

test("signed-out profile invokes the login callback once, waits for sign-in and reuses it", async () => {
  const page = fakePage([[".login-screen"]]);
  const calls = [];
  const options = {
    login: async actual => { assert.equal(actual, page); calls.push("login"); page.show(".app-shell"); },
    onSignedIn: async () => { calls.push("business"); },
  };
  await ensureSignedInOrSkipLogin(page, options);
  await ensureSignedInOrSkipLogin(page, options);
  assert.deepEqual(calls, ["login", "business", "business"]);
});

test("incomplete login or unknown auth state cannot start business acceptance or retry login", async () => {
  const page = fakePage([[".login-screen"]]);
  let count = 0;
  const options = { login: async () => { count++; }, onSignedIn: () => assert.fail("not signed in") };
  await assert.rejects(ensureSignedInOrSkipLogin(page, options), /Timeout/);
  assert.equal(count, 1);
  await assert.rejects(ensureSignedInOrSkipLogin(fakePage([[]]), options), /Timeout/);
  assert.equal(count, 1);
  await assert.rejects(ensureSignedInOrSkipLogin(page), /login callback is required/);
});
