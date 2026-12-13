// Run against VITE_MODE=preview (dev server) with Playwright on NODE_PATH.
// Electron needs apps/desktop built. Each launch uses isolated local storage.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../desktop/test/auth-session-harness.cjs");

const origin = process.env.SKIFF_QA_URL || "http://127.0.0.1:39762/";
const archive = process.env.SKIFF_QA_DIR || "/tmp/skiff-project-active-tasks-stage2-evidence";
const target = ".bot-workspace[data-session-id=session-project-release]";
const worker = ".project-task-card[data-worker-id=worker-web]";

async function seed(page, lang, theme, mode) {
  await page.evaluate(async ({ lang, theme, mode }) => {
    const { previewProjectTasks } = await import("/src/api/seed.ts");
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.preview.v2", JSON.stringify(previewProjectTasks(lang, mode)));
  }, { lang, theme, mode });
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"), theme);
}

async function projects(page, lang) {
  await page.getByRole("navigation").getByRole("button", {
    name: lang === "zh" ? "项目" : "Projects", exact: true,
  }).click();
  await page.locator(".projects-grid").waitFor();
}

async function frame(locator) {
  const bounds = await locator.boundingBox();
  assert.ok(bounds, "Visible bounds for " + locator);
  return { ...bounds, right: bounds.x + bounds.width, bottom: bounds.y + bounds.height };
}

async function inside(page, locator) {
  const rect = await frame(locator);
  const viewport = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
  assert.ok(rect.x >= -1 && rect.right <= viewport.width + 1 &&
    rect.y >= -1 && rect.bottom <= viewport.height + 1, JSON.stringify({ rect, viewport }));
  return rect;
}

async function checkPills(page, count) {
  const pills = page.locator(".activity-bookmarks > button");
  const composer = await frame(page.locator(".composer"));
  assert.equal(await pills.count(), count);
  const bounds = [];
  for (const pill of await pills.all()) {
    bounds.push(await inside(page, pill));
    const style = await pill.evaluate(el => {
      const s = getComputedStyle(el);
      return { radius: parseFloat(s.borderBottomLeftRadius), edge: parseFloat(s.borderBottomWidth), shadow: s.boxShadow };
    });
    assert.ok(style.radius >= bounds.at(-1).height / 2, "Rounded lower corners");
    assert.ok(style.edge >= 1 && style.shadow === "none", "Flat status button with a thin border");
  }
  const first = bounds[0], last = bounds.at(-1);
  assert.ok(Math.abs((first.x + last.right) - (composer.x + composer.right)) <= 3, "Pills centered over the composer");
  assert.ok(composer.y - first.bottom >= 6 && composer.y - first.bottom <= 12, "Clearance above composer");
  if (count === 2) {
    assert.ok(last.x - first.right >= 4 && Math.abs(first.y - last.y) <= 1, "Pills sit side by side");
  }
}

async function checkPopup(page, trigger, selector, capture) {
  const button = page.locator(trigger);
  await button.click();
  const popup = page.locator(selector);
  await popup.waitFor();
  assert.equal(await button.getAttribute("aria-expanded"), "true");
  const rect = await inside(page, popup);
  const anchor = await frame(button);
  assert.ok(rect.bottom <= anchor.y + 1 && rect.right > anchor.x && rect.x < anchor.right, "Popup anchored above the pill");
  assert.ok(await popup.getByRole("button").count() > 0);
  await capture();
  await page.keyboard.press("Escape");
  await popup.waitFor({ state: "detached" });
}

