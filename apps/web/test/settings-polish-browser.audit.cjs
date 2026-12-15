// VITE_MODE=preview npm run build && npm run preview -- --port 49391
// NODE_PATH=<playwright node_modules> node test/settings-polish-browser.audit.cjs
// Real Chrome, local preview fixtures, and isolated browser contexts only.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-settings-polish-web";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49391/";
const executablePath = process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
mkdirSync(out, { recursive: true });

async function run() {
  const browser = await chromium.launch({ executablePath, headless: true });
  const results = [];
  try {
    for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) {
      const t = (zh, en) => lang === "zh" ? zh : en;
      const key = `${theme}-${lang}`;
      const context = await browser.newContext({
        viewport: { width: 1200, height: 840 }, colorScheme: theme,
        locale: lang === "zh" ? "zh-CN" : "en-US", reducedMotion: "reduce",
      });
      try {
        await context.addInitScript(({ theme, lang }) => {
          localStorage.setItem("skiff.theme", theme);
          localStorage.setItem("skiff.language", lang);
        }, { theme, lang });
        const page = await context.newPage();
        page.setDefaultTimeout(7000);
        const errors = [];
        page.on("pageerror", error => errors.push(error.message));
        const nav = name => page.locator(".rail").getByRole("button", { name, exact: true }).click();
        const settings = page.locator(".settings-dialog");
        const modal = page.locator("dialog.modal[open]").last();
        const shot = async (name, dialog) => {
          const box = await dialog.boundingBox(), viewport = page.viewportSize();
          assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= viewport.width + 1 && box.y + box.height <= viewport.height + 1);
          const selects = await dialog.locator("select:visible").evaluateAll(elements => elements.map(el => {
            const css = getComputedStyle(el);
            return { text: el.selectedOptions[0]?.text, appearance: css.appearance, paddingRight: css.paddingRight,
              compactSession: Boolean(el.closest(".compact-chat-heading") && el.matches(".session-select")),
              image: css.backgroundImage, position: css.backgroundPosition, size: css.backgroundSize,
              repeat: css.backgroundRepeat, overflow: css.textOverflow };
          }));
          assert.ok(selects.length > 0, name);
          for (const select of selects) {
            assert.equal(select.appearance, "none");
            // The compact mobile session selector is intentionally positioned on
            // the second line of the heading, unlike standard settings selects.
            assert.equal(select.paddingRight, select.compactSession ? "18px" : "32px");
            assert.equal(select.position, select.compactSession ? "calc(100% - 4px) calc(100% - 7px)" : "calc(100% - 11px) 50%");
            assert.equal(select.size, "12px 12px");
            assert.equal(select.repeat, "no-repeat");
            assert.equal(select.overflow, "ellipsis");
            assert.ok(select.image.includes(theme === "light" ? "%235e6470" : "%238a8f98"), select.image);
          }
          await page.evaluate(() => document.fonts.ready);
          await page.screenshot({ path: join(out, `${key}-${name}.png`), animations: "disabled" });
          results.push({ key, name, selects });
        };
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.keyboard.press("Control+,");
        await settings.waitFor();
        assert.doesNotMatch(await settings.innerText(), /应用图标|App Icon/i);
        const themeSelect = settings.getByLabel(t("主题", "Theme"), { exact: true });
        const logo = page.locator(".rail-brand img");
        const favicon = page.locator('link[rel="icon"][data-app-favicon]');
        const assertFavicon = async () => {
          assert.ok((await favicon.getAttribute("href")).endsWith(`/icon-${theme}.svg`));
          assert.equal(await page.locator('link[rel="icon"]').count(), 1);
          assert.ok((await page.locator('link[rel="apple-touch-icon"]:not([media])').getAttribute("href")).endsWith("/apple-touch-icon.png"));
        };
        assert.ok((await logo.getAttribute("src")).endsWith(`/icon-${theme}.svg`));
        await assertFavicon();
        const opposite = theme === "light" ? "dark" : "light";
        await themeSelect.selectOption(opposite);
        assert.ok((await logo.getAttribute("src")).endsWith(`/icon-${opposite}.svg`));
        await assertFavicon();
        await themeSelect.selectOption(theme);
        await page.mouse.move(0, 0);
        await shot("settings", settings);
        await page.setViewportSize({ width: 390, height: 844 });
        await themeSelect.selectOption("system");
        await assertFavicon();
        await shot("settings-narrow-system", settings);
        await themeSelect.selectOption(theme);
        await page.keyboard.press("Escape");
        await shot("chat-session-select-narrow", page.locator(".topbar").filter({ has: page.locator("select.session-select") }));
        await page.setViewportSize({ width: 1200, height: 840 });

        await nav(t("设备", "Devices"));
        await page.locator(".device-node-card").filter({ hasText: t("研发 Mac", "Dev Mac") }).click();
        await page.locator(".agent-compact-row").first().locator(".agent-more").click();
        await page.locator(".agent-menu").getByRole("button", { name: t("模型设置", "Model") }).click();
        await modal.getByLabel(t("模型", "Model"), { exact: true }).selectOption("codex/standard");
        await shot("node-model", modal);
        await page.keyboard.press("Escape");

        await nav(t("对话", "Chats"));
        await page.locator(".sidebar-pai-main").filter({ hasText: t("开发派派","Dev Pai") }).click();
        if (!await page.locator(".bot-panel:visible").count())
          await page.getByRole("button", { name: t("展开派派详情", "Expand Pai Details") }).click();
        await page.locator(".bot-panel").getByRole("button", { name: t("信息", "Info"), exact: true }).click();
        await page.locator(".bot-panel").getByRole("button", { name: t("添加连接器", "Add connector") }).click();
        await page.getByRole("menuitem",{name:t("自定义 Webhook","Custom Webhook")}).click();
        await modal.getByLabel(t("权限", "Permission")).selectOption("auto_dispatch");
        assert.equal(await modal.locator("option[value=auto_dispatch]").textContent(), t("标为待处理","Flag for review"));
        await shot("member-webhook", modal);
        assert.deepEqual(errors, [], key);
      } finally {
        await context.close();
      }
    }
    writeFileSync(join(out, "metrics.json"), JSON.stringify({ browser: browser.version(), results }, null, 2));
    console.log(`PASS: Chrome ${browser.version()}, ${results.length} targeted screenshots → ${out}`);
  } finally {
    await browser.close();
  }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
