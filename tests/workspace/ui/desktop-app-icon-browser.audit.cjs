// Serve the Web preview on SKIFF_QA_URL. Build desktop only for SKIFF_QA_CASE=electron.
// Optional: serve a local remote-mode Web build at SKIFF_AUDIT_LOGIN_URL for the signed-out Chrome cases.
const assert = require("node:assert/strict");
const { mkdirSync, readFileSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { createHash } = require("node:crypto");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const full=process.env.SKIFF_QA_CASE==="all";
const cases=require("../../shared/browser.cjs").selectCases(["chrome-zh-1440","chrome-en-390","electron"],x=>x);
const url = process.env.SKIFF_QA_URL || process.env.SKIFF_AUDIT_URL;
if (process.env.SKIFF_AUDIT_URL) assert.equal(new URL(url).href, new URL(process.env.SKIFF_AUDIT_URL).href, "conflicting preview URLs");
assert(url,"SKIFF_QA_URL required");
const loginURL = process.env.SKIFF_AUDIT_LOGIN_URL;
for (const address of [url, loginURL].filter(Boolean)) assert.equal(new URL(address).hostname, "127.0.0.1");
const screenshots = process.env.SKIFF_QA_DIR;
const assets = resolve(__dirname, "../../../apps/desktop/assets");
const webAssets = resolve(__dirname, "../../../apps/web/public");
const oldKeys = { "skiff.appIconVariant.v2": "dark", "skiff.appIconVariant": "light" };
const errors = [];
const observe = page => {
  page.setDefaultTimeout(10000);
  page.on("pageerror", error => errors.push(error.message));
};

async function assertFavicon(page, system) {
  const name = `icon-${system}.svg`;
  const link = page.locator('link[rel="icon"][data-app-favicon]');
  await page.waitForFunction(name => document.querySelector("link[data-app-favicon]")?.href.endsWith("/" + name), name);
  assert.equal(await page.locator("link[data-system-dark-favicon]").count(), 0);
  assert.equal(await page.locator('link[rel="icon"]').count(), 1, "no light-only raster candidates can override the SVG");
  const touchIcon = page.locator('link[rel="apple-touch-icon"]:not([media])');
  assert.ok((await touchIcon.evaluate(el => el.href)).endsWith("/apple-touch-icon.png"));
  const bytes = await link.evaluate(async el => {
    const image = new Image();
    image.src = el.href;
    await image.decode();
    const response = await fetch(el.href);
    if (!response.ok) throw Error("Could not load favicon");
    const hash = await crypto.subtle.digest("SHA-256", await response.arrayBuffer());
    return Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
  });
  assert.equal(bytes, createHash("sha256").update(readFileSync(join(webAssets, name))).digest("hex"));
}
async function assertBrand(page, theme, selector) {
  if (!selector) {
    await page.locator(".search-rail-button").waitFor({state:"attached"});
    assert.equal(await page.locator(".rail-brand").count(), 0);
    await page.waitForFunction(theme => getComputedStyle(document.documentElement).colorScheme === theme, theme);
    return;
  }
  const image = page.locator(selector);
  await image.waitFor();
  await page.waitForFunction(({ selector, theme }) => document.querySelector(selector)?.src.endsWith(`/icon-${theme}.svg`), { selector, theme });
  await image.evaluate(el => el.decode());
}
async function openSettings(page, mobile = false) {
  await page.locator(mobile ? ".mobile-nav button:last-child" : ".account-button").click();
  if (!mobile) {
    await page.getByRole("button", { name: /^(设置|Settings)$/ }).click();
    const dialog = page.getByRole("dialog", { name: /^(设置|Settings)$/ });
    await dialog.waitFor();
    assert.doesNotMatch(await dialog.innerText(), /应用图标|App Icon/i);
    const box = await dialog.boundingBox();
    const { w, h } = await page.evaluate(() => ({ w: innerWidth, h: innerHeight }));
    assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= w + 1 && box.y + box.height <= h + 1);
  }
  await page.locator('[data-detail="appearance"]').click();
  const choices = page.locator(".theme-options");
  assert.equal(await choices.locator('[aria-pressed=true]').getAttribute("value"), "system");
  return value => choices.locator(`[value="${value}"]`).click();
}
async function screenshot(page, name) {
  if (!screenshots || !full && (name.includes("-brand-") || loginURL && name.startsWith("chrome-") && !name.includes("-login-"))) return;
  await page.evaluate(() => document.fonts.ready);
  await page.waitForFunction(() => {
    const dialog = document.querySelector(".settings-dialog[open]");
    return !dialog || getComputedStyle(dialog).opacity === "1";
  });
  await page.screenshot({ path: join(screenshots, `${name}.png`), animations: "disabled" });
}

