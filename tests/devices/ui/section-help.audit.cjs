// Production renderer, synthetic devices and IPC only. See tests/devices/index.md.
const assert = require("node:assert/strict");
const run = require("./local-setup.audit.cjs");
const {selectCases} = require("../../shared/browser.cjs");

async function audit({page,app,openConnected,shot},platform,lang,width,theme) {
  const electron=platform==="electron";
  const requests=[];
  page.on("request",r=>{if(/\/nodes\/.*\/(tools|agents|cli)/.test(r.url())) requests.push(r.url());});
  const history=()=>electron ? app.evaluate(()=>[globalThis.qa.calls,globalThis.qa.permissions]) : [];
  const name=[lang,width,theme,"device"].join("-");
  await page.route("**/nodes/node-mac/secrets",r=>r.fulfill({json:{node_id:"node-mac",online:true,secrets:[]}}));
  await openConnected("help",lang,width,theme);
  await page.locator(".rail:visible,.mobile-nav:visible").getByRole("button",{name:/^(设备|Devices)$/}).click();
  await page.locator(".device-node-card:visible").first().click();
  await page.getByRole("button",{name:/第三方工具使用说明|About third-party tools/}).waitFor();
  const detail=page.locator(".node-detail-scroll .detail-inner"), pop=page.locator(".agent-help-popup");
  if(electron) await detail.locator(".folder-permissions-setting h3 button").click();
  await detail.getByRole("button",{name:/环境变量使用说明|About environment variables/}).waitFor();
  const triggers=detail.locator(".agent-help");
  assert.equal(await triggers.count(),3);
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
  assert.ok(await detail.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
  await shot(name);
  const before=await history();
  requests.length=0;
  {
    const trigger=detail.getByRole("button",{name:/第三方工具使用说明|About third-party tools/});
    await trigger.press("Space");
    await pop.waitFor();
    assert.equal(await trigger.getAttribute("aria-expanded"),"true");
    assert.match(await pop.innerText(),/授权的范围|permissions you grant/);
    assert.ok(await pop.evaluate(el=>{
      const r=el.getBoundingClientRect();
      return r.x>=0 && r.y>=0 && r.right<=innerWidth && r.bottom<=innerHeight && el.scrollWidth<=el.clientWidth+1;
    }));
    await shot(name+"-tools");
    await pop.getByRole("button",{name:/关闭说明|Close help/}).click();
    await pop.waitFor({state:"hidden"});
    assert.ok(await trigger.evaluate(el=>el===document.activeElement));
    await trigger.click();
    await pop.waitFor();
    await detail.locator("h3").first().click();
    await pop.waitFor({state:"hidden"});
  }
  assert.deepEqual(await history(),before);
  assert.deepEqual(requests,[]);
  console.log(name,layout,"passed");
}
(async()=>{
  for(const args of selectCases([["chrome","zh",1280,"light"],["chrome","en",360,"dark"],["electron","zh",1280,"light"],["electron","en",760,"dark"]]))
    await run(args[0],false,ctx=>audit(ctx,...args),args[0]==="chrome");
})()
  .catch(e=>{console.error(e);process.exitCode=1;});
