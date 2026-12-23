// From apps/web: npx vite build --outDir "$SKIFF_QA_DIR/site"
// Then with Playwright on NODE_PATH: node src/components/HostWorkspace.audit.cjs
const {chromium,_electron}=require("playwright");
const assert=require("node:assert/strict");
const {join,sep,extname}=require("node:path");
const fs=require("node:fs");
const http=require("node:http");
const v=require("../../../../packages/protocol/testdata/host-v1/http.json");
const sse=require("../../../../packages/protocol/testdata/host-v1/sse.json");
const out=fs.realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(fs.realpathSync("../../tests/.runs")+sep));
const site=fs.realpathSync(join(out,"site"));
assert(site.startsWith(out+sep));
const bot=v.bot.body.id,session=v.create_first.body.session_id;
const offline=require("../../../../packages/protocol/testdata/host-v1/errors.json").find(e=>e.body.code==="PAI_HOST_OFFLINE");
const chats=[],lookups=[];
const streams=new Set();
let state,posts,patches,reads,mode,seq=200,online=true,historyReads=0;
let account=v.identity.body;
const actions=[],beforeHeaders=[];
function switchTo(key){
  state=structuredClone(v[key].body);
  if(state.onboarding.first_bot_id)state.sessions=[{id:session,bot_id:bot,title:"Weekly notes",status:"idle",
    updated_at:new Date().toISOString(),last_message_at:new Date().toISOString(),unread_count:0,messages:[]}];
}
function frame(type) {
  const data=structuredClone(sse.events.find(e=>e.event===type).data);
  data.event_id=String(++seq);
  if(type.startsWith("bot."))data.resource_id=bot;
  return "id: "+seq+"\nevent: "+type+"\ndata: "+JSON.stringify(data)+"\n\n";
}
function emit(type){const message=frame(type);for(const stream of streams)stream.write(message);}
const server=http.createServer(async(req,res)=>{
  const path=new URL(req.url,"http://127.0.0.1").pathname;
  if(!/^\/(api|notifications|identity-api|oauth2|push)\//.test(path)){
    const target=join(site,path==="/"?"index.html":path);
    if(!target.startsWith(site+sep)||!fs.existsSync(target)||!fs.statSync(target).isFile()){res.writeHead(404).end();return;}
    res.setHeader("Content-Type",({".js":"text/javascript",".html":"text/html",".css":"text/css",".svg":"image/svg+xml",".png":"image/png"})[extname(target)]||"application/octet-stream");
    fs.createReadStream(target).pipe(res);return;
  }
  const send=(obj,status=200)=>res.writeHead(status,{"Content-Type":"application/json","Cache-Control":"private, no-store"}).end(JSON.stringify(obj));
  if(path==="/notifications/stream"){
    res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-store"});
    streams.add(res);res.on("close",()=>streams.delete(res));
    if(online)res.write("event: ready\ndata: "+JSON.stringify(sse.events[0].data)+"\n\n");
    return;
  }
  let body="";for await(const chunk of req)body+=chunk;
  if(path==="/api/me")return send(account);
  if(path==="/api/v1/workspace"||path==="/api/v1/workspace/delta")return send(state);
  if(path==="/api/v1/workspace/streams")return send({streams:[]});
  if(path==="/api/v1/bots/"+bot+"/chat"&&req.method==="POST"){
    const intent=JSON.parse(body);
    chats.push(intent);
    if(!state.nodes[0].online)return send(offline.body,offline.status);
    state.sessions[0].messages=[{id:"f".repeat(32),role:"user",status:"sent",content:intent.message,
      client_message_id:intent.client_message_id,created_at:new Date().toISOString()}];
    // Accepted, but lose the response after headers. Only the exact-key GET can settle it.
    res.writeHead(200,{"Content-Type":"application/json","Content-Length":"1000"});
    res.write("{");setImmediate(()=>res.destroy());return;
  }
  if(path==="/api/v1/sessions/"+session+"/messages"&&req.method==="GET"&&req.url.includes("client_message_id=")){
    lookups.push(new URL(req.url,"http://127.0.0.1").searchParams.get("client_message_id"));
    return send({items:state.sessions[0].messages,has_more:false});
  }
  if(path===v.create_first.path){
    if(mode==="cut"){
      beforeHeaders.push(JSON.parse(body));
      if(beforeHeaders.length===1){
        switchTo("complete");
        res.destroy();
        return;
      }
      // A browser may replay a request on a reused connection before receiving
      // any headers. The account singleton returns its original receipt.
      return send(v.replay_first.body,200);
    }
    posts.push(JSON.parse(body));
    if(mode==="reject")return send({code:"HOST_AGENT_UNAVAILABLE"},409);
    if(mode==="lost"){
      // Truncate the reply after headers so a pooled-connection retry cannot
      // hide an ambiguous response from the application.
      res.writeHead(201,{"Content-Type":"application/json","Content-Length":"42"});
      res.write("{",()=>res.destroy());
      return;
    }
    switchTo("complete");
    if(mode==="history")state.onboarding.first_session_id=null;
    if(mode==="history" || mode==="conflict")return send({code:"FIRST_PAI_EXISTS",first_bot_id:bot},409);
    return send(v.create_first.body,201);
  }
  if(path===v.memory.path){reads++;return send({...v.memory.body,content:"Private fixture 713 / "+reads});}
  if(req.method==="PATCH" && path===v.bot.path){
    if(JSON.parse(body).avatar){
      assert.deepEqual(Object.keys(JSON.parse(body)),["avatar"]);
      if(mode==="photo-rejected")return send({code:"INVALID_INPUT"},400);
      state.bots[0].avatar=JSON.parse(body).avatar;
      return send(state.bots[0]);
    }
    patches.push([JSON.parse(body),req.headers["x-pai-host-epoch"],req.headers["x-pai-host-revision"]]);
    state.bots[0]=structuredClone(v.choose_chat.body);
    return send(v.choose_chat.body);
  }
  if(path===v.sessions.path){historyReads++;return send(v.sessions.body);}
  if(req.method==="POST" && path===v.install.path){
    actions.push(JSON.parse(body));return send(v.install.body,v.install.status);
  }
  if(req.method==="POST" && path===v.enable.path){
    actions.push(JSON.parse(body));
    switchTo("first");
    state.nodes=[{...v.node.body,host_bot_ids:[]}];
    return send(v.enable.body,v.enable.status);
  }
  if(path===v.agents.path)return send(state.nodes[0].agents||[]);
  if(path==="/api/v1/bot-avatars")return send([]);
  if(path.endsWith("/connectors"))return send([]);
  return send({});
});
async function audit(origin,electron) {
  const profile=fs.mkdtempSync(join(out,electron?"runner-":"browser-"));
  const entry=join(profile,"window.cjs");
  if(electron)fs.writeFileSync(entry,`
    const {app,BrowserWindow}=require("electron");
    app.setPath("userData",__dirname);
    app.whenReady().then(()=>{global.win=new BrowserWindow({width:1024,height:760});global.win.loadURL("about:blank");});
  `);
  const app=electron?await _electron.launch({executablePath:require("../../../desktop/node_modules/electron"),
    args:["--user-data-dir="+profile,entry]}):await chromium.launchPersistentContext(profile,{channel:"chrome",serviceWorkers:"block"});
  const page=electron?await app.firstWindow():app.pages()[0];
  const errors=[];
  let attempts=0;
  page.on("request",request=>{
    const path=new URL(request.url()).pathname;
    if(path===v.create_first.path)attempts++;
    if(/\/(cloud|chat-resources|token-usage|providers|cloud-storage|cloud-providers)(\/|$)/.test(path))errors.push(path);
  });
  page.on("pageerror",e=>{console.error(e.message);errors.push(e.message);});
  await page.route("**/*",route=>new URL(route.request().url()).origin===origin?route.continue():route.abort());
  page.setDefaultTimeout(7000);
  const shot=async name=>{
    await page.evaluate(()=>Promise.all(document.getAnimations().filter(a=>a.effect?.getComputedTiming().endTime<1000)
      .map(a=>a.finished.catch(()=>{}))));
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
      [...document.querySelectorAll("dialog[open]")].every(d=>{const r=d.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.bottom<=innerHeight;})));
    await page.screenshot({path:join(out,name+".png"),animations:"disabled",scale:"css"});
    console.log("verified",name);
  };
  await page.addInitScript(({electron})=>{
    if(window!==window.top || location.protocol!=="http:")return;
    const auth={token:"synthetic",email:"test@example.test",expiresAt:Date.now()+3600000,loginId:"fixture"};
    sessionStorage.setItem("skiff.auth.session",JSON.stringify(auth));
    const dark=location.hash.includes("dark");
    localStorage.setItem("skiff.language",dark?"en":"zh");
    localStorage.setItem("skiff.theme",dark?"dark":"light");
    const powerListeners=new Set();
    window.power=awake=>[...powerListeners].forEach(listener=>listener(awake));
    if(electron)window.skiffDesktop={isDesktop:true,hostname:"Studio",serverSettings:async()=>({baseUrl:location.origin,clientId:"test"}),
      onViewChange:listener=>{powerListeners.add(listener);return ()=>powerListeners.delete(listener);},
      authSession:async()=>auth,runnerStatus:async()=>({running:true,configured:true,node_id:"desk-1"}),
      configureRunner:async()=>({configured:true,running:false}),startRunner:async()=>({running:true}),stopRunner:async()=>({running:false}),
      readAvatarCache:async()=>null,writeAvatarCache:async()=>false,toolboxStatus:async()=>window.catalog || [
        {engine:"codex",managed:true,found:false,runnable:false,status:"not_installed"},
        {engine:"claude",managed:true,found:true,runnable:false,status:"needs_login"}]};
  },{electron});
  const go=async dark=>{await page.goto("about:blank");await page.goto(origin+(dark?"/#dark":"/"));};
  const visible=selector=>page.locator(selector).first().waitFor();
  const button=name=>page.getByRole("button",{name,exact:true}).first();
  const name=async()=>{await page.locator(".host-step input").fill("小禾");await page.locator(".host-step input").press("Enter");};
  const verifyChoice=async()=>{
    const save=button(electron?"Save":"保存");
    await page.locator(".host-choice").click();
    const selects=page.locator("dialog select");
    const focused=locator=>locator.evaluate(el=>document.activeElement===el);
    assert(await focused(selects.nth(0)));
    await page.keyboard.press("Escape");
    assert(await focused(page.locator(".host-choice")));
    await page.keyboard.press("Enter");
    await selects.nth(0).selectOption("codex");
    await page.keyboard.press("Tab");
    assert(await focused(selects.nth(1)));
    await selects.nth(1).selectOption("model-a");
    await page.keyboard.press("Tab");
    assert(await focused(selects.nth(2)));
    assert(await save.isDisabled());
    assert.deepEqual(await selects.nth(2).locator("option").allTextContents(),electron?["Choose effort","Low","High"]:["选择强度","低","高"]);
    await selects.nth(2).selectOption("low");
    assert(await save.isEnabled());
    await shot(electron?"electron-choice":"web-choice");
    await save.click();
    await page.locator("dialog.modal").waitFor({state:"detached"});
    assert.deepEqual(patches,[[v.choose_chat.request,"1","r1"]]);
    await page.getByText(electron?"Codex · A · Low":"Codex · A · 低",{exact:true}).waitFor();
    assert(await focused(page.locator(".host-choice")));
  };
  const verifyResend=async prefix=>{
    chats.length=lookups.length=0;
    const input=page.locator(".chat-area textarea").last(),send=page.locator(".send-button").last();
    const failure=page.locator(".send-failure"),confirm=page.locator(".resend-dialog .primary");
    Object.assign(state.nodes[0],{online:false,host_ready:false});
    state.onboarding.ready_host_node_ids=[];
    Object.assign(state.bots[0],{online:false,host_online:false,availability:"host_offline",effective_chat:null});
    emit("node.updated");
    await visible(":is(.chat-heading,.titlebar-current-member) [data-online=false]");
    const text=electron?"Summarize this week’s notes":"整理本周的笔记";
    await input.fill(text);
    assert(await send.isEnabled());
    await send.click();
    await failure.waitFor();
    await input.fill("draft 713");
    await shot(prefix+"-offline");
    await failure.click();
    assert.match(await page.locator(".resend-dialog p").innerText(),/设备已离线|device is offline/);
    await shot(prefix+"-confirm");
    state.nodes[0].capabilities.chat=false;emit("node.updated");
    await visible(".resend-dialog .primary:disabled");
    assert(await send.isDisabled());
    await page.locator(".resend-dialog .secondary").click();
    assert.equal(await input.inputValue(),"draft 713");
    switchTo("complete");
    for(const stream of streams)stream.end();
    await visible(":is(.chat-heading,.titlebar-current-member) [data-online=true]");
    assert.equal(chats.length,1);
    assert.equal(chats[0].message,text);
    assert(chats[0].client_message_id);
    assert.deepEqual(lookups,[]);
    await failure.click();
    const receipt=page.waitForResponse(r=>r.url().includes("/messages?client_message_id="));
    await confirm.click();
    await receipt;
    await page.locator("[data-local-send]").waitFor({state:"detached"});
    assert.deepEqual(chats,[chats[0],chats[0]]);
    assert.deepEqual(lookups,[chats[0].client_message_id]);
    assert.equal(await page.getByText(text,{exact:true}).count(),1);
    assert.equal(await input.inputValue(),"draft 713");
    await shot(prefix+"-reconciled");
  };
  posts=[];patches=[];reads=0;
  try {
    if(electron){
      switchTo("attached");
      const desk={...v.node.body,...state.nodes[0],supports_terminal:true,agents:[],agent_probes:[],host_bot_ids:[]};
      state.nodes=[desk];
      await go(false);
      await visible(".managed-cli");
      assert.equal(await button("跳过，先远程使用").count(),0);
      assert.equal(await page.locator(".host-agent-mark").count(),2);
      await visible(".host-agent-mark [data-mark=chatgpt]");
      await visible(".host-agent-mark svg");
      await shot("electron-required");
      await page.reload();await visible(".managed-cli");
      await button("启用").click();
      await page.evaluate(()=>{window.catalog=[{engine:"codex",managed:true,found:true,runnable:false,status:"needs_login"}];});
      desk.agent_probes=[{...v.node.body.agent_probes[0],runnable:false,status:"needs_login"}];
      emit("node.updated");
      const login=page.locator(".managed-cli").filter({hasText:"Codex"}).getByRole("button",{name:"登录",exact:true});
      await login.waitFor();
      assert(await login.isEnabled());
      await shot("electron-login");
      // Simulate the authenticated runner probe. No external login or credentials.
      desk.agent_probes=v.node.body.agent_probes;
      await page.evaluate(probes=>{window.catalog=probes;},desk.agent_probes);
      emit("node.agent.updated");
      await page.getByRole("switch",{name:"Codex"}).click();
      await visible(".host-step input");
      assert.deepEqual(actions,[v.install.request,v.enable.request]);
      await page.getByText("已启用 Codex",{exact:true}).waitFor();
      assert.equal(await page.getByText("已更新",{exact:true}).count(),0);
      await page.getByText("已启用 Codex",{exact:true}).waitFor({state:"detached"});
      await shot("electron-first");
      await visible('.host-step .member-avatar-button img[src$="/jelly-avatar/first-pai.png"]');
      assert.equal(posts.length,0);
      await page.locator(".host-step .member-avatar-button").click();
      const camera=page.frameLocator(".pai-avatar-modal iframe");
      await camera.locator('[data-style="6"]').click();
      await camera.locator("#capture").click();
      await camera.locator("#save").click();
      await visible(".host-step [data-avatar-mode=photo]");
      assert.equal(posts.length,0);
      await shot("electron-first-avatar");
      mode="success";await name();await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
      assert.match(posts[0].avatar,/^jelly:1:6068DE:6:-3300:-1600:iVBOR/);
      assert.deepEqual(posts,[{...v.create_first.request,avatar:posts[0].avatar}]);
      switchTo("managed");state.nodes.push({...desk,agent_probes:[]});
      await go(true);
      await button("Skip and use Pai remotely").waitFor();
      await shot("electron-optional");
      await button("Skip and use Pai remotely").click();
      await visible(".host-step input");
      await shot("electron-remote");
      switchTo("complete");emit("bot.created");
      await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
      await verifyResend("electron");
      if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="Pai Details"]').first().click();
      await verifyChoice();
      await button("Long-term memory").click();await visible(".pai-memory");
      await page.evaluate(()=>window.power(false));
      await page.locator(".pai-memory").waitFor({state:"detached"});
      for(const stream of streams)stream.end();
      await page.evaluate(()=>window.power(true));
      await visible(".pai-memory");await shot("electron-resume");
      assert(reads>=2);
      return;
    }
    await page.setViewportSize({width:390,height:844});
    switchTo("zero");await go(true);await visible(".host-options");
    assert.equal(await page.locator(".host-options button").count(),2);
    await shot("phone-access");
    await page.locator(".host-options button").last().click();
    await visible("dialog code");await shot("phone-server");
    switchTo("offline");emit("node.updated");
    await page.getByText("Waiting for the device to come online").waitFor();await shot("phone-offline");
    switchTo("disabled");emit("node.updated");
    await page.getByText("Enable a chat-capable agent on the device").waitFor();await shot("phone-disabled");
    switchTo("first");emit("node.updated");
    await visible(".host-step input");await shot("phone-first");
    await page.locator(".host-step input").fill("temporary name");
    const updated=page.waitForResponse(r=>r.url().includes("/api/v1/workspace/delta"));
    emit("node.updated");await updated;await visible(".host-step input");
    assert.equal(await page.locator(".host-step input").inputValue(),"temporary name");
    mode="lost";await name();
    await button("Retry confirmation").waitFor();await button("Retry confirmation").click();
    await shot("phone-confirm");
    assert.equal(attempts,1);
    assert.equal(posts.length,1);
    switchTo("complete");emit("bot.created");
    for(const width of [390,600]){
      await page.setViewportSize({width,height:844});
      assert(await page.locator(".chat-heading .pai-origin[data-online]").evaluate(dot=>{
        const d=dot.getBoundingClientRect(),name=dot.previousElementSibling.getBoundingClientRect();
        return d.left>name.right && d.left-name.right<=6 && Math.abs(d.top+d.height/2-name.top-name.height/2)<1
          && Math.abs(name.left+d.right-innerWidth)<2;
      }));
      await shot(width===390?"phone-winner":"compact-winner");
    }
    await page.setViewportSize({width:1250,height:840});
    switchTo("complete");state.host_schema_version=99;await go(false);
    const historyDraft=page.locator(".chat-area textarea").last();
    await historyDraft.fill("keep this draft");
    const retryDevice=page.locator(".host-issue button");
    await retryDevice.waitFor();
    assert(await retryDevice.evaluate(b=>b.offsetWidth>=44 && b.offsetHeight>=44));
    assert.equal(await page.locator(":is(.chat-heading,.titlebar-current-member) .pai-origin").getAttribute("aria-label"),"确认中");
    await shot("web-unknown");
    switchTo("complete");await retryDevice.click();
    await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
    assert.equal(await historyDraft.inputValue(),"keep this draft");
    switchTo("first");await go(false);
    mode="conflict";await name();
    await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
    assert.deepEqual(posts,[v.create_first.request,v.create_first.request]);
    const composer=page.locator(".chat-area textarea").last();
    await composer.fill("draft 713");
    await shot("web-chat");
    await verifyResend("web");
    if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="派派详情"]').first().click();
    await visible(".host-profile");
    assert.equal(reads,0);
    await verifyChoice();
    await page.locator(".member-avatar-button").click();
    const camera=page.frameLocator(".pai-avatar-modal iframe");
    await camera.locator("#hex").fill("#BF814A");
    await camera.locator('[data-style="4"]').click();
    await camera.locator("#capture").click();
    mode="photo-rejected";
    await camera.locator("#save").click();
    await page.getByText("头像保存失败，请重试。").waitFor();
    assert.equal(await page.locator(".member-avatar-button [data-avatar-mode=photo]").count(),0);
    await camera.locator("#still").waitFor();
    await shot("web-avatar-retry");
    mode="success";
    await camera.locator("#save").click();
    await visible(".member-avatar-button [data-avatar-mode=photo]");
    assert.match(state.bots[0].avatar,/^jelly:1:BF814A:4:-3300:-1600:iVBOR/);
    await shot("web-avatar-readback");
    state.bots[0].avatar="mascot:design";emit("bot.updated");
    await visible('.member-avatar-button [data-avatar-id="mascot:design"]');
    await button("长期记忆").click();await visible(".pai-memory");await shot("web-memory");
    const count=reads;
    emit("bot.memory.changed");
    await page.getByText("Private fixture 713 / "+(count+1),{exact:true}).waitFor();
    online=false;for(const stream of streams)stream.end();
    await page.locator(".pai-memory").waitFor({state:"detached"});await shot("web-disconnect");
    online=true;for(const stream of streams)stream.end();
    await visible(".pai-memory");
    state.nodes[0].capabilities.memory_read=false;state.nodes[0].capabilities.configure_chat=false;emit("node.updated");
    await page.locator(".pai-memory").waitFor({state:"detached"});
    await page.keyboard.press("Escape");
    await visible(".member-profile-heading .pai-origin[data-online]");
    assert.equal(await page.locator(".host-choice").count(),0);
    assert.equal(await composer.inputValue(),"draft 713");
    await shot("web-revoked");
    await page.keyboard.press("Escape");
    await page.locator(".host-profile").waitFor({state:"detached"});
    switchTo("managed");state.nodes[0].owned=true;state.nodes.push({...v.node.body,node_id:"srv-2",name:"Home Server",device_type:"server",host_bot_ids:[bot]});
    state.onboarding.configured_host_node_ids.push("srv-2");state.onboarding.ready_host_node_ids.push("srv-2");
    state.onboarding.stage="complete";state.onboarding.can_create_first=false;
    state.onboarding.first_bot_id=bot;state.bots=[{...v.bot.body,host_node_id:"srv-2",host_epoch:2}];
    emit("node.updated");
    await page.locator('button[aria-label*="派派详情"]').first().click();
    await page.locator(".host-profile").getByText("Home Server").waitFor();
    await page.locator(".host-profile").getByText("工作电脑").waitFor();
    assert.equal(await page.locator(".chat-heading,.titlebar-current-member,.sidebar-pai-main").getByText(/Home Server/).count(),0);
    await page.keyboard.press("Escape");
    await page.locator('.rail button[aria-label="设备"]').click();
    await visible(".device-node-card");
    assert.equal(await page.locator(".device-sidebar .host-action-row").count(),0);
    await page.locator(".device-node-card").filter({hasText:"云电脑"}).click();
    await page.locator(".node-detail-main").getByText(state.nodes[0].agents[0].name).waitFor();
    assert.equal(await page.locator(".node-detail-main .agent-compact-row").count(),1);
    await shot("web-managed");
    await page.locator(".device-node-card").filter({hasText:"Home Server"}).click();await shot("web-server");
    switchTo("first");await go(false);
    mode="reject";await name();
    await page.getByRole("alert").filter({hasText:"启用支持对话的智能体"}).waitFor();
    assert.equal(await page.locator(".host-step input").inputValue(),"小禾");
    await shot("web-rejected");
    mode="history";await name();
    await visible('.bot-panel .tabs button.active:nth-child(2)');
    await visible(".bot-panel .panel-scroll");
    assert.equal(historyReads,1);
    assert.equal(posts.length,4);
    await shot("web-history");
    switchTo("first");await go(false);
    mode="success";await name();
    await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
    assert.equal(posts.length,5);
    assert.equal(attempts,5);
    switchTo("first");await go(false);
    mode="cut";await name();
    await visible(":is(.chat-heading,.titlebar-current-member) .pai-origin[data-online]");
    assert.equal(attempts,6);
    assert(beforeHeaders.length>0);
    for(const request of beforeHeaders)assert.deepEqual(request,v.create_first.request);
    console.log("cut before headers: one application request, HTTP deliveries",beforeHeaders.length);
    await composer.fill("draft before switch");
    if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="派派详情"]').first().click();
    await button("长期记忆").click();await visible(".pai-memory");
    switchTo("zero");
    account={subject:"second",user_id:"2".repeat(32)};
    await page.evaluate(()=>{
      const key="skiff.auth.session",oldValue=sessionStorage.getItem(key);
      const newValue=JSON.stringify({...JSON.parse(oldValue),loginId:"second",token:"synthetic-2",email:"second@example.test"});
      localStorage.setItem(key,newValue);
      window.dispatchEvent(new StorageEvent("storage",{key,oldValue,newValue}));
    });
    await page.locator(".pai-memory").waitFor({state:"detached"});
    await visible(".host-options");
    assert.equal(await composer.count(),0);
    assert(await page.evaluate(()=>![JSON.stringify(sessionStorage),JSON.stringify(localStorage)].some(v=>v.includes("Private fixture 713"))));
    await shot("web-switch");
    account=v.identity.body;
  } catch(error) {
    console.error(error);
    console.error((await page.locator("body").innerText()).slice(0,400));
    throw error;
  } finally {
    await app.close();
    assert.deepEqual(errors,[]);
  }
}
server.listen(0,"127.0.0.1",async()=>{
  try {
    const origin="http://127.0.0.1:"+server.address().port;
    console.log(origin);
    for(const electron of [false,true])await audit(origin,electron);
  } catch(e) {console.error(e);process.exitCode=1;}
  finally {server.close();server.closeAllConnections();}
});
