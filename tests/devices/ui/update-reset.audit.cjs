// Start VITE_MODE=preview Vite, set SKIFF_QA_URL and NODE_PATH for Playwright.
// python3 tests/run.py ui/devices/update-reset.audit.cjs
// Select DEVICE_CASE=chrome-light, mobile-dark, narrow-light, electron-dark, etc. Use all only for a release sweep.
if (process.versions.electron) {
  // Renderer only. Never load the real main process, preload, updater or local runner.
  const {app, BrowserWindow} = require("electron");
  app.whenReady().then(() => {
    const window = new BrowserWindow({show:false, width:1240, height:880, frame:false});
    window.loadURL("about:blank");
  });
  return;
}

const assert = require("node:assert/strict");
const {join} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = new URL(process.env.SKIFF_QA_URL || process.env.SKIFF_WEB_URL);
assert.equal(url.hostname, "127.0.0.1");
assert.equal(url.href, url.origin + "/");

function preferences({theme,lang,desktop}) {
  localStorage.setItem("skiff.theme",theme);
  localStorage.setItem("skiff.language",lang);
  const update = {status:"available",beta:false,release:{channel:"stable",id:"r12",label:"3.4.7 (12)",notes:"",forced:false}};
  const listeners = new Set();
  window.installs = [];
  if (desktop) window.skiffDesktop = {
    checkUpdate:async()=>{},updateState:async()=>update, onUpdate:f=>{listeners.add(f);return ()=>listeners.delete(f);},
    installUpdate:async id=>{window.installs.push(id);},
    setBetaUpdates:async beta=>{update.beta=beta;listeners.forEach(f=>f({...update}));},
    isDesktop:true, hostname:"Studio 24", appVersion:"3.4.5",
    windowChrome:{platform:"darwin",immersive:true,titleBarHeight:44,controlsSide:"left",insetLeft:80,insetRight:0},
    runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),
    serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
    readAvatarCache:async()=>null,writeAvatarCache:async()=>true
  };
}

async function prepare({lang,desktop,managed,countOnly}) {
  const {api} = await import("/src/api/index.ts");
  if (api.mode !== "preview") throw Error("Requires VITE_MODE=preview");
  const {previewSeed} = await import("/src/api/seed.ts");
  const key = "skiff.preview.v2";
  const state = previewSeed(lang);
  const device = s => s.nodes.find(n=>n.node_id==="node-mac");
  const node = device(state);
  node.name = "Studio 24";
  node.local = desktop;
  node.accepting_work = true;
  node.default_worker_engine = null;
  Object.assign(node.node_update,{client_version:"3.4.5",recommended_version:"3.4.7"});
  Object.assign(node.agents.find(a=>a.kind==="codex"),{ready:true,runnable:true,auth_status:"authenticated"});
  const probe = node.agent_probes.find(p=>p.engine==="codex");
  probe.version = "2.7.4";
  if (managed) Object.assign(probe,{managed:true,status:"update_available",latest_version:"2.8.0"});
  const {fixtureHosts} = await import("/src/hostFixture.ts");
  api.hosts = fixtureHosts(state);
  localStorage.setItem(key,JSON.stringify(state));

  const {subscribe,resetCredits,consumeResetCredit,triggerNodeUpdate} = api;
  const calls = window.calls = {reads:0,uses:[],updates:[]};
  api.resetCredits = async (...args) => {
    calls.reads++;
    const data = await resetCredits(...args);
    if (window.timeout) {
      data.available_count = 0;
      data.credits.forEach(c=>{ c.expires_at = 1; });
    }
    return countOnly ? {...data,credits:null} : data;
  };
  api.consumeResetCredit = async (...args) => {
    calls.uses.push(args);
    if (window.timeout) throw Error("CODEX_RESET_TIMEOUT");
    return consumeResetCredit(...args);
  };
  api.triggerNodeUpdate = (...args) => { calls.updates.push(args); return triggerNodeUpdate(...args); };
  api.subscribe = (user,signal,notify,...rest) => {
    window.deviceEvent = (status,result) => {
      const snapshot = JSON.parse(localStorage.getItem(key));
      const n = device(snapshot);
      n.update_status = status;
      n.node_update.result = result;
      localStorage.setItem(key,JSON.stringify(snapshot));
      notify({type:"node.updated",user_id:user,resource_type:"node",resource_id:n.node_id,payload:{},
        event_id:crypto.randomUUID(),occurred_at:new Date().toISOString()});
    };
    return subscribe(user,signal,notify,...rest);
  };
  await import("/src/main.tsx?device-audit");
}

