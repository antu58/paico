// Desktop acceptance profiles must never be the person's real Electron profile.
// Persistent profiles survive restarts (use a signed .app on macOS); temporary
// profiles start empty and are the only profiles the harness ever deletes.
const assert = require("node:assert/strict");
const { mkdirSync, mkdtempSync, realpathSync, rmSync } = require("node:fs");
const { homedir, tmpdir } = require("node:os");
const { basename, dirname, isAbsolute, join, relative, resolve, sep } = require("node:path");

const persistentRoot = join(realpathSync(resolve(__dirname, "..")), ".local", "desktop-test-user-data");
const temporaryPrefix = "skiff-desktop-test-";
const validName = /^[a-z0-9][a-z0-9-]*$/;

function canonicalPath(path) {
  try {
    return realpathSync(path);
  } catch (error) {
    if (error.code !== "ENOENT" || dirname(path) === path) throw error;
    return join(canonicalPath(dirname(path)), basename(path));
  }
}

function contains(parent, child) {
  const normalize = (path) => process.platform === "linux" ? path : path.toLowerCase();
  const difference = relative(normalize(parent), normalize(child));
  return difference === "" || (difference !== ".." && !difference.startsWith(".." + sep) && !isAbsolute(difference));
}

function assertOutsideApplicationData(path, { allowAncestor = false } = {}) {
  assert.ok(isAbsolute(path), "Test userData must be an absolute path");
  const protectedRoots = [
    join(homedir(), "Library", "Application Support"),
    join(homedir(), ".config"),
    join(homedir(), "AppData", "Roaming"),
    process.env.APPDATA,
    process.env.XDG_CONFIG_HOME,
  ].filter(Boolean).map(path => resolve(path));
  for (const candidate of [resolve(path), canonicalPath(path)]) {
    assert.ok(!candidate.split(sep).some(part => part.toLowerCase() === "application support"),
      "Test userData must be outside Application Support: " + candidate);
    for (const root of protectedRoots) {
      for (const protectedPath of [root, canonicalPath(root)]) {
        assert.ok(!contains(protectedPath, candidate) && (allowAncestor || !contains(candidate, protectedPath)),
          "Test userData must not overlap application data: " + candidate);
      }
    }
  }
}

function temporaryRoot() {
  assertOutsideApplicationData(tmpdir(), { allowAncestor: true });
  return realpathSync(tmpdir());
}

// Only accept paths owned by this harness, not arbitrary --user-data-dir values.
// Resolve symlinks before writing or cleaning anything.
function assertIsolatedDesktopUserData(userData) {
  assertOutsideApplicationData(userData);
  const path = resolve(userData);
  assert.equal(canonicalPath(path), path, "Test userData must not follow symlinks");
  const name = basename(path);
  const persistent = dirname(path) === persistentRoot && validName.test(name);
  assert.ok(persistent || (dirname(path) === temporaryRoot() && name.startsWith(temporaryPrefix)),
    "Expected a dedicated desktop test userData: " + path);
  return path;
}

/**
 * mode: "persistent" for reusable signed-in business acceptance; "temporary"
 * for fixture/negative/logout tests. Use distinct names for parallel audits.
 * Never copy a real application profile into either directory.
 *
 * const profile = resolveDesktopTestUserData({ mode: "persistent" });
 * // Launch Electron with args: ["--user-data-dir=" + profile.userData].
 * // Await assertDesktopUserData(electron, profile.userData), then
 * // ensureSignedInOrSkipLogin(page, { login: loginWithTestAccount, onSignedIn: audit });
 * // Finally close Electron before calling profile.cleanup().
 */
function resolveDesktopTestUserData({ mode = "temporary", name = "acceptance" } = {}) {
  assert.ok(mode === "persistent" || mode === "temporary", "Invalid test profile mode");
  if (mode === "persistent") {
    assert.match(name, validName, "Invalid persistent profile name");
    const userData = assertIsolatedDesktopUserData(join(persistentRoot, name));
    mkdirSync(userData, { recursive: true, mode: 0o700 });
    return { userData, cleanup() {} };
  }
  const userData = mkdtempSync(join(temporaryRoot(), temporaryPrefix));
  assertIsolatedDesktopUserData(userData);
  let cleaned = false;
  return {
    userData,
    cleanup() {
      if (cleaned) return;
      rmSync(assertIsolatedDesktopUserData(userData), { recursive: true, force: true });
      cleaned = true;
    },
  };
}

// Check the actual running Electron paths, not just its command-line flag.
async function assertDesktopUserData(electron, userData) {
  const expected = assertIsolatedDesktopUserData(userData);
  const paths = await electron.evaluate(async ({ app }) => {
    await app.whenReady();
    return { userData: app.getPath("userData"), sessionData: app.getPath("sessionData") };
  });
  assert.equal(realpathSync(paths.userData), expected, "Electron must use the isolated test profile");
  assertOutsideApplicationData(paths.sessionData);
  const sessionData = realpathSync(paths.sessionData);
  // Signed/non-macOS sessions are inside userData. Unsigned macOS development
  // uses its own fresh skiff-desktop-session-* directory from the main process.
  assert.ok(contains(expected, sessionData) ||
    (dirname(sessionData) === temporaryRoot() && basename(sessionData).startsWith("skiff-desktop-session-")),
    "Electron must use isolated sessionData");
}

const selectors = {
  signedIn: '.app-shell, [data-auth-state="signed-in"]',
  signedOut: '.login-screen, [data-auth-state="signed-out"]',
};

async function waitForAuthState(page, expected, timeout) {
  // The renderer initializes desktop.authSession() before mounting. Wait for
  // an unambiguous visible view instead of mistaking startup/restore for logout.
  // The UI also works in offline preview, which has no real auth token.
  const handle = await page.waitForFunction(({ selectors, expected }) => {
    const visible = (selector) => [...document.querySelectorAll(selector)].some(node => {
      const { width, height } = node.getBoundingClientRect();
      return width > 0 && height > 0 && getComputedStyle(node).visibility === "visible";
    });
    const signedIn = visible(selectors.signedIn);
    const signedOut = visible(selectors.signedOut);
    if (signedIn === signedOut) return false;
    const state = signedIn ? "signed-in" : "signed-out";
    return !expected || state === expected ? state : false;
  }, { selectors, expected }, { timeout });
  try {
    return await handle.jsonValue();
  } finally {
    await handle.dispose();
  }
}

function detectDesktopAuthState(page, { timeout = 30_000 } = {}) {
  return waitForAuthState(page, undefined, timeout);
}

/** Call login(page) only on the login screen, then run onSignedIn(page). */
async function ensureSignedInOrSkipLogin(page, { login, onSignedIn, timeout = 30_000 } = {}) {
  const state = await detectDesktopAuthState(page, { timeout });
  if (state === "signed-out") {
    assert.equal(typeof login, "function", "Test profile is signed out; a login callback is required");
    await login(page);
    await waitForAuthState(page, "signed-in", timeout);
  }
  return onSignedIn ? onSignedIn(page) : "signed-in";
}

module.exports = {
  resolveDesktopTestUserData,
  assertIsolatedDesktopUserData,
  assertDesktopUserData,
  detectDesktopAuthState,
  ensureSignedInOrSkipLogin,
};
