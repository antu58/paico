// Start the Web preview locally with VITE_MODE=preview and expose Playwright through NODE_PATH.
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {_electron} = require("playwright");
const {assertDesktopUserData, resolveDesktopTestUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const {auditPage} = require("./member-connectors-browser.audit.cjs");

(async () => {
  const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199";
  const out = process.env.SKIFF_QA_DIR;
  mkdirSync(out,{recursive:true});
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["light","dark"], ["zh","en"]);
  for (const [theme,lang] of cases) {
    const {userData, cleanup} = resolveDesktopTestUserData();
    let desktop;
    try {
      desktop = await _electron.launch({
        executablePath:require("../../../apps/desktop/node_modules/electron"),args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+userData,"--headless","--disable-gpu"],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(userData,"no-runner")},
      });
      await assertDesktopUserData(desktop,userData);
      const page = await desktop.firstWindow();
      await desktop.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setContentSize(1440,950));
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      assert.equal(await page.evaluate(() => window.skiffDesktop.isDesktop),true);
      // The first launch may already have seeded example names in the OS language.
      // Set up the requested sample dataset inside this new, isolated test profile.
      await page.evaluate(({theme,lang}) => {
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language",lang);
        localStorage.removeItem("skiff.preview.v2");
      },{theme,lang});
      await page.reload();
      page.setDefaultTimeout(10000);
      const width = await page.evaluate(() => innerWidth);
      const shots = await auditPage(page,{width,theme,lang,out,platform:"electron"});
      console.log("PASS", await desktop.evaluate(() => process.versions.electron), width, theme, lang, shots.length);
    } finally {
      if (desktop) await desktop.close();
      cleanup();
    }
  }
})().catch(error => {console.error(error);process.exitCode=1;});
