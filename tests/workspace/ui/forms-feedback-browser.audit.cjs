// Isolated Preview build served on loopback. Run with NODE_PATH resolving Playwright.
const {chromium} = require("playwright");
const assert = require("node:assert/strict");
const {join} = require("node:path");
const {mkdirSync,writeFileSync} = require("node:fs");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.ok(["127.0.0.1","localhost"].includes(new URL(url).hostname));
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out,{recursive:true});
const results=[];

async function audit(page,scene,width,height,lang,theme) {
  const prefix=[scene,theme,lang,width].join("-"), mobile=width<768;
  const t=(zh,en)=>lang==="zh"?zh:en;
  const loc=selector=>page.locator(selector);
  const button=(scope,name)=>scope.getByRole("button",{name,exact:true});
  const nav=name=>button(loc(mobile?".mobile-nav":".rail"),name).click();
  const library=async name=>{
    if(!mobile) return nav(name);
    await nav(t("我的","Me"));
    await button(loc(".profile-page"),name).click();
  };
  const shot=async scene=>{
    await page.mouse.move(1,1);
    await page.screenshot({path:join(out,prefix+"-"+scene+".png"),animations:"disabled"});
  };
  const errors=[];
  page.on("console",msg=>{if(msg.type()==="error") errors.push(msg.text());});
  page.on("pageerror",e=>errors.push(e.message));
  page.setDefaultTimeout(5000);
  await page.addInitScript(({theme,lang})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
  },{theme,lang});
  await page.goto(url);
  await loc('[data-auth-state="signed-in"]').waitFor();
  const result={prefix,errors};
  if(scene==="skill"){
    await library(t("技能","Skills"));
    if(mobile && !await loc(".context-sidebar").isVisible()) await button(page,t("展开列表","Open list")).click();
    await loc(".context-sidebar .list-row").first().click();
    await loc(".skill-title-actions .node-more").click();
    await button(loc(".skill-menu"),t("编辑","Edit")).click();
    const editor=loc(".skill-edit-form");
    await editor.waitFor();
    const measure=()=>editor.evaluate(form=>{
      const scroll=form.querySelector(".skill-edit-scroll");
      const title=document.querySelector(".skill-title-row").getBoundingClientRect();
      const buttons=Array.from(form.querySelectorAll("footer button"),b=>{
        const r=b.getBoundingClientRect();
        const visible=r.left>=0 && r.top>=0 && r.right<=innerWidth && r.bottom<=innerHeight &&
          [r.top+1,r.y+r.height/2,r.bottom-1].every(y=>b.contains(document.elementFromPoint(r.x+r.width/2,y)));
        return {y:r.y,height:r.height,visible};
      });
      return {buttons,titleY:title.y,scroll:scroll.scrollTop,overflow:Math.max(...[scroll,form,form.parentElement].map(el=>el.scrollWidth-el.clientWidth)),
        gap:form.querySelector("footer").getBoundingClientRect().top-scroll.querySelector(".section:last-child").getBoundingClientRect().bottom};
    });
    await shot("skill-edit");
    const initial=await measure();
    assert.equal(initial.buttons.length,2);
    assert.ok(initial.buttons.every(b=>b.visible && b.y+b.height<=height && b.height>=(mobile?44:36)),JSON.stringify(initial));
    assert.equal(initial.overflow,0);
    await loc(".skill-edit-scroll").evaluate(el=>el.scrollTop=el.scrollHeight);
    const end=await measure();
    assert.deepEqual(end.buttons,initial.buttons);
    assert.equal(end.titleY,initial.titleY);
    assert.ok(end.gap>=16,JSON.stringify(end));
    await shot("skill-end");
    await editor.locator("footer .secondary").click();
    await loc(".skill-title-actions .node-more").click();
    await button(loc(".skill-menu"),t("编辑","Edit")).click();
    await editor.locator("footer .primary").click();
    await editor.waitFor({state:"hidden"});
    Object.assign(result,{initial,end});
  }else if(scene==="schedule"){
    await library(t("任务","Tasks"));
    await loc(".task-schedules").click();
    await loc('[data-schedule-id="schedule-research"] .structured-task-link').click();
    const failure=loc(".schedule-last-error");
    await failure.waitFor();
    assert.equal(await failure.locator("details").evaluate(el=>el.open),false);
    assert.match(await failure.innerText(),lang==="zh"?/模型服务暂时不可用，请稍后重试/:/Model service unavailable. Try again later/);
    assert.doesNotMatch(await failure.innerText(),lang==="zh"?/Model service/:/模型服务/);
    await shot("failure");
    await failure.locator("summary").click();
    assert.match(await failure.innerText(),/模型服务暂时不可用 \/ Model service unavailable/);
    await shot("failure-details");
  }else{
    await require("../../shared/browser.cjs").previewDevices(page);
    await nav(t("设备","Devices"));
    await loc(".device-node-card").filter({hasText:/Mac/}).click();
    await loc(".node-title-actions .node-more").click();
    await button(loc(".node-menu"),t("修改设备名称","Rename device")).click();
    await loc("dialog[open] input").fill(t("设计工作站","Design workstation"));
    await loc("dialog[open] .primary").click();
    await loc(".toast").first().waitFor();
    await shot("rename");
    const toasts=await loc(".toast").allInnerTexts();
    assert.equal(toasts.length,1);
    assert.equal(toasts[0].trim(),t("设备名称已更新","Device name updated"));
    await page.evaluate(()=>{
      const state=JSON.parse(localStorage.getItem("skiff.preview.v2"));
      localStorage.setItem("skiff.preview.v2",JSON.stringify({...state,nodes:[]}));
    });
    await page.reload();
    await loc('[data-auth-state="signed-in"]').waitFor();
    await require("../../shared/browser.cjs").previewDevices(page);
    await nav(t("设备","Devices"));
    const empty = loc(".main-area");
    await empty.getByText(t("暂无设备","No devices yet"),{exact:true}).waitFor();
    assert.equal(await loc(".device-node-card").count(),0);
    await button(empty,t("添加设备","Add device")).waitFor();
    await shot("no-devices");
    assert.equal(await empty.getByRole("button",{name:/刷新|筛选|搜索|Refresh|Filter|Search/}).count(),0);
    result.toasts=toasts;
  }
  assert.deepEqual(errors,[]);
  results.push(result);
  console.log("PASS",prefix);
}

(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["skill","schedule","device"], [[1440,900],[1280,800],[390,844]], ["light","dark"], ["zh","en"]);
  const browser=await chromium.launch({channel:"chrome"});
  try {
    for (const [scene,width,height,theme,lang] of cases) {
      const page=await browser.newPage({viewport:{width,height},colorScheme:theme,hasTouch:width<768,reducedMotion:"reduce"});
      try{await audit(page,scene,width,height,lang,theme);}finally{await page.close();}
    }
  }finally{
    writeFileSync(join(out,"forms.json"),JSON.stringify(results,null,2));
    await browser.close();
  }
})().catch(e=>{console.error(e);process.exitCode=1;});
