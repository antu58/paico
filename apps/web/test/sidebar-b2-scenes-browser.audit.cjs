// Real Chrome, using a disposable context for each B2 scene.
// VITE_BASE_PATH=/skiff/ npm run build:preview && VITE_BASE_PATH=/skiff/ npm run preview -- --port 55393
// NODE_PATH=<playwright modules> SKIFF_QA_URL=http://127.0.0.1:55393/skiff/ node test/sidebar-b2-scenes-browser.audit.cjs
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:55393/skiff/";
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-sidebar-b2-web-qa";
assert.equal(new URL(url).hostname, "127.0.0.1");
mkdirSync(out, { recursive: true });
const evidence = [];

async function scene(page, theme, mobile, busy) {
  await page.goto(url);
  const sidebar = page.locator(".chat-sidebar:visible");
  const main = name => sidebar.locator(".sidebar-pai-main").filter({ has: page.locator("strong", { hasText: new RegExp("^" + name + "$") }) });
  const open = async () => {
    if (mobile && !await sidebar.count()) await page.locator(".mobile-list-button").click();
    await sidebar.waitFor();
  };
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await open();
  await sidebar.getByText("本地预览", { exact: true }).waitFor();
  // Persist the actual preview seed, never using a real account or browser profile.
  if (!await page.evaluate(() => localStorage.getItem("skiff.preview.v2"))) {
    const pen = sidebar.locator(".sidebar-compose").first();
    await pen.focus();
    await pen.click();
    await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
  }
  await page.evaluate(({ theme, busy }) => {
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", "zh");
    const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const bots = state.bots;
    const makeBot = (id, fields) => ({ ...bots.find(b => b.bot_id === id), ...fields });
    state.bots = [
      makeBot("bot-secretary", { name: "艾拉", avatar: "mascot:cloudlet", summary: "你的个人工作台总入口" }),
      makeBot("bot-research", { name: "测试助手", avatar: "mascot:scallop", summary: "用于项目测试" }),
      makeBot("bot-server", { name: "项目经理", avatar: "mascot:seraph", summary: "负责项目目标、计划、进度与风险跟踪" }),
    ];
    const make = (id, owner, title, age, fields = {}) => {
      const time = new Date(Date.now() - age * 60_000).toISOString();
      return { session_id: id, bot_id: owner, title, updated_at: time, last_message_at: time,
        last_message_preview: title, status: "idle", has_unread: false, needs_you: false, unread_count: 0,
        messages: [{ message_id: id + "-u", role: "user", content: title, created_at: time },
          { message_id: id + "-a", role: "assistant", content: "你好，有什么我能帮你的吗？", created_at: time }], ...fields };
    };
    state.sessions = [
      make("b2-hello", "bot-secretary", "你好", 1),
      make("b2-intro", "bot-research", "介绍一下你自己", 2),
      make("b2-plan", "bot-server", "双端发版里程碑核对", 5),
      make("b2-plan-2", "bot-server", "项目计划确认", 6),
      ...(busy ? [
        make("b2-running", "bot-secretary", "MacBook 本机构建与回归", 3, { status: "running" }),
        make("b2-attention", "bot-secretary", "生产发布前权限确认", 4, { needs_you: true }),
        make("b2-unread", "bot-secretary", "飞书告警自动排查回执", 5),
      ] : []),
    ];
    for (const key of ["items", "workers", "collaborations", "schedules", "activities", "notifications"]) state[key] = [];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  }, { theme, busy });
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await open();
  for (const name of ["艾拉", "测试助手"]) if (await main(name).getAttribute("aria-expanded") === "false") await main(name).click();
  if (await main("项目经理").getAttribute("aria-expanded") === "true") await main("项目经理").click();
  await sidebar.locator('[title="你好"]').click();
  await open();
  if (busy) {
    // Model an unread completion arriving after the user has selected "你好".
    // An independent preview tab writes the fixture and the app receives its
    // normal storage event; the initially selected chat is never auto-read.
    const peer = await page.context().newPage();
    try {
      await peer.goto(url);
      await peer.locator("[data-auth-state=signed-in]").waitFor();
      await peer.evaluate(() => {
        const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
        const item = state.sessions.find(s => s.session_id === "b2-unread");
        item.has_unread = true;
        item.unread_count = 1;
        localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
      });
    } finally { await peer.close(); }
    await page.bringToFront();
    await sidebar.locator('.sidebar-status-mark[data-status="complete-unread"]').waitFor();
  }
  if (busy && !mobile) await main("项目经理").hover();
  else if (!mobile) {
    await page.mouse.move(600, 65);
    await page.evaluate(() => document.activeElement?.blur());
  }
  await page.evaluate(async () => {
    await document.fonts.ready;
    await Promise.all([...document.querySelectorAll(".chat-sidebar .avatar img")].map(img => img.decode()));
    await Promise.allSettled(document.getAnimations().filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished));
  });
  assert.equal(await sidebar.locator(".sidebar-pai").count(), 3);
  assert.equal(await sidebar.locator(".sidebar-chevron-slot, .sidebar-chevron, .sidebar-pai-main small, .sidebar-member-row [data-status], .av-badge").count(), 0);
  assert.equal(await main("项目经理").locator(".sidebar-fold-count").textContent(), "2");
  assert.equal(await main("艾拉").locator(".sidebar-fold-count").count(), 0);
  assert.equal(await sidebar.locator(".sidebar-status-mark").count(), busy ? 3 : 0);
  assert.equal(await sidebar.locator('[title="你好"] .sidebar-status-slot, [title="介绍一下你自己"] .sidebar-status-slot').count(), 0);
  assert.equal(await sidebar.locator('[title="你好"]').evaluate(el => el.classList.contains("selected")), true);
  const metrics = await sidebar.evaluate((root, mobile) => {
    const rect = el => el.getBoundingClientRect();
    const style = el => getComputedStyle(el);
    const title = document.querySelector(".browser-chat-title") || root.querySelector(".sidebar-head h2");
    const row = root.querySelector(".sidebar-member-row");
    const avatar = row.querySelector(".avatar");
    const count = root.querySelector(".sidebar-fold-count");
    const pen = root.querySelector(".sidebar-pai:last-child .sidebar-compose");
    const end = mobile ? root.querySelector(".sidebar-new-pai") : document.querySelector(".workspace-titlebar-leading > .icon-button:last-child");
    const center = el => rect(el).x + rect(el).width / 2;
    const guide = root.querySelector(".sidebar-shortcuts");
    return {
      headingDelta: rect(avatar).x - rect(title).x,
      avatarSize: rect(avatar).width, avatarRadius: style(avatar).borderRadius, avatarBg: style(avatar).backgroundColor,
      avatarBorder: style(avatar).borderWidth, rowHeight: rect(row).height, fontSize: style(row.querySelector("strong")).fontSize,
      guideWidth: style(guide).borderLeftWidth, guideColor: style(guide).borderLeftColor,
      guideDelta: rect(guide).x - center(avatar), rowGap: rect(guide.firstElementChild).x - rect(guide).x - 1,
      maxTrailingDelta: Math.max(...[...root.querySelectorAll(".sidebar-compose, .sidebar-status-slot")].map(el => Math.abs(center(el) - center(end)))),
      countBg: style(count).backgroundColor, penSize: rect(pen).width, penOpacity: style(pen).opacity,
      status: [...root.querySelectorAll(".sidebar-status-mark")].map(el => el.dataset.status).sort(),
      overflow: root.querySelector(".sidebar-scroll").scrollWidth - root.querySelector(".sidebar-scroll").clientWidth,
    };
  }, mobile);
  assert.equal(metrics.headingDelta, 0);
  assert.equal(metrics.avatarSize, mobile ? 36 : 32);
  assert.equal(metrics.avatarRadius, "24%");
  assert.equal(metrics.avatarBorder, "0px");
  assert.equal(metrics.avatarBg, theme === "light" ? "rgb(226, 229, 234)" : "rgb(35, 37, 42)");
  assert.ok(metrics.rowHeight >= (mobile ? 44 : 42));
  assert.equal(metrics.fontSize, mobile ? "14.5px" : "14px");
  assert.equal(metrics.guideWidth, "1px");
  assert.equal(metrics.guideColor, theme === "light" ? "rgb(223, 226, 232)" : "rgb(38, 40, 46)");
  assert.equal(metrics.guideDelta, 0);
  assert.equal(metrics.rowGap, 12);
  assert.ok(metrics.maxTrailingDelta <= 1);
  assert.equal(metrics.countBg, "rgba(0, 0, 0, 0)");
  assert.equal(metrics.penSize, mobile ? 44 : 28);
  assert.equal(metrics.penOpacity, mobile || busy ? "1" : "0");
  assert.deepEqual(metrics.status, busy ? ["attention", "complete-unread", "running"] : []);
  assert.equal(metrics.overflow, 0);
  const name = [busy ? "busy" : "sparse", mobile ? "phone" : "desktop", theme].join("-");
  await page.screenshot({ path: join(out, name + ".png") });
  evidence.push({ name, ...metrics });
  console.log("PASS", name, JSON.stringify(metrics));
}

