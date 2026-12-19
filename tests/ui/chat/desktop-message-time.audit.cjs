// Use the same preview server, transcript and geometry checks as Chrome.
const { _electron } = require("playwright");
const { resolve, join } = require("node:path");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const { checkTranscript } = require("./message-time.audit.cjs");

async function run() {
  const { userData, cleanup } = resolveDesktopTestUserData();
  let electron;
  try {
    electron = await _electron.launch({
      executablePath: require("../../../apps/desktop/node_modules/electron"),
      args: [resolve(__dirname, "../../../apps/desktop"), "--user-data-dir=" + userData],
      env: {...process.env, SKIFF_WEB_URL: process.env.SKIFF_QA_URL, SKIFF_RUNNER_BINARY: join(userData, "no-runner")},
    });
    await assertDesktopUserData(electron, userData);
    const page = await electron.firstWindow();
    for (const width of [1440, 1280]) {
      await electron.evaluate(({BrowserWindow}, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 900), width);
      await page.waitForFunction(w => innerWidth === w, width);
      for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) {
        await checkTranscript(page, "electron", theme, lang, () => electron.evaluate(({clipboard}) => clipboard.readText()));
      }
    }
  } finally {
    await electron?.close();
    cleanup();
  }
}
run().catch(error => {console.error(error); process.exitCode = 1;});
