// npm run build && npm run preview; set SKIFF_QA_URL to that loopback URL and NODE_PATH to Playwright.
// Use the production remote adapter: synchronous preview storage can commit the toast before the modal closes.
const {chromium} = require("playwright");
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join} = require("node:path");
const url = new URL(process.env.SKIFF_QA_URL);
assert(["localhost", "127.0.0.1", "[::1]"].includes(url.hostname));
const out = process.env.SKIFF_QA_DIR;
if (out) mkdirSync(out, {recursive:true});

async function audit(page, scene, width, theme, lang) {
  const t = (zh, en) => lang === "zh" ? zh : en;
  const button = (scope, name) => scope.getByRole("button", {name, exact:true});
  const modal = page.locator("dialog.modal[open]");
  const panel = page.locator(".bot-panel:visible");
  const prefix = [scene, width, theme, lang].join("-");
  const errors = [];
  page.on("pageerror", error => errors.push(error.stack));
  page.on("console", msg => { if (msg.type() === "error") errors.push(msg.text()); });
  page.setDefaultTimeout(5000);
  const stamp = new Date().toISOString();
  const bot = {id:"member", name:"Pai", kind:"secretary", avatar:"mascot:A1", skill_ids:[]};
  const skill = {id:"review", name:"Review", version:1, description:"Check changes", tags:["QA"]};
  const state = {bots:[bot], skills:[skill], nodes:[], workers:[], projects:[], items:[], groups:[],
    sessions:[{id:"chat", title:"Session", bot_id:bot.id, status:"idle", messages:[], updated_at:stamp, last_message_at:stamp}]};
  if (scene === "info") {
    bot.avatar = "mascot:ella";
    bot.name = t("艾拉", "Ella");
    bot.summary = t("你的默认派派与个人工作台总入口", "Your personal workspace assistant");
    bot.memory_change = {at: stamp, source: "chat"};
    bot.memory = "W1-private-713";
    state.cloud_setup = {auth_mode:"platform", user_managed_models:false, setup_required:false};
    if (theme === "dark") {
      bot.skill_ids = [skill.id];
      bot.chat = {account_id:"oauth_google", model:"gemini-pro",thinking:"high"};
      bot.connectors = [{id:"example", bot_id:bot.id, kind:"webhook", name:t("发布提醒","Release alerts"),
        status:"configured", enabled:true, configured:true, config:{}}];
    }
    state.projects = ["PaiCo","MotoLife",t("异地协作项目的长名称与阶段计划","Very long mobile project name for testing"),"Photo"].map((name,i)=>({
      id:"info-"+i, code:"P-00"+(i+1), name, description:"", bot_ids:[bot.id], created_at:stamp,
      members:[{bot_id:bot.id,relation_description:t("负责项目统筹、任务拆解与跨派派协调，安排后续验收", "Track progress and coordinate project delivery across teams")}]
    }));
  }
  if (scene === "empty") { delete bot.skill_ids; state.skills = []; }
  if (scene === "malformed") { bot.skill_ids = {}; skill.tags = {}; skill.description = null; }
  const writes = [];
  let failConnectors = scene === "info" && theme === "dark";
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  await page.route("**/*", async route => {
    const request = route.request(), {origin, pathname} = new URL(request.url());
    if (origin !== url.origin) return route.abort();
    const send = json => route.fulfill({json});
    switch (pathname) {
      case "/push/v1/devices/register": return send({});
      case "/oauth2/browser-session": return send({protocol_version:1, active:true});
      case "/api/me": return send({user_id:"fixture", subject:"fixture"});
      case "/api/v1/workspace": return send(state);
      case "/api/v1/workspace/streams": return send({streams:[]});
      case "/api/v1/chat-resources": return send({accounts:[],chat:null});
      case "/api/v1/cloud/agents": {
        const query=new URL(request.url()).searchParams;
        const account=query.get("account_id");
        if (account) return send({id:account,models:[{id:"gemini-pro",thinking:["low","medium","high"],
          chat_thinking:{state:"auto",value:"medium"},exec_thinking:{state:"auto",value:"low"}}]});
        assert.equal(query.get("bot_id"),bot.id);
        const sources=[
          ["oauth_google","google","Google"],["oauth_openai","openai-codex","OpenAI"],
          ["api_key","google",t("设计研究团队 · 长名称的自定义来源","Studio for International Design and Research")]
        ];
        return send({catalog_revision:"test",accounts:sources.map(([kind,provider,display_name])=>({
          id:kind==="api_key"?"key_studio":"oauth_"+provider,kind,provider,display_name,status:"ready"
        })),effective_bot_chat:{status:"ready",inherited:!bot.chat,account_id:"oauth_google",model:"gemini-pro",
          source_kind:"oauth_google",source_display_name:"Google",thinking:{state:"explicit",value:bot.chat?.thinking??"medium"}}});
      }
      case "/api/v1/bots/member/connectors":
        if (failConnectors) {
          failConnectors = false;
          return route.fulfill({contentType:"application/json", body:"{"});
        }
        return send(bot.connectors || []);
      case "/api/v1/bots/member": return send(Object.assign(bot, request.postDataJSON()));
      case "/api/v1/bots/member/skills": {
        writes.push(request.postDataJSON().skill_id);
        if (scene === "save") await pending;
        // A truncated reply exercises the actual failed write without a browser HTTP error.
        if (scene === "retry" && writes.length === 1) return route.fulfill({contentType:"application/json", body:"{"});
        bot.skill_ids = [writes.at(-1)];
        return send({});
      }
      case "/api/v1/recommended-skills": return send([{id:"rec", name:"Catalog", description:null, slug:42, tags:{}}]);
      case "/api/v1/skills": {
        const added = {id:"created", version:1, ...request.postDataJSON()};
        state.skills.push(added);
        return send(added);
      }
      case "/notifications/stream": return route.fulfill({contentType:"text/event-stream", body:": fixture\n\n"});
      default: return pathname.startsWith("/api/") ? send([]) : route.continue();
    }
  });
  await page.addInitScript(({theme, lang}) => {
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
    sessionStorage.setItem("skiff.auth.session", JSON.stringify({token:"fixture", email:"fixture@example.invalid", expiresAt:Date.now()+3600000}));
  }, {theme, lang});
  async function shot(stage) {
    if (out) await page.screenshot({path:join(out, `${prefix}-${stage}.png`), animations:"disabled"});
  }
  async function feedback(message, role = "status") {
    const toast = page.locator(`.toast [role=${role}]`).getByText(message, {exact:true});
    await toast.waitFor();
    await page.waitForFunction(() => {
      const el = document.querySelector(".toast-stack:popover-open .toast-close");
      if (!el) return false;
      const box = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(box.x + box.width/2, box.y + box.height/2));
    });
  }
  try {
    await page.goto(url.href);
    await page.locator('.app-shell[data-auth-state="signed-in"]').waitFor();
    await page.evaluate(() => {
      const root = document.querySelector("#root");
      new MutationObserver(() => { if (!root.childElementCount) window.blank = true; }).observe(root, {childList:true});
    });
    if (scene === "manual" || scene === "link") {
      await button(page.locator(".rail"), t("技能", "Skills")).click();
      await button(page.locator(".sidebar-head:visible"), t("添加技能", "Add skill")).click();
      await modal.locator(".recommended-name").waitFor();
      await modal.getByRole("searchbox").fill("absent");
      await modal.locator(".recommended-empty").waitFor();
      await modal.getByRole("tab", {name:t("自定义创建", "Create custom")}).click();
      await modal.locator("input").first().fill("Fixture");
      if (scene === "link") {
        await button(modal, t("链接导入", "Import link")).click();
        await modal.locator("input[type=url]").fill("https://example.invalid/skill.md");
      } else await modal.locator("textarea").fill("# Fixture");
      await button(modal, t("创建", "Create")).click();
      await feedback(t("已保存技能", "Skill saved"));
      assert.equal(state.skills.length, 2);
      assert.equal(Boolean(state.skills[1].source_ref), scene === "link");
      await page.locator(".skill-detail h1").getByText("Fixture", {exact:true}).waitFor();
    } else {
      if (!await panel.count()) {
        if (width < 768) await page.locator(".topbar-actions button").last().click();
        else await button(page, t("展开派派详情", "Expand Pai Details")).click();
      }
      await button(panel, t("信息", "Info")).click();
      await panel.getByText(t("暂无技能", "No skills"), {exact:true}).waitFor({state:width < 768 ? "hidden" : "visible"});
      const add = button(panel, t("添加技能", "Add skills"));
      if (scene === "info") {
        const model = panel.locator(".cloud-choice");
        const projects = panel.locator(".pai-projects button");
        await projects.first().waitFor();
        assert.equal(await panel.locator(".memory-change").count(), 0);
        assert(!(await panel.innerText()).includes("W1-private-713"));
        assert.equal(await projects.count(), 4);
        assert.equal(await panel.locator(".pai-project-title small").textContent(), "4");
        assert.equal(await panel.locator(".pai-config .section-empty").count(), 0);
        assert.equal(await panel.locator(".member-connector").count(), theme === "dark" ? 1 : 0);
        await model.filter({hasText:"gemini-pro"}).waitFor();
        assert.match(await model.innerText(),/Google/);
        assert((await model.innerText()).includes(theme === "dark" ? t("高","High") : t("中","Medium")));
        assert(await panel.locator(".panel-scroll").evaluate(el=>el.scrollWidth <= el.clientWidth));
        if (theme === "dark") {
          const alert = panel.getByRole("alert");
          await alert.waitFor();
          await button(panel,t("重试","Retry")).click();
          await alert.waitFor({state:"hidden"});
        }
        assert(await add.evaluate(el=>{
          const plus = el.querySelector("svg").getBoundingClientRect();
          return el.clientHeight >= 44 && plus.right < el.getBoundingClientRect().right - 20;
        }));
        await shot("info");
        await model.click();
        await modal.waitFor();
        await modal.locator(".user-model-list button").waitFor();
        const box=await modal.boundingBox();
        await modal.locator(".user-source").click();
        const sources=page.locator(".user-sources");
        await sources.getByRole("menuitemradio",{name:"Google",checked:true}).waitFor();
        assert.deepEqual(await modal.boundingBox(),box);
        assert(await sources.evaluate(el=>el.scrollWidth<=el.clientWidth && el.getBoundingClientRect().right<=innerWidth));
        await shot("sources");
        await page.keyboard.press("Escape");
        await sources.waitFor({state:"hidden"});
        assert(await modal.isVisible());
        await page.keyboard.press("Escape");
        await add.click();
        await modal.locator(".skill-picker-list").waitFor();
        await page.keyboard.press("Escape");
        await button(panel, t("添加连接器", "Add connector")).click();
        await panel.getByRole("menuitem").first().waitFor();
        await shot("menu");
        await page.keyboard.press("Escape");
        await button(panel,t("历史会话","Chat history")).click();
        await model.waitFor({state:"hidden"});
        await button(panel,t("信息","Info")).click();
        await projects.last().scrollIntoViewIfNeeded();
        await projects.last().click();
        await page.locator(".project-detail-switch").waitFor();
        console.log("PASS", prefix);
        return;
      }
      const save = button(modal, t("保存", "Save"));
      const option = modal.getByRole("checkbox", {name:"Review"});
      await add.click();
      await modal.locator(".skill-picker-list").waitFor();
      if (scene === "empty" || scene === "unchanged") {
        if (scene === "empty") await modal.locator(".section-empty").waitFor();
        else assert(!await option.isChecked());
        await save.click();
        assert.deepEqual(writes, []);
        assert.equal(await page.locator(".toast").count(), 0);
      } else {
        if (scene === "malformed") await modal.getByRole("searchbox").fill("review");
        await option.check();
        if (scene === "save") await shot("checked");
        await save.click();
        if (scene === "save") {
          assert(await save.isDisabled());
          assert(await button(modal, t("关闭", "Close")).isDisabled());
          await save.evaluate(el => el.click());
          await page.keyboard.press("Escape");
          assert(await modal.isVisible());
          release();
        }
        if (scene === "retry") {
          await feedback(t("派派技能保存失败，请重试。", "Could not save Pai skills. Try again."), "alert");
          assert(await option.isChecked() && await save.isEnabled());
          await shot("failed");
          await save.click();
        }
        const success = t("派派技能已更新", "Pai skills updated");
        await feedback(success);
        await panel.locator(".compact-row").getByText("Review", {exact:true}).waitFor();
        // On small screens two stacked toasts overlap the add button. Keep the success toast live.
        if (scene === "retry") await page.locator('.toast[data-tone="error"] .toast-close').click();
        await add.click();
        assert(await option.isChecked());
        await modal.locator(".toast [role=status]").waitFor();
        await feedback(success);
        if (scene === "save") await shot("reopened");
        await save.click();
        await feedback(success);
        assert.deepEqual(writes, scene === "retry" ? ["review", "review"] : ["review"]);
        if (scene === "save") {
          await button(panel, t("添加连接器", "Add connector")).click();
          await panel.getByRole("menuitem", {name:t("飞书", "Feishu"), exact:true}).click();
          await modal.locator(".toast").waitFor();
          await page.keyboard.press("Escape");
          await button(panel, t("更换头像", "Change avatar")).click();
          await modal.locator('.avatar-picker [aria-pressed="false"]').first().click();
          await feedback(t("派派头像已更新", "Pai avatar updated"));
        }
      }
      assert(await panel.isVisible());
    }
    await modal.waitFor({state:"detached"});
    assert(await page.evaluate(() => !window.blank && document.querySelector("#root").childElementCount > 0));
  } finally {
    release();
    assert.deepEqual(errors, [], prefix);
  }
  console.log("PASS", prefix);
}

(async () => {
  const browser = await chromium.launch({channel:"chrome", headless:true});
  console.log("Chrome", browser.version());
  try {
    const info = process.argv[2] === "info";
    for (const [width, theme, lang] of info ? [[390,"light","zh"], [320,"dark","en"]] : [[1440,"light","zh"], [1440,"dark","en"], [390,"dark","zh"], [390,"light","en"]]) {
      const scenes = info ? ["info"] : ["save", "retry", "empty", "unchanged", "malformed"];
      if (width >= 768) scenes.push("manual", "link");
      for (const scene of scenes) {
        const page = await browser.newPage({viewport:{width, height:width < 768 ? 844 : 900}, locale:lang === "zh" ? "zh-CN" : "en-US",
          colorScheme:theme, reducedMotion:"reduce", hasTouch:width < 768, serviceWorkers:"block"});
        try { await audit(page, scene, width, theme, lang); }
        finally { await page.close(); }
      }
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
