// Real, isolated skiff-local only. Requires Playwright and installed Chrome.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { join } = require("node:path");
const { mkdirSync, readFileSync } = require("node:fs");
const origin = "http://127.0.0.1:28130";
const mailbox = "http://127.0.0.1:28135/api/v1/";
const admin = "admin@skiff.test";
const ordinary = `user-${Date.now()}@skiff.test`;
const output = process.env.SKIFF_QA_DIR;
const failures = [];
if (output) mkdirSync(output, {recursive:true});

async function shot(page, name) {
  if (output) await page.screenshot({path:join(output, name + ".png"), animations:"disabled"});
}
async function messages() {
  return (await (await fetch(mailbox + "messages")).json()).messages || [];
}
async function nextCode(email, prior) {
  for (let i = 0; i < 60; i++) {
    const msg = (await messages()).find(m => !prior.has(m.ID) && m.To.some(t => t.Address === email));
    if (msg) {
      const body = await (await fetch(mailbox + "message/" + msg.ID)).json();
      const code = (body.Text + " " + body.HTML).match(/\b\d{6}\b/);
      if (code) return code[0];
    }
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  throw Error("No local verification message");
}
async function hidden(ctx, label, base = origin) {
  const page = await ctx.newPage();
  const missing = readFileSync(join(__dirname, "../../../apps/web/public/404.html"));
  for (const path of ["/nonexistent", "/operations", "/operations/", "/operations/missing.js",
    "/skiff/operations", "/skiff/operations/", "/operations/nested/deeper/", "/operations/#users-panel"]) {
    const res = await page.goto(base + path);
    assert.equal(res.status(), 404);
    assert.equal(res.request().redirectedFrom(), null);
    assert.equal(res.fromServiceWorker(), false);
    assert.equal(res.headers()["cache-control"], "no-store");
    assert.deepEqual(await res.body(), missing);
    assert.doesNotMatch(await res.text(), /script[^>]+src|operations|运维|管理后台|登录|location\.pathname/i);
  }
  const zh = await page.evaluate(() => navigator.language.startsWith("zh"));
  assert.equal(await page.locator("html").getAttribute("lang"), zh ? "zh-CN" : "en");
  assert.equal(await page.locator('link[rel="icon"]').getAttribute("href"), "data:,");
  assert.equal(await page.locator("h1").innerText(), zh ? "找不到这个页面" : "Page not found");
  assert.equal(await page.locator("p").innerText(), zh ? "链接可能有误，或页面已被移动。" : "The link may be incorrect, or the page may have moved.");
  assert.match(await page.title(), /^404/);
  const img = page.getByRole("img", {name:/404/});
  assert.deepEqual(await img.evaluate(async el => {
    await el.decode();
    return [el.naturalWidth, el.naturalHeight];
  }), [1220, 561]);
  assert.equal(await page.locator("a,button,input").count(), 1);
  const home = page.getByRole("link", {name:zh ? "返回首页" : "Back to home"});
  assert.equal(await home.getAttribute("href"), "/");
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
    document.documentElement.scrollHeight <= innerHeight));
  await shot(page, label + "-404");
  await page.keyboard.press("Tab");
  assert.ok(await home.evaluate(el => el.matches(":focus-visible") && getComputedStyle(el).outlineStyle !== "none"));
  const [response] = await Promise.all([
    page.waitForResponse(r => r.url() === base + "/" && r.request().isNavigationRequest()),
    page.keyboard.press("Enter"),
  ]);
  assert.equal(response.status(), 200);
  await page.close();
  console.log("PASS", label, "direct 404");
}
function monitor(page) {
  page.on("pageerror", e => failures.push(e.name));
  page.on("console", msg => {if (msg.type() === "error") failures.push("console error: " + msg.text().split("?")[0].slice(0,100));});
  page.on("response", r => {
    if (r.status() >= 400) failures.push(r.status() + " " + new URL(r.url()).pathname);
  });
}
async function workspace(ctx, email) {
  const page = await ctx.newPage();
  monitor(page);
  const privileged = email === admin;
  const label = privileged ? "admin" : "user";
  assert.equal((await page.goto(origin + "/")).status(), 200);
  const input = page.locator("input[type=email]");
  await input.waitFor();
  await shot(page, label + "-login");
  assert.equal(await page.evaluate(async () => (await navigator.serviceWorker.ready).scope), origin + "/");
  await input.fill(email);
  const prior = new Set((await messages()).map(m => m.ID));
  const auth = page.waitForRequest(r => new URL(r.url()).pathname === "/oauth2/authorize");
  await page.getByRole("button", {name:/发送验证码|Send code/}).click();
  assert.equal(new URL((await auth).url()).searchParams.get("redirect_uri"), origin + "/callback");
  await page.locator("#login-verification-code").fill(await nextCode(email, prior));
  await page.getByRole("button", {name:/^(登录|Sign in)$/}).click();
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.locator(".account-button").waitFor();
  await shot(page, label + "-home");
  await page.locator(".account-button").click();
  await page.getByRole("button", {name:/^(账号|Account)$/}).click();
  const dialog = page.locator(".account-center-modal");
  await dialog.locator(".profile-nickname").waitFor();
  const link = dialog.locator(".account-operations-link");
  assert.equal(await link.count(), privileged ? 1 : 0);
  await shot(page, label + "-account");
  console.log("PASS", label, "workspace and account entry");
  return link;
}
async function operations(ctx, link) {
  assert.equal(await link.getAttribute("href"), origin + "/operations/");
  const popup = ctx.waitForEvent("page");
  const auth = ctx.waitForEvent("request", r => new URL(r.url()).pathname === "/oauth2/authorize");
  await link.click();
  const page = await popup;
  monitor(page);
  const params = new URL((await auth).url()).searchParams;
  assert.equal(params.get("redirect_uri"), origin + "/operations/");
  assert.equal(params.get("prompt"), "none");
  await page.locator("#users-panel tbody tr").first().waitFor();
  assert.equal(new URL(page.url()).pathname, "/operations/");
  assert.equal(await page.locator("aside a:not(nav a)").count(), 0);
  for (const path of ["/operations", "/skiff/operations/"]) {
    const res = await ctx.request.get(origin + path, {maxRedirects:0});
    assert.equal(res.status(), 308);
    assert.equal(res.headers().location, "/operations/");
    assert.equal(res.headers()["cache-control"], "no-store");
  }
  await page.getByRole("button", {name:"开通账号"}).click();
  const form = page.locator(".ops-modal");
  await form.locator("[name=name]").fill("Workspace user");
  await form.locator("[name=email]").fill(ordinary);
  await shot(page, "create");
  await form.getByRole("button", {name:"开通账号"}).click();
  await page.getByText(ordinary, {exact:true}).first().waitFor();
  await page.locator(".ops-toast").waitFor({state:"detached"});
  for (const [id,path] of [
    ["users","/admin/users"], ["registration","/admin/registration-policy"], ["skiff-skills","/api/v1/admin/recommended-skills"],
    ["push","/push/v1/admin/apps/skiff/channels"],
  ]) {
    const loaded = () => page.waitForResponse(r => new URL(r.url()).pathname === path && r.status() === 200);
    if (id !== "users") await Promise.all([loaded(), page.locator(`nav a[href="#${id}-panel"]`).click()]);
    const ready = page.locator('.ops-heading[aria-busy="false"]');
    await ready.waitFor();
    if (await page.getByRole("button", {name:"刷新",exact:true}).count()) throw Error("Manual refresh");
    await Promise.all([loaded(), page.evaluate(() => window.dispatchEvent(new Event("focus")))]);
    await ready.waitFor();
    await shot(page, id);
    console.log("PASS", id, "loaded and refreshed");
  }
  await page.getByRole("button",{name:/切换到[深浅]色模式/}).click();
  await page.setViewportSize({width:390,height:844});
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await shot(page, "push-mobile");
  assert.equal(await page.locator("aside button").count(), 1);
}
(async () => {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const scenes = process.env.SKIFF_QA_CASE === undefined ? [] :
    selectMatrix(["404"], [[1420,742],[390,844],[320,568],[568,320]], ["light","dark"], ["zh","en"]);
  if (scenes.length) assert.match(process.env.SKIFF_QA_URL, /^http:\/\/127\.0\.0\.1:\d+$/);
  const browser = await chromium.launch({channel:"chrome"});
  try {
    for (const [, width, height, colorScheme, lang] of scenes) {
      const ctx = await browser.newContext({locale:lang === "zh" ? "zh-CN" : "en-US", colorScheme,
        viewport:{width,height}, serviceWorkers:"block"});
      await hidden(ctx, [width,height,colorScheme,lang].join("-"), process.env.SKIFF_QA_URL);
      await ctx.close();
    }
    if (scenes.length) return;
    const ctx = await browser.newContext({locale:"zh-CN", colorScheme:"light", viewport:{width:1360,height:900}});
    await hidden(ctx, "guest");
    await operations(ctx, await workspace(ctx, admin));
    await ctx.close();
    const user = await browser.newContext({locale:"en-US", colorScheme:"dark", viewport:{width:1040,height:800}});
    await workspace(user, ordinary);
    await hidden(user, "user");
    await user.close();
    assert.deepEqual(failures, []);
    console.log("PASS Chrome, no unexpected HTTP or console errors");
  } finally {
    if (failures.length) console.error(failures);
    await browser.close();
  }
})().catch(e => {console.error(e.message.split("Call log:")[0]); process.exitCode = 1;});
