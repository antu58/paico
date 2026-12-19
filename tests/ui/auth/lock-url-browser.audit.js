// Playwright CLI run-code file; run against a remote-mode production preview
// at http://127.0.0.1:52237/skiff/ using the installed Chrome channel.
// Settings use a synthetic signed-in workspace and Electron bridge, never
// real credentials or an actual mailbox.
module.exports = async (page) => {
  const url = "http://127.0.0.1:52237/skiff/";
  const out = process.env.SKIFF_QA_DIR;
  const browser = page.context().browser();
  const assertion = (value, message) => { if (!value) throw Error(message); };
  const forbidden = /服务器接入|服务器与代理|服务器地址|代理模式|Server connection|Server & proxy|Server address|Proxy mode/;
  const results = [];
  async function screenshot(tab, file) {
    assertion(await tab.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "horizontal overflow");
    await tab.screenshot({ path: out + "/" + file + ".png" });
  }
  async function checkBounds(locator, tab) {
    const b = await locator.boundingBox(), { width, height } = tab.viewportSize();
    assertion(b && b.x >= -1 && b.y >= -1 && b.x + b.width <= width + 1 && b.y + b.height <= height + 1, "floating surface clipped");
  }
  async function mockWorkspace(context) {
    await context.route("**/api/**", route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/api/me") return route.fulfill({json: {subject: "fixture", user_id: "fixture"}});
      if (path === "/api/v1/workspace") return route.fulfill({json: {bots: [], projects: [], groups: [], skills: [], nodes: [], items: [], workers: [], connectors: [], sessions: []}});
      return route.fulfill({json: []});
    });
    await context.route("**/notifications/stream", route => route.fulfill({contentType: "text/event-stream", body: "event: ready\ndata: {}\n\n"}));
  }
  for (const colorScheme of ["light", "dark"]) for (const locale of ["zh-CN", "en-US"]) for (const viewport of [{width: 1440, height: 900}, {width: 390, height: 844}]) {
    const zh = locale === "zh-CN", suffix = colorScheme + "-" + locale + "-" + viewport.width;
    const context = await browser.newContext({ colorScheme, locale, viewport, serviceWorkers: "block" });
    const tab = await context.newPage();
    try {
      await tab.goto(url);
      await tab.locator(".login-card").waitFor();
      const header = tab.locator(".login-controls");
      const language = zh ? "语言" : "Language";
      const lbtn = header.getByRole("button", { name: language, exact: true });
      assertion(await header.getByRole("button").count() === 1, "login has extra header buttons");
      assertion(!forbidden.test(await tab.locator("body").innerText()), "login exposes configuration");
      assertion(await tab.evaluate(() => document.documentElement.dataset.theme) === "system", "theme not system");
      assertion(await tab.evaluate(() => document.documentElement.lang) === (zh ? "zh-CN" : "en"), "default language not system");
      assertion(await tab.evaluate(() => getComputedStyle(document.documentElement).colorScheme) === colorScheme, "wrong resolved color scheme");
      assertion(await lbtn.isVisible(), "language trigger missing");
      await screenshot(tab, "login-" + suffix);
      await lbtn.click();
      const menu = header.locator(".login-language-menu");
      await checkBounds(menu, tab);
      assertion(await menu.getByRole("button").count() === 3, "missing language choice");
      assertion(await menu.getByRole("button", {name: zh ? "跟随系统" : "System"}).getAttribute("aria-pressed") === "true", "default not system");
      await screenshot(tab, "language-menu-" + suffix);
      await menu.getByRole("button", {name: zh ? "English" : "简体中文"}).click();
      await tab.reload();
      await header.getByRole("button", {name: zh ? "Language" : "语言", exact: true}).click();
      await menu.getByRole("button", {name: zh ? "System" : "跟随系统"}).click();
      await lbtn.waitFor();
      assertion(await tab.evaluate(() => localStorage.getItem("skiff.language")) === "system", "system preference not retained");
      await lbtn.click();
      await tab.keyboard.press("Escape");
      assertion(await menu.count() === 0, "escape did not close menu");
      results.push("PASS login " + suffix);
    } finally { await context.close(); }
    const signedIn = await browser.newContext({ colorScheme, locale, viewport, serviceWorkers: "block" });
    const settings = await signedIn.newPage();
    try {
      const gateway = new URL(globalThis.process?.env?.SKIFF_GATEWAY_URL || "https://paico.example.com").origin;
      await signedIn.addInitScript(gateway => {
        window.skiffDesktop = {
          isDesktop: true, hostname: "Fixture desktop",
          serverSettings: async () => ({baseUrl: gateway, clientId: "skiff-client", proxyMode: "system", proxyUrl: ""}),
          authSession: async () => ({token: "fixture", email: "fixture@example.test", name: "Fixture", expiresAt: Date.now() + 3600000, gateway, clientId: "skiff-client"}),
          onAuthSession: () => () => {},
          runnerStatus: async () => ({running: false, configured: false}),
          powerSettings: async () => ({preventSleep: false}),
          setPreventSleep: async value => ({preventSleep: value}),
          onPowerSettingsChanged: () => () => {},
          receiveDir: async () => "/Users/fixture/Downloads",
          selectReceiveDir: async () => "/Users/fixture/Desktop",
          resetReceiveDir: async () => "/Users/fixture/Downloads",
        };
      }, gateway);
      await mockWorkspace(signedIn);
      await settings.goto(url);
      await settings.locator(".app-shell").waitFor();
      if (viewport.width < 768) await settings.locator(".mobile-nav").getByRole("button", {name: zh ? "我的" : "Me"}).click();
      else await settings.locator(".rail").getByRole("button", {name: "用户菜单"}).click();
      const account = settings.locator(".account-options");
      await account.waitFor();
      assertion(!forbidden.test(await account.innerText()), "signed-in settings expose configuration");
      assertion(await account.getByRole("button").count() === 3, "account menu is not compact");
      assertion(await account.getByRole("switch").count() === 0, "power control still in menu");
      await screenshot(settings, "account-" + suffix);
      await account.getByRole("button", {name: /^(设置|Settings)$/}).click();
      const folder = settings.locator(".settings-dialog");
      await checkBounds(folder, settings);
      await folder.getByRole("button", {name: zh ? "本机设备" : "Local Device"}).click();
      assertion(await folder.getByRole("switch").isVisible(), "prevent sleep missing");
      await folder.getByRole("button", {name: zh ? "更改目录" : "Change folder"}).click();
      assertion(await folder.locator(".transfer-path").innerText() === "/Users/fixture/Desktop", "receive directory change failed");
      await folder.getByRole("button", {name: zh ? "恢复默认" : "Reset to default"}).click();
      assertion(await folder.locator(".transfer-path").innerText() === "/Users/fixture/Downloads", "receive directory reset failed");
      await folder.getByRole("button", {name: zh ? "通用" : "General"}).click();
      const dialog = folder;
      await checkBounds(dialog, settings);
      const language = dialog.getByRole("combobox", {name:zh?"语言":"Language"});
      assertion(await language.inputValue() === "system", "account default language not system");
      assertion(!forbidden.test(await dialog.innerText()), "language dialog exposes configuration");
      await screenshot(settings, "account-language-" + suffix);
      await language.selectOption(zh?"en":"zh");
      assertion(await settings.evaluate(() => document.documentElement.lang) === (zh ? "en" : "zh-CN"), "account language switch failed");
      await dialog.getByRole("combobox", {name:zh?"Theme":"主题"}).selectOption("light");
      assertion(await settings.evaluate(() => document.documentElement.dataset.theme) === "light", "account theme switch failed");
      results.push("PASS signed-in shared Electron settings " + suffix);
    } finally { await signedIn.close(); }
    const pureWeb = await browser.newContext({ colorScheme, locale, viewport, serviceWorkers: "block" });
    try {
      await mockWorkspace(pureWeb);
      await pureWeb.addInitScript(() => {
        localStorage.setItem("skiff.auth.session", JSON.stringify({token: "fixture", email: "fixture@example.test", name: "Fixture", expiresAt: Date.now() + 3600000, gateway: location.origin, clientId: "skiff-client"}));
      });
      const tab = await pureWeb.newPage();
      await tab.goto(url);
      await tab.locator(".app-shell").waitFor();
      if (viewport.width < 768) await tab.locator(".mobile-nav").getByRole("button", {name: zh ? "我的" : "Me"}).click();
      else await tab.locator(".rail").getByRole("button", {name: "用户菜单"}).click();
      const account = tab.locator(".account-options");
      await account.waitFor();
      assertion(!forbidden.test(await account.innerText()), "pure Web signed-in settings expose configuration");
      await screenshot(tab, "web-account-" + suffix);
      results.push("PASS signed-in Web settings " + suffix);
    } finally { await pureWeb.close(); }
  }
  return results;
}