async function download(page, theme) {
  await page.route("**/release/v1/public/apps/skiff/check?*", route => route.fulfill({ json: { latest: null } }));
  await page.goto(new URL("download/", url).href);
  await page.locator('html[data-releases="ready"]').waitFor();
  const sidebar = page.locator("#heroSidebar");
  await sidebar.locator("img").first().waitFor();
  await page.evaluate(() => Promise.all([...document.images].map(img => img.decode())));
  assert.equal(await sidebar.locator(".pai-r .chev-s, .pai-r .p-d, .pai-r .ring, .th-r .ring.read").count(), 0);
  assert.equal(await sidebar.locator(".th-r .ring").count(), 3);
  assert.equal(await sidebar.locator('[data-preview="t6"] .st-slot').count(), 0);
  assert.equal(await sidebar.locator('[data-preview="dev"] .fold-cnt').textContent(), "1");
  const name = "download-desktop-" + theme;
  await page.screenshot({ path: join(out, name + ".png") });
  console.log("PASS", name);
}

(async () => {
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    for (const theme of ["light", "dark"]) {
      for (const mobile of [false, true]) {
        for (const busy of [false, true]) {
          const context = await browser.newContext({ colorScheme: theme, locale: "zh-CN", serviceWorkers: "block",
            viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 900 }, isMobile: mobile, hasTouch: mobile });
          try { await scene(await context.newPage(), theme, mobile, busy); } finally { await context.close(); }
        }
      }
      const context = await browser.newContext({ colorScheme: theme, locale: "zh-CN", viewport: { width: 1440, height: 1000 }, serviceWorkers: "block" });
      try { await download(await context.newPage(), theme); } finally { await context.close(); }
    }
  } finally { await browser.close(); }
  writeFileSync(join(out, "b2-measurements.json"), JSON.stringify(evidence, null, 2));
})().catch(error => { console.error(error); process.exitCode = 1; });
