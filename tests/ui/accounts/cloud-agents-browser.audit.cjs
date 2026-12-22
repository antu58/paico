// VITE_MODE=preview on loopback. SKIFF_QA_URL and SKIFF_QA_DIR required.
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
  if (desktop) window.skiffDesktop = {
    isDesktop:true, hostname:"Studio 24", appVersion:"3.4.5",
    windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
    runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),
    serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"system",proxyUrl:""}),
    readAvatarCache:async()=>null,writeAvatarCache:async()=>true
  };
}

const out=process.env.SKIFF_QA_DIR;
require("node:fs").mkdirSync(out,{recursive:true});

async function check(page,platform,theme) {
  const desktop=platform==="electron", mobile=platform==="mobile"||platform==="narrow";
  const lang=theme==="dark"?"en":"zh", t=(zh,en)=>lang==="zh"?zh:en;
  const errors=[];
  page.on("pageerror",e=>errors.push(e.message));
  page.setDefaultTimeout(8000);
  await page.emulateMedia({colorScheme:theme,reducedMotion:"reduce"});
  await page.routeWebSocket("**/*",()=>{});
  await page.route("**/*",route=>{
    const u=new URL(route.request().url());
    if(u.origin!==url.origin || /^\/(api|identity-api|oauth2|login|notifications|push|ws)\b/.test(u.pathname))return route.abort();
    if(u.pathname==="/src/main.tsx" && !u.searchParams.has("cloud-audit"))
      return route.fulfill({contentType:"text/javascript",body:""});
    return route.continue();
  });
  await page.addInitScript(preferences,{theme,lang,desktop});
  await page.goto(url.href+"?previewCloud=pool");
  await page.evaluate(async lang=>{
    const {api}=await import("/src/api/index.ts");
    if(api.mode!=="preview")throw Error("Use isolated preview only");
    const {previewSeed}=await import("/src/api/seed.ts");
    const state=previewSeed(lang);
    state.account.name="Lin";state.account.email="lin@example.test";
    localStorage.setItem("skiff.preview.v2.pool",JSON.stringify(state));
    window.writes=[];
    const save=api.updateExecutionAgent;
    api.updateExecutionAgent=agent=>{window.writes.push({agent});return save(agent);};
    api.updateCloudPreferences=()=>{throw Error("Unexpected legacy write");};
    for(const key of ["triggerNodeUpdate","manageNodeCLI","probeNodeAgents"])
      api[key]=()=>{window.writes.push(key);throw Error(key);};
    await import("/src/main.tsx?cloud-audit");
  },lang);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  const shot=async(step,area)=>{
    await area.waitFor();
    await page.mouse.move(0,0);
    await page.evaluate(()=>document.fonts.ready);
    const label=[platform,theme,lang,step].join("-");
    assert(await area.evaluate(el=>{const r=el.getBoundingClientRect();
      return r.left>=-1 && r.right<=innerWidth+1 && r.bottom<=innerHeight+1 && r.top>=-1 && el.scrollWidth<=el.clientWidth+1;
    }),label+" overflow");
    await page.screenshot({path:join(out,label+".png"),animations:"disabled"});
  };
  const button=(scope,name)=>scope.getByRole("button",{name,exact:true});
  const nav=name=>button(page.locator(mobile?".mobile-nav":".rail"),name).click();
  await nav(t("设备","Devices"));
  const first=page.locator(".device-row:visible").first();
  assert.match(await first.innerText(),/云电脑|Cloud Computer/);
  assert.match(await first.innerText(),/GB/);
  assert.equal(await first.locator(".status-dot,.node-quick").count(),0);
  if(mobile)await shot("list",first);
  await first.locator("button").click();
  const detail=page.locator(".cloud-computer");
  const model=detail.locator(".cloud-agent-edit").first();
  await model.filter({hasText:"gemini-fast"}).waitFor();
  assert.match(await model.innerText(),/Google/);
  assert.match(await model.innerText(),/不可调节|Not adjustable/);
  assert.deepEqual(await detail.locator(".section-heading h3").allTextContents(),lang==="zh"?["个人云空间","智能体","第三方工具"]:["Personal Cloud Space","Agents","Third-Party Tools"]);
  assert.equal(await detail.locator(".storage-legend span").count(),4);
  assert.equal(await detail.locator(".node-more,.node-add-agent,.agent-compact-row,.managed-cli,.quota-track,.working-folders").count(),0);
  assert.match(await detail.innerText(),/GitHub/);
  assert.doesNotMatch(await detail.innerText(),/MCP|派派引擎|Pai Engine|对话模型|Chat model/i);
  await shot("detail",detail);
  const capacity=detail.locator(".cloud-storage");
  assert.equal(await capacity.locator("button,a,[role=button],svg").count(),0);
  assert.notEqual(await capacity.locator(".storage-used").evaluate(el=>getComputedStyle(el).cursor),"pointer");
  await capacity.locator(".storage-used").click();
  assert.equal(await page.locator("dialog[open]").count(),0);
  if(process.env.CLOUD_STORAGE_ONLY==="1"){
    assert.deepEqual(await page.evaluate(()=>window.writes),[]);
    assert.deepEqual(errors,[]);
    console.log("PASS storage",platform,theme,lang);
    return;
  }
  await model.click();
  const picker=page.locator(".user-model");
  await button(picker,"gemini-pro").click();
  await button(picker,t("高","High")).click();
  assert.equal(await picker.locator(".user-source,.user-sources").count(),0);
  assert.equal(await picker.locator(".user-model-levels [aria-pressed=true]").innerText(),t("高","High"));
  assert.doesNotMatch(await picker.innerText(),/取消指定|恢复默认|跟随平台|未指定|自动|Restore default|Follow platform|Unspecified|Automatic/i);
  await shot("picker",picker);
  await picker.locator(".primary").click();
  await picker.waitFor({state:"hidden"});
  await model.filter({hasText:"gemini-pro"}).waitFor();
  await model.click();
  await picker.locator(".user-model-levels [aria-pressed=true]").filter({hasText:t("高","High")}).waitFor();
  await button(picker,t("取消","Cancel")).click();
  await picker.waitFor({state:"hidden"});
  const writes=()=>page.evaluate(()=>window.writes.map(w=>w.agent));
  const firstWrite={account_id:"oauth_google",model:"gemini-pro",thinking:"high"};
  assert.deepEqual(await writes(),[firstWrite]);
  await detail.locator(".agent-help").first().click();
  await shot("help",page.locator(".agent-help-popup"));
  await page.keyboard.press("Escape");
  const toggle=i=>detail.locator(".cloud-agent").getByRole("switch").nth(i).click();
  const confirm=page.locator(".cloud-agent-confirm");
  await toggle(0);
  assert(await confirm.locator(".primary").isDisabled());
  await button(confirm,"OpenAI").click();
  await shot("replacement",confirm);
  await button(confirm,t("取消","Cancel")).click();
  assert.deepEqual(await writes(),[firstWrite]);
  await toggle(0);
  await button(confirm,"OpenAI").click();
  await confirm.locator(".primary").click();
  await detail.locator(".cloud-agent").nth(1).locator("small").waitFor();
  assert.deepEqual((await writes())[1],{account_id:"oauth_google",enabled:false,next_default_id:"oauth_openai-codex"});
  await model.click();
  await button(picker,"gemini-fast").click();
  await picker.locator(".primary").click();
  await model.filter({hasText:"gemini-fast"}).waitFor();
  assert.deepEqual((await writes())[2],{account_id:"oauth_google",model:"gemini-fast"});
  assert.equal(await detail.locator(".cloud-agent").getByRole("switch").first().getAttribute("aria-checked"),"false");
  for(let i=5;i>=3;i--)await toggle(i);
  await toggle(1);
  assert.match(await confirm.innerText(),/Claude/);
  await confirm.locator(".primary").click();
  await toggle(2);
  assert.match(await confirm.innerText(),/新任务|new tasks/);
  await shot("last",confirm);
  await confirm.locator(".primary").click();
  await detail.getByText(/启用一个智能体|Enable an agent/).waitFor();
  assert.equal(await detail.locator(".cloud-agent small").count(),0);
  assert.deepEqual((await writes()).at(-1),{account_id:"oauth_anthropic",enabled:false,confirm_disable_all:true});
  await shot("all-off",detail);
  await toggle(0);
  await model.locator("small").waitFor();
  assert.equal(await detail.locator('.cloud-agent [aria-checked="true"]').count(),1);
  assert.deepEqual((await writes()).at(-1),{account_id:"oauth_google",enabled:true});
  if(mobile) await nav(t("我的","Me"));
  else {
    await page.locator(".account-button").click();
    const menu=page.locator(".account-options");
    assert.doesNotMatch(await menu.innerText(),/MCP|派派引擎|Pai Engine/);
    await button(menu,t("设置","Settings")).click();
  }
  const settings=page.locator(mobile?".profile-page":".settings-dialog");
  assert.doesNotMatch(await settings.innerText(),/派派引擎|Pai Engine|时区|Time zone|对话模型|Chat model/i);
  await shot("settings",settings);
  if(!mobile)await settings.locator(".modal-title button").click();
  const mcp=button(page,t("MCP 服务","MCP servers"));
  assert.equal(await mcp.count(),1);
  await mcp.click();
  await shot("mcp",page.locator(".mcp-dialog"));
  await page.keyboard.press("Escape");
  if(mobile){
    await page.setViewportSize({width:1150,height:844});
    await page.locator(".rail:visible").waitFor();
    await page.locator(".profile-link").filter({hasText:"MCP"}).waitFor({state:"hidden"});
    assert.equal(await mcp.count(),1);
  }
  if ((platform==="mobile" || platform==="chrome") && theme==="light") {
    if(mobile) await page.setViewportSize({width:390,height:844});
    await page.reload();
    await page.evaluate(async()=>{
      const key="skiff.preview.v2.pool", state=JSON.parse(localStorage.getItem(key));
      state.nodes=state.nodes.filter(n=>n.type!=="cloud");
      localStorage.setItem(key,JSON.stringify(state));
      await import("/src/main.tsx?cloud-audit");
    });
    await nav("设备");
    await first.waitFor();
    assert.doesNotMatch(await first.innerText(),/云电脑/);
    assert.equal(await detail.count(),0);
    if(mobile) await nav("我的");
    assert.equal(await mcp.count(),1);
    await mcp.click();
    await shot("no-cloud-mcp",page.locator(".mcp-dialog"));
  }
  assert.deepEqual(errors,[]);
  console.log("PASS",platform,theme,lang);
}
async function run(platform,theme) {
  const desktop = platform==="electron";
  const width = {chrome:1280,mobile:390,narrow:320}[platform];
  const profile = desktop && resolveDesktopTestUserData();
  let app;
  try {
    app = desktop ? await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
      args:[__filename,"--user-data-dir="+profile.userData]}) : await chromium.launch({channel:"chrome",
      args:platform==="narrow"?["--blink-settings=minimumFontSize=17,minimumLogicalFontSize=17"]:[]});
    if (desktop) await assertDesktopUserData(app,profile.userData);
    const page = desktop ? await app.firstWindow() : await app.newPage({
      viewport:{width,height:width===320?568:844},hasTouch:width<768,isMobile:width<768});
    await check(page,platform,theme);
  } finally {
    await app?.close();
    if (profile) profile.cleanup();
  }
}
(async()=>{
  let count=0;
  for (const platform of ["chrome","mobile","narrow","electron"]) for (const theme of ["light","dark"]) {
    if (process.env.DEVICE_CASE && process.env.DEVICE_CASE!==platform+"-"+theme) continue;
    await run(platform,theme);
    count++;
  }
  assert.ok(count,"Unknown DEVICE_CASE");
})().catch(e=>{ console.error(e); process.exitCode=1; });
