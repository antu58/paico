// Real Chrome and Electron renderer device rename regression.
// Start VITE_MODE=preview npm run dev -- --port 45231 in apps/web,
// build apps/desktop, and run with NODE_PATH resolving Playwright.
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:45231/";
const chromePath = process.env.CHROME_PATH;
mkdirSync(out,{recursive:true});

async function inside(page, locator) {
  const box=await locator.boundingBox();
  const {width,height}=await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
  assert.ok(box && box.x>=0 && box.y>=0 && box.x+box.width<=width+1 && box.y+box.height<=height+1,JSON.stringify({box,width,height}));
}
async function exact(locator, text) {
  await locator.waitFor();
  await locator.page().waitForFunction(({selector,text})=>document.querySelector(selector)?.textContent===text,{selector:".node-title-row h1",text});
}
async function audit(page, {theme,lang,width,desktop=false}) {
  const t=(zh,en)=>lang==="zh"?zh:en;
  const mobile=width===390;
  const name=`${desktop?"electron":"chrome"}-${theme}-${lang}-${width}`;
  const capture=async suffix=>{
    // Move the pointer off the quota cards after dismissing an overlay.
    await page.mouse.move(2,2);
    await page.screenshot({path:join(out,`${name}-${suffix}.png`),animations:"disabled"});
  };
  const errors=[];const onError=e=>errors.push(e.message);page.on("pageerror",onError);
  page.setDefaultTimeout(10_000);
  await page.evaluate(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.reload();
  await page.locator('[data-auth-state="signed-in"]').waitFor();
  await page.locator(`html[data-theme="${theme}"]`).waitFor();
  const nav=()=> (mobile?page.locator(".mobile-nav"):page.locator(".rail")).getByRole("button",{name:t("设备","Devices"),exact:true}).click();
  const list=()=>page.locator(".context-sidebar:visible");
  const showList=async()=>{
    if(mobile && !(await list().count()))await page.locator(".mobile-list-button").click();
    await list().waitFor();
  };
  const row=(label)=>list().locator(".device-node-card").filter({has:page.getByText(label,{exact:true})});
  const choose=async label=>{await showList();await row(label).click();};
  const heading=page.locator(".node-title-row h1");
  const more=page.locator(".node-title-row .node-more");
  const menu=page.locator(".node-menu");
  const openMenu=async()=>{await more.click();await menu.waitFor();await inside(page,menu);};
  const openRename=async()=>{await openMenu();await page.getByRole("button",{name:t("修改设备名称","Rename device"),exact:true}).click();const dialog=page.getByRole("dialog",{name:t("修改设备名称","Rename device")});await dialog.waitFor();await inside(page,dialog);return dialog;};
  const input=dialog=>dialog.getByRole("textbox",{name:t("设备名称","Device name")});
  const save=async dialog=>{await dialog.getByRole("button",{name:t("保存","Save"),exact:true}).click();await dialog.waitFor({state:"hidden"});};
  const checkName=async label=>{
    await exact(heading,label);
    await showList();await row(label).waitFor();
    if(mobile)await row(label).click();
  };

  await require("../../shared/browser.cjs").previewDevices(page);
  await nav();
  await showList();
  assert.equal(await list().getByRole("button",{name:/筛选|搜索|刷新|Filter|Search|Refresh/}).count(),0);
  assert.equal(await list().locator("input:not([type=file])").count(),0);
  assert.equal(await row(t("派派引擎","Pai Engine")).count(),0);
  const server="Linux Server",alias=t("构建机","Build machine");
  await choose(server);await exact(heading,server);
  const serverButton=await more.boundingBox();
  await openMenu();
  assert.deepEqual(await menu.locator("button").allTextContents(),[t("客户端更新","Client update"),t("修改设备名称","Rename device"),t("删除设备","Delete device")]);
  await menu.getByRole("button",{name:t("修改设备名称","Rename device")}).click();
  let dialog=page.getByRole("dialog",{name:t("修改设备名称","Rename device")});
  await dialog.waitFor();await inside(page,dialog);
  assert.equal(await input(dialog).inputValue(),"");
  assert.equal(await input(dialog).getAttribute("placeholder"),server);
  await input(dialog).fill("🧭".repeat(61));
  await dialog.getByRole("button",{name:t("保存","Save")}).click();
  assert.match(await dialog.getByRole("alert").innerText(),/60/);
  await input(dialog).fill("  "+alias+"  ");
  await capture("rename-dialog");
  await save(dialog);await checkName(alias);
  await page.getByText(t("这台设备已离线","This device is offline"), {exact:true}).waitFor();
  await capture("saved");
  dialog=await openRename();assert.equal(await input(dialog).inputValue(),alias);
  await input(dialog).fill("");await save(dialog);await checkName(server);
  assert.equal(await page.locator(".device-original-name").count(),0);

  // Another preview window changes the selected device. The subscription
  // must update both the heading and the selected list row without a click.
  for (const next of [alias, ""]) {
    await page.evaluate(value => {
      const key = "skiff.preview.v2";
      const state = JSON.parse(localStorage.getItem(key));
      state.nodes.find(n => n.node_id === "node-linux").alias = value;
      localStorage.setItem(key, JSON.stringify(state));
      window.dispatchEvent(new StorageEvent("storage", {key}));
    }, next);
    await checkName(next || server);
  }

  await choose(t("研发 Mac","Dev Mac"));
  assert.deepEqual(await page.locator(".device-original-name > span").allTextContents(),[t("原名称","Original name"),"MacBook Pro"]);
  const desktopButton=await more.boundingBox();
  assert.ok(serverButton&&desktopButton);
  assert.equal(serverButton.width,desktopButton.width);
  assert.ok(Math.abs(serverButton.x-desktopButton.x)<2,JSON.stringify({message:"Server and desktop buttons must align",serverButton,desktopButton}));
  await openMenu();
  const items=await menu.locator("button").allTextContents();
  assert.equal(items.at(-2),t("修改设备名称","Rename device"));
  assert.equal(items.at(-1),t("删除设备","Delete device"));
  assert.ok(await menu.locator(".node-menu-divider").count()>0);
  await page.keyboard.press("Escape");
  dialog=await openRename();await input(dialog).fill(t("开发电脑","Dev computer"));
  await save(dialog);await checkName(t("开发电脑","Dev computer"));
  dialog=await openRename();await input(dialog).fill("");await save(dialog);
  await checkName("MacBook Pro");

  // Offline server and both mobile devices are persistent; the ephemeral
  // browser must not expose a rename action at all.
  for(const label of ["Linux Server",t("iPhone · 随身","iPhone · Personal"),"Android"]){
    await choose(label);dialog=await openRename();
    await dialog.getByRole("button",{name:t("取消","Cancel"),exact:true}).click();
    await dialog.waitFor({state:"hidden"});
  }
  await showList();assert.equal(await row("Safari · iPad").count(),0);
  assert.deepEqual(errors,[]);
  page.off("pageerror",onError);
  console.log("PASS "+name);
}

(async()=>{
  const {selectMatrix}=require("../../shared/browser.cjs");
  const cases=selectMatrix([["chrome",1440],["chrome",390],["electron",1280],["electron",960]], ["light","dark"], ["zh","en"]);
  const web=cases.filter(([target])=>target==="chrome");
  const browser=web.length?await chromium.launch({channel:"chrome",executablePath:chromePath,headless:true}):null;
  try{
    for(const [,width,theme,lang] of web){
      const context=await browser.newContext({viewport:{width,height:width===390?844:900},colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US",hasTouch:width===390,reducedMotion:"reduce"});
      try {const page=await context.newPage();await page.goto(url);await audit(page,{theme,lang,width});}
      finally {await context.close();}
    }
  }finally{await browser?.close();}
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    const selected=cases.filter(([target,,t,l])=>target==="electron"&&t===theme&&l===lang);
    if(!selected.length)continue;
    const {userData:profile,cleanup}=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({
        executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile,"--disable-gpu"],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:45232",SKIFF_RUNNER_BINARY:join(profile,"no-runner")},
        timeout:30_000
      });
      await assertDesktopUserData(app,profile);
      const page=await app.firstWindow();
      await page.locator('[data-auth-state="signed-in"]').waitFor();
      for(const [,width] of selected){
        await app.evaluate(({BrowserWindow},width)=>BrowserWindow.getAllWindows()[0].setSize(width,840),width);
        // Each matrix cell starts from a fresh preview fixture, not a real account.
        await page.evaluate(()=>localStorage.removeItem("skiff.preview.v2"));
        await audit(page,{theme,lang,width,desktop:true});
      }
    }finally {await app?.close();cleanup();}
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
