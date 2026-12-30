// Local preview only. Keep touch coordinates independent of Playwright auto-scrolling.
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require("node:assert/strict");
const { chromium } = require("playwright");
const { join } = require("node:path");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4287/";
assert.equal(new URL(url).hostname, "127.0.0.1");

async function verify(browser, width, height, theme) {
  const page = await browser.newPage({viewport:{width,height}, hasTouch:true, reducedMotion:"reduce", colorScheme:theme, locale:"zh-CN"});
  const find = selector => page.locator(selector);
  const shot = async name => {
    if (process.env.SKIFF_QA_DIR) await page.screenshot({path:join(process.env.SKIFF_QA_DIR,width+"-"+height+"-"+name+".png")});
  };
  const hit = async (loc, dx, dy) => {
    const box = await loc.boundingBox();
    await page.touchscreen.tap(box.x + (dx ?? box.width/2), box.y + (dy ?? box.height/2));
  };
  const settle = () => page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  page.setDefaultTimeout(5000);
  try {
    await page.addInitScript(theme=>{
      localStorage.setItem("skiff.language","zh");
      localStorage.setItem("skiff.theme",theme);
    },theme);
    await page.goto(url);
    // A real dispatch message precedes the decision. Resolve its task by activity ID.
    await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    await page.evaluate(()=>{
      const key="skiff.preview.v2", seed=JSON.parse(localStorage.getItem(key));
      const run=seed.workers.find(w=>w.worker_id==="worker-stage2");
      delete run.task_id;
      const session=seed.sessions.find(s=>s.session_id===run.session_id), created_at=session.updated_at;
      session.messages.splice(1,0,{message_id:run.worker_id,role:"assistant",content:"",created_at,task_card:{
        id:run.worker_id,activity_id:run.worker_id,kind:"request",from_kind:"pai",to_kind:"device",to_name:"研发 Mac",
        title:run.title,description:run.detail,status:run.status,created_seq:1,created_at,need_callback:true}});
      localStorage.setItem(key,JSON.stringify(seed));
    });
    await page.reload();
    await openTasks(page,"zh","tap");
    // UI-05. Schedules and filters have independent navigation and state.
    const menu = find(".task-filter-menu select");
    await menu.selectOption("planned");
    await find(".task-search input").fill("T-006");
    await find(".task-schedules").tap();
    await find(".tasks-top").getByRole("button",{name:"返回任务"}).tap();
    assert.equal(await menu.inputValue(),"planned");
    assert.equal(await find(".task-search input").inputValue(),"T-006");
    await find(".task-search input").clear();
    await menu.selectOption("active");
    const first = find('[data-task-code="T-002"]');
    for (const target of [first.locator(".structured-task-link"), first.locator(".task-more")]) {
      assert.ok(await target.evaluate(el=>{
        const {width,height,x,y}=el.getBoundingClientRect();
        return width>=44 && height>=44 && el.contains(document.elementFromPoint(x+width/2,y+height/2));
      }));
    }
    const scroll = find(".tasks-scroll");
    await scroll.evaluate(el=>{el.scrollTop = 64;});
    await first.locator(".structured-task-link").tap();
    for (const button of await find(".task-detail header .icon-button").all()) {
      const box = await button.boundingBox();
      assert.ok(box.height >= 44 && box.width >= 44);
    }
    // UI-02. Only the original card handles the decision.
    const source = find("button.timeline-row").filter({hasText:"去处理"});
    await source.waitFor();
    await shot("detail");
    const top = await scroll.evaluate(el=>el.scrollTop);
    if (width === 768) await source.press("Enter");
    else await source.tap();
    await find(".search-message-highlight").waitFor();
    await settle();
    const card = find(".handoff-card .activity-toggle").filter({hasText:"发布前界面验收"});
    await card.waitFor();
    const actions=find(".workspace-action-card .worker-decision-actions button");
    const [confirm,cancel]=await Promise.all([actions.first().boundingBox(),actions.last().boundingBox()]);
    assert.ok(confirm.height>=44 && cancel.height>=44 && confirm.x+confirm.width+10<=cancel.x);
    // UI-01. Touch both the center and arrow with the collaboration panel closed and open.
    for (const expanded of [false,true]) {
      if (expanded) {
        await find(".runtime-tabs [data-kind=collaboration]").tap();
        await find(".runtime-panel [data-kind=collaboration]").first().waitFor();
        await settle();
        // The panel takes room from the transcript. Scroll to the earlier handoff before testing its hit target.
        await card.evaluate(el=>el.scrollIntoView({block:"nearest"}));
      }
      await settle();
      const rect = await card.boundingBox();
      assert.ok(rect.y+rect.height <= (await find(".composer-overlay").boundingBox()).y);
      assert.ok(await card.locator(".activity-heading").evaluate(el=>el.scrollHeight<=el.clientHeight+1 && el.scrollWidth<=el.clientWidth+1));
      const arrow = card.locator("svg").last();
      await hit(expanded ? arrow : card);
      await find(".handoff-card .activity-content").waitFor();
      await find(".handoff-card .activity-task").waitFor();
      assert.equal(await find(".attention-popover").count(),0);
      await settle();
      const detail = await find(".handoff-card .activity-content").boundingBox();
      assert.ok(detail.y + detail.height <= (await find(".composer-overlay").boundingBox()).y + 1);
      await shot(expanded?"expanded-with-panel":"expanded");
      assert.ok(await card.evaluate(el=>{
        const r=el.getBoundingClientRect();
        return el.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
      }),"Expanded header is reachable");
      await hit(expanded ? card : arrow);
      await find(".handoff-card .activity-content").waitFor({state:"hidden"});
    }
    assert.deepEqual(await find(".runtime-tabs button").evaluateAll(tabs=>tabs.map(tab=>tab.dataset.kind)),["device","collaboration"]);
    await find(".runtime-tabs [data-kind=collaboration]").tap();
    // UI-04. Both edges and the selected title remain visible after changing the sidebar.
    if (width>=768) {
      assert.ok(await find(".session-tab-title").evaluateAll(els=>els.length>=5 && els.every(el=>el.clientWidth>=Math.min(48,el.scrollWidth))));
      await find(".session-tab-select").last().click();
      for (const name of ["收起左侧栏","展开左侧栏"]) {
        await page.getByRole("button",{name,exact:true}).click();
        await page.waitForFunction(()=>{
          const tab=document.querySelector(".session-tab.active").getBoundingClientRect();
          const bar=document.querySelector(".session-tabs").getBoundingClientRect();
          return tab.x>=bar.x-1 && tab.right<=bar.right+1;
        });
      }
      await find(".session-tab-select").filter({hasText:"技能清理"}).click();
      await find(".workspace-action-card").waitFor();
      await settle();
      assert.equal(await find(".composer-overlay,.session-runtime,.attention-bookmark").count(),0);
      await find(".session-tab-select").filter({hasText:"发布与配置"}).click();
    }
    // UI-03. Title whitespace opens details and never stops execution.
    await find(".runtime-tabs [data-kind=device]").tap();
    const title = find(".working-devices button.runtime-title");
    await title.waitFor();
    for (const loc of [title,find(".working-devices [data-kind=device] .runtime-stop")]) {
      assert.ok(await loc.evaluate(el=>{
        const {x,y,width:w,height:h}=el.getBoundingClientRect();
        return w>=44 && h>=44 && [1,h/2,h-1].every(dy=>el.contains(document.elementFromPoint(x+w/2,y+dy)));
      }));
    }
    await hit(title,undefined,2);
    await find(".task-detail").waitFor();
    await find(".task-detail header .icon-button").last().click();
    await openTasks(page,"zh","tap",".task-detail");
    assert.equal(await find(".task-detail .task-code").innerText(),"T-002");
    await find(".task-detail header .icon-button").last().click();
    await scroll.waitFor();
    assert.equal(await scroll.evaluate(el=>el.scrollTop),top);
    if (width===320) {
      await page.evaluate(()=>{
        const key="skiff.preview.v2", state=JSON.parse(localStorage.getItem(key));
        const chat=state.sessions.find(s=>s.session_id==="session-workspace-stage2");
        chat.messages.push({message_id:"next",role:"user",status:"queued",created_at:chat.updated_at,content:"再整理一份核对清单。"});
        for (const task of state.tasks) {
          if (task.code==="T-002") task.title="核对跨设备共享文档的发布范围和回滚方案，保留完整的原始操作记录与版本说明";
        }
        localStorage.setItem(key,JSON.stringify(state));
      });
      await page.reload();
      await openTasks(page,"zh","tap");
      await first.waitFor();
      assert.ok(await first.evaluate(el=>{
        const strong=el.querySelector("strong"), title=strong.getBoundingClientRect();
        const code=el.querySelector(".task-code").getBoundingClientRect();
        return el.scrollWidth<=el.clientWidth && title.height===2*parseFloat(getComputedStyle(strong).lineHeight) &&
          title.height>=44 && title.bottom<=code.top && code.bottom<=el.getBoundingClientRect().bottom;
      }));
      await first.locator(".structured-task-link").tap();
      await source.tap();
      await find(".runtime-tabs [data-kind=queue]").waitFor();
      assert.deepEqual(await find(".runtime-tabs button").evaluateAll(tabs=>tabs.map(tab=>tab.dataset.kind)),["queue","device","collaboration"]);
      await shot("mixed");
    }
    console.log("PASS",width,height,theme);
  } catch(error) { await shot("failed"); throw error; }
  finally { await page.context().close(); }
}

(async()=>{
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix([[320,568,"light"],[360,640,"dark"],[375,667,"light"],[390,600,"dark"],[390,844,"dark"],[768,780,"dark"],[820,900,"light"]]);
  const browser = await chromium.launch({channel:"chrome"});
  try {
    for (const size of cases)
      await verify(browser,...size);
  } finally { await browser.close(); }
})();
