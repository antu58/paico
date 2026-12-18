// VITE_MODE=preview npm --prefix apps/web run dev -- --port 4372
// npm --prefix apps/desktop run build, then run with Playwright on NODE_PATH.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, mkdtempSync, rmSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join, resolve } = require("node:path");

const base = new URL(process.env.SKIFF_QA_URL || "http://127.0.0.1:4372/");
assert(["localhost","127.0.0.1"].includes(base.hostname));
const out = process.env.SKIFF_QA_DIR || "/tmp/paico-cloud-agent-loading-review";
mkdirSync(out, {recursive:true});

async function check(page, surface, theme, lang) {
  const zh = lang === "zh";
  const mobile = surface === "mobile";
  const name = surface + "-" + theme;
  const shot = state => page.screenshot({path:join(out,name+"-"+state+".png"),animations:"disabled"});
  page.setDefaultTimeout(10000);
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.goto(new URL("?previewCloud=personal", surface==="electron" ? page.url() : base).href);
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.evaluate(async()=>{
    const entry = performance.getEntriesByType("resource").find(item=>new URL(item.name).pathname==="/src/api/index.ts");
    const {api} = await import(entry?.name ?? "/src/api/index.ts");
    if (api.mode !== "preview") throw Error("Expected Preview");
    const save=api.updateCloudPreferences;
    window.writes=[];
    api.updateCloudPreferences=async value=>{window.writes.push(value);await save(value);};
  });
  if (mobile) await page.locator(".mobile-nav").getByRole("button",{name:zh?"我的":"Me",exact:true}).click();
  else await page.locator(".account-button").click();
  await page.locator(".pai-engine-entry:visible").click();
  const panel=page.locator(".cloud-accounts");
  await panel.locator(".cloud-account-row").first().waitFor();
  await shot("accounts");
  assert.equal(await panel.locator(".cloud-account-row").count(),7);
  const modal=page.locator("dialog.cloud-modal");
  await panel.locator(".cloud-choice").first().click();
  await modal.locator("select").nth(1).selectOption("gemini-fast");
  assert.equal(await modal.locator("select").count(),2);
  await shot("chat");
  await modal.getByRole("button",{name:zh?"保存":"Save",exact:true}).click();
  await modal.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(()=>window.writes),[{chat:{account_id:"oauth_google",model:"gemini-fast"}}]);
  await panel.locator(".cloud-choice").nth(1).click();
  await modal.locator("select").first().selectOption("oauth_google");
  await modal.locator("select").nth(1).selectOption("gemini-pro");
  await modal.locator("select").nth(2).selectOption("low");
  await shot("exec");
  await modal.getByRole("button",{name:zh?"保存":"Save",exact:true}).click();
  await modal.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(()=>window.writes[1]),{exec:{account_id:"oauth_google",model:"gemini-pro",thinking:"low"}});
  await panel.getByRole("button",{name:zh?"添加 API Key":"Add API key"}).click();
  await modal.locator('input[type=password]').waitFor();
  await shot("key");
  await modal.getByRole("button",{name:zh?"取消":"Cancel",exact:true}).click();
  console.log(name+": passed");
}

async function run() {
  const browser = await chromium.launch({channel:"chrome",headless:true});
  try {
    for (const surface of ["web","mobile"]) for (const theme of ["light","dark"]) {
      const mobile = surface==="mobile";
      const page = await browser.newPage({viewport:mobile?{width:390,height:920}:{width:1440,height:960},hasTouch:mobile});
      try { await check(page,surface,theme,mobile?"en":"zh"); }
      finally { await page.close(); }
    }
  } finally { await browser.close(); }

  const desktop = resolve(__dirname,"../../desktop");
  const profile = mkdtempSync(join(tmpdir(),"paico-cloud-"));
  const app = await _electron.launch({
    executablePath:require(join(desktop,"node_modules/electron")),
    args:[desktop,"--user-data-dir="+profile],
    env:{...process.env,SKIFF_WEB_URL:base.href},
  });
  try {
    const page = await app.firstWindow();
    await page.waitForURL("http://127.0.0.1:**");
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1360,900));
    for (const theme of ["light","dark"]) await check(page,"electron",theme,"zh");
  } finally { await app.close(); rmSync(profile,{recursive:true,force:true}); }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
