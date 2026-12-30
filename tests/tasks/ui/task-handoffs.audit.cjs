// Use the local preview with an actual approval card and a parallel peer reply.
const assert = require("node:assert/strict");
const { join } = require("node:path");
const { chromium } = require("playwright");
const { openTasks } = require("../../shared/task-navigation.cjs");

const url = process.env.SKIFF_QA_URL;
assert.equal(new URL(url).hostname, "127.0.0.1");

async function verify(browser, width, height, theme, lang) {
  const page = await browser.newPage({ viewport: { width, height }, colorScheme: theme, reducedMotion: "reduce" });
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  page.setDefaultTimeout(7000);
  try {
    await page.addInitScript(({ theme, lang }) => {
      localStorage.setItem("skiff.language", lang);
      localStorage.setItem("skiff.theme", theme);
    }, { theme, lang });
    await page.goto(url);
    await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
    await page.evaluate(() => {
      const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const task = state.tasks.find(t => t.code === "T-002");
      const question = task.activities[0];
      task.status = "doing";
      question.summary = localStorage.getItem("skiff.language") === "zh" ? "确认更新共享文档技能" : "Review the shared writing skill";
      const common = { bot_id: task.bot_id, session_id: task.session_id, task_epoch: task.epoch, updated_at: task.updated_at };
      task.activities.push(
        { ...common, id: "device", activity_type: "device_run", status: "waiting_user", node_name: "Studio", summary: "" },
        { ...common, id: "peer", activity_type: "collaboration", status: "completed", target_bot_name: "Robin", summary: "" },
        { ...common, id: "return", activity_type: "receipt", status: "queued", source_bot_name: "Robin", reply_to_card_id: "peer", summary: "" }
      );
      localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
    });
    await page.reload();
    await openTasks(page, lang);
    const row = page.locator('[data-task-code="T-002"]');
    const review = lang === "zh" ? "1 项待确认" : "1 to review";
    assert.equal(await row.locator(".task-review").innerText(), review);
    await row.locator(".structured-task-link").click();
    const detail = page.locator(".task-detail");
    const summary = detail.locator(".task-current");
    assert.ok((await summary.innerText()).includes(review));
    assert.ok((await summary.innerText()).includes(lang === "zh" ? "1 项交接中" : "1 handoff pending"));
    assert.equal(await detail.locator("li[data-tone=waiting]").count(), 1);
    assert.equal(await detail.evaluate(el => el.scrollWidth - el.clientWidth), 0);
    const link = summary.getByRole("button");
    const box = await link.boundingBox();
    assert.ok(box.height >= 44 && box.width >= 44);
    if (process.env.SKIFF_QA_DIR) {
      await page.screenshot({ path: join(process.env.SKIFF_QA_DIR, `handoff-${width}-${lang}-${theme}.png`), animations: "disabled" });
    }
    await link.click();
    await page.locator(".search-message-highlight .workspace-action-card").waitFor();
    assert.deepEqual(errors, []);
    console.log("PASS", width, theme, lang);
  } finally { await page.close(); }
}

(async () => {
  const browser = await chromium.launch({ channel: "chrome" });
  try {
    const {selectCases}=require("../../shared/browser.cjs");
    const cases=[[390,844,"zh"],[320,740,"en"],[1280,900,"zh"],[1100,900,"en"]]
      .flatMap(row=>["light","dark"].map(theme=>[...row,theme]));
    for (const [width,height,lang,theme] of selectCases(cases)) await verify(browser,width,height,theme,lang);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
