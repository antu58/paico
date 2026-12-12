// Build Preview, serve it on loopback, and run with NODE_PATH resolving Playwright.
// Each case uses a disposable Chrome context; screenshots go outside the repository.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:54683/";
const output = process.env.SKIFF_QA_DIR || "/tmp/paico-creation-audit";
assert.equal(new URL(url).hostname,"127.0.0.1");
mkdirSync(output,{recursive:true});

async function verify(browser,lang,theme,width,height) {
  const mobile=width<768,zh=lang==="zh",t=(cn,en)=>zh?cn:en;
  const context=await browser.newContext({viewport:{width,height},colorScheme:theme,
    locale:zh?"zh-CN":"en-US",hasTouch:mobile,isMobile:mobile,reducedMotion:"reduce",serviceWorkers:"block"});
  try {
    await context.addInitScript(({lang,theme})=>{
      localStorage.setItem("skiff.language",lang);localStorage.setItem("skiff.theme",theme);
    },{lang,theme});
    const page=await context.newPage(),errors=[],writes=[];
    page.on("pageerror",e=>errors.push(e.message));
    page.on("request",r=>{if(r.method()==="POST"&&new URL(r.url()).pathname==="/api/v1/bots")writes.push(r.url());});
    await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
    page.setDefaultTimeout(12_000);
    const loc=s=>page.locator(s),btn=(name,scope=page)=>scope.getByRole("button",{name,exact:true});
    const workspace=loc(".bot-workspace");
    const selected=()=>workspace.getAttribute("data-session-id");
    const openList=async()=>{if(mobile&&!await loc(".context-sidebar:visible").count())await loc(".mobile-list-button").click();};
    const shot=async(name,target)=>{
      await page.evaluate(()=>document.fonts.ready);
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),"horizontal overflow");
      if(target){
        const box=await target.boundingBox();
        assert.ok(box&&box.x>=-1&&box.y>=-1&&box.x+box.width<=width+1&&box.y+box.height<=height+1,JSON.stringify(box));
      }
      await page.screenshot({path:join(output,`${lang}-${theme}-${width}-${name}.png`),animations:"disabled"});
    };
    await page.goto(url);
    await loc('[data-auth-state=signed-in]').waitFor();
    await openList();
    const developer=loc(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")});
    if(!mobile)await developer.hover();
    await btn(t("与开发派派开启新会话","New chat with Dev Pai")).click();
    assert.equal(await workspace.getAttribute("aria-label"),t("开发派派","Dev Pai"));
    const previous=await selected();
    await openList();
    await btn(t("新建派派","New Pai")).click();
    const dialog=loc("dialog.new-member-modal[open]");
    await dialog.waitFor();
    const input=dialog.getByLabel(t("派派描述","Pai description")),submit=btn(t("创建","Create"),dialog);
    assert.equal(await dialog.locator("h2").innerText(),t("新建派派","New Pai"));
    assert.ok((await input.getAttribute("placeholder")).includes(t("艾拉","Ella")));
    assert.ok(await submit.isDisabled());
    await input.fill("   ");
    assert.ok(await submit.isDisabled());
    await input.fill("");
    await shot("dialog",dialog);
    const description=t("名字叫「小鹿」，负责设计发布页面，沟通简洁友好。","A design assistant named Nova, focused on release pages and concise, friendly communication.");
    const name=t("小鹿","Nova"),ella=t("艾拉","Ella");
    await input.fill(description);
    assert.ok(await submit.isEnabled());
    await submit.click();
    await dialog.waitFor({state:"detached"});
    await page.waitForFunction(ella=>document.querySelector(".bot-workspace")?.getAttribute("aria-label")===ella,ella);
    const id=await selected();
    assert.match(id,/^[a-f0-9]{32}$/);assert.notEqual(id,previous);
    if(mobile)assert.equal(await loc("dialog.drawer-left[open]").count(),0);
    assert.equal(await loc(".user-message").count(),1);
    assert.ok((await loc(".user-message").innerText()).includes(description));
    const live=loc(".assistant-message[data-live-stream=true]");
    await live.waitFor();await live.getByText(name,{exact:false}).first().waitFor();
    await shot("streaming");
    await live.waitFor({state:"detached"});
    const answer=loc(".assistant-message").last();
    assert.ok((await answer.innerText()).includes(name));
    assert.ok((await answer.innerText()).includes(t("自我介绍","Introduction")));
    await shot("reply");
    await openList();
    const row=loc(".context-sidebar:visible .sidebar-pai-main").filter({hasText:name});
    await row.waitFor();
    const state=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
    const member=state.bots.find(b=>b.name===name);
    assert.ok(member.soul.includes(description));
    const chat=state.sessions.find(s=>s.session_id===id);
    assert.equal(chat.bot_id,"bot-secretary");assert.equal(chat.messages.length,2);
    assert.equal(await selected(),id);assert.deepEqual(writes,[]);assert.deepEqual(errors,[]);
    if(mobile)await shot("list",loc("dialog.drawer-left[open]"));
    console.log(`${lang} ${theme} ${width}x${height}: PASS`);
  } finally {await context.close();}
}

(async()=>{
  const browser=await chromium.launch({channel:"chrome",headless:true});
  try {
    for(const [width,height] of [[1440,900],[390,844]])
      for(const theme of ["light","dark"])
        for(const lang of ["zh","en"])await verify(browser,lang,theme,width,height);
  }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
