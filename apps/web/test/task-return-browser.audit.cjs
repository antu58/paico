// Local preview only. Keep touch coordinates independent of Playwright auto-scrolling.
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
    const tasks = find(".mobile-nav:visible,.rail:visible").getByRole("button",{name:"任务",exact:true});
    await tasks.tap();
    // UI-05. Schedules and filters have independent navigation and state.
    const menu = find(".task-filter-menu select");
    await menu.selectOption("planned");
    await find(".task-search input").fill("T-006");
    await find(".task-schedules").tap();
    await page.getByRole("button",{name:"返回任务"}).tap();
    assert.equal(await menu.inputValue(),"planned");
    assert.equal(await find(".task-search input").inputValue(),"T-006");
    await find(".task-search input").clear();
    await menu.selectOption("active");
    await shot("tasks");
    const scroll = find(".projects-scroll");
    await scroll.evaluate(el=>{el.scrollTop = 64;});
    const task = find('[data-task-code="T-002"]');
    await task.locator(".structured-task-link").tap();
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
    const card = find(".worker-card .activity-toggle").filter({hasText:"发布前界面验收"});
    await card.waitFor();
    await shot("chat");
    // UI-01. Touch both the center and arrow with the collaboration panel closed and open.
    for (const expanded of [false,true]) {
      if (expanded) await find(".runtime-tabs [data-kind=collaboration]").tap();
      await settle();
      const rect = await card.boundingBox();
      assert.ok(rect.y+rect.height <= (await find(".composer-overlay").boundingBox()).y);
      assert.ok(await card.locator(".activity-heading").evaluate(el=>el.scrollHeight<=el.clientHeight+1 && el.scrollWidth<=el.clientWidth+1));
      if (expanded) await shot("panel");
      const arrow = card.locator("svg").last();
      await hit(expanded ? arrow : card);
      await find(".worker-card .activity-content").waitFor();
      assert.equal(await find(".attention-popover").count(),0);
      await settle();
      const detail = await find(".worker-card .activity-content").boundingBox();
      assert.ok(detail.y + detail.height <= (await find(".composer-overlay").boundingBox()).y + 1);
      if (!expanded) await shot("expanded");
      await hit(expanded ? card : arrow);
      await find(".worker-card .activity-content").waitFor({state:"hidden"});
    }
    assert.deepEqual(await find(".runtime-tabs button").evaluateAll(tabs=>tabs.map(tab=>tab.dataset.kind)),["device","collaboration"]);
    // Close the panel before switching sessions.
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
      await shot("pending");
      await find(".session-tab-select").filter({hasText:"发布与配置"}).click();
    }
    // UI-03. Title whitespace opens details and never stops execution.
    await find(".runtime-tabs [data-kind=device]").tap();
    const title = find(".runtime-panel button.runtime-title");
    await title.waitFor();
    await shot("device");
    for (const loc of [title,find(".runtime-panel .runtime-stop")]) {
      assert.ok(await loc.evaluate(el=>{
        const {x,y,width:w,height:h}=el.getBoundingClientRect();
        return w>=44 && h>=44 && [1,h/2,h-1].every(dy=>el.contains(document.elementFromPoint(x+w/2,y+dy)));
      }));
    }
    await hit(title,undefined,2);
    await find(".task-detail").waitFor();
    await find(".task-detail header .icon-button").last().click();
    await tasks.tap();
    assert.equal(await scroll.evaluate(el=>el.scrollTop),top);
    console.log("PASS",width,height,theme);
  } finally { await page.context().close(); }
}

(async()=>{
  const browser = await chromium.launch({channel:"chrome"});
  try {
    for (const size of [[320,568,"light"],[360,640,"dark"],[375,667,"light"],[390,600,"dark"],[390,844,"dark"],[768,780,"dark"],[820,900,"light"]])
      await verify(browser,...size);
  } finally { await browser.close(); }
})();
