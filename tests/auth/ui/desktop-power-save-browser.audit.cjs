// Real Chrome + Electron integration audit, using only isolated temporary profiles.
// Start apps/web with VITE_MODE=preview npm run dev -- --port 4187.
// Build apps/desktop, then run this script with NODE_PATH resolving playwright.
const assert = require("node:assert/strict");
const { mkdirSync, readFileSync, writeFileSync } = require("node:fs");
const { resolve, join } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const executablePath = require("../../../apps/desktop/node_modules/electron");
const previewURL = process.env.SKIFF_AUDIT_URL || "http://127.0.0.1:4187/";
const { userData: profile, cleanup } = resolveDesktopTestUserData();
const entry = join(profile, "audit-entry.cjs");
const trace = join(profile, "power-trace.json");
const settings = join(profile, "desktop-settings.json");
const screenshots = process.env.SKIFF_QA_DIR;
const events = [];
const errors = [];
const observe = (page) => {
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
};
const switchControl = (page) => page.getByRole("switch", { name: /防止电脑休眠|Prevent computer sleep/ });
async function checked(control, value) {
  await control.waitFor({ state: "visible" });
  await control.page().waitForFunction(
    ({ label, value }) => [...document.querySelectorAll('[role="switch"]')].some(
      (node) => node.getAttribute("aria-label") === label && node.getAttribute("aria-checked") === String(value) && !node.disabled,
    ),
    { label: await control.getAttribute("aria-label"), value },
  );
}
async function insideViewport(locator) {
  const box = await locator.boundingBox();
  assert.ok(box, "missing layout");
  const { width, height } = await locator.page().evaluate(() => ({ width: innerWidth, height: innerHeight }));
  assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= width + 1 && box.y + box.height <= height + 1, JSON.stringify({ box, width, height }));
}
async function setTheme(page, theme, lang = "zh") {
  await page.evaluate(({ theme, lang }) => {
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
  }, { theme, lang });
  await page.reload();
  await page.locator(".app-shell").waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"), theme);
}
async function openAccount(page) {
  await page.getByRole("button", { name: "用户菜单" }).click();
  await page.locator(".account-menu").waitFor();
  await insideViewport(page.locator(".account-menu"));
}
async function openDeviceSettings(page) {
  await openAccount(page);
  await page.getByRole("button",{name:/^(设置|Settings)$/}).click();
  const dialog=page.locator(".settings-dialog");
  await dialog.waitFor();await insideViewport(dialog);
  await dialog.getByRole("button",{name:/^(本机设备|Local Device)$/}).click();
}
async function assertNoServerSettings(page) {
  assert.equal(await page.getByText(/服务器与代理|服务器接入|Server & proxy|Server connection/).count(), 0);
  assert.equal(await page.evaluate(() => typeof window.skiffDesktop?.saveServerSettings), "undefined");
}

// Observe the real native menu and blocker operations without adding
// test-only IPC handlers or altering the production main process.
const entrySource = `
const { Tray, powerSaveBlocker } = require("electron");
const { writeFileSync } = require("node:fs");
const trace = [];
const active = new Set();
const start = powerSaveBlocker.start.bind(powerSaveBlocker);
const stop = powerSaveBlocker.stop.bind(powerSaveBlocker);
powerSaveBlocker.start = (type) => {
  const id = start(type);
  active.add(id);
  trace.push({ action: "start", type, id });
  writeFileSync(${JSON.stringify(trace)}, JSON.stringify(trace));
  return id;
};
powerSaveBlocker.stop = (id) => {
  stop(id);
  active.delete(id);
  trace.push({ action: "stop", id });
  writeFileSync(${JSON.stringify(trace)}, JSON.stringify(trace));
};
const setMenu = Tray.prototype.setContextMenu;
Tray.prototype.setContextMenu = function(menu) {
  globalThis.auditMenu = menu;
  return setMenu.call(this, menu);
};
globalThis.auditActive = active;
require(${JSON.stringify(resolve(__dirname, "../../../apps/desktop/dist/main.js"))});
`;

