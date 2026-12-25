/* Real headless Chrome against the preview build; no account credentials. */
const {openTasks} = require("../../shared/task-navigation.cjs");
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');
const url = process.env.SKIFF_WEB_URL || 'http://127.0.0.1:52148/';
const screenshots = process.env.SKIFF_QA_DIR;
fs.mkdirSync(screenshots, { recursive: true });
(async () => {
  const browser = await chromium.launch({ channel:'chrome', headless:true });
  try {
    for (const theme of ['dark','light']) for (const [width,height] of [[1440,920],[810,1080],[390,844]]) {
      const context = await browser.newContext({ viewport:{width,height} });
      const page = await context.newPage(); page.setDefaultTimeout(8000);
      const errors=[]; page.on('pageerror',e=>errors.push(e.message)); page.on('console',e=>{if(e.type()==='error')errors.push(e.text());});
      await page.addInitScript(theme=>{localStorage.setItem('skiff.theme',theme);localStorage.setItem('skiff.language','zh');},theme);
      await page.goto(url); await page.locator('.app-shell').waitFor();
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
      const list=page.locator('.context-sidebar:visible'), panel=page.locator('.bot-panel:visible');
      const openList=async()=>{if(width<768&&!await list.count())await page.locator('.mobile-list-button').click();};
      await openList();
      await list.locator('.sidebar-pai-main').first().waitFor();
      assert.match(await list.locator('.sidebar-pai-main').first().innerText(),/艾拉/);
      assert.equal(await button('新建项目',list).count(),0);
      assert.equal(await list.locator('.project-group-heading').count(),0);
      await shot('members');
      const initial=await list.locator('.sidebar-pai-main').count();
      await button('新建派派').click();
      await modal.getByText('暂无可用设备',{exact:true}).waitFor();
      assert.ok(await button('创建',modal).isDisabled());
      assert.doesNotMatch(await modal.innerText(),/项目/);
      await boundary(modal); await shot('new-member');
      await page.keyboard.press('Escape');
      await openList();
      if(width>=768)await list.locator('.sidebar-pai-main').filter({hasText:'开发派派'}).hover();
      await button('与开发派派开启新会话').click();
      if(!await panel.count())await button(width<768?'展开 派派详情':'展开派派详情').click();
      await button('会话记录',panel).click();
      await button('信息',panel).click();
      await panel.locator('.member-profile').waitFor();
      assert.equal(await panel.locator('.pai-projects,.member-project-chips').count(),0);
      assert.doesNotMatch(await panel.innerText(),/MEMORY\.md|SOUL\.md|Worker|思考强度|挂载 Skills/);
      await shot('member-info');
      await (width<768?button('返回',panel):button('收起派派详情')).click();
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
      const stored=await page.evaluate(()=>JSON.parse(localStorage.getItem('skiff.preview.v2')));
      assert.equal(stored.bots.length,initial);assert.ok(stored.bots.some(b=>b.name==='开发派派'));
      assert.ok(stored.tasks.some(t=>t.title===title&&!t.bot_id&&t.status==="planned"));
      assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
      assert.deepEqual(errors,[]);console.log(`PASS ${theme} ${width}×${height}; host admission/history/info, independent task creation, zero console errors`);await context.close();
    }
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
