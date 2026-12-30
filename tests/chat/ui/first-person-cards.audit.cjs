// Run against the isolated Vite preview server. NODE_PATH supplies Playwright.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {mkdirSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {resolveDesktopTestUserData, assertDesktopUserData} = require("../../../apps/desktop/test/auth-session-harness.cjs");
const actions=process.argv.includes("--actions");
const activity=process.argv.includes("--activity");
const out = process.env.SKIFF_QA_DIR;
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4257/";
mkdirSync(out,{recursive:true});

async function seed({theme,lang,actions,failed,activity}) {
  const {previewSeed}=await import("/src/api/seed.ts");
  const {emptySession}=await import("/src/api/sessions.ts");
  const state=previewSeed(lang);
  const zh=lang==="zh";
  const now=new Date().toISOString();
  const ella="bot-secretary", dev="bot-orange";
  state.bots=state.bots.filter(b=>[ella,dev].includes(b.bot_id));
  const title=zh?"复核发布说明":"Review release notes";
  const summary=zh?["核对本周更新与发布记录，确认安装包版本一致。","已复核桌面端和手机端的下载入口。","两端均能在断网后继续查看历史记录。","已补充升级步骤和兼容性说明。","文案校对完成，可以安排发布。"].join("\n"):
    "Compare the builds.\nCheck download links.\nConfirm offline use.\nReview upgrade steps.\nReady to publish.";
  const description="### 交接要点\n- **说明** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\n"+summary;
  const request={id:"receive",activity_id:"receive",kind:"request",task_id:"release",task_code:"T-137",from_kind:"pai",from_bot_id:ella,
    to_kind:"pai",to_bot_id:dev,status:"running",need_callback:true,title,description,created_at:now,created_seq:1};
  const run={...request,id:"run",activity_id:"run",to_kind:"device",to_bot_id:null,to_name:"MacBook Pro",
    title:zh?"整理发布资料":"Prepare release files",description:"整理本周发布记录，汇总安装包版本和下载入口。"};
  const update={...run,id:"update",activity_id:"receipt",kind:"receipt",receipt_source:"reply",from_bot_id:null,from_kind:"device",from_name:"MacBook Pro",to_kind:"pai",
    to_bot_id:ella,outcome:"done",description:"**发布资料** 已归档，版本和下载地址均已核对。"};
  const reply={...update,id:"reply",activity_id:undefined,from_kind:"pai",from_bot_id:dev,outcome:"failed",description:"无法读取发布目录。"};
  if(failed){
    Object.assign(run,{status:"done",phase:"succeeded"});
    Object.assign(update,{status:"failed",outcome:"failed",phase:"succeeded",need_callback:false,reply_to_card_id:run.id});
  }
  const feedback={id:"feedback",kind:"receipt",status:"failed",need_callback:false,receipt_source:"dispatch",
    from_kind:"device",from_name:update.from_name,to_kind:"pai",to_bot_id:ella,reply_to_message_id:update.id,
    task_id:run.task_id,task_code:run.task_code,created_at:now,created_seq:update.created_seq,
    title:zh?"回执整理":"Reply processing",description:zh?"设备已返回结果，整理回执超时。":"The device replied. Processing the reply timed out."};
  const row=card=>({role:"assistant",content:"",message_id:card.id,created_at:now,task_card:card});
  if (actions) {
    run.title=zh?"整理本周发布资料，复核各端安装包版本和更新说明并汇总测试结果":"Review release notes, compare desktop and mobile builds and summarize test results";
    run.description=zh?"正在核对更新记录，检查各端发布说明。":"Checking the release history and comparing versions.";
  }
  const outgoing={...emptySession("outgoing",ella,"发布准备"),messages:(failed?[run,update,feedback]:[run,{...request,id:"send",activity_id:"send"},update,reply]).map(row)};
  const incoming={...emptySession("incoming",dev,title),messages:[row(request)]};
  state.sessions=[outgoing,incoming];
  state.workers=failed?[]:[{worker_id:run.id,stop_id:run.id,bot_id:ella,session_id:"outgoing",status:"running",
    node_id:state.nodes[0].node_id,title:run.title,task_id:run.task_id}];state.collaborations=[];
  state.tasks=[{id:"release",code:"T-137",bot_id:dev,session_id:"incoming",title,description:"",created_at:now,updated_at:now,status:"doing",
    activities:[{id:"receive",activity_type:"collaboration",status:"running",action_title:title,summary,bot_id:dev,session_id:"incoming",message_id:"receive",
      task_id:"release",target_bot_id:ella,updated_at:now}]}];
  const task=state.tasks[0];
  const dispatch={...task.activities[0],id:"run",activity_type:"device_run",action_title:run.title,summary:run.description};
  if (actions) task.activities.push(dispatch);
  if (activity) {
    const pair=[run,update];
    update.reply_to_message_id=run.id;
    update.elapsed_ms=1000;
    for(const card of pair) card.title=title;
    const filler=i=>({role:"assistant",content:"Review "+i,message_id:"note-"+i,created_at:now});
    outgoing.messages=[...Array.from({length:18},(_,i)=>filler(i)), ...pair.map(row),row(reply),row({...reply,id:"filtered",activity_id:"hidden"}),
      ...Array.from({length:18},(_,i)=>filler(i+18))];
    task.activities=Array.from({length:40},(_,i)=>{
      const id=i===12?"run":i===32?"receipt":i===13?"reply":i===14?"update":"step-"+i;
      return {...dispatch,id,activity_id:id,action_title:title,created_seq:i,created_at:now,summary:"Detail "+id,
        activity_type:id==="receipt"||id==="update"?"receipt":"device_run",receipt_source:"reply",message_id:id};
    });
  }
  localStorage.setItem("skiff.language",lang);
  localStorage.setItem("skiff.theme",theme);
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
}

