// Run against a VITE_MODE=preview build with NODE_PATH resolving Playwright.
// Chrome contexts are isolated; the desktop bridge simulates the shared renderer.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-agent-more-qa";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4199/";
mkdirSync(out, { recursive: true });

const near = (a, b, message) => assert.ok(Math.abs(a - b) < 0.6, `${message}: ${a} vs ${b}`);
async function geometry(button, size) {
  await button.waitFor();
  const metrics = await button.evaluate(el => {
    const r = el.getBoundingClientRect(), icon = el.querySelector("svg").getBoundingClientRect();
    const css = getComputedStyle(el);
    const title = el.closest(".agent-card-header")?.querySelector(".agent-name-line")?.getBoundingClientRect();
    const percentages = [...(el.closest(".agent-compact-row")?.querySelectorAll(".quota-percent") || [])];
    return {
      width: r.width, height: r.height, right: r.right, bottom: r.bottom,
      dx: (icon.left + icon.right - r.left - r.right) / 2,
      dy: (icon.top + icon.bottom - r.top - r.bottom) / 2,
      titleCenter: title && (title.top + title.bottom - r.top - r.bottom) / 2,
      percentEdges: percentages.map(p => p.getBoundingClientRect().right),
      background: css.backgroundColor, radius: css.borderRadius, padding: css.padding,
      focusVisible: el.matches(":focus-visible"),
    };
  });
  near(metrics.width, size, "button width");
  near(metrics.height, size, "button height");
  near(metrics.dx, 0, "horizontal icon center");
  near(metrics.dy, 0, "vertical icon center");
  assert.equal(metrics.padding, "0px");
  assert.ok(parseFloat(metrics.radius) > 0);
  if (metrics.titleCenter !== undefined) near(metrics.titleCenter, 0, "title center");
  for (const edge of metrics.percentEdges) near(edge, metrics.right, "quota right edge");
  return metrics;
}

async function run() {
  const browser = await chromium.launch({
    ...(process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : { channel: "chrome" }),
    headless: true,
  });
  const results = [];
  try {
    for (const desktop of [false, true]) for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) for (const width of (desktop ? [1440, 1024] : [1440, 1024, 390])) {
      const mobile = width < 768, height = mobile ? 844 : 1000;
      const t = (zh, en) => lang === "zh" ? zh : en;
      const context = await browser.newContext({
        viewport: { width, height }, deviceScaleFactor: 2, colorScheme: theme,
        locale: t("zh-CN", "en-US"), reducedMotion: "reduce",
      });
      try {
        await context.addInitScript(({ theme, lang, desktop }) => {
          localStorage.setItem("skiff.theme", theme);
          localStorage.setItem("skiff.language", lang);
          if (desktop) window.skiffDesktop = {
            isDesktop: true, hostname: "MacBook Pro", appVersion: "0.1.0",
            windowChrome: { platform: "darwin", immersive: true, titleBarHeight: 42, controlsSide: "left", insetLeft: 75, insetRight: 0 },
            runnerStatus: async () => ({ running: true, configured: true, node_id: "node-mac", os_version: "macOS 15.4" }),
            serverSettings: async () => ({ baseUrl: "http://127.0.0.1:4199", clientId: "fixture", proxyMode: "system", proxyUrl: "" }),
            readAvatarCache: async () => null, writeAvatarCache: async () => true, setTitleBarTheme: async () => {},
          };
        }, { theme, lang, desktop });
        const page = await context.newPage();
        page.setDefaultTimeout(8000);
        const name = `${desktop ? "desktop-renderer" : "web"}-${theme}-${lang}-${width}`;
        const screenshot = suffix => page.screenshot({ path: join(out, `${name}-${suffix}.png`), animations: "disabled" });
        const nav = label => page.locator(mobile ? ".mobile-nav" : ".rail").getByRole("button", { name: label, exact: true }).click();
        await page.goto(url);
        await page.locator('[data-auth-state="signed-in"]').waitFor();
        await nav(t("设备", "Devices"));
        await page.locator(".device-node-card").filter({ hasText: /Mac/ }).click();
        const buttons = page.locator(".agent-more");
        assert.ok(await buttons.count() >= 3);
        for (const button of await buttons.all()) await geometry(button, mobile ? 40 : 28);
        const topMore = page.getByRole("button", { name: t("设备更多操作", "More device actions") });
        const add = page.getByRole("button", { name: t("管理智能体", "Manage agents") });
        const topMetrics = await geometry(topMore, 28);
        if (await add.count()) near((await geometry(add, 24)).right, topMetrics.right, "add and title actions right edge");
        const button = page.getByRole("button", { name: t("Codex · 更多", "Codex · More") });
        const size = mobile ? 40 : 28;
        const idle = await geometry(button, size);
        await button.hover();
        const hover = await geometry(button, size);
        assert.notEqual(hover.background, idle.background);
        await screenshot("hover");
        const box = await button.boundingBox();
        // Device-resolution clip shows the rounded square, three dots and quota alignment.
        const x = Math.max(0, box.x - 88), y = Math.max(0, box.y - 14);
        await page.screenshot({
          path: join(out, `${name}-hover-closeup.png`), animations: "disabled",
          clip: { x, y, width: Math.min(width - x, box.width + 102), height: Math.min(height - y, box.height + 106) },
        });
        await page.mouse.move(2, 2);
        await page.keyboard.press("Tab");
        await button.focus();
        const focused = await geometry(button, size);
        assert.ok(focused.focusVisible);
        assert.equal(focused.background, hover.background);
        await button.click();
        const menu = page.locator(".agent-menu");
        await menu.getByRole("button", { name: t("模型设置", "Model"), exact: true }).waitFor();
        assert.equal(await button.getAttribute("aria-expanded"), "true");
        await page.mouse.move(2, 2);
        const opened = await geometry(button, size);
        assert.equal(opened.background, hover.background);
        const m = await menu.boundingBox();
        near(m.x + m.width, opened.right, "menu right edge");
        near(m.y, opened.bottom + 6, "menu gap");
        assert.ok(m.x >= 8 && m.y >= 8 && m.x + m.width <= width - 8 && m.y + m.height <= height - 8);
        await screenshot("menu");
        await page.keyboard.press("Escape");
        await menu.waitFor({ state: "hidden" });
        assert.equal(await button.getAttribute("aria-expanded"), "false");

        if (!mobile) {
          // The device and skill details share the corrected title-button rule.
          await topMore.hover();
          await geometry(topMore, 28);
          await nav(t("技能", "Skills"));
          await page.locator(".context-sidebar .list-row").first().click();
          const skillMore = page.getByRole("button", { name: t("技能更多操作", "More skill actions") });
          await skillMore.hover();
          await geometry(skillMore, 28);
          await nav(t("对话", "Chats"));
          const showPai = page.getByRole("button", { name: t("展开派派详情", "Expand Pai Details"), exact: true });
          if (await showPai.isVisible()) await showPai.click();
          await page.locator(".bot-panel").getByRole("button", { name: t("信息", "Info"), exact: true }).click();
          const paiMore = page.getByRole("button", { name: t("派派更多操作", "More Pai actions") });
          await paiMore.hover();
          await geometry(paiMore, 32);
        }
        results.push({ name, idle, hover, focused, opened, menu: m, topMetrics });
        console.log("PASS " + name);
      } finally {
        await context.close();
      }
    }
    writeFileSync(join(out, "agent-more-assertions.json"), JSON.stringify(results, null, 2));
  } finally {
    await browser.close();
  }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
