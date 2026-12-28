// Local, disposable Identity + Mailpit only. Never save OTPs, tickets, URLs or full codes.
const assert = require("node:assert/strict");
const {mkdirSync, readFileSync} = require("node:fs");
const {resolve, join} = require("node:path");
const {randomUUID, createHash, X509Certificate} = require("node:crypto");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const {selectMatrix} = require("../../shared/browser.cjs");
const cases = selectMatrix(["chrome", "electron"], ["light", "dark"]);
assert.equal(process.env.PAICO_E2E_ISOLATED, "1");
function local(name) {
  const url = new URL(process.env[name]);
  assert.ok(url.protocol==="http:" || (name==="SKIFF_QA_URL" && url.protocol==="https:"));
  assert.equal(url.hostname, "127.0.0.1");
  assert.ok(url.port && !url.username && !url.password && url.pathname === "/" && !url.search && !url.hash);
  return url.origin;
}
const gateway = local("SKIFF_QA_URL"), mail = local("SKIFF_QA_MAIL_URL");
const pinned = [];
if (gateway.startsWith("https:")) {
  const cert = new X509Certificate(readFileSync(process.env.NODE_EXTRA_CA_CERTS));
  assert.equal(cert.checkIP("127.0.0.1"), "127.0.0.1");
  const spki = cert.publicKey.export({type:"spki",format:"der"});
  pinned.push("--ignore-certificate-errors-spki-list="+createHash("sha256").update(spki).digest("base64"));
}
const root = resolve(process.env.SKIFF_QA_DIR);
const button = (page, name) => page.getByRole("button", {name, exact:true});
const read = async path => (await fetch(mail + "/api/v1/" + path, {redirect:"error"})).json();
let stage;
function step(message) { stage = message; console.log(message); }

