// Run against the loopback Vite preview with an isolated synthetic conversation.
const assert = require("node:assert/strict");
const {join, resolve} = require("node:path");
const {chromium, _electron} = require("playwright");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const url = new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");

const cases=require("../../shared/browser.cjs").selectCases(
  ["chrome","electron"].flatMap(surface=>[true,false].flatMap(wide=>[true,false].map(zh=>{
    const dark=zh!==wide;
    const name=[surface,zh?"zh":"en",dark?"dark":"light",wide?"split":"large"].join("-");
    return {surface,wide,zh,dark,name};
  }))),row=>row.name);

async function check(surface) {
  const desktop=surface==="electron";
  const profile = desktop && resolveDesktopTestUserData();
  let app;
  try {
    app = desktop ? await _electron.launch({
      executablePath:require("../../../apps/desktop/node_modules/electron"),
      args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain"],
      env:{...process.env,SKIFF_WEB_URL:url.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},
    }) : await chromium.launch({channel:"chrome"});
    if (desktop) await assertDesktopUserData(app,profile.userData);
    const page = desktop ? await app.firstWindow() : await app.newPage();
    if (desktop) await page.waitForURL("http://127.0.0.1:*/**");
    const base = desktop ? new URL(page.url()).origin : url.origin;
    await page.context().route("**/*",r=>new URL(r.request().url()).origin===base?r.continue():r.abort());
    page.setDefaultTimeout(8000);
    await page.goto(base);
    await page.locator("[data-auth-state=signed-in]").waitFor();
    assert.equal(await page.evaluate(()=>!!window.skiffDesktop?.isDesktop),desktop);
    for (const {wide,zh,dark,name} of cases.filter(row=>row.surface===surface)) {
      const width = wide ? 1380 : desktop ? 1040 : 320;
      if (desktop) await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setContentSize(w,800),width);
      else await page.setViewportSize({width,height:800});
      await page.evaluate(async ({zh,wide,dark})=>{
        const {previewSeed}=await import("/src/api/seed.ts");
        const {emptySession}=await import("/src/api/sessions.ts");
        const lang=zh?"zh":"en", state=previewSeed(lang);
        const created_at=new Date().toISOString();
        const messages=[
          {role:"user",content:zh?"帮我更新周报安排。":"Please update my weekly report schedule."},
          ...[[0,1,0],[1,0,2],[1,1,2]].map(([added,edited,removed])=>({role:"system",content:"",memory_update:{added,edited,removed}})),
          {role:"system",content:"",context_compaction:{summarized_messages:18}},
          {role:"assistant",content:zh?"好，安排已更新。":"Done. I updated the schedule."},
        ].map((m,i)=>({...m,message_id:"row-"+i,created_at,status:"sent"}));
        state.bots=state.bots.filter(b=>b.kind==="secretary");
        state.bots[0].summary=zh?"协助安排日程和整理周报":"Helps plan schedules and prepare weekly reports";
        state.sessions=[{...emptySession("weekly",state.bots[0].bot_id,zh?"周报":"Weekly report"),
          is_main:wide,messages,needs_you:false,status:"idle",unread_count:0,last_message_at:created_at,last_message_preview:messages.at(-1).content}];
        state.notifications=[];
        localStorage.setItem("skiff.language",lang);
        localStorage.setItem("skiff.theme",dark?"dark":"light");
        localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
      },{zh,wide,dark});
      await page.reload();
      const pills=page.locator(".memory-update");
      await page.locator("[data-auth-state=signed-in]").waitFor();
      if(!await pills.count()) {
        if(!await page.locator(".context-sidebar:visible").count())await page.locator(".mobile-list-button:visible").click();
        if(wide)await page.locator(".sidebar-pai-main:visible").click();
        else await page.locator(".session-row:visible").filter({hasText:zh?"周报":"Weekly report"}).click();
      }
      await pills.nth(3).waitFor();
      if(wide && !await page.locator(".bot-panel:visible").count())
        await page.getByRole("button",{name:zh?"展开派派详情":"Expand Pai Details"}).click();
      if(wide)await page.locator(".bot-panel:visible").waitFor();
      else await page.addStyleTag({content:":root {font-size:28px}"});
      await page.evaluate(()=>document.fonts.ready);
      await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))));
      const full=zh?"记忆已更新 · 已添加 1 项、已移除 2 项":"Memory updated · 1 added, 2 removed";
      const label=zh?"已整理较早对话上下文":"Earlier context summarized";
      const note=page.getByRole("note",{name:label,exact:true});
      assert.equal(await note.innerText(),label);
      assert.equal(await note.evaluate(el=>el.parentElement.getAnimations({subtree:true}).length),0);
      assert.equal(await note.evaluate(el=>el.closest("button,a,[tabindex]")),null);
      assert.equal(await pills.nth(1).getAttribute("aria-label"),full);
      assert.equal(await pills.nth(2).innerText(),zh?"记忆已更新 · 共变更 4 项":"Memory updated · 4 changes");
      assert.equal(await page.locator(".memory-save-hint,.toast,.memory-update :is(button,a,[tabindex])").count(),0);
      const shot=suffix=>page.screenshot({path:join(process.env.SKIFF_QA_DIR,name+suffix+".png"),animations:"disabled",scale:"css"});
      await shot("-counts");
      const metrics=await pills.evaluateAll(items=>items.map(el=>{
        const column=el.closest(".chat-scroll").getBoundingClientRect(),pill=el.getBoundingClientRect(),style=getComputedStyle(el);
        return {offset:Math.abs(column.left+column.width/2-pill.left-pill.width/2),height:pill.height,
          overflow:el.scrollWidth>el.clientWidth,color:style.color,bg:style.backgroundColor};
      }));
      assert.equal(metrics.length,4);
      for(const m of metrics){
        assert.ok(m.offset<1 && !m.overflow && (wide?m.height===24:m.height>=42),JSON.stringify(m));
        assert.equal(m.color,dark?"rgb(180, 186, 196)":"rgb(94, 100, 112)");
        assert.equal(m.bg,dark?"rgb(35, 37, 42)":"rgb(238, 240, 243)");
      }
      if(wide)assert.equal(await pills.nth(1).innerText(),full);
      if(!desktop&&!wide&&!zh)assert.equal(await pills.nth(1).innerText(),"Memory updated · 3 changes");
      const input=page.locator(".composer textarea");
      await input.focus();
      const replaceRows=rows=>page.evaluate(messages=>{
        const key="skiff.preview.v2", state=JSON.parse(localStorage.getItem(key));
        state.sessions[0].messages=messages;
        localStorage.setItem(key,JSON.stringify(state));
        window.dispatchEvent(new StorageEvent("storage",{key}));
      },rows);
      const rows=await page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions[0].messages
        .filter(m=>!m.memory_update||m.message_id==="row-2"));
      await replaceRows(rows);
      await pills.nth(2).waitFor({state:"detached"});
      assert.equal(await pills.count(),2);
      assert.equal(await input.evaluate(el=>el===document.activeElement),true);
      if(!wide)await page.addStyleTag({content:":root {font-size:14px}"});
      await page.waitForFunction(text=>document.querySelector(".memory-update")?.innerText===text,full);
      await shot("");
      const summary=rows.find(m=>m.context_compaction);
      rows.unshift(...Array.from({length:80},(_,i)=>({...rows[0],message_id:"history-"+i,created_at:"2026-01-01T00:00:00Z"})));
      await replaceRows(rows);
      await page.locator('[data-message-id="history-79"]').waitFor();
      const scroll=page.locator(".chat-scroll");
      for(const bottom of [true,false]){
        const top=await scroll.evaluate((el,end)=>{el.scrollTop=end?el.scrollHeight:500;return el.scrollTop},bottom);
        assert.ok(top>0);
        rows.push({...summary,message_id:"summary-"+bottom});
        await replaceRows(rows);
        await page.locator('[data-message-id="summary-'+bottom+'"]').waitFor();
        assert.equal(await scroll.evaluate(el=>el.scrollTop),top);
        assert.equal(await input.evaluate(el=>el===document.activeElement),true);
      }
      console.log("PASS",name);
    }
  } finally {
    await app?.close();
    if(profile)profile.cleanup();
  }
}
(async()=>{for(const surface of new Set(cases.map(row=>row.surface)))await check(surface);})().catch(error=>{console.error(error);process.exitCode=1;});
