// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4372
// npm --prefix apps/desktop run build, then run with Playwright on NODE_PATH.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const { join, resolve } = require("node:path");

const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:4372/");
assert(["localhost","127.0.0.1"].includes(base.hostname));
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, {recursive:true});

async function check(page, surface, theme, lang) {
  const zh = lang === "zh";
  const mobile = surface === "mobile";
  const name = surface + "-" + theme;
  const shot = state => page.screenshot({path:join(out,name+"-"+state+".png"),animations:"disabled"});
  page.setDefaultTimeout(10000);
  const configure=({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
  };
  if (surface==="electron") await page.evaluate(configure,{theme,lang});
  else await page.addInitScript(configure,{theme,lang});
  await page.goto(new URL("?previewCloud=pool", surface==="electron" ? page.url() : base).href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.evaluate(async()=>{
    const entry = performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
    const {api} = await import(entry?.name ?? "/src/api/index.ts");
    if (api.mode !== "preview") throw Error("Expected Preview");
    const list=api.listCloudAgents;
    api.listCloudAgents=async (...args)=>{
      const data=await list(...args);
      return {...data,accounts:data.accounts.filter(a=>a.id==="oauth_google")};
    };
    const models=api.cloudModels;
    window.modelReads=0;
    api.cloudModels=async (id,signal)=>{
      const read=++window.modelReads;
      if(read===1) {
        await new Promise(resolve=>window.failModels=resolve);
        throw Error("Offline");
      }
      if(read===2)return {id,models:[]};
      const result=await models(id,signal);
      return {...result,models:result.models.reverse()};
    };
    const save=api.updateCloudPreferences;
    window.writes=[];
    api.updateCloudPreferences=async value=>{window.writes.push(value);await save(value);};
  });
  const t=(cn,en)=>zh?cn:en;
  await page.locator(mobile?".mobile-nav":".rail").getByRole("button",{name:t("设备","Devices"),exact:true}).click();
  await page.locator(".device-node-card").filter({hasText:t("云电脑","Cloud Computer")}).click();
  const panel=page.locator(".cloud-computer");
  const summary=panel.locator(".cloud-choice");
  await summary.filter({hasText:"gemini-fast"}).waitFor();
  assert.match(await summary.innerText(),/Google/);
  assert.equal(await panel.locator(".cloud-account-row,.cloud-default,.cloud-key,.cloud-login-card").count(),0);
  await shot("defaults");
  const modal=page.locator("dialog.user-model");
  const open=()=>panel.getByRole("button",{name:t("执行模型","Execution model"),exact:true}).click();
  const action=(cn,en)=>modal.getByRole("button",{name:t(cn,en),exact:true});
  const save=async()=>{
    await action("保存","Save").click();
    await modal.waitFor({state:"hidden"});
  };
  await open();
  await modal.locator(".cloud-spinner").waitFor();
  assert(await action("保存","Save").isDisabled());
  assert.equal(await page.evaluate(()=>window.modelReads),1);
  await shot("loading");
  await page.evaluate(()=>window.failModels());
  const retry=action("重试","Retry");
  await retry.waitFor();
  await shot("failed");
  await retry.click();
  await modal.locator(".cloud-error").filter({hasText:t("暂无可用模型","No models available")}).waitFor();
  await shot("empty");
  await retry.click();
  await action("gemini-fast","gemini-fast").waitFor();
  assert(await modal.locator(".user-model-list [aria-pressed=true]").evaluate(el=>{
    const item=el.getBoundingClientRect(),list=el.parentElement.getBoundingClientRect();
    return item.top>=list.top-1 && item.bottom<=list.bottom+1;
  }),"The selected model must be visible in a long directory");
  const search=modal.getByRole("searchbox");
  await search.fill("plain");
  const visible=modal.locator(".user-model-list button");
  assert.deepEqual(await visible.allTextContents(),["gemini-plain"]);
  await visible.click();
  const checked=modal.locator(".user-model-levels [aria-pressed=true]");
  assert.equal(await checked.count(),0);
  assert(await action("保存","Save").isDisabled());
  await shot("menu");
  const low=action("低","Low");
  await low.click();
  await low.click();
  assert.equal(await checked.innerText(),t("低","Low"));
  await save();
  assert.deepEqual(await page.evaluate(()=>window.writes),[{exec:{account_id:"oauth_google",model:"gemini-plain",thinking:"low"}}]);
  await summary.filter({hasText:"gemini-plain"}).waitFor();
  await open();
  await checked.filter({hasText:t("低","Low")}).waitFor();
  await action("gemini-fast","gemini-fast").click();
  await modal.getByText(t("不可调节","Not adjustable"),{exact:true}).waitFor();
  assert.equal(await modal.locator(".user-model-levels button").count(),0);
  await shot("unsupported");
  await save();
  assert.deepEqual(await page.evaluate(()=>window.writes[1]),{exec:{account_id:"oauth_google",model:"gemini-fast"}});
  await summary.filter({hasText:"gemini-fast"}).waitFor();
  const reads=await page.evaluate(()=>window.modelReads);
  await open();
  await modal.locator('.user-model-list [aria-pressed=true]').filter({hasText:"gemini-fast"}).waitFor();
  assert.equal(await page.evaluate(()=>window.modelReads),reads);
  await action("gemini-pro","gemini-pro").click();
  await action("低","Low").click();
  await shot("exec");
  await save();
  assert.deepEqual(await page.evaluate(()=>window.writes[2]),{exec:{account_id:"oauth_google",model:"gemini-pro",thinking:"low"}});
  await summary.filter({hasText:"gemini-pro"}).waitFor();
  console.log(name+": passed");
}

async function run() {
  const browser = await chromium.launch({channel:"chrome",headless:true});
  try {
    for (const surface of ["web","mobile"]) for (const theme of ["light","dark"]) {
      const mobile = surface==="mobile";
      const page = await browser.newPage({viewport:mobile?{width:390,height:920}:{width:1440,height:960},hasTouch:mobile});
      try { await check(page,surface,theme,mobile?"en":"zh"); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }

  const desktop = resolve(__dirname,"../../../apps/desktop");
  const profile=resolveDesktopTestUserData();
  let app;
  try {
    app=await _electron.launch({
      executablePath:require(join(desktop,"node_modules/electron")),
      args:[desktop,"--user-data-dir="+profile.userData],
      env:{...process.env,SKIFF_WEB_URL:base.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},
    });
    await assertDesktopUserData(app,profile.userData);
    const page=await app.firstWindow();
    await page.waitForURL("http://127.0.0.1:*/**");
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1360,900));
    for (const theme of ["light","dark"]) await check(page,"electron",theme,theme==="light"?"zh":"en");
  } finally { if(app)await app.close();profile.cleanup(); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
