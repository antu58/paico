// Build web and desktop first. Only static build assets and synthetic API/IPC responses are used.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {join,resolve} = require("node:path");
const {mkdirSync,mkdtempSync,rmSync} = require("node:fs");
const {createHash} = require("node:crypto");
const out=resolve(process.env.SKIFF_QA_DIR), dist=resolve(__dirname,"../../../apps/web/dist");
mkdirSync(out,{recursive:true});
let profile;
async function run(platform,restart=false,audit,hasTouch=false) {
  const errors=[];
  const electron=platform==="electron";
  if(electron && !profile){
    profile=mkdtempSync(join(out,"profile-"));
    process.once("exit",()=>rmSync(profile,{recursive:true,force:true}));
  }
  const app=electron ? await _electron.launch({executablePath:process.env.ELECTRON_PATH,
    args:[join(__dirname,"local-setup-electron.cjs"),"--user-data-dir="+profile,"--use-mock-keychain","--disable-background-networking"]})
    : await chromium.launch({channel:"chrome"});
  try {
    if(electron)assert.equal(await app.evaluate(({app})=>app.getPath("userData")),profile);
    const page=electron ? await app.firstWindow() : await app.newPage({serviceWorkers:"block",hasTouch});
    page.setDefaultTimeout(7000);
    page.on("pageerror", e=>errors.push(e.message));
    const origin=restart ? "http://127.0.0.1:46772" : "http://127.0.0.1:46771";
    let user,workspace,mac;
    const calls=[];
    const control=patch=>app.evaluate((_,values)=>Object.assign(globalThis.qa,values)&&true,patch);
    await page.route("**/*",async route=>{
      const req=route.request(), u=new URL(req.url()), path=u.pathname.replace("/identity-api/","/");
      if(u.origin!==origin)return route.abort();
      if(path==="/seed")return route.fulfill({contentType:"text/html",body:"<!doctype html>"});
      if(path==="/")return route.fulfill({path:join(dist,"index.html")});
      if(/^\/(assets|flat-avatars|soft-avatars|jelly-avatar|river)\//.test(path)||path==="/theme-init.js"||/^\/icon-\w+.svg$/.test(path))
        return route.fulfill({path:join(dist,path)});
      const send=json=>route.fulfill({json});
      if(path==="/oauth2/token")return send({access_token:"fixture",refresh_token:"next",expires_in:3600});
      if(path==="/api/me")return send({user_id:user,subject:user,name:"Demo",email:"demo@example.invalid",email_verified:true});
      if(path==="/api/me/personal-access-tokens")return send({personal_access_tokens:[]});
      if(path.startsWith("/release/v1/"))return send({releases:[]});
      if(path==="/api/v1/workspace" || path==="/api/v1/workspace/delta")return send(workspace);
      if(path==="/api/v1/bot-avatars")return send([]);
      if(path==="/api/v1/nodes/register-device")return send({});
      const chat=workspace.sessions[0];
      if(path.endsWith("/topics"))return send({main_session:{...chat,user_id:user,is_main:true,topic_status:null},items:[],has_more:false});
      if(path==="/api/v1/workspace/streams")return send({streams:[]});
      if(path.endsWith("/connectors")||path==="/api/v1/transfers")return send([]);
      if(path==="/api/v1/sessions/667/read"){
        chat.unread_count=0;
        chat.last_read_at=chat.updated_at;
        return send({});
      }
      if(path==="/api/v1/nodes/node-mac/agents"){
        if(req.method()==="POST"){
          calls.push("enable");
          mac.agents=[{id:"local",engine:"codex",enabled:true,ready:true,runnable:true}];
        }
        return send(mac.agents);
      }
      if(path==="/api/v1/nodes/node-mac/cli/codex"){
        calls.push(req.postDataJSON().action);
        return send({});
      }
      if(path==="/api/v1/bots/ella/chat"){
        const body=req.postDataJSON();
        calls.push("chat");
        const message={id:"sent",content:body.message,client_message_id:body.client_message_id,role:"user",created_at:chat.updated_at};
        chat.messages.push(message);
        return send({message,session:chat,queued:false});
      }
      if(path.endsWith("/secrets"))return send({node_id:path.split("/").at(-2),online:true,secrets:workspace.secrets||[]});
      if(path.endsWith("/tools"))return send([]);
      return route.abort();
    });
    const shot=name=>page.screenshot({path:join(out,platform+"-"+name+".png"),animations:"disabled"});
    function setWorkspace(id,mode,lang) {
      user=id;
      const now=new Date().toISOString();
      const chat={id:"667",bot_id:"ella",title:"新会话",messages:[],updated_at:now,last_message_at:now,status:"idle",unread_count:0};
      if(["welcome","history","read"].includes(mode)){
        const welcome=createHash("sha256").update(user+":initial-welcome").digest("hex").slice(0,32);
        chat.messages.push({id:mode==="history"?"other":welcome,role:"assistant",content:"Ella",created_at:now});
        chat.unread_count=1;
        if(mode==="read")chat.last_read_at=now;
      }
      mac={node_id:"node-mac",name:mode==="windows"?"Windows PC":"MacBook Pro",owned:true,agents:[],device_type:"desktop",online:mode!=="offline",
        supports_agents:true,supports_terminal:true,agent_probes:["codex","agy","claude","gemini"].map((engine,i)=>({
          engine,managed:true,status:["not_installed","needs_login","ready","update_available"][i],
          found:i>0,runnable:i>1,available:i>1,...(i===3?{version:"1.0",latest_version:"1.1"}:{})}))};
      if(mode==="help"){
        mac.agent_probes=mac.agent_probes.slice(0,2);
        mac.tools=[{id:"github",name:"GitHub",installed:true,logged_in:false,status:"logged_out",supports_remote_login:true}];
      }
      if(mode==="ready"){
        mac.agents=[{id:"local",engine:"claude",enabled:true,ready:true,runnable:true}];
      }
      workspace={sessions:[chat],tasks:[],workers:[],collaborations:[],skills:[],schedules:[],
        bots:[{id:"ella",kind:"secretary",role_type:"secretary",name:lang==="zh"?"艾拉":"Ella",avatar:"mascot:ella"}],
        nodes:mode==="unbound"?[]:[mac]};
    }
    async function open(user,mode="welcome",lang="zh",width=1280,theme=lang==="zh"?"light":"dark",configure) {
      await page.setViewportSize({width,height:width===1291?872:width<800?710:840});
      await page.goto(origin+"/seed");
      await page.evaluate(({lang,theme})=>{
        localStorage.setItem("skiff.language",lang);
        localStorage.setItem("skiff.theme",theme);
        if(!window.skiffDesktop)localStorage.setItem("skiff.auth.session",JSON.stringify({
          token:"fixture",refreshToken:"fixture-refresh",name:"Demo",email:"demo@example.invalid",expiresAt:Date.now()+3600000
        }));
      },{lang,theme});
      if(electron)await control({user});
      setWorkspace(user,mode,lang);
      configure?.(mac,workspace);
      if(electron)await control({toolbox:mac.agent_probes.filter(p=>p.managed)});
      await page.goto(origin+"/");
      await page.locator(width<768?".mobile-nav":".composer textarea").waitFor();
      if(electron) await page.evaluate(async()=>{
        await window.skiffDesktop.runnerStatus();
        await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      });
      assert.equal(await page.locator("dialog").count(),0);
      assert.doesNotMatch(await page.locator("body").innerText(),/API Key|登录云端|Add account/);
    }
    async function openConnected(mode,lang,width,theme) {
      const {complete}=require("../../../packages/protocol/testdata/host-v1/http.json");
      await page.addInitScript(ready=>{
        const fetch=window.fetch;
        window.fetch=(url,opts)=>new URL(url,location.href).pathname!=="/notifications/stream" ? fetch(url,opts) :
          Promise.resolve(new Response(new ReadableStream({start(stream){
            stream.enqueue(new TextEncoder().encode("event: ready\ndata: "+JSON.stringify(ready)+"\n\n"));
          }}),{headers:{"Content-Type":"text/event-stream"}}));
      },require("../../../packages/protocol/testdata/host-v1/sse.json").events[0].data);
      await open("a".repeat(32),mode,lang,width,theme,(node,state)=>{
        const id=node.node_id;
        Object.assign(node,structuredClone(complete.body.nodes[0]),{node_id:id,name:node.name});
        Object.assign(state,{cursor:complete.body.cursor,host_schema_version:1,bots:[{...complete.body.bots[0],host_node_id:id}],
          onboarding:{...complete.body.onboarding,setup_host_node_id:id,configured_host_node_ids:[id],ready_host_node_ids:[id]}});
        Object.assign(state.sessions[0],{id:state.onboarding.first_session_id,bot_id:state.onboarding.first_bot_id});
      });
    }
    async function help(name) {
      const trigger=page.getByRole("button",{name:/智能体使用说明|About agents/});
      await trigger.scrollIntoViewIfNeeded();
      await trigger.focus();
      await trigger.and(page.locator(":focus")).waitFor();
      await page.keyboard.press("Enter");
      const pop=page.locator(".agent-help-popup");
      await pop.waitFor();
      assert.match(await pop.innerText(),/运行代码|run code/);
      const box=await pop.boundingBox(),size=page.viewportSize();
      assert.ok(box.x>=0 && box.y>=0 && box.x+box.width<=size.width && box.y+box.height<=size.height);
      await pop.locator("button").click({trial:true});
      assert.ok(await pop.evaluate(el=>{
        const r=el.getBoundingClientRect();
        return [r.x+12,r.right-12].every(x=>[r.y+12,r.bottom-12].every(y=>el.contains(document.elementFromPoint(x,y))));
      }));
      await shot(name);
      await page.keyboard.press("Escape");
      await pop.waitFor({state:"hidden"});
      assert.ok(await trigger.evaluate(el=>el===document.activeElement));
    }
    async function devices(name) {
      await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
      await page.locator(".device-node-card:visible").first().click();
      await page.locator(".managed-cli").first().waitFor();
      assert.equal(await page.locator(".working-folders").count(),0);
      await shot(name);
      await help(name+"-help");
      assert.ok(await page.locator(".node-add-agent").isVisible());
    }
    console.log(platform,restart?"restart":"initial", app.version ? app.version() : await app.evaluate(()=>process.versions.electron));
    if(audit) await audit({page,app,open,openConnected,control,shot});
    else {
      await openConnected("welcome","zh",1280,"light");
      await devices("device");
    }
    assert.deepEqual(errors,[]);
  } finally {await app.close();}
}
module.exports=run;
if(require.main===module)(async()=>{
  const {selectCases}=require("../../shared/browser.cjs");
  for(const mode of selectCases(["chrome","electron"],id=>id)){
    await run(mode);
    console.log(mode,"production renderer passed");
  }
})()
.catch(e=>{console.error(e);process.exitCode=1;});
