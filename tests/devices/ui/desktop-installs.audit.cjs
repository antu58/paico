// Production renderer with isolated Electron preload, fake workspace and runner.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");
const {selectCases} = require("../../shared/browser.cjs");

async function hostFixture(page,open) {
  const {complete:{body}}=require("../../../packages/protocol/testdata/host-v1/http.json");
  const {events}=require("../../../packages/protocol/testdata/host-v1/sse.json");
  await page.addInitScript(ready=>{
    const request=window.fetch;
    window.fetch=(url,options)=>String(url).endsWith("/notifications/stream") ?
      Promise.resolve(new Response(new ReadableStream({start(stream){
        const emit=(type,data)=>stream.enqueue(new TextEncoder().encode("event: "+type+"\ndata: "+JSON.stringify(data)+"\n\n"));
        emit("ready",ready);
        window.sessionUpdate=user_id=>emit("session.updated",{type:"session.updated",user_id,event_id:crypto.randomUUID(),payload:{}});
      }}),{headers:{"Content-Type":"text/event-stream"}})) : request(url,options);
  },events[0].data);
  return (id,lang,width,theme,setup)=>open(id,"history",lang,width,theme,(node,workspace)=>{
    setup(node,workspace);
    const host=node.node_id;
    Object.assign(node,{host_protocol:1,host_revision:"r1",host_attached:true,host_configured:true,host_ready:true,
      all_agents_disabled:false,capabilities:{manage_cli:true,probe_agents:true,configure_agents:true}});
    Object.assign(workspace,{cursor:body.cursor,host_schema_version:1,bots:[{...body.bots[0],host_node_id:host}],
      onboarding:{...body.onboarding,setup_host_node_id:host,configured_host_node_ids:[host],ready_host_node_ids:[host]}});
    Object.assign(workspace.sessions[0],{id:body.onboarding.first_session_id,bot_id:body.onboarding.first_bot_id});
  });
}

// --agent-menu runs the installed-agent round trip without the installation scenarios.
async function agentMenu({page,open,shot},platform,cases) {
  const start=await hostFixture(page,open);
  const writes=[];
  let agent;
  await page.route("**/nodes/node-mac/secrets",r=>r.fulfill({json:{node_id:"node-mac",online:true,secrets:[]}}));
  await page.route("**/nodes/node-mac/agents**",route=>{
    const req=route.request();
    if(req.method()==="GET")return route.fulfill({json:[agent]});
    const body=req.postDataJSON();
    writes.push([req.method(),new URL(req.url()).pathname,body]);
    agent.ready=agent.enabled=body.enabled;
    return route.fulfill({json:agent});
  });
  page.on("request",req=>{if(req.url().includes("/cli/"))writes.push(req.url());});
  const details=page.locator(".node-detail-main"), dialog=page.locator(".manage-agents-modal"), menu=page.locator(".agent-menu");
  const more=scope=>scope.getByRole("button",{name:/Codex · (更多|More)/});
  for(const [,lang,width,theme] of cases){
    const id=[lang,theme,width].join("-"), zh=lang==="zh";
    await start(id,lang,width,theme,node=>{
      agent={id:"d".repeat(32),name:"Codex",engine:"codex",enabled:true,ready:true,runnable:true,model:"gpt-5.4",thinking:"high",
        quota:{windows:[{name:"5h",used_percent:12},{name:"1w",used_percent:38}]}};
      node.agents=[agent];
      node.default_worker_model=node.default_chat_model={provider:"openai",engine:"codex",model:"gpt-5.4",thinking:"high"};
      node.agent_probes=[{engine:"codex",managed:true,found:true,status:"ready",version:"0.180.0",available:true,runnable:true,supports_chat:true}];
    });
    await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
    await page.locator(".device-node-card:visible").first().click();
    await more(details).waitFor();
    await page.locator(".device-secrets").getByRole("button",{name:zh?"添加环境变量":"Add environment variable"}).waitFor();
    assert.equal(await details.locator(".managed-cli [role=switch]").count(),0);
    if(process.env.SKIFF_QA_CASE==="all") await shot(id+"-card");
    for(const active of [true,false]){
      const scope=active?details:dialog;
      const disable=zh?"禁用":"Disable", enable=zh?"启用":"Enable";
      if(platform==="chrome")assert.ok((await more(scope).boundingBox()).height>=44);
      await more(scope).click();
      await menu.waitFor();
      const buttons=await menu.locator("button").allTextContents();
      assert.ok(buttons.includes(active?disable:enable) && !buttons.includes(active?enable:disable));
      assert.ok(buttons.includes(zh?"退出登录":"Sign out") && buttons.includes(zh?"卸载":"Uninstall"));
      if(active)assert.ok(buttons.includes(zh?"模型设置":"Model") && buttons.includes(zh?"查看重置卡":"View reset cards"));
      assert.equal(await menu.getByRole("switch").count(),0);
      await shot(id+(active?"-disable":"-enable"));
      assert.ok(await menu.evaluate(el=>{const r=el.getBoundingClientRect();return r.x>=0 && r.y>=0 && r.right<=innerWidth && r.bottom<=innerHeight;}));
      await menu.getByRole("button",{name:active?disable:enable,exact:true}).click();
      await menu.waitFor({state:"hidden"});
      if(active){
        await more(details).waitFor({state:"hidden"});
        await details.locator(".node-add-agent").click();
        await more(dialog).waitFor();
      }else{
        await details.locator(".managed-cli").waitFor({state:"attached"});
        await page.keyboard.press("Escape");
        await dialog.waitFor({state:"hidden"});
        await more(details).waitFor();
        assert.match(await details.innerText(),/gpt-5.4/);
      }
    }
    const path="/api/v1/nodes/node-mac/agents";
    assert.deepEqual(writes.splice(0),[["PATCH",path+"/"+agent.id,{enabled:false}],["POST",path,{engine:"codex",enabled:true}]]);
    console.log(platform,id,"disable and re-enable passed");
  }
}

