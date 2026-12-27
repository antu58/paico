// Real Chrome + Electron preview UI acceptance, using isolated contexts and profiles.
// VITE_MODE=preview npm --prefix apps/web run dev -- --port 45381 --strictPort
// npm --prefix apps/desktop run build
// SKIFF_QA_CASE=chrome-light-zh-390 NODE_PATH=<Playwright node_modules> python3 tests/run.py ui/workspace/global-search-browser.audit.cjs
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const {selectCases} = require("../../shared/browser.cjs");
const {SKIFF_QA_CASE, SKIFF_QA_MATRIX} = process.env;
assert(SKIFF_QA_CASE === undefined || SKIFF_QA_MATRIX === undefined, "conflicting selectors");
const selected = SKIFF_QA_CASE ?? SKIFF_QA_MATRIX;
const all = selected === "all";
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:45381/";
const chromePath = process.env.CHROME_PATH;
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
    if (all || ["filters","history-jump"].includes(suffix))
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
  const panel=page.locator("dialog.search-options[open]");
  const filter=search.locator(".search-toolbar .search-filter-button");
  const apply=()=>panel.locator('button[type="submit"]').click();
  const chips=search.locator(".search-chips button");
  const member=panel.getByRole("combobox",{name:t("按派派筛选","Filter by Pai")});
  const channel=panel.getByRole("combobox",{name:t("按渠道筛选","Filter by channel")});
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
    assert.deepEqual(await page.locator(".mobile-nav button").allInnerTexts(),lang==="zh"?["对话","设备","通知","我的"]:["Chats","Devices","Notifications","Me"]);
    assert.equal(await page.locator(".topbar-actions").getByRole("button",{name:t("全局搜索","Global search")}).count(),0);
  }
  const entry=mobile?page.locator(".sidebar-search"):page.locator(".search-rail-button");
  await assertInside(page,entry);
  await entry.click();await search.waitFor();
  if(mobile){
    assert(await input.evaluate(el=>document.activeElement===el));
  }
  const scene=async id=>{
    const frame=search.locator(`.river-empty[data-scene="${id}"]`);
    await frame.waitFor();
    const art=frame.locator("img:visible");
    await art.evaluate(el=>el.decode());
    assert.ok((await art.getAttribute("src")).endsWith("-"+theme+".svg"));
    await assertInside(page,art);
    await capture(id);
  };
  await scene("lookout");
  assert.equal(await search.locator("select,.search-scopes,.search-chips").count(),0);
  assert.ok((await filter.boundingBox()).y < (await input.boundingBox()).y);
  await input.fill("missing-737-zzz");await scene("drift");
  await input.fill("😀".repeat(201));
  await search.getByRole("alert").waitFor();
  await query("飞书 release");
  await hit("session-search-closed-user").waitFor();await hit("task-preview-release").waitFor();
  assert.deepEqual(await hit("session-search-history-user").locator("mark").allTextContents(),["飞书","Release"]);
  assert.match(await hit("session-search-history-user").innerText(),/😀飞书 Release/);
  assert.match(await scope(0).innerText(),/7/);
  await capture("search");
  await filter.click();
  await panel.locator(".search-scopes button").nth(1).click();
  await member.selectOption("bot-research");await channel.selectOption("manual");
  await capture("filters");await apply();
  assert.equal(await filter.getAttribute("data-active"),"true");
  await hit("session-search-history-user").waitFor();
  assert.equal(await chips.count(),3);
  assert.equal(await search.locator("[data-search-hit]").count(),2);
  assert.deepEqual(await search.locator("[data-search-group]").evaluateAll(rows=>rows.map(row=>row.dataset.searchGroup)),["messages","messages"]);
  await capture("filtered");
  await input.focus();await page.keyboard.press("ArrowDown");
  assert.equal(await hit("session-search-history-user").getAttribute("aria-selected"),"true");
  await page.keyboard.press("Enter");await search.waitFor({state:"hidden"});
  await page.locator('.bot-workspace[data-session-id="session-search-history"]').waitFor();
  const target=page.locator('[data-message-id="session-search-history-user"]');
  await target.locator("xpath=self::*[contains(@class,'search-message-highlight')]").waitFor();
  await page.waitForFunction(()=>{const b=document.querySelector('[data-message-id="session-search-history-user"]')?.getBoundingClientRect();const s=document.querySelector(".chat-scroll")?.getBoundingClientRect();return b&&s&&b.top>=s.top-1&&b.bottom<=s.bottom+1;});
  await capture("history-jump");
  await open();
  assert.equal(await input.inputValue(),"飞书 release");
  await hit("session-search-history-user").waitFor();
  assert.equal(await chips.count(),3);
  await capture("return");
  await filter.click();await channel.selectOption("feishu");await member.selectOption("bot-orange");await apply();
  await hit("session-search-closed-user").waitFor();await hit("session-search-closed-user").click();
  await search.waitFor({state:"hidden"});await page.locator('.bot-workspace[data-session-id="session-search-closed"]').waitFor();
  await page.locator('[data-message-id="session-search-closed-user"].search-message-highlight').waitFor();
  await capture("closed-jump");
  await open();await hit("session-search-closed-user").waitFor();
  await chips.first().click();await hit("session-search-closed-user").waitFor();
  assert.equal(await chips.count(),2);
  await chips.last().click();assert.equal(await chips.count(),0);
  assert.equal(await input.inputValue(),"飞书 release");
  await scope(3).click();await hit("task-preview-release").waitFor();
  assert.match(await hit("task-preview-release").innerText(),/T-001/);
  await query("飞书 12小时");
  assert.deepEqual(await hit("task-preview-release").locator("mark").allTextContents(),["飞书","12小时"]);
  assert.match(await hit("task-preview-release").innerText(),/😀飞书 Release/);
  await capture("task-search");
  const openTask=async (id,query,code,status,stage)=>{
    const results=search.locator(".search-results");
    if(mobile){
      await page.setViewportSize({width:1024,height:660});
      await page.locator(".search-rail-button").waitFor();
      assert.equal(await search.count(),1);
      assert.equal(await input.inputValue(),query);
      await page.setViewportSize({width,height:844});
    }
    await hit(id).scrollIntoViewIfNeeded();
    const top=await results.evaluate(el=>el.scrollTop);
    await hit(id).click();await search.waitFor({state:"hidden"});
    const detail=page.locator("dialog.drawer-wide .task-detail");
    await detail.waitFor();
    await page.waitForFunction(()=>{const box=document.querySelector("dialog.drawer-wide .task-detail")?.getBoundingClientRect();return box&&box.left>=-1&&Math.abs(box.right-innerWidth)<=1;});
    await assertInside(page,detail);
    if(mobile)assert.equal(await page.locator(".mobile-nav").isVisible(),false);
    assert.equal(await detail.locator(".task-code").innerText(),code);
    assert.equal(await detail.getAttribute("data-status"),status);
    await capture(stage);
    if(mobile){
      await page.setViewportSize({width:1024,height:660});
      await page.locator(".search-rail-button").waitFor();
      assert.equal(await detail.locator(".task-code").innerText(),code);
      await capture(stage+"-wide");
      await page.setViewportSize({width,height:844});
    }
    await detail.getByRole("button",{name:t("关闭","Close"),exact:true}).click();
    await hit(id).waitFor();
    assert.equal(await input.inputValue(),query);
    assert.equal(await hit(id).getAttribute("aria-selected"),"true");
    assert.equal(await results.evaluate(el=>el.scrollTop),top);
    assert.equal(await search.locator('[data-search-group]:not([data-search-group="tasks"])').count(),0);
  };
  await openTask("task-preview-release","飞书 12小时","T-001","doing","task-jump");
  await scope(2).click();await query("飞书 release");await hit("session-search-closed").waitFor();
  await hit("session-search-closed").click();await search.waitFor({state:"hidden"});
  if(mobile){
    assert.equal(await page.locator(".mobile-nav").isVisible(),false);
  }
  await page.locator('.bot-workspace[data-session-id="session-search-closed"]').waitFor();
  await open();await scope(3).click();await query("t-005");await hit("task-preview-history").waitFor();
  await openTask("task-preview-history","t-005","T-005","done","history-task-jump");
  await page.keyboard.press("Escape");await search.waitFor({state:"hidden"});
  assert.deepEqual(errors,[]);
  page.off("pageerror",onError);
  console.log("PASS "+name);
}
(async()=>{
  const rows=[];
  for (const theme of ["light","dark"]) for (const lang of ["zh","en"]) {
    for (const width of [1440,390]) rows.push(["chrome",theme,lang,width]);
    for (const width of [1280,960]) rows.push(["electron",theme,lang,width]);
  }
  const cases=selectCases(rows,undefined,selected);
  const web=cases.filter(([target])=>target==="chrome");
  const browser=web.length && await chromium.launch({channel:"chrome",executablePath:chromePath,headless:true});
  try{
    for(const [,theme,lang,width] of web){
      const context=await browser.newContext({viewport:{width,height:width===390?844:900},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:width===390,reducedMotion:"reduce"});
      try{const page=await context.newPage();await page.goto(url);await audit(page,{theme,lang,width});}
      finally{await context.close();}
    }
  }finally{if(browser)await browser.close();}
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    const widths=cases.filter(([target,t,l])=>target==="electron" && t===theme && l===lang);
    if(!widths.length)continue;
    const {userData:profile,cleanup}=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({
        executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile,"--use-mock-keychain","--disable-gpu"],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:45382",SKIFF_RUNNER_BINARY:join(profile,"no-runner")},
        timeout:30_000
      });
      await assertDesktopUserData(app,profile);
      const page=await app.firstWindow();
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      for(const [,,,width] of widths){
        await app.evaluate(({BrowserWindow},width)=>BrowserWindow.getAllWindows()[0].setSize(width,840),width);
        await page.evaluate(()=>localStorage.removeItem("skiff.preview.v2"));
        await audit(page,{theme,lang,width,desktop:true});
      }
    }finally{await app?.close();cleanup();}
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
