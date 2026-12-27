// Build apps/web with VITE_MODE=remote VITE_API_BASE=/ and apps/desktop normally.
// Run with Playwright on NODE_PATH.
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { mkdir, mkdtemp, readFile } = require("node:fs/promises");
const { createServer } = require("node:http");
const { tmpdir } = require("node:os");
const { extname, join, resolve, sep } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");

const dist = resolve(__dirname, "../../../apps/web/dist");
const code = "123456";
const mainland = "13800138000";
const international = "+447700900123";
const sendCode = /^(发送验证码|Send code)$/;
const cooldown = /秒后重发|^Resend in \d+s$/;
const phoneField = page => page.locator("input[type=tel]");
const codeField = page => page.locator('input[autocomplete="one-time-code"]');
const picker = page => page.getByRole("dialog", {name: /选择国家或地区|Choose country or region/});
const localProfile = { id: "phone-audit", name: "Alex", email: "alex@example.test", email_verified: true, phone_verified: false };
let profile, challenge, sent, contactStage, contactTarget, counts, serverError, shots;

function json(response, body, status = 200) {
  response.writeHead(status, {"Content-Type": "application/json"});
  response.end(JSON.stringify(body));
}

async function body(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return Buffer.concat(chunks).toString();
}

async function handle(request, response) {
  const url = new URL(request.url, "http://127.0.0.1");
  const path = url.pathname;
  if (path === "/oauth2/authorize") {
    if (url.searchParams.get("prompt") === "none") return json(response, {error: "login_required"}, 400);
    assert.equal(url.searchParams.get("code_challenge_method"), "S256");
    challenge = url.searchParams;
    return json(response, {login_challenge: "loopback-challenge"});
  }
  if (path === "/login/codes") {
    const value = JSON.parse(await body(request));
    assert.equal(value.login_challenge, "loopback-challenge");
    assert.ok([mainland, international].includes(value.identifier));
    counts.loginSend++;
    sent = value.identifier;
    return json(response, {status: "accepted"});
  }
  if (path === "/login" && request.method === "POST") {
    const value = JSON.parse(await body(request));
    assert.equal(value.login_challenge, "loopback-challenge");
    assert.equal(value.identifier, sent);
    counts.loginVerify++;
    if (value.verification_code !== code) return json(response, {error: "invalid_grant", error_description: "invalid verification code"}, 400);
    return json(response, {redirect_uri: challenge.get("redirect_uri"), response_parameters: {state: challenge.get("state"), code: "loopback-grant"}});
  }
  if (path === "/oauth2/token" || path === "/identity-api/oauth2/token") {
    const form = new URLSearchParams(await body(request));
    if (form.get("grant_type") === "authorization_code") {
      assert.equal(form.get("code"), "loopback-grant");
      assert.equal(createHash("sha256").update(form.get("code_verifier")).digest("base64url"), challenge.get("code_challenge"));
      return json(response, {access_token: "loopback-app", refresh_token: "loopback-refresh", expires_in: 900});
    }
    assert.equal(form.get("scope"), "account:read account:write");
    return json(response, {access_token: "loopback-account", refresh_token: "loopback-account-refresh", expires_in: 900});
  }
  if (path === "/api/me") return json(response, {user_id: profile.id, subject: profile.id});
  if (path === "/api/v1/workspace") return json(response, {nodes: []});
  if (path === "/api/v1/bot-avatars") return json(response, []);
  if (path === "/identity-api/api/me") {
    assert.equal(request.headers.authorization, "Bearer loopback-account");
    return json(response, profile);
  }
  if (path === "/identity-api/api/me/personal-access-tokens" && request.method === "GET")
    return json(response, {personal_access_tokens: []});
  const contacts = "/identity-api/api/me/contact-changes";
  if (path.startsWith(contacts)) {
    assert.equal(request.headers.authorization, "Bearer loopback-account");
    assert.equal(request.method, "POST");
    const value = JSON.parse(await body(request));
    if (path === contacts) {
      assert.deepEqual(value, {action: "bind", contact_type: "phone", verification_contact: "email"});
      contactStage = "existing";
      return json(response, {id: "change", stage: contactStage, identifier: "a***@example.test", retry_after: 2});
    }
    if (path === contacts + "/change/verify-existing") {
      assert.equal(contactStage, "existing");
      assert.equal(value.verification_code, code);
      contactStage = "verified";
      return json(response, {stage: contactStage});
    }
    if (path === contacts + "/change/target-code") {
      assert.ok(contactStage === "verified" || contactStage === "target");
      assert.ok([mainland, international].includes(value.identifier));
      counts.targetSend++;
      contactTarget = value.identifier;
      contactStage = "target";
      return json(response, {stage: contactStage, identifier: "••••" + contactTarget.slice(-4), retry_after: 4});
    }
    if (path === contacts + "/change/confirm") {
      assert.equal(contactStage, "target");
      counts.targetVerify++;
      if (value.verification_code !== code) return json(response, {error: "invalid_verification_code"}, 400);
      contactStage = "complete";
      profile = {...profile, phone: contactTarget, phone_verified: true};
      return json(response, profile);
    }
  }
  if (path.startsWith("/api/") || path.startsWith("/push/")) return json(response, {});
  if (path.startsWith("/notifications/")) return response.writeHead(204).end();
  const file = resolve(dist, "." + (path === "/" ? "/index.html" : path));
  if (!file.startsWith(dist + sep)) return response.writeHead(404).end();
  const asset = await readFile(file).catch(() => null);
  if (!asset) return response.writeHead(404).end();
  const types = {".js": "text/javascript", ".css": "text/css", ".html": "text/html", ".svg": "image/svg+xml", ".json": "application/json"};
  response.writeHead(200, {"Content-Type": types[extname(file)] || "application/octet-stream"}).end(asset);
}

