// Real Chrome and Electron, isolated local Preview only.
// VITE_MODE=preview build; serve the build over loopback; run with NODE_PATH resolving playwright.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join,resolve}=require("node:path");
const {chromium,_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:45361/";
const out=process.env.SKIFF_QA_DIR;
assert.equal(new URL(url).hostname,"127.0.0.1");
mkdirSync(out,{recursive:true});
const results=[];
async function audit(page,platform,theme,lang,width=1440,height=900){
  const t=(zh,en)=>lang==="zh"?zh:en,prefix=`${platform}-${theme}-${lang}-${width}`;
  page.setDefaultTimeout(8000);
  const errors=[];page.on("pageerror",e=>errors.push(e.message));
  await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
  await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);localStorage.removeItem("skiff.preview.v2");},{theme,lang});
  await page.reload();await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.locator(`html[data-theme="${theme}"]`).waitFor();
  assert.deepEqual(await page.evaluate(()=>[innerWidth,innerHeight]),[width,height]);
  const shot=async(name)=>{await page.mouse.move(2,2);await page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});};
  const bounds=async(locator)=>{
    const b=await locator.boundingBox();assert.ok(b&&b.x>=-1&&b.y>=-1&&b.x+b.width<=width+1&&b.y+b.height<=height+1,`${prefix} out of bounds ${JSON.stringify(b)}`);
  };
  await openTasks(page,lang);
  const drawer=page.locator(".workspace-tasks"),modal=page.locator("dialog.modal[open]");
  const filter=key=>drawer.locator(key==="active"?".task-filters button[aria-pressed]:not([data-status])":".task-filters button[data-status="+key+"]").click();
  const card=(scope,id)=>scope.locator(`[data-task-id="${id}"]`);
  const menu=async(scope,id)=>{await card(scope,id).locator(".task-more").click();const menu=page.locator(".task-action-menu");await menu.waitFor();await bounds(menu);return menu;};
  await drawer.waitFor();
  assert.equal(await drawer.locator(".task-timeline").count(),0);
  let actions=await menu(drawer,"task-preview-release");
  await actions.getByRole("button",{name:t("编辑标题/摘要","Edit title / summary"),exact:true}).click();
  await bounds(modal);await shot("03-task-edit");
  await modal.locator("input").fill(t("发布前视觉验收","Release visual review"));
  await modal.locator("textarea").first().fill(t("主要页面已检查，等待最终确认。","Main screens reviewed; final approval pending."));
  await modal.getByRole("button",{name:t("保存","Save"),exact:true}).click();
  await card(drawer,"task-preview-release").getByText(t("发布前视觉验收","Release visual review"),{exact:true}).waitFor();
  assert.equal(await drawer.locator("[data-task-id]").count(),7);
  assert.ok(!(await card(drawer,"task-preview-release").innerText()).includes(t("研发 Mac","Dev Mac")));
  await page.locator(".toast .toast-close").first().click();
  actions=await menu(drawer,"task-preview-docs");
  await actions.getByRole("button",{name:t("标记完成","Mark complete"),exact:true}).click();
  await card(drawer,"task-preview-docs").waitFor({state:"hidden"});
  await page.locator(".toast .toast-close").first().click();
  await filter("done");
  await card(drawer,"task-preview-docs").waitFor();
  await filter("active");
  actions=await menu(drawer,"task-preview-release");
  await actions.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await bounds(modal);
  await modal.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  const toast=page.locator(".toast").filter({hasText:t("设备仍在执行","Device runs continue")});await toast.waitFor();await bounds(toast);
  assert.ok(await toast.evaluate(el=>{const r=el.getBoundingClientRect();const top=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);return el.contains(top)||el.matches(":popover-open");}));
  await shot("08-canceled-running");
  await toast.locator(".toast-close").click();
  await filter("canceled");
  await drawer.locator('[data-task-id="task-preview-release"][data-status="canceled"]').waitFor();
  assert.equal(await card(drawer,"task-preview-release").getAttribute("data-status"),"canceled");
  await card(drawer,"task-preview-release").locator(".structured-task-link").click();
  const detail=page.locator(".task-detail");
  await detail.getByText(t("研发 Mac","Dev Mac"),{exact:false}).first().waitFor();
  await detail.locator("header .icon-button").last().click();
  await filter("active");
  await card(drawer,"task-preview-config").locator(".structured-task-link").click();
  await page.locator(".task-timeline button").first().click();
  const question=page.locator(".workspace-action-card");
  await question.waitFor();assert.equal(await question.locator(".worker-decision-node").count(),0);
  assert.ok((await question.innerText()).includes(t("研究员、负责人","Researcher, Lead")));
  await question.getByRole("button",{name:t("确认","Confirm"),exact:true}).click();
  await question.getByText(t("已确认","Confirmed"),{exact:true}).waitFor();
  const cleanup=page.locator(".context-sidebar .session-row").filter({hasText:t("技能清理","Skill cleanup")});
  await cleanup.click();
  await question.getByRole("button",{name:t("取消","Cancel"),exact:true}).waitFor();
  await question.getByRole("button",{name:t("取消","Cancel"),exact:true}).click();
  await question.getByText(t("已取消","Canceled"),{exact:true}).waitFor();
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
        if(width===1440){
          await audit(page,"chrome",theme,lang);
          continue;
        }
        await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});await page.reload();
        await openTasks(page,lang);
        await page.locator(".structured-task").first().waitFor();
        await page.screenshot({path:join(out,`chrome-${theme}-${lang}-390-list.png`),animations:"disabled"});
        await page.locator(".structured-task-link").first().click();await page.locator(".task-detail").waitFor();
        await page.screenshot({path:join(out,`chrome-${theme}-${lang}-390-detail.png`),animations:"disabled"});
        results.push({platform:"chrome",theme,lang,width:390,height:844,ok:true});
      }finally{await context.close();}
    }
  }finally{await browser?.close();}
  for(const [target,,theme,lang] of cases){
    if(target!=="electron")continue;
    const profile=resolveDesktopTestUserData();let app;
    try{
      app=await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:45362",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},timeout:30000});
      await assertDesktopUserData(app,profile.userData);
      const page=await app.firstWindow();await page.locator('[data-auth-state="signed-in"]').waitFor();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      // macOS may clamp the native window to a smaller work area. The real
      // Electron renderer still captures the requested CSS viewport via CDP.
      if(await page.evaluate(()=>innerWidth!==1440||innerHeight!==900))await page.setViewportSize({width:1440,height:900});
      await page.waitForFunction(()=>innerWidth===1440&&innerHeight===900);
      await audit(page,"electron",theme,lang);
    }finally{await app?.close();profile.cleanup();}
  }
})().catch(e=>{console.error(e);process.exitCode=1;}).finally(()=>writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2)));
