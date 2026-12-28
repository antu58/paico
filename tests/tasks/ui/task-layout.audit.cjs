// Run against the isolated preview build, with Playwright on NODE_PATH.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const {mkdirSync, writeFileSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.equal(new URL(url).hostname, "127.0.0.1");
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, {recursive:true});
const results = [];

async function audit(page, platform, lang, theme, width, height) {
  const prefix = [platform, width, lang, theme].join("-");
  const errors = [];
  page.setDefaultTimeout(7000);
  page.on("pageerror", error => errors.push(error.message));
  const shot = name => page.screenshot({path:join(out, prefix+"-"+name+".png"), animations:"disabled"});
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await page.waitForFunction(() => localStorage.getItem("skiff.preview.v2"));
  await page.evaluate(({lang,theme}) => {
    localStorage.setItem("skiff.language", lang);
    localStorage.setItem("skiff.theme", theme);
    const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const notes = state.tasks[0];
    const titles = lang === "zh" ? ["整理设计规范，检查工作台、任务详情与消息表格在手机和平板上的中英文长标题和深浅色显示","移动端体验","发布日志","新手引导","用户研究","团队文档与共享资料整理"]
      : ["Review the design system across the workspace, tasks, and message tables on phones and tablets in both themes","Mobile experience","Release notes","Onboarding","Research","Team documentation and shared materials"];
    const summaries = lang === "zh" ? ["维护组件、图标与排版规范。","验证手机与平板布局。","","梳理首次登录流程。","收集与分析使用反馈。","同步资料并更新索引。"]
      : ["Maintain typography and components.","Test phone and tablet layouts.","","Review first login.","Collect feedback.","Refresh the index."];
    titles.forEach((name,i) => state.tasks.push({...notes, id:"sample-"+i, code:"T-"+(1000+i),
      created_at:"2026-12-01T09:00:00Z", title:name, description:summaries[i]}));
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  },{lang,theme});
  await page.reload();
  await page.locator("html[data-theme="+theme+"]").waitFor();
  await openTasks(page,lang);
  const list = page.locator(".workspace-tasks");
  const first = list.locator(".structured-task-link").first();
  await first.waitFor();
  const metrics = await list.evaluate(el => {
    const rows = [...el.querySelectorAll(".structured-task")];
    const counts = [...el.querySelectorAll(".task-label small")].map(n=>Number(n.textContent));
    return {count: rows.length, counts, overflow:el.scrollWidth-el.clientWidth,
      header:document.querySelector(".tasks-top").getBoundingClientRect().height,
      clipped:rows.filter(row=>row.scrollWidth>row.clientWidth+1 || row.getBoundingClientRect().height<44).length};
  });
  assert.equal(metrics.count,13);
  assert.equal(metrics.counts.reduce((sum,n)=>sum+n,0),metrics.count);
  assert.equal(metrics.clipped,0);
  assert.equal(metrics.overflow,0);
  const longTitle = list.locator(".macro-row strong").filter({hasText:/整理设计规范|Review the design system/});
  const title = await longTitle.evaluate(el => ({
    lines:el.clientHeight / parseFloat(getComputedStyle(el).lineHeight), clipped:el.scrollHeight > el.clientHeight
  }));
  assert.ok(title.lines <= 2);
  if(width>=768) {
    assert.ok(title.clipped);
    assert.equal(metrics.header, platform==="chrome"?62:56);
    const pane=page.locator(".app-shell > .context-sidebar.tasks-page");
    assert.equal((await pane.boundingBox()).width,width<1200?200:264);
    await page.locator(".main-area > .river-empty").waitFor();
    assert.equal(await pane.locator(".structured-task[aria-current=true], .primary").count(),0);
  }
  assert.equal(await list.locator('[data-status="blocked"].structured-task').count(),1);
  assert.equal(await list.locator(".task-timeline").count(),0);
  await shot("tasks");
  await first.click();
  const detail=page.locator(".task-detail");
  await detail.waitFor();
  const box=await detail.boundingBox();
  if(width>=768) assert.equal(box.x,(await page.locator(".tasks-page").boundingBox()).width+60);
  else assert.equal(await list.isVisible(),false);
  assert.ok(box && box.x>=-1 && box.y>=-1 && box.x+box.width<=width+1 && box.y+box.height<=height+1);
  await shot("detail");
  await detail.locator("header .icon-button").last().click();
  await detail.waitFor({state:"hidden"});
  await first.focus();
  await page.keyboard.press("Enter");
  await detail.locator(".task-timeline").waitFor();
  assert.deepEqual(errors,[]);
  results.push({prefix,width,height,...metrics});
  console.log("PASS", prefix, metrics.count);
}

(async()=>{
  const {selectCases} = require("../../shared/browser.cjs");
  const sizes = new Map([[1440,900],[820,960],[390,844],[320,740],[639,900],[640,900],
    [768,960],[960,900],[1099,900],[1100,900],[1280,800]]);
  const cases = selectCases(["light","dark"].flatMap(theme => [
    ...[...sizes.keys()].map(width => ["chrome",width,theme,[320,639,640,1099,1100,1280].includes(width) ? "en" : "zh"]),
    ["electron",1440,theme,"zh"],
  ]));
  const web = cases.filter(([target])=>target==="chrome");
  const browser = web.length ? await chromium.launch({channel:"chrome"}) : null;
  try {
    for (const [,width,theme,lang] of web) {
      const height = sizes.get(width);
      const page = await browser.newPage({viewport:{width,height}, colorScheme:theme, reducedMotion:"reduce"});
      await page.addInitScript(lang=>localStorage.setItem("skiff.language",lang),lang);
      try { await page.goto(url); await audit(page,"chrome",lang,theme,width,height); }
      finally { await page.close(); }
    }
  } finally { await browser?.close(); }
  for (const [target,,theme] of cases) {
    if (target!=="electron") continue;
    const profile = resolveDesktopTestUserData();
    let app;
    try {
      app = await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain","--disable-gpu"],
        env:{...process.env, SKIFF_WEB_URL:url, SKIFF_GATEWAY_URL:"http://127.0.0.1:1", SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const page = await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      if (await page.evaluate(()=>innerWidth!==1440||innerHeight!==900)) await page.setViewportSize({width:1440,height:900});
      const [width,height] = await page.evaluate(()=>[innerWidth,innerHeight]);
      assert.deepEqual([width,height],[1440,900]);
      await audit(page,"electron","zh",theme,width,height);
    } finally { await app?.close(); profile.cleanup(); }
  }
})().catch(error=>{console.error(error);process.exitCode=1;})
  .finally(()=>writeFileSync(join(out,"metrics.json"), JSON.stringify(results,null,2)));
