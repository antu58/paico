// From apps/web: VITE_PAI_HOST_V1=1 VITE_MODE=remote npx vite build --outDir "$SKIFF_QA_DIR/site"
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
const streams=new Set();
let state,posts,patches,reads,mode,seq=200,online=true;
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
  if(path==="/api/me")return send(v.identity.body);
  if(path==="/api/v1/workspace"||path==="/api/v1/workspace/delta")return send(state);
  if(path==="/api/v1/workspace/streams")return send({streams:[]});
  if(path===v.create_first.path){
    posts.push(JSON.parse(body));
    if(mode==="lost"){
      // Truncate the reply after headers so a pooled-connection retry cannot
      // hide an ambiguous response from the application.
      res.writeHead(201,{"Content-Type":"application/json","Content-Length":"42"});
      res.write("{",()=>res.destroy());
      return;
    }
    switchTo("complete");
    if(mode==="conflict")return send({code:"FIRST_PAI_EXISTS",first_bot_id:bot},409);
    return send(v.create_first.body,201);
  }
  if(path===v.memory.path){reads++;return send({...v.memory.body,content:"Private fixture 713"});}
  if(req.method==="PATCH" && path===v.bot.path){
    patches.push([JSON.parse(body),req.headers["x-pai-host-epoch"],req.headers["x-pai-host-revision"]]);
    state.bots[0]=structuredClone(v.choose_chat.body);
    return send(v.choose_chat.body);
  }
  if(path===v.sessions.path)return send(v.sessions.body);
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
  page.on("request",request=>{if(request.url().endsWith(v.create_first.path))attempts++;});
  page.on("pageerror",e=>{console.error(e.message);errors.push(e.message);});
  await page.route("**/*",route=>new URL(route.request().url()).origin===origin?route.continue():route.abort());
  page.setDefaultTimeout(7000);
  const shot=async name=>{
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
      [...document.querySelectorAll("dialog[open]")].every(d=>{const r=d.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.bottom<=innerHeight;})));
    await page.screenshot({path:join(out,name+".png"),animations:"disabled",scale:"css"});
    console.log("verified",name);
  };
  await page.addInitScript(({electron})=>{
    if(location.protocol!=="http:")return;
    const auth={token:"synthetic",email:"test@example.test",expiresAt:Date.now()+3600000,loginId:"fixture"};
    sessionStorage.setItem("skiff.auth.session",JSON.stringify(auth));
    const dark=location.hash.includes("dark");
    localStorage.setItem("skiff.language",dark?"en":"zh");
    localStorage.setItem("skiff.theme",dark?"dark":"light");
    if(electron)window.skiffDesktop={isDesktop:true,hostname:"Studio",serverSettings:async()=>({baseUrl:location.origin,clientId:"test"}),
      authSession:async()=>auth,runnerStatus:async()=>({running:true,configured:true,node_id:"desk-1"}),
      configureRunner:async()=>({running:true}),startRunner:async()=>({running:true}),stopRunner:async()=>({running:false}),
      readAvatarCache:async()=>null,writeAvatarCache:async()=>false,toolboxStatus:async()=>[
        {engine:"codex",managed:true,found:false,runnable:false,status:"not_installed"},
        {engine:"claude",managed:true,found:true,runnable:false,status:"needs_login"}]};
  },{electron});
  const go=async dark=>{await page.goto("about:blank");await page.goto(origin+(dark?"/#dark":"/"));};
  const visible=selector=>page.locator(selector).first().waitFor();
  const button=name=>page.getByRole("button",{name,exact:true}).first();
  const name=async()=>{await page.locator(".host-step input").fill("小禾");await page.locator(".host-step input").press("Enter");};
  posts=[];patches=[];reads=0;
  try {
    if(electron){
      switchTo("attached");
      const desk={...v.node.body,...state.nodes[0],supports_terminal:true,agents:[],agent_probes:[],host_bot_ids:[]};
      state.nodes=[desk];
      await go(false);
      await visible(".managed-cli");
      assert.equal(await button("跳过，先远程使用").count(),0);
      await shot("electron-required");
      await page.reload();await visible(".managed-cli");
      switchTo("managed");state.nodes.push(desk);
      await go(true);
      await button("Skip and use Pai remotely").waitFor();
      await shot("electron-optional");
      await button("Skip and use Pai remotely").click();
      await visible(".host-step input");
      await shot("electron-remote");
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
    await page.getByText("Enable an agent on the device").waitFor();await shot("phone-disabled");
    switchTo("first");emit("node.updated");
    await visible(".host-step input");await shot("phone-first");
    mode="lost";await name();
    await button("Refresh status").waitFor();await button("Refresh status").click();
    await shot("phone-confirm");
    assert.equal(attempts,1);
    assert.equal(posts.length,1);
    switchTo("complete");emit("bot.created");
    await visible(".host-chat-heading .pai-origin");await shot("phone-winner");
    await page.setViewportSize({width:1250,height:840});
    switchTo("first");await go(false);
    mode="conflict";await name();
    await visible(".host-chat-heading .pai-origin");
    assert.deepEqual(posts,[v.create_first.request,v.create_first.request]);
    const composer=page.locator(".chat-area textarea").last();
    await composer.fill("draft 713");
    await shot("web-chat");
    if(!await page.locator(".host-profile").count())await page.locator('button[aria-label*="派派详情"]').first().click();
    await visible(".host-profile");
    assert.equal(reads,0);
    await page.locator(".host-choice").click();
    const selects=page.locator("dialog select");
    await selects.nth(0).selectOption("codex");
    await selects.nth(1).selectOption("model-a");
    await selects.nth(2).selectOption("low");
    await shot("web-choice");
    await button("保存").click();
    await page.locator("dialog.modal").waitFor({state:"detached"});
    assert.deepEqual(patches,[[v.choose_chat.request,"1","r1"]]);
    await button("长期记忆").click();await visible(".pai-memory");await shot("web-memory");
    online=false;for(const stream of streams)stream.end();
    await page.locator(".pai-memory").waitFor({state:"detached"});await shot("web-disconnect");
    online=true;for(const stream of streams)stream.end();
    await visible(".pai-memory");
    state.nodes[0].capabilities.memory_read=false;state.nodes[0].capabilities.configure_chat=false;emit("node.updated");
    await page.locator(".pai-memory").waitFor({state:"detached"});
    await page.keyboard.press("Escape");
    await visible(".host-profile .pai-origin");
    assert.equal(await page.locator(".host-choice").count(),0);
    assert.equal(await composer.inputValue(),"draft 713");
    await shot("web-revoked");
    await page.keyboard.press("Escape");
    switchTo("managed");state.nodes.push({...v.node.body,node_id:"srv-2",name:"Home Server",device_type:"server",host_bot_ids:[bot]});
    state.onboarding.configured_host_node_ids.push("srv-2");state.onboarding.ready_host_node_ids.push("srv-2");
    state.onboarding.stage="complete";state.onboarding.can_create_first=false;
    state.onboarding.first_bot_id=bot;state.bots=[{...v.bot.body,host_node_id:"srv-2",host_epoch:2}];
    emit("node.updated");
    await page.locator(".host-chat-heading").getByText(/Home Server/).waitFor();
    await page.locator('.rail button[aria-label="设备"]').click();
    await visible(".host-device-access");await shot("web-managed");
    await page.locator(".device-node-card").filter({hasText:"Home Server"}).click();await shot("web-server");
    await page.locator(".host-device-access").click();await visible("dialog .host-options");await shot("web-connect");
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
