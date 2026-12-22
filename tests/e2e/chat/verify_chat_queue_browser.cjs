/* Two isolated Chrome contexts against the real local Gateway + SSE. The
 * companion Python script creates the account, bot, session and test device. */
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium, _electron } = require("playwright");
const config = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
const url = process.env.SKIFF_WEB_URL;
assert.equal(new URL(url).hostname, "127.0.0.1");
const screens = process.env.SKIFF_QA_DIR;
fs.mkdirSync(screens, { recursive: true });
const chat = "/api/v1/bots/" + config.bot + "/chat";
const session = "/api/v1/sessions/" + config.session;
const headers = { Authorization: "Bearer " + config.auth.token };
const messages = ".user-message[data-message-id]";
const composer = ".composer textarea";
const stream = "[data-live-stream=true]";
const label = (page, zh, en) => page.getByRole("button", { name: new RegExp("^(" + zh + "|" + en + ")$") });
const user = (page, content) => page.locator(messages).filter({ hasText: content });
const queued = (page, content) => page.locator(".queued-turn").filter({ hasText: content });
const stopped = (page, content) => page.locator(".assistant-message").filter({ hasText: content }).locator(".stopped-turn");
const wait = (condition, message) => assert(condition, message);
const errors = [];
const screenshot = async (page, name) => {
  // The isolated Electron uses no real local runner. Let its one-time setup
  // notice disappear before capturing the conversation controls.
  await page.locator(".toast").waitFor({state:"hidden",timeout:10_000});
  await page.screenshot({path:path.join(screens,name+".png"),animations:"disabled"});
};
async function open(browser, theme, lang) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 820 }, locale: lang === "zh" ? "zh-CN" : "en-US", colorScheme: theme });
  // API login has no browser SSO session. Only stub the renewal probe.
  await context.route(new URL("/oauth2/browser-session", url).href, route => route.fulfill({json:{protocol_version:1,active:true}}));
  await context.addInitScript(({auth, theme, lang, origin}) => {
    if (location.origin !== origin) return;
    sessionStorage.setItem("skiff.auth.session", JSON.stringify(auth));
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
  }, { auth: config.auth, theme, lang, origin:new URL(url).origin });
  const page = await context.newPage();
  page.on("pageerror", error => errors.push(error.message));
  const subscribed = page.waitForResponse(r => r.url().includes("/notifications/stream") && r.status() === 200, {timeout: 30_000});
  await page.goto(url);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await subscribed;
  await selectChat(page);
  return {context, page};
}
async function selectChat(page) {
  const bot = page.locator(".sidebar-member-row").filter({ hasText: "Queue acceptance" });
  await bot.waitFor();
  await bot.locator("..").locator(".session-row:not(.new-session)").first().click();
  await page.locator(`.bot-workspace[data-session-id="${config.session}"] .composer textarea`).waitFor();
  await page.locator('.running-bookmark[data-kind="device"]').waitFor();
  wait(!(await label(page, "停止回复", "Stop response").count()), "A background device task alone must not show stop.");
}
async function openDesktop() {
  const desktop = path.resolve(__dirname,"../../../apps/desktop");
  const { resolveDesktopTestUserData, assertDesktopUserData } = require(path.join(desktop,"test/auth-session-harness.cjs"));
  const profile = resolveDesktopTestUserData();
  let app;
  try {
    app = await _electron.launch({
      executablePath: require(path.join(desktop,"node_modules/electron")),
      args: [desktop, "--user-data-dir="+profile.userData, "--disable-gpu"],
      env: {...process.env, SKIFF_WEB_URL:url, SKIFF_GATEWAY_URL:config.api,
        SKIFF_OIDC_CLIENT_ID:"skiff-local-cli", SKIFF_RUNNER_BINARY:path.join(profile.userData,"no-live-runner")}
    });
    await assertDesktopUserData(app, profile.userData);
    await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setContentSize(1280,820));
    const page = await app.firstWindow();
    page.on("pageerror", error => errors.push(error.message));
    await page.locator('[data-auth-state="signed-out"]').waitFor({timeout:30_000});
    const subscribed = page.waitForResponse(r => r.url().includes("/notifications/stream") && r.status()===200,{timeout:30_000});
    await page.evaluate(async ({auth,api}) => {
      localStorage.setItem("skiff.theme","dark");
      localStorage.setItem("skiff.language","en");
      await window.skiffDesktop.storeAuthSession({...auth,gateway:api,clientId:"skiff-local-cli"});
    },config);
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    await subscribed;
    await page.reload();
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    await selectChat(page);
    return {page, close:async()=>{await app.close();profile.cleanup();}};
  } catch (error) {
    if (app) await app.close();
    profile.cleanup();
    throw error;
  }
}
async function enter(page, text, queue=false) {
  await page.locator(composer).fill(text);
  await page.locator(queue ? ".composer-queue" : ".composer button[type=submit]").click();
}
async function postStatus(page, part, method, text) {
  return page.waitForResponse(r => new URL(r.url()).pathname === part && r.request().method() === method &&
    (text === undefined || r.request().postDataJSON()?.message === text), {timeout: 30_000});
}
async function checkWorker(page) {
  const response = await fetch(config.api + "/api/v1/workers/" + config.worker, {headers});
  assert.equal(response.status, 200);
  assert.equal((await response.json()).status, "running");
  await page.locator('.running-bookmark[data-kind="device"]').waitFor();
}
(async () => {
  const browser = await chromium.launch({channel: "chrome", headless: true});
  let desktop;
  const second = process.env.SKIFF_GATEWAY_ELECTRON ? "electron-dark-en" : "dark-en";
  try {
    const {page:a} = await open(browser, "light", "zh");
    desktop = process.env.SKIFF_GATEWAY_ELECTRON ? await openDesktop() : undefined;
    const {page:b} = desktop || await open(browser, "dark", "en");
    const alphaResponse = postStatus(a, chat, "POST", "SKIFF_QUEUE_LONG_ALPHA");
    await enter(a, "SKIFF_QUEUE_LONG_ALPHA");
    for (const page of [a,b]) {
      await page.locator(stream).filter({hasText: "Alpha partial reply"}).waitFor({timeout: 30_000});
      wait(await page.locator(composer).isEditable(), "Composer locked during reply");
      await label(page, "停止回复", "Stop response").waitFor();
    }
    await a.locator(composer).fill("A draft while generating");
    await label(a, "发送消息", "Send message").waitFor();
    await screenshot(a, "gateway-light-zh-active");
    await screenshot(b, "gateway-"+second+"-active");
    const cancelResponse = postStatus(a, chat, "POST", "Cancel this queued input").then(async r => {assert.equal(r.status(),202);return r.json();});
    await enter(a, "Cancel this queued input", true);
    const canceled = await cancelResponse;
    const bravoResponse = postStatus(a, chat, "POST", "SKIFF_QUEUE_LONG_BRAVO").then(async r => {assert.equal(r.status(),202);return r.json();});
    await enter(a, "SKIFF_QUEUE_LONG_BRAVO", true);
    const bravo = await bravoResponse;
    assert.equal(canceled.queued, true);
    assert.equal(bravo.queued, true);
    for (const page of [a,b]) {
      const tab = page.locator('.running-bookmark[data-kind="queue"]');
      await tab.waitFor();
      if (await tab.getAttribute("aria-expanded") !== "true") await tab.click();
      await queued(page, "Cancel this queued input").waitFor();
      await queued(page, "SKIFF_QUEUE_LONG_BRAVO").waitFor();
      assert.equal(await queued(page,"SKIFF_QUEUE_LONG_BRAVO").count(),1);
      assert.equal(await queued(page,"SKIFF_QUEUE_LONG_BRAVO").getAttribute("data-message-id"),bravo.message_id);
      await label(page, "停止回复", "Stop response").waitFor();
    }
    assert.equal(await a.locator(composer).inputValue(), "");
    await screenshot(a, "gateway-light-zh-queued");
    await screenshot(b, "gateway-"+second+"-queued");
    const deleteResponse = postStatus(b, session + "/queue/" + canceled.message_id, "DELETE");
    await queued(b,"Cancel this queued input").getByRole("button",{name:"Cancel queued message",exact:true}).click();
    assert.equal((await deleteResponse).status(),204);
    for (const page of [a,b]) await queued(page,"Cancel this queued input").waitFor({state:"detached"});
    const interrupt = postStatus(b, session + "/queue/" + bravo.message_id + "/interrupt", "POST");
    await queued(b,"SKIFF_QUEUE_LONG_BRAVO").getByRole("button",{name:"Steer",exact:true}).click();
    const accepted = await interrupt;
    assert.equal(accepted.status(),202);
    assert.equal((await accepted.json()).queued,false);
    assert.equal((await alphaResponse).status(),202);
    for (const page of [a,b]) {
      await stopped(page,"Alpha partial reply").waitFor({timeout:30_000});
      await page.locator(stream).filter({hasText:"Bravo partial reply"}).waitFor({timeout:30_000});
      assert.equal(await user(page,"SKIFF_QUEUE_LONG_ALPHA").count(),1);
      assert.equal(await user(page,"SKIFF_QUEUE_LONG_ALPHA").getAttribute("data-message-status"),"sent");
      assert.equal(await page.locator(composer).inputValue(),"");
      await checkWorker(page);
    }
    await screenshot(a, "gateway-light-zh-interrupted");
    await screenshot(b, "gateway-"+second+"-interrupted");
    const stop = postStatus(a, session + "/stop", "POST");
    await label(a,"停止回复","Stop response").click();
    const stoppedResponse = await stop;
    assert.equal(stoppedResponse.status(),200);
    assert.ok(stoppedResponse.request().postDataJSON().turn_id);
    for (const page of [a,b]) {
      await stopped(page,"Bravo partial reply").waitFor({timeout:30_000});
      await page.locator(stream).waitFor({state:"detached"});
      await label(page,"停止回复","Stop response").waitFor({state:"detached"});
      await checkWorker(page);
    }
    await screenshot(a, "gateway-light-zh-stopped");
    await screenshot(b, "gateway-"+second+"-stopped");
    const short = postStatus(b, chat, "POST", "SKIFF_QUEUE_SHORT");
    await enter(b, "SKIFF_QUEUE_SHORT");
    assert.equal((await short).status(),202);
    for (const page of [a,b]) {
      await page.getByText("Short reply completed.",{exact:true}).last().waitFor();
      await checkWorker(page);
      wait(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth), "Page overflow");
    }
    const another = postStatus(a, chat, "POST", "SKIFF_QUEUE_LONG_ALPHA again");
    await enter(a,"SKIFF_QUEUE_LONG_ALPHA again");
    await a.locator(stream).filter({hasText:"Alpha partial reply"}).waitFor();
    await a.locator(composer).fill("Direct interrupt");
    const direct = postStatus(a,chat,"POST","Direct interrupt");
    await label(a,"发送消息","Send message").click();
    const directResponse = await direct;
    assert.equal(directResponse.request().postDataJSON().delivery,"interrupt");
    assert.equal(directResponse.status(),202);
    assert.equal((await directResponse.json()).queued,false);
    assert.equal((await another).status(),202);
    for (const page of [a,b]) {
      await user(page,"Direct interrupt").waitFor();
      await page.locator(stream).waitFor({state:"detached"});
      await page.locator(messages + "[data-message-status=sent]").filter({hasText:"SKIFF_QUEUE_LONG_ALPHA again"}).waitFor();
      await checkWorker(page);
    }
    assert.deepEqual(errors,[]);
    console.log("PASS: Real Chrome light/zh and "+second+" clients: writable composer, queued IDs, cancel, interrupt, async 202, stopped partials, continued device task, live SSE on both clients.");
  } finally { if(desktop)await desktop.close(); await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
