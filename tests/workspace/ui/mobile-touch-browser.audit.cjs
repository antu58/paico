// Run against a local Vite preview build, with Playwright on NODE_PATH and Chrome installed.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const {mkdirSync, writeFileSync} = require("node:fs");
const {join} = require("node:path");
const {chromium} = require("playwright");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.ok(["localhost", "127.0.0.1"].includes(new URL(url).hostname));
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, {recursive: true});
const results = [];

async function audit(page, width, lang, theme, scene) {
  const t = (zh,en) => lang === "zh" ? zh : en;
  const loc = selector => page.locator(selector);
  const button = (scope,name) => scope.getByRole("button",{name,exact:true});
  const nav = name => button(loc(".mobile-nav"),name).tap();
  const prefix = ["chrome",width,lang,theme].join("-");
  const result = {prefix, scene, targets:{}, overflow:{}, errors:[]};
  results.push(result);
  page.setDefaultTimeout(4500);
  page.on("pageerror", e => result.errors.push(e.message));
  page.on("console", m => { if(m.type()==="error") result.errors.push(m.text()); });
  async function shot(name,selector) {
    const overflow = await page.evaluate(selector => {
      const nodes = [document.documentElement, ...document.querySelectorAll(selector)];
      return Math.max(...nodes.map(el => el.scrollWidth-el.clientWidth));
    },selector);
    result.overflow[name] = overflow;
    assert.equal(overflow,0,prefix+" "+name+" overflow "+overflow);
    if (scene==="account" && !["me","account"].includes(name)) return;
    await page.evaluate(() => Promise.all(Array.from(document.images,img => img.decode().catch(()=>{}))));
    await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
  }
  // Test real hit ownership down each axis and near all corners, including nested icons.
  async function check(name,targets) {
    await targets.first().waitFor();
    const boxes = [];
    for(const target of await targets.all()){
      // Measure fully scrolled into the pane, away from fractional clipping at the nav edge.
      await target.evaluate(el => el.scrollIntoView({block:"center",inline:"nearest",behavior:"instant"}));
      const box = await target.evaluate(el => {
        const {x,y,width:w,height:h} = el.getBoundingClientRect();
        const hits = [[1,h/2],[w-1,h/2],[w/2,1],[w/2,h-1],[w/2,h/2],
          [7,7],[w-7,7],[7,h-7],[w-7,h-7]].map(([dx,dy])=>el.contains(document.elementFromPoint(x+dx,y+dy)));
        return {w,h,hits:hits.filter(Boolean).length};
      });
      boxes.push(box);
      assert.ok(box.w>=44 && box.h>=44 && box.hits===9,prefix+" "+name+" "+JSON.stringify(box));
    }
    result.targets[name] = boxes;
  }
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.theme",theme);
  },{theme,lang});
  await page.goto(url);
  await check("navigation",loc(".mobile-nav button"));
  assert.equal(result.targets.navigation.length,4);
  if (scene==="all" || scene==="pai") {
    const member = loc(".sidebar-pai-main:visible").filter({hasText:t("开发派派","Dev Pai")});
    assert.equal(await member.evaluate(el=>el.tagName),"BUTTON");
    await member.tap();
    await loc(".bot-workspace").waitFor();
    await loc(".topbar-actions button").last().tap();
    const panel = loc(".bot-workspace > .phone-pai");
    const back = button(panel,t("返回","Back"));
    await button(panel,t("信息","Info")).tap();
    await panel.locator(".member-connector").first().waitFor();
    const panelBounds = ".bot-panel,.bot-panel .tabs,.bot-panel .panel-scroll,.member-connector-heading";
    await shot("pai",panelBounds);
    await check("pai.tabs",panel.locator(".tabs button"));
    await check("pai.back",back);
    await check("pai.avatar",panel.locator(".member-avatar-button"));
    await check("pai.more",panel.locator(".member-profile-heading button"));
    await panel.locator(".member-profile-heading button").tap();
    await check("pai.menu",loc(".agent-menu button"));
    await page.keyboard.press("Escape");
    await check("pai.skill",panel.locator(".member-skill-add"));
    await check("pai.remove",panel.locator(".compact-row button"));
    assert.equal(await panel.locator(".member-project-chips, .pai-projects").count(),0);
    await check("pai.connector",panel.locator(".section-heading .connector-menu-wrap button"));
    await check("pai.switch",panel.locator(".member-connector .toggle"));
    await check("pai.manage",panel.locator(".member-connector .connector-menu-wrap button"));
    await shot("connectors",panelBounds);
    await panel.locator(".section-heading .connector-menu-wrap button").tap();
    await check("pai.kinds",panel.locator(".connector-kind-menu button"));
    await page.keyboard.press("Escape");
    await panel.locator(".member-connector .connector-menu-wrap button").last().tap();
    await check("pai.actions",panel.locator(".connector-kind-menu button"));
    await page.keyboard.press("Escape");
    await back.tap();
    await panel.waitFor({state:"hidden"});

    await loc(".mobile-list-button").tap();
  }
  if (scene==="all" || scene==="account") {
    await nav(t("我的","Me"));
    await check("me.tasks", button(loc(".profile-page"),t("任务","Tasks")));
    assert.equal(result.targets["me.tasks"][0].h,48);
    const rows = loc(".profile-link");
    await check("me",rows);
    assert.deepEqual(await rows.allInnerTexts(),lang==="zh"?["技能","MCP 服务"]:["Skills","MCP servers"]);
    assert(result.targets.me.every(box => box.h===48));
    assert.equal(await loc(".profile-page .user-avatar-trigger").count(),0);
    await check("me.preferences",loc(".profile-page select"));
    await check("me.account",loc(".profile-identity"));
    assert.equal(await loc(".profile-page .pai-engine-entry,.profile-page .region-zone").count(),0);
    await shot("me",".profile-page,.profile-card");
    await loc(".profile-identity").tap();
    const account = loc(".account-center-modal");
    const accountBounds = ".account-center-modal,.account-center-content,.account-name-row,.account-contact-toggle";
    await account.locator(".account-name-row").waitFor();
    await shot("account",accountBounds);
    await check("account.nickname",account.locator(".profile-nickname"));
    await check("account.avatar",account.locator(".user-avatar-trigger"));
    await account.locator(".user-avatar-trigger").tap();
    await check("account.change",account.locator(".profile-avatar-menu button"));
    await shot("avatar-menu",accountBounds);
    await page.keyboard.press("Escape");
    await account.locator(".profile-avatar-menu").waitFor({state:"hidden"});
    await check("account.create",account.locator(".account-content-heading button"));
    await check("account.delete",account.locator(".account-delete-row button"));
    await check("account.close",account.locator(".modal-title button"));
    await check("account.contact",account.locator(".account-contact-toggle"));
    assert(result.targets["account.contact"].every(box=>box.h>=48));
    for(const [i,kind] of ["email","phone"].entries()){
      await account.locator(".account-contact-toggle").nth(i).tap();
      assert.equal(await account.locator(".account-row-actions").count(),1);
      const actions = account.locator(".account-row-actions button");
      await check(kind+".change",actions.first());
      await check(kind+".unlink",actions.last());
      await shot(kind,accountBounds);
      for(const action of await actions.all()){
        await action.tap();
        const dialog = loc("dialog.modal[open]:not(.account-center-modal)");
        await button(dialog,t("发送验证码","Send code")).waitFor();
        await dialog.locator(".modal-title button").tap();
        await dialog.waitFor({state:"hidden"});
      }
    }
    await account.locator(".modal-title button").tap();
    await nav(t("对话","Chats"));
  }
  if (scene==="all" || scene==="search") {
    await loc(".sidebar-search").tap();
    const searchField=loc(".search-input-row input");
    assert.ok(await searchField.evaluate(el=>{
      const context=document.createElement("canvas").getContext("2d");
      context.font=getComputedStyle(el).font;
      return context.measureText(el.placeholder).width <= el.clientWidth-8;
    }),prefix+" search placeholder is clipped");
    await searchField.fill("飞书 release");
    await loc(".search-hit").first().waitFor();
    const searchBounds = ".global-search,.search-input-row,.search-toolbar,.search-scopes,.search-chips,.search-results";
    await shot("search",searchBounds);
    await check("search.scope",loc(".search-scopes button"));
    await check("search.toolbar",loc(".search-toolbar button"));
    await check("search.clear",loc(".search-input-row button"));
    for(const scope of await loc(".search-scopes button").all()){
      await scope.tap();
      assert.equal(await scope.getAttribute("aria-pressed"),"true");
    }
    await loc(".search-scopes button").first().tap();
    await loc(".search-filter-button").tap();
    await check("search.filter",loc(".search-options select"));
    await loc(".search-options select").first().selectOption("bot-orange");
    await loc(".search-options select").last().selectOption("feishu");
    await loc('.search-options button[type="submit"]').tap();
    await loc(".search-spinner").waitFor({state:"hidden"});
    await loc(".search-results[aria-busy=false]").waitFor();
    await shot("filtered",searchBounds);
    await check("search.chips",loc(".search-chips button"));
    await loc(".search-toolbar button").last().tap();
  }
  if (scene==="all" || scene==="tasks") {
    const bounds = ".tasks-top,.tasks-scroll,.structured-tasks,.task-filters";
    await openTasks(page,lang,"tap");
    await loc(".workspace-tasks .structured-task").first().waitFor();
    await shot("tasks",bounds);
    await check("tasks.filter",loc(".workspace-tasks .task-filter-menu, .workspace-tasks .task-filters button:visible"));
    await check("tasks.new",loc(".tasks-top button"));
    await check("tasks.more",loc(".workspace-tasks .task-more"));
    await check("tasks.detail",loc(".workspace-tasks .structured-task-link"));
    await loc(".workspace-tasks .task-more").first().tap();
    await check("tasks.action",loc(".task-action-menu button"));
    await shot("actions",bounds);
    await page.keyboard.press("Escape");
    await loc(".workspace-tasks .structured-task-link").first().tap();
    await loc(".task-detail").waitFor();
    await check("tasks.close",loc(".task-detail header .icon-button"));
  }
  assert.deepEqual(result.errors,[]);
  console.log("PASS",prefix);
}

(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const scenes = process.env.SKIFF_QA_CASE==="all" ? ["all"] : ["pai","account","search","tasks"];
  const cases = selectMatrix(scenes, [[320,650],[390,844]], ["en","zh"], ["light","dark"]);
  const browser = await chromium.launch({channel:"chrome"});
  try{
    for (const [scene,width,height,lang,theme] of cases) {
      const page = await browser.newPage({viewport:{width,height},hasTouch:true,isMobile:true,colorScheme:theme,reducedMotion:"reduce"});
      try { await audit(page,width,lang,theme,scene); } finally { await page.close(); }
    }
  }finally{
    writeFileSync(join(out,"touch.json"),JSON.stringify(results,null,2));
    await browser.close();
  }
})().catch(e=>{console.error(e);process.exitCode=1;});
