// Use the same preview server, transcript and geometry checks as Chrome.
const { _electron } = require("playwright");
const { resolve, join } = require("node:path");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const { checkTranscript } = require("./message-time.audit.cjs");

async function run() {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix([1440, 1280], ["light", "dark"], ["zh", "en"]);
  const url = new URL(process.env.SKIFF_QA_URL);
  if (url.protocol !== "http:" || !["127.0.0.1","localhost"].includes(url.hostname)) throw Error("Local preview required");
  const { userData, cleanup } = resolveDesktopTestUserData();
  let electron;
  try {
    electron = await _electron.launch({
      executablePath: require("../../../apps/desktop/node_modules/electron"),
      args: [resolve(__dirname, "../../../apps/desktop"), "--user-data-dir=" + userData, "--use-mock-keychain", "--disable-background-networking"],
      env: {...process.env, SKIFF_WEB_URL: url.href, SKIFF_GATEWAY_URL: "http://127.0.0.1:1", SKIFF_RUNNER_BINARY: join(userData, "no-runner")},
    });
    await assertDesktopUserData(electron, userData);
    const page = await electron.firstWindow();
    for (const [width, theme, lang] of cases) {
      await electron.evaluate(({BrowserWindow}, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 900), width);
      await page.waitForFunction(w => innerWidth === w, width);
      await checkTranscript(page, "electron", theme, lang);
      console.log("PASS", width, theme, lang);
    }
  } finally {
    await electron?.close();
    cleanup();
  }
}
run().catch(error => {console.error(error); process.exitCode = 1;});
