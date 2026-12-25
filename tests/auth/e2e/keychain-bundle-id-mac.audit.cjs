// Real cross-Bundle-ID macOS audit, not a mocked safeStorage test.
// Build with a valid certificate whose Skiff Safe Storage item does not exist:
//   SKIFF_MAC_SIGN_IDENTITY=<unused certificate SHA-1> npm run package:mac
//   python3 tests/run.py security/keychain/keychain-bundle-id-mac.audit.cjs
// Add --observe-only to stop a pending restore sooner (without granting access).
// If macOS displays a prompt, its actual decision is recorded, not automated.
// Requires Playwright. Never reuse or delete an existing Keychain item, modify
// a real profile, grant Keychain access, or change the system Keychain settings.
const assert = require("node:assert/strict");
const { execFileSync, spawn, spawnSync } = require("node:child_process");
const { createHash } = require("node:crypto");
const { once } = require("node:events");
const { existsSync, mkdirSync, readFileSync, readdirSync, renameSync, writeFileSync } = require("node:fs");
const { basename, join, resolve } = require("node:path");
const { _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");

const OLD_ID = "com.skiff.desktop";
const desktop = resolve(__dirname, "../../../apps/desktop");
const source = join(desktop, "dist-app/派派协作.app");
const resources = join(source, "Contents/Resources");
const { loadServerSettings, loadBuildConfig } = require("../../../apps/desktop/dist/server-settings");
const NEW_ID = loadBuildConfig(true, {}, resources).apple_bundle_id;
const config = loadServerSettings(true, {}, resources);
const nodeId = "desktop-cross-id-fixture";
const ssoURL = "https://skiff-cross-id.test.invalid/";
const run = (file, args) => execFileSync(file, args, { encoding: "utf8" }).trim();
const plist = (app) => join(app, "Contents/Info.plist");
const executable = (app) => join(app, "Contents/MacOS/Skiff");
const bundleId = (app) => run("/usr/bin/plutil", ["-extract", "CFBundleIdentifier", "raw", "-o", "-", plist(app)]);
const statHash = (data) => createHash("sha256").update(data).digest("hex");
const helperApps = (app) => {
  const frameworks = join(app, "Contents/Frameworks");
  return readdirSync(frameworks).filter((name) => name.endsWith(".app")).sort().map((name) => join(frameworks, name));
};
const sign = (app, certificate) => run("/usr/bin/codesign", ["--force", "--sign", certificate, "--timestamp=none", app]);
const setBundleId = (app, id) => run("/usr/bin/plutil", ["-replace", "CFBundleIdentifier", "-string", id, plist(app)]);

function verifyBundle(app, id, certificate, prefix) {
  assert.equal(bundleId(app), id);
  assert.equal(run("/usr/bin/plutil", ["-extract", "CFBundleExecutable", "raw", "-o", "-", plist(app)]), "Skiff");
  run("/usr/bin/codesign", ["--verify", "--deep", "--strict", app]);
  const helpers = helperApps(app);
  assert.ok(helpers.length > 0);
  for (const helper of helpers) {
    const kind = /\((.+)\)\.app$/.exec(helper)?.[1];
    assert.equal(bundleId(helper), id + ".helper" + (kind ? "." + kind.toLowerCase() : ""));
  }
  // Compare the actual leaf signing certificate, not only the sealed manifest.
  run("/usr/bin/codesign", ["-d", "--extract-certificates=" + prefix, app]);
  assert.equal(createHash("sha1").update(readFileSync(prefix + "0")).digest("hex"), certificate.toLowerCase());
  const dr = spawnSync("/usr/bin/codesign", ["-d", "-r-", app], { encoding: "utf8" });
  assert.equal(dr.status, 0);
  const requirement = (dr.stderr + dr.stdout).trim();
  assert.ok(requirement.includes(`identifier "${id}"`), requirement);
  console.log("Verified IDs:", [bundleId(app), ...helpers.map(bundleId)]);
  console.log(requirement);
}

async function bounded(promise, label, ms = 20000) {
  let timer;
  try {
    return await Promise.race([promise, new Promise((_, reject) => {
      timer = setTimeout(() => reject(Object.assign(Error(label + " timed out after " + ms + "ms"), { auditTimeout: true })), ms);
    })]);
  } finally { clearTimeout(timer); }
}

async function main() {
  assert.equal(process.platform, "darwin");
  const certificate = JSON.parse(readFileSync(join(source, "Contents/Resources/skiff-signing.json"))).certificate;
  assert.match(certificate, /^[a-f0-9]{40}$/i, "audit requires a real signed build");
  const fingerprint = certificate.toLowerCase();
  const storageName = "Skiff Desktop " + fingerprint;
  const service = storageName + " Safe Storage";
  const account = storageName + " Key";
  const keychainArgs = ["-s", service, "-a", account];
  function hasKeychainItem() {
    // Metadata-only lookup: no -w or -g, and never log secret data.
    const result = spawnSync("/usr/bin/security", ["find-generic-password", ...keychainArgs], { encoding: "utf8" });
    if (result.status === 0) return true;
    assert.match(result.stderr, /The specified item could not be found in the keychain/);
    return false;
  }
  assert.equal(hasKeychainItem(), false, "Use an unused signing certificate; refusing to touch an existing Safe Storage item");

  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const signedPath = join(profile, `auth-session-${fingerprint}.enc`);
  const heldPath = signedPath + ".audit";
  const sessionData = join(profile, "signed-sessions", fingerprint);
  const receiveDir = join(profile, "receive");
  const legacyPath = join(profile, "auth-session.enc");
  const legacyCipher = Buffer.from("synthetic legacy ciphertext");
  const oldApp = join(profile, "old/派派协作.app");
  const newApp = join(profile, "new/派派协作.app");
  const env = { ...process.env };
  for (const key of ["SKIFF_GATEWAY_URL", "SKIFF_OIDC_CLIENT_ID", "SKIFF_WEB_URL", "SKIFF_RUNNER_BINARY", "ELECTRON_RUN_AS_NODE"])
    delete env[key];
  const args = ["--user-data-dir=" + profile];
  const securityAgents = () => run("/bin/ps", ["-ax", "-o", "pid=,comm="])
    .split("\n").filter((line) => /(?:SecurityAgent|authorizationhost)(?:\s|$)/i.test(line));
  const initialAgents = new Set(securityAgents());
  const newAgents = new Set();
  function sampleAgents() {
    for (const agent of securityAgents()) if (!initialAgents.has(agent) && !newAgents.has(agent)) {
      newAgents.add(agent);
      console.log("New macOS authorization process:", agent.trim());
    }
  }
  const monitor = setInterval(sampleAgents, 250);
  // A process launch is a useful signal, but securityd's ACL decision is the
  // authoritative evidence. Restrict the query to this unique temporary path.
  function authorizationEvidence() {
    const result = spawnSync("/usr/bin/log", ["show", "--last", "5m", "--style", "compact", "--predicate",
      `process == "securityd" AND subsystem == "com.apple.securityd" AND category == "kcacl" AND eventMessage CONTAINS[c] "${basename(profile)}"`],
    { encoding: "utf8", timeout: 10000 });
    const lines = (result.stdout || "").split("\n").filter((line) => /displaying keychain prompt|user approved|user denied/i.test(line));
    if (lines.length) console.log("Isolated securityd ACL decisions:\n" + lines.join("\n"));
    else if (result.status !== 0) console.log("securityd decision log unavailable");
    return lines;
  }
  let electron, oldCipher, started = false;
  let phase = "prepare";

  const close = async (force = false) => {
    if (!electron) return;
    const child = electron.process();
    const stopIsolatedProcess = async () => {
      if (child.exitCode === null && child.signalCode === null) {
        const exited = once(child, "exit");
        child.kill("SIGKILL");
        await bounded(exited, "isolated process exit", 5000);
      }
    };
    try {
      // A Keychain prompt can block Electron's main thread. For the
      // unanswered-prompt experiment, stop only our process immediately,
      // without leaving time for a late approval to rotate the fixture.
      if (force) await stopIsolatedProcess();
      await bounded(electron.close(), "Electron close", 5000);
    }
    catch (error) {
      console.log("Closing isolated process:", error.message);
      await stopIsolatedProcess();
    } finally { electron = undefined; }
  };
  const launch = async (app) => {
    electron = await _electron.launch({ executablePath: executable(app), args, env, timeout: 20000 });
    await bounded(assertDesktopUserData(electron, profile), "isolated profile check");
    const page = await electron.firstWindow({ timeout: 20000 });
    await page.waitForFunction(() => Boolean(window.skiffDesktop), undefined, { timeout: 20000 });
    // No synthetic credentials may be sent to the actual gateway or runner.
    await page.route("**/*", (route) => route.abort());
    const details = await bounded(electron.evaluate(({ app, BrowserWindow, session }) => ({
      userData: app.getPath("userData"), sessionData: app.getPath("sessionData"),
      mock: app.commandLine.hasSwitch("use-mock-keychain"),
      rendererPersistent: BrowserWindow.getAllWindows()[0].webContents.session.isPersistent(),
      ssoPersistent: session.fromPartition("persist:skiff-sso").isPersistent(),
    })), "storage details");
    assert.deepEqual(details, { userData: profile, sessionData, mock: false, rendererPersistent: true, ssoPersistent: true });
    assert.deepEqual(await bounded(page.evaluate(() => window.skiffDesktop.serverSettings()), "server settings"), config);
    assert.equal(await bounded(page.evaluate(() => window.skiffDesktop.receiveDir()), "receive settings"), receiveDir);
    assert.equal((await bounded(page.evaluate(() => window.skiffDesktop.powerSettings()), "power settings")).preventSleep, false);
    const runner = await bounded(page.evaluate(() => window.skiffDesktop.runnerStatus()), "node status");
    assert.equal(runner.node_id, nodeId);
    assert.equal(runner.running, false);
    console.log(bundleId(app), "same isolated profile/sessionData; settings, persistent SSO partition, node ID verified");
    return page;
  };
  const verifyLock = async (secondary) => {
    await electron.evaluate(({ app }) => { globalThis.crossIdSecondInstance = 0; app.on("second-instance", () => globalThis.crossIdSecondInstance++); });
    const child = spawn(executable(secondary), args, { env, stdio: "ignore" });
    try {
      const [code, signal] = await bounded(once(child, "exit"), "cross-ID secondary process exit", 10000);
      assert.equal(signal, null);
      assert.equal(code, 0);
      await bounded(electron.evaluate(async () => {
        for (let i = 0; i < 40 && globalThis.crossIdSecondInstance === 0; i++) await new Promise((done) => setTimeout(done, 100));
        return globalThis.crossIdSecondInstance;
      }).then((count) => assert.equal(count, 1)), "cross-ID second-instance event");
      console.log("Single instance: rejected secondary", bundleId(secondary), "and notified isolated primary");
    } finally {
      if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
    }
  };

  try {
    mkdirSync(join(profile, "old"));
    mkdirSync(join(profile, "new"));
    run("/usr/bin/ditto", [source, oldApp]);
    run("/usr/bin/ditto", [source, newApp]);
    // Reproduce the previous bundle exactly: only the main and helper IDs
    // differ, with the same real certificate and all other resources unchanged.
    setBundleId(oldApp, OLD_ID);
    for (const helper of helperApps(oldApp)) {
      assert.ok(bundleId(helper).startsWith(NEW_ID + ".helper"));
      setBundleId(helper, OLD_ID + bundleId(helper).slice(NEW_ID.length));
      sign(helper, certificate);
    }
    sign(oldApp, certificate);
    verifyBundle(oldApp, OLD_ID, certificate, join(profile, "old-cert-"));
    verifyBundle(newApp, NEW_ID, certificate, join(profile, "new-cert-"));
    console.log("Both isolated bundles signed with leaf SHA-1", certificate);
    assert.equal(hasKeychainItem(), false, "Keychain namespace must be empty before old-ID launch");
    started = true;
    mkdirSync(receiveDir);
    writeFileSync(legacyPath, legacyCipher);
    writeFileSync(join(profile, "desktop-settings.json"), JSON.stringify({ receiveDir, preventSleep: false }));
    writeFileSync(join(profile, "runner-settings.json"), JSON.stringify({ node_id: nodeId, agents: [], allowed_repos: [] }));

    phase = "old-ID launch and write";
    const oldPage = await launch(oldApp);
    await verifyLock(newApp);
    assert.equal(await bounded(oldPage.evaluate(() => window.skiffDesktop.authSession()), "empty old profile"), null);
    assert.equal(await bounded(electron.evaluate(({ safeStorage }) => safeStorage.isEncryptionAvailable()), "old-ID keychain availability"), true);
    await bounded(oldPage.evaluate((value) => window.skiffDesktop.storeAuthSession(value), {
      token: "fixture-access", refreshToken: "fixture-refresh", email: "fixture@test.invalid",
      expiresAt: Date.now() + 900000, gateway: config.baseUrl, clientId: config.clientId,
    }), "old-ID synthetic credential write");
    oldCipher = readFileSync(signedPath);
    assert.ok(!oldCipher.includes("fixture-refresh"));
    assert.equal(hasKeychainItem(), true, "old ID must create its real Safe Storage item");
    await bounded(electron.evaluate(async ({ session }, url) => {
      const cookies = session.fromPartition("persist:skiff-sso").cookies;
      await cookies.set({ url, name: "cross-id-audit", value: "synthetic-sso", expirationDate: Date.now() / 1000 + 3600 });
      await cookies.flushStore();
    }, ssoURL), "old-ID SSO cookie write");
    assert.deepEqual(readFileSync(legacyPath), legacyCipher);
    await close();
    assert.deepEqual([...newAgents], [], "unexpected authorization before new-ID launch");
    console.log("Old ID created real encrypted fixture, SHA-256:", statHash(oldCipher));

    // Do not let automatic renderer startup send a fixture refresh token to
    // the real production URL. Reinsert the exact ciphertext after installing
    // an isolated HTTPS handler, as in the existing same-ID audit.
    renameSync(signedPath, heldPath);
    phase = "new-ID launch";
    const newPage = await launch(newApp);
    await verifyLock(oldApp);
    await electron.evaluate(({ BrowserWindow }, target) => {
      const ses = BrowserWindow.getAllWindows()[0].webContents.session;
      globalThis.auditAuthRequests = [];
      ses.protocol.handle("https", async (request) => {
        if (request.url !== target + "/oauth2/token" || request.method !== "POST") return new Response("{}", { status: 503 });
        const form = new URLSearchParams(await request.text());
        globalThis.auditAuthRequests.push(form.get("refresh_token"));
        return Response.json({ access_token: "fixture-renewed", refresh_token: "fixture-rolling", expires_in: 900 });
      });
    }, config.baseUrl);
    renameSync(heldPath, signedPath);
    phase = "new-ID restore";
    const restored = await bounded(newPage.evaluate(() => window.skiffDesktop.authSession()), "new-ID real safeStorage restore",
      process.argv.includes("--observe-only") ? 2500 : 20000);
    const requests = await electron.evaluate(() => globalThis.auditAuthRequests);
    if (restored === null) {
      assert.deepEqual(requests, [], "null must not be mistaken for a successful refresh");
      assert.deepEqual(readFileSync(signedPath), oldCipher, "failed decrypt must not delete/replace ciphertext");
      console.log("OBSERVED: authSession returned null; zero refresh requests; original ciphertext unchanged", statHash(oldCipher));
      console.log("safeStorage.isEncryptionAvailable:", await bounded(electron.evaluate(({ safeStorage }) => safeStorage.isEncryptionAvailable()), "new-ID keychain availability"));
    } else {
      assert.equal(restored.token, "fixture-renewed");
      assert.deepEqual(requests, ["fixture-refresh"]);
      const rollingCipher = readFileSync(signedPath);
      assert.notDeepEqual(rollingCipher, oldCipher);
      assert.ok(!rollingCipher.includes("fixture-rolling"));
      assert.equal(await bounded(electron.evaluate(({ safeStorage }, data) =>
        JSON.parse(safeStorage.decryptString(Buffer.from(data, "base64"))).refreshToken,
      rollingCipher.toString("base64")), "new-ID rolling ciphertext decrypt"), "fixture-rolling");
      console.log("OBSERVED: new ID restored real ciphertext and persisted encrypted rolling refresh token", statHash(rollingCipher));
    }
    phase = "new-ID SSO cookie read";
    const cookies = await bounded(electron.evaluate(async ({ session }, url) =>
      (await session.fromPartition("persist:skiff-sso").cookies.get({ url, name: "cross-id-audit" })).map((cookie) => cookie.value), ssoURL), "new-ID SSO cookie read");
    if (restored !== null) assert.deepEqual(cookies, ["synthetic-sso"]);
    console.log("SSO cookie reused:", cookies.length === 1 && cookies[0] === "synthetic-sso");
    assert.deepEqual(readFileSync(legacyPath), legacyCipher);
    await close();
    sampleAgents();
    const decisions = authorizationEvidence();
    const prompted = decisions.some((line) => line.includes("displaying keychain prompt"));
    console.log("Cross-ID outcome:", restored === null ? "null (cannot reuse login without Keychain access)" :
      prompted || newAgents.size ? "restored, system authorization observed (not seamless)" : "seamless restore; no authorization observed");
  } catch (error) {
    sampleAgents();
    console.error("Audit phase:", phase, error.message);
    if (oldCipher && (phase === "new-ID launch" || phase === "new-ID restore")) {
      const timedOut = error.auditTimeout || /timed out|timeout/i.test(error.message);
      await close(timedOut);
      if (existsSync(heldPath)) renameSync(heldPath, signedPath);
      const decisions = authorizationEvidence();
      assert.deepEqual(readFileSync(signedPath), oldCipher, "blocked restore must preserve original ciphertext");
      console.log("Original ciphertext preserved byte-for-byte:", statHash(oldCipher));
      if ((newAgents.size || decisions.some((line) => line.includes("displaying keychain prompt"))) &&
          timedOut) {
        console.log("OBSERVED: new-ID operation timed out with new macOS authorization process; authorization not granted by this audit. Seamless login NOT established.");
        return;
      }
    }
    throw error;
  } finally {
    clearInterval(monitor);
    try { await close(); }
    finally {
      // The item was absent before this isolated run. Remove only that exact
      // synthesized service/account; never alter ACLs or any existing item.
      try {
        if (started && hasKeychainItem()) {
          run("/usr/bin/security", ["delete-generic-password", ...keychainArgs]);
          assert.equal(hasKeychainItem(), false);
          console.log("Removed only the audit-created Safe Storage item.");
        }
      } finally { cleanup(); }
    }
  }
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
