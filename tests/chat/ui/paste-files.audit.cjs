// Synthetic paste events only. Never read or write the system clipboard.
const assert = require("node:assert/strict");
const {writeFileSync} = require("node:fs");
const {join,resolve} = require("node:path");
const {chromium,_electron} = require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");
assert.equal(url.protocol,"http:");

async function check(page,profile) {
  const desktop=!!profile, lang=desktop?"en":"zh", theme=desktop?"dark":"light";
  page.setDefaultTimeout(8000);
  if(desktop)await page.waitForURL("http://127.0.0.1:*/**");
  const origin=desktop?new URL(page.url()).origin:url.origin;
  await page.context().route("**/*",r=>new URL(r.request().url()).origin===origin?r.continue():r.abort());
  await page.goto(origin);
  await page.evaluate(async({lang,theme,desktop})=>{
    const {previewSeed}=await import("/src/api/seed.ts");
    const state=previewSeed(lang);
    state.nodes.find(n=>n.node_id==="node-mac").local=desktop;
    const {emptySession}=await import("/src/api/sessions.ts");
    const main={...emptySession("paste-main","bot-secretary","Main"),is_main:true};
    state.sessions.push(main);
    main.messages=[{message_id:"paste-source",role:"assistant",reply_kind:"message",content:"Q4 review",created_at:new Date().toISOString()}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.theme",theme);
  },{lang,theme,desktop});
  await page.reload();
  await page.evaluate(async()=>{
    const {api}=await import("/src/api/index.ts");
    const {fixtureHosts}=await import("/src/hostFixture.ts");
    api.hosts=fixtureHosts(JSON.parse(localStorage.getItem("skiff.preview.v2")));
    // Preview stores attachments but doesn't persist quotes. Check the send request too.
    const send=api.send;
    window.sentReplies=[];
    api.send=(request,...args)=>{
      window.sentReplies.push(request.reply?.id);
      return send(request,...args);
    };
  });
  const input=page.locator(".composer textarea");
  const cards=page.locator(".draft-local-file");
  const snap=step=>page.screenshot({path:join(process.env.SKIFF_QA_DIR,(desktop?"electron-":"chrome-")+step+".png"),animations:"disabled",scale:"css"});
  await page.locator("#message-paste-source .message-reply").click();
  await page.mouse.move(1,1);
  await input.fill("Review draft");
  await input.evaluate(el=>el.setSelectionRange(2,6));
  assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
  assert.equal(await page.evaluate(()=>!!window.skiffDesktop?.isDesktop),desktop);
  const names=["会议 notes.txt","Report 2.pdf"];
  // Keep the file input outside the composer so its change event cannot attach files.
  const source=await page.evaluateHandle(()=>Object.assign(document.createElement("input"),{type:"file",multiple:true}));
  if(desktop)for(const name of names)writeFileSync(join(profile.userData,name),"fixture");
  await source.setInputFiles(desktop?names.map(name=>join(profile.userData,name)):names.map(name=>({name,buffer:Buffer.from("fixture"),mimeType:"application/octet-stream"})));
  async function paste(kind) {
    await input.focus();
    return input.evaluate((el,{source,kind})=>{
      const data=new DataTransfer();
      data.setData("text/plain","file:///fixture.txt");
      data.setData("text/uri-list","https://example.invalid/");
      if(kind==="files")for(const file of source.files)data.items.add(file);
      if(kind==="invalid")data.items.add(new File([],"empty.txt"));
      if(kind==="image"){
        const canvas=document.createElement("canvas"),ctx=canvas.getContext("2d");
        ctx.fillStyle="#5e6ad2";
        ctx.fillRect(0,0,300,150);
        const png=canvas.toDataURL().split(",")[1];
        data.items.add(new File([Uint8Array.from(atob(png),c=>c.charCodeAt(0))],"screenshot.png",{type:"image/png"}));
      }
      return !el.dispatchEvent(new ClipboardEvent("paste",{clipboardData:data,bubbles:true,cancelable:true}));
    },{source,kind});
  }
  assert.equal(await paste("text"),false);
  if(!desktop){
    assert.equal(await paste("image"),true);
    await page.waitForFunction(()=>document.querySelector(".draft-attachment img")?.naturalWidth>0);
  }
  if(surfaces.length>1)await snap("before");
  assert.equal(await paste("files"),true);
  await cards.nth(1).waitFor();
  assert.deepEqual(await cards.locator("strong").allTextContents(),names);
  assert.deepEqual(await input.evaluate(el=>[el.value,el.selectionStart,el.selectionEnd,el===document.activeElement]),["Review draft",2,6,true]);
  assert.equal(await page.locator(".composer-quote").count(),1);
  assert.equal(await page.locator(".user-message").count(),0);
  if(desktop){
    await paste("files");
    await page.locator(".composer-attach:enabled").waitFor();
    assert.equal(await cards.count(),2);
  }
  await snap("after");
  await cards.last().locator("button").click();
  assert.equal(await cards.count(),1);
  if(surfaces.length>1)await snap("removed");
  assert.equal(await paste("invalid"),true);
  await page.locator(".toast [role=alert]").waitFor();
  assert.equal(await cards.count(),1);
  await snap("failure");
  await page.getByRole("button",{name:desktop?"Send message":"发送消息",exact:true}).click();
  await page.locator(".user-message .local-file-card").waitFor();
  await page.waitForFunction(()=>!document.querySelector(".draft-attachments"));
  const sent=await page.evaluate(()=>{
    const id=document.querySelector(".bot-workspace").dataset.sessionId;
    const users=JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions.find(s=>s.session_id===id).messages.filter(m=>m.role==="user");
    return users.map(m=>[m.content,m.local_files?.map(f=>f.name),m.attachments?.length||0]);
  });
  assert.deepEqual(sent,[["Review draft",[names[0]],desktop?0:1]]);
  assert.deepEqual(await page.evaluate(()=>window.sentReplies),["paste-source"]);
  console.log("PASS",desktop?"Electron":"Chrome",theme,lang);
}

const surfaces=require("../../shared/browser.cjs").selectCases(["chrome","electron"],name=>name);
async function run() {
  if(surfaces.includes("chrome")){
    const chrome=await chromium.launch({channel:"chrome"});
    try {await check(await chrome.newPage({viewport:{width:1260,height:800}}));}
    finally {await chrome.close();}
  }
  if(!surfaces.includes("electron"))return;
  const profile=resolveDesktopTestUserData();
  let app;
  try {
    app=await _electron.launch({
      executablePath:require("../../../apps/desktop/node_modules/electron"),
      args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain"],
      env:{...process.env,SKIFF_WEB_URL:url.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},
    });
    await assertDesktopUserData(app,profile.userData);
    const page=await app.firstWindow();
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setContentSize(960,750));
    await check(page,profile);
  } finally {
    await app?.close();
    profile.cleanup();
  }
}
run().catch(error=>{console.error("Paste audit failed",error.name,error.stack?.match(/paste-files\.audit\.cjs:\d+/)?.[0]);process.exitCode=1;});
