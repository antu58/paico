// Run against VITE_MODE=preview (dev server) with Playwright on NODE_PATH.
// Electron needs apps/desktop built. Each launch uses isolated local storage.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");

const origin = process.env.SKIFF_QA_URL || "http://127.0.0.1:39762/";
const archive = process.env.SKIFF_QA_DIR;
const target = ".bot-workspace[data-session-id=session-release]";

async function seed(page, lang, theme, mode) {
  await page.evaluate(async ({ lang, theme, mode }) => {
    const { previewWorkerActivity } = await import("/src/api/seed.ts");
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
    const state=previewWorkerActivity(lang, mode);
    const { previewStage2 } = await import("/src/api/preview.ts");
    const task=previewStage2(lang).tasks[0];
    state.tasks=[{...task,session_id:state.sessions[0].session_id,activities:state.workers.map(w=>({
      ...task.activities[0],id:w.worker_id,activity_id:w.worker_id,status:w.status,
      session_id:w.session_id,action_title:w.title,summary:w.detail
    }))}];
    if (mode === "dual") {
      const run=state.workers[0];
      run.started_at=new Date(Date.now()-74000).toISOString();
      state.workers.push({...run,worker_id:"second",node_id:"node-linux",stop_id:"second-request"},
        {...run,worker_id:"third",node_id:"node-linux",status:"queued",started_at:null},
        {...run,worker_id:"other",node_id:"node-linux",session_id:"session-preview-decision"});
    }
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  }, { lang, theme, mode });
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"), theme);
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

async function checkPills(page) {
  const tabs = page.locator(".runtime-tabs button");
  const composer = await frame(page.locator(".composer"));
  const panel = await inside(page,page.locator(".runtime-panel"));
  assert.equal(panel.width,composer.width);
  assert.equal(panel.x,composer.x);
  assert.equal(await page.locator(".attention-bookmark").count(),0);
  assert.ok(await tabs.count() > 0);
  for (const tab of await tabs.all()) {
    await inside(page, tab);
    const style = await tab.evaluate(el => {
      const s = getComputedStyle(el);
      return [s.borderBottomLeftRadius, s.borderBottomWidth, s.boxShadow, s.backgroundColor];
    });
    assert.deepEqual(style.slice(0,3),["7px","0px","none"]);
    assert.equal(style[3]==="rgba(0, 0, 0, 0)",(await tab.getAttribute("data-kind"))==="device");
  }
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
  page.setDefaultTimeout(8000);
  try {
    await seed(page, lang, theme, "dual");
    await openTasks(page, lang);
    const card = page.locator('.structured-task[data-task-code="T-001"]');
    const link = card.locator(".structured-task-link");
    await inside(page,link);
    assert.equal(await card.locator(".task-timeline").count(),0);
    await link.click();
    const timeline=page.locator(".task-detail .task-timeline li");
    await timeline.last().waitFor();
    assert.equal(await timeline.count(),4);
    assert.equal(await timeline.last().locator(".timeline-row").evaluate(el=>el.tagName),"DIV");
    const source=timeline.nth(1).locator("button.timeline-row");
    await inside(page,source);
    await source.click();
    await page.locator(target).waitFor();
    const collaboration = page.locator('[data-message-id="release-collaboration"]');
    const forward = page.locator('[data-message-id="release-forward"]');
    for (const message of [collaboration, forward]) {
      assert.equal(await message.evaluate(el=>el.classList.contains("queued-turn")),true);
      assert.ok((await message.locator(".message-source").innerText()).trim().length > 0);
    }
    assert.equal(await collaboration.getByRole("button").count(), 0);
    assert.equal(await collaboration.locator(".message-source").innerText(), lang === "zh" ? "来自 负责人" : "From Lead");
    assert.equal(await forward.locator(".message-source").innerText(), lang === "zh" ? "来自飞书" : "From Feishu");
    assert.equal(await forward.getByRole("button", { name: lang === "zh" ? "引导" : "Steer", exact: true }).count(), 1);
    assert.equal(await forward.getByRole("button", { name: lang === "zh" ? "取消排队" : "Cancel queued message", exact: true }).count(), 1);
    await forward.scrollIntoViewIfNeeded();
    await inside(page, collaboration.locator(".message-source"));
    await inside(page, forward.locator(".message-source"));
    await checkPills(page);
    assert.equal(await page.locator(".worker-card .activity-heading").filter({hasText:"Linux Server"}).count(),2);
    await capture("conversation-dual");
    await page.locator(".runtime-tabs [data-kind=device]").click();
    const panel = page.locator("dialog.working-devices");
    const rows=panel.locator(".running-worker-row");
    await rows.nth(1).waitFor();
    assert.equal(await rows.count(),2);
    const phone = platform==="web" && width<768;
    assert.equal(await panel.evaluate(el=>el.classList.contains("phone")),phone);
    const box=await inside(page,panel);
    const viewport=await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
    assert.ok(Math.abs(box.x+box.width/2-viewport.width/2)<=1);
    assert.ok(Math.abs(phone ? box.bottom-viewport.height : box.y+box.height/2-viewport.height/2)<=1);
    assert.equal(await panel.locator("h3").textContent(),lang==="zh"?"2 台设备在工作":"2 devices at work");
    assert.deepEqual(await rows.locator(".runtime-title").allTextContents(),["MacBook Pro","Linux Server"]);
    for(const row of await rows.all()){
      assert.match(await row.locator("time").textContent(),/^01:\d\d$/);
      assert.ok((await inside(page,row.locator(".runtime-stop"))).height>=44);
    }
    await capture("devices");
    await rows.last().locator(".runtime-stop").click();
    await rows.nth(1).waitFor({state:"detached"});
    await panel.getByText(lang==="zh"?"1 台设备在工作":"1 device at work",{exact:true}).waitFor();
    const workers=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).workers);
    assert.deepEqual(workers.map(w=>w.status),["running","waiting_user","queued","canceled","canceled","running"]);
    assert.equal(await rows.locator(".runtime-title").textContent(),"MacBook Pro");
    await capture("remaining");
    await rows.locator(".runtime-title").click();
    await page.locator(".task-detail").waitFor();
    await seed(page, lang, theme, "single");
    await openTasks(page, lang);
    await link.click();
    await source.click();
    await page.locator(target).waitFor();
    await checkPills(page);
    await capture("conversation-single");
    const running = page.locator(".runtime-tabs [data-kind=device]");
    const pillColors = () => running.evaluate(el => {
      const style = getComputedStyle(el);
      return [style.backgroundColor, style.color];
    });
    const unfocused = await pillColors();
    await page.locator(".composer textarea").focus();
    assert.deepEqual(await pillColors(), unfocused, "Composer focus preserves the independent pill colors");
    await checkPills(page);
    await forward.getByRole("button", { name: lang === "zh" ? "取消排队" : "Cancel queued message", exact: true }).click();
    await forward.waitFor({ state: "detached" });
    assert.equal(await collaboration.evaluate(el=>el.classList.contains("queued-turn")),true);
    assert.deepEqual(errors, []);
    console.log(platform, theme, lang, width, "PASS");
  } catch(error) {
    await capture("failed"); throw error;
  } finally {
    page.off("pageerror", record);
  }
}