async function check(page,platform,theme,lang) {
  page.setDefaultTimeout(6500);
  const zh=lang==="zh";
  const shot=async name=>{
    if(process.env.SKIFF_QA_CASE!=="all"&&!activity&&!["actions","receipt","expanded"].includes(name))return;
    await page.evaluate(()=>document.fonts.ready);
    await page.screenshot({path:join(out,[platform,lang,theme,name].join("-")+".png"),animations:"disabled"});
  };
  await page.locator("[data-auth-state=signed-in]").waitFor();
  const failed=process.argv.includes('--reply-failed');
  await page.evaluate(seed,{theme,lang,actions,failed,activity});
  await page.reload();
  await page.locator("[data-auth-state=signed-in]").waitFor();
  const enter=async title=>{
    if (!await page.locator(".context-sidebar:visible").count()) await page.locator(".mobile-list-button:visible").click();
    await page.locator(".context-sidebar:visible .session-row").filter({hasText:title}).click();
  };
  const toggle=id=>page.locator('[data-card-id="'+id+'"] .activity-toggle');
  const verify=async(author,actions)=>{
    await page.locator(".activity-toggle").first().waitFor();
    const rows=page.locator(".assistant-message:has(.activity-toggle)");
    assert.equal(await page.locator(".chat-heading strong").textContent(),author);
    assert.equal(await rows.locator(":scope > .avatar,.message-author").count(),0);
    const headings=await rows.locator(".activity-toggle").evaluateAll(items=>items.map(el=>el.getAttribute("aria-label")));
    actions.forEach((label,i)=>assert.ok(headings[i].startsWith(label),headings[i]));
    assert.equal(headings.length,actions.length);
    assert.ok(await rows.locator(".activity-heading").evaluateAll(items=>items.every(el=>
      el.clientHeight<=Math.max(21,parseFloat(getComputedStyle(el).lineHeight)+1) && getComputedStyle(el).whiteSpace==="nowrap")));
    assert.equal(await rows.locator(".task-status,.activity-summary,[data-status]").count(),0);
    assert.equal(await page.locator(".activity-content").count(),0);
  };
  await enter("发布准备");
  await toggle("run").waitFor();
  if(activity){
    const chat=page.locator(".chat-scroll");
    await toggle("run").evaluate(el=>el.scrollIntoView({block:"center"}));
    await shot("collapsed");
    for(const id of ["run","update","reply","filtered"]) {
      const target=id==="update"?"receipt":id;
      await toggle(id).click();
      const card=page.locator('[data-card-id="'+id+'"]');
      await card.locator(".activity-content").waitFor();
      const details=card.locator(".activity-task");
      assert.doesNotMatch(await card.innerText(),/查看任务详情|View task details|回应 T-|Reply to T-/);
      assert.equal(await card.locator(".activity-direction svg").count(),0);
      assert.ok(await card.locator(".activity-toggle").evaluate(el=>getComputedStyle(el).backgroundColor==="rgba(0, 0, 0, 0)"));
      assert.ok(await card.locator(".activity-content").evaluate(el=>el.firstElementChild.matches(".reference-detail,span") &&
        getComputedStyle(el).borderInlineStartWidth==="1px"));
      if(id==="update"){
        assert.equal(await card.locator(".activity-locate svg").count(),1);
        assert.ok(await card.locator(".activity-actions").evaluate(el=>{
          const [locate,details]=el.querySelectorAll("button");
          const a=locate.getBoundingClientRect(), b=details.getBoundingClientRect();
          return a.height>=44 && b.height>=44 && a.y===b.y && a.right<b.x && getComputedStyle(locate).color!==getComputedStyle(details).color;
        }));
        await page.mouse.move(0,0);
        await shot("actions");
      }
      if(id==="reply" || id==="filtered"){
        assert.equal(await details.count(),0);
        continue;
      }
      assert.equal(await details.textContent(),zh?"查看动态详情":"View activity details");
      await page.evaluate(()=>document.getAnimations().filter(a=>a.effect?.target?.closest(".activity-card")).forEach(a=>a.finish()));
      await details.evaluate(el=>el.scrollIntoView({block:"center"}));
      const top=await chat.evaluate(el=>el.scrollTop);
      assert.ok(top>0);
      await details.click();
      const detail=page.locator(".timeline-detail");
      await detail.waitFor();
      assert.equal(await detail.count(),1);
      assert.equal(await detail.getAttribute("data-activity-id"),target);
      assert.equal(await detail.textContent(),"Detail "+target);
      await page.waitForFunction(()=>{
        const el=document.querySelector(".timeline-detail");
        const rect=el.getBoundingClientRect();
        return el.contains(document.elementFromPoint(rect.x+12,rect.y+5));
      });
      await shot("detail-"+id);
      await page.locator(".task-detail header .icon-button").last().click();
      await detail.waitFor({state:"detached"});
      assert.equal(await toggle(id).getAttribute("aria-expanded"),"true");
      assert.equal(await chat.evaluate(el=>el.scrollTop),top);
    }
    await shot("return");
    await page.getByRole("button",{name:zh?"定位原消息":"Locate original message"}).click();
    assert.ok(await page.locator("#message-run").evaluate(el=>document.activeElement===el));
    console.log(platform,theme,lang,"activity passed");
    return;
  }
  if(failed){
    await verify(zh?"艾拉":"Ella",zh?["发给 MacBook Pro","来自 MacBook Pro","来自 调度系统 · MacBook Pro · 回执整理"]:
      ["To MacBook Pro","From MacBook Pro","From Dispatch · MacBook Pro · Reply processing"]);
    assert.doesNotMatch(await page.locator(".chat-inner").innerText(),/失败|已完成|超时|failed|finished|timed out|✓|!/i);
    await shot("receipt-folded");
    await toggle("update").click();
    await page.locator(".reference-text").filter({hasText:"发布资料"}).waitFor();
    await toggle("feedback").click();
    await page.locator('[data-card-id="feedback"] .reference-text').filter({hasText:zh?"整理回执超时":"timed out"}).waitFor();
    assert.equal(await page.locator(".reference-text").count(),2);
    await shot("receipt");
    return;
  }
  if (actions) {
    const card=page.locator('[data-card-id="run"]');
    await toggle("run").click();
    const details=card.locator(".activity-task");
    const stop=card.getByRole("button",{name:zh?"停止":"Stop",exact:true});
    await page.mouse.move(0,0);
    await shot("actions");
    await card.screenshot({path:join(out,[platform,lang,theme,"card.png"].join("-")),animations:"disabled"});
    const a=await details.boundingBox(), b=await stop.boundingBox();
    assert.equal(a.height,b.height);
    assert.ok(a.height>=(platform==="narrow"?44:28));
    assert.ok(a.x+a.width+8<=b.x && a.y===b.y, JSON.stringify({a,b}));
    assert.equal(a.x,(await card.locator(".activity-route").boundingBox()).x);
    if (platform==="narrow") {
      await page.setViewportSize({width:320,height:740});
      const style=await page.addStyleTag({content:".activity-actions button { font-size:26px }"});
      await card.scrollIntoViewIfNeeded();
      const gap=await card.locator(".activity-actions button").evaluateAll(([a,b])=>
        b.getBoundingClientRect().top-a.getBoundingClientRect().bottom);
      assert.ok(gap>=8, String(gap));
      for (const button of [details,stop]) {
        assert.ok(await button.evaluate(b=>b.scrollWidth<=b.clientWidth && b.scrollHeight<=b.clientHeight && b.getBoundingClientRect().right<=innerWidth));
      }
      await card.screenshot({path:join(out,[platform,lang,theme,"large.png"].join("-")),animations:"disabled"});
      await style.evaluate(el=>el.remove());
      await page.setViewportSize({width:390,height:844});
    } else {
      await page.bringToFront();
      for (const button of [details,stop]) {
        const fill=()=>button.evaluate(el=>getComputedStyle(el).backgroundColor);
        const normal=await fill();
        await button.hover();
        await card.locator(".activity-actions button:hover").waitFor();
        const hover=await fill();
        assert.notEqual(normal,hover);
        await page.mouse.down();
        assert.notEqual(await fill(),hover);
        await page.mouse.move(0,0);
        await page.mouse.up();
      }
      await toggle("run").focus();
      await page.keyboard.press("Tab");
      assert.ok(await details.evaluate(el=>el.matches(":focus-visible") && getComputedStyle(el).outlineStyle!=="none"));
    }
    await details.click();
    assert.equal(await page.locator(".task-detail .task-code").textContent(),"T-137");
    await page.locator(".task-detail header .icon-button").last().click();
    assert.equal(await toggle("run").getAttribute("aria-expanded"),"true");
    await stop.click();
    await stop.waitFor({state:"detached"});
    await page.locator(".runtime-tabs [data-kind=device]").waitFor({state:"detached"});
    assert.equal(await toggle("run").getAttribute("aria-expanded"),"true");
    assert.doesNotMatch(await toggle("run").innerText(),/取消|cancel/i);
    await toggle("send").click();
    await page.locator('[data-card-id="send"] .activity-stop').waitFor();
    console.log(platform,theme,lang,"actions passed",a,b);
    return;
  }
  await verify(zh?"艾拉":"Ella",zh?["发给 MacBook Pro","发给 开发派派","来自 MacBook Pro","来自 开发派派"]:
    ["To MacBook Pro","To Dev Pai","From MacBook Pro","From Dev Pai"]);
  await shot("send");
  await toggle("update").click();
  await page.locator(".reference-text").waitFor();
  await shot("receipt");
  await toggle("update").click();
  await enter(zh?"复核发布说明":"Review release notes");
  await toggle("receive").waitFor();
  await verify(zh?"开发派派":"Dev Pai",[zh?"来自 艾拉":"From Ella"]);
  await shot("receive");
  await toggle("receive").click();
  const content=page.locator(".activity-content");
  assert.doesNotMatch(await content.innerText(),/###|file:|\*\*|\|/);
  assert.match(await content.innerText(),/交接要点/);
  await shot("expanded");
  await page.locator(".activity-task").click();
  const line=page.locator("button.timeline-row");
  await line.waitFor();
  assert.equal(await line.locator(".timeline-action").innerText(),zh?"→ 向 艾拉 发起请求 · 复核发布说明":"→ Request to Ella · Review release notes");
  assert.doesNotMatch(await line.innerText(),/文案校对完成|Ready to publish/);
  await shot("timeline");
  await line.click();
  await line.waitFor({state:"detached"});
  await page.locator("#message-receive").waitFor();
  console.log(platform,theme,lang,"passed");
}

(async()=>{
  const {selectCases} = require("../../shared/browser.cjs");
  const only=process.env.ONLY;
  const platforms=["web","narrow","electron"];
  assert(only===undefined||platforms.includes(only),"Unknown ONLY: web, narrow or electron");
  assert(!only || process.env.SKIFF_QA_CASE!=="all","conflicting ONLY");
  const cases=[];
  for(const platform of only?[only]:platforms)
    for(const lang of ["zh","en"]) for(const theme of ["light","dark"]) cases.push([platform,lang,theme]);
  let chrome;
  try {
    for (const [platform,lang,theme] of selectCases(cases)) {
      const electron=platform==="electron";
      const desktop=resolve(__dirname,"../../../apps/desktop");
      const profile=electron && resolveDesktopTestUserData();
      let app, page;
      try {
        if (electron) {
          app=await _electron.launch({
            executablePath:require(join(desktop,"node_modules/electron")),
            args:[desktop,"--user-data-dir="+profile.userData],
            env:{...process.env,SKIFF_WEB_URL:url,SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}
          });
          await assertDesktopUserData(app,profile.userData);
          page=await app.firstWindow();
        } else {
          chrome ??= await chromium.launch({channel:"chrome",headless:true});
          page=await chrome.newPage({viewport:platform==="narrow"?{width:390,height:844}:{width:1440,height:920},hasTouch:platform==="narrow",reducedMotion:"reduce"});
        }
        page.on("pageerror",e=>console.error(e.message));
        if(!electron) await page.goto(url);
        else assert.ok(await page.evaluate(()=>window.skiffDesktop?.isDesktop));
        try {await check(page,platform,theme,lang)} catch(e) {
          await page.screenshot({path:join(out,"failed-"+platform+".png")});
          throw e;
        }
      } finally {
        if(electron) {try {await app?.close();} finally {profile.cleanup();}}
        else await page?.close();
      }
    }
  } finally { await chrome?.close(); }
})().catch(e=>{console.error(e);process.exitCode=1});
