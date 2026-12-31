// Run against an isolated preview with Playwright on NODE_PATH.
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join, resolve } = require("node:path");
const {openTasks} = require("../../shared/task-navigation.cjs");
const { chromium, _electron } = require("playwright");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.equal(new URL(url).hostname, "127.0.0.1");
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, {recursive:true});

async function audit(page, platform, theme) {
  const phone = platform === "mobile" || platform === "compact";
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const shot = async scene => {
    const path = join(out, [platform, scene, theme].join("-")+".png");
    await page.mouse.move(1, 1);
    await page.evaluate(() => document.fonts.ready);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    await page.screenshot({path, animations:"disabled"});
  };
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  await page.evaluate(theme=>{
    localStorage.setItem("skiff.theme", theme);
    localStorage.setItem("skiff.language","zh");
    const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const personal = {id:"personal",code:"T-011",bot_id:"",session_id:"",version:1,epoch:1,title:"确认本周会议安排",description:"",summary:"",status:"needs-you",
      created_at:new Date().toISOString(),updated_at:new Date().toISOString(),activities:[]};
    state.tasks.unshift(personal);
    const chat=state.sessions.find(s=>s.session_id==="session-workspace-stage2");
    const task=state.tasks.find(t=>t.id==="task-preview-release");
    const msg={role:"assistant",message_id:"review-run",created_at:task.created_at,content:"正在核对导航布局和深浅主题。"};
    chat.messages.splice(1,0,msg);
    task.activities[0].message_id=msg.message_id;
    task.activities.unshift({...task.activities[0],id:"first-pass",status:"failed",channel_status:"returned",
      summary:"NO-GO：未找到源码",action_title:"首轮布局检查"});
    task.activities.push({...task.activities[0],id:"lost",status:"failed",channel_status:"disconnected",bot_id:null,session_id:null});
    state.task_history.push({...personal,id:"canceled",code:"T-012",title:"整理旧版发布说明",status:"canceled",closed_at:personal.created_at});
    state.task_code_next = 13;
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  },theme);
  await page.reload();
  await page.locator("html[data-theme="+theme+"] [data-auth-state=signed-in]").waitFor();
  const nav = page.locator(phone?".mobile-nav":".rail");
  const button = (scope,name) => scope.getByRole("button",{name,exact:true});
  if(platform==="compact"){
    await page.evaluate(()=>{
      const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
      state.tasks=[];state.task_history=[];
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
      localStorage.setItem("skiff.language","en");
    });
    await page.setViewportSize({width:320,height:568});
    await page.reload();
    await button(nav,"Me").click();
    await page.addStyleTag({content:".profile-item { font-size: 19px }"});
    const entry=button(page.locator(".profile-page"),"Tasks");
    assert.equal(await entry.innerText(),"Tasks");
    assert(await nav.locator("button").evaluateAll(items=>items.every(el=>el.clientWidth>=44&&el.clientHeight>=44&&el.scrollWidth<=el.clientWidth)));
    await entry.click();
    await page.locator(".tasks-page .river-empty").waitFor();
    await shot("empty-en");
    await button(page.locator(".tasks-top"),"Back to Me").click();
    await entry.waitFor();
    await page.setViewportSize({width:844,height:225});
    const bell=page.locator(".rail-bottom .notification-trigger");
    const last=page.locator(".rail-button").last();
    await last.focus();
    const bounds=await last.boundingBox();
    assert(bounds.y>=0 && bounds.y+bounds.height<=(await bell.boundingBox()).y,"Rail shortcut clipped by pinned bell");
    await page.keyboard.press("Tab");
    assert(await bell.evaluate(el=>el===document.activeElement));
    await page.keyboard.press("Tab");
    await page.locator(".account-button:focus").waitFor();
    assert(await page.locator(".account-button").evaluate(el=>el.getBoundingClientRect().bottom<=innerHeight));
    await bell.click();
    await page.locator(".notification-center").waitFor();
    await page.setViewportSize({width:320,height:568});
    await page.locator(".notification-page").waitFor();
    assert.equal(await nav.locator("[aria-current]").innerText(),"Notifications");
    assert.equal(await page.locator(".notification-center").count(),0);
    await shot("notifications-en");
    assert.deepEqual(errors,[]);
    console.log("PASS",platform,theme);
    return;
  }
  if (phone) {
    assert.deepEqual(await nav.locator("button").allTextContents(),["对话","设备","通知","我的"]);
    await button(nav,"我的").click();
    const row = button(page.locator(".profile-page"),"任务");
    assert.deepEqual(await row.evaluate(el=>Array.from(el.parentElement.children, item=>item.getAttribute("aria-label") || item.textContent)),["任务","技能","MCP 服务"]);
    await shot("me");
    assert.equal((await row.boundingBox()).height,48);
    assert.match(await row.innerText(),/待你处理/);
    assert(await row.evaluate(el=>{
      const hint=el.querySelector("span").getBoundingClientRect(), arrow=el.lastElementChild.getBoundingClientRect();
      return arrow.left-hint.right<=16 && arrow.left>=hint.right;
    }));
    await row.click();
    assert.equal(await nav.locator("[aria-current]").innerText(),"我的");
  } else {
    await button(nav,"任务").press("Enter");
    assert.equal(await nav.locator(".rail-button.active").getAttribute("aria-label"),"任务");
  }
  const list = page.locator(".workspace-tasks");
  await list.locator('[data-task-id="personal"]').waitFor();
  const groups = list.locator(".task-group > .task-label");
  assert.deepEqual(await groups.evaluateAll(labels=>labels.map(el=>el.firstChild.textContent)),["待你处理","进行中","待办","待规划"]);
  assert.ok(await groups.evaluateAll(labels=>labels.every(el=>Number(el.querySelector("small").textContent)===el.nextElementSibling.children.length)));
  assert.equal(await list.locator('[data-status="blocked"].structured-task').count(),1);
  const review=list.locator('ul[aria-label="待你处理"] .structured-task');
  assert.deepEqual(await review.evaluateAll(items=>items.map(item=>item.dataset.taskId).sort()),["task-preview-cleanup","task-preview-config"]);
  await list.locator('[data-task-id="personal"] .structured-task-link').click();
  await page.locator(".task-detail").waitFor();
  if(phone){
    assert.equal(await page.locator(".tasks-top button").first().isVisible(),false);
    await page.setViewportSize({width:900,height:320});
    await page.locator('.rail-button.active[aria-label="任务"]').waitFor();
    assert.equal(await page.locator(".task-detail").count(),1);
    await page.setViewportSize({width:390,height:844});
    await button(nav,"我的").waitFor();
    assert.equal(await page.locator(".task-detail").count(),1);
  }
  await button(page.locator(".task-detail"),"关闭").click();
  if(phone){
    await button(page.locator(".tasks-top"),"返回我的").click();
    await button(page.locator(".profile-page"),"任务").click();
  }
  const row=list.locator('[data-task-id="task-preview-release"]');
  assert.equal(await row.locator(".task-timeline,p").count(),0);
  await row.locator(".structured-task-link").click();
  const timeline=page.locator(".task-timeline");
  await timeline.locator('li[data-tone="success"]').getByText(/首轮布局检查/).waitFor();
  await timeline.locator('li[data-tone="error"]').getByText(/连接中断/).waitFor();
  assert.doesNotMatch(await timeline.innerText(),/已完成|失败|NO-GO|检查执行工具状态|未找到源码/);
  assert.equal(await timeline.locator("li:first-child button").count(),0);
  const origin=timeline.locator("button").nth(1);
  assert.equal(await timeline.getByText(/查看对话|View chat/).count(),0);
  assert.ok(await origin.evaluate(row=>row.clientWidth===row.parentElement.clientWidth && row.clientHeight>=44));
  await shot("timeline");
  const time=origin.locator("time");
  const x=(await time.boundingBox()).x;
  await origin.hover();
  assert.equal((await time.boundingBox()).x,x);
  await timeline.locator("button").first().focus();
  await page.keyboard.press("Tab");
  assert.ok(await origin.evaluate(row=>row.matches(":focus-visible")));
  assert.equal((await time.boundingBox()).x,x);
  await page.keyboard.press("Enter");
  await page.locator("#message-review-run").waitFor();
  await page.locator(".runtime-tabs [data-kind=device]").click();
  const linked=page.locator("dialog.working-devices .runtime-title").filter({hasText:"研发 Mac"});
  await linked.waitFor();
  await linked.click();
  await timeline.waitFor();
  await origin.locator(".timeline-action").click();
  await page.locator("#message-review-run.search-message-highlight").waitFor();
  assert.equal(await page.locator(".task-detail").count(),0);
  await openTasks(page,"zh","click",phone?".task-detail":".workspace-tasks");
  if(phone)await button(page.locator(".task-detail"),"关闭").click();
  const filter = async label => {
    const menu = list.locator(".task-filter-menu select");
    if (await menu.isVisible()) await menu.selectOption({label});
    else await button(list,label).click();
  };
  for (const [scene,label] of [["doing","进行中"],["todo","待办"],["planned","待规划"],["done","已完成"],["canceled","已取消"]]) {
    await filter(label);
    await list.locator(".structured-task").first().waitFor();
    assert.ok(await list.locator(".structured-task").evaluateAll((rows,key)=>rows.every(row=>row.dataset.status===key ||
      key==="doing" && ["blocked","needs-you"].includes(row.dataset.status)),scene));
  }
  await button(page.locator(".tasks-top"),"新建任务").click();
  const form = page.locator("dialog.modal");
  await form.locator("input").fill("核对周报");
  await form.locator("select").first().selectOption("todo");
  assert.equal(await form.locator("select").count(),1);
  await shot("create");
  await button(form,"创建").click();
  await filter("待办");
  await list.locator(".structured-task").filter({hasText:"核对周报"}).locator(".task-code").waitFor();
  if(phone) await button(nav,"我的").click();
  else await button(nav,"对话").click();
  assert.equal(await page.locator(".structured-task,.task-view-switch").count(),0);
  assert.deepEqual(errors,[]);
  console.log("PASS",platform,theme);
}

(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases=selectMatrix(["chrome","mobile","compact","electron"],["light","dark"]);
  const web=cases.filter(([name])=>name!=="electron");
  const browser=web.length?await chromium.launch({channel:"chrome"}):null;
  try {
    for (const [name,theme] of web) {
      const viewport=name==="chrome"?{width:1440,height:900}:{width:390,height:844};
      const page=await browser.newPage({viewport,colorScheme:theme,reducedMotion:"reduce"});
      try { await page.goto(url); await audit(page,name,theme); } finally { await page.close(); }
    }
  } finally { await browser?.close(); }
  for (const [name,theme] of cases) {
    if(name!=="electron")continue;
    const profile = resolveDesktopTestUserData();
    let app;
    try {
      app = await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain","--disable-gpu"],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const page = await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      if (await page.evaluate(()=>innerWidth!==1440||innerHeight!==900)) await page.setViewportSize({width:1440,height:900});
      await page.waitForFunction(()=>innerWidth===1440&&innerHeight===900);
      await audit(page,"electron",theme);
    } finally { await app?.close(); profile.cleanup(); }
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
