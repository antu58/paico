// Real Chrome preview and real Electron tray/preload integration. All profiles
// and the fake release service are local and isolated; no real account or package.
const assert = require("node:assert/strict");
const { createServer } = require("node:http");
const { createHash } = require("node:crypto");
const { join, resolve } = require("node:path");
const { mkdirSync, writeFileSync } = require("node:fs");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const previewURL = process.env.SKIFF_AUDIT_URL || "http://127.0.0.1:41877/";
const loginURL = process.env.SKIFF_AUDIT_REMOTE_URL || "http://127.0.0.1:41878/";
const screenshots = process.env.SKIFF_AUDIT_SCREENSHOT_DIR;
const version = require("../package.json").version;
const pageErrors = [];
const observe = page => { page.on("pageerror", error => pageErrors.push(error.message)); return page; };
const id = "a".repeat(32);
const bytes = Buffer.from("fixture package".repeat(100_000));
const kind = process.platform === "darwin" ? "dmg" : process.platform === "win32" ? "exe" : "appimage";
const platform = process.platform === "darwin" ? "macos" : process.platform === "win32" ? "windows" : "linux";
const arch = process.arch;
const artifact = { id, kind, arch, filename: "PaiCo-" + arch + "." + kind, size_bytes: bytes.length,
  sha256: createHash("sha256").update(bytes).digest("hex"), sha512: createHash("sha512").update(bytes).digest("base64"),
  download_url: "/v1/public/apps/skiff/artifacts/" + id + "/download" };
const latest = { release_id: "b".repeat(32), version: "99.0.0", build_number: 2, channel: "stable", platform, arch,
  release_notes: "### 更新内容 / Improvements\n\n- 启动更快 / Faster startup\n- 优化跨端协作 / Smoother collaboration",
  published_at: "2026-12-10T00:00:00Z", artifacts: [artifact] };
const result = (mode, version = "0.1.0") => ({ current_version: version, has_update: mode !== "current",
  force_update: mode === "forced", latest: mode === "current" ? null : latest });
let mode = "current", requests = [];
const server = createServer((req,res) => {
  requests.push({ path: req.url, headers: req.headers });
  const url = new URL(req.url, "http://127.0.0.1");
  if (url.pathname.endsWith("/check")) return res.writeHead(200, {"Content-Type":"application/json"}).end(JSON.stringify(result(mode,url.searchParams.get("current_version"))));
  if (url.pathname.endsWith("/download")) {
    res.writeHead(200, {"Content-Length": bytes.length});
    res.write(bytes.subarray(0,500000));
    setTimeout(() => res.end(bytes.subarray(500000)), 700);
    return;
  }
  res.writeHead(404).end();
});
const dialog = page => page.locator(".desktop-update-modal");
async function capture(page, name) {
  // Wait for the shared modal entrance animation before visual acceptance.
  await page.waitForTimeout(200);
  const box = await dialog(page).boundingBox();
  assert.ok(box, "update modal not visible");
  const size = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
  assert.ok(box.x >= 0 && box.y >= 0 && box.x+box.width <= size.width+1 && box.y+box.height <= size.height+1, JSON.stringify({box,size}));
  if (screenshots) await page.screenshot({path:join(screenshots,name+".png"),animations:"disabled"});
}
async function about(page) {
  await page.keyboard.press("Control+,");
  const settings = page.locator(".settings-dialog");
  await settings.waitFor();
  await settings.getByRole("button",{name:/^(关于|About)$/}).click();
  return settings;
}
async function tray(app, page) {
  await app.evaluate(({BrowserWindow}) => {
    const menu = globalThis.auditMenu;
    const labels = menu.items.filter(i=>i.type !== "separator").map(i=>i.label);
    if (!/^(检查更新|Check for Updates)$/.test(labels[2]) || labels.length !== 4) throw Error(labels.join(","));
    const item = menu.items.find(i=>/^(检查更新|Check for Updates)$/.test(i.label));
    item.click(item,BrowserWindow.getAllWindows()[0],{});
  });
  await dialog(page).waitFor();
  assert.equal(await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].isVisible()),true);
}
async function launchElectron(url, origin) {
  const { userData, cleanup } = resolveDesktopTestUserData();
  const entry = join(userData,"entry.cjs");
  const temp = join(userData, "downloads");
  mkdirSync(temp);
  // Launch a real Electron app package rather than a standalone JS entry
  // (which would report Electron’s framework version instead of PaiCo).
  writeFileSync(join(userData, "package.json"), JSON.stringify({ name: "paico-update-audit", version, build_number: 7, main: "entry.cjs" }));
  writeFileSync(entry, `
    const { app, Tray } = require("electron");
    app.setPath("temp", ${JSON.stringify(temp)});
    const setMenu = Tray.prototype.setContextMenu;
    Tray.prototype.setContextMenu = function(menu) { globalThis.auditMenu = menu; return setMenu.call(this,menu); };
    require(${JSON.stringify(resolve(__dirname,"../dist/main.js"))});
  `);
  let app;
  try {
    app = await _electron.launch({ executablePath:require("electron"), args:[userData,"--user-data-dir="+userData,"--disable-gpu"],
      env:{...process.env,SKIFF_GATEWAY_URL:origin,SKIFF_WEB_URL:url,SKIFF_RUNNER_BINARY:join(userData,"no-runner")},timeout:30000 });
    await assertDesktopUserData(app,userData);
    return {app,page:observe(await app.firstWindow()),cleanup};
  } catch(error) { if(app)await app.close(); cleanup(); throw error; }
}
async function closeElectron(run) { if(run) { try { await run.app.close(); } finally { run.cleanup(); } } }

