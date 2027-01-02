// VITE_MODE=preview; run with NODE_PATH resolving Playwright.
// Every context is isolated, including the Electron renderer bridge fixture.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4217/";
mkdirSync(out, {recursive:true});

async function run() {
  const {selectMatrix} = require("../../shared/browser.cjs");
  const cases = selectMatrix(["dark","light"], ["zh","en"], [["web",1440],["web",390],["desktop",1440],["desktop",1024]]);
  const browser = await chromium.launch({
    channel: "chrome",
    executablePath: process.env.CHROME_PATH,
    headless:true,
  });
  try {
    for (const [theme,lang,surface,width] of cases) {
      const desktop = surface==="desktop";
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
            windowChrome:{platform:"darwin",immersive:true,titleBarHeight:44,controlsSide:"left",insetLeft:75,insetRight:0},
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
          session.messages.push({message_id:"fixture-reply",role:"assistant",content:lang==="zh"?"我会在摘要中标出待确认事项。":"I'll flag the open questions in the summary.",created_at:new Date().toISOString()});
          state.workers.push({...worker,worker_id:"fixture-running",status:"running",node_id:"node-linux",agent_id:"agent-linux",
            started_at:new Date(Date.now()-83000).toISOString(),title:lang==="zh"?"生成摘要":"Prepare summary"});
          for(const [index,w] of [worker,state.workers.at(-1)].entries()){
            const created_at=new Date().toISOString();
            session.messages.push({message_id:w.worker_id,role:"assistant",content:"",created_at,task_card:{
              id:w.worker_id,kind:"request",from_kind:"pai",to_kind:"device",to_name:state.nodes.find(n=>n.node_id===w.node_id).name,
              title:w.title,description:w.title,status:w.status,created_seq:index+1,created_at,need_callback:true}});
          }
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
        const cards=page.locator(".handoff-card");
        await cards.nth(1).waitFor();
        const pure=page.locator("#message-fixture-running");
        assert.equal(await pure.locator(".markdown").count(),0);
        assert.equal(await page.locator(".chat-heading strong").textContent(),t("开发派派","Dev Pai"));
        assert.equal(await pure.locator(":scope > .avatar,.message-author").count(),0);
        assert.equal(await pure.locator(".handoff-card").count(),1);
        assert.equal(await page.locator('[data-message-id="fixture-reply"] .markdown').count(),1);
        const queue=cards.first();
        const running=cards.nth(1);
        assert.equal(await cards.locator(".worker-cancel, .runtime-stop").count(),0);
        await queue.scrollIntoViewIfNeeded();
        await checkBounds(queue);
        await checkBounds(running);
        await screenshot("cards");
        await page.locator(".chat-signal").click();
        const popover=page.locator("dialog.chat-hub");
        const rows=popover.locator("[data-kind=device]");
        await rows.nth(1).waitFor();
        assert.equal(await rows.count(),2);
        await checkBounds(popover);
        await checkBounds(rows.nth(0));
        await checkBounds(rows.nth(1));
        const stops=rows.getByRole("button",{name:t(/^停止 .+ 执行$/, /^Stop .+ execution$/)});
        assert.equal(await stops.count(),2);
        await checkBounds(stops.first());
        if(mobile) assert.ok((await stops.first().boundingBox()).height>=44);
        assert.equal(await rows.first().locator("time").innerText(),t("排队中","Queued"));
        assert.match(await rows.last().locator("time").innerText(),/^01:\d\d$/);
        await screenshot("devices");
        await stops.first().click();
        await page.locator(".chat-stop .danger").click();
        await rows.nth(1).waitFor({state:"detached"});
        await rows.getByText("Linux Server",{exact:true}).waitFor();
        await screenshot("remaining");
        await stops.click();
        await page.locator(".chat-stop .danger").click();
        await page.locator(".chat-signal").waitFor({state:"detached"});
        assert.equal(await page.locator(".handoff-card .worker-cancel").count(),0);
        assert.equal(await page.locator(".bot-workspace").getAttribute("data-session-id"),"session-preview-decision");
        await page.keyboard.press("Escape");
        await popover.waitFor({state:"detached"});
        assert.equal(await cards.count(),2);
        assert.equal(await cards.filter({hasText:/已取消|已完成|失败|Canceled|Completed|Failed/}).count(),0);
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