const server = createServer((req, res) => handle(req, res).catch(error => {
  serverError = error;
  if (!res.headersSent) json(res, {error: "fixture_failure"}, 500);
  else res.destroy();
}));

async function capture(page, name, surface) {
  if (surface) {
    const box = await surface.boundingBox();
    const bounds = await page.evaluate(() => ({width: innerWidth, height: innerHeight}));
    assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= bounds.width + 1 && box.y + box.height <= bounds.height + 1);
  }
  if (process.env.SKIFF_QA_CASE === "all" || /-(bind|saved)$/.test(name))
    await page.screenshot({path: join(shots, name + ".png"), animations: "disabled"});
}

async function chooseUK(page, screenshot) {
  await page.getByRole("button", {name: /(?:选择国家或地区|Choose country or region).*\+86/}).click();
  await picker(page).getByRole("searchbox").fill("+44");
  if (screenshot) await capture(page, screenshot, picker(page));
  await picker(page).getByRole("button", {name: /^(英国|United Kingdom)\s*\+44/}).click();
}

const doubleClick = locator => locator.evaluate(button => { button.click(); button.click(); });

async function audit(page, name, wide, loginPhone) {
  page.setDefaultTimeout(10_000);
  profile = {...localProfile};
  counts = {loginSend: 0, loginVerify: 0, targetSend: 0, targetVerify: 0};
  await page.getByRole("button", {name: /^(手机号登录|Sign in with phone)$/}).click();
  await phoneField(page).fill("12wrong");
  await page.getByRole("button", {name: sendCode}).click();
  await page.getByRole("alert").filter({hasText: /请检查手机号和区号|Check the phone number and calling code/}).waitFor();
  assert.equal(counts.loginSend, 0);
  if (loginPhone === international) {
    await chooseUK(page, name + "-region");
    await phoneField(page).fill("07700 900123");
  } else {
    await phoneField(page).fill("+86 138 0013 8000");
  }
  await doubleClick(page.getByRole("button", {name: sendCode}));
  await page.getByRole("button", {name: cooldown}).waitFor();
  assert.equal(await page.getByRole("button", {name: cooldown}).isDisabled(), true);
  assert.equal(sent, loginPhone);
  assert.equal(counts.loginSend, 1);
  await codeField(page).fill("000000");
  const signIn = page.getByRole("button", {name: /^(登录|Sign in)$/});
  await doubleClick(signIn);
  await page.getByRole("alert").filter({hasText: /验证码错误|Verification code is invalid/}).waitFor();
  assert.equal(counts.loginVerify, 1);
  await capture(page, name + "-login", page.locator(".login-card"));
  await codeField(page).fill(code);
  await signIn.click();
  await page.locator(".app-shell").waitFor();
  assert.equal(counts.loginVerify, 2);
  if (name.startsWith("electron-")) {
    // The disposable profile deliberately has no local device binary.
    const deviceNotice = page.getByRole("status").filter({hasText: /本机设备启动失败|Could not start the local device/});
    await deviceNotice.waitFor();
    await deviceNotice.waitFor({state: "hidden"});
  }
  if (wide) await page.locator(".account-button").click();
  else await page.getByRole("button", {name: /^(我的|Me)$/}).click();
  await page.getByRole("button", {name: wide ? /^(账号|Account)$/ : /^(账号中心|Account Center)$/}).click();
  const center = page.locator(".account-center-modal");

  for (const target of [international, mainland]) {
    const label = target === international ? /^(绑定|Link)$/ : /^(更换|Change)$/;
    const contact = center.locator(".account-contact").filter({hasText: /手机号|Phone/});
    const toggle = contact.locator(".account-contact-toggle");
    if (await toggle.getAttribute("aria-expanded") === "false") await toggle.click();
    await contact.getByRole("button", {name: label}).click();
    const change = page.getByRole("dialog", {name: /^(绑定手机号|Link Phone|更换手机号|Change Phone)$/});
    assert.equal(await phoneField(change).count(), 0);
    await change.getByRole("button", {name: sendCode}).click();
    await codeField(change).fill(code);
    await change.getByRole("button", {name: /^(验证身份|Verify identity)$/}).click();
    await phoneField(change).fill("123");
    await change.getByRole("button", {name: sendCode}).click();
    await change.getByRole("alert").waitFor();
    if (target === international) {
      await chooseUK(page, loginPhone === mainland ? name + "-region" : undefined);
      await phoneField(change).fill("07700900123");
    } else {
      await phoneField(change).fill("13800138000");
    }
    const send = change.getByRole("button", {name: sendCode});
    await doubleClick(send);
    const resend = change.getByRole("button", {name: cooldown});
    await resend.waitFor();
    assert.equal(await resend.isDisabled(), true);
    assert.equal(contactTarget, target);
    const confirm = change.getByRole("button", {name: /^(确认|Confirm)$/});
    if (target === international) {
      await codeField(change).fill("000000");
      await confirm.click();
      await change.getByRole("alert").filter({hasText: /验证码错误|Incorrect verification code/}).waitFor();
      await capture(page, name + "-bind", change);
    }
    await codeField(change).fill(code);
    await doubleClick(confirm);
    await change.waitFor({state: "hidden"});
    await contact.locator(".profile-contact-value").filter({hasText: target}).waitFor();
    if (target === mainland) {
      await page.getByRole("status").filter({hasText: /^(已保存|Saved)$/}).waitFor();
      await capture(page, name + "-saved", center);
    }
  }
  assert.deepEqual(counts, {loginSend: 1, loginVerify: 2, targetSend: 2, targetVerify: 3});
  assert.ifError(serverError);
  console.log("PASS", name);
}

