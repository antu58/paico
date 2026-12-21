// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4372
// npm --prefix apps/desktop run build, then run with Playwright on NODE_PATH.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, mkdtempSync, rmSync } = require("node:fs");
const { tmpdir } = require("node:os");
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
  await page.goto(new URL("?previewCloud=personal", surface==="electron" ? page.url() : base).href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.evaluate(async()=>{
    const entry = performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
    const {api} = await import(entry?.name ?? "/src/api/index.ts");
    if (api.mode !== "preview") throw Error("Expected Preview");
    const models=api.cloudModels;
    window.modelReads=0;
    api.cloudModels=async (id,signal)=>{
      const read=++window.modelReads;
      if(read===1) {
        await new Promise(resolve=>window.failModels=resolve);
        throw Error("Offline");
      }
      if(read===2)return {id,models:[]};
      return models(id,signal);
    };
    const save=api.updateCloudPreferences;
    window.writes=[];
    api.updateCloudPreferences=async value=>{window.writes.push(value);await save(value);};
  });
  if (mobile) await page.locator(".mobile-nav").getByRole("button",{name:zh?"我的":"Me",exact:true}).click();
  else await page.locator(".account-button").click();
  await page.locator(".pai-engine-entry:visible").click();
  const panel=page.locator(".cloud-accounts");
  await panel.locator(".cloud-account-row").first().waitFor();
  await shot("accounts");
  assert.equal(await panel.locator(".cloud-account-row").count(),1);
  const modal=page.locator("dialog.cloud-modal");
  await panel.locator(".cloud-default").first().click();
  const model=modal.locator("select").nth(1);
  await model.waitFor();
  assert.equal(await modal.locator("select").first().isDisabled(),true);
  assert.equal(await modal.locator("select").first().inputValue(),"oauth_google");
  assert.equal(await modal.locator(".field").nth(1).locator(".cloud-placeholder").innerText(),"gemini-pro");
  assert(await model.isDisabled());
  assert.equal(await page.evaluate(()=>window.modelReads),1);
  await shot("loading");
  await page.evaluate(()=>window.failModels());
  const retry=modal.getByRole("button",{name:zh?"重试":"Retry"});
  await retry.waitFor();
  await shot("failed");
  await retry.click();
  const refresh=modal.getByRole("button",{name:zh?"刷新":"Refresh"});
  await refresh.waitFor();
  await shot("empty");
  await refresh.click();
  await model.locator("option").first().waitFor({state:"attached"});
  assert.deepEqual(await model.locator("option").allTextContents(),["gemini-pro","gemini-fast"]);
  await model.click();
  await page.waitForFunction(()=>document.querySelector("select:open"));
  await shot("menu");
  await page.keyboard.press("Escape");
  await model.selectOption("gemini-fast");
  assert.equal(await modal.locator("select").count(),3);
  assert(await modal.locator("select").nth(2).isDisabled());
  await shot("unsupported");
  await modal.getByRole("button",{name:zh?"保存":"Save",exact:true}).click();
  await modal.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(()=>window.writes),[{chat:{account_id:"oauth_google",model:"gemini-fast"}}]);
  await panel.locator(".cloud-default").first().click();
  assert.equal(await model.inputValue(),"gemini-fast");
  assert.equal(await page.evaluate(()=>window.modelReads),3);
  await modal.getByRole("button",{name:zh?"取消":"Cancel",exact:true}).click();
  await panel.locator(".cloud-default").nth(1).click();
  assert.equal(await modal.locator("select").first().inputValue(),"oauth_google");
  await modal.locator("select").nth(1).selectOption("gemini-pro");
  await modal.locator("select").nth(2).selectOption("low");
  await shot("exec");
  await modal.getByRole("button",{name:zh?"保存":"Save",exact:true}).click();
  await modal.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(()=>window.writes[1]),{exec:{account_id:"oauth_google",model:"gemini-pro",thinking:"low"}});
  await panel.getByRole("button",{name:zh?"添加 API Key":"Add API key"}).click();
  await modal.locator('input[type=password]').waitFor();
  await shot("key");
  await modal.getByRole("button",{name:zh?"取消":"Cancel",exact:true}).click();
  if(surface==="electron"&&zh){
    for(const [brand,method] of [["ChatGPT","使用设备码"],["ChatGPT","浏览器登录"],["Claude","浏览器登录"],["Claude","复制授权码"],["GitHub Copilot"],["Kimi Code"],["xAI"],["OpenRouter"],["Google"]]){
      await page.goto(new URL("?previewCloud=onboarding",page.url()).href);
      await panel.getByRole("button",{name:"添加账号"}).click();
      await page.evaluate(async browser=>{
        const entry=performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
        const {api}=await import(entry.name);
        if(api.mode!=="preview")throw Error("Expected preview");
        const submit=api.submitCloudLogin;
        api.submitCloudLogin=async(...args)=>{
          await new Promise(resolve=>window.allowSubmit=resolve);
          return submit(...args);
        };
        const start=api.startCloudLogin;
        api.startCloudLogin=async(...args)=>{
          if(browser&&args[1]==="device_code")return start(...args);
          api.startCloudLogin=start;throw Error("Fixture offline");
        };
      },brand==="ChatGPT"&&method==="浏览器登录");
      await modal.getByRole("button",{name:brand,exact:true}).click();
      const chatGPT=brand==="ChatGPT";
      if(chatGPT&&method==="浏览器登录"){
        await modal.locator(".chatgpt-help").click();
        await modal.getByRole("button",{name:/^无法使用设备码/}).click();
      } else if(!chatGPT&&method)await modal.getByRole("button",{name:method,exact:true}).click();
      await retry.waitFor();
      if(brand==="ChatGPT"&&method==="使用设备码")await shot("login-failed");
      await retry.click();
      const link=modal.locator(chatGPT?".primary":".cloud-auth-link");
      await link.waitFor();
      await shot(brand+"-"+(method||"single"));
      await link.click();
      if(!chatGPT)await modal.getByText(/未打开？/).waitFor();
      else if(method==="使用设备码")assert.equal(await page.evaluate(()=>window.testCopy),"DEMO-CODE");
      if(method==="浏览器登录"||await modal.locator(".cloud-callback-input").count()){
        await modal.locator(".cloud-callback-input").fill(chatGPT?"https://example.invalid/callback?code=preview":"fixture#state");
        await modal.getByRole("button",{name:chatGPT?"完成登录":"提交"}).click();
        await modal.getByText(/正在确认授权/).waitFor();
        if(brand==="Claude"&&method==="复制授权码")await shot("confirming");
        await page.evaluate(()=>window.allowSubmit());
      }
      await modal.waitFor({state:"hidden"});
      await panel.locator(".cloud-connection.ready").waitFor();
      assert((await panel.locator(".cloud-account-row").textContent()).includes(brand));
    }
  }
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
  const profile = mkdtempSync(join(tmpdir(),"paico-cloud-"));
  const app = await _electron.launch({
    executablePath:require(join(desktop,"node_modules/electron")),
    args:[desktop,"--user-data-dir="+profile],
    env:{...process.env,SKIFF_WEB_URL:base.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile,"no-runner")},
  });
  try {
    const page = await app.firstWindow();
    await page.waitForURL("http://127.0.0.1:**");
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1360,900));
    await page.addInitScript(()=>Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){window.testCopy=value;}}}));
    // Do not launch an external browser. Count only attempts to open the offline fixture.
    await app.evaluate(({BrowserWindow,shell})=>{
      globalThis.authorizationRequests=[];
      shell.openExternal=async url=>{globalThis.authorizationRequests.push(url==="https://example.invalid/authorization");};
      BrowserWindow.getAllWindows()[0].webContents.setWindowOpenHandler(({url})=>{
        globalThis.authorizationRequests.push(url==="https://example.invalid/authorization");
        return {action:"deny"};
      });
    });
    for (const theme of ["light","dark"]) await check(page,"electron",theme,theme==="light"?"zh":"en");
    assert.deepEqual(await app.evaluate(()=>globalThis.authorizationRequests),Array(9).fill(true));
  } finally { await app.close(); rmSync(profile,{recursive:true,force:true}); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
