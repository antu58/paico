// Preview workspace with no prior conversations. Device quotas and skills have separate audits.
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join}=require("node:path");
const output=process.env.SKIFF_QA_DIR;
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:49381/";
mkdirSync(output,{recursive:true});
(async()=>{
 const {selectMatrix} = require("../../shared/browser.cjs");
 const cases = selectMatrix([["desktop",1440,900],["ipad",1024,768],["phone",390,844]], ["dark","light"], ["zh","en"]);
 const browser=await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH,headless:true});
 const results=[];
 try {
  for (const [viewport,width,height,theme,lang] of cases) {
   const mobile=viewport==="phone", prefix=[viewport,theme,lang].join("-"),t=(zh,en)=>lang==="zh"?zh:en;
   const context=await browser.newContext({viewport:{width,height},locale:t("zh-CN","en-US"),colorScheme:theme,hasTouch:mobile,serviceWorkers:"block",reducedMotion:"reduce"});
   await context.addInitScript(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});
   const page=await context.newPage();page.setDefaultTimeout(8000);const errors=[];page.on("pageerror",e=>errors.push(e.message));
   const sidebar=page.locator(".context-sidebar");
   try{
    await page.goto(url);await page.locator("[data-auth-state=signed-in]").waitFor();
    await page.evaluate(()=>{const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));state.sessions=[];state.workers=[];localStorage.setItem("skiff.preview.v2",JSON.stringify(state));});
    await page.reload();await page.locator("[data-auth-state=signed-in]").waitFor();
    if(mobile && !await sidebar.isVisible()) await page.locator(".mobile-list-button:visible").click();
    const ella=sidebar.locator(".sidebar-pai-main").filter({hasText:t("艾拉","Ella")});
    await ella.waitFor();
    assert.equal(await ella.locator(".sidebar-chevron").count(),0);
    assert.equal(await sidebar.locator(".session-row").count(),0);
    await ella.click();
    await page.locator(".composer textarea:visible").waitFor();
    assert.equal(await page.locator(".bot-workspace").getAttribute("data-session-id"),"main-bot-secretary");
    assert.equal(await page.locator(".bot-workspace").getAttribute("aria-label"),t("艾拉","Ella"));
    assert.equal(await page.locator(".session-tab").count(),0);
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await page.screenshot({path:join(output,prefix+"-chat.png"),animations:"disabled"});
    assert.deepEqual(errors,[]);results.push({prefix,ok:true});console.log(prefix,"PASS");
   }finally{await context.close();}
  }
 }finally{await browser.close();writeFileSync(join(output,"results.json"),JSON.stringify(results,null,2));}
})().catch(e=>{console.error(e);process.exitCode=1;});
