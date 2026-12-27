/* Real headless Chrome against the preview build; no account credentials. */
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');
const cases=require("../../shared/browser.cjs").selectMatrix(["members","tasks"],["light","dark"],[[1440,920],[810,1080],[390,844]]);
const url = new URL(process.env.SKIFF_QA_URL || process.env.SKIFF_WEB_URL);
assert.equal(url.hostname,"127.0.0.1");
assert.equal(url.protocol,"http:");
const screenshots = process.env.SKIFF_QA_DIR;
fs.mkdirSync(screenshots, { recursive: true });
(async () => {
  const browser = await chromium.launch({ channel:'chrome', headless:true });
  try {
    for (const [scene,theme,width,height] of cases) {
      const context = await browser.newContext({ viewport:{width,height},serviceWorkers:"block" });
      await context.route("**/*",route=>{
        const target=new URL(route.request().url());
        return target.origin===url.origin&&!/^\/(?:api|oauth2|notifications|identity-api)\//.test(target.pathname)
          ? route.continue():route.abort();
      });
      const page = await context.newPage(); page.setDefaultTimeout(8000);
      const errors=[]; page.on('pageerror',e=>errors.push(e.message)); page.on('console',e=>{if(e.type()==='error')errors.push(e.text());});
      await page.addInitScript(theme=>{localStorage.setItem('skiff.theme',theme);localStorage.setItem('skiff.language','zh');},theme);
      await page.goto(url.href); await page.locator('.app-shell').waitFor();
      const shot=name=>page.screenshot({path:path.join(screenshots,`${theme}-${width}-${name}.png`)});
      const button=(name,scope=page)=>scope.getByRole('button',{name,exact:true});
      const modal=page.locator('dialog.modal[open]').last();
      const boundary=async el=>{
        await el.evaluate(async el=>{
          await new Promise(requestAnimationFrame);
          await Promise.all((el.closest('dialog')||el).getAnimations({subtree:true}).filter(a=>a.effect.getTiming().iterations!==Infinity).map(a=>a.finished));
        });
        const b=await el.boundingBox();
        assert.ok(b&&b.x>=-1&&b.y>=-1&&b.x+b.width<=width+1&&b.y+b.height<=height+1,JSON.stringify(b));
      };
      const list=page.locator(".chat-sidebar:visible");
      await list.locator(".sidebar-pai-main").first().waitFor();
      await list.getByText("本地预览",{exact:true}).waitFor();
      await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
      const initial=await list.locator(".sidebar-pai-main").count();
      if(scene==="members"){
        assert.match(await list.locator(".sidebar-pai-main").first().innerText(),/艾拉/);
        assert.equal(await button("新建项目",list).count(),0);
        assert.equal(await list.locator(".project-group-heading,.sidebar-compose").count(),0);
        await shot("members");
        await list.locator(".sidebar-pai-main").filter({hasText:"开发派派"}).click();
        await page.getByRole("button",{name:/展开\s*派派详情/}).click();
        const panel=page.locator(".bot-panel:visible,.phone-pai:visible");
        await button("话题",panel).click();
        await button("信息",panel).click();
        await panel.locator(".member-profile-heading").getByText("开发派派",{exact:true}).waitFor();
        assert.equal(await panel.locator(".pai-projects,.member-project-chips").count(),0);
        assert.doesNotMatch(await panel.innerText(),/MEMORY\.md|SOUL\.md|Worker|思考强度|挂载 Skills/);
        await boundary(panel);await shot("member-info");
        await (width<768?button("返回",panel):button("收起派派详情")).click();
        await panel.waitFor({state:"hidden"});
      }else{
        await openTasks(page,'zh');
        const title='核对交付内容';
        await button('新建任务',page.locator('.tasks-top')).click();
        await modal.locator("input").fill(title);
        await boundary(modal);await shot('new-task');
        await button('创建',modal).click();
        const task=page.locator(".structured-task").filter({hasText:title});
        await task.waitFor();
        assert.match(await task.locator(".task-code").innerText(),/^T-\d+$/);
        await task.locator(".structured-task-link").click();
        await boundary(page.locator(".task-detail"));await shot("task-detail");
        await page.waitForFunction(title=>JSON.parse(localStorage.getItem("skiff.preview.v2")).tasks.some(t=>t.title===title&&!t.bot_id&&t.status==="planned"),title);
      }
      const stored=await page.evaluate(()=>JSON.parse(localStorage.getItem('skiff.preview.v2')));
      assert.equal(stored.bots.length,initial);assert.ok(stored.bots.some(b=>b.name==='开发派派'));
      assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
      assert.deepEqual(errors,[]);
      console.log("PASS",scene,theme,width);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