async function verify(page, email) {
  const prior = new Set((await read("messages")).messages.map(m=>m.ID));
  await page.locator("input[type=email]").fill(email);
  const receipt = page.waitForResponse(r => new URL(r.url()).pathname === "/login/codes");
  await button(page, "发送验证码").click();
  const accepted = await receipt;
  assert.ok(accepted.ok(), "mail request status " + accepted.status());
  let code;
  for (let attempt=0; !code && attempt<60; attempt++) {
    const next = (await read("messages")).messages.find(m => !prior.has(m.ID) && m.To.some(t => t.Address === email));
    if (next) code = (await read("message/" + next.ID)).Text.match(/\b\d{6}\b/)?.[0];
    if (!code) await new Promise(done=>setTimeout(done,200));
  }
  assert.ok(code, "No local OTP");
  await page.locator("#login-verification-code").fill(code);
  const result = page.waitForResponse(r=>new URL(r.url()).pathname==="/login" && r.request().method()==="POST");
  await button(page, "登录").click();
  return (await result).status();
}
async function run(browser, client, theme) {
  const narrow = client === "chrome" && theme === "dark";
  const viewport = narrow ? {width:390,height:844} : {width:1280,height:850};
  const config = {locale:"zh-CN",colorScheme:theme,serviceWorkers:"block",viewport};
  const admin = await browser.newContext(config);
  const member = await browser.newContext(config);
  const guest = await browser.newContext(config);
  const marker = randomUUID().slice(0,8);
  let app, profile;
  const folder = join(root,client+"-"+theme);
  mkdirSync(folder,{recursive:true});
  const screen = async (page, state) => {
    await page.evaluate(()=>document.fonts.ready);
    await page.locator(".toast-stack .toast, .offline-connection").first().waitFor({state:"hidden"});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth > innerWidth),false);
    await page.screenshot({path:join(folder,state+".png"),animations:"disabled",
      style:".ops-invite-code code, .ops-new-invite code, .personal-invite strong, #login-invite-code:not([aria-invalid=true]) { -webkit-text-security: disc !important }"});
  };
  const settings = skin => {
    localStorage.setItem("skiff.language","zh");
    localStorage.setItem("skiff.theme",skin);
    Object.defineProperty(navigator, "clipboard", {configurable:true,value:{writeText:async value=>{window.copied=value;}}});
  };
  for (const context of [admin, member, guest]) {
    context.setDefaultTimeout(10000);
    await context.addInitScript(settings,theme);
  }
  const access = async context => {
    for (const path of ["/operations","/operations/","/operations/assets/private.js"]) {
      const r = await context.request.get(gateway+path,{maxRedirects:0});
      assert.equal(r.status(),404);
      assert.equal(r.headers().location,undefined);
      assert.match(r.headers()["cache-control"],/no-store/);
    }
  };
  try {
    step("guest 404 and administrator sign-in");
    await access(member);
    const ops=await admin.newPage();
    await ops.goto(gateway);
    assert.equal(await verify(ops,"admin@skiff.test"),200);
    await ops.locator(".app-shell").waitFor();
    step("admin policy");
    await ops.goto(gateway+"/operations/#registration-panel");
    const radio = value => ops.locator('input[name=registration_mode][value="'+value+'"]');
    await radio("invite_only").waitFor({state:"attached"});
    async function setPolicy(mode, quota) {
      await radio(mode).check();
      if (mode==="invite_only") await ops.locator("[name=user_invite_quota]").fill(String(quota));
      const save=button(ops,"保存策略");
      if (await save.isEnabled()) {
        const result = ops.waitForResponse(r=>r.request().method()==="PUT" && new URL(r.url()).pathname==="/admin/registration-policy");
        await save.click();
        const response = await result;
        assert.equal(response.status(),200);
        assert.equal((await response.json()).registration_mode,mode);
        await ops.locator(".ops-policy button:disabled").waitFor();
      }
    }
    await setPolicy("open");
    await setPolicy("admin_only");
    await setPolicy("invite_only",3);
    step("create an administrator code");
    await button(ops,"创建邀请码").click();
    await ops.locator("[name=max_uses]").fill("2");
    const note="体验邀请 "+marker;
    await ops.locator("[name=note]").fill(note);
    await button(ops.getByRole("dialog"),"创建邀请码").click();
    const code = await ops.locator(".ops-new-invite code").innerText();
    assert.match(code,/^[A-Z2-9]{10}$/);
    await button(ops.getByRole("dialog"),"复制").click();
    assert.ok(await ops.evaluate(code=>window.copied===code,code));
    await screen(ops,"admin-created");
    await button(ops,"完成").click();
    step("clean login");
    let page;
    if(client==="electron") {
      profile=resolveDesktopTestUserData();
      app=await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain",...pinned],
        env:{...process.env,SKIFF_WEB_URL:"",SKIFF_RUNNER_BINARY:"/nonexistent/paico-e2e",SKIFF_GATEWAY_URL:gateway,SKIFF_OIDC_CLIENT_ID:"skiff-client"}});
      await assertDesktopUserData(app,profile.userData);
      page=await app.firstWindow();
      await page.locator(".login-screen").waitFor();
      await page.addInitScript(settings,theme);
      await page.setViewportSize(theme==="dark"?{width:790,height:575}:viewport);
    } else page=await member.newPage();
    page.setDefaultTimeout(12000);
    const openInvitation = async () => {
      if (app) {
        await page.reload();
        await page.locator(".login-screen").waitFor();
        await app.evaluate(({app}, hint)=>app.emit("open-url",{preventDefault(){}},"skiff://login?invite="+hint),code.toLowerCase());
      } else await page.goto(gateway+"/?invite="+code.toLowerCase());
      await page.waitForFunction(()=>!!sessionStorage.getItem("paico.invite"));
      await page.locator("input[type=email]").waitFor();
    };
    await openInvitation();
    assert.ok(!page.url().includes(code.toLowerCase()));
    assert.equal(await page.locator("#login-invite-code").count(),0);
    await screen(page,"login");
    let verifies=0,activations=0;
    page.on("request",r=>{
      const path=new URL(r.url()).pathname;
      if (r.method()==="POST" && path==="/login") verifies++;
      if (path==="/login/activate") activations++;
    });
    step("rate limit and cancel without spending a use");
    assert.equal(await verify(page,"cancel-"+marker+"@skiff.test"),202);
    const field = page.locator("#login-invite-code");
    assert.ok((await field.inputValue())===code,"invitation was not prefilled");
    await field.fill("BADCODE2");
    for(let attempt=0;attempt<6;attempt++) {
      const response=page.waitForResponse(r=>new URL(r.url()).pathname==="/login/activate");
      await button(page,"完成注册").click();
      assert.equal((await response).status(),attempt===5 ? 429 : 400);
    }
    await page.getByRole("status").filter({hasText:/请 [0-9]+ 秒后再试/}).waitFor();
    assert.ok(await button(page,"完成注册").isDisabled());
    await screen(page,"rate-limit");
    await button(page,"取消").click();
    assert.equal(await field.count(),0);
    assert.equal(activations,6);
    assert.ok(!await page.evaluate(()=>sessionStorage.getItem("paico.invite")));
    step("verified new identity requests invitation");
    verifies=activations=0;
    await openInvitation();
    assert.equal(await verify(page,"guest-"+marker+"@skiff.test"),202);
    assert.ok((await field.inputValue())===code,"invitation was not prefilled");
    await screen(page,"invite");
    await field.fill("BADCODE2");
    await button(page,"完成注册").click();
    await page.getByRole("alert").filter({hasText:"邀请码"}).waitFor();
    assert.equal(await field.inputValue(),"BADCODE2");
    await screen(page,"invite-error");
    step("retry without another OTP");
    await field.fill("  "+code.slice(0,5).toLowerCase()+" "+code.slice(5)+" ");
    await button(page,"完成注册").click();
    await page.locator(".app-shell").waitFor();
    assert.equal(verifies,1); assert.equal(activations,2);
    if (client==="chrome") await access(member);
    step("claim and copy");
    await page.addLocatorHandler(page.locator(".host-onboarding"), async guide => button(guide,"暂不").click());
    const openAccount=async()=>{
      if(await page.locator(".account-button").isVisible()) {
        await page.locator(".account-button").click(); await button(page,"账号").click();
      } else {await button(page,"我的").click(); await button(page,"账号中心").click();}
      await page.locator(".personal-invite").waitFor();
    };
    await openAccount();
    await button(page,"领取邀请码").click();
    const own = await page.locator(".personal-invite strong").innerText();
    assert.ok(own!==code);
    await button(page,"复制邀请码").click();
    assert.ok(await page.evaluate(value=>window.copied===value,own));
    await button(page,"复制邀请链接").click();
    assert.ok(await page.evaluate(value=>window.copied===value,gateway+"/?invite="+own));
    await screen(page,"account");
    step("a second new member accepts the personal invite");
    const friend = await guest.newPage();
    await friend.goto(gateway+"/?invite="+own);
    assert.equal(await verify(friend,"friend-"+marker+"@skiff.test"),202);
    assert.ok((await friend.locator("#login-invite-code").inputValue())===own);
    await button(friend,"完成注册").click();
    await friend.locator(".app-shell").waitFor();
    await friend.close();
    await button(page.locator(".account-center-modal"),"关闭").click();
    await openAccount();
    await page.locator(".personal-invite .invite-use time").waitFor();
    await page.getByText("已用 1 / 3",{exact:true}).waitFor();
    await screen(page,"account-history");
    step("usage and revocation");
    await ops.locator("select[name=creator_type]").selectOption("admin");
    const row = ops.locator("tr").filter({hasText:note});
    await row.getByText("1 / 2",{exact:true}).waitFor();
    await button(row,"使用明细").click();
    await ops.locator(".ops-usage dt").waitFor();
    await screen(ops,"admin-history");
    await button(ops.getByRole("dialog"),"关闭").click();
    await button(row,"作废").click();
    await button(ops,"确认作废").click();
    await row.getByText("已作废",{exact:true}).waitFor();
    await screen(ops,"admin-revoked");
    await setPolicy("invite_only",0);
    await button(page.locator(".account-center-modal"),"关闭").click();
    await openAccount();
    await page.locator(".personal-invite").getByText("已停用",{exact:true}).waitFor();
    assert.equal(await button(page,"复制邀请码").count(),0);
    await page.getByText("已邀请 1 人",{exact:true}).waitFor();
    await screen(page,"account-disabled");
    step("PASS "+client+" "+theme);
  } finally {
    await app?.close(); profile?.cleanup();
    await admin.close(); await member.close(); await guest.close();
  }
}

(async()=>{
  const browser=await chromium.launch({channel:"chrome",args:pinned});
  try { for(const [client,theme] of cases) await run(browser,client,theme); }
  finally {await browser.close();}
})().catch(error=>{
  const frame=error.stack?.split("\n").find(line=>line.includes("invite-registration.audit.cjs:"))?.trim();
  console.error("Failed at", stage, error.name, frame || "");
  process.exitCode=1;
});