async function auditChrome() {
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    console.log(`Chrome ${browser.version()}`);
    for (const { lang, width, height, initial } of [
      { lang: "zh", width: 1440, height: 900, initial: "light" },
      { lang: "en", width: 390, height: 844, initial: "dark" },
    ]) {
      if(!cases.includes("chrome-"+lang+"-"+width))continue;
      const mobile = width < 768;
      const context = await browser.newContext({ viewport: { width, height }, colorScheme: initial, serviceWorkers: "block", reducedMotion: "reduce" });
      try {
        await context.addInitScript(({ lang, oldKeys }) => {
          localStorage.setItem("skiff.language", lang);
          for (const [key, value] of Object.entries(oldKeys)) localStorage.setItem(key, value);
        }, { lang, oldKeys });
        await context.route("**/*", route => {
          const target = new URL(route.request().url());
          if (target.origin === new URL(url).origin) return route.continue();
          if (loginURL && target.origin === new URL(loginURL).origin) {
            if (target.pathname === "/oauth2/authorize") return route.fulfill({ status: 400, json: { error: "login_required" } });
            if (/^\/(api|identity-api|release|push|notifications)\//.test(target.pathname)) return route.fulfill({ status: 404 });
            return route.continue();
          }
          return route.abort();
        });
        const page = await context.newPage();
        observe(page);
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        if (!mobile) {
          await assertBrand(page, initial);
          await screenshot(page, `chrome-${lang}-brand-${initial}`);
        }
        const selectTheme = await openSettings(page, mobile);
        const opposite = initial === "light" ? "dark" : "light";
        await assertFavicon(page, initial);
        await screenshot(page, `chrome-${lang}-${width}-settings-${initial}`);
        await selectTheme(opposite);
        if (!mobile) await assertBrand(page, opposite);
        await assertFavicon(page, initial);
        await screenshot(page, `chrome-${lang}-${width}-settings-${opposite}`);
        await page.emulateMedia({ colorScheme: opposite });
        await assertFavicon(page, opposite);
        await selectTheme("system");
        if (!mobile) await assertBrand(page, opposite);
        await page.keyboard.press("Escape");
        if (!mobile) await screenshot(page, `chrome-${lang}-brand-${opposite}`);
        await page.emulateMedia({ colorScheme: initial });
        await assertFavicon(page, initial);
        if (!mobile) await assertBrand(page, initial);
        assert.deepEqual(await page.evaluate(keys => Object.fromEntries(keys.map(key => [key, localStorage.getItem(key)])), Object.keys(oldKeys)), oldKeys);
        console.log(`PASS Chrome settings and system favicon: ${lang} ${width}px`);

        if (loginURL) {
          await page.goto(loginURL);
          for (const system of [initial, opposite]) {
            await page.emulateMedia({ colorScheme: system });
            await assertBrand(page, system, ".login-brand .app-icon");
            await assertFavicon(page, system);
            await screenshot(page, `chrome-${lang}-${width}-login-${system}`);
          }
          console.log(`PASS Chrome sign-in branding: ${lang} ${width}px`);
        }
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
}

async function auditElectron() {
  const profile = resolveDesktopTestUserData();
  const entry = join(profile.userData, "entry.cjs");
  const settings = join(profile.userData, "desktop-settings.json");
  const legacy = JSON.stringify({ preventSleep: true, appIconVariant: "dark" });
  let electron;
  try {
    writeFileSync(settings, legacy);
    // Observe the original native API calls; the renderer still uses production IPC only.
    writeFileSync(entry, `
const { app, nativeImage, BrowserWindow, Tray } = require("electron");
const { createHash } = require("node:crypto");
const { join, basename } = require("node:path");
const assets = ${JSON.stringify(assets)};
const hash = image => createHash("sha256").update(image.toPNG()).digest("hex");
const file = theme => process.platform === "darwin" ? "icon-"+theme+".png" :
  process.platform === "win32" ? "icon-"+theme+".ico" : "icon-linux-"+theme+".png";
const create = nativeImage.createFromPath.bind(nativeImage);
globalThis.expected = Object.fromEntries(["light", "dark"].map(theme => {
  const image = create(join(assets, file(theme)));
  if (image.isEmpty()) throw Error("Missing runtime icon");
  const tray = process.platform === "linux" ? image.resize({width: 24}) : image;
  return [theme, { file: file(theme), icon: hash(image), tray: hash(tray) }];
}));
globalThis.nativeIcons = { icon: [], tray: [], about: [], template: [] };
nativeImage.createFromPath = path => {
  const image = create(path);
  if (path === join(assets, "trayTemplate.png")) nativeIcons.template.push(image);
  return image;
};
function record(object, method, target, convert = hash) {
  const original = object[method];
  object[method] = function(value) {
    const result = original.call(this, value);
    nativeIcons[target].push(convert(value));
    return result;
  };
}
record(app.dock ?? BrowserWindow.prototype, "setIcon", "icon");
record(Tray.prototype, "setImage", "tray");
record(app, "setAboutPanelOptions", "about", value => basename(value.iconPath));
require(${JSON.stringify(resolve(__dirname, "../../../apps/desktop/dist/main.js"))});
`);
    electron = await _electron.launch({
      executablePath: require("../../../apps/desktop/node_modules/electron"),
      args: [entry, "--user-data-dir=" + profile.userData, "--disable-gpu", "--use-mock-keychain"],
      env: { ...process.env, SKIFF_WEB_URL: url, SKIFF_GATEWAY_URL: "http://127.0.0.1:1", SKIFF_RUNNER_BINARY: join(profile.userData, "nonexistent-runner") },
      timeout: 30000,
    });
    await assertDesktopUserData(electron, profile.userData);
    const page = await electron.firstWindow();
    observe(page);
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    assert.deepEqual(await page.evaluate(() => [typeof window.skiffDesktop.appIconVariant, typeof window.skiffDesktop.setAppIconVariant]), ["undefined", "undefined"]);
    const readNative = () => electron.evaluate(() => ({
      platform: process.platform, expected: globalThis.expected,
      ...globalThis.nativeIcons, template: globalThis.nativeIcons.template.map(image => ({
        template: image.isTemplateImage(), size: image.getSize(), scales: image.getScaleFactors(),
      })),
    }));
    const initialSystem = await electron.evaluate(({ nativeTheme }) => {
      if (nativeTheme.themeSource !== "system") throw Error("Expected OS theme source");
      return nativeTheme.shouldUseDarkColors ? "dark" : "light";
    });
    const assertNative = async (theme, startup = false) => {
      let state;
      for (let i = 0; i < 60; i++) {
        state = await readNative();
        if (state.about.at(-1) === state.expected[theme].file) break;
        await new Promise(resolve => setTimeout(resolve, 50));
      }
      const expected = state.expected[theme];
      assert.equal(state.about.at(-1), expected.file);
      if (state.platform === "darwin") {
        assert.equal(state.icon.at(-1), expected.icon);
        assert.deepEqual(state.template, [{template: true, size: {width: 18, height: 18}, scales: [1, 2]}]);
        assert.deepEqual(state.tray, []);
      } else if (!startup) {
        assert.equal(state.icon.at(-1), expected.icon);
        assert.equal(state.tray.at(-1), expected.tray);
      }
      assert.equal(readFileSync(settings, "utf8"), legacy, "legacy setting must not be applied or rewritten");
    };
    await assertNative(initialSystem, true);
    await assertFavicon(page, initialSystem);
    const selectTheme = await openSettings(page);
    const before = await readNative();
    for (const theme of ["light", "dark"]) {
      await selectTheme(theme);
      await page.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
      await assertFavicon(page, initialSystem);
      await screenshot(page, `electron-settings-${theme}`);
    }
    assert.deepEqual(await readNative(), before, "changing the renderer theme cannot touch native icons");
    // Change the Electron system appearance while the app stays explicitly dark.
    const opposite = initialSystem === "light" ? "dark" : "light";
    for (const system of [opposite, initialSystem]) {
      await electron.evaluate(({ nativeTheme }, theme) => { nativeTheme.themeSource = theme; }, system);
      await assertNative(system);
      assert.equal(await page.locator("html").getAttribute("data-theme"), "dark");
    }
    await selectTheme("system");
    await electron.evaluate(({ nativeTheme }) => { nativeTheme.themeSource = "system"; });
    await assertNative(initialSystem);
    console.log(`PASS Electron ${before.platform}: system native icons ${initialSystem} → ${opposite} → ${initialSystem}; ignores legacy settings and app theme`);
  } finally {
    if (electron) await electron.close();
    profile.cleanup();
  }
}

(async () => {
  if (screenshots) mkdirSync(screenshots, { recursive: true });
  if(cases.some(x=>x.startsWith("chrome-")))await auditChrome();
  if(cases.includes("electron"))await auditElectron();
  assert.deepEqual(errors, []);
})().catch(error => { console.error(error); process.exitCode = 1; });