async function check(page, platform, theme) {
  const desktop = platform==="electron", mobile = platform==="mobile" || platform==="narrow";
  const managed = desktop || theme==="dark", lang = theme==="light"?"zh":"en";
  const countOnly = platform==="mobile" && theme==="light";
  const t = (zh,en) => lang==="zh"?zh:en;
  const label = platform+"-"+theme;
  const errors = [];
  page.on("pageerror", e=>errors.push(e.message));
  page.setDefaultTimeout(7000);
  await page.emulateMedia({colorScheme:theme,reducedMotion:"reduce"});
  // Prevent Vite from reloading a confirmation when another test file changes.
  await page.routeWebSocket("**/*",()=>{});
  // Delay mounting until the preview fixture and request counters are in place.
  await page.route("**/*", route=>{
    const request = new URL(route.request().url());
    if (request.origin!==url.origin || /^\/(api|identity-api|oauth2|login|notifications|push|ws)\b/.test(request.pathname)) return route.abort();
    if (request.pathname==="/src/main.tsx" && !request.searchParams.has("device-audit")) return route.fulfill({contentType:"text/javascript",body:""});
    return route.continue();
  });
  await page.addInitScript(preferences,{theme,lang,desktop});
  await page.goto(url.href);
  await page.evaluate(prepare,{lang,desktop,managed,countOnly});
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  const shot = async (step,surface)=>{
    await page.mouse.move(1,1);
    const path = join(process.env.SKIFF_QA_DIR,label,step+".png");
    if (desktop || process.env.DEVICE_CASE==="all" || ["cards","confirm"].includes(step))
      await page.screenshot({path,animations:"disabled",scale:"css"});
    assert.ok(await surface.evaluate(el=>{
      const b=el.getBoundingClientRect();
      return b.x>=0 && b.y>=0 && b.right<=innerWidth+1 && b.bottom<=innerHeight+1 && el.scrollWidth<=el.clientWidth+1;
    }),label+" "+step+" out of bounds");
  };
  const menu = page.locator(".agent-menu");
  const dialog = page.locator("dialog[open]").last();
  const button = (scope,name)=>scope.getByRole("button",{name,exact:true});
  if (!mobile) {
    await page.locator(".account-button").click();
    await button(page.locator(".account-options"),t("设置","Settings")).click();
    const settings = page.locator(".settings-dialog");
    await settings.waitFor();
    assert.doesNotMatch(await settings.innerText(),/自动更新|automatic updates/i);
    await shot("settings",settings);
    await settings.locator('[data-detail="updates"]').click();
    await settings.locator(".updates").waitFor();
    if (desktop) {
      const beta = settings.getByRole("switch",{name:t("接收 Beta 版更新","Receive Beta Updates")});
      await beta.click();
      assert.equal(await beta.getAttribute("aria-checked"),"true");
    }

    assert.doesNotMatch(await settings.innerText(),/自动更新|automatic updates/i);
    const install = t("更新并重启","Update and restart");
    if (desktop) {
      assert.deepEqual(await page.evaluate(()=>window.installs),[]);
      await shot("updates",settings);
      await button(settings,install).click();
      assert.deepEqual(await page.evaluate(()=>window.installs),["r12"]);
    } else assert.equal(await button(settings,install).count(),0);
    await page.keyboard.press("Escape");
    await settings.locator('[data-detail="updates"]').waitFor();
    await page.keyboard.press("Escape");
    await settings.waitFor({state:"hidden"});
    if (desktop) {
      await button(page,t("通知中心","Notifications")).click();
      const center = page.locator(".notification-center");
      await center.getByText(/3\.4\.7/).click();
      await shot("notification",center);
      await button(center,install).click();
      assert.deepEqual(await page.evaluate(()=>window.installs),["r12","r12"]);
      await page.keyboard.press("Escape");
    }
  }
  await button(page.locator(mobile?".mobile-nav":".rail"),t("设备","Devices")).click();
  await page.locator(".device-node-card").filter({hasText:"Studio 24"}).click();
  const detail = page.locator(".node-detail-main");
  const more = detail.locator(".agent-more[aria-label^=Codex]");
  await more.waitFor();
  const actions = detail.locator(".node-title-actions");
  const deviceMenu = button(actions,t("设备更多操作","More device actions"));
  if (desktop) {
    await page.locator(".workspace-titlebar").waitFor();
    await deviceMenu.waitFor();
    assert.equal(await actions.getByRole("switch").count(),0);
  }
  assert.equal(await more.locator(".update-dot").count(),Number(managed));
  assert.equal(await detail.locator(".node-more .update-dot").count(),1);
  for (const dot of await detail.locator(".update-dot").all()) {
    const [r,g,b] = await dot.evaluate(el=>getComputedStyle(el).backgroundColor.match(/\d+/g).map(Number));
    assert.deepEqual([r,g,b],theme==="light"?[94,106,210]:[164,170,255],"update reminder uses rail accent");
  }
  assert.doesNotMatch(await detail.innerText(),/3\.4\.5|2\.7\.4|2\.8\.0|自动更新|automatic updates|xhigh/i);
  await deviceMenu.click();
  await button(menu,t("暂停使用","Pause Use")).waitFor();
  await shot("device",menu);
  await button(menu,t("客户端更新","Client update")).click();
  await dialog.getByText("3.4.5",{exact:false}).waitFor();
  assert.doesNotMatch(await dialog.innerText(),/3\.4\.7/);
  await shot("client",dialog);
  assert.equal(await dialog.getByRole("switch").count(),0);
  assert.deepEqual(await page.evaluate(()=>window.calls.updates),[]);
  assert.equal(await page.locator(".toast").count(),0);
  await button(dialog,t("检查并更新","Check and update")).click();
  await dialog.getByText(/正在检查|检查中|checking/i).first().waitFor();
  assert.deepEqual(await page.evaluate(()=>window.calls.updates),[["node-mac"]]);
  assert.ok(await dialog.locator(".primary").isDisabled());
  await page.evaluate(()=>window.deviceEvent("draining"));
  await dialog.getByText(/引擎待当前任务完成后自动切换|engine will switch automatically/i).first().waitFor();
  await shot("draining",dialog);
  await page.evaluate(()=>window.deviceEvent("installing"));
  await dialog.getByText(/安装|installing/i).first().waitFor();
  await page.evaluate(()=>window.deviceEvent(undefined,"rolled_back"));
  await dialog.getByText(/恢复|回滚|rolled back|restored/i).first().waitFor();
  await shot("rollback",dialog);
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});

  await more.click();
  if (!managed) {
    const setDefault = button(menu,t("设为默认","Set as default"));
    await setDefault.click();
    await detail.locator(".agent-default-pill").waitFor();
    await page.locator(".toast").waitFor({state:"hidden"});
    await more.click();
    assert.equal(await setDefault.count(),0);
  }
  await menu.getByText(/2\.7\.4/).waitFor();
  if (managed) {
    assert.match(await menu.innerText(),/2\.8\.0/);
    assert.match(await menu.locator("button").last().innerText(),/卸载|Uninstall/);
  }
  await shot("agent",menu);
  const view = button(menu,t("查看重置卡","View reset cards"));
  await view.click();
  const use = button(dialog,t("使用重置卡","Use reset card"));
  await use.waitFor();
  const choices = dialog.getByRole("radio");
  assert.equal(await choices.count(),countOnly?0:2);
  if (!countOnly) await choices.nth(1).click();
  assert.match(await dialog.innerText(),/78%/);
  assert.match(await dialog.innerText(),/46%/);
  await shot("cards",dialog);
  assert.deepEqual(await page.evaluate(()=>window.calls),{reads:1,uses:[],updates:[["node-mac"]]});
  await use.click();
  assert.match(await dialog.innerText(),/Studio 24/);
  await shot("confirm",dialog);
  await button(dialog,t("取消","Cancel")).click();
  assert.deepEqual(await page.evaluate(()=>window.calls.uses),[]);
  await use.click();
  await button(dialog,t("确认使用","Confirm")).click();
  const toast = page.locator('.toast[data-tone=success]').filter({hasText:t("Codex 额度已重置","Codex quota reset")});
  await toast.waitFor();
  assert.equal(await dialog.count(),0);
  assert.ok(await detail.isVisible());
  assert.equal((await toast.boundingBox()).y,64);
  await shot("success",toast);
  const uses = await page.evaluate(()=>window.calls.uses);
  assert.equal(uses.length,1);
  assert.deepEqual(uses[0].slice(0,3),["node-mac","agent-mac-codex",countOnly?null:"preview-card-2"]);
  assert.ok(uses[0][3]);
  const quota = await page.evaluate(()=>{
    const snapshot = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const [receipt] = Object.values(snapshot.reset_attempts);
    return receipt.quota.windows.map(w=>(100-w.used_percent)+"%");
  });
  const codex = detail.locator(".agent-compact-row").filter({has:page.locator(".agent-more[aria-label^=Codex]")});
  assert.deepEqual(await codex.locator(".quota-percent").allTextContents(),quota);
  if (label==="mobile-dark") {
    await toast.locator(".toast-close").click();
    await more.click();
    await view.click();
    await use.click();
    const reads = await page.evaluate(()=>{ window.timeout=true; return window.calls.reads; });
    await button(dialog,"Confirm").click();
    await dialog.getByText(/Result unknown/).waitFor();
    await shot("unknown",dialog);
    await button(dialog,"Check again").click();
    await dialog.getByText("Expired").first().waitFor();
    assert.ok(await use.isDisabled());
    assert.deepEqual(await page.evaluate(()=>[window.calls.reads,window.calls.uses.length]),[reads+1,2]);
    await shot("expired",dialog);
  }
  assert.deepEqual(errors,[]);
  console.log("PASS",label,managed?"managed":"ordinary");
}

