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
        viewport: { width: 320, height: 640 }, colorScheme: theme,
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
          const themes = await dialog.locator(".theme-options button").evaluateAll(nodes =>
            nodes.map(el=>({ value:el.value, selected:el.getAttribute("aria-pressed")==="true" })));
          assert.deepEqual(themes.map(item=>item.value), ["system","light","dark"]);
          assert.equal(themes.filter(item=>item.selected).length,1);
          assert.equal(await page.locator("dialog[open]").count(),1);
          assert.ok(await dialog.evaluate(node=>[node, ...node.querySelectorAll(".modal-body,.display-options")].every(el=>el.scrollWidth<=el.clientWidth+1)));
          await page.evaluate(() => document.fonts.ready);
          await page.screenshot({ path: join(out, `${key}-${name}.png`), animations: "disabled" });
          results.push({ key, name, themes });
        };
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.locator(".mobile-nav button:last-child").click();
        const appearance = page.locator('.profile-page [data-detail="appearance"]');
        await appearance.scrollIntoViewIfNeeded();
        await page.evaluate(() => document.fonts.ready);
        const layout = await appearance.evaluate(row => {
          const title = row.querySelector("strong");
          const summary = row.querySelector(".profile-summary");
          const label = title.getBoundingClientRect(), box = summary.getBoundingClientRect();
          const fits = [row,title,summary].every(el => el.scrollWidth <= el.clientWidth+1 && el.scrollHeight <= el.clientHeight+1);
          return {fits, text:summary.innerText, stacked:box.top >= label.bottom && Math.abs(box.left-label.left) < 1,
            single:box.height > 0 && box.height <= parseFloat(getComputedStyle(summary).lineHeight)+1};
        });
        assert.ok(layout.fits && layout.single && (lang !== "en" || layout.stacked), JSON.stringify(layout));
        const current = theme==="light" ? t("浅色","Light") : t("深色","Dark");
        assert.equal(layout.text, current + t(" · 标准"," · Standard"));
        await page.screenshot({path:join(out,key+"-320.png"),animations:"disabled"});
        await appearance.click();
        await settings.locator(".appearance-page").waitFor();
        await page.keyboard.press("Escape");
        await settings.waitFor({state:"hidden"});
        await page.setViewportSize({width:1200,height:840});
        await page.reload();
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await page.keyboard.press("Control+,");
        await settings.waitFor();
        assert.doesNotMatch(await settings.innerText(), /应用图标|App Icon/i);
        assert.equal(await settings.locator(".message-sample").count(),0);
        await settings.locator('[data-detail="language"]').click();
        const query = settings.getByRole("searchbox");
        const choices = settings.locator(".language-page button");
        assert.deepEqual(await choices.allTextContents(),[t("跟随系统","System"),"简体中文","English"]);
        await query.fill("no-match");
        await settings.getByRole("status").waitFor();
        await query.fill("En");
        assert.deepEqual(await choices.allTextContents(),["English"]);
        await query.fill("中文");
        assert.deepEqual(await choices.allTextContents(),["简体中文"]);
        await query.clear();
        await choices.nth(lang==="zh"?2:1).click();
        await page.waitForFunction(lang=>localStorage.getItem("skiff.language")===lang,lang==="zh"?"en":"zh");
        assert.equal(await settings.locator(".language-page [aria-pressed=true]").count(),1);
        await choices.first().click();
        await page.waitForFunction(()=>localStorage.getItem("skiff.language")==="system");
        assert.equal(await choices.first().getAttribute("aria-pressed"),"true");
        await page.screenshot({ path: join(out, key+"-language.png"), animations: "disabled" });
        await page.keyboard.press("Escape");
        await settings.locator('[data-detail="appearance"]').waitFor();
        assert.equal(await page.evaluate(()=>document.activeElement.dataset.detail),"language");
        await page.screenshot({ path: join(out, key+"-home.png"), animations: "disabled" });
        await settings.getByRole("button",{name:t("外观与字号","Appearance and text size")}).click();
        const selectTheme = value => settings.locator(`.theme-options [value="${value}"]`).click();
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
        await selectTheme(opposite);
        assert.equal(await appTheme(), opposite);
        await assertFavicon();
        await selectTheme(theme);
        await page.mouse.move(0, 0);
        await shot("settings", settings);
        await page.setViewportSize({ width: 390, height: 844 });
        await selectTheme("system");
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
