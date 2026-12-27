// VITE_MODE=preview VITE_GATEWAY_URL=http://127.0.0.1:1 npm --prefix apps/web run dev -- --port 46119 --strictPort
// Build apps/desktop, then run with Playwright on NODE_PATH. Only the MCP client
// uses remote.ts. All API traffic is intercepted before it leaves the renderer.
const assert = require("node:assert/strict");
const { chromium, _electron } = require("playwright");
const { mkdirSync, mkdtempSync, rmSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { tmpdir } = require("node:os");

// Full release matrix requires --all. Otherwise select exactly one scene.
const args = process.argv.slice(2);
const all = args.length === 1 && args[0] === "--all";
const [platform, appearance, scene] = all ? [] : args;
const target = process.env.SKIFF_QA_TARGET ?? "both";
assert(["chrome", "electron", "both"].includes(target));
assert(all || args.length === 3 && process.env.SKIFF_QA_TARGET === undefined &&
  ["chrome", "mobile", "electron"].includes(platform) && ["light", "dark"].includes(appearance) &&
  ["retry", "add", "refresh", "toggle", "delete"].includes(scene),
  "Expected: <chrome|mobile|electron> <light|dark> <retry|add|refresh|toggle|delete> or --all");

const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:46119/");
assert(base.protocol === "http:" && base.hostname === "127.0.0.1");
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, { recursive: true });

