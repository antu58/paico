// Real Chrome + Electron. Start an isolated Preview dev server (VITE_MODE=preview).
// SKIFF_QA_CASE=desktop-light/buttons NODE_PATH=<playwright modules> SKIFF_QA_URL=http://127.0.0.1:55391/ python3 tests/run.py ui/workspace/sidebar-pattern-b-browser.audit.cjs
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const desktopRoot = resolve(__dirname, "../../../apps/desktop");
const { resolveDesktopTestUserData, assertDesktopUserData } = require(join(desktopRoot, "test/auth-session-harness.cjs"));
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:55391/";
const output = process.env.SKIFF_QA_DIR;
assert.equal(new URL(url).hostname, "127.0.0.1");
mkdirSync(output, {recursive:true});
const evidence=[];

const langOverride=process.env.SKIFF_QA_LANG;
assert(langOverride===undefined||["zh","en"].includes(langOverride),"Unknown SKIFF_QA_LANG");
const full=process.env.SKIFF_QA_CASE==="all";
const checks=full?["all"]:["buttons","draft"];
const scenes=require("../../shared/browser.cjs").selectCases(
  [["desktop",1440,900,false],["tablet",1024,768,true],["phone",390,844,true],["electron",1440,900,false]]
    .flatMap(([surface,width,height,touch])=>["light","dark"].flatMap(theme=>
      checks.map(check=>({surface,width,height,touch,theme,check,lang:langOverride??(theme==="light"?"zh":"en")})))),
  row=>row.surface+"-"+row.theme+"/"+row.check);

