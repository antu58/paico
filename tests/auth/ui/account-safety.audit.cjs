// Run against VITE_MODE=preview on loopback, with the desktop build and Playwright.
const assert = require("node:assert/strict");
const { chromium, _electron } = require("playwright");
const { mkdirSync, mkdtempSync, rmSync } = require("node:fs");
const { join, resolve } = require("node:path");
const base = new URL(process.env.SKIFF_QA_URL);
assert.equal(base.hostname, "127.0.0.1");
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, { recursive: true });

async function check(page, platform, lang, theme) {
  page.setDefaultTimeout(8000);
  const mobile = platform === "mobile", key = [platform, lang, theme].join("-");
  const t = (zh,en) => lang === "zh" ? zh : en;
  const origin = platform === "electron" ? new URL(page.url()) : base;
  assert.equal(origin.hostname,"127.0.0.1");
  const blocked = [];
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.origin === origin.origin && !/^\/(identity-api|api)\//.test(url.pathname)) return route.continue();
    blocked.push(url.pathname);
    return route.abort();
  });
  await page.addInitScript(({lang, theme}) => {
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
  }, {lang, theme});
  await page.goto(origin.href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  const button = (root, zh, en) => root.getByRole("button", { name: t(zh,en), exact: true });
  const shot = async name => {
    await page.mouse.move(0,0);
    await page.evaluate(() => document.fonts.ready);
    if (process.env.SKIFF_QA_CASE==="all" || name==="4-warning" || name==="6-enabled")
      await page.screenshot({path:join(out,key+"-"+name+".png"),animations:"disabled"});
    assert(await page.locator("dialog[open]").evaluateAll(dialogs => dialogs.every(dialog => {
      const r = dialog.getBoundingClientRect(), body = dialog.querySelector(".modal-body, .rail-detail");
      return r.top >= -1 && r.bottom <= innerHeight + 1 && r.left >= -1 && r.right <= innerWidth + 1
        && body.scrollWidth <= body.clientWidth + 1;
    })),key+" "+name);
  };
  const menu = page.locator(".account-options");
  if (mobile) await button(page.locator(".mobile-nav"),"我的","Me").click();
  else {
    await page.locator(".account-button").click();
    await button(menu,"设置","Settings").click();
  }
  const root = page.locator(mobile ? ".profile-page" : ".settings-dialog");
  if(mobile) await root.locator(".profile-identity").waitFor();
  else assert.equal(await root.locator(".profile-identity,.account-center-nav").count(),0);
  assert.doesNotMatch(await root.innerText(), /退出登录|sign out/i);
  await shot("1-root");
  if(mobile) await root.locator(".profile-identity").click();
  else {
    await button(root,"关闭","Close").click();
    await page.locator(".account-button").click();
    await button(menu,"账号","Account").click();
  }
  const center = page.locator(".account-center-modal");
  const remove = button(center,"注销账号","Delete Account");
  await remove.waitFor();
  assert.equal(await page.locator("dialog[open]").count(),1);
  assert((await remove.boundingBox()).height >= 44);
  await shot("2-account");
  const signOut = button(center,"退出登录","Sign Out");
  await signOut.click();
  const top = page.locator("dialog[open]").last();
  await shot("3-signout");
  await button(top,"取消","Cancel").click();
  await remove.click();
  await shot("4-warning");
  const phrase = t("我确认注销账号","I confirm account deletion");
  const inputs = page.locator(".account-deletion input");
  const field = inputs.nth(1), confirm = button(top,"确认注销","Confirm Deletion");
  const send = button(top,"发送验证码","Send code");
  assert.equal(await field.inputValue(),"");
  assert(await confirm.isDisabled());
  await field.fill(phrase);
  await page.keyboard.press("Escape");
  await remove.click();
  assert.equal(await field.inputValue(),"");
  await inputs.first().fill("preview@skiff.local");
  for (const invalid of ["",phrase.slice(1),phrase+" ", " "+phrase,phrase+"！", t("我确认注销帐号",phrase.toLowerCase())]) {
    await field.fill(invalid);
    assert(await send.isDisabled() && await confirm.isDisabled());
  }
  await field.fill(phrase);
  await send.click();
  await inputs.nth(2).fill("123456");
  await field.fill(phrase.slice(0,-1));
  assert(await confirm.isDisabled());
  await shot("5-disabled");
  await field.fill(phrase);
  await field.press("Enter");
  await inputs.nth(2).press("Enter");
  assert(await confirm.isEnabled());
  await shot("6-enabled");
  await confirm.press("Enter");
  await confirm.waitFor();
  if (mobile && theme === "light") {
    await page.setViewportSize({width:320,height:420});
    const style = await page.addStyleTag({content:".account-deletion :is(p,label,input,button) { font-size: 20px !important; }"});
    await field.focus();
    await field.scrollIntoViewIfNeeded();
    await shot("7-large");
    await style.evaluate(el=>el.remove());
    await page.setViewportSize({width:375,height:815});
  }
  await button(top,"取消","Cancel").click();
  await remove.click();
  assert.equal(await field.inputValue(),"");
  await button(top,"取消","Cancel").click();
  if (!mobile) {
    await button(center,"关闭","Close").click();
    await page.locator(".account-button").click();
    await button(menu,"账号","Account").click();
  }
  await signOut.click();
  await button(top,"退出登录","Sign Out").click();
  await button(page,"进入预览","Enter preview").waitFor();
  assert.equal(await page.locator("dialog[open]").count(),0);
  await button(page,"进入预览","Enter preview").click();
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  assert(!blocked.some(p => p.includes("deletion") || p.includes("logout")));
  console.log("PASS",key);
}

async function run() {
  const desktop = resolve(__dirname,"../../../apps/desktop");
  const {selectCases} = require("../../shared/browser.cjs");
  const cases = [];
  for (const platform of ["chrome","mobile","electron"])
    for (const lang of ["zh","en"]) for (const theme of ["light","dark"]) cases.push([platform,lang,theme]);
  let browser;
  try {
    for (const [platform,lang,theme] of selectCases(cases)) {
      if (platform !== "electron") {
        browser ??= await chromium.launch({channel:"chrome"});
        const mobile = platform === "mobile";
        const page = await browser.newPage({viewport:mobile?{width:375,height:815}:{width:1280,height:840},hasTouch:mobile});
        try { await check(page, platform, lang, theme); } finally { await page.close(); }
        continue;
      }
      const profile = mkdtempSync(join(out,"electron-"));
      let app;
      try {
        app = await _electron.launch({
          executablePath:require(join(desktop,"node_modules/electron")),
          args:[desktop,"--user-data-dir="+profile],
          env:{...process.env, SKIFF_WEB_URL:base.href, SKIFF_GATEWAY_URL:"http://127.0.0.1:1"}
        });
        const page = await app.firstWindow();
        await page.waitForURL("http://127.0.0.1:**");
        await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1210,820));
        await check(page,"electron",lang,theme);
      } finally { await app?.close(); rmSync(profile,{recursive:true,force:true}); }
    }
  } finally { await browser?.close(); }
}
run().catch(error=>{ console.error(error); process.exitCode=1; });
