// Run with a real Chrome via Playwright CLI:
// VITE_MODE=preview npm run dev -- --port 4179
// playwright-cli -s=skiff-audit open http://127.0.0.1:4179 --browser chrome
// playwright-cli -s=skiff-audit run-code --filename test/overlay-browser.audit.js
async (page, options = {}) => {
  page.setDefaultTimeout(6000);
  const results = [];
  const failures = [];
  const errors = [];
  const assert = (ok, message) => {
    if (!ok) throw new Error(message);
  };
  const widths = options.widths || [
    [1440, 900],
    [1280, 800],
    [1024, 700],
    [820, 1180],
    [390, 844],
  ];
  const themes = options.themes || ["dark", "light"];
  const url = page.url();
  const context = page.context();
  if (!options.realDesktop)
    await context.addInitScript(() => {
      window.skiffDesktop = {
        isDesktop: true,
        hostname: "Mock desktop",
        serverSettings: async () => ({
          baseUrl: "https://example.test",
          clientId: "skiff-client",
          proxyMode: "custom",
          proxyUrl: "http://127.0.0.1:7890",
        }),
        runnerStatus: async () => ({ running: true, configured: true, node_id:"node-mac" }),
        probeLocalAgents: async () => [{engine:"codex",label:"Codex",found:true,runnable:true,path:"/fixture/codex"},{engine:"claude",label:"Claude Code",found:false,runnable:false},{engine:"agy",label:"Agy",found:false,runnable:false},{engine:"pi",label:"Pi",found:false,runnable:false},{engine:"zcode",label:"ZCode",found:false,runnable:false}],
        readAvatarCache: async () => null,
        writeAvatarCache: async () => true,
      };
    });
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  page.on("pageerror", (error) => errors.push(error.message));
  const btn = (name, scope = page) =>
    scope.getByRole("button", { name, exact: true });
  const textBtn = (name, scope = page) => scope.getByRole("button", { name });
  const opened = () => page.locator("dialog[open]");
  const top = () => opened().last();
  const sidebar = () => page.locator(".context-sidebar");
  const panel = () => page.locator(".bot-panel");
  const detail = () => page.locator(".main-area");
  let lastClicked;
  const click = async (loc) => {
    await loc.click({ timeout: 2200 });
    lastClicked = loc;
  };
  const cleanup = async () => {
    for (let i = 0; i < 4 && (await opened().count()); ++i) {
      await page.keyboard.press("Escape");
      await page.waitForTimeout(40);
    }
    assert((await opened().count()) === 0, "stale dialog before navigation");
    if (await page.locator(".account-menu").count())
      await page.keyboard.press("Escape");
  };
  let mobile, narrow, label;
  const checkPage = async () => {
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
      "page horizontal overflow",
    );
    assert(
      (await page.locator("dialog:not([open])").count()) === 0,
      "closed overlay left in DOM",
    );
    const locks = await page.evaluate(
      () => document.documentElement.dataset.modalOpen === "true",
    );
    assert(locks === (await opened().count()) > 0, "scroll lock mismatch");
  };
  async function rect(locator, name, hit = true) {
    const bound = await locator.evaluate((el, hit) => {
      const r = el.getBoundingClientRect(),
        x = (r.left + r.right) / 2,
        y = (r.top + r.bottom) / 2;
      const elem = document.elementFromPoint(x, y);
      return {
        left: r.left,
        right: r.right,
        top: r.top,
        bottom: r.bottom,
        width: r.width,
        height: r.height,
        w: innerWidth,
        h: innerHeight,
        hit: !hit || el.contains(elem),
      };
    }, hit);
    assert(
      bound.width > 0 &&
        bound.height > 0 &&
        bound.left >= -0.5 &&
        bound.top >= -0.5 &&
        bound.right <= bound.w + 0.5 &&
        bound.bottom <= bound.h + 0.5,
      name + " outside viewport: " + JSON.stringify(bound),
    );
    if (hit)
      assert(bound.hit, name + " not clickable: " + JSON.stringify(bound));
    return bound;
  }
  async function ensureList() {
    if (mobile && !(await sidebar().count())) {
      const detailButton = page.getByRole("button", { name: /^打开.*列表$/ });
      await click(detailButton.first());
    }
    await sidebar().waitFor({ state: "visible", timeout: 2200 });
  }
  async function section(name, match) {
    await cleanup();
    if (mobile) {
      const nav = page.locator(".mobile-nav");
      if (["项目", "Items", "Pai"].includes(name)) await click(btn(name, nav));
      else {
        await click(btn("我的", nav));
        await click(btn(name, detail()));
      }
    } else
      await click(
        btn(name === "Items" ? "待办 / 事项" : name, page.locator(".rail")),
      );
    if (match) {
      await ensureList();
      await click(textBtn(match, sidebar()).first());
    }
  }
  async function account() {
    await cleanup();
    if (mobile) await click(btn("我的", page.locator(".mobile-nav")));
    else await click(btn("用户菜单"));
  }
  async function botSetup() {
    await section("Pai", /开发派派/);
    if (!(await panel().count())) await click(btn("展开 派派详情"));
  }
  async function inspectDialog(title, closeLabel = "关闭") {
    const dl = top();
    await dl.waitFor({ state: "visible", timeout: 2200 });
    const actual = await dl.getAttribute("aria-label");
    if (actual)
      assert(actual === title, "expected " + title + " got " + actual);
    else
      assert(
        (await dl
          .getByRole("heading", { name: title, exact: true })
          .count()) === 1,
        "expected modal " + title,
      );
    assert(
      await dl.evaluate((el) => el.parentElement === document.body),
      "overlay not portalled",
    );
    const box = await rect(dl, title, false);
    await rect(btn(closeLabel, dl), title + " close");
    const footer = dl.locator(".modal-footer button");
    for (let i = 0; i < (await footer.count()); i++)
      await rect(
        footer.nth(i),
        title + " footer " + i,
        !(await footer.nth(i).isDisabled()),
      );
    assert(
      await dl.evaluate((el) => el.contains(document.activeElement)),
      title + " focus escaped dialog",
    );
    for (const select of await dl.locator(".modal-body select").all()) {
      await select.evaluate((el) =>
        el.scrollIntoView({ block: "center", behavior: "instant" }),
      );
      await rect(select, title + " native select");
      assert((await select.locator("option").count()) > 0, "empty selector");
    }
    const scrollBody = dl.locator(".modal-body");
    if (await scrollBody.count()) {
      await scrollBody.evaluate((el) => {
        el.scrollTop = el.scrollHeight;
      });
      await rect(btn(closeLabel, dl), title + " close after scroll");
      for (let i = 0; i < (await footer.count()); i++)
        await rect(
          footer.nth(i),
          title + " footer after scroll " + i,
          !(await footer.nth(i).isDisabled()),
        );
      await scrollBody.evaluate((el) => {
        el.scrollTop = 0;
      });
    }
    await checkPage();
    return box;
  }
  async function testDialog(title, open, closeLabel = "关闭") {
    for (const method of ["close", "backdrop", "Escape"]) {
      try {
        await open();
        const opener = lastClicked;
        const before = await opened().count();
        assert(before > 0, "no dialog after opening " + title);
        const box = await inspectDialog(title, closeLabel);
        if (title === "新建项目" && method === "close") {
          const header = await top().locator(".modal-title h2").boundingBox();
          await page.mouse.move(header.x + 3, header.y + header.height / 2);
          await page.mouse.down();
          await page.mouse.move(1, 1, { steps: 5 });
          await page.mouse.up();
          assert(
            (await opened().count()) === before,
            "dragging from dialog to backdrop unexpectedly dismissed",
          );
          results.push([label, title, "drag selection", "PASS"]);
        }
        if (method === "close") await click(btn(closeLabel, top()));
        if (method === "Escape") await page.keyboard.press("Escape");
        if (method === "backdrop") {
          const left = box.left > 2 ? 1 : box.w - 2;
          const y = box.top > 2 ? 1 : Math.min(box.bottom - 2, 20);
          // Native backdrop hit is outside the dialog rectangle.
          await page.mouse.click(left, y);
        }
        await page.waitForTimeout(35);
        assert(
          (await opened().count()) === before - 1,
          "close did not pop exactly one layer",
        );
        await checkPage();
        // A trial click checks the actual hit target/absence of a lingering
        // overlay without firing potentially destructive underlying actions.
        let target = opener;
        if (!mobile && ["全局模型 / API 设置", "服务器与代理"].includes(title))
          target = btn("用户菜单");
        if (title === "派派详情") target = btn("展开 派派详情");
        if (
          target &&
          (await target.count()) === 1 &&
          (await target.isVisible())
        )
          await target.click({ trial: true, timeout: 2200 });
        results.push([label, title, method, "PASS"]);
      } catch (error) {
        failures.push([label, title, method, error.message]);
        await cleanup().catch(() => {});
      }
    }
  }
  const cases = [
    [
      "新建项目",
      async () => {
        await section("项目");
        await ensureList();
        await click(btn("新建项目", sidebar()).first());
      },
    ],
    [
      "新建项目组",
      async () => {
        await section("项目");
        await ensureList();
        await click(btn("新建项目组", sidebar()).first());
      },
    ],
    [
      "新建派派",
      async () => {
        await section("Pai");
        await ensureList();
        await click(btn("添加派派", sidebar()).first());
      },
    ],
    [
      "新建 / 导入 Skill",
      async () => {
        await section("Skills");
        await ensureList();
        await click(btn("新建 Skill", sidebar()).first());
      },
    ],
    [
      "添加飞书机器人",
      async () => {
        await section("连接器");
        await ensureList();
        await click(btn("添加飞书机器人", sidebar()).first());
      },
    ],
    [
      "取消事项",
      async () => {
        await section("Items", /确认一期交付范围/);
        await click(btn("取消事项", detail()));
      },
    ],
    [
      "确认删除项目",
      async () => {
        await section("项目", /PaiCo Web/);
        await click(btn("删除项目", detail()));
      },
    ],
    [
      "确认删除派派",
      async () => {
        await section("项目", /PaiCo Web/);
        await click(
          detail()
            .getByRole("button", { name: "删除派派", exact: true })
            .last(),
        );
      },
    ],
    [
      "编辑项目派派",
      async () => {
        await section("项目", /PaiCo Web/);
        await click(btn("编辑", detail()).last());
      },
    ],
    [
      "确认解散项目组",
      async () => {
        await section("项目", /测试项目组/);
        await click(btn("解散项目组", detail()));
      },
    ],
    [
      "删除 Skill？",
      async () => {
        await section("Skills", /代码审查/);
        await click(btn("删除 Skill", detail()).first());
      },
    ],
    [
      "添加 Agent",
      async () => {
        await section("设备", /MacBook Pro/);
        await click(btn("添加智能体", detail()));
      },
    ],
    [
      "删除智能体",
      async () => {
        await section("设备", /MacBook Pro/);
        await click(detail().locator(".agent-more").last());
        await click(btn("删除",page.locator(".agent-menu")));
      },
    ],
    [
      "删除设备",
      async () => {
        await section("设备", /MacBook Pro/);
        await click(detail().locator(".node-more"));
        await click(btn("删除设备", page.locator(".node-menu")));
      },
    ],
    [
      "模型设置",
      async () => {
        await section("设备", /MacBook Pro/);
        await click(detail().locator(".agent-more").first());
        await click(btn("模型设置",page.locator(".agent-menu")));
      },
    ],
    [
      "选择派派头像",
      async () => {
        await botSetup();
        await click(btn("更换头像", panel()));
      },
    ],
    [
      "确认删除会话",
      async () => {
        await botSetup();
        await click(btn("删除会话 派派协作 MVP 产品计划", panel()));
      },
    ],
    [
      "全局模型 / API 设置",
      async () => {
        await account();
        await click(btn("全局模型 / API 设置"));
      },
    ],
    [
      "服务器与代理",
      async () => {
        await account();
        await click(btn("服务器与代理"));
      },
    ],
  ];
  for (const [requestedWidth, requestedHeight] of widths)
    for (const theme of themes) {
      if (options.setViewport)
        await options.setViewport(requestedWidth, requestedHeight);
      else
        await page.setViewportSize({
          width: requestedWidth,
          height: requestedHeight,
        });
      const { width, height } = await page.evaluate(() => ({
        width: innerWidth,
        height: innerHeight,
      }));
      mobile = width < 768;
      narrow = width < 1200;
      label = width + "x" + height + " " + theme;
      await page.goto(url);
      await page.locator(".app-shell").waitFor();
      await page.evaluate(async (theme) => {
        const { previewSeed } = await import("/src/api/seed.ts");
        const { previewGroup } = await import("/src/api/bootstrap.ts");
        const state = previewGroup(previewSeed(), {
          name: "测试项目组",
          description: "audit",
          project_ids: ["project-server", "project-notes"],
        });
        state.nodes.find((n) => n.node_id === "node-mac").local = true;
        state.sessions.find(
          (s) => s.session_id === "session-launch",
        ).needs_you = true;
        localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
        localStorage.setItem("skiff.theme", theme);
      }, theme);
      await page.reload();
      await page.locator(".app-shell").waitFor();
      for (const [title, open] of cases) await testDialog(title, open);
      if (mobile)
        await testDialog(
          "派派列表",
          async () => {
            await section("Pai");
            await ensureList();
          },
          "关闭列表",
        );
      if (narrow) await testDialog("派派详情", botSetup, "折叠 派派详情");
      if (!mobile) {
        for (const method of ["toggle", "outside", "Escape"]) {
          try {
            await account();
            const menu = page.locator(".account-menu");
            await rect(menu, "account popover", false);
            for (const button of await menu.getByRole("button").all())
              await rect(button, "account action");
            if (method === "Escape") await page.keyboard.press("Escape");
            else if (method === "toggle") await click(btn("用户菜单"));
            else await page.mouse.click(width - 2, 2);
            assert((await menu.count()) === 0, "account popover did not close");
            await btn("用户菜单").click({ trial: true, timeout: 2200 });
            await checkPage();
            results.push([label, "用户菜单", method, "PASS"]);
          } catch (error) {
            failures.push([label, "用户菜单", method, error.message]);
          }
        }
      }
      // The following surfaces are inline, not dialogs. Verify their controls
      // and absence after close (native file picker is covered by file upload).
      for (const [name, op, cl, selector] of [
        ["远程终端", "开启终端", "关闭终端", ".remote-terminal"],
        ["远程桌面", "远程桌面", "断开桌面", ".desktop-preview"],
      ]) {
        try {
          await section("设备", /MacBook Pro/);
          await click(detail().locator(".node-more"));
          await click(btn(op, page.locator(".node-menu")));
          const surface = page.locator(selector);
          await surface.waitFor({ state: "visible", timeout: 2500 });
          await surface.evaluate((el) =>
            el.scrollIntoView({ block: "center", behavior: "instant" }),
          );
          await page.waitForTimeout(250);
          await rect(surface, name, false);
          await btn(cl, detail()).evaluate((el) =>
            el.scrollIntoView({ block: "center", behavior: "instant" }),
          );
          await rect(btn(cl, detail()), name + " close");
          await click(btn(cl, detail()));
          assert((await surface.count()) === 0, "inline session did not close");
          await click(detail().locator(".node-more"));
          await btn(op, page.locator(".node-menu")).click({ trial: true, timeout: 2200 });
          await page.keyboard.press("Escape");
          await checkPage();
          results.push([label, name, "inline close", "PASS"]);
        } catch (error) {
          failures.push([label, name, "inline close", error.message]);
        }
      }
      try {
        await section("设备", /MacBook Pro/);
        await click(detail().locator(".agent-more").first());
        await click(btn("模型设置",page.locator(".agent-menu")));
        const select = top().getByLabel("思考");
        await rect(select, "native select control");
        await select.selectOption("medium");
        assert(
          (await select.inputValue()) === "medium",
          "native selector value did not update",
        );
        await page.keyboard.press("Escape");
        assert(
          (await opened().count()) === 0,
          "native select form did not close",
        );
        results.push([label, "原生下拉选择", "select+Escape", "PASS"]);
      } catch (error) {
        failures.push([label, "原生下拉选择", "select+Escape", error.message]);
        await cleanup().catch(() => {});
      }
      try {
        await section("设备", /MacBook Pro/);
        const codexRow=detail().locator(".agent-compact-row").filter({hasText:/codex/i});
        await click(codexRow.locator(".agent-more"));
        await click(btn("设为默认",page.locator(".agent-menu")));
        await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).nodes.find(n=>n.node_id==="node-mac").default_worker_engine==="codex");
        assert((await codexRow.getByText("默认执行",{exact:true}).count())===1,"default worker did not update");
        await click(detail().locator(".agent-more").first());
        await click(btn("设为默认",page.locator(".agent-menu")));
        await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).nodes.find(n=>n.node_id==="node-mac").default_worker_engine===null);
        await click(detail().locator(".agent-more").first());
        await click(btn("模型设置",page.locator(".agent-menu")));
        const model=top().getByLabel("模型",{exact:false});
        const think=top().getByLabel("思考");
        await model.selectOption("preview/reasoning");
        await think.selectOption("high");
        await click(btn("保存",top()));
        await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).nodes.find(n=>n.node_id==="node-mac").agents.find(a=>a.kind==="pi").model==="preview/reasoning");
        assert((await opened().count())===0,"model dialog did not close on save");
        assert((await detail().getByText("preview/reasoning · high",{exact:true}).count())===1,"saved managed model not displayed");
        await checkPage();
        const external=detail().locator(".member-row").filter({hasText:/codex/i});
        await click(external.locator(".agent-more"));
        await click(btn("模型设置",page.locator(".agent-menu")));
        await top().getByLabel("名称").fill("codex");
        await top().getByLabel("模型",{exact:true}).fill("fixture/external");
        await top().getByLabel("思考",{exact:true}).selectOption("medium");
        await click(btn("保存",top()));
        await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).nodes.find(n=>n.node_id==="node-mac").agents.find(a=>a.kind==="codex").model==="fixture/external");
        assert((await opened().count())===0,"external Agent dialog did not close on save");
        assert((await external.getByText("fixture/external · medium",{exact:true}).count())===1,"external Agent settings not reflected");
        await checkPage();
        results.push([label,"默认智能体 / 托管与外部模型","select+save","PASS"]);

      } catch(error) {
        failures.push([label,"默认智能体 / 托管模型","select+save",error.message]);
        await cleanup().catch(()=>{});
      }
      try {
        await section("Pai");
        await ensureList();
        await click(btn("添加派派", sidebar()).first());
        await top().getByLabel("名称").fill("审计测试派派");
        await click(btn("创建", top()));
        await page
          .locator("dialog")
          .waitFor({ state: "detached", timeout: 2500 });
        await detail()
          .getByPlaceholder("给 审计测试派派 发消息…")
          .waitFor({ timeout: 2500 });
        await checkPage();
        results.push([label, "新建派派", "submit", "PASS"]);
      } catch (error) {
        failures.push([label, "新建派派", "submit", error.message]);
        await cleanup().catch(() => {});
      }
      console.log(
        label,
        "passes",
        results.filter((r) => r[0] === label).length,
        "failures",
        failures.filter((r) => r[0] === label).length,
      );
    }
  return { results, failures, errors };
}
