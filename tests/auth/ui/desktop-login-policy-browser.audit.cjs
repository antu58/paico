// Packaged Electron and real Chrome visual audit, with isolated profiles and
// no real login or email-code requests. Run after package:mac.
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData, detectDesktopAuthState } = require("../../../apps/desktop/test/auth-session-harness.cjs");

const screenshots = process.env.SKIFF_QA_DIR;
const official = require("../../../apps/desktop/dist/server-settings").loadServerSettings(true, {}, resolve(__dirname, "../../../apps/desktop/dist-app/派派协作.app/Contents/Resources"));
const expectedTheme = (dark) => dark ? "rgb(8, 9, 10)" : "rgb(255, 255, 255)";

async function bounded(locator) {
  const box = await locator.boundingBox();
  const { width, height } = await locator.page().evaluate(() => ({ width: innerWidth, height: innerHeight }));
  assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= width + 1 && box.y + box.height <= height + 1,
    JSON.stringify({ box, width, height }));
  return box;
}

async function verifyLogin(page, lang, dark, name) {
  await page.locator(".login-screen").waitFor();
  await page.waitForFunction(() => document.documentElement.dataset.theme === "system");
  await page.waitForFunction((color) => getComputedStyle(document.documentElement).backgroundColor === color, expectedTheme(dark));
  assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).backgroundColor), expectedTheme(dark));
  assert.equal(await page.locator(".login-brand h1").innerText(), lang === "zh" ? "派派协作" : "PaiCo");
  assert.equal(await page.title(), lang === "zh" ? "派派协作" : "PaiCo");
  assert.equal(await page.getByText(/服务器与代理|服务器接入|Server & proxy|Server connection/).count(), 0);
  const language = page.locator(".login-language > button");
  const { x } = await bounded(language);
  assert.ok(x > await page.evaluate(() => innerWidth / 2), "language must be at the top right");
  await bounded(page.locator(".login-card"));
  await page.screenshot({ path: join(screenshots, name + ".png") });
  await language.click();
  const menu = page.locator(".login-language-menu");
  await menu.waitFor();
  await bounded(menu);
  assert.equal(await menu.getByRole("button", { name: lang === "zh" ? "跟随系统" : "System" }).getAttribute("aria-pressed"), "true");
  await page.screenshot({ path: join(screenshots, name + "-language.png"), animations: "disabled" });
  const alternate = lang === "zh" ? "English" : "简体中文";
  await menu.getByRole("button", { name: alternate }).click();
  assert.equal(await page.locator(".login-brand h1").innerText(), lang === "zh" ? "PaiCo" : "派派协作");
  assert.equal(await page.title(), lang === "zh" ? "PaiCo" : "派派协作");
  assert.equal(await menu.count(), 0);
  await page.screenshot({ path: join(screenshots, name + "-alternate-language.png") });
  await language.click();
  await menu.getByRole("button", { name: lang === "zh" ? "System" : "跟随系统" }).click();
  assert.equal(await page.locator(".login-brand h1").innerText(), lang === "zh" ? "派派协作" : "PaiCo");
  assert.equal(await page.title(), lang === "zh" ? "派派协作" : "PaiCo");
}