async function audit({page,app,control,open,shot},platform) {
  const start=await hostFixture(page,open);
  const scans=[];
  page.on("request",req=>{if(req.url().includes("/probe-agents"))scans.push(req.url());});
  const calls=[];
  await page.route("**/nodes/node-mac/cli/claude",route=>{
    calls.push(route.request().postDataJSON().action);
    return route.fulfill({status:202,json:{action:calls.at(-1)}});
  });
  const nav=page.locator(".rail:visible,.mobile-nav:visible");
  const details=page.locator(".node-detail-main"), add=details.locator(".node-add-agent");
  const dialog=page.locator(".manage-agents-modal"), claude=details.locator(".managed-cli").filter({hasText:"Claude Code"});
  async function enter(){
    await nav.getByRole("button",{name:/^(设备|Devices)$/}).click();
    await page.locator(".device-node-card:visible").first().click();
    await details.getByRole("button",{name:platform==="electron"?/^(启用智能体|Enable agent)$/:/^(管理智能体|Manage agents)$/}).waitFor();
  }
  for(const [lang,width,theme] of [["zh",1280,"light"],["en",830,"dark"]]){
    const photo=async name=>{
      await page.mouse.move(1,1);
      const overflow=await page.locator(".managed-cli,dialog[open]").evaluateAll(rows=>rows.flatMap(el=>{
        const r=el.getBoundingClientRect();
        return r.left>=0 && r.right<=innerWidth && r.top>=0 && r.bottom<=innerHeight && el.scrollWidth<=el.clientWidth+1?[]:[[el.className,r.toJSON()]];
      }));
      assert.deepEqual(overflow,[],name);
      await shot([lang,theme,width,name].join("-"));
    };
    let mac,state;
    await start("install-"+lang,lang,width,theme,(node,workspace)=>{
      mac=node;state=workspace;
      node.agents=[{id:"d".repeat(32),engine:"codex",enabled:true,ready:true,runnable:true,model:"gpt-5.4",thinking:"high",
        quota:{windows:[{name:"5h",used_percent:12},{name:"1w",used_percent:38}]}}];
      node.agent_probes.push(...["pi-agent","opencode","qwen","kimi"].map(engine=>({engine,managed:true})));
      node.agent_probes.forEach(p=>Object.assign(p,p.engine==="codex"?
        {found:true,status:"ready",available:true,runnable:true,supports_chat:true}:{found:false,status:"not_installed",available:false,runnable:false}));
      if(platform==="electron"){
        node.agent_probes.push({engine:"cursor",found:true,available:true,runnable:true});
        node.agents.push({id:"e".repeat(32),engine:"cursor",enabled:true,ready:true,runnable:true});
      }
    });
    const row=mac.agent_probes.find(p=>p.engine==="claude");
    async function sync(change){
      Object.assign(row,change);
      await control({toolbox:mac.agent_probes.filter(p=>p.managed)});
      // Reconnecting on focus remounts the device. A session delta can include
      // the same CLI result while the pending row is still mounted.
      await Promise.all([
        page.waitForResponse(r=>["/api/v1/workspace","/api/v1/workspace/delta"].includes(new URL(r.url()).pathname)),
        page.evaluate(lang=>window.sessionUpdate("install-"+lang),lang)
      ]);
    }
    await enter();
    const help=details.getByRole("button",{name:/智能体使用说明|About agents/});
    await help.waitFor();
    await help.evaluate(el=>el.scrollIntoView({block:"center"}));
    await details.getByRole("button",{name:/Codex · (更多|More)/}).waitFor();
    assert.equal(await details.locator(".managed-cli [role=switch]").count(),0);
    assert.match(await details.innerText(),/gpt-5.4/);
    assert.deepEqual(await details.locator(".quota-percent").allTextContents(),["88%","62%"]);
    if(platform==="chrome"){
      assert.equal(await details.locator(".managed-cli").count(),1);
      await photo("web");
      await add.click();
      await dialog.waitFor();
      const buttons=dialog.getByRole("button",{name:lang==="zh"?"启用":"Enable",exact:true});
      assert.equal(await buttons.count(),7);
      for(const name of ["Pi Agent","OpenCode","Qwen Code","Kimi Code CLI"])assert.ok((await dialog.innerText()).includes(name));
      await photo("add");
      await page.keyboard.press("Escape");
      continue;
    }
    assert.equal(await page.evaluate(()=>typeof window.skiffDesktop.probeLocalAgents),"undefined");
    assert.doesNotMatch(await details.innerText(),/Cursor|扫描|Rescan|Not scanned|Not found/);
    assert.equal(await details.locator(".managed-cli").count(),1);
    await details.locator(".agent-more").waitFor();
    await photo("installed");
    async function install(){
      await add.click();
      await dialog.waitFor();
      assert.equal(await dialog.locator(".managed-cli").count(),7);
      assert.equal(await dialog.locator(".manage-agent-row").count(),0);
      assert.doesNotMatch(await dialog.innerText(),/Cursor|扫描|Rescan|Not scanned|Not found/);
      await photo("add");
      await dialog.locator(".managed-cli").filter({hasText:"Claude Code"}).getByRole("button",{name:/^(启用|Enable)$/}).click();
      await dialog.waitFor({state:"hidden"});
      await claude.waitFor();
      assert.doesNotMatch(await claude.innerText(),/%/);
    }
    await install();
    await sync({progress:{action:"install",bytes:37,total:100}});
    await claude.getByText(lang==="zh"?"正在启用 37%":"Enabling 37%").waitFor();
    await photo("progress");
    await sync({progress:{action:"install",error:"network"}});
    await claude.waitFor({state:"hidden"});
    await page.locator(".toast[data-tone=error]").filter({hasText:lang==="zh"?"启用失败":"Couldn’t enable"}).waitFor();
    await photo("failure");
    await nav.getByRole("button",{name:/^(对话|Chats)$/}).click();
    await details.waitFor({state:"hidden"});
    await enter();
    assert.equal(await claude.count(),0);
    await page.locator(".toast").waitFor({state:"hidden"});
    await add.evaluate(el=>el.scrollIntoView({block:"center"}));
    await photo("reentry");
    await install();
    await sync({progress:null,found:true,status:"needs_login"});
    await claude.getByRole("button",{name:/登录|Sign in/}).waitFor();
    await photo("success");
    mac.agents=[];
    mac.agent_probes.forEach(p=>Object.assign(p,{found:false,status:"not_installed",available:false,runnable:false}));
    await sync({});
    await details.locator(".managed-cli").first().waitFor({state:"hidden"});
    assert.ok(await add.isVisible() && await help.isVisible());
    await photo("empty");
    if(lang==="zh"){
      for(const [catalog,expected,name] of [[[row],"Claude Code","changed-catalog"],[[],"暂无可启用","empty-catalog"],[null,"暂时无法获取","unavailable"]]){
        await control({toolbox:catalog});
        await page.waitForTimeout(330); // App foreground events are debounced for 300 ms.
        await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
        await add.click();
        await dialog.getByText(expected,{exact:false}).waitFor();
        assert.equal(await dialog.locator(".managed-cli").count(),catalog?.length||0);
        await photo(name);
        await page.keyboard.press("Escape");
      }
      await add.click();
      await dialog.waitFor();
      mac.online=mac.host_ready=false;
      state.onboarding.ready_host_node_ids=[];
      Object.assign(state.bots[0],{host_online:false,online:false,availability:"host_offline"});
      await sync({});
      await details.getByText(/离线/).first().waitFor();
      await dialog.waitFor({state:"detached"});
      assert.equal(await add.count(),0);
      assert.equal(await dialog.locator(".managed-cli").count(),0);
      await photo("offline");
    }
    if(lang==="en"){
      await sync({progress:{action:"install",bytes:41,total:100}});
      await claude.getByText(/41%/).waitFor();
    }
  }
  assert.deepEqual(calls,platform==="chrome"?[]:Array(4).fill("install"));
  assert.deepEqual(scans,[]);
  const reads=platform==="electron"?await app.evaluate(()=>globalThis.qa.toolboxCalls):[];
  if(platform==="electron")assert.ok(reads.length>=4);
  console.log(JSON.stringify({platform,scans,reads,calls}));
}
(async()=>{
  const platforms=["electron","chrome"];
  if(process.argv.includes("--agent-menu")){
    const menu=[];
    for(const platform of platforms)for(const lang of ["zh","en"])
      for(const width of [1280,platform==="chrome"?390:830])for(const theme of ["light","dark"])
        menu.push([platform,lang,width,theme]);
    const selected=selectCases(menu);
    for(const platform of platforms){
      const cases=selected.filter(([id])=>id===platform);
      if(cases.length)await run(platform,false,ctx=>agentMenu(ctx,platform,cases),platform==="chrome");
    }
    return;
  }
  const selected=selectCases(platforms,id=>id);
  for(const platform of selected)await run(platform,false,ctx=>audit(ctx,platform));
  if(!selected.includes("electron"))return;
  // Restart with two cached installs. Only one survives the live status read.
  await run("electron",true,async({page,open,shot,control})=>{
    let fresh;
    const start=await hostFixture(page,open);
    await start("install-en","en",980,"light",node=>{
      node.agent_probes.forEach(p=>Object.assign(p,{found:false,status:"not_installed",available:false,runnable:false}));
      for(const p of node.agent_probes.slice(1,3)) p.progress={action:"install",bytes:41,total:100};
      fresh=structuredClone(node.agent_probes);
      delete fresh[2].progress;
      fresh[1].progress.bytes=58;
    });
    await control({toolbox:fresh});
    await page.locator(".rail").getByRole("button",{name:"Devices"}).click();
    await page.locator(".device-node-card:visible").first().click();
    const rows=page.locator(".node-detail-main .managed-cli");
    await rows.getByText(/58%/).waitFor();
    assert.equal(await rows.count(),1);
    assert.match(await rows.innerText(),/Agy/);
    await rows.evaluate(el=>el.scrollIntoView({block:"center"}));
    await shot("restart-active");
    await page.locator(".node-add-agent").click();
    const dialog=page.locator(".manage-agents-modal");
    await dialog.getByText("Claude Code").waitFor();
    assert.doesNotMatch(await dialog.innerText(),/Agy/);
    await shot("restart-retry");
  });
  console.log("697 desktop installs and browser controls passed");
})().catch(e=>{console.error(e);process.exitCode=1;});
