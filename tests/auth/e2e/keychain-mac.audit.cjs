// Real signed .app restart/credential audit using only a temporary profile
// and synthetic login data. Requires Playwright (see window-audit).
// python3 tests/run.py security/keychain/keychain-mac.audit.cjs --rebuild
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { createServer } = require("node:http");
const { mkdirSync, readFileSync, renameSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");

async function main() {
  assert.equal(process.platform, "darwin");
  const root = resolve(__dirname, "../../../apps/desktop");
  const bundle = join(root, "dist-app/派派协作.app");
  const executablePath = join(bundle, "Contents/MacOS/Skiff");
  const resources = join(bundle, "Contents/Resources");
  const { loadServerSettings, loadBuildConfig } = require("../../../apps/desktop/dist/server-settings");
  assert.equal(execFileSync("/usr/bin/plutil", ["-extract", "CFBundleIdentifier", "raw", "-o", "-", join(bundle, "Contents/Info.plist")], { encoding: "utf8" }).trim(), loadBuildConfig(true, {}, resources).apple_bundle_id);
  const certificate = JSON.parse(readFileSync(join(bundle, "Contents/Resources/skiff-signing.json"))).certificate;
  assert.match(certificate, /^[a-f0-9]{40}$/i, "audit requires a real signed build");
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const legacyPath = join(profile, "auth-session.enc");
  const signedPath = join(profile, "auth-session-" + certificate.toLowerCase() + ".enc");
  const receiveDir = join(profile, "receive");
  const oldCipher = Buffer.from("synthetic legacy ciphertext");
  const authRequests = [];
  const server = createServer(async (req, res) => {
    res.setHeader("Content-Type", "application/json");
    if (req.url === "/oauth2/token" && req.method === "POST") {
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const form = new URLSearchParams(Buffer.concat(chunks).toString());
      authRequests.push(form.get("refresh_token"));
      res.end(JSON.stringify({ access_token: "fixture-renewed", refresh_token: "fixture-rolling", expires_in: 900 }));
    } else {
      // Do not register or contact a real node; only test the auth refresh.
      res.statusCode = 503;
      res.end("{}");
    }
  });
  await new Promise((done) => server.listen(0, "127.0.0.1", done));
  const gateway = "http://127.0.0.1:" + server.address().port;
  const clientId = "skiff-local-cli";
  const developmentConfig = { baseUrl: gateway, clientId, proxyMode: "system", proxyUrl: "" };
  const config = loadServerSettings(true, {}, resources);
  const retiredConfig = JSON.stringify({ ...developmentConfig, proxyMode: "custom", proxyUrl: "http://127.0.0.1:9" });
  const retiredPath = join(profile, "server-settings.json");
  const fixtureSession = { token: "fixture-access", refreshToken: "fixture-refresh",
    email: "fixture@test.invalid", expiresAt: Date.now() + 900_000, gateway: config.baseUrl, clientId: config.clientId };
  const developmentSession = { ...fixtureSession, gateway, clientId };
  const securityAgents = () => execFileSync("/bin/ps", ["-ax", "-o", "pid=,comm="], { encoding: "utf8" })
    .split("\n").filter((line) => /(?:SecurityAgent|authorizationhost)(?:\s|$)/i.test(line));
  const initialAgents = new Set(securityAgents());
  const newAgents = new Set();
  const monitor = setInterval(() => {
    for (const agent of securityAgents()) if (!initialAgents.has(agent)) newAgents.add(agent);
  }, 250);
  let electron;
  const env = { ...process.env };
  for (const key of ["SKIFF_GATEWAY_URL", "SKIFF_OIDC_CLIENT_ID", "SKIFF_WEB_URL", "SKIFF_RUNNER_BINARY", "ELECTRON_RUN_AS_NODE"])
    delete env[key];
  const launch = async (packaged) => {
    electron = await _electron.launch({
      executablePath: packaged ? executablePath : require("../../../apps/desktop/node_modules/electron"),
      args: [...(packaged ? [] : [root]), "--user-data-dir=" + profile],
      // Even explicit gateway/client environment overrides cannot change a
      // packaged build. The same variables remain available in development.
      env: { ...env, SKIFF_GATEWAY_URL: gateway, SKIFF_OIDC_CLIENT_ID: clientId }, timeout: 20000,
    });
    await assertDesktopUserData(electron, profile);
    const page = await electron.firstWindow();
    await page.waitForFunction(() => Boolean(window.skiffDesktop));
    const details = await electron.evaluate(async ({ app, BrowserWindow, session, nativeTheme }, target) => {
      const window = BrowserWindow.getAllWindows()[0];
      const baseline = session.fromPartition("audit-system-proxy");
      await baseline.setProxy({ mode: "system" });
      return {
        name: app.getName(), userData: app.getPath("userData"),
        sessionData: app.getPath("sessionData"), mock: app.commandLine.hasSwitch("use-mock-keychain"),
        persistentRenderer: window.webContents.session.isPersistent(),
        persistentSSO: session.fromPartition(app.commandLine.hasSwitch("use-mock-keychain") ? "skiff-sso" : "persist:skiff-sso").isPersistent(),
        proxy: await window.webContents.session.resolveProxy(target),
        systemProxy: await baseline.resolveProxy(target),
        themeSource: nativeTheme.themeSource, dark: nativeTheme.shouldUseDarkColors,
        background: window.getBackgroundColor(),
      };
    }, config.baseUrl);
    assert.equal(details.mock, !packaged);
    assert.equal(details.sessionData.includes("signed-sessions"), packaged);
    assert.equal(details.persistentRenderer, packaged);
    assert.equal(details.persistentSSO, packaged);
    assert.deepEqual(await page.evaluate(() => window.skiffDesktop.serverSettings()), packaged ? config : developmentConfig);
    assert.equal(await page.evaluate(() => typeof window.skiffDesktop.saveServerSettings), "undefined");
    assert.equal(readFileSync(retiredPath, "utf8"), retiredConfig);
    assert.equal(details.proxy, details.systemProxy);
    assert.equal(details.themeSource, "system");
    assert.equal(details.background.toLowerCase(), details.dark ? "#08090a" : "#ffffff");
    assert.equal(await page.evaluate(() => window.skiffDesktop.receiveDir()), receiveDir);
    assert.equal((await page.evaluate(() => window.skiffDesktop.runnerStatus())).node_id, "desktop-keychain-fixture");
    return { page, details };
  };
  const close = async () => {
    await electron.close();
    electron = undefined;
  };
  try {
    mkdirSync(receiveDir);
    writeFileSync(legacyPath, oldCipher);
    writeFileSync(retiredPath, retiredConfig);
    writeFileSync(join(profile, "desktop-settings.json"), JSON.stringify({ receiveDir, preventSleep: false }));
    writeFileSync(join(profile, "runner-settings.json"), JSON.stringify({ node_id: "desktop-keychain-fixture", agents: [], allowed_repos: [] }));
    const first = await launch(true);
    assert.equal(await first.page.evaluate(() => window.skiffDesktop.authSession()), null);
    assert.deepEqual(readFileSync(legacyPath), oldCipher);
    assert.equal(await electron.evaluate(({ safeStorage }) => safeStorage.isEncryptionAvailable()), true);
    // Unauthenticated GET proves the signed renderer relay reaches the real
    // public gateway through the system proxy, not the old local server.
    const status = await first.page.evaluate(async () => (await fetch("/api/me")).status);
    assert.equal(status, 401);
    console.log("签名应用连接：", config.baseUrl, first.details.proxy, "GET /api/me", status);
    // Do not let synthetic credentials trigger business API requests to the
    // public gateway. Only the explicit unauthenticated probe above is live.
    await first.page.route("**/*", (route) => route.abort());
    await first.page.evaluate((value) => window.skiffDesktop.storeAuthSession(value), fixtureSession);
    const cipher = readFileSync(signedPath);
    assert.ok(!cipher.includes("fixture-refresh"));
    await close();
    const fixturePath = signedPath + ".audit";
    renameSync(signedPath, fixturePath);
    console.log("签名应用首次启动：独立真实钥匙串加密成功，旧密文未读取/修改。");

    if (process.argv.includes("--rebuild")) {
      execFileSync("npm", ["run", "package:mac"], { cwd: root, stdio: "inherit", env });
      assert.equal(JSON.parse(readFileSync(join(bundle, "Contents/Resources/skiff-signing.json"))).certificate, certificate);
    }
    const second = await launch(true);
    // Delay restoring the signed fixture until the isolated Electron session
    // has a synthetic HTTPS handler. Exercise the real main-process restore
    // and refresh path without submitting test credentials to production.
    await second.page.route("**/*", (route) => route.abort());
    await electron.evaluate(({ BrowserWindow }, target) => {
      const ses = BrowserWindow.getAllWindows()[0].webContents.session;
      globalThis.auditAuthRequests = [];
      ses.protocol.handle("https", async (request) => {
        if (request.url !== target + "/oauth2/token" || request.method !== "POST")
          return new Response("{}", { status: 503 });
        const form = new URLSearchParams(await request.text());
        globalThis.auditAuthRequests.push(form.get("refresh_token"));
        return Response.json({ access_token: "fixture-renewed", refresh_token: "fixture-rolling", expires_in: 900 });
      });
    }, config.baseUrl);
    renameSync(fixturePath, signedPath);
    await second.page.waitForFunction(async () =>
      (await window.skiffDesktop.authSession())?.token === "fixture-renewed", undefined, { timeout: 20000 });
    assert.deepEqual(await electron.evaluate(() => globalThis.auditAuthRequests), ["fixture-refresh"]);
    assert.deepEqual(authRequests, []);
    assert.deepEqual(readFileSync(legacyPath), oldCipher);
    await close();
    console.log("同一证书重启：真实钥匙串解密及刷新成功。");

    const signedCipher = readFileSync(signedPath);
    const development = await launch(false);
    assert.equal(await development.page.evaluate(() => window.skiffDesktop.authSession()), null);
    await development.page.evaluate((value) => window.skiffDesktop.storeAuthSession(value), developmentSession);
    assert.deepEqual(readFileSync(signedPath), signedCipher);
    await close();
    const restartedDev = await launch(false);
    assert.equal(await restartedDev.page.evaluate(() => window.skiffDesktop.authSession()), null);
    assert.notEqual(restartedDev.details.sessionData, development.details.sessionData);
    await close();
    assert.deepEqual(readFileSync(legacyPath), oldCipher);
    console.log("开发态：渲染器/SSO 均使用内存 partition，退出重启后无登录会话。");
    assert.deepEqual([...newAgents], [], "unexpected macOS authorization process");
    console.log("PASS: no new SecurityAgent/authorizationhost process detected");
  } finally {
    clearInterval(monitor);
    if (electron) await close();
    server.close();
    cleanup();
  }
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