async function chromeMatrix(web) {
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  try {
    for (const [,width,theme,lang] of web) {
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

async function electronMatrix(cases) {
  const electronPath = require("../../../apps/desktop/node_modules/electron");
  for (const theme of ["light", "dark"]) for (const lang of ["zh", "en"]) {
    const selected = cases.filter(([target,,t,l]) => target==="electron" && t===theme && l===lang);
    if (!selected.length) continue;
    const profile = resolveDesktopTestUserData();
    let app;
    try {
      app = await _electron.launch({
        executablePath: electronPath,
        args: [resolve(__dirname, "../../../apps/desktop"), "--user-data-dir=" + profile.userData],
        env: { ...process.env, SKIFF_WEB_URL: origin, SKIFF_GATEWAY_URL: origin,
          SKIFF_RUNNER_BINARY: join(profile.userData, "no-runner") },
      });
      await assertDesktopUserData(app, profile.userData);
      const page = await app.firstWindow();
      await page.emulateMedia({ reducedMotion: "reduce", colorScheme: theme });
      await page.locator("[data-auth-state=signed-in]").waitFor();
      assert.equal(await page.evaluate(() => window.skiffDesktop.isDesktop), true);
      for (const [,width] of selected) {
        await app.evaluate(({ BrowserWindow }, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 800), width);
        await page.waitForFunction(w => innerWidth === w, width);
        await flow(page, "electron", lang, theme, width);
      }
    } finally { await app?.close(); profile.cleanup(); }
  }
}

(async () => {
  const surface = process.env.SKIFF_QA_SURFACE;
  assert(surface===undefined || ["chrome","electron"].includes(surface), "Unknown SKIFF_QA_SURFACE");
  assert(!surface || process.env.SKIFF_QA_CASE!=="all","conflicting SKIFF_QA_SURFACE");
  const {selectMatrix} = require("../../shared/browser.cjs");
  const targets = [["chrome",1440],["chrome",390],["electron",1280],["electron",800]];
  const cases = selectMatrix(targets.filter(([t])=>!surface || t===surface), ["light","dark"], ["zh","en"]);
  const web = cases.filter(([t])=>t==="chrome");
  if (web.length) await chromeMatrix(web);
  if (cases.length>web.length) await electronMatrix(cases);
})().catch(error => { console.error(error); process.exitCode = 1; });