(async()=>{
  const {selectCases} = require("../../shared/browser.cjs");
  const cases = [];
  for (const platform of ["chrome","mobile","narrow","electron"])
    for (const theme of ["light","dark"]) cases.push([platform,theme]);
  const selected = selectCases(cases,undefined,process.env.DEVICE_CASE ?? "","DEVICE_CASE");
  for (const group of ["chrome","narrow","electron"]) {
    const rows = selected.filter(([platform]) => (platform==="mobile" ? "chrome" : platform)===group);
    if (!rows.length) continue;
    const desktop = group==="electron";
    const browser = desktop ? null : await chromium.launch({channel:"chrome",
      args:group==="narrow"?["--blink-settings=minimumFontSize=17,minimumLogicalFontSize=17"]:[]});
    try {
      for (const [platform,theme] of rows) {
        const width = {chrome:1280,mobile:390,narrow:320}[platform];
        const profile = desktop && resolveDesktopTestUserData();
        let app, page;
        try {
          if (desktop) {
            app = await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
              args:[__filename,"--user-data-dir="+profile.userData,"--use-mock-keychain","--disable-background-networking"]});
            await assertDesktopUserData(app,profile.userData);
            page = await app.firstWindow();
          } else page = await browser.newPage({viewport:{width,height:width===320?568:844},hasTouch:width<768,isMobile:width<768});
          await check(page,platform,theme);
        } finally {
          if (profile) { try { await app?.close(); } finally { profile.cleanup(); } }
          else await page?.close();
        }
      }
    } finally { await browser?.close(); }
  }
})().catch(e=>{ console.error(e); process.exitCode=1; });
