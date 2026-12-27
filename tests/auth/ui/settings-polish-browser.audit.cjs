// Real Chrome, local preview fixtures, and isolated browser contexts only.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49391/";
const executablePath = process.env.CHROME_PATH;
mkdirSync(out, { recursive: true });

async function run() {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["light","dark"], ["zh","en"]);
  const browser = await chromium.launch({channel:"chrome", executablePath, headless: true });
  const results = [];
  try {
    for (const [theme,lang] of cases) {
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
        const settings = page.locator(".settings-dialog");
        const shot = async (name, dialog) => {
          const box = await dialog.boundingBox(), viewport = page.viewportSize();
          assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= viewport.width + 1 && box.y + box.height <= viewport.height + 1);
          const selects = await dialog.locator("select:visible").evaluateAll(elements => elements.map(el => {
            const css = getComputedStyle(el);
            return { text: el.selectedOptions[0]?.text, appearance: css.appearance, paddingRight: css.paddingRight,
              image: css.backgroundImage, position: css.backgroundPosition, size: css.backgroundSize,
              repeat: css.backgroundRepeat, overflow: css.textOverflow };
          }));
          assert.ok(selects.length > 0, name);
          for (const select of selects) {
            assert.equal(select.appearance, "none");
            assert.ok(parseFloat(select.paddingRight) >= 12, "text overlaps arrow");
            assert.equal(select.position, "100% 50%");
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
        const themeSelect = settings.getByLabel(t("外观", "Appearance"), { exact: true });
        const appTheme = () => page.evaluate(() => document.documentElement.dataset.theme);
        const favicon = page.locator('link[rel="icon"][data-app-favicon]');
        const assertFavicon = async () => {
          assert.ok((await favicon.getAttribute("href")).endsWith(`/icon-${theme}.svg`));
          assert.equal(await page.locator('link[rel="icon"]').count(), 1);
          assert.ok((await page.locator('link[rel="apple-touch-icon"]:not([media])').getAttribute("href")).endsWith("/apple-touch-icon.png"));
        };
        assert.equal(await appTheme(), theme);
        await assertFavicon();
        const opposite = theme === "light" ? "dark" : "light";
        await themeSelect.selectOption(opposite);
        assert.equal(await appTheme(), opposite);
        await assertFavicon();
        await themeSelect.selectOption(theme);
        await page.mouse.move(0, 0);
        await shot("settings", settings);
        await page.setViewportSize({ width: 390, height: 844 });
        await themeSelect.selectOption("system");
        await assertFavicon();
        await shot("settings-narrow-system", settings);
        assert.equal(await appTheme(), "system");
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
