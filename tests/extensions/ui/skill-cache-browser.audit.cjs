// Production renderer, isolated Electron profile and synthetic IPC. Never use a native runner.
const assert = require("node:assert/strict");
const run = require("../../devices/ui/local-setup.audit.cjs");
const {complete} = require("../../../packages/protocol/testdata/host-v1/http.json");
async function audit({page,app,open,shot},lang,width,theme,filled,desktop) {
  const name=[width,theme,lang,filled?"rows":"empty"].join("-");
  const photo=async label=>{await page.waitForTimeout(230);await shot(name+"-"+label);};
  const calls=()=>app.evaluate(()=>[...globalThis.qa.calls,...globalThis.qa.permissions]);
  const loc=s=>page.locator(s);
  const errors=[];
  page.on("pageerror",e=>errors.push(e.message));
  await page.addInitScript(ready=>{
    const fetch=window.fetch;
    window.fetch=(url,opts)=>new URL(url,location.href).pathname!=="/notifications/stream"?fetch(url,opts):
      Promise.resolve(new Response(new ReadableStream({start(stream){
        stream.enqueue(new TextEncoder().encode("event: ready\ndata: "+JSON.stringify(ready)+"\n\n"));
      }}),{headers:{"Content-Type":"text/event-stream"}}));
  },require("../../../packages/protocol/testdata/host-v1/sse.json").events[0].data);
  await open("a".repeat(32),"blank",lang,width,theme,(node,state)=>{
    const id=node.node_id;
    const base=complete.body.nodes[0];
    const model={engine:"codex",provider:"example",model:"model-a"};
    const disks=["Macintosh HD","Backup"].map((name,i)=>({id:"disk"+i,name,total_bytes:512*2**30,
      used_bytes:(232-i*80)*2**30,free_bytes:(280+i*80)*2**30}));
    Object.assign(node,base,{node_id:id,name:"MacBook Pro",alias:"",os_version:"macOS 15.4",
      model_catalog:filled?[{...model,model_label:"Model A",thinking_levels:[],supports_chat:true,supports_worker:true}]:[],
      ...(filled && {default_chat_model:model,default_worker_model:model}),
      capabilities:{...base.capabilities,configure_agents:true,register_models:true},
      metrics:{cpu_percent:18,memory_used_bytes:12*2**30,memory_total_bytes:32*2**30,disks},
      tools:[{id:"github",name:"GitHub",manageable:true,installed:false,logged_in:false,status:"not_installed",supports_remote_login:false}]});
    state.nodes.push({...node,node_id:"desk-remote",name:"Ubuntu",os_version:"Ubuntu 24.04",device_type:"server",
      supports_terminal:true,host_bot_ids:[],metrics:{...node.metrics,disks:[{...disks[0],name:"System"}]}});
    Object.assign(state,{cursor:complete.body.cursor,host_schema_version:1,bots:[{...complete.body.bots[0],host_node_id:id}],
      secrets:filled?[{name:"EXAMPLE_TOKEN",description:"Demo",updated_at:"2026-01-01T00:00:00Z"}]:[],
      onboarding:{...complete.body.onboarding,setup_host_node_id:id,configured_host_node_ids:[id,"desk-remote"],ready_host_node_ids:[id,"desk-remote"]}});
    Object.assign(state.sessions[0],{id:state.onboarding.first_session_id,bot_id:state.onboarding.first_bot_id});
  });
  const cache=loc(".skill-cache-setting"), more=loc(".storage-more"), folders=loc(".folder-permissions-setting");
  const avatar=loc(".account-button"), menu=loc(".account-options"), settings=loc(".settings-dialog");
  await avatar.hover();
  await menu.hover();
  assert.deepEqual(await menu.locator("button").allTextContents(),lang==="zh"?["账号","设置"]:["Account","Settings"]);
  assert.equal(await loc(".account-identity,.account-options .lucide-chevron-right").count(),0);
  await photo("menu");
  await menu.locator("button").first().click();
  await loc(".profile-nickname").waitFor();
  await photo("account");
  await loc(".profile-signout").click();
  await photo("cancel");
  await loc("dialog[open]").last().getByRole("button",{name:/^(取消|Cancel)$/}).click();
  await loc(".profile-nickname").waitFor();
  await page.keyboard.press("Escape");
  await avatar.hover();
  await menu.locator("button").last().click();
  await settings.locator(".updates").waitFor();
  assert.equal(await settings.locator(".account-center-nav,.profile-identity,.skill-cache-setting,.folder-permissions-setting").count(),0);
  if(desktop){
    await settings.locator(".power-setting").waitFor();
    await settings.getByText("/Demo/Downloads",{exact:true}).waitFor();
    assert.deepEqual(await calls(),[]);
  }else assert.equal(await settings.locator(".receive-directory").count(),0);
  await photo("settings");
  assert(await settings.evaluate(el=>{
    const r=el.getBoundingClientRect();
    return Math.abs(r.left+r.right-innerWidth)<2 && Math.abs(r.top+r.bottom-innerHeight)<2 &&
      r.height<innerHeight && el.querySelector(".modal-body").scrollWidth<=el.querySelector(".modal-body").clientWidth+1;
  }));
  await page.keyboard.press("Escape");
  assert(await avatar.evaluate(el=>el===document.activeElement));
  await page.keyboard.press("Control+,");
  await settings.waitFor();
  await page.keyboard.press("Escape");
  await loc(".rail").getByRole("button",{name:/^(设备|Devices)$/}).click();
  const device=title=>loc(".device-node-card").filter({hasText:title}).first();
  await device("Ubuntu").click();
  await loc(".node-title-row h1").filter({hasText:"Ubuntu"}).waitFor();
  assert.equal(await loc(".node-title-row [role=switch],.storage-more,.folder-permissions-setting").count(),0);
  for (const quick of [false,true]){
    const trigger=quick?device("Ubuntu").locator("xpath=..").locator(".node-quick"):loc(".node-title-row .node-more");
    await trigger.press("Enter");
    const actions=loc(".node-menu");
    await actions.waitFor();
    await photo(quick?"quick":"server");
    const lines=await actions.locator("button").evaluateAll(items=>items.map(el=>{
      const range=document.createRange();range.selectNodeContents(el.lastChild);
      const b=el.getBoundingClientRect(), icon=el.querySelector("svg").getBoundingClientRect(), text=range.getBoundingClientRect();
      return [icon.left,text.left,icon.y+icon.height/2-text.y-text.height/2,b.height,getComputedStyle(el).backgroundColor];
    }));
    console.log(name,quick?"quick":"server",JSON.stringify(lines));
    assert.equal(lines.at(-1)[4],"rgba(0, 0, 0, 0)");
    assert(lines.length>=3 && lines.every(([x,left,dy,h])=>x===lines[0][0] && left===lines[0][1] && Math.abs(dy)<=1 && h>=35 && h===lines[0][3]));
    if(!quick){
      await actions.locator(".device-delete").press("Enter");
      await loc("dialog[open] .danger").waitFor();
      await photo("delete-confirm");
      await page.keyboard.press("Escape");
      await trigger.press("Enter");
    }
    await page.keyboard.press("Escape");
    await actions.waitFor({state:"hidden"});
    assert(await trigger.evaluate(el=>el===document.activeElement));
  }
  // On wide screens opening Devices can select the first (local) device automatically.
  const earlier=desktop?await calls():[];
  assert(earlier.every(call=>call==="list"));
  const history=()=>app.evaluate((_,n)=>[...globalThis.qa.calls,...globalThis.qa.permissions.slice(n)],earlier.length);
  await device("MacBook Pro").click();
  await loc(".device-secrets .node-add-agent").waitFor();
  await loc(".model-row").last().waitFor();
  if(filled)assert.equal(await loc(".device-models .model-value").count(),2);
  await loc(".node-title-row .node-more").click();
  assert(await loc(".node-menu .device-delete").isDisabled());
  await page.keyboard.press("Escape");
  assert.equal(await loc(".model-register").count(),0);
  await loc(".model-row").last().click();
  await loc("dialog .model-register").waitFor();
  await photo("picker");
  await loc(".model-register").click();
  await loc("dialog select").first().waitFor();
  await photo("channels");
  await page.keyboard.press("Escape");
  if(!desktop){
    assert.equal(await more.count()+await folders.count(),0);
    await photo("web");
    return;
  }
  await folders.locator("li").first().waitFor();
  assert.deepEqual(await history(),["list"]);
  assert.equal(await loc(".device-disks .storage-meter").count(),2);
  const order=await page.evaluate(()=>[".node-title-row",".device-disks",".folder-permissions-setting",".device-models",".node-detail-main .node-add-agent",".node-add-tool",".device-secrets"].map(s=>document.querySelector(s).getBoundingClientRect().y));
  assert(order.every((y,i)=>!i||y>order[i-1]));
  await loc(".node-detail-scroll").evaluate(el=>el.scrollTop=0);
  await photo("device");
  const buttons=loc(".node-detail-scroll :is(.storage-more,.node-add-agent,.node-add-tool)");
  await buttons.nth(3).waitFor();
  await buttons.last().scrollIntoViewIfNeeded();
  await photo("actions");
  const positions=await buttons.evaluateAll(items=>items.map(el=>{
    const b=el.getBoundingClientRect(), icon=el.querySelector("svg").getBoundingClientRect();
    return [icon.x+icon.width/2,b.width,b.height];
  }));
  console.log(name,JSON.stringify(positions));
  assert.equal(positions.length,4);
  assert.equal(await loc(".device-secret-row").count(),Number(filled));
  assert(positions.every(([x,w,h])=>x===positions[0][0]&&w>=32&&h>=32));
  await more.click();
  await cache.getByText(/24 KB/).waitFor();
  await photo("storage");
  await cache.locator("button").click();
  await photo("confirm");
  await page.keyboard.press("Escape");
  assert.deepEqual(await history(),["stats","list"]);
  await more.click();
  await cache.locator("button").click();
  await loc("dialog[open] .primary").click();
  await loc(".toast").filter({hasText:/已清理|Cleared/}).waitFor();
  await more.click();
  await cache.getByText(/12 KB/).waitFor();
  await photo("cleared");
  await page.keyboard.press("Escape");
  await folders.locator("li button").nth(2).click();
  await loc("dialog[open]").getByRole("button",{name:/重新检查|Check again/}).click();
  await folders.locator("li").nth(2).locator(".granted").waitFor();
  await folders.locator("h3 button").click();
  await folders.locator("h3 button").click();
  await device("Ubuntu").click();
  await loc(".node-title-row h1").filter({hasText:"Ubuntu"}).waitFor();
  assert.equal(await folders.count()+await more.count(),0);
  assert.deepEqual(await history(),["stats","stats","clear","stats","list","downloads"]);
  await photo("remote");
  await device("MacBook Pro").click();
  await folders.locator("li").nth(2).locator(".granted").waitFor();
  await photo("restored");
  assert.deepEqual(await history(),["stats","stats","clear","stats","list","downloads","list"]);
  assert.deepEqual(errors,[]);
}
(async()=>{
  const {selectCases}=require("../../shared/browser.cjs");
  const cases=[[1291,"light","zh"],[780,"dark","en"]].flatMap(row=>
    [["electron","empty"],["electron","rows"],["chrome","empty"]].map(([platform,data])=>[platform,...row,data]));
  for(const [platform,width,theme,lang,data] of selectCases(cases)){
    await run(platform,false,ctx=>audit(ctx,lang,width,theme,data==="rows",platform==="electron"));
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
