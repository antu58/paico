// Real Chrome regression with an isolated, mocked Identity + Skiff origin.
// Build: VITE_MODE=remote VITE_API_BASE=/ VITE_BASE_PATH=/skiff/ VITE_OIDC_CLIENT_ID=skiff-client npm --prefix apps/web run build
// SKIFF_QA_CASE=admin-1440-light-zh python3 tests/run.py tests/operations/ui/operations-entry-browser.audit.cjs
const assert = require("node:assert/strict");
const { mkdirSync, readFileSync } = require("node:fs");
const { extname, join, resolve } = require("node:path");
const { chromium } = require("playwright");

const origin = "https://skiff.example.test:8443";
const dist = resolve(__dirname, process.env.SKIFF_QA_WEB_DIST || "../../../apps/web/dist");
const out = process.env.SKIFF_QA_DIR;
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".webmanifest": "application/manifest+json" };
const account = { user_id:"fixture-admin", subject:"fixture-admin" };
const snapshot = {...require("../../../packages/protocol/testdata/host-v1/http.json").complete.body,skills:[],tasks:[],workers:[],connectors:[],sessions:[],collaborations:[],schedules:[],notifications:[]};
mkdirSync(out, {recursive:true});

async function audit(browser, theme, lang, width, admin) {
  const name = lang==="zh" ? (admin ? "测试管理员" : "测试用户") : (admin ? "Demo Admin" : "Demo User");
  const profile = { id:account.user_id, name, email:"demo@example.test", email_verified:true, phone:"••• •••• 0000", phone_verified:true };
  const height = width < 768 ? 844 : width === 1280 ? 800 : 900;
  const context = await browser.newContext({
    viewport:{width,height}, colorScheme:theme,
    locale:lang==="zh"?"zh-CN":"en-US", serviceWorkers:"block",
  });
  let renewals = 0;
  await context.addInitScript(({theme,lang,name,email}) => {
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.auth.session", JSON.stringify({token:"fixture-only",refreshToken:"fixture-refresh",email,name,expiresAt:Date.now()+900_000,loginId:"fixture"}));
  }, {theme,lang,name,email:profile.email});
  await context.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) return route.abort();
    const path = url.pathname;
    const json = data => route.fulfill({json:data});
    if (path.startsWith("/skiff/operations/")) return route.fulfill({contentType:"text/html",body:"Operations fixture"});
    if (path === "/oauth2/browser-session") {
      assert.equal(req.method(),"POST");
      assert.equal(req.headers().authorization,undefined);
      renewals++;
      // A transient failure must preserve OAuth; an explicit 401 ends the session.
      return route.fulfill({status:503,json:{error:"temporarily_unavailable"}});
    }
    if (path === "/identity-api/oauth2/token") return json({access_token:"fixture-account",refresh_token:"fixture-rotated",expires_in:300});
    if (path === "/identity-api/api/me") return json({...profile,is_admin:admin});
    if (path === "/identity-api/api/me/invite-code") {
      assert.equal(req.method(),"GET");
      return json({registration_mode:"open",enabled:false,user_invite_quota:0,invite_code:null,used_count:0,uses:[],total:0});
    }
    if (path === "/identity-api/api/me/personal-access-tokens") return json({personal_access_tokens:[]});
    if (path === "/api/me") return json(account);
    if (path === "/api/v1/workspace") return json(snapshot);
    if (path === "/api/v1/bot-avatars") return json([]);
    if (path === "/notifications/stream") return route.fulfill({status:200,contentType:"text/event-stream",body:": fixture\n\n"});
    if (path.startsWith("/push/")) return json({});
    if (path.startsWith("/skiff/")) {
      const file = resolve(dist,path.slice("/skiff/".length)||"index.html");
      if (!file.startsWith(dist + "/")) return route.abort();
      try { return route.fulfill({body:readFileSync(file),contentType:types[extname(file)]||"application/octet-stream"}); }
      catch { return route.fulfill({status:404}); }
    }
    return route.fulfill({status:404,json:{error:"fixture missing route"}});
  });
  try {
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror",error=>errors.push(error.message));
    await page.goto(origin+"/skiff/");
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    page.setDefaultTimeout(8_000);
    if (width < 768) await page.getByRole("navigation",{name:lang==="zh"?"手机导航":"Mobile navigation"}).getByRole("button",{name:lang==="zh"?"我的":"Me",exact:true}).click();
    else await page.locator(".account-button").click();
    await page.getByRole("button",{name:width<768?/^(账号中心|Account Center)$/:/^(账号|Account)$/}).click();
    const dialog = page.getByRole("dialog",{name:lang==="zh"?"账号中心":"Account Center",exact:true});
    await dialog.locator(".profile-nickname").waitFor();
    const link = dialog.getByRole("link",{name:lang==="zh"?"管理后台":"Operations"});
    assert.equal(await link.count(),admin?1:0);
    assert.ok(renewals >= 1);
    assert.ok(await page.locator('[data-auth-state="signed-in"]').count());
    if (width >= 768) {
      await dialog.evaluate(el=>Promise.all(el.getAnimations().map(animation=>animation.finished)));
      const metrics = await dialog.locator(".modal-body").evaluate(panel => {
        const button = panel.querySelector(".account-delete-row button");
        const css = getComputedStyle(button);
        const row = panel.querySelector(".account-delete-row").getBoundingClientRect();
        return {
          overflow: panel.scrollHeight - panel.clientHeight,
          bottomGap: panel.getBoundingClientRect().bottom - button.getBoundingClientRect().bottom,
          fill: css.backgroundColor,
          centered: Math.abs(row.x+row.width/2 - (button.getBoundingClientRect().x+button.getBoundingClientRect().width/2)) < 1 && css.textAlign==="center",
        };
      });
      console.log("Account",theme,lang,width,admin,metrics);
      assert.equal(metrics.overflow,0);
      assert.equal(metrics.centered,true);
      assert.ok(metrics.bottomGap >= 8);
      assert.equal(metrics.fill,"rgba(0, 0, 0, 0)");
    }
    if (admin) {
      await link.scrollIntoViewIfNeeded();
      assert.equal(await link.getAttribute("href"),origin+"/skiff/operations/");
      const bounds = await link.boundingBox();
      assert.ok(bounds.x>=0 && bounds.y>=0 && bounds.x+bounds.width<=width && bounds.y+bounds.height<=height);
      await page.screenshot({path:join(out,`chrome-${theme}-${lang}-${width}-admin.png`),animations:"disabled"});
      const popup = context.waitForEvent("page");
      await link.click();
      const operations = await popup;
      await operations.waitForURL(origin+"/skiff/operations/");
      await operations.close();
    } else {
      await page.screenshot({path:join(out,`chrome-${theme}-${lang}-${width}-user.png`),animations:"disabled"});
    }
    if(width>=768) {
      await dialog.locator(".account-delete-row button").click();
      await page.getByRole("dialog",{name:lang==="zh"?"注销账号":"Delete Account",exact:true}).waitFor();
    }
    assert.deepEqual(errors,[]);
    console.log("PASS",theme,lang,width,admin?"admin":"user", "SSO failure isolated from login");
  } finally {
    await context.close();
  }
}

(async()=>{
  const {selectMatrix}=require("../../shared/browser.cjs");
  const cases=selectMatrix([["admin",1440],["admin",1280],["admin",390],["user",1440],["user",1280]],["light","dark"],["zh","en"]);
  const browser=await chromium.launch({channel:"chrome",headless:true});
  try {
    for (const [role,width,theme,lang] of cases) await audit(browser,theme,lang,width,role==="admin");
  } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
