const assert = require("node:assert/strict");
const {join} = require("node:path");
const cases = require("../../shared/browser.cjs").selectMatrix(["light","dark"],[390,1440]);

module.exports = async page => {
  page.setDefaultTimeout(7000);
  await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  for (const [theme,width] of cases) {
    await page.setViewportSize({width, height:900});
    await page.evaluate(theme=>{
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language","zh");
      const state = JSON.parse(localStorage.getItem("skiff.preview.v2"));
      const chat = state.sessions.find(s=>s.is_main && s.bot_id==="bot-orange");
      const fields = ["编号","判定","涉及端","发布前需要逐项复核的说明，包括浅色与深色模式下表格的可读性、窄屏横向滚动和关闭全屏后原有阅读位置的保留情况","说明","负责人"];
      const content = ["## 核对记录","",fields.join("|"),fields.map(()=>"---").join("|"),
        ...Array.from({length:12},(_,i)=>[i+1,"待确认","移动端","第 "+(i+1)+" 项","https://example.org/releases/desktop/mobile/workspace-table-review-and-acceptance-checklist","小林"].join("|"))].join("\n");
      chat.messages = [{message_id:"wide",role:"assistant",created_at:new Date().toISOString(),content}];
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    },theme);
    await page.reload();
    await page.locator(".sidebar-pai-main").filter({hasText:"开发派派"}).first().click();
    const table = page.locator(".markdown-table").first();
    const rows = table.locator("tbody tr");
    const viewport = table.locator(".table-viewport");
    await table.locator(".table-frame[data-more]").waitFor();
    assert.deepEqual(await page.locator("#message-wide h2:first-child").evaluate(el=>{
      const style=getComputedStyle(el);
      return [style.marginTop,style.paddingTop,style.borderTopWidth];
    }),["0px","0px","0px"]);
    assert.equal(await rows.count(),10);
    const check = async scope => {
      const metrics = await scope.locator("th, tbody tr:first-child td").evaluateAll(cells=>cells.map(cell=>{
        const text = document.createRange();
        text.selectNodeContents(cell);
        return {overflow:cell.scrollWidth-cell.clientWidth,
          lines:text.getBoundingClientRect().height/parseFloat(getComputedStyle(cell).lineHeight)};
      }));
      assert.ok(metrics.every(cell=>cell.overflow<=1),JSON.stringify(metrics));
      assert.ok(metrics.filter((_,i)=>i%6<3).every(cell=>cell.lines<1.5));
      assert.ok(metrics[3].lines<1.5 && metrics[10].lines>1.5);
    };
    await check(viewport);
    await viewport.evaluate(v=>v.scrollTo({left:v.scrollWidth,behavior:"instant"}));
    await table.locator(".table-frame:not([data-more])").waitFor();
    await table.getByRole("button",{name:"全屏查看表格"}).click();
    const modal = page.locator(".table-modal");
    await modal.waitFor();
    await modal.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
    assert.equal(await modal.locator("tbody tr").count(),12);
    await check(modal);
    await modal.locator("th").nth(3).evaluate(cell=>cell.scrollIntoView({inline:"start",block:"nearest",behavior:"instant"}));
    await page.screenshot({animations:"disabled",path:join(process.env.SKIFF_QA_DIR,"table-"+theme+"-"+width+".png")});
    await modal.locator("th").last().evaluate(cell=>cell.scrollIntoView({inline:"end",block:"nearest",behavior:"instant"}));
    await page.screenshot({animations:"disabled",path:join(process.env.SKIFF_QA_DIR,"table-end-"+theme+"-"+width+".png")});
    await page.keyboard.press("Escape");
    await table.locator(".table-expand").click();
    assert.equal(await rows.count(),12);
  }
  return "PASS "+process.env.SKIFF_QA_CASE;
};