async function launchElectron() {
  const app = await _electron.launch({
    executablePath,
    args: [entry, "--user-data-dir=" + profile, "--disable-gpu"],
    env: {
      ...process.env,
      SKIFF_GATEWAY_URL: "http://127.0.0.1:28130",
      SKIFF_WEB_URL: previewURL,
      SKIFF_RUNNER_BINARY: join(profile, "nonexistent-runner"),
    },
    timeout: 30000,
  });
  try {
    await assertDesktopUserData(app, profile);
    const page = await app.firstWindow();
    observe(page);
    await page.locator(".app-shell").waitFor();
    await app.evaluate(({ app }) => app.whenReady());
    await page.waitForTimeout(100);
    return { app, page };
  } catch (error) {
    await app.close();
    throw error;
  }
}
async function nativeState(app) {
  return app.evaluate(({ powerSaveBlocker }) => ({
    checked: globalThis.auditMenu.items.find((item) => item.type === "checkbox").checked,
    active: [...globalThis.auditActive].filter((id) => powerSaveBlocker.isStarted(id)).length,
  }));
}
async function trayClick(app) {
  await app.evaluate(({ BrowserWindow }) => {
    const item = globalThis.auditMenu.items.find((item) => item.type === "checkbox");
    item.click(item, BrowserWindow.getAllWindows()[0], {});
  });
}
async function expectNative(app, enabled) {
  assert.deepEqual(await nativeState(app), { checked: enabled, active: enabled ? 1 : 0 });
}
function readTrace() {
  return JSON.parse(readFileSync(trace, "utf8"));
}

(async () => {
  let browser;
  let electron;
  let desktopPage;
  try {
    writeFileSync(entry, entrySource);
    browser = await chromium.launch({ channel: "chrome", headless: true });
    if (screenshots) mkdirSync(screenshots, { recursive: true });
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    observe(page);
    await page.goto(previewURL);
    await page.locator(".app-shell").waitFor();
    for (const theme of ["dark", "light"]) {
      await setTheme(page, theme);
      assert.equal(await page.evaluate(() => typeof window.skiffDesktop), "undefined");
      await openAccount(page);
      assert.equal(await switchControl(page).count(), 0);
      await assertNoServerSettings(page);
      if (screenshots) await page.screenshot({ path: join(screenshots, `chrome-account-${theme}.png`) });
      await page.keyboard.press("Escape");
      events.push("Chrome " + theme + ": no desktop power controls");
    }
    await browser.close();
    browser = undefined;

    ({ app: electron, page: desktopPage } = await launchElectron());
    await expectNative(electron, false);
    const { size, minimum } = await electron.evaluate(({ BrowserWindow }) => ({
      size: BrowserWindow.getAllWindows()[0].getSize(),
      minimum: BrowserWindow.getAllWindows()[0].getMinimumSize(),
    }));
    for (const [theme, lang, dimensions] of [["dark", "zh", size], ["light", "en", minimum]]) {
      await electron.evaluate(({ BrowserWindow }, size) => BrowserWindow.getAllWindows()[0].setSize(...size), dimensions);
      await setTheme(desktopPage, theme, lang);
      await openDeviceSettings(desktopPage);
      await assertNoServerSettings(desktopPage);
      if (screenshots) await desktopPage.screenshot({ path: join(screenshots, `electron-account-${theme}.png`) });
      const quick = switchControl(desktopPage);
      await checked(quick, false);
      await insideViewport(quick);
      await quick.focus();
      await desktopPage.keyboard.press("Space");
      await checked(quick, true);
      await expectNative(electron, true);
      await trayClick(electron);
      await checked(quick, false);
      await expectNative(electron, false);
      await desktopPage.keyboard.press("Escape");
      assert.equal(await quick.count(), 0);
      await trayClick(electron);
      await expectNative(electron, true);
      await openDeviceSettings(desktopPage);
      await checked(quick, true);
      await quick.focus();
      await desktopPage.keyboard.press("Space");
      await checked(quick, false);
      await expectNative(electron, false);
      await desktopPage.keyboard.press("Escape");
      assert.equal(await quick.count(), 0);
      events.push("Electron " + theme + ": local device settings and native tray blocker synchronization; keyboard and bounds; no server settings");
    }
    await trayClick(electron);
    await expectNative(electron, true);
    assert.deepEqual(JSON.parse(readFileSync(settings, "utf8")), { preventSleep: true });
    await electron.close();
    electron = undefined;
    const finished = readTrace();
    assert.equal(finished.at(-1).action, "stop", "quit releases the actual blocker");
    assert.equal(finished.filter((e) => e.action === "start").length, finished.filter((e) => e.action === "stop").length);
    ({ app: electron, page: desktopPage } = await launchElectron());
    await expectNative(electron, true);
    await openDeviceSettings(desktopPage);
    await checked(switchControl(desktopPage), true);
    await switchControl(desktopPage).click();
    await checked(switchControl(desktopPage), false);
    await expectNative(electron, false);
    assert.deepEqual(JSON.parse(readFileSync(settings, "utf8")), { preventSleep: false });
    await electron.close();
    electron = undefined;
    events.push("Electron restart restores enabled preference, quit releases native lock, disable persists");
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({ events, errors, size, minimum }));
  } finally {
    if (browser) await browser.close();
    if (electron) await electron.close();
    cleanup();
  }
})().catch((error) => {
  console.error(error, { events, errors });
  process.exitCode = 1;
});