(async()=>{
  let browser, electron;
  const events=[];
  try {
    await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
    const origin="http://127.0.0.1:"+server.address().port;
    if (screenshots) mkdirSync(screenshots,{recursive:true});
    browser=await chromium.launch({channel:"chrome",headless:true});
    let page=observe(await browser.newPage({viewport:{width:1440,height:900}}));
    await page.goto(previewURL); await page.locator(".app-shell").waitFor();
    assert.equal(await (await about(page)).getByRole("button",{name:/检查更新|Check for Updates/}).count(),0);
    await page.close();
    events.push("Chrome browser About hides native actions");
    for(const [theme,lang,width,height] of [["dark","zh",1440,900],["light","en",820,600],["light","zh",1440,900],["dark","en",820,600]]) {
      page=observe(await browser.newPage({viewport:{width,height}}));
      await page.addInitScript(({theme,lang,available,installer})=>{
        localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
        let progress;
        window.auditAvailable=available;
        window.skiffDesktop={
          isDesktop:true,appVersion:"0.1.0",hostname:"Local",
          serverSettings:async()=>({baseUrl:"http://127.0.0.1:28130",clientId:"local",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),
          checkForUpdates:async()=>window.auditResult || available,
          onUpdateCheckRequested:listener=>{window.auditRequest=listener;return()=>{};},
          onUpdateProgress:listener=>{progress=listener;return()=>{};},
          downloadUpdate:async()=>{
            progress({received:500000,total:installer.size_bytes,percent:Math.floor(500000/installer.size_bytes*100),verifying:false});
            await new Promise(resolve=>{window.auditFinish=resolve;});
            return {filePath:"/tmp/fixture"};
          },
          openDownloadedUpdate:async()=>{},
        };
      },{theme,lang,available:{...result("available"),artifact},installer:artifact});
      await page.goto(previewURL);await page.locator(".app-shell").waitFor();
      const settings=await about(page);
      await settings.getByRole("button",{name:/检查更新|Check for Updates/}).click();
      await dialog(page).getByText(/发现新版本|New version v99/).waitFor();
      await capture(page,"chrome-"+theme+"-"+lang+"-available");
      await dialog(page).getByRole("button",{name:/下载安装包|Download installer/}).click();
      await dialog(page).locator("progress").waitFor();
      if (theme==="dark"&&lang==="zh") await capture(page,"chrome-dark-zh-progress");
      await page.evaluate(()=>window.auditFinish());
      await dialog(page).getByText(/SHA-256/).waitFor();
      if (theme==="light"&&lang==="en") await capture(page,"chrome-light-en-verified");
      await dialog(page).getByRole("button",{name:/^关闭$|^Close$/}).first().click();
      await page.evaluate(()=>{window.auditResult={...window.auditAvailable,force_update:true};window.auditRequest();});
      await dialog(page).waitFor();
      await dialog(page).getByText(/需要更新后|Update required to continue/).waitFor();
      await page.keyboard.press("Escape");
      assert.equal(await dialog(page).isVisible(),true);
      if (theme==="dark"&&lang==="en") await capture(page,"chrome-dark-en-force");
      await page.close();
      events.push("Chrome "+theme+" "+lang+" "+width+"×"+height+": installer, progress, verified, forced modal");
    }
    await browser.close();browser=undefined;
    electron=await launchElectron(previewURL,origin);
    await electron.page.locator(".app-shell").waitFor();
    await electron.app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].hide());
    await tray(electron.app,electron.page);
    await dialog(electron.page).getByText(/已是最新版本|You.re up to date/).waitFor();
    await dialog(electron.page).getByRole("button",{name:/完成|Done/}).click();
    mode="available";
    await tray(electron.app,electron.page);
    await dialog(electron.page).getByRole("button",{name:/下载安装包|Download installer/}).click();
    await dialog(electron.page).locator("progress").waitFor();
    await dialog(electron.page).getByText(/SHA-256/).waitFor();
    await capture(electron.page,"electron-verified");
    await closeElectron(electron);electron=undefined;
    events.push("Electron signed-in preview: hidden window reopens from native tray, current, available and real streamed SHA-256 download");
    mode="current";
    electron=await launchElectron(loginURL,origin);
    await electron.page.locator(".login-screen[data-auth-state=signed-out]").waitFor();
    await electron.app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].hide());
    await tray(electron.app,electron.page);
    await dialog(electron.page).getByText(/已是最新版本|You.re up to date/).waitFor();
    await capture(electron.page,"electron-signed-out-current");
    await dialog(electron.page).getByRole("button",{name:/完成|Done/}).click();
    mode="available";
    await electron.page.locator(".login-update-entry button").click();
    await dialog(electron.page).getByText(/发现新版本|New version v99/).waitFor();
    await capture(electron.page,"electron-signed-out-available");
    await closeElectron(electron);electron=undefined;
    events.push("Electron real signed-out login: tray and login version entry work");
    const releaseRequests = requests.filter(r=>r.path.includes("/release/"));
    assert.ok(releaseRequests.every(r=>!r.headers.authorization&&!r.headers.cookie));
    for (const r of releaseRequests.filter(r=>r.path.includes("/check?"))) {
      const query=new URL(r.path,origin).searchParams;
      assert.equal(query.get("current_version"),version);
      assert.equal(query.get("current_build"),"7");
      assert.equal(query.get("platform"),platform);
      assert.equal(query.get("arch"),arch);
    }
    assert.deepEqual(pageErrors,[]);
    console.log(JSON.stringify({events,releaseRequests:requests.filter(r=>r.path.includes("/release/")).length,screenshots},null,2));
  } finally {
    if(browser)await browser.close();
    await closeElectron(electron);
    server.closeAllConnections(); await new Promise(resolve=>server.close(resolve));
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
