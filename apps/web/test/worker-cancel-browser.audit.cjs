// VITE_MODE=preview; run with NODE_PATH resolving Playwright.
// Every context is isolated, including the Electron renderer bridge fixture.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-worker-cancel-qa";
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4217/";
mkdirSync(out, {recursive:true});

async function run() {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    headless:true,
  });
  try {
    for (const theme of ["dark","light"]) for (const lang of ["zh","en"]) for (const [desktop,width] of [[false,1440],[false,390],[true,1440],[true,1024]]) {
      const mobile = width === 390;
      const t = (zh,en) => lang === "zh" ? zh : en;
      const prefix = `${desktop?"desktop":"web"}-${theme}-${lang}-${width}`;
      const context = await browser.newContext({viewport:{width,height:mobile?844:1000},colorScheme:theme,locale:t("zh-CN","en-US"),hasTouch:mobile,reducedMotion:"reduce"});
      try {
        await context.addInitScript(({theme,lang,desktop}) => {
          localStorage.setItem("skiff.theme",theme);
          localStorage.setItem("skiff.language",lang);
          if (desktop) window.skiffDesktop = {
            isDesktop:true, appVersion:"0.1.0", hostname:"Fixture Mac",
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
            runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",os_version:"macOS 15.4"}),
            serverSettings:async()=>({baseUrl:"http://127.0.0.1:4217",clientId:"fixture",proxyMode:"system",proxyUrl:""}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{},
          };
        },{theme,lang,desktop});
        const page = await context.newPage();
        page.setDefaultTimeout(7000);
        const errors = [];
        page.on("pageerror", e => {errors.push(e.message);console.error(prefix,e.message);});
        const screenshot = name => page.screenshot({path:join(out,`${prefix}-${name}.png`),animations:"disabled"});
        const checkBounds = async locator => {
          const bounds = await locator.evaluate(el=>{
            const r=el.getBoundingClientRect();
            return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:el.clientWidth,scroll:el.scrollWidth,height:innerHeight};
          });
          assert.ok(bounds.left>=-1&&bounds.right<=width+1&&bounds.top>=-1&&bounds.bottom<=bounds.height+1&&bounds.scroll<=bounds.width+1,JSON.stringify(bounds));
        };
        await page.goto(url);
        await page.locator("[data-auth-state=signed-in]").waitFor();
        await page.evaluate(async lang=>{
          const {previewSeed}=await import("/src/api/seed.ts");
          const state=previewSeed(lang);
          const session=state.sessions.find(s=>s.session_id==="session-preview-decision");
          const id=session.messages[1].question_card.worker_decision.worker_id;
          const worker=state.workers.find(w=>w.worker_id===id);
          worker.status="queued";
          session.status="running";
          session.needs_you=false;
          session.last_message_at=new Date().toISOString();
          session.messages[1].card_status="confirmed";
          session.messages[1].workers=[{id,status:"queued"}];
          session.messages.push({message_id:"fixture-running",role:"assistant",content:" \n ",created_at:new Date().toISOString(),worker_ids:["fixture-running"]});
          session.messages.push({message_id:"fixture-reply",role:"assistant",content:lang==="zh"?"我会在摘要中标出待确认事项。":"I'll flag the open questions in the summary.",created_at:new Date().toISOString()});
          state.workers.push({...worker,worker_id:"fixture-running",status:"running",title:lang==="zh"?"生成摘要":"Prepare summary"});
          localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
        },lang);
        await page.reload();
        await page.locator("[data-auth-state=signed-in]").waitFor();
        if (mobile && !(await page.locator(".context-sidebar:visible").count())) await page.locator(".mobile-list-button:visible").click();
        const target=page.locator(".context-sidebar:visible .session-row").filter({hasText:t("文档整理方案","Document organization")});
        if (!(await target.count())) {
          await page.locator(".context-sidebar:visible .sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")}).click();
          if (mobile && !(await target.isVisible())) await page.locator(".mobile-list-button:visible").click();
        }
        await target.click();
        const cards=page.locator(".worker-card");
        await cards.nth(1).waitFor();
        const pure=page.locator('.worker-only-message[data-message-id="fixture-running"]');
        assert.equal(await pure.locator(".markdown, .message-author, .avatar").count(),0);
        assert.equal(await pure.locator(".worker-card").count(),1);
        assert.equal(await page.locator('[data-message-id="fixture-reply"] .markdown').count(),1);
        const queue=cards.filter({hasText:t("排队中","Queued")});
        const running=cards.filter({hasText:t("执行中","Running")});
        const cancel=card=>card.getByRole("button",{name:t("取消任务","Cancel"),exact:true});
        assert.equal(await cancel(queue).count(),1);
        assert.equal(await cancel(running).count(),1);
        await queue.scrollIntoViewIfNeeded();
        await checkBounds(queue);
        await checkBounds(cancel(queue));
        await checkBounds(running);
        await page.mouse.move(1,1);
        for (const card of [queue, running]) {
          const style = await cancel(card).evaluate(el => {
            const css = getComputedStyle(el);
            return [css.borderTopWidth, css.backgroundColor, css.boxShadow];
          });
          assert.deepEqual(style, ["0px", "rgba(0, 0, 0, 0)", "none"], "Cancel is a ghost action");
          if (mobile) assert.ok((await cancel(card).boundingBox()).height >= 44);
        }
        await screenshot("cards");
        await page.locator(".running-bookmark").click();
        const popover=page.locator(".running-sessions-popover");
        const rows=popover.locator(".running-worker-row");
        await rows.nth(1).waitFor();
        assert.equal(await rows.count(),2);
        await checkBounds(popover);
        await checkBounds(rows.nth(0));
        await checkBounds(rows.nth(1));
        await screenshot("bookmark");
        await page.keyboard.press("Escape");
        await popover.waitFor({state:"detached"});
        await cancel(queue).click();
        await cards.filter({hasText:t("已取消","Canceled")}).waitFor();
        await page.locator(".running-bookmark").click();
        assert.equal(await cancel(popover).count(),1);
        await cancel(popover).click();
        await running.waitFor({state:"detached"});
        assert.equal(await page.locator(".worker-card .worker-cancel").count(),0);
        assert.equal(await page.locator(".bot-workspace").getAttribute("data-session-id"),"session-preview-decision");
        await page.keyboard.press("Escape");
        await popover.waitFor({state:"detached"});
        assert.equal(await cards.filter({hasText:t("已取消","Canceled")}).count(),2);
        await screenshot("canceled");
        const state=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
        assert.equal(state.sessions.find(s=>s.session_id==="session-preview-decision").status,"idle");
        assert.equal(state.sessions.find(s=>s.session_id==="session-preview-decision").messages[1].card_status,"confirmed");
        assert.equal(state.workers.find(w=>w.worker_id==="fixture-running").status,"canceled");
        assert.deepEqual(errors,[]);
        console.log(prefix,"PASS");
      } finally {
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
}
run().catch(error=>{console.error(error);process.exitCode=1;});