function preferences({theme, lang}) {
  localStorage.setItem("skiff.theme", theme);
  localStorage.setItem("skiff.language", lang);
}

(async () => {
  const {selectCases} = require("../../shared/browser.cjs");
  const cases = selectCases([
    ["chrome","light","en",1440], ["chrome","dark","zh",1440],
    ["chrome","light","zh",375], ["chrome","dark","en",375],
    ["electron","dark","en"], ["electron","light","zh"]
  ]);
  let browser;
  shots = process.env.SKIFF_QA_DIR;
  await mkdir(shots, {recursive: true});
  try {
    await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
    const origin = "http://127.0.0.1:" + server.address().port;
    for (const [platform, theme, lang, width] of cases) {
      if (platform !== "chrome") continue;
      browser ??= await chromium.launch({channel: "chrome", headless: true});
      const height = width === 375 ? 740 : 900;
      const context = await browser.newContext({viewport: {width, height}, serviceWorkers: "block"});
      await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
      await context.addInitScript(preferences, {theme, lang});
      const page = await context.newPage();
      await page.goto(origin);
      await audit(page, `chrome-${theme}-${lang}-${width}`, width >= 768, lang === "zh" ? mainland : international);
      await context.close();
    }
    for (const [platform, theme, lang] of cases) {
      if (platform !== "electron") continue;
      const {userData, cleanup} = resolveDesktopTestUserData();
      let electron;
      try {
        electron = await _electron.launch({
          executablePath: require("../../../apps/desktop/node_modules/electron"),
          args: [resolve(__dirname, "../../../apps/desktop"), "--user-data-dir=" + userData],
          env: {...process.env, SKIFF_GATEWAY_URL: origin, SKIFF_OIDC_CLIENT_ID: "skiff-local-cli", SKIFF_WEB_URL: "", SKIFF_RUNNER_BINARY: join(userData, "no-runner")},
        });
        await assertDesktopUserData(electron, userData);
        const page = await electron.firstWindow();
        await page.locator('.login-screen[data-auth-state="signed-out"]').waitFor({timeout: 15_000});
        if (theme === "light") {
          await electron.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setSize(780, 560));
          await page.waitForFunction(() => innerWidth === 780 && innerHeight <= 560);
        }
        await page.evaluate(preferences, {theme, lang});
        await page.reload({waitUntil: "domcontentloaded"});
        await audit(page, `electron-${theme}-${lang}`, true, lang === "zh" ? mainland : international);
      } finally {
        if (electron) {
          // A development shell may keep a background task open after sign-in.
          // Allow graceful quit, then tear down this disposable process.
          const fallback = setTimeout(() => electron.process().kill("SIGKILL"), 3000);
          try { await electron.close(); } finally { clearTimeout(fallback); }
        }
        cleanup();
      }
    }
    console.log("Screenshots", shots);
  } finally {
    if (browser) await browser.close();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
  }
})().catch(error => { console.error(serverError || error); process.exitCode = 1; });
