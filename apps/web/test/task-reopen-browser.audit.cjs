// Real Chrome / Electron, isolated localhost Preview. Build Preview first;
// serve it on loopback and run with NODE_PATH resolving playwright.
const assert=require("node:assert/strict");
const {mkdirSync,writeFileSync}=require("node:fs");
const {join,resolve}=require("node:path");
const {chromium,_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../desktop/test/auth-session-harness.cjs");
const url=process.env.SKIFF_QA_URL||"http://127.0.0.1:45363/";
const out=process.env.SKIFF_QA_DIR||"/tmp/skiff-task-reopen-visual";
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
  if(width<768) await page.locator(".mobile-nav button").last().click();
  await page.locator(width<768?".profile-page":".rail").getByRole("button",{name:t("项目","Projects"),exact:true}).click();
  const grid=page.locator(".projects-grid"),project=grid.locator(".project-card").filter({has:page.getByRole("button",{name:"PaiCo Web",exact:true})});
  const drawer=page.locator(".project-drawer"),card=(scope,id)=>scope.locator(`[data-task-id="${id}"]`);
  const history=scope=>scope.getByRole("button",{name:t("历史任务","Past tasks"),exact:true});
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
  assert.equal(await history(project).count(),0);
  await project.click();
  await history(drawer).click();
  await status(drawer,done,"done");
  let actions=await menu(drawer,done);assert.equal(await actions.locator("button").count(),1);
  await shot("01-done-menu");
  await reopen(actions).click();
  await status(drawer,done,"doing");
  await drawer.locator(".project-drawer-meta > button:last-child").click();
  await project.getByRole("button",{name:"PaiCo Web",exact:true}).click();
  await drawer.waitFor();
  await status(drawer,done,"doing");
  // Active tasks also support changing their project.
  actions=await menu(drawer,canceled);assert.equal(await actions.locator("button").count(),4);assert.equal(await reopen(actions).count(),0);
  await actions.getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await page.locator("dialog.modal[open]").getByRole("button",{name:t("取消任务","Cancel task"),exact:true}).click();
  await card(drawer,canceled).waitFor({state:"hidden"});
  await history(drawer).click();
  await status(drawer,canceled,"canceled");
  async function details() {
    await card(drawer,canceled).locator(".structured-task-link").click();
    const content=await page.locator(".task-detail").evaluate(el=>[el.querySelector("p")?.textContent,el.querySelector(".task-timeline")?.textContent]);
    await page.locator(".task-detail header .icon-button").last().click();
    return content;
  }
  const previous=await details();
  actions=await menu(drawer,canceled);assert.equal(await actions.locator("button").count(),1);
  await shot("02-canceled-menu");
  await reopen(actions).click();
  await status(drawer,canceled,"doing");
  assert.deepEqual(await details(),previous);
  await card(drawer,canceled).scrollIntoViewIfNeeded();
  await shot("03-reopened");
  assert.equal(await card(project,canceled).count(),0);
  assert.ok((await project.locator(".project-summary").innerText()).includes(t("进行中","In Progress")));
  assert.deepEqual(errors,[]);
  results.push({platform,theme,lang,width,height,ok:true});console.log("PASS",prefix);
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true});
  try{
    for(const [width,height] of [[1440,900],[390,844]])for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
      const context=await browser.newContext({viewport:{width,height},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,reducedMotion:"reduce"});
      try{const page=await context.newPage();await page.goto(url);await audit(page,"chrome",theme,lang,width,height);}
      finally{await context.close();}
    }
  }finally{await browser.close();}
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    const profile=resolveDesktopTestUserData();let app;
    try{
      app=await _electron.launch({executablePath:require("../../desktop/node_modules/electron"),args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+profile.userData,"--disable-gpu"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},timeout:30000});
      await assertDesktopUserData(app,profile.userData);
      const page=await app.firstWindow();await page.locator("[data-auth-state=signed-in]").waitFor();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(1440,900));
      if(await page.evaluate(()=>innerWidth!==1440||innerHeight!==900))await page.setViewportSize({width:1440,height:900});
      await page.waitForFunction(()=>innerWidth===1440&&innerHeight===900);
      await audit(page,"electron",theme,lang,1440,900);
    }finally{await app?.close();profile.cleanup();}
  }
})().catch(e=>{console.error(e);process.exitCode=1;}).finally(()=>writeFileSync(join(out,"results.json"),JSON.stringify(results,null,2)));
