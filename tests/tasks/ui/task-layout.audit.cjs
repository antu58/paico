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
  const shot = async name => {
    await page.mouse.move(1,1);
    const overflow = await page.locator(".tasks-top,.task-search,.structured-task,.task-detail,.schedule-facts").evaluateAll(
      nodes=>nodes.filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className));
    assert.deepEqual(overflow,[],name);
    await page.screenshot({path:join(out, prefix+"-"+name+".png"), animations:"disabled"});
  };
  // Electron serves the same preview through its own loopback origin.
  await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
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
    titles.forEach((name,i) => state.tasks.push({...notes, activities:[], summary:"", id:"sample-"+i, code:"T-"+(1000+i),
      created_at:"2026-12-01T09:00:00Z", title:name, description:summaries[i]}));
    const daily = state.schedules.find(s=>s.id==="schedule-daily");
    daily.task_id = "daily-task";
    daily.content += "，逐项标明负责人、预计交付时间和需要确认的变更，附上上一轮的复核意见";
    state.sessions.find(s=>s.session_id===daily.session_id).messages.push({
      message_id:"daily-run",role:"assistant",content:"",created_at:daily.last_run_at,
      task_card:{id:"daily-card",task_id:daily.task_id,kind:"request",from_kind:"schedule",to_kind:"pai",to_name:daily.executor_bot_name,
        created_at:daily.last_run_at,created_seq:1,status:"done",description:daily.content}
    });
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  },{lang,theme});
  await page.reload();
  await page.locator("html[data-theme="+theme+"]").waitFor();
  await openTasks(page,lang);
  const list = page.locator(".workspace-tasks");
  const first = list.locator(".structured-task-link").first();
  await first.waitFor();
  const top = page.locator(".tasks-top");
  const search = page.locator(".task-search");
  const query = search.locator("input");
  const menu = search.locator(".task-filter-menu select");
  assert.equal(await top.locator(".task-schedules").count(),1,"Schedules must be in the title row");
  assert.equal(await top.locator(".new-task").count(),1);
  assert.equal(await menu.inputValue(),"active");
  const checkList = async () => {
    const item = list.locator(".structured-task").first();
    assert.ok(await item.evaluate(el=>{
      const link=el.querySelector(".structured-task-link"), meta=el.querySelector(".task-meta").getBoundingClientRect();
      return [2,meta.width/2,meta.width-2].every(dx=>link.contains(document.elementFromPoint(meta.x+dx,meta.bottom-3)));
    }),"Metadata must open the task");
    if(width>=768) {
      const pane=page.locator(".app-shell > .context-sidebar.tasks-page");
      assert.equal((await pane.boundingBox()).width,width<1200?200:264);
      if(lang==="en" && width<1200){
        assert.equal(await query.getAttribute("placeholder"),"Search");
        assert.match(await query.getAttribute("aria-label"),/^Search (code or title|schedules)$/);
      }
      await page.locator(".main-area > .river-empty").waitFor();
      assert.equal(await pane.locator(".structured-task[aria-current=true], .primary").count(),0);
    }
  };
  await checkList();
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
  const close = () => detail.locator(":scope > header .icon-button").last().click();
  await close();
  await detail.waitFor({state:"hidden"});
  await first.focus();
  await page.keyboard.press("Enter");
  await detail.locator(".task-timeline").waitFor();
  await close();
  await menu.selectOption("doing");
  await query.fill("T-1000");
  const row = list.locator('[data-task-code="T-1000"]');
  assert.equal(await list.locator(".structured-task").count(),1);
  assert.equal(await list.locator(".task-label").count(),0);
  const orange = theme==="light" ? "rgb(255, 160, 0)" : "rgb(255, 191, 55)";
  const glyph = async (scope,size) => {
    const mark = scope.locator("svg.task-mark");
    assert.equal(await mark.evaluate(el=>getComputedStyle(el).width),size+"px");
    assert.deepEqual(await mark.evaluate(el=>{
      const circle = el.querySelector("circle"), path = el.querySelector("path");
      return [el.getAttribute("viewBox"),circle.cx.baseVal.value,circle.cy.baseVal.value,circle.r.baseVal.value,
        getComputedStyle(circle).strokeWidth,getComputedStyle(circle).stroke,getComputedStyle(path).fill,
        getComputedStyle(path).stroke,...["x","y","width","height"].map(k=>+path.getBBox()[k].toFixed(2))];
    }),["0 0 24 24",12,12,10,"1.75px",orange,orange,"none",12,4.65,7.35,14.7]);
  };
  await glyph(row,16);
  await glyph(search,14);
  if (width<768) await shot("single");
  await row.locator(".structured-task-link").click();
  const state = detail.locator(".task-properties .task-state");
  await glyph(state,16);
  await page.mouse.move(1,1);
  assert.equal(await detail.locator(".task-code").innerText(),"T-1000");
  assert.ok(await detail.evaluate(el=>{
    const title=el.querySelector("h2"),props=el.querySelector(".task-properties");
    return title.getBoundingClientRect().bottom<=props.getBoundingClientRect().top &&
      title.scrollWidth<=title.clientWidth+1 && title.scrollHeight<=title.clientHeight+1 &&
      [el.querySelector(".task-code"),props.querySelector(".task-state")].every(n=>getComputedStyle(n).backgroundColor==="rgba(0, 0, 0, 0)");
  }));
  await shot("selected");
  await state.click();
  await glyph(page.locator(".task-status-select"),15);
  await shot("edit");
  await page.keyboard.press("Escape");
  await page.locator(".task-status-select").waitFor({state:"hidden"});
  if(width<768) await close();

  await top.locator(".task-schedules").click();
  const scheduled = id=>list.locator('[data-schedule-id="schedule-'+id+'"]');
  const open = id=>scheduled(id).locator(".structured-task-link").click();
  await scheduled("daily").waitFor();
  await checkList();
  assert.equal(await top.locator(".new-task").count(),0);
  assert.equal(await query.inputValue(),"");
  assert.equal(await list.locator("[data-schedule-id]").count(),3);
  assert.equal(await list.locator(".task-code").count(),0);
  const dailyTitle = scheduled("daily").locator("strong");
  assert.ok(await dailyTitle.evaluate(el=>el.clientHeight<=2*parseFloat(getComputedStyle(el).lineHeight)));
  assert.match(await scheduled("daily").innerText(),/09:00/);
  assert.match(await page.locator(".schedule-quota").innerText(),/1\s*\/\s*20/);
  await shot("schedules");
  for(const id of ["daily","research","review"]){
    const when=scheduled(id).locator(".task-meta > :first-child");
    assert.ok(await when.evaluate(el=>el.clientWidth>0 && el.scrollWidth<=el.clientWidth+1),id+" schedule time clipped");
    const status=scheduled(id).locator(".schedule-status");
    assert.ok(await status.isVisible() && (await status.textContent()).trim(),id+" status missing");
  }
  await open("review");
  assert.match(await detail.innerText(),/单次|Once/);
  assert.equal(await detail.getByRole("switch").count(),0);
  await shot("once");
  await close();
  await open("research");
  assert.match(await detail.innerText(),/12 (小时|hours)/);
  await detail.locator(".schedule-last-error").waitFor();
  await shot("paused");
  await close();
  const enabled = lang==="zh"?"已启用":"Enabled";
  await menu.selectOption({label:enabled});
  await query.fill("简报");
  assert.equal(await list.locator("[data-schedule-id]").count(),1);
  await open("daily");
  assert.match(await detail.innerText(),/09:00/);
  assert.equal(await detail.locator("h2").innerText(),await dailyTitle.textContent());
  assert.equal(await detail.locator(".task-code").count(),0);
  await detail.locator(".card-history button").click();
  await detail.locator(".card-history summary").click();
  await detail.locator('[data-card-id="daily-card"]').waitFor();
  await shot("daily");
  await detail.locator(".schedule-delete").click();
  await page.locator(".schedule-delete-modal .secondary").click();
  assert.equal(await scheduled("daily").count(),1);
  if(width<768) await close();
  await top.getByText(lang==="zh"?"任务":"Tasks",{exact:true}).click();
  assert.equal(await menu.inputValue(),"doing");
  assert.equal(await query.inputValue(),"T-1000");
  if(width>=768){
    assert.equal(await row.getAttribute("aria-current"),"true");
    assert.equal(await detail.locator(".task-code").innerText(),"T-1000");
  }
  await shot("returned");
  await top.locator(".task-schedules").click();
  assert.equal(await menu.locator("option:checked").innerText(),enabled);
  assert.equal(await query.inputValue(),"简报");
  if(width<768) await open("daily");
  assert.match(await detail.innerText(),/09:00/);
  await detail.getByRole("switch").click();
  await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).schedules.find(s=>s.id==="schedule-daily").enabled===false);
  await detail.getByRole("switch",{checked:false}).click();
  await detail.getByRole("switch",{checked:true}).waitFor();
  await detail.getByRole("button",{name:/立即执行一次|Run now/}).click();
  await detail.locator(".schedule-status.running").waitFor();
  await detail.locator(".schedule-status.active").waitFor();
  await detail.getByRole("button",{name:/查看会话|View chat/}).click();
  await page.locator("#message-schedule-daily-reply").waitFor();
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
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain","--disable-background-networking","--disable-gpu"],
        env:{...process.env, SKIFF_WEB_URL:url, SKIFF_GATEWAY_URL:"http://127.0.0.1:1", SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const page = await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      await page.setViewportSize({width:1440,height:900});
      const [width,height] = await page.evaluate(()=>[innerWidth,innerHeight]);
      assert.deepEqual([width,height],[1440,900]);
      await audit(page,"electron","zh",theme,width,height);
    } finally { await app?.close(); profile.cleanup(); }
  }
})().catch(error=>{console.error(error);process.exitCode=1;})
  .finally(()=>writeFileSync(join(out,"metrics.json"), JSON.stringify(results,null,2)));
