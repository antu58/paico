// VITE_MODE=preview. Check the real creation form; the Host workspace audit covers successful provisioning.
const {chromium} = require("playwright");
const assert = require("node:assert/strict");
const {join} = require("node:path");
const {selectMatrix,previewDevices} = require("../../shared/browser.cjs");
const cases = selectMatrix(["retry","offline"],[[1440,900],[390,844]],["light","dark"],["zh","en"]);
const url = new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");

async function verify(browser,scene,width,height,theme,lang) {
  const t=(zh,en)=>lang==="zh"?zh:en, mobile=width<768;
  const page=await browser.newPage({viewport:{width,height},colorScheme:theme,hasTouch:mobile,
    locale:lang==="zh"?"zh-CN":"en-US",isMobile:mobile,reducedMotion:"reduce",serviceWorkers:"block"});
  try {
    const errors=[],writes=[];
    page.setDefaultTimeout(4500);
    page.on("pageerror",e=>errors.push(e.message));
    page.on("request",r=>{if(r.method()==="POST")writes.push(new URL(r.url()).pathname);});
    await page.route("**/*",r=>new URL(r.request().url()).origin===url.origin?r.continue():r.abort());
    await page.addInitScript(({lang,theme})=>{
      localStorage.setItem("skiff.language",lang);
      localStorage.setItem("skiff.theme",theme);
    },{lang,theme});
    await page.goto(url.href);
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    if (scene==="retry") await previewDevices(page);
    await page.evaluate(async()=>{
      const {api}=await import("/src/api/index.ts");
      if (api.mode!=="preview") throw Error("Preview only");
      window.attempts=[];
      api.hostCommands={create:async input=>{
        window.attempts.push(input);
        throw Error("fixture: response lost");
      }};
    });
    const title=t("新建派派","New Pai");
    const button=(root,name)=>root.getByRole("button",{name,exact:true});
    const members=page.locator(".context-sidebar:visible .sidebar-pai-main");
    const before=await members.allTextContents();
    await button(page,title).click();
    const dialog=page.getByRole("dialog",{name:title});
    const name=dialog.getByLabel(t("派派名称","Pai name"));
    const purpose=dialog.getByLabel(t("你需要它做什么","What do you need it to do?"));
    const submit=button(dialog,t("创建","Create"));
    const device=dialog.locator("select");
    await purpose.fill("Review release notes");
    await name.fill("   ");
    assert.ok(await submit.isDisabled());
    await name.fill(" Nova ");
    if (scene==="offline") {
      assert.ok(await device.isDisabled());
      assert.ok(await submit.isDisabled());
      assert.equal(await device.inputValue(),"");
      assert.deepEqual(await page.evaluate(()=>window.attempts),[]);
    } else {
      assert.equal(await device.inputValue(),"node-mac");
      await submit.click();
      const retry=button(dialog,t("重试","Retry"));
      await dialog.getByRole("alert").waitFor();
      assert.ok(await name.isDisabled());
      assert.equal(await purpose.inputValue(),"Review release notes");
      await retry.click();
      await dialog.getByRole("alert").waitFor();
      const calls=await page.evaluate(()=>window.attempts);
      assert.equal(calls.length,2);
      assert.ok(calls[0].idempotency_key);
      assert.deepEqual(calls[1],calls[0]);
      assert.deepEqual([calls[0].name,calls[0].purpose,calls[0].host_node_id],["Nova","Review release notes","node-mac"]);
    }
    const box=await dialog.boundingBox();
    assert.ok(box && box.x>=-1 && box.y>=-1 && box.x+box.width<=width+1 && box.y+box.height<=height+1);
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
    await page.screenshot({path:join(process.env.SKIFF_QA_DIR,[scene,width,theme,lang].join("-")+".png"),animations:"disabled"});
    await button(dialog,t("关闭","Close")).click();
    await dialog.waitFor({state:"detached"});
    assert.deepEqual(await members.allTextContents(),before);
    assert.deepEqual(writes,[]);
    assert.deepEqual(errors,[]);
    console.log("PASS",scene,width,theme,lang);
  } finally {await page.close();}
}

(async()=>{
  const browser=await chromium.launch({channel:"chrome"});
  try {for(const row of cases) await verify(browser,...row);}
  finally {await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
