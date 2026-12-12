// Real Chrome + Electron preview UI acceptance, using isolated contexts and profiles.
// VITE_MODE=preview npm --prefix apps/web run dev -- --port 45381 --strictPort
// npm --prefix apps/desktop run build
// NODE_PATH=<Playwright node_modules> node apps/web/test/global-search-browser.audit.cjs
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../desktop/test/auth-session-harness.cjs");
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-global-search-stage2/web-desktop";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:45381/";
const chromePath = process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
mkdirSync(out,{recursive:true});
async function assertInside(page, locator) {
  const box=await locator.boundingBox();
  const {width,height}=await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
  assert.ok(box && box.x >= -1 && box.y >= -1 && box.x+box.width <= width+1 && box.y+box.height <= height+1,
    JSON.stringify({box,width,height}));
}
async function audit(page, {theme,lang,width,desktop=false}) {
  const t=(zh,en)=>lang==="zh"?zh:en;
  const mobile=width<768;
  const name=`${desktop?"electron":"chrome"}-${theme}-${lang}-${width}`;
  const capture=async suffix=>{
    await page.mouse.move(1,1);
    await page.screenshot({path:join(out,`${name}-${suffix}.png`)});
  };
  const errors=[];const onError=e=>errors.push(e.message);page.on("pageerror",onError);
  page.setDefaultTimeout(8_000);
  await page.evaluate(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.reload();
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.locator(`html[data-theme="${theme}"]`).waitFor();
  await page.emulateMedia({reducedMotion: !desktop && theme==="light" && lang==="zh" && width===1440?"no-preference":"reduce"});
  const search=page.getByRole("dialog",{name:t("全局搜索","Global search"),exact:true});
  const hit=id=>search.locator(`[data-search-hit="${id}"]`);
  const input=search.getByRole("combobox",{name:t("搜索工作台","Search workspace")});
  const scope=g=>search.locator(".search-scopes button").nth(g);
  const member=search.getByRole("combobox",{name:t("按派派筛选","Filter by Pai")});
  const channel=search.getByRole("combobox",{name:t("按渠道筛选","Filter by channel")});
  const shortcut=()=>page.keyboard.press(process.platform==="darwin"?"Meta+k":"Control+k");
  const open=async ()=>{
    await shortcut();await search.waitFor();await assertInside(page,search);
    assert.equal(await input.evaluate(el=>document.activeElement===el),true);
  };
  const query=async value=>{
    await input.fill(value);
    // Electron IME text insertion can deliver a prefix before the complete
    // fill has been committed. Wait for the exact input and the current,
    // fully highlighted response, not merely the first visible result.
    await page.waitForFunction(value=>{
      const dialog=document.querySelector("dialog.global-search[open]");
      const field=dialog?.querySelector("input");
      const terms=value.toLowerCase().split(/\s+/);
      const marks=[...dialog?.querySelectorAll("[data-search-hit]:first-of-type mark")||[]].map(mark=>mark.textContent.toLowerCase());
      return field?.value===value && terms.every(term=>marks.includes(term)) && dialog?.querySelector(".search-results")?.getAttribute("aria-busy")==="false";
    },value);
    assert.equal(await input.inputValue(),value);
  };
  await open();
  await shortcut(); await search.waitFor({state:"hidden"});
  if(mobile){
    assert.deepEqual(await page.locator(".mobile-nav button").allInnerTexts(),lang==="zh"?["对话","项目","设备","搜索","我的"]:["Chats","Projects","Devices","Search","Me"]);
    assert.equal(await page.locator(".topbar-actions").getByRole("button",{name:t("全局搜索","Global search")}).count(),0);
  }
  const entry=mobile?page.locator(".mobile-nav").getByRole("button",{name:t("搜索","Search"),exact:true}):page.locator(".search-rail-button");
  await assertInside(page,entry);
  await entry.click();await search.waitFor();
  if(mobile){
    assert.deepEqual(await page.locator(".mobile-nav button.active").allInnerTexts(),[t("搜索","Search")]);
  }
  await input.fill("😀".repeat(201));
  await search.getByRole("alert").waitFor();
  await query("飞书 release");
  await hit("session-search-closed-user").waitFor();await hit("project-notes").waitFor();
  assert.deepEqual(await hit("session-search-history-user").locator("mark").allTextContents(),["飞书","Release"]);
  assert.match(await hit("session-search-history-user").innerText(),/😀飞书 Release/);
  assert.match(await scope(0).innerText(),/7/);
  await capture("search");
  await scope(1).click();await member.selectOption("bot-research");await channel.selectOption("manual");
  await hit("session-search-history-user").waitFor();
  assert.equal(await search.locator("[data-search-hit]").count(),2);
  assert.equal(await search.locator('[data-search-group="projects"]').count(),0);
  await capture("filtered");
  await input.focus();await page.keyboard.press("ArrowDown");
  assert.equal(await hit("session-search-history-user").getAttribute("aria-selected"),"true");
  await page.keyboard.press("Enter");await search.waitFor({state:"hidden"});
  await page.locator('.bot-workspace[data-session-id="session-search-history"]').waitFor();
  const target=page.locator('[data-message-id="session-search-history-user"]');
  await target.locator("xpath=self::*[contains(@class,'search-message-highlight')]").waitFor();
  await page.waitForFunction(()=>{const b=document.querySelector('[data-message-id="session-search-history-user"]')?.getBoundingClientRect();const s=document.querySelector(".chat-scroll")?.getBoundingClientRect();return b&&s&&b.top>=s.top-1&&b.bottom<=s.bottom+1;});
  await page.waitForTimeout(150);
  await capture("history-jump");
  await open();await query("飞书 release");await channel.selectOption("feishu");await member.selectOption("bot-orange");
  await hit("session-search-closed-user").waitFor();await hit("session-search-closed-user").click();
  await search.waitFor({state:"hidden"});await page.locator('.bot-workspace[data-session-id="session-search-closed"]').waitFor();
  await page.locator('[data-message-id="session-search-closed-user"].search-message-highlight').waitFor();
  await capture("closed-jump");
  await open();await query("飞书 release");await scope(3).click();await hit("project-notes").waitFor();
  assert.match(await hit("project-notes").innerText(),/P-001/);
  assert.deepEqual(await hit("project-notes").locator("mark").allTextContents(),["飞书","Release"]);
  await capture("project-search");
  await hit("project-notes").click();await search.waitFor({state:"hidden"});
  if(mobile){
    assert.deepEqual(await page.locator(".mobile-nav button.active").allInnerTexts(),[t("项目","Projects")]);
  }
  await page.locator(".project-drawer").waitFor();
  await page.waitForFunction(()=>{const box=document.querySelector(".project-drawer")?.getBoundingClientRect();return box&&box.left>=-1&&Math.abs(box.right-innerWidth)<=1;});
  await assertInside(page,page.locator(".project-drawer"));
  assert.match(await page.locator(".project-drawer").innerText(),/个人知识库/);
  await capture("project-jump");
  await open();await query("飞书 release");await scope(2).click();await hit("session-search-closed").waitFor();
  await hit("session-search-closed").click();await search.waitFor({state:"hidden"});
  if(mobile){
    assert.deepEqual(await page.locator(".mobile-nav button.active").allInnerTexts(),[t("对话","Chats")]);
  }
  await page.locator('.bot-workspace[data-session-id="session-search-closed"]').waitFor();
  await open();await query("飞书 release");await scope(3).click();await hit("group-search").waitFor();
  await hit("group-search").click();await search.waitFor({state:"hidden"});
  await page.locator(".project-drawer").waitFor();
  await page.waitForFunction(()=>{const box=document.querySelector(".project-drawer")?.getBoundingClientRect();return box&&box.left>=-1&&Math.abs(box.right-innerWidth)<=1;});
  await assertInside(page,page.locator(".project-drawer"));
  assert.match(await page.locator(".project-drawer").innerText(),/发布项目组/);
  await capture("group-jump");
  await open();await page.keyboard.press("Escape");await search.waitFor({state:"hidden"});
  assert.deepEqual(errors,[]);
  page.off("pageerror",onError);
  console.log("PASS "+name);
}
(async()=>{
  const selected=process.env.SKIFF_QA_MATRIX;
  const cases=(theme,lang,width,desktop)=>!selected||selected===`${desktop?"electron":"chrome"}-${theme}-${lang}-${width}`;
  const browser=await chromium.launch({executablePath:chromePath,headless:true});
  try{
    for(const theme of ["light","dark"])for(const lang of ["zh","en"])for(const width of [1440,390]){
      if(!cases(theme,lang,width,false))continue;
      const context=await browser.newContext({viewport:{width,height:width===390?844:900},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:width===390,reducedMotion:"reduce"});
      try{const page=await context.newPage();await page.goto(url);await audit(page,{theme,lang,width});}
      finally{await context.close();}
    }
  }finally{await browser.close();}
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    if(![1280,960].some(width=>cases(theme,lang,width,true)))continue;
    const {userData:profile,cleanup}=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({
        executablePath:require("../../desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+profile,"--disable-gpu"],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:45382",SKIFF_RUNNER_BINARY:join(profile,"no-runner")},
        timeout:30_000
      });
      await assertDesktopUserData(app,profile);
      const page=await app.firstWindow();
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      for(const width of [1280,960]){
        if(!cases(theme,lang,width,true)) continue;
        await app.evaluate(({BrowserWindow},width)=>BrowserWindow.getAllWindows()[0].setSize(width,840),width);
        await page.evaluate(()=>localStorage.removeItem("skiff.preview.v2"));
        await audit(page,{theme,lang,width,desktop:true});
      }
    }finally{await app?.close();cleanup();}
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