(async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  let electron, browser;
  try {
    mkdirSync(screenshots, { recursive: true });
    writeFileSync(join(profile, "server-settings.json"), JSON.stringify({ baseUrl: "http://127.0.0.1:1", clientId: "obsolete", proxyMode: "custom", proxyUrl: "http://127.0.0.1:2" }));
    electron = await _electron.launch({
      executablePath: resolve(__dirname, "../../../apps/desktop/dist-app/派派协作.app/Contents/MacOS/Skiff"),
      args: ["--user-data-dir=" + profile], timeout: 30000,
    });
    await assertDesktopUserData(electron, profile);
    const page = await electron.firstWindow();
    await page.emulateMedia({ colorScheme: null });
    assert.equal(await detectDesktopAuthState(page), "signed-out");
    const initial = await electron.evaluate(({ app, BrowserWindow, Menu, nativeTheme }) => {
      const win = BrowserWindow.getAllWindows()[0];
      return { name: app.getName(), source: nativeTheme.themeSource, dark: nativeTheme.shouldUseDarkColors,
        locale: app.getPreferredSystemLanguages()[0] || app.getLocale(), size: win.getSize(), minimum: win.getMinimumSize(),
        menu: Menu.getApplicationMenu().items.map(item => item.label) };
    });
    assert.equal(initial.source, "system");
    assert.equal(await page.evaluate(() => typeof window.skiffDesktop.saveServerSettings), "undefined");
    assert.deepEqual(await page.evaluate(() => window.skiffDesktop.serverSettings()), official);
    const lang = /^zh(?:[-_]|$)/i.test(initial.locale) ? "zh" : "en";
    assert.ok(initial.menu.includes(lang === "zh" ? "文件" : "File"), JSON.stringify(initial));
    assert.equal(initial.name, lang === "zh" ? "派派协作" : "PaiCo");
    assert.equal(initial.menu[0], initial.name);
    await verifyLogin(page, lang, initial.dark, "electron-system");
    // Test both colors and window sizes in this process, without changing the
    // user's OS theme. The first check above used the real system preference.
    for (const [dark, size] of [[true, initial.size], [false, initial.minimum]]) {
      await electron.evaluate(({ BrowserWindow, nativeTheme }, { dark, size }) => {
        nativeTheme.themeSource = dark ? "dark" : "light";
        BrowserWindow.getAllWindows()[0].setSize(...size);
      }, { dark, size });
      await page.evaluate(() => localStorage.removeItem("skiff.language"));
      await page.reload();
      await page.locator(".login-screen").waitFor();
      await verifyLogin(page, lang, dark, `electron-${dark ? "dark" : "light"}`);
    }

    // The same bundled login page in a real Chrome process, with explicit
    // simulated system locales and schemes plus compact and wide viewports.
    browser = await chromium.launch({ channel: "chrome", headless: true });
    for (const [locale, lang, dark, viewport] of [
      ["zh-CN", "zh", true, { width: 1440, height: 900 }],
      ["en-US", "en", false, { width: 780, height: 560 }],
    ]) {
      const context = await browser.newContext({ locale, colorScheme: dark ? "dark" : "light", viewport });
      // Skip the silent SSO probe so this Chrome check stays on the bundled
      // login page; never navigate to the live gateway or send real credentials.
      await context.addInitScript(() => sessionStorage.setItem("skiff.auth.sso-attempt", String(Date.now())));
      const relayOrigin = new URL(page.url()).origin;
      await context.route("**/*", route => new URL(route.request().url()).origin === relayOrigin ? route.continue() : route.abort());
      const chrome = await context.newPage();
      await chrome.goto(page.url());
      await verifyLogin(chrome, lang, dark, `chrome-${dark ? "dark" : "light"}`);
      await context.close();
    }
    // Exercise the actual signed bundle with a process-local English locale;
    // do not change macOS global preferences. Helpers must still launch when
    // the main bundle displays its localized name instead of its executable.
    await browser.close();
    browser = undefined;
    await electron.close();
    electron = undefined;
    electron = await _electron.launch({
      executablePath: resolve(__dirname, "../../../apps/desktop/dist-app/派派协作.app/Contents/MacOS/Skiff"),
      args:["--user-data-dir=" + profile, "-AppleLanguages", "(en-US)", "--lang=en-US"], timeout:30000,
    });
    await assertDesktopUserData(electron, profile);
    const englishPage = await electron.firstWindow();
    await englishPage.locator(".login-screen").waitFor();
    const english = await electron.evaluate(({app,Menu,BrowserWindow,nativeTheme})=>({
      name:app.getName(), title:BrowserWindow.getAllWindows()[0].getTitle(), dark:nativeTheme.shouldUseDarkColors,
      menu:Menu.getApplicationMenu().items[0].label,
      appMenu:Menu.getApplicationMenu().items[0].submenu.items.map(item=>item.label),
    }));
    assert.equal(english.name, "PaiCo");
    assert.equal(english.title, "PaiCo");
    assert.equal(english.menu, "PaiCo");
    for (const text of ["About PaiCo","Hide PaiCo","Quit PaiCo"]) assert.ok(english.appMenu.includes(text), JSON.stringify(english));
    await verifyLogin(englishPage, "en", english.dark, "electron-en-native");
    console.log(JSON.stringify({ initial, english, screenshots, result: "PASS: signed Electron and real Chrome login; bilingual native startup, system defaults, language menu, no server settings, overlay bounds" }));
  } finally {
    if (browser) await browser.close();
    if (electron) await electron.close();
    cleanup();
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