async function fixture(page, app, theme, lang) {
  const url = app ? new URL(page.url()) : base;
  assert.equal(url.hostname, "127.0.0.1");
  const session = { token: "fixture-only", loginId: "qa", expiresAt: Date.now() + 900000 };
  await page.addInitScript(({ theme, lang }) => {
    performance.setResourceTimingBufferSize(2000);
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
  }, { theme, lang });
  await page.route("**/*", route => {
    const request = new URL(route.request().url());
    return request.origin === url.origin && !request.pathname.startsWith("/api/")
      ? route.continue() : route.abort();
  });
  await page.goto(url.href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  const setSession = async session => {
    if (app) await app.evaluate(({ BrowserWindow }, session) =>
      BrowserWindow.getAllWindows()[0].webContents.send("skiff:auth-state-changed", {
        status: "authenticated", session
      }), session);
    else await page.evaluate(value => sessionStorage.setItem("skiff.auth.session", JSON.stringify(value)), session);
  };
  await setSession(session);
  await page.evaluate(async () => {
    const loaded = path => performance.getEntriesByType("resource").find(r => new URL(r.name).pathname === path).name;
    const { api } = await import(loaded("/src/api/index.ts"));
    if (api.mode !== "preview") throw Error("Requires Preview");
    const { createRemoteApi } = await import(loaded("/src/api/remote.ts"));
    api.mcp = createRemoteApi("").mcp;
  });

  const path = "/api/v1/mcp-servers";
  const tools = [
    { name: "forecast", description: lang === "zh" ? "按城市查询未来一周的天气。" : "Check the weekly forecast for a city." },
    { name: "history", description: "<b>Plain text</b> https://example.invalid " + "Monthly climate averages. ".repeat(20) }
  ];
  // Keep only metadata, never request bodies or authentication values.
  const qa = { requests: [], error: null };
  let row = ["refresh", "toggle", "delete"].includes(scene) ? {
    id: "mcp_a", name: "Weather", url: "https://weather.example.org/mcp", enabled: true,
    version: 1, header_names: [], tools, tools_synced_at: new Date().toISOString()
  } : undefined;
  await page.route(url.origin + path + "**", async route => {
    const req = route.request(), method = req.method();
    const suffix = new URL(req.url()).pathname.slice(path.length);
    const body = req.postDataJSON();
    const { headers, expected_version, ...fields } = body || {};
    qa.requests.push({
      method, suffix, fields: body && Object.keys(body).sort(), expected_version,
      headers: headers && Object.keys(headers), authenticated: !!req.headers().authorization,
      client: req.headers()["x-skiff-client"],
    });
    if (qa.hold) await qa.hold;
    if (qa.error) {
      const [status, code] = qa.error;
      qa.error = null;
      if (code === "VERSION_CONFLICT") row = { ...row, version: row.version + 1, name: "Weather v3" };
      if (!status) return route.abort("internetdisconnected");
      return route.fulfill({ status, json: { code, message: "private-upstream-error" } });
    }
    if (method === "GET") return route.fulfill({ json: row && !qa.changedAccount ? [row] : [] });
    if (method === "DELETE") {
      row = undefined;
      return route.fulfill({ status: 204 });
    }
    if (suffix && method === "PATCH" && expected_version !== row.version)
      return route.fulfill({ status: 409, json: { code: "VERSION_CONFLICT" } });
    row = {
      id: "mcp_a", header_names: [], ...row, ...fields,
      ...(headers ? { header_names: Object.keys(headers) } : {}),
      version: (row?.version || 0) + 1, tools: qa.empty ? [] : tools,
      tools_synced_at: new Date().toISOString()
    };
    return route.fulfill({ status: suffix ? 200 : 201, json: row });
  });
  qa.changeAccount = () => setSession({ ...session, loginId: "other-fixture" });
  return qa;
}

async function check(page, app, mobile, theme, lang) {
  page.setDefaultTimeout(7000);
  const t = (zh, en) => lang === "zh" ? zh : en;
  const key = [app ? (await page.evaluate(() => innerWidth < 900) ? "electron-compact" : "electron") : mobile ? "mobile" : "chrome", theme, lang].join("-");
  const qa = await fixture(page, app, theme, lang);
  const workspace = page.locator(".mcp-page");
  const dialog = page.locator(".mcp-page, .mcp-sidebar, dialog.mcp-dialog[open]");
  const button = (zh, en) => dialog.getByRole("button", { name: t(zh, en), exact: true });
  const shot = async (name, panel) => {
    await page.locator(".toast-close").evaluateAll(items => items.forEach(el => el.click()));
    await page.locator(".toast").first().waitFor({ state: "hidden" });
    await page.mouse.move(0, 0);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: join(out, key + "-" + name + ".png"), animations: "disabled" });
    const editor = page.locator("dialog.mcp-dialog[open]");
    panel ??= await editor.count() ? editor : workspace;
    assert(await panel.evaluate(el => {
      const r = el.getBoundingClientRect();
      return r.left >= -1 && r.top >= -1 && r.bottom <= innerHeight + 1 &&
        r.right <= innerWidth + 1 && el.scrollWidth <= el.clientWidth + 1;
    }), key + "-" + name + " overflow");
  };
  if (mobile) await page.locator(".mobile-nav").getByRole("button", { name: t("我的", "Me"), exact: true }).tap();
  const entry = page.getByRole("button", { name: t("MCP 服务", "MCP servers"), exact: true });
  await entry.waitFor();
  if (!scene && theme === "light") await shot("entry", entry);
  if (!scene || scene === "retry") qa.error = [0];
  assert.equal(qa.requests.length, 0);
  if (mobile) await entry.tap();
  else await entry.press("Enter");
  await workspace.waitFor();
  assert.equal(await page.locator("dialog[open]").count(), 0);
  if (!mobile) assert.equal(await entry.getAttribute("aria-current"), "page");
  const empty = workspace.getByText(t("暂无 MCP 服务", "No MCP servers yet"));
  if (!scene || scene === "retry") {
    await button("重试","Retry").waitFor();
    assert.equal(await empty.count(), 0);
    if (!scene) await shot("failure");
    await button("重试", "Retry").click();
    await empty.waitFor();
  }
  const add = button("添加服务", "Add server");
  const toggle = page.locator(".mcp-row").getByRole("switch");
  const tools = dialog.getByText("forecast", { exact: true });
  const refresh = button("检测可用工具", "Discover tools");
  const remove = button("删除", "Delete");
  const confirm = page.getByRole("button", { name: t("确认删除", "Delete server"), exact: true });
  const latest = () => qa.requests.at(-1);
  const refreshFailure = async () => {
    qa.error = [502, "MCP_REMOTE_ERROR"];
    await refresh.click();
    await dialog.getByRole("alert").waitFor();
    await tools.waitFor();
    assert.doesNotMatch((await dialog.allInnerTexts()).join(""), /private-upstream-error/);
    await workspace.locator(".mcp-stale").waitFor();
    if (scene || theme === "dark") await shot("refresh-failed");
    await refresh.click();
    await workspace.locator(".mcp-stale").waitFor({ state: "hidden" });
    assert.equal(latest().suffix, "/mcp_a/refresh");
    assert.equal(latest().fields, null);
  };
  if (["refresh","toggle","delete"].includes(scene)) await toggle.waitFor();
  else await empty.waitFor();
  assert.equal(qa.requests[0]?.method, "GET");
  assert.equal(await add.count(), 1);
  if (scene === "retry") {
    assert.deepEqual(qa.requests.map(r => r.method), ["GET", "GET"]);
    assert.equal(await toggle.count(), 0);
    return shot("empty");
  }
  if (scene === "toggle") {
    await toggle.click();
    await dialog.locator('[role="switch"][aria-checked=false]').waitFor();
    assert.equal(latest().method, "PATCH");
    assert.equal(latest().expected_version, 1);
    return shot("disabled");
  }
  if (scene === "refresh" || scene === "delete") {
    await dialog.getByText("Weather", { exact: true }).click();
    await tools.waitFor();
    if (scene === "refresh") return refreshFailure();
    await remove.click();
    await confirm.waitFor();
    await shot("delete", confirm);
    await confirm.click();
    await empty.waitFor();
    assert.equal(latest().method, "DELETE");
    assert.equal(await toggle.count(), 0);
    return;
  }
  if (!scene) await shot("empty");
  await add.press("Enter");
  const name = dialog.getByLabel(t("名称", "Name"), { exact: true });
  const endpoint = dialog.getByLabel(t("服务地址", "Server URL"), { exact: true });
  const save = button("保存", "Save");
  const password = dialog.locator("input[type=password]");
  await name.fill(t("天气", "Weather"));
  await endpoint.fill("https://127.0.0.1/mcp");
  await save.click();
  await dialog.getByRole("alert").waitFor();
  assert(qa.requests.every(r => r.method === "GET"));
  await endpoint.fill("https://weather.example.org/mcp");
  await button("添加认证头", "Add header").click();
  await password.waitFor();
  await shot("add");
  if (scene === "add") return;
  const fillSecret = () => password.evaluate(input => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
    set.call(input, crypto.randomUUID());
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const back = button("返回", "Back");
  const edit = button("编辑", "Edit");
  await fillSecret();
  qa.error = [502, "MCP_UNSAFE_RESPONSE"];
  await save.click();
  await dialog.getByRole("alert").waitFor();
  assert(await password.evaluate(el => el.value === ""));
  assert.doesNotMatch((await dialog.allInnerTexts()).join(""), /private-upstream-error/);
  await fillSecret();
  let resume;
  qa.hold = new Promise(resolve => { resume = resolve; });
  const total = qa.requests.length;
  await save.evaluate(el => { el.click(); el.click(); });
  await button("正在检测…", "Checking…").waitFor();
  assert(await password.evaluate(el => el.value === ""));
  resume();
  await tools.waitFor();
  assert.equal(qa.requests.length, total + 1);
  assert.deepEqual(latest().fields, ["enabled", "headers", "name", "url"]);
  assert.deepEqual(latest().headers, ["Authorization"]);
  assert.equal(await dialog.locator("b,a").count(), 0);
  await shot("tools");
  await button("展开", "Show more").click();
  await button("收起", "Show less").click();
  await refreshFailure();
  await edit.click();
  assert.equal(await password.count(), 0);
  const mode = dialog.locator("select");
  assert.equal(await mode.inputValue(), "keep");
  assert(await save.isDisabled());
  await name.fill("Weather v2");
  await save.click();
  await tools.waitFor();
  assert.deepEqual(latest().fields, ["expected_version", "name"]);
  assert.equal(latest().expected_version, 2);
  await edit.click();
  await mode.selectOption("replace");
  const beforeInvalid = qa.requests.length;
  assert.equal(await dialog.locator(".mcp-pair button").count(), 0);
  await save.click();
  await dialog.getByRole("alert").waitFor();
  await shot("replace");
  await fillSecret();
  await button("添加认证头", "Add header").click();
  const second = dialog.locator(".mcp-pair").nth(1);
  await second.locator("input").first().fill("Host");
  await save.click();
  await dialog.getByRole("alert").waitFor();
  await second.locator("input").last().evaluate(input => { input.value = crypto.randomUUID(); });
  await save.click();
  assert.equal(await mode.inputValue(), "replace");
  assert.equal(qa.requests.length, beforeInvalid);
  await endpoint.fill("https://data.example.org/mcp");
  assert.equal(await password.count(), 0);
  assert(await save.isDisabled());
  await mode.selectOption("replace");
  assert(await password.evaluate(el => el.value === ""));
  await fillSecret();
  await save.click();
  await tools.waitFor();
  assert.deepEqual(latest().fields, ["expected_version", "headers", "url"]);
  assert.deepEqual(latest().headers, ["Authorization"]);
  await edit.click();
  await mode.selectOption("clear");
  await save.click();
  await page.getByRole("button", { name: t("确认清空", "Clear all"), exact: true }).click();
  await tools.waitFor();
  assert.deepEqual(latest().headers, []);
  if (mobile) await back.click();
  else {
    await add.click();
    assert.equal(await name.inputValue(), "");
    await page.keyboard.press("Escape");
    await tools.waitFor();
  }
  await toggle.waitFor();
  await shot("list");
  assert(await page.locator(".mcp-row").evaluate(row => {
    const toggle = row.querySelector('[role="switch"]').getBoundingClientRect();
    return [...row.querySelectorAll("strong,small")].every(text => text.getBoundingClientRect().right <= toggle.left);
  }), "server metadata overlaps its switch");
  assert(await toggle.evaluate(el => {
    const dot = el.querySelector("span").getBoundingClientRect();
    return dot.width === dot.height && dot.right <= el.getBoundingClientRect().right;
  }), "switch knob exceeds track");
  qa.error = [503, "MCP_AUTH_UNAVAILABLE"];
  await toggle.click();
  await dialog.getByRole("alert").waitFor();
  assert.equal(await toggle.isChecked(), true);
  await toggle.click();
  await page.waitForFunction(() => document.querySelector('[role="switch"]')?.getAttribute("aria-checked") === "false");
  assert.deepEqual(latest().fields, ["enabled", "expected_version"]);
  assert.equal(latest().expected_version, 5);
  await page.locator(".mcp-row").getByText("Weather v2", { exact: true }).click();
  await edit.click();
  await name.fill("Weather local");
  qa.error = [409, "VERSION_CONFLICT"];
  await save.click();
  const reload = button("重新加载", "Reload");
  await reload.waitFor();
  assert(await save.isDisabled());
  if (theme === "light") await shot("conflict");
  await reload.click();
  await workspace.getByText("Weather v3", { exact: true }).waitFor();
  assert.equal(latest().method, "GET");
  qa.empty = true;
  await refresh.click();
  await dialog.getByText(t("暂无工具", "No tools available")).waitFor();
  const large = await page.addStyleTag({ content: ".mcp-page :is(h2,button,span,small,strong,div) { font-size: 20px !important; }" });
  if (theme === "dark" || mobile) await shot("large-text");
  await large.evaluate(el => el.remove());
  await remove.click();
  await confirm.waitFor();
  if (theme === "light") await shot("delete", confirm);
  await page.keyboard.press("Escape");
  await remove.waitFor();
  assert.equal(latest().method, "POST");
  await remove.click();
  await confirm.click();
  await empty.waitFor();
  assert.equal(latest().method, "DELETE");
  assert.equal(latest().fields, null);
  if (mobile) await back.click();
  else await page.locator(".rail").getByRole("button",{name:t("技能","Skills"),exact:true}).click();
  await workspace.waitFor({state:"hidden"});
  await entry.click();
  await empty.waitFor();
  assert.equal(latest().method,"GET");
  // A late response from the previous account must not populate details.
  await add.click();
  await name.fill("Previous account");
  await endpoint.fill("https://weather.example.org/mcp");
  qa.hold = new Promise(resolve => { resume = resolve; });
  const started = page.waitForRequest(r => r.method() === "POST");
  await save.click();
  await started;
  qa.changedAccount = true;
  await qa.changeAccount();
  resume();
  // Desktop replaces the entire workspace on auth change. The web fixture
  // changes only the protected client's session, so the old form shows an error.
  if (app) {
    await empty.waitFor();
    assert.equal(latest().method, "GET");
    assert.equal(await page.locator("dialog[open]").count(), 0);
  } else await dialog.getByRole("alert").waitFor();
  assert.equal(await dialog.locator(".mcp-info,.mcp-row").count(), 0);
  assert(qa.requests.every(r => r.authenticated && r.client === (app ? "desktop" : "web")));
  console.log(key, "passed");
}

