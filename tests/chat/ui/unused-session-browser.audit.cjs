// Isolated preview. A Pai now owns a persistent main session.
const {chromium}=require("playwright");
const assert=require("node:assert/strict");
const {mkdirSync}=require("node:fs");
const {join}=require("node:path");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:53172/";
const output=process.env.SKIFF_QA_DIR;
const chrome=process.env.CHROME_PATH;
async function verify(page,width,theme,lang){
 const t=(zh,en)=>lang==="zh"?zh:en,mobile=width<768,prefix=[width,theme,lang].join("-");
 const errors=[];page.on("pageerror",e=>errors.push(e.message));
 page.setDefaultTimeout(10000);
 await page.addInitScript(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});
 await page.goto(url);await page.locator('[data-auth-state=signed-in]').waitFor();
 const loc=s=>page.locator(s),btn=(name,scope=page)=>scope.getByRole("button",{name,exact:true});
 const input=()=>loc(".composer textarea"),selected=()=>loc(".bot-workspace").getAttribute("data-session-id");
 const choose=async name=>{
   if(mobile&&!await loc(".context-sidebar:visible").count())await loc(".mobile-list-button:visible").click();
   await loc(".context-sidebar:visible .sidebar-pai-main").filter({hasText:name}).click();
   await input().waitFor();
 };
 const shot=async name=>{
   await page.evaluate(()=>document.fonts.ready);
   assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
   await page.screenshot({path:join(output,prefix+"-"+name+".png"),animations:"disabled"});
 };
 const owner=t("开发派派","Dev Pai"),other=t("艾拉","Ella");
 const draft="private unsent audit text 226";
 const ids=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.map(s=>s.session_id));
 await choose(owner);
 const id=await selected(),before=await ids();
 assert.equal(id,"main-bot-orange");
 assert.equal(await btn(t("新建会话","New chat")).count(),0);
 await input().fill("   ");
 assert.ok(await loc(".composer .send-button").isDisabled());
 await input().fill(draft);
 await choose(other);
 assert.notEqual(await selected(),id);
 assert.equal(await input().inputValue(),"");
 await input().fill("Other Pai");
 await choose(owner);
 assert.equal(await selected(),id);
 assert.equal(await input().inputValue(),draft);
 assert.equal(await loc(".session-tab[data-temporary=true]").count(),0);
 assert.deepEqual(await ids(),before);
 await shot("draft");
 await page.keyboard.press(process.platform==="darwin"?"Meta+k":"Control+k");
 const search=loc("dialog.global-search");
 await search.getByRole("combobox").fill(draft);
 await search.getByText(t("没有找到相关内容","No matching results"),{exact:true}).waitFor();
 assert.equal(await search.locator("[data-search-hit]").count(),0);
 await page.keyboard.press("Escape");
 assert.equal(await input().inputValue(),draft);
 await page.reload();
 await loc('[data-auth-state=signed-in]').waitFor();
 await choose(owner);
 assert.equal(await selected(),id);
 assert.equal(await input().inputValue(),"");
 assert.deepEqual(await ids(),before);
 assert.deepEqual(errors,[]);
 console.log("PASS "+prefix+" — draft isolation, search and reload");
}
(async()=>{
 mkdirSync(output,{recursive:true});
 const {selectMatrix} = require("../../shared/browser.cjs");
 const cases = selectMatrix([[1440,900],[390,844]], ["light","dark"], ["zh","en"]);
 const browser=await chromium.launch({channel:"chrome",executablePath:chrome,headless:true});
 try{
  for (const [width,height,theme,lang] of cases) {
   const context=await browser.newContext({viewport:{width,height},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",reducedMotion:"reduce",serviceWorkers:"block",hasTouch:width<768});
   try{await verify(await context.newPage(),width,theme,lang);}finally{await context.close();}
  }
 }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
