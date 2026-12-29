// From apps/web: npx vite build --outDir "$SKIFF_QA_DIR/site"
// Then with Playwright on NODE_PATH: node src/components/HostWorkspace.audit.cjs [--brands|--models [--managed]|--inspector|--guide|--toolbox|--setup|--agent-login|--storage|--notice|--resume [--managed]]
const {chromium,_electron}=require("playwright");
const assert=require("node:assert/strict");
const {join,sep,extname}=require("node:path");
const fs=require("node:fs");
const http=require("node:http");
const v=require("../../../../packages/protocol/testdata/host-v1/http.json");
const sse=require("../../../../packages/protocol/testdata/host-v1/sse.json");
const fixturePath=process.env.SKIFF_QA_HOST_FIXTURE;
const extension=fixturePath ? JSON.parse(fs.readFileSync(fixturePath,"utf8")) : null;
const workspacePath=extension?.workspacePath ?? "/api/v1/workspace";
const out=fs.realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(fs.realpathSync("../../tests/.runs")+sep));
const site=fs.realpathSync(join(out,"site"));
assert(site.startsWith(out+sep));
const bot=v.bot.body.id,session=v.create_first.body.session_id;
const offline=require("../../../../packages/protocol/testdata/host-v1/errors.json").find(e=>e.body.code==="PAI_HOST_OFFLINE");
const chats=[],lookups=[];
const streams=new Set();
let state,posts,patches,reads,mode,seq=200,online=true,retryCount=0,deletes=0;
let busyTool=false,missingOperation=false;
let account=v.identity.body, dismissals=0, registrations=0, holdSnapshot, holdInstall, failSnapshot=false, failDismiss=false;
const brands=process.argv.includes("--brands");
const loginErrors=process.argv.includes("--login-errors");
const agentLogin=loginErrors || brands || process.argv.includes("--agent-login");
const toolbox=agentLogin || process.argv.includes("--toolbox");
const resume=process.argv.includes("--resume");
const surface=process.argv.includes("--agent-surface") ? process.env.SKIFF_QA_CASE || "" : null;
if(surface!==null)assert.match(surface,/^(chrome|electron)-(light|dark)-(390|1280)$/);
const storage=process.argv.includes("--storage");
const inspector=process.argv.includes("--inspector");
const touch=inspector && process.argv.includes("--touch");
const notice=process.argv.includes("--notice");
let noticeTarget, heldRead, space;
const guideOnly=process.argv.includes("--guide");
const actions=[];
function switchTo(key,guide=false){
  state=structuredClone(v[key].body);
  state.show_onboarding_guide=guide;
  if(key==="first")state.nodes=[{...v.node.body,host_bot_ids:[]}];
  if(key==="managed")state.nodes[0].owned=true;
  if(state.onboarding.first_bot_id)state.sessions=[{id:session,bot_id:bot,title:"Weekly notes",status:"idle",
    is_main:true,topic_status:null,user_id:account.user_id,
    updated_at:new Date().toISOString(),last_message_at:new Date().toISOString(),unread_count:0,messages:[]}];
}
function frame(type) {
  const data=structuredClone(sse.events.find(e=>e.event===(type==="transfer.signal"?"node.updated":type)).data);
  if(type==="transfer.signal")Object.assign(data,{type,resource_type:"transfer",resource_id:"1".repeat(32),payload:{}});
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
  if(process.argv.includes("--models") && path===v.bot.path+"/topics")
    return send({main_session:state.sessions[0],items:[],has_more:false});
  if(brands && req.method==="PATCH" && path==="/api/v1/nodes/"+state.nodes[0].node_id){
    const input=JSON.parse(body);
    assert.deepEqual(input,{default_worker_model:{engine:"codex",provider:"openai",model:"gpt-6.3-astra",thinking:"high",speed:"standard"}});
    return send(Object.assign(state.nodes[0],input));
  }
  if(brands && req.method==="PUT" && path==="/api/v1/nodes/"+state.nodes[0].node_id+"/models"){
    const desk=state.nodes[0],input=JSON.parse(body);
    if(input.provider==="channel-8"){
      assert.deepEqual(input,{engine:"codex",provider:"channel-8",provider_name:"Studio",model:"studio-1"});
      const added={...desk.model_catalog[0],provider:"channel-8",provider_label:"Studio",model:"studio-1",model_label:"Studio 1",speed:"standard"};
      desk.model_catalog.push(added);
      return send(added);
    }
    assert.deepEqual(input,{engine:"codex",provider:"channel-7",provider_name:"Orange",model:"gpt-6.3-sol",thinking:"high",speed:"fast"});
    for(const m of desk.model_catalog)if(m.engine===input.engine && m.provider===input.provider)m.provider_label=input.provider_name;
    return send(desk.model_catalog[0]);
  }
  if(toolbox && path.endsWith("/cli/codex")){
    assert.deepEqual(JSON.parse(body),{action:"logout"});
    return send({action:"logout"},202);
  }
  if(toolbox && path.includes("/tools/")){
    const node=state.nodes[0],tool=node.tools[0];
    const action=path.split("/").at(-1);
    if(action==="uninstall" || action==="install"){
      assert.equal(req.method,"POST");
      assert.equal(path,"/api/v1/nodes/"+node.node_id+"/tools/github/"+action);
      if(missingOperation){missingOperation=false;return send({error:"operation_not_found",message:"private-diagnostic"},404);}
      if(busyTool){busyTool=false;return send({error:"DEVICE_TOOL_BUSY: private-diagnostic"},409);}
    }
    if(action==="start" || agentLogin && action==="f".repeat(32))return send({node_id:node.node_id,tool:"github",session_id:"f".repeat(32),status:"pending",flow:"device_code",user_code:"DEMO-1234",auth_url:"https://github.com/login/device",expires_at:new Date(Date.now()+300000).toISOString()});
    if(action==="cancel")return send({node_id:node.node_id,tool:"github",session_id:"f".repeat(32),status:"canceled"});
    const connected=action==="f".repeat(32);
    const status=action==="uninstall"?"not_installed":action==="install"?"installing":connected?"logged_in":"logged_out";
    Object.assign(tool,{status,installed:status.startsWith("logged"),logged_in:connected,account_label:connected?"demo":"",supports_remote_login:true});
    return send({node_id:node.node_id,tools:node.tools,...(connected?{tool:"github",status:"completed",session_id:action}:{})});
  }
  if(toolbox && path.endsWith("/session-ticket"))return send({ticket:"fixture"});
  if(resume && space && path===extension.detailPath)return send(space);
  if((toolbox || surface || storage || resume || process.argv.includes("--device-detail")) && path.endsWith("/secrets"))return send({node_id:path.split("/").at(-2),online:true,secrets:[]});
  if(path==="/api/me")return send(account);
  if(path===workspacePath || path===workspacePath+"/delta"){
    if(holdSnapshot)await holdSnapshot;
    if(noticeTarget){
      const query=new URL(req.url,"http://127.0.0.1").searchParams;
      const history=query.get("history_id")===noticeTarget.id;
      if(history || query.get("session_ids")?.includes(noticeTarget.id)){
        await heldRead;
        return send({...state,session_ids:[noticeTarget.id],sessions:[history ? noticeTarget :
          {...noticeTarget,changed_message_ids:[],messages:[]}]});
      }
      return send({...state,sessions:undefined});
    }
    return failSnapshot ? send({},503) : send(state);
  }
  if(path==="/api/v1/workspace/onboarding"){
    assert.equal(req.method,"PATCH");
    assert.deepEqual(JSON.parse(body),{dismissed:true});
    dismissals++;
    if(failDismiss)return send({},503);
    state.show_onboarding_guide=false;
    return send({show_onboarding_guide:false});
  }
  if(path==="/api/v1/nodes/register-device"){registrations++;return send({});}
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
  if(path==="/api/v1/bots" && req.method==="POST"){
    const draft=JSON.parse(body);
    posts.push(draft);
    if(mode==="reject")return send({code:"HOST_AGENT_UNAVAILABLE"},409);
    if(mode==="unknown")return send({},503);
    switchTo("complete");
    const receipt={...state.bots[0],setup_status:mode==="immediate"?"ready":"initializing",...draft};
    state.bots[0]=receipt;
    if(mode==="immediate" && draft.avatar) {
      state.sessions=[];
      state.onboarding.first_session_id=null;
    }
    if(mode==="early"){
      state.bots[0]={...receipt,setup_status:"ready"};
      emit("bot.created");
      await new Promise(resolve=>setTimeout(resolve,350));
    }
    return send(receipt,201);
  }
  if(path===v.bot.path+"/retry-setup" && req.method==="POST"){
    retryCount++;
    state.bots[0].setup_status="initializing";
    return send(state.bots[0]);
  }
  if(path===v.bot.path && req.method==="DELETE"){
    assert.equal(req.url,path);
    deletes++;
    if(mode==="blocked")return send({code:"ACTIVE_WORKERS_EXIST"},409);
    switchTo("first");
    return send({});
  }
  if(path.endsWith("/memory")){reads++;return send({},404);}
  if(req.method==="PATCH" && path===v.bot.path){
    if(JSON.parse(body).avatar){
      assert.deepEqual(Object.keys(JSON.parse(body)),["avatar"]);
      if(mode==="photo-rejected")return send({code:"INVALID_INPUT"},400);
      state.bots[0].avatar=JSON.parse(body).avatar;
      return send(state.bots[0]);
    }
    patches.push([JSON.parse(body),req.headers["x-pai-host-epoch"],req.headers["x-pai-host-revision"]]);
    if(Object.hasOwn(patches.at(-1)[0],"chat_model")){
      const choice=patches.at(-1)[0].chat_model;
      Object.assign(state.bots[0],{chat_model:choice,effective_chat_model:choice && {...choice,reasoning_effort:choice.thinking,inherited:false}});
      return send(state.bots[0]);
    }
    state.bots[0]=structuredClone(v.choose_chat.body);
    return send(v.choose_chat.body);
  }
  if(req.method==="POST" && path===v.install.path){
    actions.push(JSON.parse(body));
    await holdInstall;
    return send(v.install.body,v.install.status);
  }
  if(req.method==="POST" && path===v.enable.path){
    actions.push(JSON.parse(body));
    switchTo("first",true);
    state.nodes=[{...v.node.body,host_bot_ids:[]}];
    return send(v.enable.body,v.enable.status);
  }
  if(path===v.agents.path)return send(state.nodes[0]?.agents||[]);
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
    ${notice||inspector?'global.NativePushNotices=require('+JSON.stringify(require.resolve("../../../desktop/dist/push-notifications.js"))+').NativePushNotices;':''}
    app.whenReady().then(()=>{global.win=new BrowserWindow({width:1024,height:760,frame:false,enableLargerThanScreen:true,
      webPreferences:{preload:${notice||inspector?JSON.stringify(require.resolve("../../../desktop/dist/preload.js")):"undefined"}}});global.win.loadURL("about:blank");});
  `);
  const app=electron?await _electron.launch({executablePath:require("../../../desktop/node_modules/electron"),
    args:["--user-data-dir="+profile,...(brands?["--force-color-profile=srgb"]:[]),entry]}):await chromium.launchPersistentContext(profile,{channel:"chrome",args:["--use-mock-keychain"],serviceWorkers:"block",hasTouch:touch,isMobile:touch});
  const page=electron?await app.firstWindow({timeout:10000}):app.pages()[0];
  if((notice || inspector) && electron)await app.evaluate(({ipcMain,Notification}, origin)=>{
    const notices=new global.NativePushNotices(({title,body})=>{
      const native=new Notification({title,body});
      // Exercise native click delivery without publishing a real system alert.
      native.show=()=>{global.notice=native;global.win.webContents.executeJavaScript("window.noticeReady=true");};
      return native;
    },link=>{global.win.show();global.win.focus();global.win.webContents.send("skiff:push-navigate",link);});
    ipcMain.handle("skiff:push-notify",(_,payload)=>notices.notify(payload));
    ipcMain.handle("skiff:push-clear",(_,id)=>notices.clear(id));
    const auth={token:"synthetic",email:"test@example.test",expiresAt:Date.now()+3600000,loginId:"fixture"};
    for(const [key,value] of Object.entries({"server-settings":{baseUrl:origin,clientId:"test"},
      "auth-session":auth,"auth-state":{status:"authenticated",session:auth},"view-idle":0,
      "runner-status":{running:true,configured:true,node_id:"desk-1"},"toolbox-status":[],
      "set-titlebar-theme":true,"set-theme-preference":true,"window-is-maximized":false,
      "update-state":null,"avatar-cache-read":null,"user-avatar-cache-read":null,"receive-dir":""}))
      ipcMain.handle("skiff:"+key,()=>value);
  },origin);
  if(notice && !electron)await page.addInitScript(()=>{
    window.Notification=class {
      static permission="granted";
      constructor(){window.notice=this;}
      close(){}
    };
  });
  const errors=[];
  page.on("request",request=>{
    const path=new URL(request.url()).pathname;
    if(path===v.create_first.path || path.endsWith("/memory"))errors.push(path);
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
    const image=await page.screenshot({path:join(out,name+".png"),animations:"disabled",scale:"css"});
    console.log("verified",name);
    return image;
  };
  await page.addInitScript(({electron})=>{
    if(window!==window.top || location.protocol!=="http:")return;
    const auth={token:"synthetic",email:"test@example.test",expiresAt:Date.now()+3600000,loginId:"fixture"};
    sessionStorage.setItem("skiff.auth.session",JSON.stringify(auth));
    const params=new URLSearchParams(location.hash.slice(1));
    const dark=params.has("dark"),win=params.has("win32");
    localStorage.setItem("skiff.language",params.has("en")?"en":"zh");
    localStorage.setItem("skiff.theme",dark?"dark":"light");
    const powerListeners=new Set();
    if(electron && params.has("slow"))window.runnerGate=new Promise(resolve=>{window.releaseRunner=resolve;});
    if(params.has("failed"))window.runnerFailed=window.toolboxFailed=true;
    if(electron && params.has("catalog"))window.catalog=["codex","claude","agy","gemini","kimi","pi-agent","opencode","qwen"].map(engine=>({
      engine,managed:true,found:false,runnable:false,status:"not_installed",reason:engine==="codex"?"self_test":undefined
    }));
    // Watch transient wrong renders as well as the final DOM.
    window.guideErrors=[];
    new MutationObserver(records=>{
      for(const record of records)for(const el of record.addedNodes){
        if(!(el instanceof Element))continue;
        if(el.matches(".host-entry") || electron&&(el.matches(".host-action-row")||el.querySelector(".host-action-row")))
          window.guideErrors.push("host selector");
        if((el.matches(".host-onboarding")||el.querySelector(".host-onboarding")) && !document.querySelector(".app-shell"))
          window.guideErrors.push("guide without workspace");
      }
    }).observe(document,{childList:true,subtree:true});
    window.power=awake=>[...powerListeners].forEach(listener=>listener(awake));
    if(electron && !window.skiffDesktop)window.skiffDesktop={isDesktop:true,
      windowChrome:{platform:win?"win32":"darwin",immersive:true,titleBarHeight:44,controlsSide:win?"right":"left",
        customWindowControls:win,insetLeft:win?0:80,insetRight:0},
      hostname:"Studio",serverSettings:async()=>({baseUrl:location.origin,clientId:"test"}),
      onViewChange:listener=>{powerListeners.add(listener);return ()=>powerListeners.delete(listener);},
      authSession:async()=>auth,runnerStatus:async()=>{
        await window.runnerGate;
        if(window.runnerFailed)throw Error("Runner unavailable");
        return {running:true,configured:true,node_id:"desk-1"};
      },
      configureRunner:async()=>({configured:true,running:false}),startRunner:async()=>({running:true}),stopRunner:async()=>({running:false}),
      readAvatarCache:async()=>null,writeAvatarCache:async()=>false,toolboxStatus:async()=>window.toolboxFailed?Promise.reject(Error("Toolbox unavailable")):window.catalog || [
        {engine:"codex",managed:true,found:false,runnable:false,status:"not_installed"},
        {engine:"claude",managed:true,found:true,runnable:false,status:"needs_login"}]};
  },{electron:electron||toolbox&&!agentLogin});
  const go=async (dark,flags="")=>{
    await page.goto("about:blank");await page.goto(origin+"/#"+(dark?"dark&en&":"")+flags);
  };
  const visible=selector=>page.locator(selector).first().waitFor();
  const paiStatus=page.locator(":is(.chat-heading,.sidebar-pai-main) .sr-only").first();
  const button=name=>page.getByRole("button",{name,exact:true}).first();
  const form=page.locator(".pai-create");
  const newPai=page.locator("dialog .primary").first();
  const name=async()=>{
    await form.locator("input").fill("小禾");
    assert(await newPai.isDisabled());
    await form.locator("textarea").fill("整理本周笔记和工作计划，归纳需要跟进的事项。");
    await newPai.click();
  };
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
    await page.getByTitle(electron?"Codex · A":"Codex · A",{exact:true}).waitFor();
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
    await paiStatus.filter({hasText:/离线|Offline/}).waitFor();
    const text=electron?"Summarize this week’s notes":"整理本周的笔记";
    await input.fill(text);
    await page.locator(".send-button:enabled").last().waitFor();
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
    await paiStatus.filter({hasText:/在线|Online/}).waitFor();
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
  const guide=page.locator(".host-onboarding");
  const shell=page.locator('.app-shell[data-auth-state="signed-in"]');
  const empty=page.locator(".main-area").getByRole("button",{name:/^(新建派派|New Pai)$/});
  const assertStable=async()=>{
    assert.deepEqual(await page.evaluate(()=>window.guideErrors),[]);
    assert(await page.evaluate(()=>window.workspace===document.querySelector(".app-shell")));
  };
  const afterSync=async action=>{
    const updated=page.waitForResponse(r=>r.url().includes("/workspace/delta"));
    await action();
    await updated;
    await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
  };
  const attach=()=>{
    switchTo("attached",true);
    state.nodes=[{...v.node.body,...state.nodes[0],supports_terminal:true,agents:[],agent_probes:[],host_bot_ids:[]}];
    state.onboarding.extensions.host_acquisition=true;
    return state.nodes[0];
  };
  const verifyGuide=async()=>{
    // Authentication, not the first host response, mounts the shell.
    let release;
    holdSnapshot=new Promise(done=>{release=done;});
    switchTo("zero");
    await go(false);
    await shell.waitFor();
    assert.equal(await guide.count(),0);
    await shell.evaluate(el=>{window.workspace=el;});
    release();holdSnapshot=undefined;
    await empty.waitFor();
    await assertStable();
    for(const value of [undefined,"true",false]){
      state.show_onboarding_guide=value;
      await go(false);
      await empty.waitFor();
      assert.equal(await page.locator("dialog,.host-entry").count(),0);
    }
    const dismissed=dismissals;
    await page.locator('.rail button[aria-label="设备"]').click();
    await button("添加设备").click();
    await guide.waitFor();
    await page.keyboard.press("Escape");
    await guide.waitFor({state:"detached"});
    assert.equal(dismissals,dismissed);
    assert(await page.locator(".nodes-shell").count());
    await shot(electron?"desktop-empty-devices":"web-empty-devices");
    switchTo("managed");
    Object.assign(state.nodes[0],{online:false,host_ready:false,is_cloud_pc:true,ready_for_bots:false});
    state.onboarding.ready_host_node_ids=[];state.onboarding.can_create_first=false;
    await go(false);
    await empty.waitFor();
    assert.equal(await guide.count(),0);
    failSnapshot=true;
    await go(false);
    await visible('.app-shell[data-connection-state="offline"]');
    await shot(electron?"desktop-snapshot-error":"web-snapshot-error");
    failSnapshot=false;
    failDismiss=true;
    switchTo("zero",true);
    await go(false);
    await guide.getByRole("button",{name:"暂不"}).click();
    await page.getByText(/未能同步教学状态/).waitFor();
    await afterSync(()=>emit("profile.updated"));
    assert.equal(dismissals,dismissed+1);
    assert.equal(await guide.count(),0);
    failDismiss=false;
    const resumed=page.waitForResponse(r=>r.url().endsWith("/workspace/onboarding"));
    for(const stream of streams)stream.end();
    await resumed;
    assert.equal(dismissals,dismissed+2);
    assert.equal(await guide.count(),0);
    for(const platform of electron?["win32","darwin"]:["chrome"]){
      for(const width of [780,1440])for(const lang of ["zh","en"])for(const theme of ["dark","light"]){
        const label=[platform,width,lang,theme].join("-");
        const height=width===780?560:920;
        if(electron)await app.evaluate(({BrowserWindow},size)=>BrowserWindow.getAllWindows()[0].setContentSize(...size),[width,height]);
        await page.setViewportSize({width,height});
        const before=dismissals, registered=registrations;
        if(electron)attach();else switchTo("zero",true);
        await go(false,[platform,lang,theme,"slow","catalog"].join("&"));
        await guide.waitFor();
        assert.equal(await page.locator("dialog[open]").count(),1);
        assert.deepEqual(await page.evaluate(()=>[innerWidth,innerHeight]),[width,height]);
        await shell.evaluate(el=>{window.workspace=el;});
        if(electron){
          assert.equal(registrations,registered);
          const waiting=await guide.elementHandle();
          await page.evaluate(()=>window.releaseRunner());
          await visible(".managed-cli");
          assert(await waiting.evaluate(el=>el===document.querySelector(".host-onboarding")));
          await guide.getByText(lang==="zh"?"工具自检失败":"Self-test failed").waitFor();
          assert.equal(await guide.locator(".managed-cli").count(),8);
          assert.equal(registrations,registered+1);
        }else assert.equal(await guide.locator(".host-action-row").count(),2);
        const later=guide.getByRole("button",{name:lang==="zh"?"暂不":"Not now",exact:true});
        await later.click({trial:true});
        await shot(label);
        if(electron&&width===780){
          await guide.locator(".managed-cli").last().scrollIntoViewIfNeeded();
          const scroll=await guide.evaluate(el=>[el,el.querySelector(".modal-body")].map(node=>node.scrollTop));
          await afterSync(()=>{emit("node.agent.updated");emit("node.updated");emit("node.registered");});
          assert.deepEqual(await guide.evaluate(el=>[el,el.querySelector(".modal-body")].map(node=>node.scrollTop)),scroll);
          await page.evaluate(()=>window.power(false));
          assert.equal(await guide.locator(".managed-cli button:enabled").count(),0);
          for(const stream of streams)stream.end();
          await afterSync(()=>page.evaluate(()=>window.power(true)));
          await visible(".managed-cli button:enabled");
          assert.equal(registrations,registered+1);
          if(label==="win32-780-zh-dark")await shot("win32-scrolled");
        }
        await assertStable();
        const saved=page.waitForResponse(r=>r.url().endsWith("/workspace/onboarding"));
        if(lang==="zh")await later.click();else await page.keyboard.press("Escape");
        await saved;
        await guide.waitFor({state:"detached"});
        await assertStable();
        assert.equal(dismissals,before+1);
        await page.reload();await empty.waitFor();
        assert.equal(await page.locator("dialog,.host-entry").count(),0);
      }
    }
    if(electron){
      attach();
      await go(false,"failed&win32");
      const before=registrations;
      await guide.getByText("重试启动").waitFor();
      await shot("win32-failed");
      await afterSync(()=>emit("node.updated"));
      assert.equal(registrations,before);
      await page.evaluate(()=>{window.runnerFailed=false;});
      await guide.getByText("重试启动").click();
      await guide.getByText("暂未获取智能体状态").waitFor();
      await shot("win32-toolbox-failed");
      await page.evaluate(()=>{window.toolboxFailed=false;});
      await guide.getByText("重试",{exact:true}).click();
      await visible(".managed-cli");
      assert.equal(registrations,before+1);
    }else{
      switchTo("zero",true);await go(false);
      await guide.waitFor();
    }
    const before=dismissals;
    state.show_onboarding_guide=false;
    emit("profile.updated");
    await guide.waitFor({state:"detached"});
    assert.equal(dismissals,before);
    assert.deepEqual(await page.evaluate(()=>window.guideErrors),[]);
    console.log("verified",electron?"desktop":"browser","remote dismissal");
    if(electron){
      attach();
      await go(false,"slow&win32");
      await guide.waitFor();
      const saved=page.waitForResponse(r=>r.url().endsWith("/workspace/onboarding"));
      await guide.getByRole("button",{name:"关闭"}).click();
      await saved;
      await afterSync(()=>page.evaluate(()=>window.releaseRunner()));
      assert.equal(await page.locator("dialog").count(),0);
      assert.equal(dismissals,before+1);
    }else{
      switchTo("first",true);await go(false);
      await guide.getByText("新建派派",{exact:true}).click();
      await form.waitFor();
      switchTo("complete");emit("bot.created");
      await form.waitFor({state:"detached"});
      assert.equal(posts.length,0);
      assert.equal(dismissals,before);
    }
  };
  const changeAvatar=async()=>{
    assert.equal(await page.locator(".member-profile .avatar").count(),0);
    await page.locator(".member-profile-heading button").click();
    await page.getByRole("button",{name:/^(更换头像|Change avatar)$/}).click();
  };
  const verifyPresence=async(width,en)=>{
    const phone=width<768, prefix=[electron?"electron":"web",width,en?"dark-en":"light-zh"].join("-");
    if(electron)await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setSize(w,840),width);
    else await page.setViewportSize({width,height:844});
    switchTo("complete");
    const pai=state.bots[0], node=state.nodes[0], chat=state.sessions[0];
    const now=new Date().toISOString();
    Object.assign(pai,{name:"艾拉",avatar:"mascot:ella"});
    chat.title=en?"Weekly notes":"本周笔记";
    chat.messages=[
      {id:"1".repeat(32),role:"user",content:en?"What’s next?":"这周还有哪些事？",created_at:now},
      {id:"2".repeat(32),role:"assistant",content:en?"Review the designs on Friday.":"周五一起看设计稿。",created_at:now},
    ];
    await go(en);
    await visible(".pai-motion > .avatar img");
    await paiStatus.filter({hasText:/在线|Online/}).waitFor();
    assert.equal(await page.locator(".chat-heading strong").textContent(),en?"Ella":"艾拉");
    const info=async()=>{
      if(!await page.locator(".host-profile").isVisible())await page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/}).first().click();
      await visible(".member-profile-heading");
    };
    const input=page.locator(".chat-area textarea").last();
    const draft=en?"Friday afternoon":"周五下午";
    if(!phone){await input.fill(draft);await info();}
    if(electron && width===1440){
      await changeAvatar();
      const camera=page.frameLocator(".pai-avatar-modal iframe");
      await camera.locator('[data-style="1"]').click();
      await camera.locator("#capture").click();
      await camera.locator("#save").click();
      await visible(".pai-motion > .avatar[data-avatar-mode=photo]");
      await page.locator(".toast-close").click();
    }
    const avatar=page.locator(".pai-motion > .avatar img").first();
    const src=await avatar.getAttribute("src");
    for(const phase of ["online","offline","restored"]){
      const off=phase==="offline";
      if(phase!=="online"){
        Object.assign(node,{online:!off,host_ready:!off});
        state.onboarding.ready_host_node_ids=off?[]:[node.node_id];
        Object.assign(pai,{online:!off,host_online:!off,availability:off?"host_offline":"ready",
          effective_chat:off?null:v.complete.body.bots[0].effective_chat});
        await afterSync(()=>emit("node.updated"));
      }
      await page.waitForFunction(off=>document.querySelector(".pai-motion > .avatar img")?.hasAttribute("data-offline")===off,off);
      assert.equal(await avatar.getAttribute("src"),src);
      assert.equal(await page.locator(".pai-origin,.host-issue,.user-avatar [data-offline]").count(),0);
      if(phone){
        await shot(prefix+"-"+phase+"-chat");
        await info();
      }else assert.equal(await input.inputValue(),draft);
      const badge=page.locator(".member-profile-heading .pai-offline");
      assert.equal(await badge.count(),off?1:0);
      if(off)assert.equal(await badge.innerText(),en?"Offline":"离线");
      const images=page.locator(".sidebar-pai-main img,.pai-motion > .avatar img");
      await images.evaluateAll(imgs=>Promise.all(imgs.map(img=>img.decode())));
      assert(await images.evaluateAll((imgs,off)=>imgs.length>=2 && imgs.every(img=>img.naturalWidth &&
        getComputedStyle(img).filter===(off?"grayscale(1)":"none") && getComputedStyle(img).opacity==="1"),off));
      await shot(prefix+"-"+phase);
      if(off){
        if(width===1440 && !en){
          await page.evaluate(()=>{
            const badge=document.querySelector(".pai-offline"), avatars=[...document.querySelectorAll(".avatar img")];
            window.flicker=false;
            window.watch=new MutationObserver(()=>{
              if(!badge.isConnected || avatars.some(img=>!img.isConnected || !img.hasAttribute("data-offline")) ||
                 document.querySelector(".host-issue"))window.flicker=true;
            });
            window.watch.observe(document.body,{childList:true,subtree:true,attributes:true});
          });
          for(let i=0;i<5;i++)await afterSync(()=>{emit("node.updated");emit("bot.updated");});
          online=false;
          for(const stream of streams)stream.end();
          await page.waitForTimeout(400);
          assert.equal(await page.locator(".host-profile").getByText("确认中").count(),0);
          online=true;
          await afterSync(()=>{for(const stream of streams)stream.end();});
          assert(!await page.evaluate(()=>{window.watch.disconnect();return window.flicker;}));
        }
        pai.name=en?"Ella · Long name for Friday design reviews":"艾拉的设计评审与产品交付工作记录";
        await afterSync(()=>emit("bot.updated"));
        await page.locator(".member-profile-heading strong").filter({hasText:pai.name}).waitFor();
        assert(await badge.evaluate(el=>el.previousElementSibling.scrollWidth>el.previousElementSibling.clientWidth &&
          el.getBoundingClientRect().right<=el.nextElementSibling.getBoundingClientRect().left));
        await shot(prefix+"-long");
        pai.name="艾拉";
        await afterSync(()=>emit("bot.updated"));
      }
      if(phone)await page.locator(".phone-pai .panel-close").click();
    }
    if(phone)return;
    if(await page.locator("dialog[open] .bot-panel").count())await page.keyboard.press("Escape");
    const tabs=page.locator(".session-tabs"), toggle=page.locator(".workspace-titlebar-leading > .icon-button").last();
    const add=button(en?"New chat":"新建会话");
    await add.click();
    const temporary=tabs.locator("[data-temporary]");
    await temporary.waitFor();
    for(const folded of [false,true]){
      await shot(prefix+(folded?"-folded":"-tabs"));
      const header=await tabs.evaluate(el=>{
        const bar=el.closest("header"), region=node=>getComputedStyle(node).getPropertyValue("-webkit-app-region");
        return {
          inset:el.firstElementChild.getBoundingClientRect().left-el.parentElement.getBoundingClientRect().left,
          drag:region(bar), controls:[...bar.querySelectorAll("button,.session-tab")].every(node=>region(node)==="no-drag")
        };
      });
      assert.equal(header.inset,8);
      if(electron)assert(header.drag==="drag" && header.controls);
      await toggle.click();
      await page.locator(folded?".app-shell:not(.sidebar-folded)":".app-shell.sidebar-folded").waitFor();
    }
    await tabs.getByText(chat.title,{exact:true}).click();
    assert.equal(await input.inputValue(),draft);
    await temporary.waitFor({state:"detached"});
    await add.click();
    await temporary.locator(".session-tab-close").click();
    await temporary.waitFor({state:"detached"});
  };
  const close=async()=>{
    try{await app.close();}finally{fs.rmSync(profile,{recursive:true,force:true});}
    assert.deepEqual(errors,[]);
  };
  posts=[];patches=[];reads=0;
  if(inspector){
    try {
      const size=async(width,height)=>{
        if(electron)await app.evaluate(({BrowserWindow},bounds)=>BrowserWindow.getAllWindows()[0].setContentSize(...bounds),[width,height]);
        else await page.setViewportSize({width,height});
        await page.waitForFunction(w=>innerWidth===w,width);
      };
      for(const en of [false,true]){
        await size(1210,834);
        switchTo("complete");
        const chat=state.sessions[0],node=state.nodes[0],pai=state.bots[0];
        node.name="Home Studio";
        const model={provider:"openai",engine:"codex",model:"gpt-6.3-astra",reasoning_effort:"high",speed:"fast",inherited:true,inherited_from:"device"};
        Object.assign(node,{model_catalog:[{...model,model_label:"GPT-6.3 Astra",supports_chat:true,thinking_levels:["high"],speed_levels:["fast"]}],effective_chat_model:model});
        Object.assign(pai,{name:en?"Exhibition planning and museum education research assistant":"展览策划",kind:"member",
          summary:en?"Collect regional exhibition schedules and organize them by date.":"收集各地展览资料，按举办时间归纳。",effective_chat_model:model});
        chat.title=en?"Spring exhibition":"春季展览";
        chat.messages=Array.from({length:30},(_,i)=>({id:(i+1).toString(16).padStart(32,"0"),role:i%2?"assistant":"user",
          content:i===29?(en?"It opens on March 8 at 10 am.":"3 月 8 日上午 10 点开幕。"):i===28?(en?"When does the spring exhibition open?":"春季展览哪天开幕？"):
            (i+1)+" · "+(en?"Check opening hours, accessibility and availability for the guided tours.":"请核对场馆的开放时间、无障碍设施和各个导览时段的剩余名额。").repeat(2),
          created_at:new Date(Date.now()-(30-i)*60000).toISOString()}));
        await go(en);
        await visible(".assistant-message");
        const input=page.locator(".chat-area textarea").last(), panel=page.locator(".bot-panel");
        const draft=en?"Save the opening time":"把开幕时间记下来";
        const toggle=page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/});
        const open=()=>touch?toggle.tap():toggle.click();
        await input.fill(draft);
        if(!await panel.isVisible())await open();
        await visible(".host-profile .model-row");
        if(electron)assert(await page.locator(".bot-workspace > .bot-panel").isVisible());
        const prefix=(electron?"electron":touch?"touch":"chrome")+(en?"-en-dark":"-zh-light");
        await shot(prefix+"-wide");
        if(!touch){
          const send=page.locator(".chat-area .send-button:enabled");
          const style=()=>send.evaluate(el=>{
            const css=getComputedStyle(el);
            return [css.backgroundColor,css.color,css.boxShadow!=="none"];
          });
          assert.deepEqual(await style(),[en?"rgb(99, 111, 224)":"rgb(94, 106, 210)","rgb(255, 255, 255)",true]);
          await send.hover();
          assert.equal((await style())[0],en?"rgb(113, 124, 240)":"rgb(81, 93, 196)");
          await page.mouse.move(0,0);
        }
        if(electron){
          await size(1199,834);
          await visible("dialog.drawer-right[open] .bot-panel");
          await shot(prefix+"-drawer");
          await page.keyboard.press("Escape");
          await panel.waitFor({state:"detached"});
          await size(1200,834);
          await open();
          await visible(".bot-workspace > .bot-panel");
          assert.equal(await input.inputValue(),draft);
          continue;
        }
        assert.equal(await page.locator("dialog[open]").count(),0);
        const check=async(list)=>{
          await visible(".bot-workspace > .bot-panel:not(.phone-pai)");
          await page.locator(".context-sidebar").waitFor({state:list?"visible":"hidden"});
          const chat=await page.locator(".chat-area").boundingBox(), info=await panel.boundingBox();
          assert.equal(chat.x+chat.width,info.x);
          assert.equal(await page.locator(".context-sidebar").isVisible(),list);
          const actions=await page.locator(".workspace-titlebar-actions").boundingBox();
          assert(actions.x+actions.width<=info.x);
          assert.equal(await input.inputValue(),draft);
          assert(await input.evaluate(el=>el===document.activeElement));
        };
        await check(true);
        const view=page.locator(".chat-scroll");
        await view.evaluate(el=>new Promise(done=>{
          el.addEventListener("scroll",()=>done(),{once:true});
          el.scrollTop=el.scrollHeight/2;
        }));
        const anchor=await view.evaluate(el=>[...el.querySelectorAll("[data-message-id]")].find(m=>m.getBoundingClientRect().top>=el.getBoundingClientRect().top).dataset.messageId);
        await size(834,1210);
        await check(false);
        await shot(prefix+"-portrait");
        await size(768,720);
        await check(false);
        await size(touch?390:510,720);
        await visible(".phone-pai");
        assert(!await input.isVisible());
        await shot(prefix+"-single");
        await panel.locator(".panel-close").click();
        await visible(".chat-area");
        assert.equal(await input.inputValue(),draft);
        await open();
        await size(1210,834);
        await check(true);
        const message=page.locator('[data-message-id="'+anchor+'"]');
        const box=await message.boundingBox(),viewport=await view.boundingBox();
        assert(box.y+box.height>=viewport.y && box.y<viewport.y+viewport.height);
        await input.click();
        await page.keyboard.type("!");
        assert.equal(await input.inputValue(),draft+"!");
        await page.keyboard.press("Backspace");
        assert(await panel.isVisible());
        await panel.locator(".model-row").click();
        await visible("dialog[open] .model-fields");
        await page.keyboard.press("Escape");
        await page.locator("dialog[open]").waitFor({state:"detached"});
        await panel.getByText(en?"Chat history":"会话记录",{exact:true}).click();
        await shot(prefix+"-history");
        await panel.getByText(chat.title,{exact:true}).first().click();
        await panel.waitFor({state:"detached"});
        assert.equal(await input.inputValue(),draft);
        await size(1000,695);
        await open();
        Object.assign(node,{online:false,host_ready:false});
        state.onboarding.ready_host_node_ids=[];
        Object.assign(pai,{online:false,host_online:false,availability:"host_offline",effective_chat:null});
        await afterSync(()=>emit("node.updated"));
        await visible(".member-profile-heading .pai-offline");
        assert.equal(await panel.locator(".member-profile .avatar").count(),0);
        assert.equal(await page.locator(".pai-motion > .avatar img").first().evaluate(img=>getComputedStyle(img).filter),"grayscale(1)");
        await shot(prefix+"-offline");
      }
    } finally {await close();}
    return;
  }
  if(notice){
    try {
      for(const [i,start] of ["other","draft","devices","session","center"].entries()){
        const en=i===1;
        const width=en?960:1280;
        if(electron)await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setSize(w,840),width);
        else await page.setViewportSize({width,height:840});
        noticeTarget=undefined;
        switchTo("complete");
        const other="d".repeat(32),id="f".repeat(32);
        if(start==="center")state.collaborations=[{id:"check",status:"waiting_user",to_bot_id:bot,target_session_id:id,title:"确认方案"}];
        state.bots.push({...state.bots[0],id:other,name:"Review",kind:"member"});
        state.nodes[0].host_bot_ids.push(other);
        state.sessions.push({...state.sessions[0],id:"e".repeat(32),bot_id:other,title:"Another chat"});
        await go(en);
        await paiStatus.filter({hasText:/在线|Online/}).waitFor();
        if(start==="other")await page.locator(".sidebar-session-row").filter({hasText:"Another chat"}).click();
        if(start==="draft")await button("New chat").click();
        if(start==="devices")await button("设备").click();
        if(start==="draft")await visible(".session-tab.active[data-temporary]");
        if(start==="other")await page.locator(".session-tab.active").filter({hasText:"Another chat"}).waitFor();
        if(start==="devices")await visible(".device-node-card");
        if(start==="session")await page.locator(".session-tab.active").filter({hasText:"Weekly notes"}).waitFor();
        const reply=en?"Latest reply":"最新回复";
        noticeTarget={...state.sessions[start==="devices"?1:0],id,title:en?"Original chat":"原会话",
          messages:[{id:"1".repeat(32),role:"assistant",status:"sent",content:reply,created_at:new Date().toISOString()}]};
        if(start==="center"){
          heldRead=undefined;
          await page.locator(".notification-trigger").click();
          await page.locator(".notification-item").filter({hasText:"确认方案"}).click();
        } else {
          const event={event_id:String(++seq),type:"notice.ready",resource_type:"session",resource_id:id,user_id:account.user_id,
            payload:{notice_id:String(i+1).repeat(32),bot_id:noticeTarget.bot_id,session_id:id,title:"PaiCo",body:"Reply"}};
          for(const stream of streams)stream.write("event: notice.ready\ndata: "+JSON.stringify(event)+"\n\n");
          await page.waitForFunction(()=>window.noticeReady || !!window.notice?.onclick);
          let release;
          heldRead=new Promise(resolve=>{release=resolve;});
          const read=page.waitForRequest(r=>r.url().includes("/workspace/delta?") && r.url().includes(id));
          if(electron)await app.evaluate(hide=>{
            if(hide)global.win.hide();
            global.notice.emit("click");
            if(!global.win.isVisible())throw Error("Notification did not reveal the window");
          },start==="draft");
          else await page.evaluate(()=>window.notice.onclick());
          try{
            await read;
            // A foreground SSE handshake invalidates the in-flight host snapshot.
            if(start==="other"){
              const ready=page.waitForRequest(r=>r.url().endsWith("/workspace/streams"));
              for(const stream of streams)stream.write("event: ready\ndata: "+JSON.stringify(sse.events[0].data)+"\n\n");
              await ready;
            }
          }finally{release();}
        }
        await page.locator(".session-tab.active:not([data-temporary])").filter({hasText:noticeTarget.title}).waitFor();
        await page.locator(`.bot-workspace[data-session-id="${id}"] .assistant-message`).getByText(reply,{exact:true}).waitFor();
        await shot((electron?"electron":"chrome")+"-notice-"+start);
      }
      return;
    } finally {noticeTarget=undefined;await close();}
  }
  if(process.argv.includes("--setup")){
    const setup=page.locator(".pai-setup");
    const check=async(stage,failed=false)=>{
      await setup.locator(failed?"button.secondary":"[role=status]").waitFor();
      await shot((electron?"electron-":"chrome-")+stage);
      assert.equal(await setup.locator("button,a,[tabindex],[role=button]").count(),failed?2:0);
      if(!failed)assert.doesNotMatch(await setup.ariaSnapshot(),/删除派派|Delete Pai|重试|Retry/);
      assert(await setup.evaluate(el=>{
        const main=el.parentElement, area=main.getBoundingClientRect();
        const top=el.previousElementSibling?.getBoundingClientRect().bottom??area.top+main.clientTop;
        const items=[...el.children].map(child=>child.getBoundingClientRect());
        return items.every(r=>Math.abs(r.left+r.right-2*(area.left+main.clientLeft)-main.clientWidth)<=2) &&
          Math.abs(items[0].top+items.at(-1).bottom-top-area.bottom)<=2;
      }));
    };
    try {
      switchTo("first",true);mode="async";await go(false);
      await newPai.click();await form.waitFor();await name();
      await check("initializing");
      await button("收起左侧栏").click();await check("folded");
      if(!electron)await page.setViewportSize({width:390,height:844});
      Object.assign(state.bots[0],{setup_status:"failed",setup_error:"设备已离线"});
      emit("bot.updated");await check("failed",true);
      const retried=page.waitForResponse(r=>r.url().endsWith("/retry-setup"));
      await setup.locator(".secondary").click();await retried;await check("retry");
      state.bots[0].setup_status="ready";emit("bot.updated");
      await visible(".chat-area textarea");
      assert.equal(await setup.count(),0);
      return;
    } finally {await close();}
  }
  if(process.argv.includes("--presence")){
    try {
      for(const width of electron?[1440,1024]:[1440,768,390])for(const en of [false,true])await verifyPresence(width,en);
      return;
    } finally {await close();}
  }
  try {
    if(resume){
      const managed=process.argv.includes("--managed");
      if(managed)assert(extension,"Set SKIFF_QA_HOST_FIXTURE for managed device details");
      const stress=async(label,selectors)=>{
        for(const selector of selectors)await visible(selector);
        await page.waitForTimeout(450);
        await page.evaluate(selectors=>{
          const nodes=selectors.flatMap(s=>Array.from(document.querySelectorAll(s)));
          const values=nodes.map(el=>el.matches(".app-shell,.node-detail-main,dialog") ? null : el.textContent);
          const controls=[...document.querySelectorAll(".app-shell button,dialog button")];
          const style=b=>[b.disabled,getComputedStyle(b).opacity].join(":");
          const initial=controls.map(style);
          const counts={removed:0,changed:0,disabled:0,opacity:0,notice:0,frames:0};
          const observer=new MutationObserver(records=>{
            for(const r of records){
              if(r.attributeName==="disabled")counts.disabled++;
              for(const n of r.removedNodes)if(nodes.some(el=>n===el||n.contains(el)))counts.removed++;
              for(const n of r.addedNodes)if(n instanceof Element && (n.matches(".device-notice,.offline-connection,.loading,.skeleton")||
                n.querySelector(".device-notice,.offline-connection,.loading,.skeleton")))counts.notice++;
            }
          });
          observer.observe(document.body,{attributes:true,attributeFilter:["disabled"],childList:true,subtree:true});
          let id;
          const frame=()=>{
            counts.frames++;
            if(nodes.some(el=>!el.isConnected||!el.getClientRects().length))counts.removed++;
            if(nodes.some((el,i)=>values[i]!==null && el.textContent!==values[i]))counts.changed++;
            if(controls.some((el,i)=>!el.isConnected||style(el)!==initial[i]))counts.opacity++;
            if(/确认中…|正在载入|正在重连|Loading…|Checking…|Reconnecting…|Retry now/.test(document.body.innerText))counts.notice++;
            id=requestAnimationFrame(frame);
          };
          frame();
          window.finishResume=()=>{cancelAnimationFrame(id);observer.disconnect();return counts;};
        },selectors);
        for(let i=0;i<6;i++){
          let release;
          holdSnapshot=new Promise(done=>{release=done;});
          const started=page.waitForRequest(r=>r.url().includes("/workspace/delta"));
          const connected=page.waitForRequest(r=>r.url().includes("/notifications/stream"));
          failSnapshot=i===3;
          const failed=failSnapshot && page.waitForResponse(r=>r.url().includes("/workspace/delta") && r.status()===503);
          const updated=page.waitForResponse(r=>r.url().includes("/workspace/delta") && r.ok());
          const quota=label.endsWith("-space") && page.waitForResponse(r=>r.url().endsWith(extension.detailPath));
          online=false;
          try {
            if(i%3===2)for(const stream of streams)stream.end();
            await page.evaluate(i=>{
              window.dispatchEvent(new Event("blur"));
              if(i%3!==1){
                Object.defineProperty(document,"hidden",{value:true,configurable:true});
                document.dispatchEvent(new Event("visibilitychange"));
                window.power(false);
                delete document.hidden;
                document.dispatchEvent(new Event("visibilitychange"));
                window.power(true);
              }
              window.dispatchEvent(new Event("focus"));
            },i);
            await Promise.all([connected,started]);
            await page.waitForTimeout(80);
            if(!i)await shot(label+"-pending");
            online=true;
            for(const stream of streams)stream.write("event: ready\ndata: "+JSON.stringify(sse.events[0].data)+"\n\n");
          } finally {release();holdSnapshot=undefined;online=true;}
          if(failed){await failed;failSnapshot=false;}
          await updated;
          if(quota)await quota;
          await page.waitForTimeout(340);
        }
        const result=await page.evaluate(()=>window.finishResume());
        console.log(label,result);
        assert(result.frames>10);
        assert.deepEqual(result,{removed:0,changed:0,disabled:0,opacity:0,notice:0,frames:result.frames});
      };
      for(const en of [false,true]){
        const width=en?(electron?940:390):1280;
        if(electron)await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setSize(w,900),width);
        else await page.setViewportSize({width,height:900});
        const label=[managed?"managed":"public",electron?"electron":"web",width,en?"dark":"light"].join("-");
        switchTo("complete");
        const desk=state.nodes[0],gib=1024**3;
        state.onboarding.extensions["node.list.banner"]=managed;
        desk.metrics={cpu_percent:34,memory_used_bytes:6*gib,memory_total_bytes:16*gib,disks:["Studio HD","Media"].map(name=>({name,id:name,total_bytes:128*gib,used_bytes:64*gib,free_bytes:64*gib}))};
        desk.tools=[{id:"github",name:"GitHub",manageable:true,installed:true,logged_in:true,status:"logged_in",account_label:"demo"}];
        desk.model_catalog=[];
        desk.agents[0].quota={windows:[{name:"5h",used_percent:32}]};
        desk.agent_probes=[{engine:"codex",managed:true,found:true,runnable:true,available:true,status:"ready"}];
        if(electron)await page.addInitScript(rows=>{window.catalog=rows;},desk.agent_probes);
        state.sessions[0].messages=[{id:"2".repeat(32),role:"assistant",content:en?"Ready to review":"请查阅本周笔记",created_at:new Date().toISOString()}];
        await go(en);
        if(width<768)await page.locator(".sidebar-pai-main").first().click();
        const draft=page.locator(".chat-area textarea").last();
        await draft.fill("draft 844");
        await stress(label+"-chat",[".app-shell",".assistant-message",".chat-area textarea",".send-button:enabled"]);
        assert.equal(await draft.inputValue(),"draft 844");
        if(width<768)await page.locator(".mobile-list-button").click();
        await button(en?"Devices":"设备").click();
        if(managed)await visible(extension.banner);
        if(width<768 && managed)await stress(label+"-banner",[".device-node-card",extension.banner]);
        await page.locator(".device-node-card").first().click();
        await visible(".device-secrets");
        await visible(".agent-quota-line");
        await page.locator(".device-models .model-row").first().click();
        await stress(label+"-device",[".app-shell",".node-detail-main",".device-runtime",".storage-bar",".agent-quota-line",".device-tool",".device-secrets","dialog[open]",...(width>=768?[".device-node-card"]:[]),...(width>=768&&managed?[extension.banner]:[])]);
        await page.keyboard.press("Escape");
        desk.metrics.cpu_percent=73;
        await afterSync(()=>emit("node.updated"));
        await page.locator(".device-runtime").getByText("CPU 73%").waitFor();
        assert.equal(await page.locator(".device-disks .storage-bar").count(),2);
        await shot(label+"-changed");
        if(managed){
          switchTo("complete");
          const node_id=extension.nodeId;
          state.nodes.push({...v.managed.body.nodes[0],node_id,name:"Space",owned:true,managed_models:true,
            is_cloud_pc:true,model_catalog:[],tools:desk.tools});
          state.onboarding.configured_host_node_ids.push(node_id);
          state.onboarding.ready_host_node_ids.push(node_id);
          Object.assign(state.onboarding.extensions,{node_detail:true,"node.list.banner":true});
          space={...extension.detail,node_id,enabled:true,owner:account.user_id,model_catalog:[],
            storage_quota_bytes:5*gib,storage_used_bytes:gib,storage_pai_bytes:gib/2,extensions:state.onboarding.extensions};
          await go(en);
          await button(en?"Devices":"设备").click();
          await page.locator(".device-node-card").filter({hasText:en?extension.en:extension.zh}).first().click();
          const add=page.locator(".device-secrets .node-add-agent");
          await add.waitFor();
          assert.equal(await add.getAttribute("aria-label"),en?"Add environment variable":"添加环境变量");
          await stress(label+"-space",[".storage-meter",".storage-bar",".storage-legend",".device-models .model-row",
            ".device-secrets .node-add-agent",".device-secrets .agent-help"]);
          await add.click();
          await visible(".device-secret-dialog");
          await shot(label+"-space-add");
          await page.keyboard.press("Escape");
          space.storage_pai_bytes=gib/4;
          await afterSync(()=>emit("profile.updated"));
          await page.locator(".storage-legend").getByText(/256 MiB/).waitFor();
          await shot(label+"-space-changed");
        }
      }
      return;
    }
    if(process.argv.includes("--models")){
      const managed=process.argv.includes("--managed");
      for(const en of [false,true]){
        const width=electron?(en?940:1280):(en?390:1280);
        if(electron)await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setSize(w,840),width);
        else await page.setViewportSize({width,height:844});
        switchTo("complete");
        patches=[];
        const node=state.nodes[0],pai=state.bots[0],prefix=[managed?"managed":"physical",electron?"desktop":"web",en?"en":"zh"].join("-");
        if(managed){
          Object.assign(node,{device_type:"cloud",is_cloud_pc:true,managed_models:true,default_chat_engine:"managed"});
          state.onboarding.extensions.node_detail=true;
          pai.effective_chat=null;
        }
        const base={provider:"openai",...(!managed && {engine:"codex"}),model:"gpt-6.3-astra"};
        const choice={...base,thinking:"medium",speed:"standard"};
        const effective={...choice,reasoning_effort:"medium",inherited:true,inherited_from:managed?"platform":"device"};
        const option={...base,agent:managed?"pi-agent":undefined,provider_label:"OpenAI",model_label:"GPT-6.3 Astra",
          thinking_levels:["low","medium","high","xhigh","max","ultra","persistent","next_v1","next_v2"],
          speed_levels:["priority","fast"],supports_chat:true,supports_worker:true};
        Object.assign(node,{model_catalog:[option],default_chat_model:managed?null:choice,effective_chat_model:managed?null:effective,default_worker_model:choice});
        Object.assign(pai,{chat_model:null,effective_chat_model:effective});
        await go(en);
        await paiStatus.waitFor();
        if(width===390)await page.locator(".sidebar-pai-main").first().click();
        if(!await page.locator(".host-profile").isVisible())await page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/}).first().click();
        const memory=page.locator(".host-profile .host-origin").filter({hasText:/长期记忆|Long-term memory/});
        await memory.getByText(/2026/).waitFor();
        assert.equal(await memory.locator("a,button,input,textarea,[role=button]").count(),0);
        assert.equal(reads,0);
        const row=page.locator(".host-profile .model-row"),selects=page.locator(".model-fields select"),save=page.locator("dialog .primary");
        const fields=[managed?"Pi":"Codex",option.model_label,en?"Medium":"中"];
        const fastSwitch=page.locator(".model-fields [role=switch]");
        const check=async()=>{
          await page.getByTitle(fields.join(" · "),{exact:true}).waitFor();
          await row.click();
          assert.deepEqual(await selects.evaluateAll(items=>items.map(el=>el.selectedOptions[0].text)),fields);
          assert.doesNotMatch(await selects.first().innerText(),/跟随|default/i);
          assert.equal(await row.locator(".service-mark").count(),1);
          assert(await save.isDisabled());
        };
        await page.getByTitle(fields.join(" · "),{exact:true}).waitFor();
        const measure=async(fast,long=false)=>{
          assert.equal(await row.locator(".model-fast").count(),Number(fast));
          assert.equal(await row.locator(".model-source").count(),0);
          await row.locator(".lucide-chevron-right").waitFor();
          assert.equal(await row.locator(".lucide-box").count(),0);
          const result=await row.evaluate(el=>{
            const r=el.getBoundingClientRect(),value=el.querySelector(".model-value");
            const pane=el.closest(".bot-panel");
            const inside=[...el.querySelectorAll("span,svg,i")].every(n=>[...n.getClientRects()].every(b=>
              b.left>=r.left-1 && b.right<=r.right+1 && b.top>=r.top-1 && b.bottom<=r.bottom+1));
            return {pane:pane.offsetWidth,inside,full:el.getAttribute("aria-label").endsWith(el.title)};
          });
          assert(result.inside && result.full);
          if(!en)assert(result.pane>=280 && result.pane<=300);
          if(long)assert.match(await row.innerText(),/Extra long/);
        };
        if(!en)await page.locator(".bot-panel:visible").evaluate(el=>(el.closest("dialog")||el).style.width="296px");
        await measure(false);
        await shot(prefix+"-initial");
        await check();
        assert.equal(await fastSwitch.getAttribute("aria-checked"),"false");
        await page.getByText(en?"Fast mode uses quota faster":"快速模式会加快用量／额度消耗").waitFor();
        assert.equal(await page.locator(".model-fields .model-fast").count(),0);
        await shot(prefix+"-editor");
        assert.equal(await selects.first().locator("[data-mark]").count(),1);
        await selects.first().click();
        await shot(prefix+"-channels");
        await page.keyboard.press("Escape");
        for(let i=0;i<5;i++)await afterSync(()=>emit("node.updated"));
        await fastSwitch.click();
        await save.click();
        await page.getByTitle([...fields,en?"Fast":"快速"].join(" · "),{exact:true}).waitFor();
        await measure(true);
        await shot(prefix+"-fast");
        await row.click();
        assert.equal(await fastSwitch.getAttribute("aria-checked"),"true");
        assert(await save.isDisabled());
        await shot(prefix+"-reopened");
        await page.locator("dialog:has(.model-fields) header button").click();
        assert.deepEqual(patches,[[{chat_model:{...choice,speed:"fast"}},"1","r1"]]);
        node.model_catalog=[{...option,speed_levels:["priority"]}];
        pai.effective_chat_model=effective;
        await afterSync(()=>emit("node.updated"));
        await check();
        await page.locator("dialog:has(.model-fields) header button").click();
        node.model_catalog=[{...option,speed_levels:["standard","fast"]}];
        pai.effective_chat_model={...effective,speed:"standard"};
        await afterSync(()=>emit("node.updated"));
        await measure(false);
        await shot(prefix+"-standard");
        await check();
        assert.equal(await fastSwitch.getAttribute("aria-checked"),"false");
        await page.locator("dialog:has(.model-fields) header button").click();
        node.model_catalog=[{...option,model_label:"Extra long multilingual model name for a narrow inspector"}];
        pai.effective_chat_model=effective;
        await afterSync(()=>emit("node.updated"));
        await row.evaluate(el=>el.style.fontSize="20px");
        await measure(false,true);
        await shot(prefix+"-long");
        await row.click();
        await page.locator(".model-fields").evaluate(el=>el.querySelectorAll("label,select").forEach(node=>node.style.fontSize="22px"));
        await fastSwitch.click();
        await shot(prefix+"-large");
        const levels=selects.nth(2);
        assert.deepEqual(await levels.locator("option").evaluateAll(ns=>ns.slice(-2).map(n=>n.text)),["next_v1","next_v2"]);
        await levels.selectOption("next_v2");
        await save.click();
        await row.getByText("next_v2").waitFor();
        assert.equal(patches[1][0].chat_model.thinking,"next_v2");
        await shot(prefix+"-future");
        node.model_catalog=[];
        node.default_chat_model=node.effective_chat_model=pai.effective_chat_model=null;
        await afterSync(()=>emit("node.updated"));
        await row.getByText(en?"Unavailable":"不可用").click();
        assert.equal(await selects.count(),0);
        assert(await save.isDisabled());
        await shot(prefix+"-unavailable");
        await page.locator(".model-reset").click();
        assert.equal(patches.length,2);
        await save.click();
        await row.getByText(en?"No models available":"没有可用模型").waitFor();
        assert.deepEqual(patches.slice(2),[[{chat_model:null},"1","r1"]]);
        console.log(prefix,"saved future effort, withdrew unavailable override");
      }
      return;
    }
    if(surface){
      const dark=surface.includes("-dark-"), narrow=surface.endsWith("-390");
      const width=narrow?390:1280, height=narrow?844:1040;
      if(electron)await app.evaluate(({BrowserWindow},size)=>BrowserWindow.getAllWindows()[0].setContentSize(...size),[width,height]);
      else await page.setViewportSize({width,height});
      switchTo("complete");
      const desk=state.nodes[0], gib=1024**3;
      desk.metrics={disk_total_bytes:960*gib,disk_used_bytes:241*gib};
      desk.model_catalog=[];
      desk.agents[0].model="";
      desk.agents[0].quota={windows:[{name:"7d",used_percent:22,resets_at:new Date(Date.now()+156*3600000).toISOString()}]};
      if(narrow){
        desk.agents.push({...desk.agents[0],id:"8".repeat(32),engine:"claude",name:"Claude Code · Cross-platform development workspace"});
        desk.agent_probes.push({...desk.agent_probes[0],engine:"claude"});
      }
      if(!electron && narrow)desk.agent_probes=[];
      if(electron)await page.addInitScript(rows=>{
        if(location.protocol!=="http:")return;
        window.catalog=rows;
        window.skiffDesktop.folderPermissionsList=async()=>({supported:true,entries:["desktop","documents","downloads"].map(kind=>({kind,id:kind,status:"unchecked"}))});
        window.skiffDesktop.folderPermissionCheck=()=>{throw Error("Unexpected permission check");};
      },desk.agent_probes);
      await go(dark);
      await button(dark?"Devices":"设备").click();
      await page.locator(".device-node-card").first().click();
      await visible(".storage-bar");
      if(electron)await visible(".folder-permissions-list");
      const cards=page.locator(".node-detail-main .agent-compact-row");
      const codex=cards.filter({hasText:"Codex"});
      await codex.locator(".quota-reset").waitFor();
      assert(await codex.locator(".quota-track").isVisible());
      assert.equal(await codex.locator(".quota-percent").innerText(),"78%");
      assert.equal(await cards.count(),narrow?2:1);
      await cards.last().scrollIntoViewIfNeeded();
      await shot(surface);
      const more=codex.locator(".agent-more");
      await more.press("Enter");
      await visible(".agent-menu");
      await shot(surface+"-menu");
      await page.keyboard.press("Escape");
      await page.locator(".agent-menu").waitFor({state:"hidden"});
      assert(await more.evaluate(el=>el===document.activeElement));
      const panels=await page.locator(".device-disks,.folder-permissions-list,.node-detail-main .agent-compact-row").evaluateAll(nodes=>nodes.map(el=>{
        const {left,right}=el.getBoundingClientRect();
        const {backgroundColor,borderRadius,borderWidth,boxShadow,paddingLeft,paddingRight}=getComputedStyle(el);
        return {left,right,backgroundColor,borderRadius,borderWidth,boxShadow,paddingLeft,paddingRight};
      }));
      console.log(surface,JSON.stringify(panels));
      for(const panel of panels.slice(1))assert.deepEqual(panel,panels[0]);
      return;
    }
    if(process.argv.includes("--device-detail")){
      for(const dark of [false,true])for(const server of [false,true]){
        switchTo("complete");
        const desk=state.nodes[0];
        desk.device_type=server?"server":"desktop";
        if(server)desk.agents[0].model=dark?"  ":"";
        desk.model_catalog=[];
        Object.assign(desk.capabilities,{configure_agents:true,register_models:true});
        desk.tools=[{id:"github",name:"GitHub",manageable:true,installed:!server,logged_in:false,status:server?"not_installed":"signed_out"}];
        await page.setViewportSize({width:1120,height:1000});
        await go(dark);
        await button(dark?"Devices":"设备").click();
        await page.locator(".device-node-card").first().click();
        const add=page.locator(".node-add-tool");
        await add.waitFor();
        await add.scrollIntoViewIfNeeded();
        const label=[electron?"electron":"chrome",desk.device_type,dark?"dark":"light"].join("-");
        await shot(label);
        assert.equal(await page.locator(".model-register").count(),0);
        assert.equal(await page.locator(".device-tool").count(),server?0:1);
        assert.equal(await add.locator("xpath=ancestor::section").locator(".section-empty").count(),0);
        const positions=await page.evaluate(()=>[".node-detail-main .agent-help",".node-add-tool",".device-secrets"].map(s=>document.querySelector(s).getBoundingClientRect().top));
        assert(positions[0]<positions[1] && positions[1]<positions[2]);
      }
      return;
    }
    if(storage){
      const gib=1024**3;
      const first={id:"a",name:"Studio HD",used_bytes:80*gib,total_bytes:128*gib,free_bytes:48*gib};
      const second={id:"b",name:"Media",used_bytes:256*gib-1,total_bytes:256*gib,free_bytes:1};
      for(const dark of [false,true]){
        switchTo("complete");
        const desk=state.nodes[0];
        desk.metrics={disks:[first,second],disk_total_bytes:99*gib,disk_used_bytes:gib};
        desk.tools=[{id:"github",name:"GitHub",manageable:true,installed:true,logged_in:true,status:"logged_in",account_label:"demo"}];
        await page.setViewportSize(dark?{width:1024,height:960}:{width:1360,height:940});
        await go(dark);
        await button(dark?"Devices":"设备").click();
        await page.locator(".device-node-card").first().click();
        const group=page.locator(".device-disks"), title=group.locator("strong");
        await group.getByText(dark?"Free 1 B":"剩余 1 B").waitFor();
        assert.deepEqual(await title.allTextContents(),["Studio HD","Media"]);
        assert.equal(await group.locator(".storage-bar").count(),2);
        assert(!(await group.innerText()).includes("99 GiB"));
        const name=(electron?"electron":"web")+"-storage-"+(dark?"dark":"light");
        await shot(name);
        await button(dark?"About third-party tools":"第三方工具使用说明").click();
        const pop=page.locator(".agent-help-popup");
        await pop.waitFor();
        assert(await pop.evaluate(el=>{
          const r=el.getBoundingClientRect();
          return r.x>=0 && r.y>=0 && r.right<=innerWidth && r.bottom<=innerHeight;
        }));
        await shot(name+"-help");
        await page.keyboard.press("Escape");
        desk.metrics.disks=[second];
        await afterSync(()=>emit("node.updated"));
        assert.deepEqual(await title.allTextContents(),["Media"]);
        desk.metrics.disks=[first,second];
        await afterSync(()=>emit("node.updated"));
        assert.deepEqual(await title.allTextContents(),["Studio HD","Media"]);
      }
      return;
    }
    if(toolbox){
      switchTo("complete");
      const desk=state.nodes[0], cloud={...v.managed.body.nodes[0],owned:true};
      state.nodes.push(cloud);
      state.onboarding.ready_host_node_ids.push(cloud.node_id);
      state.onboarding.configured_host_node_ids.push(cloud.node_id);
      const install={engine:agentLogin?"claude":"agy",managed:true,found:false,runnable:false,status:"not_installed",progress:{action:"install",bytes:0,total:20}};
      Object.assign(desk,{name:"Studio",supports_terminal:true,model_catalog:[],tools:[{id:"github",name:"GitHub",manageable:true,installed:true,logged_in:true,status:"logged_in",account_label:"demo"}],
        agent_probes:[{engine:"codex",managed:true,found:true,runnable:false,status:"needs_login"},install]});
      if(brands){
        const chat={provider:"channel-7",engine:"codex",model:"gpt-6.3-sol"};
        const google={provider:"google",engine:"agy",model:"gemini-3-pro"};
        const worker={provider:"openai",engine:"pi-agent",model:"gpt-6.3-astra"};
        const common={supports_chat:true,supports_worker:true,thinking_levels:["high"],speed_levels:["standard","fast"]};
        Object.assign(desk.capabilities,{configure_agents:true,register_models:true});
        Object.assign(desk,{default_chat_model:{...chat,thinking:"high",speed:"fast"},default_worker_model:{...worker,thinking:"high",speed:"standard"},
          model_catalog:[{...common,...chat,provider_label:"飞天橙子",model_label:chat.model,custom_provider:true,thinking:"high",speed:"fast"},
            {...common,...chat,provider_label:"飞天橙子",model:"second",model_label:"Second",custom_provider:true},
            {...common,...worker,engine:"codex",provider_label:"OpenAI",model_label:worker.model},
            {...common,...worker,provider_label:"OpenAI",model_label:worker.model},
            {...common,...chat,engine:"pi-agent",provider_label:"飞天橙子",model_label:chat.model},
            {...common,...worker,provider:"xai",provider_label:"xAI",model:"grok-4",model_label:"Grok 4"},
            {...common,...google,provider_label:"Google",model_label:"Gemini 3 Pro",speed_levels:[]}],
          agent_probes:[desk.agent_probes[0],...["claude","agy","gemini","kimi","pi-agent","opencode","qwen"].map(engine=>
            ({engine,managed:true,found:true,available:true,runnable:true,status:"ready"}))]});
      }
      await page.addInitScript(rows=>{
        if(!window.skiffDesktop)return;
        window.catalog=rows;
        Object.assign(window.skiffDesktop,{workingFoldersList:async()=>["/demo"],workingFoldersAdd:async()=>[],workingFoldersRemove:async()=>[]});
      },desk.agent_probes);
      let sockets=0,deliver,closed,end,connected;
      await page.routeWebSocket(/\/ws\/terminal\//,ws=>{
        const engine=new URL(ws.url()).searchParams.get("login");
        assert(engine==="codex" || agentLogin && engine==="claude");
        sockets++;
        connected?.();
        closed=new Promise(resolve=>ws.onClose(resolve));
        end=async(error="expired")=>{ws.send(JSON.stringify({type:"terminal_close",error}));if(loginErrors)await ws.close({code:1000,reason:"fixture"});};
        // Captured from Codex 0.180.0 with a loopback issuer; normalize origin and force two hard wraps.
        const prompt="\r\nWelcome to Codex [v\x1b[90m0.180.0\x1b[0m]\r\n\x1b[90mOpenAI's command-line coding agent\x1b[0m\r\n\r\nFollow these steps to sign in with ChatGPT using device code authorization:\r\n\r\n1. Open this link in your browser and sign in to your account\r\n   \x1b[94mhttps://auth.openai.com/\r\ncodex/device\x1b[0m\r\n\r\n2. Enter this one-time code \x1b[90m(expires in 15 minutes)\x1b[0m\r\n   \x1b[94mDEMO-\r\n12345\x1b[0m\r\n\r\n\x1b[90mContinue only if you started this login in Codex. If a website or another person gave you this code, cancel.\x1b[0m\r\n\r\n";
        const output=engine==="codex"?prompt:"Open https://claude.ai/oauth/authorize?client_id=test&redirect_uri=fixture\r\n";
        deliver=()=>{for(let i=0;i<output.length;i+=7)
          ws.send(JSON.stringify({type:"terminal_output",data:Buffer.from(output.slice(i,i+7)).toString("base64")}));};
      });
      if(agentLogin){
        Object.assign(desk.tools[0],{logged_in:false,status:"logged_out",supports_remote_login:true,account_label:""});
        const initialCatalog=structuredClone(desk.model_catalog);
        const probe=desk.agent_probes[0];
        const dialog=page.locator("dialog[open]");
        const cancel=dialog.getByRole("button",{name:/取消登录|Cancel sign-in/});
        const keepOpen=async()=>{
          await page.mouse.click(2,2);
          await page.keyboard.press("Escape");
          await page.keyboard.press("Escape");
          assert(await cancel.isVisible());
        };
        const start=async name=>{
          const count=sockets;
          const opened=new Promise((resolve,reject)=>{
            const timeout=setTimeout(()=>reject(Error("Missing terminal")),7000);
            connected=()=>{clearTimeout(timeout);resolve();};
          });
          await page.locator(".managed-cli").filter({hasText:name}).getByRole("button",{name:/登录|Sign in/}).click();
          await visible("dialog .device-auth-spinner");
          await keepOpen();
          await opened;
          assert.equal(sockets,count+1);
          deliver();
          await visible("dialog a");
        };
        const measure=async name=>{
          await shot(name);
          const boxes=await dialog.evaluate(el=>[el,...[".modal-title","code",".device-tool-code button","a",".modal-footer button"].map(s=>
            el.querySelector(s))].map(n=>{
              const {x,y,width,height}=n.getBoundingClientRect();
              return [x,y,width,height];
            }));
          console.log(name,JSON.stringify(boxes));
          return boxes;
        };
        await page.addInitScript(()=>{
          Object.defineProperty(navigator,"clipboard",{value:{writeText:text=>{window.copied=text;}}});
          const close=WebSocket.prototype.close;
          window.terminalCloses=0;
          WebSocket.prototype.close=function(...args){
            if(this.url.includes("/ws/terminal/"))window.terminalCloses++;
            return close.apply(this,args);
          };
        });
        for(const dark of [false,true]){
          const prefix=(electron?"electron":"web")+(dark?"-en-dark":"-zh-light");
          await page.setViewportSize(dark?{width:820,height:540}:{width:1360,height:920});
          if(brands){
            desk.model_catalog=structuredClone(initialCatalog);
            desk.default_worker_model.engine="pi-agent";
          }
          Object.assign(probe,{status:"needs_login",runnable:false,available:false});
          await go(dark);
          await page.locator('.rail button[aria-label="'+(dark?"Devices":"设备")+'"]').click();
          await page.locator(".device-node-card").filter({hasText:"Studio"}).click();
          if(brands){
            const {checkMark}=require("./ServiceMark.audit.cjs");
            await visible(".managed-cli");
            await visible('.managed-cli [data-mark="codex"]');
            await visible('.device-models [data-mark="pi"]');
            await visible('.device-models [data-mark="codex"]');
            await shot(prefix+"-agents");
            const rows=page.locator(".device-models .model-row");
            await rows.nth(1).click();
            await visible(".model-fields select");
            await shot(prefix+"-worker");
            const fields=page.locator(".model-fields select");
            for(const [index,name] of ["channels","models"].entries()){
              await fields.nth(index).click();
              const image=await shot(prefix+"-"+name);
              if(index===0) {
                const sameName=fields.first().locator("option").filter({hasText:/^(Codex|Pi)$/});
                assert.deepEqual(await sameName.evaluateAll(items=>items.map(item=>item.dataset.mark)),["codex","pi"]);
                await checkMark(image,sameName.last(),"pi");
              }
              await page.keyboard.press("Escape");
            }
            const channels=fields.first();
            assert.equal(await channels.inputValue(),"pi-agent");
            await channels.selectOption("codex");
            assert.equal(await fields.nth(1).inputValue(),"");
            assert.equal(await channels.getAttribute("data-mark"),"codex");
            await fields.nth(1).selectOption(JSON.stringify(["codex","openai","gpt-6.3-astra"]));
            await fields.nth(2).selectOption("high");
            assert.equal(await page.locator(".model-fields [role=switch]").getAttribute("aria-checked"),"false");
            await shot(prefix+"-same-name");
            await page.locator("dialog .primary").click();
            await rows.nth(1).locator('[data-mark="codex"]').waitFor();
            await rows.nth(1).click();
            assert.equal(await channels.inputValue(),"codex");
            await shot(prefix+"-switched");
            await channels.selectOption("pi-agent");
            await fields.nth(1).click();
            await checkMark(await shot(prefix+"-grok"),fields.nth(1).locator('[data-mark="grok"]'),"grok");
            await page.keyboard.press("Escape");
            await channels.selectOption("agy");
            await fields.nth(1).selectOption(JSON.stringify(["agy","google","gemini-3-pro"]));
            assert.equal(await fields.count(),3);
            await shot(prefix+"-unsupported");
            await page.keyboard.press("Escape");
            const register=page.locator(".model-register");
            await page.locator(".device-models .model-row").last().click();
            await register.click();
            await channels.selectOption("codex");
            await page.locator('input[name="provider"]').fill("channel-8");
            await page.locator('input[name="provider_name"]').fill("Studio");
            await page.locator('input[name="model"]').fill("studio-1");
            await shot(prefix+"-register");
            await page.locator("dialog .primary").click();
            const receipt=page.locator("dialog .model-value");
            await receipt.waitFor();
            assert.match(await receipt.innerText(),/Studio 1/);
            assert.doesNotMatch(await receipt.innerText(),/标准|Standard/);
            assert.equal(await receipt.locator(".model-fast").count(),0);
            await shot(prefix+"-receipt");
            await page.keyboard.press("Escape");
            await page.locator(".device-models .model-row").last().click();
            await register.click();
            await channels.selectOption("codex");
            await fields.nth(1).selectOption("channel-7");
            await page.locator('input[name="provider_name"]').fill("Orange");
            await page.locator('input[name="model"]').fill("gpt-6.3-sol");
            const speed=page.locator(".model-fields [role=switch]");
            assert.equal(await speed.getAttribute("aria-checked"),"false");
            await speed.click();
            assert(await speed.evaluate(el=>el.getBoundingClientRect().bottom<=el.closest(".modal-body").getBoundingClientRect().bottom));
            await shot(prefix+"-rename");
            await page.locator("dialog .primary").click();
            await receipt.waitFor();
            assert.equal(await receipt.locator(".model-fast").count(),1);
            await page.keyboard.press("Escape");
            await rows.first().locator(".service-mark").waitFor();
            assert.equal(desk.default_worker_model.engine,"codex");
            assert.equal(desk.model_catalog[1].provider_label,"Orange");
            assert.equal(desk.model_catalog[4].provider_label,"飞天橙子");
            assert.equal(desk.default_chat_model.provider,"channel-7");
            await shot(prefix+"-readback");
            await start("Codex");
            await visible('dialog [data-mark="codex"]');
            await shot(prefix+"-login");
            await cancel.click();
            await closed;
            continue;
          }
          if(loginErrors){
            for(const [code,expected] of [["login_forbidden",/403/],["legacy fixture",/登录失败|Sign-in failed/],["",/登录会话已结束|Sign-in session ended/]]){
              await start("Codex");
              await end(code);
              await dialog.getByText(expected).waitFor();
              await keepOpen();
              assert.equal(await dialog.locator("code,a").count(),0);
              assert(!(await dialog.innerText()).includes("fixture"));
              if(code==="login_forbidden")await shot(prefix+"-forbidden");
              await cancel.click();
              console.log("PASS",prefix,code || "ended");
            }
            continue;
          }
          await page.locator(".device-tool .secondary").click();
          await visible("dialog code");
          await keepOpen();
          const github=await measure(prefix+"-github");
          await cancel.click();
          await page.locator(".device-tool .secondary").click();
          await visible("dialog code");
          const ready=state.onboarding.ready_host_node_ids;
          const pai=state.bots[0], original={...pai};
          Object.assign(desk,{online:false,host_ready:false});
          state.onboarding.ready_host_node_ids=[cloud.node_id];
          Object.assign(pai,{online:false,host_online:false,availability:"host_offline",effective_chat:null});
          await afterSync(()=>emit("node.updated"));
          await dialog.getByText(dark?"Waiting to reconnect…":"等待重新连接…").waitFor();
          assert.equal(await dialog.locator("code").count(),0);
          await keepOpen();
          await shot(prefix+"-reconnect");
          Object.assign(desk.tools[0],{logged_in:true,status:"logged_in",account_label:"demo"});
          await afterSync(()=>emit("node.updated"));
          await dialog.waitFor({state:"detached"});
          assert.equal(await page.locator('.toast[data-tone="success"]').filter({hasText:"GitHub"}).count(),1);
          Object.assign(desk,{online:true,host_ready:true});
          Object.assign(desk.tools[0],{logged_in:false,status:"logged_out",account_label:""});
          Object.assign(pai,original);
          state.onboarding.ready_host_node_ids=ready;
          await afterSync(()=>emit("node.updated"));
          await start("Codex");
          const boxes=await measure(prefix+"-codex");
          assert.deepEqual(boxes,github);
          assert.equal(await dialog.locator(".remote-terminal").count(),0);
          assert.equal(await dialog.locator("a").getAttribute("href"),"https://auth.openai.com/codex/device");
          await dialog.locator(".device-tool-code button").focus();
          await page.keyboard.press("Enter");
          assert.equal(await page.evaluate(()=>window.copied),"DEMO-12345");
          await page.keyboard.press("Tab");
          assert(await dialog.locator("a:focus").count());
          await page.keyboard.press("Tab");
          assert(await cancel.evaluate(el=>el===document.activeElement));
          await page.evaluate(()=>{
            window.code=document.querySelector("dialog code");
            Object.defineProperty(document,"hidden",{configurable:true,value:true});
            document.dispatchEvent(new Event("visibilitychange"));
          });
          await dialog.locator("code").waitFor({state:"hidden"});
          await keepOpen();
          await afterSync(()=>page.evaluate(()=>{
            delete document.hidden;
            document.dispatchEvent(new Event("visibilitychange"));
            window.dispatchEvent(new Event("focus"));
          }));
          await visible("dialog code");
          assert.equal(await dialog.locator(".device-auth-status").innerText(),dark?"Confirming authorization…":"正在确认授权…");
          await afterSync(()=>{Object.assign(probe,{status:"unavailable",reason:"auth_check"});emit("node.updated");});
          assert(await page.evaluate(()=>window.code===document.querySelector("dialog code")));
          await keepOpen();
          await end();
          await dialog.getByText(/登录失败|Sign-in failed/).waitFor();
          assert.equal(await dialog.locator("code,a").count(),0);
          await keepOpen();
          await cancel.click();
          await closed;
          assert.equal(await page.evaluate(()=>window.terminalCloses),1);
          await afterSync(()=>{Object.assign(probe,{status:"needs_login",reason:undefined});emit("node.updated");});
          await start("Codex");
          Object.assign(desk,{online:false,host_ready:false});
          state.onboarding.ready_host_node_ids=[cloud.node_id];
          Object.assign(pai,{online:false,host_online:false,availability:"host_offline",effective_chat:null});
          await afterSync(()=>emit("node.updated"));
          await dialog.getByText(dark?"Waiting to reconnect…":"等待重新连接…").waitFor();
          await keepOpen();
          await afterSync(()=>{Object.assign(probe,{status:"ready",available:true,runnable:true});emit("node.updated");});
          await dialog.waitFor({state:"detached"});
          await closed;
          assert.equal(await page.evaluate(()=>window.terminalCloses),2);
          const success=page.locator('.toast[data-tone="success"]').filter({hasText:"Codex"});
          await success.waitFor();
          assert.equal(await success.count(),1);
          await shot(prefix+"-success");
          Object.assign(desk,{online:true,host_ready:true});
          Object.assign(pai,original);
          state.onboarding.ready_host_node_ids=ready;
          Object.assign(install,{found:true,status:"needs_login",progress:undefined});
          await page.evaluate(rows=>{window.catalog=rows;},desk.agent_probes);
          await afterSync(()=>emit("node.updated"));
          await start("Claude");
          assert.equal(await dialog.locator("code,.device-tool-code button").count(),0);
          const manual=dialog.getByRole("button",{name:/继续交互登录|Continue interactive sign-in/});
          await manual.waitFor();
          await shot(prefix+"-url");
          await manual.click();
          await visible("dialog .remote-terminal");
          await dialog.getByRole("button",{name:/收起交互登录|Hide interactive sign-in/}).click();
          await cancel.click();
          await closed;
          assert.equal(await page.evaluate(()=>window.terminalCloses),3);
          if(electron){
            const previous=state;
            const local=attach();
            local.agent_probes=[{...probe,status:"needs_login",runnable:false,available:false}];
            await go(dark);
            await visible(".host-onboarding .managed-cli");
            await start("Codex");
            assert.deepEqual(await measure(prefix+"-setup"),github);
            await dialog.locator(".modal-title button").click();
            await closed;
            await visible(".host-onboarding .managed-cli");
            assert.equal(await page.evaluate(()=>window.terminalCloses),1);
            state=previous;
          }
        }
        return;
      }
      for(const dark of [false,true]){
        await page.setViewportSize(dark?{width:980,height:720}:{width:1360,height:920});
        await go(dark);
        await visible(".app-shell");
        const input=page.locator(".chat-area textarea").last();
        await input.fill("state-795");
        await page.evaluate(()=>{
          const mounted=[".app-shell",".chat-area",".session-tab-title",".chat-area textarea"].map(s=>document.querySelector(s));
          if(!mounted.every(Boolean))throw Error("Missing home fixture");
          const failures=window.home={detached:0,issue:0};
          window.homeWatch=new MutationObserver(records=>{
            if(mounted.some(n=>!n?.isConnected))failures.detached++;
            if(records.some(r=>[...r.addedNodes].some(n=>n instanceof Element && (n.matches(".host-issue") || n.querySelector(".host-issue")))))failures.issue++;
          });
          window.homeWatch.observe(document.body,{childList:true,subtree:true});
        });
        await afterSync(()=>emit("transfer.signal"));
        for(let step=0;step<10;step++){
          install.progress.bytes=step;
          await afterSync(()=>{
            for(const stream of streams)stream.write(": heartbeat\n\n");
            for(let i=0;i<12;i++){emit("node.updated");emit("bot.updated");}
          });
        }
        await afterSync(()=>{for(const stream of streams)stream.end();});
        const home=await page.evaluate(()=>{window.homeWatch.disconnect();return window.home;});
        assert.deepEqual(home,{detached:0,issue:0});
        assert.equal(await input.inputValue(),"state-795");
        console.log({home,transferReadback:true});
        Object.assign(install.progress,{bytes:0,total:20});
        await page.locator('.rail button[aria-label="'+(dark?"Devices":"设备")+'"]').click();
        await page.locator(".device-node-card").filter({hasText:"Studio"}).click();
        await visible(".managed-cli");
        const ticket=page.waitForResponse(r=>r.url().endsWith("/session-ticket"));
        await page.locator(".managed-cli").filter({hasText:"Codex"}).getByRole("button",{name:dark?"Sign in":"登录",exact:true}).click();
        await ticket;
        await visible("dialog[open] .device-auth-spinner");
        assert.equal(await page.locator("dialog .remote-terminal").count(),0);
        const prefix=(electron?"electron-":"web-")+(dark?"dark":"light");
        await shot(prefix+"-waiting");
        deliver();
        await visible("dialog[open] code");
        await page.getByRole("button",{name:dark?"Copy code":"复制验证码",exact:true}).waitFor();
        assert.equal(await page.locator("dialog [role=status]").innerText(),dark?"Waiting for authorization…":"等待授权…");
        assert.equal(await page.locator("dialog .remote-terminal").isVisible(),false);
        assert(!/远程终端|Remote terminal/.test(await page.locator("dialog").innerText()));
        await page.evaluate(()=>{
          const selectors=[".node-title-row",".node-more",".node-add-agent",".managed-cli",".device-tool",".device-tool button",".device-secrets","dialog",".device-tool-login"];
          const initial=selectors.flatMap(s=>[...document.querySelectorAll(s)]);
          window.challenge=document.querySelector("dialog code");
          const metrics=window.events={checking:0,removed:0,added:0,closed:0};
          document.querySelector("dialog").addEventListener("close",()=>metrics.closed++);
          new MutationObserver(records=>{
            for(const r of records){
              for(const [key,nodes] of [["removed",r.removedNodes],["added",r.addedNodes]])
                for(const n of nodes)if(n instanceof Element)for(const s of selectors)
                  metrics[key]+=Number(n.matches(s))+n.querySelectorAll(s).length;
            }
            if(document.querySelector(".device-row[data-status=checking]"))metrics.checking++;
          }).observe(document.body,{attributes:true,childList:true,subtree:true,characterData:true});
          window.stable=()=>selectors.every(s=>document.querySelector(s)) && initial.every(n=>n.isConnected);
        });
        const progress=[];
        for(let step=1;step<=10;step++){
          install.progress.bytes=step;
          await page.evaluate(rows=>{window.catalog=rows;},desk.agent_probes);
          desk.host_revision="download-"+step;
          let release;
          holdSnapshot=new Promise(done=>{release=done;});
          const started=page.waitForRequest(r=>r.url().includes("/workspace/delta"));
          await afterSync(async()=>{
            for(let i=0;i<12;i++){emit("node.updated");emit("bot.updated");}
            await started;
            await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
            if(step===1)await shot((electron?"electron-":"web-")+"toolbox-pending-"+dark);
            release();holdSnapshot=undefined;
          });
          progress.push(await page.locator(".managed-cli [role=status]").allTextContents());
        }
        assert(await page.evaluate(()=>window.challenge===document.querySelector("dialog code")));
        await afterSync(()=>{for(const stream of streams)stream.end();});
        assert(await page.evaluate(()=>window.challenge===document.querySelector("dialog code")));
        const result=await page.evaluate(()=>({...window.events,stable:window.stable()}));
        console.log({result,progress,sockets});
        assert.deepEqual(result,{checking:0,removed:0,added:0,closed:0,stable:true});
        assert(progress.every((rows,i)=>rows.some(s=>s.includes((i+1)*5+"%"))));
        assert.equal(sockets,dark?3:1);
        await page.mouse.click(2,2);
        await page.keyboard.press("Escape");
        assert.equal(await page.locator("dialog code").innerText(),"DEMO-12345");
        assert.equal(await page.locator("dialog a").getAttribute("href"),"https://auth.openai.com/codex/device");
        await afterSync(()=>{
          Object.assign(desk.agent_probes[0],{status:"ready",available:true,runnable:true,version:"0.180.0"});
          const choice={provider:"openai",engine:"codex",model:"gpt-6.3-astra"};
          Object.assign(desk,{default_chat_model:choice,default_worker_model:choice,
            effective_chat_model:null,effective_worker_model:null,
            model_catalog:[{...choice,provider_label:"OpenAI",model_label:choice.model,thinking_levels:[],speed_levels:[],supports_chat:true,supports_worker:true}]});
          emit("node.updated");
        });
        await page.locator("dialog").waitFor({state:"detached"});
        const defaults=page.locator(".device-models .model-row");
        await defaults.filter({hasText:"gpt-6.3-astra"}).nth(1).waitFor();
        for(const [i,label] of ["chat","worker"].entries()){
          await defaults.nth(i).click();
          await visible("dialog .model-fields");
          assert.match(await page.locator("dialog .model-fields").textContent(),/gpt-6\.3-astra/);
          await shot(prefix+"-"+label);
          await page.keyboard.press("Escape");
        }
        const codex=page.locator(".managed-cli").filter({hasText:"Codex"});
        await page.mouse.move(1,1);
        await page.evaluate(async()=>{
          await new Promise(resolve=>setTimeout(resolve,250));
          if(document.querySelector(".managed-cli [role=switch]"))throw Error("Unexpected agent switch");
          const selectors=[".managed-cli .agent-more",".node-add-tool",".device-tool .secondary",".tool-more",".device-secrets .node-add-agent",".node-detail-main .node-add-agent",".node-more"];
          const controls=selectors.map(s=>document.querySelector(s));
          if(controls.some(b=>!b || b.disabled))throw Error("Missing control: "+selectors.filter((_,i)=>!controls[i] || controls[i].disabled));
          const changes={replaced:0,disabled:0,aria:0,opacity:0,background:0,checked:0,classes:0};
          const style=el=>{const css=getComputedStyle(el);return [css.opacity,css.backgroundColor];};
          const baseline=controls.map(style);
          const observer=new MutationObserver(records=>{
            for(const r of records){
              if(r.type==="childList"){
                for(const n of r.removedNodes)if(controls.some(b=>n.contains(b)))changes.replaced++;
              }else if(controls.includes(r.target))changes[({disabled:"disabled","aria-disabled":"aria","aria-checked":"checked",class:"classes"})[r.attributeName]]++;
            }
          });
          observer.observe(document.body,{subtree:true,childList:true,attributes:true,attributeFilter:["disabled","aria-disabled","aria-checked","class"]});
          let id,frames=0;
          const sample=()=>{
            frames++;
            controls.forEach((b,i)=>{
              if(document.querySelector(selectors[i])!==b)changes.replaced++;
              const [opacity,bg]=style(b);
              if(opacity!==baseline[i][0])changes.opacity++;
              if(bg!==baseline[i][1])changes.background++;
            });
            id=requestAnimationFrame(sample);
          };
          sample();
          window.stopSampling=()=>{cancelAnimationFrame(id);observer.disconnect();return {frames,changes};};
        });
        for(let step=1;step<=20;step++){
          const pct=step===1?1:step*5;
          Object.assign(install.progress,{bytes:pct,total:100});
          await page.evaluate(rows=>{window.catalog=rows;},desk.agent_probes);
          desk.host_revision="agy-"+pct;
          let release;
          holdSnapshot=new Promise(done=>{release=done;});
          const started=page.waitForRequest(r=>r.url().includes("/workspace/delta"));
          await afterSync(async()=>{
            emit("node.updated");
            await started;
            await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
            release();holdSnapshot=undefined;
          });
          if(pct<100)await page.locator(".managed-cli [role=status]").filter({hasText:pct+"%"}).waitFor();
          if(pct===20)await shot(prefix+"-agy-20");
        }
        const sampled=await page.evaluate(()=>window.stopSampling());
        console.log(prefix,"Agy progress",sampled);
        assert(sampled.frames>=40);
        assert(Object.values(sampled.changes).every(n=>n===0));
        await page.evaluate(()=>{window.fixedPanels=[".device-secrets",".device-tool",".managed-cli"].map(s=>document.querySelector(s));});
        await codex.locator(".agent-more").click();
        await shot(prefix+"-logout");
        const logout=page.waitForResponse(r=>r.url().endsWith("/cli/codex"));
        await page.locator(".agent-menu").getByText(dark?"Sign out":"退出登录",{exact:true}).click();
        assert.equal((await logout).status(),202);
        await afterSync(()=>{
          Object.assign(desk.agent_probes[0],{status:"needs_login",available:false,runnable:false});
          Object.assign(desk,{model_catalog:[],default_chat_model:null,default_worker_model:null});
          emit("node.updated");
        });
        await codex.getByRole("button",{name:dark?"Sign in":"登录",exact:true}).waitFor();
        assert(await page.evaluate(()=>window.fixedPanels.every(el=>el?.isConnected)));
        await codex.getByRole("button",{name:dark?"Sign in":"登录",exact:true}).click();
        await visible("dialog[open] .device-auth-spinner");
        await page.mouse.click(2,2);
        await page.keyboard.press("Escape");
        await page.getByRole("button",{name:dark?"Cancel sign-in":"取消登录",exact:true}).click();
        await page.locator("dialog").waitFor({state:"detached"});
        await closed;
        await shot((electron?"electron-":"web-")+"toolbox-progress-"+dark);
        const row=page.locator(".device-tool").first();
        const remove=async(checkBusy=false)=>{
          await row.locator(".tool-more").click();
          await page.locator(".agent-menu .danger").click();
          if(checkBusy){
            busyTool=true;
            await page.locator("dialog .danger").click();
            const alert=page.locator("dialog [role=alert]");
            assert.equal(await alert.innerText(),dark?"The tool is busy. Try again in a moment.":"工具正在处理另一项操作，请稍后重试。");
            await shot(prefix+"-busy");
            missingOperation=true;
            await page.locator("dialog .danger").click();
            await alert.filter({hasText:dark?"Server API mismatch. Ask your administrator to update the gateway.":"服务端接口版本不匹配，请联系管理员更新网关。"}).waitFor();
            await shot(prefix+"-gateway");
          }
          await page.locator("dialog .danger").click();
          await page.locator(".device-tool").waitFor({state:"detached"});
        };
        assert((await row.innerText()).includes("@demo"));
        await afterSync(()=>{Object.assign(install.progress,{bytes:20,total:100});emit("node.updated");});
        await page.locator(".managed-cli [role=status]").filter({hasText:"20%"}).waitFor();
        await remove(true);
        await shot(prefix+"-empty");
        await page.locator(".node-add-tool").click();
        await shot(prefix+"-picker");
        await page.locator("dialog .device-tool button").click();
        await row.getByText(/安装中|Installing/).waitFor();
        await shot(prefix+"-installing");
        await page.evaluate(()=>{window.toolRow=document.querySelector(".device-tool");});
        Object.assign(desk.tools[0],{installed:true,status:"logged_out"});
        await afterSync(()=>emit("node.updated"));
        await row.getByRole("button",{name:dark?"Sign in":"登录",exact:true}).waitFor();
        assert(await page.evaluate(()=>window.toolRow===document.querySelector(".device-tool")));
        await row.locator(".secondary").click();
        await visible("dialog code");
        assert.equal(await page.locator("dialog").count(),1);
        await page.mouse.click(2,2);
        await page.keyboard.press("Escape");
        assert.equal(await page.locator("dialog code").count(),1);
        await shot(prefix+"-github");
        const cancel=page.waitForResponse(r=>r.url().endsWith("/cancel") && r.status()===200);
        await page.getByRole("button",{name:dark?"Cancel sign-in":"取消登录",exact:true}).click();
        await cancel;
        await page.locator("dialog").waitFor({state:"detached"});
        await row.locator(".secondary").click();
        await visible("dialog code");
        await row.getByText("@demo").waitFor();
        const signedIn=page.locator('.toast[data-tone="success"]').filter({hasText:"GitHub"});
        await signedIn.waitFor();
        assert.equal(await signedIn.count(),1);
        assert.equal(await page.locator("dialog").count(),0);
        await shot(prefix+"-github-success");
        await row.locator(".secondary").click();
        await page.locator("dialog .danger").click();
        await row.getByText(/未登录|Signed out/).waitFor();
        await remove();
        Object.assign(desk.tools[0],{installed:true,status:"logged_in",logged_in:true,account_label:"demo"});
      }
      return;
    }
    await verifyGuide();
    if(electron){
      const desk=attach();
      await go(false);
      await visible(".managed-cli");
      assert.equal(await button("跳过，先远程使用").count(),0);
      assert.equal(await page.locator(".host-agent-mark").count(),2);
      await visible(".host-agent-mark [data-mark=codex]");
      await visible(".host-agent-mark [data-mark=claudecode]");
      await shot("electron-required");
      await page.reload();await visible(".managed-cli");
      let release;
      holdInstall=new Promise(done=>{release=done;});
      const install=page.waitForResponse(r=>r.url().endsWith(v.install.path));
      await button("启用").dblclick();
      assert(await button("启用").isDisabled());
      release();await install;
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
      await guide.getByText("新建派派",{exact:true}).waitFor();
      assert.equal(await form.count(),0);
      await shot("electron-invitation");
      await newPai.click();await form.waitFor();
      assert.deepEqual(actions,[v.install.request,v.enable.request]);
      await page.getByText("已启用 Codex",{exact:true}).waitFor();
      assert.equal(await page.getByText("已更新",{exact:true}).count(),0);
      await page.getByText("已启用 Codex",{exact:true}).waitFor({state:"detached"});
      await shot("electron-first");
      await visible('.pai-create .member-avatar-button img[src$="/jelly-avatar/first-pai.png"]');
      assert.equal(posts.length,0);
      await page.locator(".pai-create .member-avatar-button").click();
      const camera=page.frameLocator(".pai-avatar-modal iframe");
      await camera.locator('[data-style="6"]').click();
      await camera.locator("#capture").click();
      await camera.locator("#save").click();
      await visible(".pai-create [data-avatar-mode=photo]");
      assert.equal(posts.length,0);
      await shot("electron-first-avatar");
      mode="immediate";await name();await paiStatus.waitFor();
      await visible("textarea:visible");
      const draft=page.locator(".chat-area textarea").last();
      await draft.fill("draft before sync");
      await afterSync(()=>{emit("bot.updated");emit("node.updated");});
      assert.equal(await draft.inputValue(),"draft before sync");
      await shot("electron-ready");
      assert.match(posts[0].avatar,/^jelly:1:6068DE:6:-3300:-1600:iVBOR/);
      assert.equal(posts.length,1);assert(posts[0].purpose && posts[0].idempotency_key);
      if(guideOnly)return;
      switchTo("managed");Object.assign(state.nodes[0],{is_cloud_pc:true,ready_for_bots:true});state.nodes.push({...desk,agent_probes:[]});
      await go(true);
      await empty.click();await form.waitFor();
      await shot("electron-remote");
      const select=form.locator("select");
      assert.equal(await select.inputValue(),state.nodes[0].node_id);
      await select.selectOption("desk-1");
      await form.getByRole("alert").waitFor();
      assert(await newPai.isDisabled());
      await shot("electron-unconfigured");
      await page.keyboard.press("Escape");
      switchTo("complete");emit("bot.created");
      await paiStatus.waitFor();
      await verifyResend("electron");
      if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="Pai Details"]').first().click();
      await verifyChoice();
      assert.equal(await button("Long-term memory").count(),0);
      await page.evaluate(()=>window.power(false));
      await page.locator(".host-profile").getByText("Unavailable",{exact:true}).first().waitFor();
      for(const stream of streams)stream.end();
      await afterSync(()=>page.evaluate(()=>window.power(true)));
      await page.locator(".host-profile").getByText(/确认中|Checking/).waitFor({state:"detached"});await shot("electron-resume");
      assert.equal(reads,0);
      return;
    }
    await page.setViewportSize({width:390,height:844});
    switchTo("zero",true);await go(true);await visible(".host-options");
    assert.equal(await page.locator(".host-options button").count(),2);
    await shot("phone-access");
    await page.locator(".host-options button").last().click();
    await visible("dialog code");await shot("phone-server");
    const before=dismissals;
    await page.keyboard.press("Escape");
    await visible(".host-options");
    assert.equal(dismissals,before);
    await afterSync(()=>{switchTo("offline",true);emit("node.updated");});
    assert.equal(await guide.count(),1);
    await shot("phone-offline");
    switchTo("first",true);emit("node.updated");
    await guide.getByText("New Pai",{exact:true}).waitFor();await shot("phone-invite");
    assert.equal(await form.count(),0);
    await newPai.click();await form.waitFor();
    await form.locator("input").fill("Temporary long name for an assistant");
    state.nodes[0].name="Example device with a very long name for a small viewport";
    const updated=page.waitForResponse(r=>r.url().includes(workspacePath+"/delta"));
    emit("node.updated");await updated;
    assert.equal(await form.locator("input").inputValue(),"Temporary long name for an assistant");
    await shot("phone-first");
    state.nodes.push({...v.managed.body.nodes[0],owned:true,is_cloud_pc:true,has_configured_agent:false,ready_for_bots:true});
    state.onboarding.configured_host_node_ids.push("host-3");
    state.onboarding.ready_host_node_ids.push("host-3");
    emit("node.updated");
    const picker=form.locator("select");
    await page.waitForFunction(()=>document.querySelector(".pai-create select")?.value==="host-3");
    await picker.selectOption("desk-1");
    state.nodes[0].name="Office";
    emit("node.updated");
    await picker.getByText("Office").waitFor({state:"attached"});
    assert.equal(await picker.inputValue(),"desk-1");
    mode="reject";await name();
    await form.getByRole("alert").waitFor();
    assert(await form.locator("textarea").isEnabled());
    await form.locator("textarea").fill("Collect weekly notes.");
    mode="unknown";await newPai.click();
    await form.getByText(/Could not confirm creation/).waitFor();
    assert(await form.locator("textarea").isDisabled());
    mode="async";await newPai.click();
    await visible(".pai-setup [role=status]");await shot("phone-initializing");
    assert.equal(posts.length,3);
    assert.notEqual(posts[0].idempotency_key,posts[1].idempotency_key);
    assert.deepEqual(posts[1],posts[2]);
    assert.deepEqual(Object.keys(posts[0]).sort(),["host_node_id","idempotency_key","name","purpose"]);
    assert.equal(await page.locator(".chat-area textarea").count(),0);
    Object.assign(state.bots[0],{setup_status:"failed",setup_error:"Device offline. Please reconnect."});
    emit("bot.updated");
    await button("Retry setup").waitFor();await shot("phone-failed");
    await page.reload();await button("Retry setup").click();
    await visible(".pai-setup [role=status]");
    assert.equal(retryCount,1);assert.equal(posts.length,3);
    state.bots[0].setup_status="ready";emit("bot.updated");
    for(const width of [390,600]){
      await page.setViewportSize({width,height:844});
      assert(await page.locator(".chat-heading strong").evaluate(el=>{
        const name=el.getBoundingClientRect();
        return Math.abs(name.left+name.right-innerWidth)<2;
      }));
      await shot(width===390?"phone-winner":"compact-winner");
    }
    if(guideOnly)return;
    await page.setViewportSize({width:1250,height:840});
    switchTo("complete");state.host_schema_version=99;await go(false);
    const historyDraft=page.locator(".chat-area textarea").last();
    await historyDraft.fill("keep this draft");
    const retryDevice=page.locator(".host-issue button");
    await retryDevice.waitFor();
    assert(await retryDevice.evaluate(b=>b.offsetWidth>=44 && b.offsetHeight>=44));
    assert.equal(await page.locator(".pai-origin,.pai-offline,.avatar img[data-offline]").count(),0);
    await shot("web-unknown");
    switchTo("complete");await retryDevice.click();
    await paiStatus.waitFor();
    assert.equal(await historyDraft.inputValue(),"keep this draft");
    switchTo("first",true);await go(false);
    mode="early";await newPai.click();await name();await form.waitFor({state:"detached"});
    await paiStatus.waitFor();
    assert.equal(posts.length,4);
    const composer=page.locator(".chat-area textarea").last();
    await composer.fill("draft 713");
    await shot("web-chat");
    await verifyResend("web");
    if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="派派详情"]').first().click();
    await visible(".host-profile");
    assert.equal(reads,0);
    await verifyChoice();
    await changeAvatar();
    const camera=page.frameLocator(".pai-avatar-modal iframe");
    await camera.locator("#hex").fill("#BF814A");
    await camera.locator('[data-style="4"]').click();
    await camera.locator("#capture").click();
    mode="photo-rejected";
    await camera.locator("#save").click();
    await page.getByText("头像保存失败，请重试。").waitFor();
    assert.equal(await page.locator(".pai-motion > .avatar[data-avatar-mode=photo]").count(),0);
    await camera.locator("#still").waitFor();
    await shot("web-avatar-retry");
    mode="success";
    await camera.locator("#save").click();
    await visible(".pai-motion > .avatar[data-avatar-mode=photo]");
    assert.match(state.bots[0].avatar,/^jelly:1:BF814A:4:-3300:-1600:iVBOR/);
    await shot("web-avatar-readback");
    state.bots[0].avatar="mascot:design";emit("bot.updated");
    await visible('.pai-motion > .avatar[data-avatar-id="mascot:design"]');
    assert.equal(await button("长期记忆").count(),0);
    await page.locator(".host-profile").getByText("长期记忆").waitFor();await shot("web-memory");
    emit("bot.updated");
    online=false;for(const stream of streams)stream.end();
    await page.locator(".host-profile").getByText("暂不可用",{exact:true}).first().waitFor();await shot("web-disconnect");
    online=true;await afterSync(()=>{for(const stream of streams)stream.end();});
    await page.locator(".host-profile").getByText(/确认中|Checking/).waitFor({state:"detached"});
    state.nodes[0].capabilities.memory_read=false;state.nodes[0].capabilities.configure_chat=false;emit("node.updated");
    await page.locator(".host-choice").waitFor({state:"detached"});
    assert.equal(reads,0);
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
    await page.locator(".host-profile").getByText("所属设备").waitFor();
    assert.equal(await page.locator(".chat-heading,.sidebar-pai-main").getByText(/Home Server/).count(),0);
    await page.keyboard.press("Escape");
    await page.locator('.rail button[aria-label="设备"]').click();
    await visible(".device-node-card");
    assert.equal(await page.locator(".device-sidebar .host-action-row").count(),0);
    await page.locator(".device-node-card").filter({hasNotText:"Home Server"}).click();
    await page.locator(".node-detail-main").getByText(state.nodes[0].agents[0].name).waitFor();
    assert.equal(await page.locator(".node-detail-main .agent-compact-row").count(),1);
    await shot("web-managed");
    await page.locator(".device-node-card").filter({hasText:"Home Server"}).click();await shot("web-server");
    switchTo("first",true);await go(false);
    await button("暂不").waitFor();await shot("web-guide");await newPai.click();
    await form.waitFor();await shot("web-first");
    mode="immediate";await name();
    await paiStatus.waitFor();
    if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="派派详情"]').first().click();
    Object.assign(state.bots[0],{effective_chat_model:{provider:"Example",model:"Long model name for narrow panels",reasoning_effort:"high",speed:"fast",inherited:true,inherited_from:"platform"}});
    emit("bot.updated");
    await page.locator(".host-profile").getByTitle(/Long model name for narrow panels/).waitFor();
    await shot("web-effective");
    await button("会话记录").click();await shot("web-history");
    await button("信息").click();await button("派派更多操作").click();await button("删除").click();
    await shot("web-delete");await button("取消").click();assert.equal(deletes,0);
    await button("派派更多操作").click();await button("删除").click();
    const card=page.locator(".member-delete-modal");
    await card.locator("input").fill("我确认删除小禾");
    mode="blocked";await card.locator(".danger").click();
    await card.locator("[role=alert]").waitFor();
    mode="success";await card.locator(".danger").click();
    await card.getByRole("button",{name:"完成"}).click();
    await card.waitFor({state:"detached"});
    await empty.waitFor();assert.equal(deletes,2);
    assert.equal(await page.locator("dialog,.toast [role=alert]").count(),0);
    await shot("web-empty-last");
    await page.locator(".main-area").getByText("新建派派").click();
    await form.locator("input").fill("Draft before switching");
    switchTo("zero",true);
    account={subject:"second",user_id:"2".repeat(32)};
    await page.evaluate(()=>{
      const key="skiff.auth.session",oldValue=sessionStorage.getItem(key);
      const newValue=JSON.stringify({...JSON.parse(oldValue),loginId:"second",token:"synthetic-2",email:"second@example.test"});
      localStorage.setItem(key,newValue);
      window.dispatchEvent(new StorageEvent("storage",{key,oldValue,newValue}));
    });
    await form.waitFor({state:"detached"});
    await visible(".host-options");
    assert.equal(await composer.count(),0);
    await shot("web-switch");
    account=v.identity.body;
  } catch(error) {
    console.error(error);
    if(!agentLogin)console.error((await page.locator("body").innerText()).slice(0,400));
    throw error;
  } finally {await close();}
}
server.listen(0,"127.0.0.1",async()=>{
  try {
    const origin="http://127.0.0.1:"+server.address().port;
    console.log(origin);
    const platforms=surface?[surface.startsWith("electron")]:touch?[false]:notice||inspector?[true,false]:[false,true];
    for(const electron of platforms)await audit(origin,electron);
  } catch(e) {console.error(e);process.exitCode=1;}
  finally {server.close();server.closeAllConnections();}
});
