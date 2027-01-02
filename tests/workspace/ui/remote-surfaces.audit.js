// VITE_MODE=remote production build, loopback preview and synthetic gateway only.
// SKIFF_QA_CASE=1440x900-dark-model-save python3 tests/run.py workspace/ui/remote-surfaces.audit.js
const assert = require("node:assert/strict");
const { selectMatrix } = require("../../shared/browser.cjs");
const cases = selectMatrix(
  ["1440x900", "1280x800", "1024x700", "820x1180", "390x844"],
  ["dark", "light"],
  ["login-close", "login-backdrop", "login-Escape", "member", "connector", "default", "proposal", "delete",
    "model-close", "model-backdrop", "model-Escape", "model-save", "search", "settings"],
);

function workspace() {
  const f = structuredClone(require("../../../packages/protocol/testdata/host-v1/http.json").complete.body);
  const n = f.nodes[0];
  n.default_worker_engine = null;
  n.capabilities.manage_cli = n.agent_probes[0].managed = false;
  n.engines.push("claude");
  n.agents.unshift({ ...n.agents[0], id: "e".repeat(32), engine: "claude", name: "Claude Code", model: "" });
  n.agent_probes.unshift({ ...n.agent_probes[0], engine: "claude", supports_chat: false,
    default_model: "fixture/reasoning", models: [{ id: "fixture/reasoning", supported_thinking_levels: ["low", "high"] }] });
  f.sessions = [{ id: f.onboarding.first_session_id, bot_id: f.bots[0].id, title: "主会话",
    is_main: true, updated_at: new Date().toISOString(), messages: [], unread_count: 0, status: "idle" }];
  return f;
}

