// Production renderer, synthetic devices and IPC only. See tests/ui/README.md.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");

async function audit({page,app,open,shot},electron) {
  const errors=[], requests=[];
  page.on("pageerror",e=>errors.push(e.message));
  page.on("request",r=>{if(/\/nodes\/.*\/(tools|agents|cli)/.test(r.url())) requests.push(r.url());});
  const history=()=>electron ? app.evaluate(()=>[globalThis.qa.calls,globalThis.qa.permissions]) : [];
  for(const [lang,width,theme,cloud] of [["zh",1280,"light",false],["en",electron?760:360,"dark",false],["zh",390,"dark",true]]) {
    const name=[lang,width,theme,cloud?"cloud":"device"].join("-");
    await open("help",cloud?"cloud-help":"help",lang,width,theme);
    await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
    await page.locator(".device-node-card:visible").first().click();
    await page.locator(".device-tool button").waitFor();
    const detail=page.locator(".node-detail-main"), pop=page.locator(".agent-help-popup");
    if(electron && !cloud) await detail.locator(".folder-permissions-setting h3 button").click();
    if(cloud) await detail.getByText("暂无可用智能体").waitFor();
    const triggers=detail.locator(".agent-help");
    assert.equal(await triggers.count(),cloud?2:3);
    const layout=await triggers.evaluateAll(nodes=>nodes.map(b=>{
      const h=b.previousElementSibling.getBoundingClientRect(),r=b.getBoundingClientRect(),i=b.querySelector("svg").getBoundingClientRect();
      return [i.width,r.width,r.height,Math.round(i.left-h.right),Math.round(i.y+i.height/2-h.y-h.height/2)];
    }));
    for(const row of layout){
      assert.deepEqual(row,layout[0]);
      assert.equal(row[0],16);
      assert.equal(row[1],electron?26:44);
      assert.equal(row[4],0);
    }
    if(!cloud) await detail.locator(".working-folders").evaluate(el=>el.scrollIntoView({block:"start"}));
    assert.ok(await detail.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
    await shot(name);
    const before=await history();
    requests.length=0;
    for(const kind of cloud?["agents","tools"]:["folders","tools"]){
      const folder=kind==="folders";
      const trigger=detail.getByRole("button",{name:kind==="agents"?/了解云电脑智能体|About cloud agents/:folder?/工作文件夹使用说明|About working folders/:/第三方工具使用说明|About third-party tools/});
      await trigger.press(folder?"Enter":"Space");
      await pop.waitFor();
      assert.equal(await trigger.getAttribute("aria-expanded"),"true");
      assert.match(await pop.innerText(),kind==="agents"?/默认项|default agent/:folder?/受系统保护|system permissions/:/授权的范围|permissions you grant/);
      assert.ok(await pop.evaluate(el=>{
        const r=el.getBoundingClientRect();
        return r.x>=0 && r.y>=0 && r.right<=innerWidth && r.bottom<=innerHeight && el.scrollWidth<=el.clientWidth+1;
      }));
      await shot(name+"-"+kind);
      if(folder) await page.keyboard.press("Escape");
      else await pop.getByRole("button",{name:/关闭说明|Close help/}).click();
      await pop.waitFor({state:"hidden"});
      assert.ok(await trigger.evaluate(el=>el===document.activeElement));
      await trigger.click();
      await pop.waitFor();
      await detail.locator("h3").last().click();
      await pop.waitFor({state:"hidden"});
    }
    assert.deepEqual(await history(),before);
    assert.deepEqual(requests,[]);
    assert.deepEqual(errors,[]);
    console.log(name,layout,"passed");
  }
}
(async()=>{for(const platform of ["electron","chrome"]) await run(platform,false,ctx=>audit(ctx,platform==="electron"),platform==="chrome");})()
  .catch(e=>{console.error(e);process.exitCode=1;});
