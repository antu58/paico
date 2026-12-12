/* Real Chrome/Electron acceptance against an isolated preview bundle. */
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {chromium, _electron} = require("playwright");
const url = process.env.SKIFF_WEB_URL || "http://127.0.0.1:52145/";
const screens = process.env.SKIFF_TEST_SCREENSHOT_DIR || "/tmp/skiff-reset-cards-screens/web";
fs.mkdirSync(screens,{recursive:true});
async function check(page, theme, lang, viewport, label) {
  const zh=lang==="zh", t=(cn,en)=>zh?cn:en;
  const errors=[];
  page.on("pageerror",error=>errors.push(error.message));
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.addInitScript(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});
  await page.reload();
  const mobile=viewport.width<768;
  const nodes=t("工作节点","Work nodes");
  if(mobile){
    await page.locator(".mobile-nav").getByRole("button",{name:t("我的","Me"),exact:true}).click();
    await page.locator(".profile-page").getByRole("button",{name:nodes,exact:true}).click();
  }else await page.locator(".rail").getByRole("button",{name:nodes,exact:true}).click();
  await page.locator(".list-row").filter({hasText:"MacBook Pro"}).click();
  const more=page.getByRole("button",{name:"Codex · "+t("更多","More"),exact:true});
  const card=page.locator(".agent-compact-row").filter({has:more});
  await more.waitFor();
  if(!mobile) {await more.hover();assert.equal(await more.getAttribute("aria-expanded"),"false");}
  await more.click();
  const menu=page.locator(".agent-menu");
  await menu.getByRole("button",{name:t("设为默认","Set as default"),exact:true}).click();
  await card.getByText(t("默认执行","Default worker"),{exact:true}).waitFor();
  await more.click();
  await menu.getByRole("button",{name:t("重置卡","Reset cards"),exact:true}).waitFor();
  assert.equal(await menu.getByRole("button",{name:t("设为默认","Set as default"),exact:true}).count(),0);
  const box=await menu.boundingBox();
  assert.ok(box&&box.x>=0&&box.y>=0&&box.x+box.width<=viewport.width+1&&box.y+box.height<=viewport.height+1,"menu out of bounds");
  await page.locator(".toast").waitFor({state:"hidden"});
  await page.screenshot({animations:"disabled",path:path.join(screens,label+"-menu.png")});
  await more.click();
  await menu.waitFor({state:"hidden"});
  await more.click();
  await menu.getByRole("button",{name:t("重置卡","Reset cards"),exact:true}).click();
  const dialog=page.getByRole("dialog",{name:t("重置卡","Reset cards"),exact:true});
  const use=dialog.getByRole("button",{name:t("使用","Use"),exact:true});
  await use.first().waitFor();
  assert.equal(await use.count(),2);
  await dialog.getByText(t("2 张可用","2 available"),{exact:true}).waitFor();
  const bounds=await dialog.boundingBox();
  assert.ok(bounds&&bounds.x>=0&&bounds.y>=0&&bounds.x+bounds.width<=viewport.width+1&&bounds.y+bounds.height<=viewport.height+1,"dialog out of bounds");
  await page.locator(".toast").waitFor({state:"hidden"});
  await page.screenshot({animations:"disabled",path:path.join(screens,label+"-cards.png")});
  await use.first().click();
  await dialog.getByText(t("已使用重置卡，Codex 额度已重置","Reset card used. Codex quota has been reset."),{exact:true}).waitFor();
  await dialog.getByText(t("1 张可用","1 available"),{exact:true}).waitFor();
  await dialog.getByRole("button",{name:t("关闭","Close"),exact:true}).click();
  await card.locator(".quota-percent").filter({hasText:"100%"}).first().waitFor();
  assert.deepEqual(await card.locator(".quota-percent").allTextContents(),["100%","100%"]);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  assert.deepEqual(errors,[]);
  console.log("PASS "+label+": click menu after default, reset card, refreshed quota, bounded overlays");
}
(async()=>{
  const browser=await chromium.launch({channel:"chrome",headless:true});
  try {
    for(const [theme,lang] of [["light","zh"],["dark","en"]])for(const viewport of [{width:1280,height:800},{width:390,height:844},{width:320,height:568}]){
      const context=await browser.newContext({viewport,hasTouch:viewport.width<768,isMobile:viewport.width<768});
      try{
        const page=await context.newPage();await page.goto(url);
        await check(page,theme,lang,viewport,"chrome-"+theme+"-"+lang+"-"+viewport.width);
      }finally{await context.close();}
    }
  }finally{await browser.close();}
  if(process.env.SKIFF_ELECTRON_PREVIEW_URL){
    const desktop=path.resolve(__dirname,"../../apps/desktop");
    const {resolveDesktopTestUserData}=require(path.join(desktop,"test/auth-session-harness.cjs"));
    for(const [theme,lang] of [["light","zh"],["dark","en"]]){
      const {userData,cleanup}=resolveDesktopTestUserData();
      let app;
      try {
        const testURL=process.env.SKIFF_ELECTRON_PREVIEW_URL;
        app=await _electron.launch({executablePath:require(path.join(desktop,"node_modules/electron")),args:[desktop,"--user-data-dir="+userData,"--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:testURL,SKIFF_GATEWAY_URL:testURL,SKIFF_RUNNER_BINARY:path.join(userData,"no-live-runner")}});
        const page=await app.firstWindow();await page.waitForLoadState("domcontentloaded");
        const viewport=await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
        await check(page,theme,lang,viewport,"electron-"+theme+"-"+lang);
      }finally{if(app)await app.close();cleanup();}
    }
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
