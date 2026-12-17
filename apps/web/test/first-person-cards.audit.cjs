// Run against the isolated Vite preview server. NODE_PATH supplies Playwright.
const {chromium, _electron} = require("playwright");
const assert = require("node:assert/strict");
const {mkdirSync, mkdtempSync} = require("node:fs");
const {join, resolve} = require("node:path");
const {tmpdir} = require("node:os");
const out = process.env.SKIFF_QA_DIR || join(tmpdir(),"paico-activity-cards");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:4257/";
mkdirSync(out,{recursive:true});

async function seed({theme,lang}) {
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
  const request={id:"receive",kind:"request",task_id:"release",task_code:"T-137",from_kind:"pai",from_bot_id:ella,
    to_kind:"pai",to_bot_id:dev,status:"running",need_callback:true,title,description,created_at:now,created_seq:1};
  const run={...request,id:"run",to_kind:"device",to_bot_id:null,to_name:"MacBook Pro",
    title:zh?"整理发布资料":"Prepare release files",description:"整理本周发布记录，汇总安装包版本和下载入口。"};
  const update={...run,id:"update",kind:"receipt",from_kind:"device",from_name:"MacBook Pro",to_kind:"pai",
    to_bot_id:ella,outcome:"done",description:"**发布资料** 已归档，版本和下载地址均已核对。"};
  const reply={...update,id:"reply",from_kind:"pai",from_bot_id:dev,outcome:"failed",reason:"没有访问权限",description:"无法读取发布目录。"};
  const row=card=>({role:"assistant",content:"",message_id:card.id,created_at:now,task_card:card});
  const outgoing={...emptySession("outgoing",ella,"发布准备"),messages:[run,{...request,id:"send"},update,reply].map(row)};
  const incoming={...emptySession("incoming",dev,title),messages:[row(request)]};
  state.sessions=[outgoing,incoming];
  state.workers=[];state.collaborations=[];state.items=[];
  state.tasks=[{id:"release",code:"T-137",bot_id:dev,session_id:"incoming",title,description:"",created_at:now,updated_at:now,status:"doing",
    activities:[{id:"receive",activity_type:"collaboration",status:"running",summary,bot_id:dev,session_id:"incoming",message_id:"receive",
      task_id:"release",target_bot_id:ella,updated_at:now}]}];
  localStorage.setItem("skiff.language",lang);
  localStorage.setItem("skiff.theme",theme);
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
}

async function check(page,platform,theme,lang) {
  page.setDefaultTimeout(6500);
  const zh=lang==="zh";
  const shot=async name=>{
    await page.evaluate(()=>document.fonts.ready);
    await page.screenshot({path:join(out,[platform,lang,theme,name].join("-")+".png"),animations:"disabled"});
  };
  await page.locator("[data-auth-state=signed-in]").waitFor();
  await page.evaluate(seed,{theme,lang});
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
    assert.deepEqual(await rows.locator(".message-author").allTextContents(),actions.map(()=>author));
    assert.equal(await rows.locator(":scope > .avatar").count(),actions.length);
    const headings=await rows.locator(".activity-heading").allTextContents();
    actions.forEach((label,i)=>assert.ok(headings[i].startsWith(label),headings[i]));
    assert.ok(await rows.locator(".activity-toggle").evaluateAll(buttons=>buttons.every(b=>b.clientHeight<=46 && b.scrollWidth<=b.clientWidth+1)));
    assert.equal(await page.locator(".activity-content").count(),0);
  };
  await enter("发布准备");
  await toggle("run").waitFor();
  await verify(zh?"艾拉":"Ella",zh?["调用 MacBook Pro","交办给 开发派派","收到 MacBook Pro 回执","收到 开发派派 回执"]:
    ["Using MacBook Pro","Delegated to Dev Pai","Update from MacBook Pro","Update from Dev Pai"]);
  await shot("send");
  await toggle("update").click();
  await page.locator(".reference-text").waitFor();
  await shot("receipt");
  await toggle("update").click();
  await enter(zh?"复核发布说明":"Review release notes");
  await toggle("receive").waitFor();
  await verify(zh?"开发派派":"Dev Pai",[zh?"收到 艾拉 的协作 · T-137":"Received from Ella · T-137"]);
  await shot("receive");
  await toggle("receive").click();
  const content=page.locator(".activity-content");
  assert.doesNotMatch(await content.innerText(),/###|file:|\*\*|\|/);
  assert.match(await content.innerText(),/交接要点/);
  await shot("expanded");
  await page.locator(".activity-task").click();
  const more=page.locator(".timeline-toggle"),body=page.locator(".timeline-body");
  await more.waitFor();
  assert.equal(await body.evaluate(b=>b.clientHeight/parseFloat(getComputedStyle(b).lineHeight)),3);
  await shot("timeline");
  await more.click();
  assert.equal(await more.getAttribute("aria-expanded"),"true");
  assert.ok(await body.evaluate(b=>b.clientHeight>=b.scrollHeight));
  await shot("full");
  await more.click();
  assert.equal(await more.getAttribute("aria-expanded"),"false");
  await page.locator("button.timeline-row").click();
  await more.waitFor({state:"detached"});
  await page.locator("#message-receive").waitFor();
  console.log(platform,theme,lang,"passed");
}

(async()=>{
  for (const platform of ["web","narrow","electron"]) {
    if (process.env.ONLY && process.env.ONLY!==platform) continue;
    for (const lang of ["zh","en"]) for (const theme of ["light","dark"]) {
      const electron=platform==="electron";
      const desktop=resolve(__dirname,"../../desktop");
      const browser=electron?await _electron.launch({
        executablePath:require(join(desktop,"node_modules/electron")),
        args:[desktop,"--user-data-dir="+mkdtempSync(join(tmpdir(),"paico-cards-"))],
        env:{...process.env,SKIFF_WEB_URL:url}
      }):await chromium.launch({channel:"chrome",headless:true});
      try {
        const page=electron?await browser.firstWindow():await browser.newPage({viewport:platform==="narrow"?{width:390,height:844}:{width:1440,height:920},reducedMotion:"reduce"});
        page.on("pageerror",e=>console.error(e.message));
        if(!electron) await page.goto(url);
        else assert.ok(await page.evaluate(()=>window.skiffDesktop?.isDesktop));
        try {await check(page,platform,theme,lang)} catch(e) {
          console.error((await page.locator("body").innerText()).slice(0,900));
          await page.screenshot({path:join(out,"failed-"+platform+".png")});
          throw e;
        }
      } finally {await browser.close()}
    }
  }
})().catch(e=>{console.error(e);process.exitCode=1});
