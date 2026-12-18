// Real main + sandboxed preload, a local HTTP token endpoint, and synthetic
// node-runner probe output. Never use the regular profile or real credentials.
const { app, net, powerMonitor } = require("electron");
const assert = require("node:assert/strict");
const childProcess = require("node:child_process");
const { writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { assertIsolatedDesktopUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const { AppUpdater } = require("../dist/app-updater");
const checkUpdate = AppUpdater.prototype.check;
let checks = 0;
AppUpdater.prototype.check = function () { checks++; return checkUpdate.call(this); };
const authPrototype=require("../dist/auth-session").AuthSessionStore.prototype;

const profile = process.argv.find(arg => arg.startsWith("--user-data-dir="))?.slice("--user-data-dir=".length);
assertIsolatedDesktopUserData(profile);
writeFileSync(join(profile, "runner-settings.json"), JSON.stringify({
  node_id: "fixture-node", agents: [{ kind: "codex", enabled: true }], allowed_repos: [],
}));

const codexPath = join(profile, "codex");
const probes = [{
  engine: "codex", label: "Codex", found: true, runnable: true,
  available: true, status: "ready", version: "fixture 1.0", path: codexPath, command: "codex",
  models: [{ id: "fixture-model", thinking: ["low", "high"] }],
  default_model: "fixture-model", default_thinking: "high",
}, {
  engine: "claude", label: "Claude Code", found: true, runnable: false,
  available: false, status: "unavailable", version: "fixture 2.0", path: join(profile, "claude"),
  command: join(profile, "claude"), models: [], default_model: "", default_thinking: "off",
}];
const originalExecFile = childProcess.execFile;
childProcess.execFile = (file, args, options, callback) => {
  if (file !== process.env.SKIFF_RUNNER_BINARY) return originalExecFile(file, args, options, callback);
  assert.deepEqual(args, ["-probe-agents"]);
  callback(null, JSON.stringify(probes), "");
};

async function check(window) {
  await assertDesktopUserData({ evaluate: fn => fn({ app }) }, profile);
  const execute = script => window.webContents.executeJavaScript(script);
  const invoke = (method, ...args) => execute(`window.skiffDesktop.${method}(${args.map(arg => JSON.stringify(arg)).join(",")})`);
  if (["darwin", "win32"].includes(process.platform)) {
    assert.equal(checks, 1, "checks before login without a renderer subscription");
    assert.equal(await execute('fetch("/api/obsolete").then(r => r.status)'), 426);
    assert.equal((await invoke("updateState")).required, true);
  }
  assert.equal(await invoke("accountAuthToken"), null);
  assert.deepEqual(await invoke("authState"),{status:"signed_out",session:null});
  assert.deepEqual(await invoke("retryAuthRestore"),{status:"signed_out",session:null});
  await execute(`window.nextAuthState=new Promise(resolve=>{const unsubscribe=window.skiffDesktop.onAuthState(value=>{unsubscribe();resolve(value);});});true;`);
  const settings = await invoke("serverSettings");
  const business = {
    token: "business-0", refreshToken: "refresh-0", email: "fixture@test",
    expiresAt: Date.now() + 900000, gateway: settings.baseUrl, clientId: settings.clientId,loginId:"fixture-login",
  };
  await invoke("storeAuthSession", business);
  const { refreshToken: _, ...publicBusiness } = business;
  const authenticated=await invoke("authState");
  assert.equal(authenticated.status,"authenticated");
  assert.deepEqual(authenticated.session,publicBusiness);
  assert.equal(authenticated.email,business.email);
  for(const key of ["gateway","clientId","loginId"])assert.equal(authenticated[key],business[key]);
  assert.equal(Object.hasOwn(authenticated,"refreshToken"),false);
  assert.deepEqual(await execute("window.nextAuthState"),authenticated);
  assert.deepEqual(await invoke("retryAuthRestore"),authenticated);
  const account = await invoke("accountAuthToken");
  assert.equal(account.token, "account-1");
  assert.ok(account.expiresAt > Date.now() + 60_000);
  assert.deepEqual(await invoke("accountAuthToken"), account);
  const renewed = await invoke("accountAuthToken", account.token);
  assert.equal(renewed.token, "account-2");
  assert.deepEqual(await execute(`fetch("/identity-api/api/me", {
    credentials: "omit", headers: { Authorization: "Bearer " + ${JSON.stringify(renewed.token)} },
  }).then(response => response.json())`), { name: "Fixture User" });
  assert.deepEqual(await invoke("authSession"), publicBusiness);

  // Chromium's offline signal should fail renewal immediately without hitting
  // the token endpoint or clearing the existing login.
  const online=net.isOnline;
  net.isOnline=()=>false;
  try{
    assert.equal(net.isOnline(),false);
    await assert.rejects(invoke("refreshAuthSession",business.token),/Network offline/);
    assert.deepEqual(await invoke("authState"),authenticated);
  }finally{net.isOnline=online;}

  let wakeRetries=0;
  const retryRestore=authPrototype.retryRestore;
  authPrototype.retryRestore=function(){wakeRetries++;return retryRestore.call(this);};
  powerMonitor.emit("resume");powerMonitor.emit("unlock-screen");
  assert.equal(wakeRetries,0,"already authenticated must not renew on wake");

  const rows = await invoke("probeLocalAgents");
  const [{ path: _codexPath, ...codex }, { path: _claudePath, command: _command, ...claude }] = probes;
  assert.deepEqual(rows, [
    { ...codex, alreadyAdded: true },
    { ...claude, alreadyAdded: false },
  ]);
  assert.ok(rows.every(row => !Object.hasOwn(row, "path")));
  assert.ok(!JSON.stringify(rows).includes(profile));

  const trustedURL = window.webContents.getURL();
  await window.loadURL("data:text/html,<title>Untrusted account fixture</title>");
  await assert.rejects(invoke("accountAuthToken"), /Untrusted renderer/);
  await assert.rejects(invoke("probeLocalAgents"), /Untrusted renderer/);
  await assert.rejects(invoke("authState"), /Untrusted renderer/);
  await assert.rejects(invoke("retryAuthRestore"), /Untrusted renderer/);
  await window.loadURL(trustedURL);
  await execute(`window.nextAuthState=new Promise(resolve=>{const unsubscribe=window.skiffDesktop.onAuthState(value=>{unsubscribe();resolve(value);});});true;`);
  await invoke("clearAuthSession");
  assert.equal(await invoke("accountAuthToken"), null);
  assert.equal(await invoke("authSession"), null);
  assert.deepEqual(await invoke("authState"),{status:"signed_out",session:null});
  assert.deepEqual(await execute("window.nextAuthState"),{status:"signed_out",session:null});
  powerMonitor.emit("resume");powerMonitor.emit("unlock-screen");
  assert.equal(wakeRetries,0,"signed out must not renew on wake");

  // Simulate the store waiting on a persisted credential; macOS ad-hoc builds
  // deliberately use a temporary session, so no real keychain is involved.
  authPrototype.authState=()=>({status:"restoring",session:null});
  let finishRetry;
  authPrototype.retryRestore=()=>{wakeRetries++;return new Promise(resolve=>{finishRetry=resolve;});};
  powerMonitor.emit("resume");
  assert.equal(wakeRetries,1,"resume immediately triggers login recovery");
  powerMonitor.emit("unlock-screen");
  assert.equal(wakeRetries,1,"simultaneous wake events share recovery");
  finishRetry({status:"restoring",session:null});
  await new Promise(resolve=>setImmediate(resolve));
  powerMonitor.emit("unlock-screen");
  assert.equal(wakeRetries,2,"unlock independently triggers recovery");
  finishRetry({status:"restoring",session:null});
  await new Promise(resolve=>setImmediate(resolve));
  const wakeListeners=["resume","unlock-screen"].map(event=>{
    const listener=powerMonitor.listeners(event).find(fn=>fn.name==="recoverAuthOnWake");
    assert.ok(listener);return [event,listener];
  });
  app.on("before-quit",()=>{
    powerMonitor.emit("resume");powerMonitor.emit("unlock-screen");
    assert.equal(wakeRetries,2,"wake events during shutdown must not renew");
  });
  app.on("quit",()=>{
    for(const [event,listener] of wakeListeners)assert.equal(powerMonitor.listeners(event).includes(listener),false);
  });
}

app.once("browser-window-created", (_event, window) => {
  window.webContents.once("did-finish-load", () => {
    check(window).then(() => app.quit(), error => {
      console.error(error);
      app.exit(1);
    });
  });
});
require("../dist/main");
