// Loopback Preview only; run with NODE_PATH resolving playwright-core and a real Chrome installation.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join} = require("node:path");
const {chromium} = require("playwright-core");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:45892/";
const out = process.env.SKIFF_QA_DIR;
assert.equal(new URL(url).hostname, "127.0.0.1");
mkdirSync(out, {recursive: true});

async function audit(browser, width, height, theme, lang) {
  const prefix = `${width}-${lang}-${theme}`, zh = lang === "zh";
  const context = await browser.newContext({viewport:{width,height}, locale:zh?"zh-CN":"en-US", colorScheme:theme, reducedMotion:"reduce"});
  try {
    await context.route("**/*", route => new URL(route.request().url()).origin === new URL(url).origin ? route.continue() : route.abort());
    const page = await context.newPage(), errors = [];
    page.on("pageerror", error => errors.push(error.message));
    page.setDefaultTimeout(6500);
    await page.addInitScript(({theme,lang})=>{
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
    },{theme,lang});
    const button=(scope,name)=>scope.getByRole("button",{name,exact:true});
    const shot=async name=>{
      const clipped=await page.locator(".task-code, .task-toolbar, .tasks-top, .macro-row").evaluateAll(nodes=>nodes.filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className));
      assert.deepEqual(clipped,[],prefix);
      if(name==="open" || name==="history-detail") await page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
    };
    await page.goto(url);
    await page.locator(`html[data-theme=${theme}] [data-auth-state=signed-in]`).waitFor();
    await openTasks(page,lang);
    const drawer=page.locator("dialog.drawer-wide .task-detail"), global=page.locator(".workspace-tasks");
    const card=(scope,n)=>scope.locator(`[data-task-code="T-00${n}"]`);
    const start=zh?"开始执行":"Start task", cancel=zh?"取消任务":"Cancel task";
    await card(global,6).locator(".task-more").click();
    await button(page.locator(".task-action-menu"),start).click();
    await global.locator('[data-task-code="T-006"][data-status="doing"]').waitFor();
    await shot("open");
    const filter = async (key,label) => {
      const menu = global.locator(".task-filter-menu select");
      if (await menu.isVisible()) await menu.selectOption(key);
      else await button(global,label).click();
    };
    await filter("planned",zh?"待规划":"Backlog");
    const search=global.locator("input[type=search]");
    await search.fill("t-007");
    assert.equal(await global.locator(".task-code").count(),1);
    await card(global,7).locator(".task-more").click();
    const menu=page.locator(".task-action-menu");
    await menu.waitFor();
    const bounds=await menu.boundingBox();
    assert(bounds && bounds.x>=0 && bounds.y>=0 && bounds.x+bounds.width<=width+1 && bounds.y+bounds.height<=height+1);
    await shot("planned");
    await button(menu,cancel).click();
    await button(page.locator("dialog.modal[open]"),cancel).click();
    await card(global,7).waitFor({state:"hidden"});
    await page.waitForFunction(()=>JSON.parse(localStorage.getItem("skiff.preview.v2"))?.task_history.some(t=>t.code==="T-007"&&t.status==="canceled"));
    await filter("canceled",zh?"已取消":"Canceled");
    await card(global,7).waitFor();
    await shot("history");
    await page.keyboard.press(process.platform==="darwin"?"Meta+k":"Control+k");
    const dialog=page.getByRole("dialog",{name:zh?"全局搜索":"Global search",exact:true});
    await dialog.getByRole("combobox",{name:zh?"搜索工作台":"Search workspace"}).fill("t-007");
    await dialog.locator("[data-search-hit]").filter({hasText:"T-007"}).first().click();
    await drawer.waitFor();
    assert.equal(await drawer.getAttribute("data-status"),"canceled");
    assert.equal(await drawer.locator(".task-code").innerText(),"T-007");
    await shot("history-detail");
    await button(drawer,zh?"关闭":"Close").click();
    await dialog.waitFor();
    assert.equal(await dialog.getByRole("combobox").inputValue(),"t-007");
    await page.keyboard.press("Escape");
    await search.clear();
    await filter("active",zh?"未完成":"Open");
    await button(page.locator(".tasks-top"),zh?"新建任务":"New task").click();
    const modal=page.locator("dialog.modal[open]");
    await modal.locator("input").fill(zh?"检查历史记录":"Review history");
    await button(modal,zh?"创建":"Create").click();
    await global.locator('[data-task-code="T-011"][data-status="planned"]').waitFor();
    assert.deepEqual(errors,[]);
    console.log("PASS",prefix);
  } finally { await context.close(); }
}

(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix([[1366,900],[390,844]], ["light","dark"], ["zh","en"]);
  const browser=await chromium.launch({channel:"chrome",headless:true});
  try {
    console.log("Chrome",browser.version());
    for (const [width,height,theme,lang] of cases)
      await audit(browser,width,height,theme,lang);
  } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