async function flow(page, platform, lang, theme, width) {
  const errors = [];
  const record = error => errors.push(error.message);
  page.on("pageerror", record);
  const dir = join(archive, platform, [theme, lang, width].join("-"));
  mkdirSync(dir, { recursive: true });
  async function capture(name) {
    await page.evaluate(() => document.fonts.ready);
    await page.mouse.move(0, 0);
    await page.screenshot({ path: join(dir, name + ".png"), animations: "disabled" });
  }
  try {
    await seed(page, lang, theme, "dual");
    await projects(page, lang);
    const grid = page.locator(".projects-grid");
    const card = grid.locator(".project-card").filter({ has: page.locator(worker) });
    const subset = await card.locator(".project-task-card").count();
    assert.equal(subset, 2);
    const emptyProject = grid.locator(".project-card").filter({ hasText: "PaiCo Server" });
    assert.equal(await emptyProject.locator(".project-active-tasks").count(), 0);
    // The desktop grid aligns card bottoms within a row. Single-column cards fit their content.
    const emptyHeight = (await frame(emptyProject)).height;
    const activeHeight = (await frame(card)).height;
    if (width < 768) assert.ok(emptyHeight < activeHeight);
    else assert.equal(emptyHeight, activeHeight);
    const cardBox = await frame(card);
    for (const task of await card.locator(".project-task-card").all()) {
      const box = await frame(task);
      assert.ok(box.x >= cardBox.x + 8 && box.right <= cardBox.right - 8,
        "Each task fits inside its project with inset space on both sides");
    }
    await inside(page, card.locator(worker));
    await capture("project-list");
    await card.locator(".project-card-open").click();
    const drawer = page.locator(".project-drawer");
    await drawer.waitFor();
    const detailCount = await drawer.locator(".project-task-card").count();
    assert.ok(detailCount > subset, "Details include tasks omitted from the list");
    assert.equal(await drawer.locator(".project-task-card[data-status=queued]").evaluate(el => el.tagName), "DIV");
    await inside(page, drawer.locator(worker));
    await capture("project-detail");
    await drawer.locator(worker).click();
    await page.locator(target).waitFor();
    const collaboration = page.locator('[data-message-id="release-collaboration"]');
    const forward = page.locator('[data-message-id="release-forward"]');
    for (const message of [collaboration, forward]) {
      assert.equal(await message.getAttribute("data-message-status"), "queued");
      assert.ok((await message.locator(".message-source").innerText()).trim().length > 0);
    }
    assert.equal(await collaboration.getByRole("button").count(), 0);
    assert.equal(await collaboration.locator(".message-source").innerText(), lang === "zh" ? "来自 项目经理" : "From Project lead");
    assert.equal(await forward.locator(".message-source").innerText(), lang === "zh" ? "来自飞书" : "From Feishu");
    assert.equal(await forward.getByRole("button", { name: lang === "zh" ? "立即发送" : "Send now", exact: true }).count(), 1);
    assert.equal(await forward.getByRole("button", { name: lang === "zh" ? "取消" : "Cancel", exact: true }).count(), 1);
    await forward.scrollIntoViewIfNeeded();
    await inside(page, collaboration.locator(".message-source"));
    await inside(page, forward.locator(".message-source"));
    await checkPills(page, 2);
    await capture("conversation-dual");
    await checkPopup(page, ".attention-bookmark", ".attention-popover", () => capture("needs-you"));
    await checkPopup(page, ".running-bookmark", ".running-sessions-popover", () => capture("running"));
    await seed(page, lang, theme, "single");
    await projects(page, lang);
    await grid.locator(worker).click();
    await page.locator(target).waitFor();
    await checkPills(page, 1);
    await capture("conversation-single");
    const running = page.locator(".running-bookmark");
    const pillColors = () => running.evaluate(el => {
      const style = getComputedStyle(el);
      return [style.backgroundColor, style.borderBottomColor, style.color];
    });
    const unfocused = await pillColors();
    await page.locator(".composer textarea").focus();
    assert.deepEqual(await pillColors(), unfocused, "Composer focus preserves the independent pill colors");
    await checkPills(page, 1);
    await forward.getByRole("button", { name: lang === "zh" ? "取消" : "Cancel", exact: true }).click();
    await forward.waitFor({ state: "detached" });
    assert.equal(await collaboration.getAttribute("data-message-status"), "queued");
    assert.deepEqual(errors, []);
    console.log(platform, theme, lang, width, "PASS");
  } finally {
    page.off("pageerror", record);
  }
}

async function chromeMatrix() {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    headless: true,
  });
  try {
    for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) for (const width of [1440, 390]) {
      const context = await browser.newContext({ viewport: { width, height: width === 390 ? 844 : 900 },
        locale: lang === "zh" ? "zh-CN" : "en-US", colorScheme: theme, reducedMotion: "reduce" });
      try {
        const page = await context.newPage();
        await page.goto(origin);
        await page.locator("[data-auth-state=signed-in]").waitFor();
        await flow(page, "web", lang, theme, width);
      } finally { await context.close(); }
    }
  } finally { await browser.close(); }
}

async function electronMatrix() {
  const electronPath = require("../../desktop/node_modules/electron");
  for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) {
    const profile = resolveDesktopTestUserData();
    let app;
    try {
      app = await _electron.launch({
        executablePath: electronPath,
        args: [resolve(__dirname, "../../desktop"), "--user-data-dir=" + profile.userData],
        env: { ...process.env, SKIFF_WEB_URL: origin, SKIFF_GATEWAY_URL: origin,
          SKIFF_RUNNER_BINARY: join(profile.userData, "no-runner") },
      });
      await assertDesktopUserData(app, profile.userData);
      const page = await app.firstWindow();
      await page.emulateMedia({ reducedMotion: "reduce", colorScheme: theme });
      await page.locator("[data-auth-state=signed-in]").waitFor();
      assert.equal(await page.evaluate(() => window.skiffDesktop.isDesktop), true);
      for (const width of [1280, 800]) {
        await app.evaluate(({ BrowserWindow }, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 800), width);
        await page.waitForFunction(w => innerWidth === w, width);
        await flow(page, "electron", lang, theme, width);
      }
    } finally { await app?.close(); profile.cleanup(); }
  }
}

(async () => {
  const surface = process.env.SKIFF_QA_SURFACE;
  if (surface !== "electron") await chromeMatrix();
  if (surface !== "chrome") await electronMatrix();
})().catch(error => { console.error(error); process.exitCode = 1; });
