// Actual Electron renderer audit; use an isolated temporary user-data dir.
// Requires Playwright (e.g. NODE_PATH pointing to the Playwright CLI package).
// Start apps/web with VITE_MODE=preview npm run dev -- --port 4179 first.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { resolve, join } = require("node:path");
const { resolveDesktopTestUserData, assertDesktopUserData, detectDesktopAuthState } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const { _electron } = require("playwright");
const { getWindowChrome } = require("../../../apps/desktop/dist/window-chrome");
const executablePath = require("../../../apps/desktop/node_modules/electron");
const screenshots = process.env.SKIFF_QA_DIR;
(async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  let electron;
  try {
    electron = await _electron.launch({
      executablePath,
      args: [
        resolve(__dirname, "../../../apps/desktop"),
        "--user-data-dir=" + profile,
        "--headless",
        "--disable-gpu",
      ],
      env: {
        ...process.env,
        SKIFF_WEB_URL: process.env.SKIFF_AUDIT_URL || "http://127.0.0.1:4179",
        SKIFF_GATEWAY_URL: "http://127.0.0.1:28130",
        SKIFF_RUNNER_BINARY: join(profile, "no-runner-in-audit"),
      },
      timeout: 30000,
    });
    await assertDesktopUserData(electron, profile);
    const page = await electron.firstWindow();
    assert.equal(await detectDesktopAuthState(page), "signed-in", "window audit requires the signed-in preview; no real login is performed");
    const initial = await electron.evaluate(({ app, BrowserWindow }) => ({
      profile: app.getPath("userData"),
      size: BrowserWindow.getAllWindows()[0].getSize(),
      minimum: BrowserWindow.getAllWindows()[0].getMinimumSize(),
      version: process.versions.electron,
    }));
    const chrome = getWindowChrome(process.platform);
    assert.deepEqual(await page.evaluate(() => window.skiffDesktop.windowChrome), chrome);
    assert.equal(await page.evaluate(() => Object.isFrozen(window.skiffDesktop.windowChrome)), true);
    if (chrome.immersive) assert.equal(chrome.titleBarHeight, 44);
    if (process.platform === "darwin") {
      const position = await electron.evaluate(({ BrowserWindow }) =>
        BrowserWindow.getAllWindows()[0].getWindowButtonPosition());
      assert.deepEqual(position, { x: 20, y: 16 });
      assert.equal(position.y + 6, chrome.titleBarHeight / 2);
    }
    if (process.platform === "win32")
      assert.equal(await page.evaluate(() => navigator.windowControlsOverlay?.visible ?? false), false);

    const titlebar = page.locator(".workspace-titlebar");
    const titleButton = (name) => titlebar.getByRole("button", { name, exact: true });
    const navButton = (name) => page.locator(".rail").getByRole("button", { name, exact: true });
    const assertTitlebarAxis = async (label) => {
      const layout = await titlebar.evaluate((header) => {
        const { top, height } = header.getBoundingClientRect();
        const offAxis = [...header.querySelectorAll("button, .session-tab, .session-tab-title, .window-controls-divider")]
          .filter((element) => {
            const bounds = element.getBoundingClientRect();
            return bounds.height > 0 && bounds.top + bounds.height / 2 !== 22;
          })
          .map((element) => element.getAttribute("aria-label") || element.className);
        return { top, height, offAxis };
      });
      assert.deepEqual(layout, { top: 0, height: 44, offAxis: [] }, label);
    };

    const setViewport = async (width, height) => {
      await electron.evaluate(
        ({ BrowserWindow }, size) =>
          BrowserWindow.getAllWindows()[0].setSize(...size),
        [width, height],
      );
      await page.waitForTimeout(150);
    };
    // Use actual content coordinates, not the native outer window dimensions.
    // Native controls aren't drawn in a page screenshot, so check their
    // reserved rectangles against the renderer's visible interactive targets.
    const chromeFailures = [];
    if (screenshots) mkdirSync(screenshots, { recursive: true });
    for (const [name, size] of [["default", initial.size], ["minimum", initial.minimum], ["wide", [1380,845]]]) {
      await setViewport(...size);
      for (const theme of ["dark", "light"]) for (const lang of ["zh", "en"]) {
        await page.evaluate(({theme,lang}) => {
          localStorage.setItem("skiff.theme", theme);
          localStorage.setItem("skiff.language", lang);
          // Stored member names survive language changes. Seed this isolated case in its own language.
          localStorage.removeItem("skiff.preview.v2");
        }, {theme,lang});
        await page.reload();
        await page.locator(".app-shell").waitFor();
        await page.locator(`html[data-theme="${theme}"]`).waitFor();
        const nameText = lang === "zh" ? "派派协作" : "PaiCo";
        assert.equal(await page.title(), nameText);
        assert.equal(await page.locator(".workspace-brand").innerText(), "PaiCo");
        assert.equal(await page.locator(".workspace-brand").getAttribute("title"), nameText);
        if (chrome.immersive) {
          const zh = lang === "zh";
          await page.locator(".sidebar-pai-main").first().waitFor();
          await assertTitlebarAxis(`${name} ${theme} ${lang} expanded`);
          await titleButton(zh ? "收起左侧栏" : "Collapse sidebar").click();
          await assertTitlebarAxis(`${name} ${theme} ${lang} folded`);
          await titleButton(zh ? "展开左侧栏" : "Expand sidebar").click();
          const brand = await titlebar.locator(".workspace-brand").boundingBox();
          for (const route of zh ? ["任务", "定时任务", "技能", "MCP 服务", "设备"] : ["Tasks", "Schedules", "Skills", "MCP servers", "Devices"]) {
            if(route=== (zh?"定时任务":"Schedules")) await page.locator(".task-schedules").click();
            else await navButton(route).click();
            await page.locator(".content-shell").waitFor();
            await assertTitlebarAxis(`${name} ${theme} ${lang} ${route}`);
            assert.deepEqual(await titlebar.locator(".workspace-brand").boundingBox(), brand);
            assert.equal(await titlebar.locator(".workspace-page-header, h1, h2").count(), 0);
            const sidebar = ["技能", "设备", "Skills", "Devices","MCP 服务","MCP servers"].includes(route);
            const heading = page.locator((sidebar ? ".context-sidebar" : ".main-area") + " .workspace-page-title");
            assert.equal(await heading.innerText(), route);
            assert.ok((await heading.boundingBox()).y >= chrome.titleBarHeight);
            assert.equal(await titlebar.evaluate(el => getComputedStyle(el).webkitAppRegion), "drag");
            if (screenshots) await page.screenshot({path:join(screenshots, `electron-${name}-${theme}-${lang}-${route}.png`), animations:"disabled"});
          }
          await navButton(zh ? "对话" : "Chats").click();
        }
        if (name==="wide") {
          await page.locator(".sidebar-session-row").first().click();
          await page.locator(".bot-workspace > .bot-panel").waitFor();
          await page.locator(".account-button").hover();
          const options=page.locator(".account-options");
          await options.waitFor();
          if (screenshots) await page.screenshot({path:join(screenshots,`electron-menu-${theme}-${lang}.png`),animations:"disabled"});
          await options.locator("button").nth(1).click();
          await options.waitFor({state:"detached"});
          const dialog=page.locator("dialog.settings-dialog[open]");
          await dialog.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
          assert(await dialog.evaluate(el=>{
            const r=el.getBoundingClientRect();
            return r.width<innerWidth && r.height<innerHeight &&
              Math.abs(r.left+r.right-innerWidth)<2 && Math.abs(r.top+r.bottom-innerHeight)<2;
          }));
          if (screenshots) await page.screenshot({path:join(screenshots,`electron-settings-${theme}-${lang}.png`),animations:"disabled"});
          await page.keyboard.press("Escape");
          await dialog.waitFor({state:"detached"});
        }
        const overlaps = await page.evaluate(({ immersive, titleBarHeight, insetLeft, insetRight }) => {
          if (!immersive) return [];
          return [...document.querySelectorAll('body :is(button, a[href], input, select, textarea, [role="button"])')]
            .filter(element => {
              const r = element.getBoundingClientRect();
              return r.width > 0 && r.height > 0 && r.top < titleBarHeight && r.bottom > 0 &&
                getComputedStyle(element).visibility === "visible" &&
                (insetLeft > 0 && r.left < insetLeft && r.right > 0 ||
                 insetRight > 0 && r.right > innerWidth - insetRight && r.left < innerWidth);
            })
            .map(element => element.getAttribute("aria-label") || element.getAttribute("title") || element.textContent.trim() || element.className);
        }, chrome);
        if (overlaps.length) chromeFailures.push([name, theme, overlaps]);
        if (screenshots) await page.screenshot({ path: join(screenshots, `electron-window-${name}-${theme}-${lang}.png`) });
      }
    }
    if (chrome.immersive) {
      await electron.evaluate(({ BrowserWindow }) => {
        const window = BrowserWindow.getAllWindows()[0];
        window.setMinimumSize(700, 560);
        window.setContentSize(700, 600);
      });
      await page.waitForFunction(() => innerWidth === 700);
      await titlebar.getByRole("tablist").waitFor({ state: "detached" });
      await assertTitlebarAxis("compact desktop viewport");
      await electron.evaluate(({ BrowserWindow }, size) => BrowserWindow.getAllWindows()[0].setMinimumSize(...size), initial.minimum);
      await setViewport(...initial.minimum);
      await titlebar.locator(".anchor-left").waitFor();
    }
    console.log(JSON.stringify({ initial, chrome, chromeFailures }));
    assert.deepEqual(chromeFailures, [], "Native title-bar controls overlap renderer controls");
    // Check the current native titlebar + Pai details/confirmation directly.
    // The old aggregate overlay script is a separate, dev-server-only audit
    // and imports /src/api/seed.ts. Keep it opt-in for historical fixtures;
    // native window validation also works with immutable preview builds.
    if (await titlebar.locator('.anchor-left[aria-expanded="false"]').count()) await titlebar.locator(".anchor-left").click();
    const owner = page.locator(".sidebar-pai").filter({has: page.getByText("Dev Pai", {exact: true})});
    const member = owner.locator(".sidebar-pai-main");
    await member.click();
    await owner.locator(".session-row").first().click();
    const panel = page.locator(".bot-panel:visible");
    if (!(await panel.count())) await page.getByRole("button", {name:"Expand Pai Details",exact:true}).click();
    await panel.waitFor();
    assert.equal(await panel.getAttribute("aria-label"), "Pai Details");
    await panel.getByRole("button", {name:"Info",exact:true}).click();
    await panel.getByRole("button", {name:"More Pai actions",exact:true}).click();
    await page.locator(".agent-menu:visible").getByRole("button", {name:"Delete",exact:true}).click();
    const deletion = page.locator("dialog.member-delete-modal[open]");
    await deletion.waitFor();
    assert.equal(await deletion.locator("h2").innerText(), 'Delete Pai "Dev Pai"');
    assert.ok((await deletion.innerText()).includes("I confirm deleting Dev Pai"));
    assert.equal(await deletion.getByRole("button",{name:"Delete",exact:true}).isDisabled(), true);
    await deletion.getByLabel("Deletion confirmation phrase").fill("I confirm deleting Dev Pai");
    assert.equal(await deletion.getByRole("button",{name:"Delete",exact:true}).isEnabled(), true);
    const rect = await deletion.boundingBox();
    const viewport = await page.evaluate(() => ({width:innerWidth,height:innerHeight}));
    assert.ok(rect.x >= 0 && rect.y >= 0 && rect.x + rect.width <= viewport.width + 1 && rect.y + rect.height <= viewport.height + 1);
    if (screenshots) await page.screenshot({path:join(screenshots,"electron-pai-confirmation.png"),animations:"disabled"});
    await deletion.getByRole("button",{name:"Cancel",exact:true}).click();
    await deletion.waitFor({state:"detached"});

    let result = {failures:[],errors:[]};
    if (process.argv.includes("--legacy-overlay")) {
      const audit = require("./overlay-browser.audit.js");
      result = await audit(page, {realDesktop:true,widths:[initial.size,initial.minimum],themes:["dark","light"],setViewport});
    }
    // Tray hide/show preserves the single WebContents and its relay origin.
    const before = page.url();
    await electron.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()[0].close(),
    );
    assert.equal(
      await electron.evaluate(({ BrowserWindow }) =>
        BrowserWindow.getAllWindows()[0].isVisible(),
      ),
      false,
    );
    await electron.evaluate(({ app }) => app.emit("activate"));
    assert.equal(
      await electron.evaluate(({ BrowserWindow }) =>
        BrowserWindow.getAllWindows()[0].isVisible(),
      ),
      true,
    );
    assert.equal(page.url(), before);
    console.log(
      JSON.stringify({ initial, chrome, chromeFailures, ...result, windowLifecycle: "PASS" }),
    );
    assert.equal(result.failures.length, 0);
    assert.equal(result.errors.length, 0);
  } finally {
    if (electron) await electron.close();
    cleanup();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
