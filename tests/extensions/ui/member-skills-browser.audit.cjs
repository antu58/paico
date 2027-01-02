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
  page.on("console", msg => {
    if (msg.type() === "error" && !(scene==="info" && theme==="dark" && msg.text().includes("503")
        && msg.location().url===url.origin+"/api/v1/bots/member/connectors")) errors.push(msg.text());
  });
  page.setDefaultTimeout(5000);
  const stamp = new Date().toISOString();
  const bot = {id:"member", name:"Pai", kind:"secretary", avatar:"mascot:A1", skill_ids:[]};
  const skill = {id:"review", name:"Review", version:1, description:"Check changes", tags:["QA"]};
  const state = {bots:[bot], skills:[skill], nodes:[], workers:[], tasks:[],
    sessions:[{id:"chat", title:"Main", bot_id:bot.id, user_id:"fixture", is_main:true, topic_status:null, status:"idle", messages:[], updated_at:stamp, last_message_at:stamp}]};
  if (scene === "info") {
    bot.avatar = "mascot:ella";
    bot.name = t("艾拉", "Ella");
    bot.summary = t("你的默认派派与个人工作台总入口", "Your personal workspace assistant");
    bot.memory_change = {at: stamp, source: "chat"};
    bot.memory = "W1-private-713";
    if (theme === "dark") {
      bot.skill_ids = [skill.id];
      bot.connectors = [{id:"example", bot_id:bot.id, kind:"webhook", name:t("发布提醒","Release alerts"),
        status:"configured", enabled:true, configured:true, config:{}}];
    }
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
      case "/api/v1/bots/member/topics":
        return send({main_session:state.sessions[0], has_more:false, items:[
          {...state.sessions[0], id:"topic", title:"Session", is_main:false, topic_status:"active"}]});
      case "/api/v1/bots/member/connectors":
        if (failConnectors) {
          failConnectors = false;
          return route.fulfill({status:503, json:{}});
        }
        return send((bot.connectors || []).map(c => ({...c,name:"Recovered"})));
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
    if (window.top !== window) return;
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
        if (width < 768) {
          const heading = page.locator(".compact-chat-heading");
          if (!await heading.isVisible()) await page.locator(".sidebar-pai-main:visible").first().click();
          await button(heading,t("展开 派派详情","Expand Pai Details")).click();
        }
        else await button(page, t("展开派派详情", "Expand Pai Details")).click();
      }
      await panel.locator(".member-profile-heading").waitFor();
      assert.equal(await panel.locator(".section-empty").count(), 0);
      const add = button(panel, t("添加技能", "Add skills"));
      if (scene === "info") {
        await add.waitFor();
        assert.equal(await panel.locator(".memory-change").count(), 0);
        assert(!(await panel.innerText()).includes("W1-private-713"));
        assert.equal(await panel.locator(".pai-project-title, .pai-projects, .member-project-chips").count(), 0);
        assert.doesNotMatch(await panel.innerText(), /项目|Projects/);
        assert.equal(await panel.locator(".member-connector").count(), theme === "dark" ? 1 : 0);
        assert(await panel.locator(".panel-scroll").evaluate(el=>el.scrollWidth <= el.clientWidth));
        if (theme === "dark") {
          // The cached row stays visible while the failed read retries automatically.
          await panel.locator(".member-connector").getByText("Recovered",{exact:true}).waitFor();
          assert.equal(failConnectors,false);
          assert.equal(await panel.getByRole("alert").count(),0);
        }
        const connector = button(panel, t("添加连接器", "Add connector"));
        await connector.waitFor();
        if (theme === "light" || width < 768) for (const action of [add, connector]) {
          assert.equal(await action.innerText(), width<768?"":t("新建","New"));
          assert(await action.evaluate(el=>{
            const plus = el.querySelector("svg").getBoundingClientRect();
            const row = el.closest(".section");
            return el.clientHeight >= (innerWidth<768?44:34) && el.clientWidth >= 44 && plus.width === 16
              && (row.querySelector(".compact-row, .member-connector") !== null || row.offsetHeight <= 56);
          }));
        }
        await shot("info");
        await add.click();
        await modal.locator(".skill-picker-list").waitFor();
        await page.keyboard.press("Escape");
        await connector.click();
        await panel.getByRole("menuitem").first().waitFor();
        await shot("menu");
        await page.keyboard.press("Escape");
        await button(panel,t("派派更多操作","More Pai actions")).click();
        await button(page.locator(".agent-menu"),t("管理聊天记录","Manage chat history")).click();
        await add.waitFor({state:"hidden"});
        await panel.locator(".storage-topic").first().waitFor();
        await panel.locator(".storage-back").click();
        await add.waitFor();
        assert.doesNotMatch(await panel.innerText(), /项目|Projects/);
        assert.deepEqual(writes,[]);
        assert.equal(await page.evaluate(()=>!!window.blank),false);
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
          await button(panel, t("派派更多操作", "More Pai actions")).click();
          await button(page.locator(".agent-menu"), t("更换头像", "Change avatar")).click();
          const camera = modal.frameLocator("iframe");
          await camera.locator("#capture").click();
          await camera.locator("#save").click();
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
  const {selectCases} = require("../../shared/browser.cjs");
  const info = process.argv[2] === "info";
  const sizes = info ? [[1440,"light","zh"],[1024,"dark","en"],[390,"light","zh"],[320,"dark","en"]]
                     : [[1440,"light","zh"],[1440,"dark","en"],[390,"dark","zh"],[390,"light","en"]];
  const cases = selectCases(sizes.flatMap(([width,theme,lang]) => {
    const scenes = info ? ["info"] : ["save","retry","empty","unchanged","malformed"];
    if (!info && width >= 768) scenes.push("manual","link");
    return scenes.map(scene => [scene,width,theme,lang]);
  }));
  const browser = await chromium.launch({channel:"chrome", headless:true});
  try {
    for (const [scene,width,theme,lang] of cases) {
      const page = await browser.newPage({viewport:{width, height:width < 768 ? 844 : 900}, locale:lang === "zh" ? "zh-CN" : "en-US",
        colorScheme:theme, reducedMotion:"reduce", hasTouch:width < 768, serviceWorkers:"block"});
      try { await audit(page, scene, width, theme, lang); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
