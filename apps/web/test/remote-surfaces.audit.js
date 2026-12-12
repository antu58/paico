// Production remote bundle with local, synthetic gateway fixtures only.
// VITE_MODE=remote VITE_BASE_PATH=/skiff/ VITE_API_BASE=/ npm run build
// VITE_BASE_PATH=/skiff/ npm run preview -- --port 4180
// playwright-cli -s=skiff-remote open http://127.0.0.1:4180/skiff/ --browser chrome
// playwright-cli -s=skiff-remote run-code --filename test/remote-surfaces.audit.js
async (page) => {
  page.setDefaultTimeout(2500);
  const results = [],
    failures = [],
    errors = [];
  const url = page.url(),
    context = page.context();
  const assert = (yes, msg) => {
    if (!yes) throw Error(msg);
  };
  const fixture = {
    bots: [
      {
        id: "secretary",
        kind: "secretary",
        name: "测试小秘书",
        avatar: "mascot:A1",
        persona: "测试",
        memory: "# 测试记忆",
        model: "mock",
        default_node_id: "cloud",
        default_engine: "pi",
        skill_ids: [],
      },
    ],
    projects: [
      {
        id: "independent",
        name: "独立测试项目",
        description: "test",
        node_ids: ["cloud"],
        bot_ids: ["secretary"],
      },
      {
        id: "grouped1",
        name: "组内项目一",
        description: "test",
        group_id: "group",
        node_ids: ["cloud"],
        bot_ids: ["secretary"],
      },
      {
        id: "grouped2",
        name: "组内项目二",
        description: "test",
        group_id: "group",
        node_ids: ["cloud"],
        bot_ids: ["secretary"],
      },
    ],
    groups: [
      {
        id: "group",
        name: "测试项目组",
        description: "test",
        manager_bot_id: "secretary",
        project_ids: ["grouped1", "grouped2"],
      },
    ],
    nodes: [
      {
        node_id: "cloud",
        name: "Cloud",
        device_type: "cloud",
        online: true,
        owned: true,
        supports_agents: true,
        agents: [{ id: "agent", engine: "pi", enabled: true, is_builtin: true, ready: true }],
      },
      {
        node_id: "desktop-a",
        name: "测试桌面设备",
        device_type: "desktop",
        online: true,
        owned: true,
        supports_agents: true,
        default_worker_engine: null,
        agents: [
          { id: "builtin", engine: "builtin_pi", name: "默认", enabled: true, is_builtin: true, ready: true, auth_status: "authenticated" },
          { id: "codex", engine: "codex", name: "Codex", enabled: true, ready: true },
        ],
      },
    ],
    skills: [],
    items: [],
    workers: [],
    sessions: [],
  };
  await context.addInitScript(() => {
    window.__skiffAuditAuthorizeCalls = 0;
    window.skiffDesktop = {
      isDesktop: true,
      hostname: "Mock desktop",
      serverSettings: async () => ({
        baseUrl: "https://example.test",
        clientId: "skiff-client",
        proxyMode: "custom",
        proxyUrl: "http://127.0.0.1:7890",
      }),
      runnerStatus: async () => ({ running: false, configured: false }),
      readAvatarCache: async () => null,
      authorize: async () => { window.__skiffAuditAuthorizeCalls++; },
    };
  });
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/me")
      return route.fulfill({ json: { subject: "test", user_id: "test" } });
    if (path === "/api/v1/workspace") return route.fulfill({ json: fixture });
    if(path === "/api/v1/llm/v1/models"){
      assert(route.request().headers().authorization === "Bearer local-synthetic-fixture", "managed catalog must use bearer");
      return route.fulfill({json:{object:"list",default_model:"fixture/standard",data:[{id:"fixture/standard",object:"model",owned_by:"fixture"},{id:"fixture/reasoning",object:"model",owned_by:"fixture"}]}});
    }
    if(route.request().method()==="PATCH" && path==="/api/v1/nodes/desktop-a"){
      const body=route.request().postDataJSON();
      assert(Object.keys(body).length===1 && "default_worker_engine" in body,"unexpected default worker payload");
      const node=fixture.nodes.find(n=>n.node_id==="desktop-a");
      node.default_worker_engine=body.default_worker_engine;
      return route.fulfill({json:node});
    }
    if(route.request().method()==="PATCH" && path==="/api/v1/nodes/desktop-a/agents/builtin"){
      const body=route.request().postDataJSON();
      assert(Object.keys(body).sort().join(",")==="model,thinking","protected Agent payload must contain only model/think");
      const agent=fixture.nodes.find(n=>n.node_id==="desktop-a").agents[0];
      Object.assign(agent,body);
      return route.fulfill({json:agent});
    }
    if (path === "/api/v1/bot-avatars") return route.fulfill({ json: [] });
    return route.fulfill({ json: [] });
  });
  await page.route("**/notifications/stream", (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: "event: audit-heartbeat\ndata: {}\n\n",
    }),
  );
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(msg.text());
  });
  page.on("pageerror", (e) => errors.push(e.message));
  const btn = (name, scope = page) =>
    scope.getByRole("button", { name, exact: true });
  const detail = () => page.locator(".main-area");
  const click = async (l) => l.click({ timeout: 2500 });
  let mobile, label;
  const top = () => page.locator("dialog[open]").last();
  const closeAll = async () => {
    for (let i = 0; i < 4 && (await top().count()); i++)
      await page.keyboard.press("Escape");
    if (await page.locator(".account-menu").count())
      await page.keyboard.press("Escape");
  };
  async function rect(locator, name) {
    await locator.evaluate((el) =>
      el.scrollIntoView({ block: "center", behavior: "instant" }),
    );
    const b = await locator.evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        x: r.left,
        y: r.top,
        right: r.right,
        bottom: r.bottom,
        w: r.width,
        h: r.height,
        vw: innerWidth,
        vh: innerHeight,
        hit: el.contains(
          document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2),
        ),
      };
    });
    assert(
      b.x >= -0.5 &&
        b.y >= -0.5 &&
        b.right <= b.vw + 0.5 &&
        b.bottom <= b.vh + 0.5 &&
        b.w > 0 &&
        b.h > 0 &&
        b.hit,
      name + " geometry " + JSON.stringify(b),
    );
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
      "horizontal scroll",
    );
    return b;
  }
  async function openPage(name, item) {
    await closeAll();
    if (mobile) {
      if (name === "项目" || name === "Pai")
        await click(btn(name, page.locator(".mobile-nav")));
      else {
        await click(btn("我的", page.locator(".mobile-nav")));
        await click(btn(name, detail()));
      }
      if (!(await page.locator(".context-sidebar").count()))
        await click(page.getByRole("button", { name: /^打开.*列表$/ }).first());
    } else await click(btn(name, page.locator(".rail")));
    if (item)
      await click(
        page
          .locator(".context-sidebar")
          .getByRole("button", { name: item })
          .first(),
      );
  }
  async function run(name, work) {
    try {
      await work();
      results.push([label, name, "PASS"]);
    } catch (error) {
      failures.push([label, name, error.message]);
      await closeAll().catch(() => {});
    }
  }
  async function dialogMethods(title, open) {
    for (const method of ["close", "backdrop", "Escape"])
      await run(title + " " + method, async () => {
        await open();
        await top()
          .getByRole("heading", { name: title, exact: true })
          .waitFor({ timeout: 2500 });
        await rect(btn("关闭", top()), title + " close");
        const b = await top().boundingBox();
        assert(
          b.x >= 0 &&
            b.y >= 0 &&
            b.x + b.width <= (await page.evaluate(() => innerWidth)) &&
            b.y + b.height <= (await page.evaluate(() => innerHeight)),
          "dialog exceeds viewport",
        );
        if (method === "close") await click(btn("关闭", top()));
        else if (method === "backdrop") await page.mouse.click(1, 1);
        else await page.keyboard.press("Escape");
        assert(!(await page.locator("dialog").count()), "residual dialog");
        assert(
          !(await page.evaluate(
            () => document.documentElement.dataset.modalOpen,
          )),
          "residual scroll lock",
        );
      });
  }
  for (const [width, height] of [
    [1440, 900],
    [1280, 800],
    [1024, 700],
    [820, 1180],
    [390, 844],
  ])
    for (const theme of ["dark", "light"]) {
      mobile = width < 768;
      label = width + "x" + height + " " + theme;
      await page.setViewportSize({ width, height });
      await page.goto(url);
      await page.evaluate((theme) => {
        localStorage.setItem("skiff.theme", theme);
        sessionStorage.clear();
      }, theme);
      await page.reload();
      await page.locator(".login-screen").waitFor();
      await btn("发送验证码").waitFor();
      assert(await page.evaluate(() => window.__skiffAuditAuthorizeCalls === 0), "desktop must not auto-start SSO");
      await dialogMethods("服务器与代理", () => click(btn("服务器接入")));
      await page.evaluate(() =>
        sessionStorage.setItem(
          "skiff.auth.session",
          JSON.stringify({
            token: "local-synthetic-fixture",
            email: "audit@example.test",
            name: "Test",
            expiresAt: Date.now() + 3600000,
          }),
        ),
      );
      await page.reload();
      await page.locator(".app-shell").waitFor();
      const account = async () => {
        await closeAll();
        if (mobile) await click(btn("我的", page.locator(".mobile-nav")));
        else await click(btn("用户菜单"));
        await click(btn("全局模型 / API 设置"));
      };
      await dialogMethods("全局模型 / API 设置", account);
      await run("目标派派 / 共享项目", async () => {
        await openPage("连接器", /测试连接器/);
        for (const name of ["目标派派", "共享项目（只读必填）"]) {
          const l = detail().getByLabel(name);
          await rect(l, name);
          assert(
            (await l.locator("option").count()) >= 2,
            "missing fixture options",
          );
        }
      });
      await run("设备 / 所属项目组", async () => {
        await openPage("项目", /独立测试项目/);
        for (const name of ["选择设备", "所属项目组"]) {
          const l = detail().getByLabel(name);
          await rect(l, name);
          assert((await l.locator("option").count()) > 0, "missing options");
        }
      });
      await run("选择独立项目", async () => {
        await openPage("项目", /测试项目组/);
        const l = detail().getByLabel("选择独立项目");
        await rect(l, "选择独立项目");
        assert(
          (await l.locator("option").count()) >= 2,
          "missing independent project",
        );
      });
      await run("会话 / 思考强度 / 默认 Agent / 只读记忆", async () => {
        await openPage("Pai", /测试小秘书/);
        if (await btn("展开 派派详情").count())
          await click(btn("展开 派派详情"));
        const panel = page.locator(".bot-panel");
        for (const name of ["思考强度", "默认工作 Agent"]) {
          const l = panel.getByLabel(name,{exact:true});
          await rect(l, name);
          assert((await l.locator("option").count()) > 0, "missing options");
        }
        await click(btn("记忆", panel));
        await panel
          .getByRole("heading", { name: "MEMORY.md（只读）" })
          .scrollIntoViewIfNeeded();
        assert(
          (await panel.getByRole("heading", {name:"MEMORY.md（只读）"}).count())===1 && (await panel.locator("textarea").count())===0,
          "memory is not visibly read-only",
        );
        if (await top().count()) await page.keyboard.press("Escape");
        await rect(detail().getByLabel("切换会话"), "切换会话");
      });
      await run("设备默认 Worker / 托管模型配置", async() => {
        await openPage("设备", /测试桌面设备/);
        const codexRow=detail().locator(".agent-compact-row").filter({hasText:/codex/i});
        await click(codexRow.locator(".agent-more"));
        await click(btn("设为默认",page.locator(".agent-menu")));
        await codexRow.getByText("默认执行",{exact:true}).waitFor();
        assert(fixture.nodes.find(n=>n.node_id==="desktop-a").default_worker_engine==="codex","default worker PATCH did not persist");
        const openModel=async()=>{await click(detail().locator(".agent-more").first());await click(btn("模型设置",page.locator(".agent-menu")));};
        await dialogMethods("模型设置",openModel);
        await openModel();
        const model=top().getByLabel("模型",{exact:false});
        await model.locator("option[value=\"fixture/reasoning\"]").waitFor({state:"attached"});
        await rect(model,"managed model select");
        await model.selectOption("fixture/reasoning");
        const thinking=top().getByLabel("思考");
        await rect(thinking,"thinking select");
        await thinking.selectOption("high");
        await click(btn("保存",top()));
        await page.locator("dialog").waitFor({state:"detached"});
        assert((await detail().getByText("fixture/reasoning · high",{exact:true}).count())===1,"saved model not shown");
        const n=fixture.nodes.find(n=>n.node_id==="desktop-a");
        n.default_worker_engine=null;
        n.agents[0].model="";
        n.agents[0].thinking="";
      });
      await closeAll();
    }
  return { results, failures, errors };
}
