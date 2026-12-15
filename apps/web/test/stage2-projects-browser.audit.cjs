// Real Chrome and Electron, isolated local Preview only.
// VITE_MODE=preview build; serve the build over loopback; run with NODE_PATH resolving playwright.
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join,resolve}=require("node:path");
const {chromium,_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../desktop/test/auth-session-harness.cjs");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:45361/";
const out=process.env.SKIFF_QA_DIR||"/tmp/skiff-stage2-visual";
assert.equal(new URL(url).hostname,"127.0.0.1");
mkdirSync(out,{recursive:true});
const results=[];
async function audit(page,platform,theme,lang,width=1440,height=900){
  const t=(zh,en)=>lang==="zh"?zh:en,prefix=`${platform}-${theme}-${lang}-${width}`;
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
  const nav=async()=>{
    if(width<768) await page.locator(".mobile-nav button").last().click();
    await page.locator(width<768?".profile-page":".rail").getByRole("button",{name:t("项目","Projects"),exact:true}).click();
  };
  const grid=page.locator(".projects-grid"),drawer=page.locator(".project-drawer"),modal=page.locator("dialog.modal[open]");
  const card=(scope,id)=>scope.locator(`[data-task-id="${id}"]`);
  const menu=async(scope,id)=>{await card(scope,id).locator(".task-more").click();const menu=page.locator(".task-action-menu");await menu.waitFor();await bounds(menu);return menu;};
  const openWeb=()=>grid.getByRole("button",{name:"PaiCo Web",exact:true}).click();
  await nav();await grid.waitFor();
  assert.equal(await grid.locator("[data-task-id],.project-task-history").count(),0);
  assert.equal(await grid.locator(".project-activity-list").count(),0);
  await shot("01-grid");
  await openWeb();await drawer.waitFor();
  let actions=await menu(drawer,"task-preview-release");
  await shot("02-detail-menu");
  await actions.getByRole("button",{name:t("编辑标题/摘要","Edit title / summary"),exact:true}).click();
  await bounds(modal);await shot("03-task-edit");
  await modal.locator("input").fill(t("发布前视觉验收","Release visual review"));
  await modal.locator("textarea").first().fill(t("主要页面已检查，等待最终确认。","Main screens reviewed; final approval pending."));
  await modal.getByRole("button",{name:t("保存","Save"),exact:true}).click();
  await card(drawer,"task-preview-release").getByText(t("发布前视觉验收","Release visual review"),{exact:true}).waitFor();
  assert.equal(await drawer.locator("[data-task-id]").count(),4);
  assert.ok(!(await card(drawer,"task-preview-release").innerText()).includes(t("研发 Mac","Dev Mac")));
  await shot("04-detail");
  actions=await menu(drawer,"task-preview-docs");await shot("05-detail-menu");
  await actions.getByRole("button",{name:t("标记完成","Mark complete"),exact:true}).click();
  await card(drawer,"task-preview-docs").waitFor({state:"hidden"});
  await drawer.getByRole("button",{name:t("历史任务","Past tasks"),exact:true}).click();
  await card(drawer,"task-preview-docs").waitFor();await shot("06-history");
  actions=await menu(drawer,"task-preview-release");
  await actions.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await bounds(modal);await shot("07-cancel-confirm");
  await modal.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await drawer.locator('[data-task-id="task-preview-release"][data-status="canceled"]').waitFor();
  assert.equal(await card(drawer,"task-preview-release").getAttribute("data-status"),"canceled");
  const toast=page.locator(".toast").filter({hasText:t("设备仍在执行","Device runs continue")});await toast.waitFor();await bounds(toast);
  assert.ok(await toast.evaluate(el=>{const r=el.getBoundingClientRect();const top=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);return el.contains(top)||el.matches(":popover-open");}));
  await shot("08-canceled-running");
  await drawer.getByRole("button",{name:t("历史任务","Past tasks"),exact:true}).click();
  await drawer.getByRole("button",{name:t("资料","Details"),exact:true}).click();
  const device=drawer.locator(".project-device-row").first();await device.scrollIntoViewIfNeeded();
  assert.ok((await device.innerText()).includes(t("研发 Mac","Dev Mac")));
  await shot("09-device");
  await device.getByRole("button").click();await bounds(modal);await shot("10-device-edit");
  await modal.locator("input").fill(t("桌面回归验收","Desktop regression review"));
  await modal.getByRole("button",{name:t("保存","Save"),exact:true}).click();
  await device.getByText(t("桌面回归验收","Desktop regression review"),{exact:true}).waitFor();
  await device.getByRole("button").click();await modal.locator("input").fill("");
  await modal.getByRole("button",{name:t("保存","Save"),exact:true}).click();
  await device.getByText(t("桌面回归验收","Desktop regression review"),{exact:true}).waitFor({state:"hidden"});
  await drawer.getByRole("button",{name:t("任务","Tasks"),exact:true}).click();
  await card(drawer,"task-preview-config").locator(".structured-task-link").click();
  await page.locator(".task-timeline button").first().click();
  const question=page.locator(".workspace-action-card");
  await question.waitFor();assert.equal(await question.locator(".worker-decision-node").count(),0);
  assert.ok((await question.innerText()).includes(t("研究员、项目经理","Researcher, Project lead")));
  await shot("11-workspace-pending");
  await question.getByRole("button",{name:t("确认","Confirm"),exact:true}).click();
  await question.getByText(t("已确认","Confirmed"),{exact:true}).waitFor();
  await shot("12-workspace-confirmed");
  const cleanup=page.locator(".context-sidebar .session-row").filter({hasText:t("技能清理","Skill cleanup")});
  await cleanup.click();
  await question.getByRole("button",{name:t("取消","Cancel"),exact:true}).waitFor();
  await shot("13-workspace-delete");
  await question.getByRole("button",{name:t("取消","Cancel"),exact:true}).click();
  await question.getByText(t("已取消","Canceled"),{exact:true}).waitFor();await shot("14-workspace-canceled");
  assert.deepEqual(errors,[]);
  results.push({platform,theme,lang,width,height,ok:true});console.log("PASS",prefix);
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true});
  try{
    for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
      const context=await browser.newContext({viewport:{width:1440,height:900},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,reducedMotion:"reduce"});
      try {const page=await context.newPage();await page.goto(url);await audit(page,"chrome",theme,lang);}
      finally{await context.close();}
    }
    // Exercise narrow dialogs and card wrapping independently of desktop.
    for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
      const context=await browser.newContext({viewport:{width:390,height:844},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,reducedMotion:"reduce"});
      try{const page=await context.newPage();await page.goto(url);await page.evaluate(({theme,lang})=>{localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);},{theme,lang});await page.reload();
        await page.locator(".mobile-nav button").last().click();
        await page.locator(".profile-page").getByRole("button",{name:lang==="zh"?"项目":"Projects",exact:true}).click();
        await page.locator(".projects-grid .project-summary").first().waitFor();await page.screenshot({path:join(out,`chrome-${theme}-${lang}-390-grid.png`),animations:"disabled"});
        await page.locator(".project-card-open").filter({hasText:"PaiCo Web"}).click();await page.locator(".project-drawer").waitFor();
        await page.screenshot({path:join(out,`chrome-${theme}-${lang}-390-detail.png`),animations:"disabled"});
        results.push({platform:"chrome",theme,lang,width:390,height:844,ok:true});
      }finally{await context.close();}
    }
  }finally{await browser.close();}
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    const profile=resolveDesktopTestUserData();let app;
    try{
      app=await _electron.launch({executablePath:require("../../desktop/node_modules/electron"),args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+profile.userData,"--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:45362",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},timeout:30000});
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