async function verify(page, {surface, theme, lang, touch, check}) {
  const mobile=surface==="phone";
  const prefix = [surface, theme, lang].join("-");
  const t = (zh,en) => lang==="zh"?zh:en;
  const loc = s=>page.locator(s);
  const sidebar = loc(".chat-sidebar:visible");
  const main=sidebar.locator(".sidebar-pai-main").filter({hasText:t("开发派派","Dev Pai")});
  const group=main.locator("xpath=../..");
  const rows=group.locator(".sidebar-session-row");
  const input=loc(".composer textarea");
  const openList=async()=>{
    if(mobile&&!await sidebar.count())await loc(".mobile-list-button").click();
    await sidebar.waitFor();
  };
  const shot=async name=>page.screenshot({path:join(output,prefix+"-"+name+".png"),animations:"disabled"});
  const errors=[];page.on("pageerror",e=>errors.push(e.message));page.setDefaultTimeout(12000);
  if(surface!=="electron")await page.goto(url);
  await loc("[data-auth-state=signed-in]").waitFor();
  await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  const runningTitle=t("PaiCo 项目开发与跨平台消息同步回归验证及桌面端交付清单","PaiCo development and cross-platform message sync");
  await page.evaluate(({theme,lang,runningTitle})=>{
    localStorage.setItem("skiff.theme",theme);
    localStorage.setItem("skiff.language",lang);
    const seed=JSON.parse(localStorage.getItem("skiff.preview.v2"));
    const now=Date.now();
    const make=(id, bot, title, fields={}, age=0)=>{
      const date=new Date(now-age*3600000).toISOString();
      return {session_id:id,bot_id:bot,title,status:"idle",has_unread:false,needs_you:false,unread_count:0,
        updated_at:date,last_message_at:date,last_message_preview:lang==="zh"?"请同步最新的任务进度。":"Please send the latest task progress.",
        messages:[{message_id:id+"-m",role:"user",content:lang==="zh"?"请同步最新的任务进度。":"Please send the latest task progress.",created_at:date}],...fields};
    };
    seed.bots=seed.bots.filter(b=>["bot-secretary","bot-orange","bot-research"].includes(b.bot_id));
    const dev=seed.bots.find(b=>b.bot_id==="bot-orange");
    dev.name=lang==="zh"?"开发派派":"Dev Pai";
    seed.sessions=[
      make("pattern-current","bot-secretary","Main",{is_main:true}),
      make("pattern-main","bot-orange","Main",{is_main:true,needs_you:true,status:"running",unread_count:1}),
      make("pattern-running","bot-orange",runningTitle,{status:"running",unread_count:1},1),
      make("pattern-attention","bot-orange","Approval",{needs_you:true},2),
      make("pattern-unread","bot-orange","Unread",{has_unread:true,unread_count:1},3),
      make("pattern-read","bot-orange","Notes",{source_bot_id:"bot-secretary"},4),
      make("pattern-old","bot-orange","Older",{},5),
      make("pattern-closed","bot-orange","Archived",{topic_status:"archived"}),
    ];
    seed.tasks=[];seed.workers=[];seed.collaborations=[];seed.schedules=[];seed.activities=[];seed.notifications=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(seed));
  },{theme,lang,runningTitle});
  await page.reload();await loc("[data-auth-state=signed-in]").waitFor();
  await loc(`html[data-theme="${theme}"]`).waitFor();
  await openList();
  assert.equal(await page.evaluate(()=>matchMedia("(hover: hover) and (pointer: fine)").matches),!touch);
  const selected=async id=>loc('.bot-workspace[data-session-id="pattern-'+id+'"]').waitFor();
  const press=button=>touch?button.tap():button.click();
  const status=async(row,value,label)=>{
    const slot=row.locator(".sidebar-status-slot");
    assert.equal(await slot.getAttribute("aria-label"),label);
    assert.equal(await slot.getAttribute("title"),label);
    assert.equal(await slot.getAttribute("aria-description"),null);
    const mark=slot.locator(".sidebar-status-mark");
    assert.equal(await mark.getAttribute("data-status"),value);
    if(value==="running")assert.equal(await mark.evaluate(el=>getComputedStyle(el).backgroundImage),"none");
  };
  await rows.nth(3).waitFor();
  assert.deepEqual(await rows.evaluateAll(els=>els.map(e=>e.title)),[runningTitle,"Approval","Unread","Notes"]);
  assert.ok(await rows.first().locator(".session-name").evaluate(el=>el.scrollWidth>el.clientWidth && getComputedStyle(el).textOverflow==="ellipsis"));
  const attention=t("需要你","Needs you");
  await status(main,"attention",attention);
  await status(rows.nth(0),"running",t("进行中","Running"));
  await status(rows.nth(1),"attention",attention);
  await status(rows.nth(2),"complete-unread",t("完成（未读）","Completed (unread)"));
  const notes=rows.last();
  assert.equal(await notes.locator(".session-source").count(),0);
  assert.equal(await notes.locator(".sidebar-status-mark").count(),0);
  const geometry=await group.evaluate(el=>{
    const rect=e=>e.getBoundingClientRect();
    const main=el.querySelector(".sidebar-pai-main"), name=main.querySelector("strong");
    const entries=[...el.querySelectorAll(".sidebar-session-row")];
    return {avatar:rect(main.querySelector(".avatar")).width,font:getComputedStyle(name).fontSize,
      minHeight:Math.min(rect(main).height,...entries.map(e=>rect(e).height)),
      delta:Math.max(...entries.map(e=>Math.abs(rect(e.querySelector(".session-name")).x-rect(name).x))),
      overflow:el.scrollWidth-el.clientWidth};
  });
  assert.equal(geometry.avatar,touch?30:28);
  assert.equal(geometry.font,touch?"15px":"14px");
  assert.ok(geometry.delta<=1 && geometry.minHeight>=(touch?44:35) && !geometry.overflow,JSON.stringify(geometry));
  if(check!=="draft"){
    if(!touch){
      await main.hover();
      await main.focus();await page.keyboard.press("Tab");await page.keyboard.press("Shift+Tab");
      assert.ok(await main.evaluate(e=>e===document.activeElement && e.matches(":focus-visible") && getComputedStyle(e).outlineStyle!=="none"));
      await page.keyboard.press("Enter");
    }else await press(main.locator(".avatar"));
    await selected("main");await openList();
    assert.equal(await main.getAttribute("aria-current"),"true");
    await status(main,"attention",attention);
    assert.equal(await group.locator('[aria-current="true"]').count(),1);
    await page.emulateMedia({reducedMotion:"reduce"});
    assert.equal(await rows.nth(0).locator(".sidebar-status-mark").evaluate(e=>getComputedStyle(e).animationName),"none");
    await shot("buttons");
  }
  if(check!=="buttons"){
    await press(notes);await selected("read");
    const draft=t("核对本周任务进度","Keep this draft");
    await input.fill(draft);
    await openList();await press(main.locator("strong"));await selected("main");
    assert.equal(await input.inputValue(),"");
    await openList();
    assert.equal(await notes.locator(".session-name").textContent(),"Notes");
    assert.equal(await notes.locator(".draft-preview,.sidebar-status-mark").count(),0);
    assert.doesNotMatch(await main.textContent(),/草稿|Draft/);
    await shot("draft");
    await press(notes);await selected("read");
    assert.equal(await input.inputValue(),draft);
    await input.fill("   ");await openList();
    await notes.locator(".draft-preview").waitFor({state:"hidden"});
    assert.equal(await notes.getAttribute("aria-current"),"true");
    assert.equal(await group.locator('[aria-current="true"]').count(),1);
    await status(main,"attention",attention);
    assert.equal(await rows.count(),4);
  }
  assert.deepEqual(errors,[]);
  evidence.push({surface,theme,lang,check,...geometry});
  console.log("PASS "+prefix,JSON.stringify(evidence.at(-1)));
}

(async()=>{
  let browser;
  try{
    for(const scene of scenes)if(scene.surface!=="electron"){
      const {width,height,touch,surface,theme,lang}=scene;
      browser??=await chromium.launch({channel:"chrome"});
      const context=await browser.newContext({viewport:{width,height},hasTouch:touch,isMobile:surface==="phone",colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US"});
      try{await verify(await context.newPage(),scene);}finally{await context.close();}
    }
  }finally{await browser?.close();}
  for(const scene of scenes)if(scene.surface==="electron"){
    const profile=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({executablePath:require(join(desktopRoot,"node_modules/electron")),args:[desktopRoot,"--user-data-dir="+profile.userData,"--use-mock-keychain"],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:9",SKIFF_RUNNER_BINARY:join(profile.userData,"no-audit-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const p=await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>{
        const win=BrowserWindow.getAllWindows()[0];
        win.setSize(1440,900);
        win.center();
        win.focus();
      });
      await verify(p,scene);
    }finally{await app?.close();profile.cleanup();}
  }
  writeFileSync(join(output,"measurements.json"),JSON.stringify(evidence,null,2));
})().catch(error=>{console.error(error);process.exitCode=1;});
