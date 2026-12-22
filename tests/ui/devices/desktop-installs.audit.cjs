// Production renderer with isolated Electron preload, fake workspace and runner.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");

async function audit({page,open,shot},platform) {
  const errors=[], calls=[];
  page.on("pageerror",e=>errors.push(e.message));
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
    await add.waitFor();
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
    let mac;
    await open("install-"+lang,"history",lang,width,theme,node=>{
      mac=node;
      node.agents=[{id:"local",engine:"codex",enabled:true,ready:true,runnable:true,model:"gpt-5.4",thinking:"high",
        quota:{windows:[{name:"5h",used_percent:12},{name:"1w",used_percent:38}]}}];
      node.agent_probes.forEach(p=>Object.assign(p,p.engine==="codex"?
        {found:true,status:"ready",available:true,runnable:true}:{found:false,status:"not_installed",available:false,runnable:false}));
    });
    const row=mac.agent_probes.find(p=>p.engine==="claude");
    await page.route("**/nodes/node-mac/probe-agents",route=>route.fulfill({json:{agent_probes:mac.agent_probes}}));
    async function sync(change){
      Object.assign(row,change);
      await page.waitForTimeout(330);
      await Promise.all([page.waitForResponse(r=>new URL(r.url()).pathname==="/api/v1/workspace"),page.evaluate(()=>window.dispatchEvent(new Event("focus")))]);
    }
    await enter();
    await details.locator(".agent-help").waitFor();
    await details.locator(".agent-help").evaluate(el=>el.scrollIntoView({block:"center"}));
    await details.getByRole("switch",{name:"Codex",checked:true}).waitFor();
    assert.match(await details.innerText(),/gpt-5.4/);
    assert.deepEqual(await details.locator(".quota-percent").allTextContents(),["88%","62%"]);
    if(platform==="chrome"){
      assert.equal(await details.locator(".managed-cli").count(),4);
      await photo("web");
      continue;
    }
    assert.equal(await details.locator(".managed-cli").count(),1);
    await details.locator(".agent-more").waitFor();
    await photo("installed");
    async function install(){
      await add.click();
      await dialog.waitFor();
      assert.equal(await dialog.locator(".managed-cli").count(),3);
      assert.ok(await dialog.locator(".manage-agent-row").count()>0);
      await photo("add");
      await dialog.locator(".managed-cli").filter({hasText:"Claude Code"}).getByRole("button",{name:/^(安装|Install)$/}).click();
      await dialog.waitFor({state:"hidden"});
      await claude.waitFor();
      assert.doesNotMatch(await claude.innerText(),/%/);
    }
    await install();
    await sync({progress:{action:"install",bytes:37,total:100}});
    await claude.getByText(/37%/).waitFor();
    await photo("progress");
    await sync({progress:{action:"install",error:"network"}});
    await claude.waitFor({state:"hidden"});
    await page.locator(".toast[data-tone=error]").waitFor();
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
    assert.ok(await add.isVisible() && await details.locator(".agent-help").isVisible());
    await photo("empty");
    if(lang==="en"){
      await sync({progress:{action:"install",bytes:41,total:100}});
      await claude.getByText(/41%/).waitFor();
    }
  }
  assert.deepEqual(calls,platform==="chrome"?[]:Array(4).fill("install"));
  assert.deepEqual(errors,[]);
}
(async()=>{
  for(const platform of ["electron","chrome"]) await run(platform,false,ctx=>audit(ctx,platform));
  // Restart with two cached installs. Only one survives the live scan.
  await run("electron",true,async({page,open,shot})=>{
    let fresh;
    await open("install-en","history","en",980,"light",node=>{
      node.agent_probes.forEach(p=>Object.assign(p,{found:false,status:"not_installed",available:false,runnable:false}));
      for(const p of node.agent_probes.slice(1,3)) p.progress={action:"install",bytes:41,total:100};
      fresh=structuredClone(node.agent_probes);
      delete fresh[2].progress;
      fresh[1].progress.bytes=58;
    });
    await page.route("**/nodes/node-mac/probe-agents",route=>route.fulfill({json:{agent_probes:fresh}}));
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
