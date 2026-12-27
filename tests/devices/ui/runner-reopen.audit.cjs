// Production renderer and preload. The shared shell isolates storage and never launches a runner.
const assert=require("node:assert/strict");
const run = require("./local-setup.audit.cjs");
const {selectCases} = require("../../shared/browser.cjs");
const v=require("../../../packages/protocol/testdata/host-v1/http.json");
const {events}=require("../../../packages/protocol/testdata/host-v1/sse.json");
const catalog=["codex","claude","agy","gemini"].map(engine=>({engine,managed:true,found:false,runnable:false,status:"not_installed"}));
const first="a".repeat(32),second="e".repeat(32);
let profile, firstPid;

async function audit({page,app,shot,control},scenario) {
  const web=scenario==="web", en=["ipc","web"].includes(scenario), history=scenario==="history";
  const origin="http://127.0.0.1:46771";
  const state=structuredClone(history?v.complete.body:v.attached.body);
  state.show_onboarding_guide=!history;
  if(!history)state.nodes=[{...v.node.body,...state.nodes[0],node_id:"node-mac",host_bot_ids:[],agents:[],agent_probes:[],online:scenario==="first"}];
  const errors=[],requests=[];
  let user=first,reads=0,onlineOnRefresh=false,reject=scenario==="reopen"||history||scenario==="signout";
  await page.route("**/*",route=>{
    const req=route.request(),url=new URL(req.url()),path=url.pathname;
    if(url.origin!==origin)return route.abort();
    if(path==="/" || /^\/(assets|soft-avatars|flat-avatars)\//.test(path)||path==="/theme-init.js"||/^\/icon-\w+\.svg$/.test(path))return route.fallback();
    if(!path.startsWith("/api/"))return route.abort();
    const send=(json,status=200)=>route.fulfill({json,status});
    if(path==="/api/v1/workspace/onboarding"){
      assert.equal(req.method(),"PATCH");
      assert.deepEqual(req.postDataJSON(),{dismissed:true});
      state.show_onboarding_guide=false;
      return send({show_onboarding_guide:false});
    }
    if(path==="/api/me")return send({user_id:user,subject:user});
    if(path==="/api/v1/workspace"||path==="/api/v1/workspace/delta"){
      if(onlineOnRefresh)state.nodes[0].online=true;
      reads++;return send(state);
    }
    if(path==="/api/v1/workspace/streams")return send({streams:[]});
    if(path.endsWith("/register-device")){
      const code=reject?409:200;
      requests.push([user===first?"A":"B",req.postDataJSON().node_id,code]);
      return reject?send({code:"HOST_CHANGED",message:"registered host"},409):send({});
    }
    if(path.endsWith("/agents"))requests.push("agents");
    if(req.method()==="POST"&&path.includes("/cli/"))errors.push(path);
    return send([]);
  });
  if(!web){
    await control({user,node:history?"desk-1":"node-mac",toolbox:catalog,fault:scenario==="ipc"?"status":""});
    const directory=await app.evaluate(({ipcMain,app})=>{
      const qa=globalThis.qa;
      qa.boot=[];
      qa.configuring=new Promise(resolve=>{qa.entered=resolve;});
      ipcMain.handle("skiff:auth-clear",()=>true);
      for(const action of ["status","configure","start","stop"]){
        const key="skiff:runner-"+action;
        ipcMain.removeHandler(key);
        ipcMain.handle(key,async(_,config)=>{
          if(action==="configure" && (config.user_id!==qa.user||config.agents.length))throw Error("Wrong configuration");
          if(action!=="status")qa.boot.push(action);
          if(qa.fault===action)throw Error("synthetic IPC error");
          if(qa.fault==="stall-"+action)return new Promise(resolve=>{
            qa.release=()=>resolve({running:true,configured:true});
            if(action==="configure")qa.entered();
          });
          if(action==="start" || action==="stop")qa.running=action==="start";
          return {node_id:qa.node,running:!!qa.running,configured:!!qa.running||action==="configure"};
        });
      }
      return app.getPath("userData");
    });
    if(profile)assert.equal(directory,profile);
    if(scenario==="first")firstPid=app.process().pid;
    if(scenario==="reopen")assert(firstPid && firstPid!==app.process().pid, "Expected a new Electron process");
    profile=directory;
  }
  const boot=()=>web?[]:app.evaluate(()=>globalThis.qa.boot);
  await page.addInitScript(({ready,en,web})=>{
    localStorage.setItem("skiff.language",en?"en":"zh");
    localStorage.setItem("skiff.theme",en?"dark":"light");
    if(web)localStorage.setItem("skiff.auth.session",JSON.stringify({token:"fixture",email:"test@example.invalid",expiresAt:Date.now()+3600000}));
    const request=window.fetch;
    window.fetch=(url,options)=>String(url).endsWith("/notifications/stream") ?
      Promise.resolve(new Response(new ReadableStream({start(stream){
        stream.enqueue(new TextEncoder().encode("event: ready\ndata: "+JSON.stringify(ready)+"\n\n"));
      }}),{headers:{"Content-Type":"text/event-stream"}})) : request(url,options);
  },{ready:events[0].data,en,web});
  const button=name=>page.getByRole("button",{name,exact:true});
  const retry=button(en?"Retry startup":"重试启动");
  const tools=page.locator(".host-step .managed-cli");
  const photo=async name=>{
    assert.doesNotMatch(await page.locator("body").innerText(),/在设备中重试|Retry in Devices|HOST_CHANGED|registered host|synthetic IPC|skiff:runner/i);
    assert(await page.evaluate(()=>[...document.querySelectorAll(".host-onboarding .modal-title button,.host-onboarding .modal-footer button")].every(el=>{
      const r=el.getBoundingClientRect();
      return r.left>=0 && r.right<=innerWidth && r.bottom<=innerHeight && el.scrollWidth<=el.clientWidth+1;
    })));
    if(!web)assert.equal(await page.locator(".host-action-row").count(),0);
    if(!["409-again","waiting","pending"].includes(name) && !(scenario==="first" && process.env.SKIFF_QA_CASE==="reopen"))
      await shot(scenario+"-"+name);
    console.log(JSON.stringify({scenario,name,reads,requests,ipc:await boot()}));
  };
  const failed=async name=>{
    await retry.waitFor();
    assert(await retry.isEnabled());
    assert.equal(await page.locator(".app-shell").count(),1);
    assert(await button(en?"Not now":"暂不").isVisible());
    await photo(name);
  };
  await page.setViewportSize({width:en?390:1024,height:740});
  try {
    await page.goto(origin);
    if(web){
      await page.getByRole("button",{name:/Your computer/}).waitFor();
      assert.equal(await button("Refresh status").count(),0);
      assert.deepEqual(requests,[]);
      await photo("guide");
    }else if(scenario==="signout"){
      await failed("blocked");
      await button("暂不").click();
      await page.locator(".account-button").click();
      await button("退出登录").click();
      await page.locator("dialog[open] .primary").click();
      await page.locator(".login-screen").waitFor();
      assert.equal(requests.length,1);
      await photo("login");
    }else if(history){
      await page.locator(".rail").getByRole("button",{name:"设备",exact:true}).click();
      const again=button("重试启动本机设备");
      await again.waitFor();
      await photo("retry");
      reject=false;
      await again.click();
      await page.getByRole("button",{name:/^(重试启动本机设备|正在重试…)$/}).waitFor({state:"detached"});
      assert.deepEqual(await boot(),["configure","start"]);
      assert.deepEqual(requests,[["A","desk-1",409],["A","desk-1",200],"agents"]);
      await photo("recovered");
    }else if(scenario==="ipc"){
      await failed("rejected");
      assert.deepEqual(requests,[]);
      await control({fault:"stall-start"});
      await retry.click();
      await button("Retrying…").waitFor();
      assert(await button("Retrying…").isDisabled());
      await photo("pending");
      await retry.waitFor({timeout:12000});
      await failed("timeout");
      await control({fault:"stall-configure"});
      await Promise.all([page.waitForResponse(r=>r.url().endsWith("/agents")),retry.click()]);
      await app.evaluate(()=>globalThis.qa.configuring);
      user=second;
      state.nodes[0].online=true;
      await app.evaluate((_,id)=>{const qa=globalThis.qa;qa.fault="";qa.switchTo(id);},second);
      await button("Retrying…").waitFor({state:"hidden"});
      await page.getByText("Starting the local device…").waitFor();
      await app.evaluate(()=>globalThis.qa.release());
      await tools.first().waitFor();
      assert.deepEqual(await boot(),["configure","start","configure","stop","configure","start"]);
      assert.deepEqual(requests.filter(Array.isArray).map(r=>r[0]),["A","A","B"]);
      await photo("account-b");
    }else{
      if(scenario==="reopen"){
        await failed("409");
        const before=reads;
        await Promise.all([page.waitForResponse(r=>r.url().endsWith("/register-device")),retry.evaluate(el=>{el.click();el.click();})]);
        await failed("409-again");
        assert(reads>before);
        assert.deepEqual(requests,[["A","node-mac",409],["A","node-mac",409]]);
        assert.deepEqual(await boot(),[]);
        reject=false;
        await retry.click();
        await page.getByText(/等待连接/).waitFor();
        await photo("waiting");
        onlineOnRefresh=true;
        await page.evaluate(()=>window.dispatchEvent(new Event("paico:local-host-ready")));
      }
      await tools.nth(3).waitFor();
      assert.equal(await tools.getByRole("button",{name:"启用",exact:true}).count(),4);
      assert.deepEqual(await boot(),["configure","start"]);
      assert.deepEqual(requests.slice(-2),[["A","node-mac",200],"agents"]);
      assert.equal(await page.locator(".app-shell").count(),1);
      await photo("zero-agents");
    }
    assert.deepEqual(errors,[]);
  }catch(error){
    console.error(scenario,requests,reads,await boot(),errors,(await page.locator("body").innerText()).slice(0,260));
    throw error;
  }
}
(async()=>{
  const selected=selectCases(["first","reopen","ipc","history","signout","web"], id=>id);
  if(selected[0]==="reopen")selected.unshift("first");
  for(const scenario of selected)
    await run(scenario==="web"?"chrome":"electron",false,ctx=>audit(ctx,scenario));
})().catch(error=>{console.error(error);process.exitCode=1;});
