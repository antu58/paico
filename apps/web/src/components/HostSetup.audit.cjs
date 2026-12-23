// From apps/web with Playwright on NODE_PATH and Electron installed in apps/desktop:
// SKIFF_QA_DIR=<absolute current tests/.runs/run-id> node src/components/HostSetup.audit.cjs
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {join, sep} = require("node:path");
const {realpathSync, mkdtempSync, writeFileSync} = require("node:fs");
const output = realpathSync(process.env.SKIFF_QA_DIR);
assert(output.startsWith(realpathSync("../../tests/.runs") + sep));

async function audit(electron, origin) {
  const profile = mkdtempSync(join(output, electron ? "desktop-" : "chrome-"));
  const entry = join(profile, "window.cjs");
  if (electron) writeFileSync(entry, `
    const {app, BrowserWindow} = require("electron");
    app.setPath("userData", __dirname);
    app.whenReady().then(() => {
      global.win = new BrowserWindow({width:960,height:720});
      global.win.loadURL("about:blank");
    });
  `);
  const app = electron ? await _electron.launch({executablePath:require("../../../desktop/node_modules/electron"),
    args:["--user-data-dir=" + profile, entry]}) :
    await chromium.launchPersistentContext(profile, {channel:"chrome"});
  try {
    const page = electron ? await app.firstWindow({timeout:10000}) : app.pages()[0];
    await page.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
    page.setDefaultTimeout(8000);
    const shot = async name => {
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
        [...document.querySelectorAll("dialog,button")].every(el => {
          const rect = el.getBoundingClientRect();
          return rect.left >= 0 && rect.right <= innerWidth && rect.bottom <= innerHeight;
        })));
      await page.screenshot({path:join(output, name+".png"),animations:"disabled",scale:"css"});
    };
    for (const skip of [false,true]) {
      await page.setViewportSize({width:skip ? 360 : 960,height:720});
      await page.goto(origin+"/?scene=desktop"+(skip?"&skip&dark&en":""));
      await page.getByText("Codex").waitFor();
      assert.equal(await page.getByText(/跳过|Skip/).count(), Number(skip));
      await page.getByRole("button",{name:skip?"Enable":"启用",exact:true}).waitFor();
      assert.doesNotMatch(await page.locator(".host-step").innerText(), /安装|install/i);
      await shot((electron?"":"chrome-")+(skip ? "optional" : "required"));
    }
    if (electron) {
      await page.setViewportSize({width:960,height:720});
      await page.goto(origin+"/?scene=memory&en&dark");
      await page.locator(".pai-memory").waitFor();
      await shot("desktop-memory");
      await page.evaluate(() => window.dispatchEvent(new Event("pagehide")));
      await page.getByText("Memory is currently unavailable.").waitFor();
      assert.equal(await page.locator(".pai-memory").count(), 0);
      await shot("desktop-memory-hidden");
      return;
    }
    for (const wide of [true,false]) {
      const suffix = wide ? "" : "&dark&en";
      const size = wide ? "wide" : "phone";
      await page.setViewportSize(wide ? {width:1100,height:740} : {width:320,height:568});
      await page.goto(origin+"/?scene=guide"+suffix);
      const choices = page.locator(".host-options button");
      await choices.first().waitFor();
      await shot(size+"-guide");
      if (!wide) {
        await choices.first().click();
        await page.getByText(/Enable a chat-capable agent/).waitFor();
        await shot("phone-computer");
        await page.keyboard.press("Escape");
      }
      await choices.nth(wide ? 0 : 1).click();
      await page.getByRole("dialog").waitFor();
      assert.equal(await page.getByRole("button", {name:/刷新状态|Refresh status/}).count(), 0);
      await shot(size+"-instructions");
      await page.keyboard.press("Escape");
      await page.getByRole("dialog").waitFor({state:"detached"});
      await page.goto(origin+"/?scene=name"+suffix);
      const input = page.getByRole("textbox");
      await input.fill("星辉");
      await input.press("Enter");
      await page.getByRole("alert").waitFor();
      assert.equal(await input.inputValue(), "星辉");
      await shot(size+"-name");
      await page.goto(origin+"/?scene=memory"+suffix+(wide?"":"&offline"));
      await page.locator(wide ? ".pai-memory" : "dialog [role=status]").waitFor();
      await shot(size+"-memory");
      await page.goto(origin+"/?scene=destination"+suffix);
      await page.locator(".profile-card select").first().waitFor();
      assert.equal(await page.locator(".profile-card select").count(), 2);
      await shot(size+"-destination");
    }
  } finally { await app.close(); }
}

(async () => {
  const {createServer} = await import("vite");
  const server = await createServer({mode:"preview", server:{host:"127.0.0.1",port:0}, plugins:[{
    name:"host-setup-test",
    transformIndexHtml:{order:"pre", handler:html => html.replace("/src/main.tsx", "/src/components/HostSetup.audit.tsx")},
  }]});
  try {
    await server.listen();
    const port = server.httpServer.address().port;
    console.log("Local renderer port",port);
    for (const electron of [false,true]) await audit(electron, "http://127.0.0.1:"+port);
  } finally { await server.close(); }
})().catch(error => { console.error(error); process.exitCode=1; });
