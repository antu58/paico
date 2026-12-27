// Real Chrome / Electron, isolated localhost Preview. Build Preview first;
// serve it on loopback and run with NODE_PATH resolving playwright.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join,resolve}=require("node:path");
const {chromium,_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:45363/";
const out=process.env.SKIFF_QA_DIR;
assert.equal(new URL(url).hostname,"127.0.0.1");
mkdirSync(out,{recursive:true});
const results=[];
async function audit(page,platform,theme,lang,width,height){
  const t=(zh,en)=>lang==="zh"?zh:en,prefix=`${platform}-${theme}-${lang}-${width}`;
  const errors=[];page.on("pageerror",e=>errors.push(e.message));
  await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
  await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);localStorage.removeItem("skiff.preview.v2");},{theme,lang});
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await page.locator(`html[data-theme=${theme}]`).waitFor();
  assert.deepEqual(await page.evaluate(()=>[innerWidth,innerHeight]),[width,height]);
  await openTasks(page,lang);
  const list=page.locator(".workspace-tasks"),card=(scope,id)=>scope.locator(`[data-task-id="${id}"]`);
  const filter=async(key,name)=>{
    const select=list.locator(".task-filter-menu select");
    if(await select.isVisible()) await select.selectOption(key);
    else await list.getByRole("button",{name,exact:true}).click();
  };
  const menu=async(scope,id)=>{
    await card(scope,id).locator(".task-more").click();
    const actions=page.locator(".task-action-menu");await actions.waitFor();
    const b=await actions.boundingBox();assert.ok(b&&b.x>=0&&b.y>=0&&b.x+b.width<=width+1&&b.y+b.height<=height+1);
    await actions.locator("button").first().click({trial:true});
    return actions;
  };
  const reopen=actions=>actions.getByRole("button",{name:t("重新打开","Reopen"),exact:true});
  const status=async(scope,id,want)=>{
    await scope.locator(`[data-task-id="${id}"][data-status="${want}"]`).waitFor();
    assert.equal(await card(scope,id).count(),1);
  };
  const shot=name=>page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
  const done="task-preview-history",canceled="task-preview-release";
  assert.equal(await card(list,done).count(),0);
  await filter("done",t("已完成","Done"));
  await status(list,done,"done");
  let actions=await menu(list,done);assert.equal(await actions.locator("button").count(),2);
  await shot("01-done-menu");
  await reopen(actions).click();
  await card(list,done).waitFor({state:"hidden"});
  await filter("active",t("未完成","Open"));
  await status(list,done,"doing");
  await page.reload();await openTasks(page,lang);
  await status(list,done,"doing");
  actions=await menu(list,canceled);assert.equal(await actions.locator("button").count(),4);assert.equal(await reopen(actions).count(),0);
  await actions.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await page.locator("dialog.modal[open]").getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await card(list,canceled).waitFor({state:"hidden"});
  await page.locator(".toast .toast-close").first().click();
  await filter("canceled",t("已取消","Canceled"));
  await status(list,canceled,"canceled");
  async function details() {
    await card(list,canceled).locator(".structured-task-link").click();
    const content=await page.locator(".task-detail").evaluate(el=>[el.querySelector("p")?.textContent,el.querySelector(".task-timeline")?.textContent]);
    await page.locator(".task-detail header .icon-button").last().click();
    return content;
  }
  const previous=await details();
  actions=await menu(list,canceled);assert.equal(await actions.locator("button").count(),2);
  await reopen(actions).click();
  await card(list,canceled).waitFor({state:"hidden"});
  await filter("active",t("未完成","Open"));
  await status(list,canceled,"doing");
  assert.deepEqual(await details(),previous);
  await card(list,canceled).scrollIntoViewIfNeeded();
  await shot("03-reopened");
  await status(list,done,"doing");
  const state=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
  assert.deepEqual(state.task_history,[]);
  for(const id of [done,canceled]) assert.equal(state.tasks.find(task=>task.id===id).epoch,2);
  assert.equal(state.workers.find(w=>w.worker_id==="worker-stage2").status,"running");
  assert.deepEqual(errors,[]);
  results.push({platform,theme,lang,width,height,ok:true});console.log("PASS",prefix);
}
(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases=selectMatrix([["chrome",1440],["chrome",390],["electron",1440]], ["light","dark"], ["zh","en"]);
  const web=cases.filter(([target])=>target==="chrome");
  const browser=web.length?await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH,headless:true}):null;
  try{
    for(const [,width,theme,lang] of web){
      const height=width===390?844:900;
      const context=await browser.newContext({viewport:{width,height},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,reducedMotion:"reduce"});
      try{
        const page=await context.newPage();
        await page.goto(url);
        await audit(page,"chrome",theme,lang,width,height);
      }finally{await context.close();}
    }
  }finally{await browser?.close();}
  for(const [target,,theme,lang] of cases){
    if(target!=="electron")continue;
    const profile=resolveDesktopTestUserData();let app;
    try{
      app=await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},timeout:30000});
      await assertDesktopUserData(app,profile.userData);
      const page=await app.firstWindow();await page.locator("[data-auth-state=signed-in]").waitFor();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      if(await page.evaluate(()=>innerWidth!==1440||innerHeight!==900))await page.setViewportSize({width:1440,height:900});
      await page.waitForFunction(()=>innerWidth===1440&&innerHeight===900);
      await audit(page,"electron",theme,lang,1440,900);
    }finally{await app?.close();profile.cleanup();}
  }
})().catch(e=>{console.error(e);process.exitCode=1;}).finally(()=>writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2)));
