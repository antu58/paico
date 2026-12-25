// Build web + desktop first. Reuse the isolated production-renderer harness, never real folders.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");

async function audit({page,app,open,control,shot},platform,lang,width,theme) {
  const electron=platform==="electron", windows=platform==="win32";
  const fixture=require("./folder-permissions.fixture.cjs")();
  const history=()=>electron ? app.evaluate(()=>globalThis.qa.permissions) : fixture.calls;
  const errors=[];
  page.on("pageerror",e=>errors.push(e.message));
  if(!electron){
    for(const [name,fn] of Object.entries(fixture)) if(typeof fn==="function") await page.exposeFunction(name,fn);
    await page.addInitScript(platform=>{
      const runner=async()=>({running:true,configured:true,node_id:"node-mac"});
      window.skiffDesktop={
        isDesktop:true,windowChrome:{platform,immersive:true,titleBarHeight:42,controlsSide:platform==="darwin"?"left":"right",insetLeft:platform==="darwin"?80:0,insetRight:0},
        authSession:async()=>({token:"fixture",name:"Demo",email:"demo@example.invalid",expiresAt:Date.now()+3600000,loginId:"new"}),
        serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture"}),
        runnerStatus:runner,configureRunner:runner,startRunner:runner,
        powerSettings:async()=>({preventSleep:false}),receiveDir:async()=>"/Demo/Downloads",
        folderPermissionsList:window.folderPermissionsList,folderPermissionCheck:window.folderPermissionCheck,
        openSystemPrivacySettings:window.openSystemPrivacySettings,
      };
    },platform);
  }
  const photo=async stage=>{
    await page.mouse.move(1,1);
    const bad=await page.locator(".folder-permissions-setting,.folder-permissions-list li,dialog[open]").evaluateAll(nodes=>
      nodes.some(el=>el.scrollWidth>el.clientWidth+1 || el.getBoundingClientRect().right>innerWidth+1));
    assert.ok(!bad,"horizontal overflow");
    assert.equal(await page.locator(".toast [role=alert]").count(),0);
    await shot([electron?"mac":platform,lang,theme,width,stage].join("-"));
  };
  const {complete}=require("../../../packages/protocol/testdata/host-v1/http.json");
  await page.addInitScript(ready=>{
    const fetch=window.fetch;
    window.fetch=(url,opts)=>new URL(url,location.href).pathname!=="/notifications/stream" ? fetch(url,opts) :
      Promise.resolve(new Response(new ReadableStream({start(stream){
        stream.enqueue(new TextEncoder().encode("event: ready\ndata: "+JSON.stringify(ready)+"\n\n"));
      }}),{headers:{"Content-Type":"text/event-stream"}}));
  },require("../../../packages/protocol/testdata/host-v1/sse.json").events[0].data);
  await open("a".repeat(32),windows?"windows":"blank",lang,width,theme,(node,state)=>{
    const id=node.node_id;
    Object.assign(node,complete.body.nodes[0],{node_id:id,name:node.name});
    Object.assign(state,{cursor:complete.body.cursor,host_schema_version:1,bots:[{...complete.body.bots[0],host_node_id:id}],
      onboarding:{...complete.body.onboarding,setup_host_node_id:id,configured_host_node_ids:[id],ready_host_node_ids:[id]}});
    Object.assign(state.sessions[0],{id:state.onboarding.first_session_id,bot_id:state.onboarding.first_bot_id});
  });
  assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
  assert.deepEqual(await history(),[]);
  await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
  await page.locator(".device-node-card:visible").first().click();
  const sys=page.locator(".folder-permissions-setting");
  assert.equal(await page.locator(".working-folders").count(),0);
  if(windows){
    assert.equal(await sys.count(),0);
    assert.deepEqual(await history(),[]);
    await photo("windows");
    assert.deepEqual(errors,[]);
    return;
  }
  const toggle=sys.locator("h3 button");
  await sys.locator("li").last().waitFor();
  assert.equal(await sys.locator("li").count(),5);
  assert.match(await sys.innerText(),/位置不存在|Not found/);
  assert.match(await sys.innerText(),/检查失败|Check failed/);
  assert.doesNotMatch(await sys.innerText(),/预授权|完全磁盘|Authorize all|Full Disk|重新检测|Check again/);
  await sys.scrollIntoViewIfNeeded();
  await photo("mixed");
  await page.getByRole("button",{name:/智能体使用说明|About agents/}).click();
  const help=page.locator(".agent-help-popup");
  await help.waitFor();
  await photo("agents");
  assert.match(await help.innerText(),/不会撤销|won’t undo/);
  await page.keyboard.press("Escape");
  await help.waitFor({state:"hidden"});
  assert.equal(await sys.locator(".granted").count(),1);
  assert.match(await sys.innerText(),/未检查|Not checked/);
  assert.equal(await sys.locator(".denied").count(),1);
  const dialog=page.getByRole("dialog");
  await toggle.click();
  assert.equal(await sys.locator("li").count(),0);
  await toggle.click();
  assert.doesNotMatch(await sys.innerText(),/刷新列表|Refresh list|上次检查|Last check/);
  for (const i of [0,2,3,4]) {
    await sys.locator(".folder-result").nth(i).click();
    await dialog.waitFor();
    assert.equal(await dialog.getByRole("button",{name:/打开系统设置|Open System Settings/}).count(),0);
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"hidden"});
  }
  await sys.getByRole("button",{name:/如何开启 · 文稿|How to allow · Documents/}).click();
  await dialog.getByText(/可能会询问|may ask/).waitFor();
  assert.deepEqual(await history(),["list"]);
  if(electron)await photo("guide");
  await dialog.getByRole("button",{name:/打开系统设置|Open System Settings/}).click();
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await page.locator('.node-detail-main[aria-busy="false"]').waitFor();
  assert.deepEqual(await history(),["list","files_and_folders"]);
  await dialog.getByRole("button",{name:/重新检查|Check again/}).click();
  await dialog.waitFor({state:"hidden"});
  await sys.locator("li").nth(1).locator(".granted").waitFor();
  await sys.getByRole("button",{name:/查看详情 · 下载|Details · Downloads/}).click();
  await dialog.getByRole("button",{name:/重新检查|Check again/}).click();
  await sys.locator("li").nth(2).locator(".granted").waitFor();
  await sys.getByRole("button",{name:/查看详情 · Archive|Details · Archive/}).click();
  await dialog.getByRole("button",{name:/重新检查|Check again/}).click();
  await sys.locator("li").last().locator(".granted").waitFor();
  assert.equal(await sys.locator(".granted").count(),4);
  assert.deepEqual(await history(),["list","files_and_folders","documents","downloads","volume:Archive"]);
  if(electron && lang==="zh"){
    await photo("accessible");
  }
  if(!electron){
    await page.keyboard.press("Control+,");
    await dialog.getByRole("button",{name:/^(本机设备|Local Device)$/}).click();
    const section=dialog.locator(".folder-permissions-setting");
    await section.locator("li").last().waitFor();
    await section.scrollIntoViewIfNeeded();
    assert.deepEqual(await history(),["list","files_and_folders","documents","downloads","volume:Archive","list"]);
    await photo("settings");
  }
  assert.deepEqual(errors,[]);
  console.log(platform,lang,width,await history());
}
(async()=>{
  for(const args of [["darwin","zh",1280,"dark"],["darwin","en",780,"light"],["win32","zh",1080,"light"],["electron","zh",1280,"light"],["electron","en",820,"dark"]])
    await run(args[0]==="electron"?"electron":"chrome",false,ctx=>audit(ctx,...args));
})().catch(e=>{console.error(e);process.exitCode=1;});