async function web() {
  const browser = await chromium.launch({ channel: "chrome" });
  try {
    for (const mobile of platform ? [platform === "mobile"] : [false, true]) for (const theme of themes) {
      const page = await browser.newPage({
        viewport: mobile ? { width: 375, height: 740 } : { width: 1280, height: 840 },
        hasTouch: mobile, colorScheme: theme, reducedMotion: "reduce"
      });
      try { await check(page, null, mobile, theme, mobile === (theme === "light") ? "en" : "zh"); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }
}

async function electron() {
  const desktop = resolve(__dirname, "../../../apps/desktop");
  const profile = mkdtempSync(join(tmpdir(), "paico-mcp-"));
  let app;
  try {
    app = await _electron.launch({
      executablePath: require(join(desktop, "node_modules/electron")),
      args: [desktop, "--user-data-dir=" + profile],
      env: { ...process.env, SKIFF_WEB_URL: base.href, SKIFF_GATEWAY_URL: "http://127.0.0.1:1" },
      timeout: 30000
    });
    const page = await app.firstWindow();
    await page.waitForURL("http://127.0.0.1:**");
    for (const width of scene ? [1210] : [1210, 800]) for (const theme of themes) {
      await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 820), width);
      try { await check(page, app, false, theme, theme === "light" ? "en" : "zh"); }
      finally { await page.unrouteAll({ behavior: "wait" }); }
    }
  } finally { await app?.close(); rmSync(profile, { recursive: true, force: true }); }
}
const themes = appearance ? [appearance] : ["light", "dark"];
async function run() {
  const selected = platform || target;
  if (selected !== "electron") await web();
  if (selected === "electron" || selected === "both") await electron();
  if (scene) console.log("PASS", platform, appearance, scene);
}
run().catch(error => { console.error(error); process.exitCode = 1; });
