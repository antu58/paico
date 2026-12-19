// Run against a local VITE_MODE=preview dev server with SKIFF_QA_URL and Playwright.
const assert = require("node:assert/strict");
const { join } = require("node:path");
const { mkdirSync } = require("node:fs");

async function checkTranscript(page, platform, theme, lang, readClipboard = () => page.evaluate(() => navigator.clipboard.readText())) {
  const zh = lang === "zh";
  page.setDefaultTimeout(10000);
  await page.locator("[data-auth-state=signed-in]").waitFor();
  const width = await page.evaluate(() => innerWidth);
  const mobile = width < 768;
  const name = [platform, width, lang, theme].join("-");
  await page.evaluate(async ({theme, lang}) => {
    const {previewSeed} = await import("/src/api/seed.ts");
    const state = previewSeed(lang);
    const t = (a, b) => lang === "zh" ? a : b;
    const session = state.sessions.find(s => s.session_id === "session-preview-decision");
    const id = session.messages[1].question_card.worker_decision.worker_id;
    const worker = state.workers.find(w => w.worker_id === id);
    Object.assign(worker, {status: "completed", title: t("整理会议纪要", "Organize meeting notes"), progress_known: false, detail: ""});
    const now = Date.now();
    const row = (i, role, content) => ({message_id: "review-" + i, role, content, created_at: new Date(now - (5-i)*60000).toISOString()});
    session.messages = [
      row(1, "user", t("请整理昨天的会议纪要。", "Organize yesterday’s meeting notes.")),
      row(2, "assistant", t("好的，我会按**议题**归类。", "I’ll group the notes by **topic**.")),
      row(3, "user", t("再列出每项待办的负责人。", "List an owner for each action item too.")),
      {...row(4, "assistant", ""), worker_ids: [id]},
      row(5, "assistant", t("已整理好纪要，文末列出了三项待办和负责人。", "The notes are ready. The three action items and their owners are at the end.")),
    ];
    session.needs_you = false;
    session.last_message_at = new Date(now).toISOString();
    session.last_message_preview = session.messages.at(-1).content;
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  }, {theme, lang});
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  if (mobile && !await page.locator(".context-sidebar:visible").count()) await page.locator(".mobile-list-button:visible").click();
  const target = page.locator(".context-sidebar:visible .session-row").filter({hasText: zh ? "文档整理方案" : "Document organization"});
  if (!await target.count()) {
    await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText: zh ? "开发派派" : "Dev Pai"}).click();
    if (mobile && !await target.isVisible()) await page.locator(".mobile-list-button:visible").click();
  }
  await target.click();
  await page.locator("#message-review-5 time").waitFor();
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), theme);
  assert.equal(await page.evaluate(() => Boolean(window.skiffDesktop?.isDesktop)), platform === "electron");
  const out = process.env.SKIFF_QA_DIR;
  if (out) {
    mkdirSync(out, {recursive: true});
    await page.screenshot({path: join(out, name + ".png"), animations: "disabled"});
  }
  const rows = await page.locator(".chat-inner [data-message-id]").evaluateAll(entries => entries.map(row => {
    const times = row.querySelectorAll("time");
    const time = row.querySelector(".message-time");
    const style = getComputedStyle(time);
    const user = row.classList.contains("user-message");
    const body = row.querySelector(user ? ".user-bubble" : ".worker-card, .markdown");
    const edge = user ? "right" : "left";
    const a = body.getBoundingClientRect(), b = time.getBoundingClientRect();
    return {id: row.dataset.messageId, edge, count: times.length, x: a[edge], timeX: b[edge],
      bottom: a.bottom, timeY: b.top, font: style.fontSize, numbers: style.fontVariantNumeric, color: style.color,
      height: b.height, header: row.querySelector(".message-author")?.textContent,
      overflow: row.scrollWidth > row.clientWidth || b.left < 0 || b.right > innerWidth,
      last: time.matches(".message-time:last-child") && time.previousElementSibling === body};
  }));
  console.log(JSON.stringify({name, rows}));
  assert.equal(rows.length, 5);
  assert.equal(await page.locator(".message-author time, .worker-only-time, .date-rule time").count(), 0);
  assert.equal(await page.locator(".chat-inner time").count(), rows.length);
  for (const row of rows) {
    assert.equal(row.count, 1);
    assert.ok(row.last && !row.overflow);
    assert.equal(row.x, row.timeX);
    assert.equal(row.timeY - row.bottom, 4);
    assert.equal(row.font, "11px");
    assert.equal(row.height, 14);
    assert.equal(row.color, theme === "light" ? "rgb(94, 100, 112)" : "rgb(138, 143, 152)");
    assert.doesNotMatch(row.header || "", /\d+:\d+/);
    assert.match(row.numbers, /tabular-nums/);
    if (row.edge === "left") assert.equal(row.timeX, rows[1].x);
  }
  const label = zh ? "复制" : "Copy";
  assert.equal(await page.locator(".message-copy").count(), 4);
  assert.equal(await page.locator("#message-review-4 .message-copy").count(), 0);
  for (const id of [1, 2]) {
    const row = page.locator("#message-review-" + id);
    const copy = row.getByRole("button", {name: label, exact: true});
    assert.equal(await copy.getAttribute("title"), label);
    const icon = await copy.locator("svg").boundingBox(), button = await copy.boundingBox();
    const time = await row.locator("time").boundingBox();
    assert.equal(icon.width, 14);
    assert.equal(button.width, mobile ? 32 : 24);
    assert.equal(button.height, button.width);
    assert.equal(icon.y + 7, time.y + time.height / 2);
    assert.equal(id === 1 ? icon.x - time.x - time.width : time.x - icon.x - icon.width, 8);
    assert.equal(await copy.evaluate(el => getComputedStyle(el).color), rows[0].color);
    // Exercise both roles across languages, with one fresh success toast per run.
    if (id !== (zh ? 2 : 1)) continue;
    if (!mobile) {
      await copy.hover();
      assert.equal(await copy.evaluate(el => getComputedStyle(el).backgroundColor),
        theme === "light" ? "rgba(15, 23, 42, 0.06)" : "rgba(255, 255, 255, 0.08)");
    }
    if (width === 320) await page.evaluate(() => {
      navigator.clipboard.writeText = () => Promise.reject(new Error("Clipboard unavailable"));
    });
    if (width === 1280) {
      await copy.focus();
      await copy.press("Enter");
    } else if (mobile) await copy.tap();
    else await copy.click();
    const toast = page.locator(".toast-stack .toast[data-tone=success]");
    await toast.getByText(zh ? "已复制" : "Copied", {exact: true}).waitFor();
    const expected = await page.evaluate(i => JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions
      .find(s => s.session_id === "session-preview-decision").messages[i - 1].content, id);
    assert.equal(await readClipboard(), expected);
    if (out) await page.screenshot({path: join(out, name + "-copied.png"), animations: "disabled"});
    if (width === 320) {
      await toast.locator(".toast-close").click();
      await toast.waitFor({state: "detached"});
      await page.evaluate(() => { document.execCommand = () => false; });
      await copy.click();
      await page.locator(".toast-stack [role=alert]").getByText(zh ? "复制失败，请手动复制。" : "Copy failed. Copy manually.").waitFor();
      assert.equal(await toast.count(), 0);
    }
  }
}

async function run() {
  const browser = await require("playwright").chromium.launch({channel: "chrome"});
  try {
    for (const theme of ["light", "dark"]) for (const width of [1440, 1280, 390, 320]) {
      for (const lang of ["zh", "en"]) {
        const mobile = width < 768;
        const page = await browser.newPage({viewport: {width, height: mobile ? 844 : 900}, permissions: ["clipboard-read", "clipboard-write"],
          locale: lang === "zh" ? "zh-CN" : "en-US", hasTouch: mobile, colorScheme: theme, reducedMotion: "reduce"});
        await page.goto(process.env.SKIFF_QA_URL);
        await checkTranscript(page, "chrome", theme, lang);
        await page.close();
      }
    }
  } finally { await browser.close(); }
}
module.exports = { checkTranscript };
if (require.main === module) run().catch(error => {console.error(error); process.exitCode = 1;});
