// Real Chrome and real Electron; start VITE_MODE=preview vite dev with an
// isolated loopback URL and build apps/desktop. NODE_PATH must resolve Playwright.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { resolveDesktopTestUserData, assertDesktopUserData } = require("../../desktop/test/auth-session-harness.cjs");
const electronPath = require("../../desktop/node_modules/electron");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:38132/";
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-chat-queue-stage2-evidence/web";
mkdirSync(out, { recursive: true });
async function prepare(page, theme, lang) {
  page.setDefaultTimeout(15000);
  // Electron serves the renderer on its own trusted private loopback origin.
  // Navigating directly to Vite would be rejected by its navigation guard.
  if(!await page.evaluate(()=>Boolean(window.skiffDesktop)).catch(()=>false))await page.goto(url);
  await page.locator('[data-auth-state=signed-in]').waitFor();
  await page.evaluate(async ({theme,lang}) => {
    const {previewSeed}=await import("/src/api/seed.ts");
    const state=previewSeed(lang), stamp=new Date().toISOString(), zh=lang==="zh";
    state.sessions=[{session_id:"qa-queue",bot_id:"bot-secretary",title:zh?"发布准备":"Release preparation",status:"running",active_turn_id:null,
      updated_at:stamp,last_message_at:stamp,last_message_preview:"",has_unread:false,unread_count:0,needs_you:false,
      messages:[],worker_ids:["worker-web"]}];
    state.workers=state.workers.filter(w=>w.worker_id==="worker-web").map(w=>({...w,bot_id:"bot-secretary",title:zh?"准备发布资料":"Prepare release materials",detail:zh?"正在整理交付物":"Organizing deliverables"}));
    state.collaborations=[];state.items=[];state.schedules=[];state.notifications=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.reload();
  await page.locator('.bot-workspace[data-session-id=qa-queue]').waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
}
async function flow(page,theme,lang,prefix) {
  const errors=[];page.on("pageerror", e=>errors.push(e.message));
  const zh=lang==="zh", t=(a,b)=>zh?a:b;
  const input=page.locator(".composer textarea");
  const bar=page.locator(".composer-bar");
  const stop=()=>bar.getByRole("button",{name:t("停止生成","Stop"),exact:true});
  const interrupt=()=>bar.getByRole("button",{name:t("打断并发送","Interrupt"),exact:true});
  const send=()=>bar.getByRole("button",{name:t("发送消息","Send message"),exact:true});
  const queued=text=>page.locator('[data-message-status=queued]').filter({hasText:text});
  const live=page.locator("[data-live-stream=true]");
  const stopped=page.locator(".stopped-turn");
  const task=page.locator(".running-bookmark");
  const snap=async(name)=>{await page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});};
  const inside=async(locator)=>{
    const box=await locator.boundingBox(),viewport=await page.evaluate(()=>({w:innerWidth,h:innerHeight}));
    assert.ok(box&&box.x>=-1&&box.y>=-1&&box.x+box.width<=viewport.w+1&&box.y+box.height<=viewport.h+1,JSON.stringify({box,viewport}));
  };
  const current=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s=>s.session_id==="qa-queue"));
  const waitPartial=()=>page.waitForFunction(()=>{const p=document.querySelector('[data-live-stream=true] .markdown');return p&&p.textContent.length>8;});
  async function sendText(text) {await input.fill(text);await input.press("Enter");}
  await prepare(page,theme,lang);
  await task.waitFor();assert.equal(await stop().count(),0);
  const firstText=t("整理一份发布清单","Draft a release checklist");
  const cancelText=t("这条先不处理","Don't process this one");
  const nextText=t("优先检查附件","Review the attached notes first");
  await sendText(firstText);await stop().waitFor();await waitPartial();
  const firstTurn=(await current()).active_turn_id;
  await input.fill(cancelText);
  assert.equal(await input.isEnabled(),true);assert.equal(await send().isEnabled(),true);assert.equal(await interrupt().isEnabled(),true);
  assert.equal(await bar.getByRole("button",{name:t("添加附件","Add attachment")}).isEnabled(),true);
  await inside(stop());await inside(interrupt());await inside(send());await snap("active-compose");
  await input.press("Enter");
  await queued(cancelText).waitFor();
  if (prefix.startsWith("electron")) await page.locator(".composer-attach").click();
  else await page.locator('.composer input[type=file]').setInputFiles({name:"release-notes.txt",mimeType:"text/plain",buffer:Buffer.from("Local UI audit fixture")});
  await page.locator(".composer").getByText("release-notes.txt",{exact:true}).waitFor();
  await sendText(nextText);await queued(nextText).waitFor();
  const nextId=await queued(nextText).getAttribute("data-message-id");
  assert.equal((await current()).messages.find(m=>m.content===nextText).message_id,nextId);
  assert.equal(await page.locator(".user-message").count(),3);
  assert.equal(await input.inputValue(),"");
  await queued(nextText).scrollIntoViewIfNeeded();
  await inside(queued(nextText));await inside(queued(nextText).getByRole("button",{name:t("立即发送","Send now")}));
  const actions = queued(nextText).locator(".queue-actions button");
  const minHeight = await page.evaluate(() => matchMedia("(pointer: coarse), (max-width: 767px)").matches ? 44 : 30);
  for (const button of await actions.all()) {
    const box = await button.boundingBox();
    assert.ok(box.width >= 44 && box.height >= minHeight, JSON.stringify(box));
  }
  await snap("queued");
  await queued(cancelText).getByRole("button",{name:t("取消","Cancel"),exact:true}).click();
  await queued(cancelText).waitFor({state:"detached"});
  await queued(nextText).getByRole("button",{name:t("立即发送","Send now"),exact:true}).click();
  await stopped.first().waitFor();await waitPartial();
  const secondTurn=(await current()).active_turn_id;
  assert.notEqual(firstTurn,secondTurn);
  assert.equal((await current()).messages.find(m=>m.message_id===nextId).status,"sending");
  assert.equal((await current()).messages.some(m=>m.content===cancelText),false);
  await stop().click();await stopped.nth(1).waitFor();await stop().waitFor({state:"detached"});
  assert.equal((await current()).active_turn_id,null);
  assert.equal((await current()).status,"running");
  assert.equal(await input.inputValue(),"");assert.equal(await live.count(),0);assert.equal(await task.isVisible(),true);
  await stopped.last().scrollIntoViewIfNeeded();await inside(stopped.last());await snap("stopped");
  await sendText(t("复核方案","Review the plan"));
  await stop().waitFor();await waitPartial();
  const before=(await current()).active_turn_id;
  await input.fill(t("改成简报","Switch to a brief"));await interrupt().click();
  await stopped.nth(2).waitFor();await waitPartial();
  assert.notEqual((await current()).active_turn_id,before);
  await stop().click();await stopped.nth(3).waitFor();await stop().waitFor({state:"detached"});
  assert.equal((await current()).messages.some(m=>m.status==="failed"),false);
  assert.equal(await page.getByText(/发送失败|Could not send:/).count(),0);
  assert.equal(await task.isVisible(),true);assert.deepEqual(errors,[]);
  console.log(prefix,"PASS");
}
(async()=>{
  const surface=process.env.SKIFF_QA_SURFACE;
  if(surface!=="electron"){
  const chrome=await chromium.launch({executablePath:process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true});
  try{
    for(const theme of ["light","dark"])for(const lang of ["zh","en"])for(const width of [1440,390]){
      const context=await chrome.newContext({viewport:{width,height:width<768?844:900},locale:lang==="zh"?"zh-CN":"en-US",colorScheme:theme,deviceScaleFactor:1,reducedMotion:"reduce"});
      try{await flow(await context.newPage(),theme,lang,`chrome-${theme}-${lang}-${width}`);}finally{await context.close();}
    }
  }finally{await chrome.close();}
  }
  if(surface==="chrome")return;
  for(const theme of ["light","dark"])for(const lang of ["zh","en"]){
    const {userData,cleanup}=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({executablePath:electronPath,args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+userData],
        env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:url,SKIFF_RUNNER_BINARY:join(userData,"nonexistent-runner")},timeout:30000});
      await assertDesktopUserData(app,userData);
      // Electron uses a native picker. Only return a file in this test profile.
      const sample = join(userData,"release-notes.txt");
      writeFileSync(sample,"Local UI audit fixture");
      await app.evaluate(({dialog},file) => {
        dialog.showOpenDialog = async () => ({canceled:false,filePaths:[file]});
      },sample);
      const page=await app.firstWindow();
      await page.waitForURL(/^http:\/\/127\.0\.0\.1:/);
      const width=lang==="zh"?1440:1024;
      await app.evaluate(({BrowserWindow},width)=>BrowserWindow.getAllWindows()[0].setSize(width,900),width);
      await flow(page,theme,lang,`electron-${theme}-${lang}-${width}`);
    }finally{await app?.close();cleanup();}
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