module.exports = async (page) => {
  const results = [], errors = [], url = page.url();
  let fixture, writes;
  page.setDefaultTimeout(5000);
  page.on("console", msg => {
    if (msg.type() !== "error") return;
    if (msg.location().url.endsWith("/pai-create") && msg.text().includes("status of 409")) return;
    errors.push(msg.text());
  });
  page.on("pageerror", e => errors.push(e.message));
  await page.addInitScript(() => {
    window.authorizations = 0;
    window.skiffDesktop = {
      isDesktop: true, hostname: "Mock desktop",
      serverSettings: async () => ({ baseUrl: location.origin, clientId: "test" }),
      authSession: async () => JSON.parse(sessionStorage.getItem("audit.desktop.session")),
      runnerStatus: async () => ({ running: true, configured: true, node_id: "mock-local" }),
      configureRunner: async () => ({configured:true}), startRunner: async () => ({running:true}),
      readAvatarCache: async () => null,
      authorize: async () => { window.authorizations++; },
    };
    const fetch = window.fetch;
    window.fetch = (input, init) => {
      if (!String(input).includes("/notifications/stream")) return fetch(input, init);
      return new Response(new ReadableStream({start(c) {
        c.enqueue(new TextEncoder().encode('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n'));
      }}), {headers: {"Content-Type":"text/event-stream"}});
    };
  });
  await page.route("**/push/v1/devices/register", route => route.fulfill({ json: {} }));
  await page.route("**/api/**", route => {
    const req = route.request(), path = new URL(req.url()).pathname;
    const reply = json => route.fulfill({ json });
    const n = fixture.nodes[0];
    if (path === "/api/me") return reply({ subject: "test", user_id: "1".repeat(32) });
    if (/\/workspace(\/delta)?$/.test(path)) return reply(fixture);
    if (path.endsWith("/topics")) return reply({ main_session: fixture.sessions[0], items: [], has_more: false });
    if (path.endsWith("/secrets")) return reply({ node_id: n.node_id, online: true, secrets: [] });
    if (path.endsWith("/pai-delete")) {
      const input = req.postDataJSON(), card = fixture.sessions[0].messages[0];
      assert.deepEqual(input, {activity_id:card.id,task_id:"t",expected_revision:1,decision:"confirm"});
      writes.push(input.decision);
      card.card_status = "confirmed";
      card.question_card.revision = 2;
      fixture.bots = fixture.bots.filter(b => b.id !== card.question_card.target_id);
      n.host_bot_ids = n.host_bot_ids.filter(id => id !== card.question_card.target_id);
      return reply({deleted:true});
    }
    if (path.endsWith("/pai-create")) {
      const input = req.postDataJSON(), card = fixture.sessions[0].messages[0];
      assert.deepEqual(input, {activity_id:card.id,task_id:"t",expected_revision:1,decision:input.decision});
      writes.push(input.decision);
      if (input.decision === "preview") return reply({persona:"负责 Android 客户端开发与验证。"});
      assert.equal(input.decision, "confirm");
      if (writes.length === 2) return route.fulfill({status:409,json:{code:"PAI_HOST_OFFLINE",error:"untrusted detail"}});
      const id = "c".repeat(32);
      fixture.bots.push({...fixture.bots[0],id,name:"Android 开发工程师",kind:"member"});
      n.host_bot_ids.push(id);
      card.card_status = "confirmed";
      Object.assign(card.question_card,{bot_id:id,revision:2});
      return reply({id});
    }
    if (req.method() === "PATCH") {
      const body = req.postDataJSON();
      writes.push([path, body]);
      if (path === "/api/v1/nodes/" + n.node_id) return reply(Object.assign(n, body));
      if (path === "/api/v1/nodes/" + n.node_id + "/agents/" + n.agents[0].id) return reply(Object.assign(n.agents[0], body));
    }
    return reply([]);
  });
  const btn = (name, scope = page) => scope.getByRole("button", { name, exact: true });
  const top = page.locator("dialog[open]").last();
  async function check(el) {
    await el.scrollIntoViewIfNeeded();
    assert(await el.evaluate(e => {
      const r = e.getBoundingClientRect();
      return r.left >= -0.5 && r.top >= -0.5 && r.right <= innerWidth + 0.5 && r.bottom <= innerHeight + 0.5 &&
        e.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)) &&
        document.documentElement.scrollWidth <= innerWidth + 1;
    }), "outside viewport or obscured: " + el);
  }
  for (const [size, theme, action] of cases) {
    const capture = async () => {
      if (process.env.SKIFF_QA_DIR) await page.screenshot({path: process.env.SKIFF_QA_DIR + "/" + [size,theme,action].join("-") + ".png"});
    };
    const [width, height] = size.split("x").map(Number);
    const [scene, method] = action.split("-");
    fixture = workspace();
    writes = [];
    if (scene === "member" && width >= 768) {
      fixture.skills = ["需求梳理","接口设计","代码审查","自动化测试","发布检查","技术文档整理"]
        .map((name,i)=>({id:"skill-"+i,name,version:1}));
      fixture.bots[0].skill_ids = fixture.skills.map(s=>s.id);
    }
    if (scene === "proposal" || scene === "delete") {
      const session = fixture.sessions[0];
      session.messages = [{id:"a",session_id:session.id,role:"assistant",content:"",status:"sent",created_at:session.updated_at,
        question_card:{kind:"pai-create",title:"Android 开发工程师",description:"负责 Android 客户端开发。",device:"书房电脑",
          task_id:"t",activity_id:"a",revision:1,expires_at:"2099-01-01T00:00:00Z"}}];
      if (scene === "delete") {
        const id = "c".repeat(32);
        fixture.bots.push({...fixture.bots[0],id,name:"Android 开发工程师",kind:"member"});
        fixture.nodes[0].host_bot_ids.push(id);
        Object.assign(session.messages[0].question_card,{kind:"pai-delete",target_id:id});
      }
    }
    await page.setViewportSize({ width, height });
    await page.evaluate(({ theme, scene }) => {
      localStorage.setItem("skiff.theme", theme);
      localStorage.setItem("skiff.language", "zh");
      sessionStorage.clear();
      if (scene !== "login") sessionStorage.setItem("audit.desktop.session", JSON.stringify({
        token: "local-synthetic-fixture", email: "audit@example.test", name: "Test", expiresAt: Date.now() + 3600000,
      }));
    }, { theme, scene });
    await page.goto(url);
    await page.locator(scene === "login" ? ".login-screen" : ".app-shell").waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), theme);
    if (scene === "login") {
      await btn("发送验证码").waitFor();
      assert.equal(await page.evaluate(() => window.authorizations), 0);
      await btn("手机号登录").click();
      await page.locator("input[type=tel]").fill("12345");
      await page.getByRole("button", { name: /^选择国家或地区/ }).click();
      await top.locator(":focus").waitFor();
    } else if (scene === "delete") {
      await page.locator(".sidebar-pai-main").first().click();
      const confirm = btn("确认删除");
      await check(confirm);
      await check(btn("取消"));
      const card = page.locator(".question-card");
      assert.match(await card.innerText(), /删除派派.*Android 开发工程师[\s\S]*书房电脑[\s\S]*不可撤销/);
      assert(await confirm.evaluate(el => el.classList.contains("danger")));
      await capture();
      await confirm.click();
      await card.getByText("已删除", {exact:true}).waitFor();
      assert.equal(await card.locator("button").count(), 0);
      assert.deepEqual(writes, ["confirm"]);
      if (process.env.SKIFF_QA_DIR) await page.screenshot({path:process.env.SKIFF_QA_DIR+"/"+[size,theme,"deleted"].join("-")+".png"});
    } else if (scene === "proposal") {
      await page.locator(".sidebar-pai-main").first().click();
      const confirm = btn("确认创建");
      await confirm.waitFor();
      assert(await confirm.isDisabled());
      await btn("查看完整人设").click();
      await confirm.click();
      const alert = page.locator(".toast [role=alert]").filter({hasText:"设备暂不可用"});
      await alert.waitFor();
      await alert.evaluate(el => Promise.all(el.closest(".toast").getAnimations().map(a => a.finished)));
      assert(!(await page.locator("body").innerText()).includes("untrusted detail"));
      await capture();
      await confirm.click();
      await btn("打开对话").waitFor();
      assert.equal(await alert.count(), 0);
      assert.deepEqual(writes, ["preview","confirm","confirm"]);
    } else if (scene === "member" || scene === "connector") {
      await page.locator(".sidebar-pai-main").first().click();
      const expand=page.getByRole("button",{name:/^展开\s*派派详情$/});
      if(await expand.isVisible()) await expand.click();
      const memory = page.locator(".host-origin").filter({ hasText: "长期记忆" });
      await check(memory);
      assert.equal(await memory.locator("a,button,input,textarea,[role=button]").count(), 0);
      const panel=page.locator(".bot-panel");
      for (const label of ["添加技能", "添加连接器"]) {
        const add=btn(label,panel);
        await check(add);
        assert.equal(await add.innerText(),"新建");
        if (width < 768) {
          assert(await add.evaluate(el => el.clientWidth >= 44 && el.clientHeight >= 44 &&
            el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
        }
      }
      if (scene === "member" && width >= 768) {
        let previous=await btn("添加技能",panel).boundingBox();
        for(const [i,skill] of fixture.skills.entries()){
          const remove=btn("移除技能 "+skill.name,panel);
          await check(remove);
          const box=await remove.boundingBox();
          const step=box.y+box.height/2-previous.y-previous.height/2;
          assert(i ? step===36 : step<=40);
          assert(box.y>=previous.y+previous.height && box.width*box.height>=44*44);
          previous=box;
        }
        await btn("修改名称",panel).click();
        await top.locator("input").fill("取消修改");
        await btn("取消",top).click();
        await btn("更换头像",panel).click();
        await top.locator("iframe").waitFor();
        await btn("关闭",top).click();
        assert.deepEqual(writes,[]);
      }
      if (scene === "connector") {
        await btn("添加连接器").click();
        await check(page.locator(".connector-kind-menu"));
      }
    } else if (scene === "search" || scene === "settings") {
      await page.keyboard.press(scene === "search" ? "Control+k" : "Control+Comma");
      await check(top);
      if (scene === "search") await page.locator('[role=combobox]:focus').waitFor();
      await capture();
      await page.keyboard.press("Escape");
      await top.waitFor({state:"hidden"});
    } else {
      await btn("设备", page.locator(width < 768 ? ".mobile-nav" : ".rail")).click();
      if (width < 768) await page.getByText("书房电脑", {exact:true}).first().click();
      const row = page.locator(".agent-compact-row").filter({ hasText: scene === "default" ? /codex/i : /Claude/ });
      await row.locator(".agent-more").click();
      if (scene === "default") {
        await btn("设为默认",page.locator(".agent-menu")).click();
        await row.getByText("默认执行",{exact:true}).waitFor();
        assert.deepEqual(writes, [["/api/v1/nodes/desk-1", {default_worker_engine:"codex"}]]);
      } else {
        await btn("模型设置",page.locator(".agent-menu")).click();
        const model = top.getByLabel("模型"), thinking = top.getByLabel("思考");
        await check(model);
        await model.selectOption("fixture/reasoning");
        await check(thinking);
        await thinking.selectOption("high");
      }
    }
    if (method) {
      await check(top);
      await check(btn("关闭", top));
      await capture();
      if (method === "save") {
        await btn("保存", top).click();
        await page.getByText("fixture/reasoning · 高", { exact: true }).waitFor();
        assert.deepEqual(writes, [["/api/v1/nodes/desk-1/agents/" + "e".repeat(32), {model:"fixture/reasoning",thinking:"high"}]]);
      } else if (method === "close") await btn("关闭", top).click();
      else if (method === "backdrop") await page.mouse.click(1, 1);
      else await page.keyboard.press("Escape");
      await top.waitFor({state:"hidden"});
      assert(!await page.evaluate(() => document.documentElement.dataset.modalOpen));
      if (method !== "save") assert.deepEqual(writes, []);
      if (scene === "login") {
        assert.equal(await page.locator("input[type=tel]").inputValue(), "12345");
        await page.locator(".phone-input-row button:focus").waitFor();
      }
    }
    if (["member","connector","default"].includes(scene)) await capture();
    results.push([size, theme, action]);
  }
  return { results, failures: [], errors };
};
