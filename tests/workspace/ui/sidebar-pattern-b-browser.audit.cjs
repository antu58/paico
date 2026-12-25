// Real Chrome + Electron. Start an isolated Preview dev server (VITE_MODE=preview).
// NODE_PATH=<playwright modules> SKIFF_QA_URL=http://127.0.0.1:55391/ python3 tests/run.py ui/workspace/sidebar-pattern-b-browser.audit.cjs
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

async function verify(page, surface, theme, lang, touch, mobile) {
  const prefix = [surface, theme, lang].join("-");
  const t = (zh,en) => lang==="zh"?zh:en;
  const loc = s=>page.locator(s);
  const sidebar = loc(".chat-sidebar:visible");
  const main = name=>sidebar.locator(".sidebar-pai-main").filter({has:page.locator("strong",{hasText:new RegExp("^"+name+"$")})});
  const pai = name=>main(name).locator("xpath=../..");
  const compose = name=>pai(name).locator(".sidebar-compose");
  const input=()=>loc(".composer textarea");
  const selected=()=>loc(".bot-workspace").getAttribute("data-session-id");
  const stored=()=>page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")).sessions);
  const row = title=>sidebar.locator(`.sidebar-session-row[title="${title}"]`);
  const openList = async()=>{if(mobile&&!await sidebar.count())await loc(".mobile-list-button").click();await sidebar.waitFor();};
  const settle=async()=>{await page.evaluate(async()=>{
    await document.fonts.ready;
    await Promise.allSettled(document.getAnimations().filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished));
  });};
  const shot=async(name)=>{await settle();await page.screenshot({path:join(output,prefix+"-"+name+".png"),animations:"disabled"});};
  const errors=[];page.on("pageerror",e=>errors.push(e.message));page.setDefaultTimeout(12000);
  if(surface!=="electron")await page.goto(url);
  await loc("[data-auth-state=signed-in]").waitFor();
  // New isolated contexts can have only an in-memory preview seed. Persist a
  // harmless preference through the real Preview API before replacing it.
  if(!await page.evaluate(()=>localStorage.getItem("skiff.preview.v2"))){
    await openList();
    const first=sidebar.locator(".sidebar-compose").first();await first.focus();await first.click();
    await page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
  }
  await page.evaluate(({theme,lang})=>{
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
    seed.bots=seed.bots.map(b=>({...b,
      avatar:({"bot-secretary":"mascot:ella","bot-research":"mascot:cloudlet","bot-orange":"mascot:visual-orange","bot-server":"mascot:bellflower","bot-web-manager":"mascot:flutter","bot-notes-manager":"mascot:crescent"})[b.bot_id]||b.avatar,
      name:({"bot-orange":lang==="zh"?"开发派派":"Dev Pai","bot-server":lang==="zh"?"负责人":"Lead","bot-web-manager":lang==="zh"?"视觉派":"Design Pai","bot-notes-manager":lang==="zh"?"测试助手":"Test Pai"})[b.bot_id]||b.name,
      summary:({"bot-orange":lang==="zh"?"实现功能与交付验收":"Implementation and delivery review","bot-server":lang==="zh"?"负责任务目标与计划":"Task goals and planning","bot-research":lang==="zh"?"资料检索与调研":"Research and discovery"})[b.bot_id]||b.summary
    }));
    seed.sessions=[
      make("pattern-current","bot-secretary",lang==="zh"?"工作台日常":"Workspace notes"),
      make("pattern-running","bot-orange",lang==="zh"?"登录页视觉评审":"Login design review",{status:"running"}),
      make("pattern-attention","bot-orange",lang==="zh"?"全端图标验收确认":"Confirm icon review",{needs_you:true}),
      make("pattern-unread","bot-orange",lang==="zh"?"侧栏统一头像底色":"Sidebar avatar colors",{has_unread:true,unread_count:1}),
      make("pattern-read","bot-orange",lang==="zh"?"品牌名 PaiCo 同步":"PaiCo naming sync",{source_bot_id:"bot-secretary",connector_kind:"feishu",connector_id:"connector-feishu"},2),
      make("pattern-source","bot-orange",lang==="zh"?"整理反馈":"Review feedback",{source_bot_id:"bot-secretary",connector_kind:"feishu",connector_id:"connector-feishu"},3),
      make("pattern-agg-att","bot-server",lang==="zh"?"任务计划确认":"Confirm plan",{needs_you:true}),
      make("pattern-agg-run","bot-web-manager",lang==="zh"?"发版清单":"Release list",{background_running:true}),
      make("pattern-agg-unread","bot-notes-manager",lang==="zh"?"测试结果":"Test results",{has_unread:true,unread_count:1}),

    ];
    seed.tasks=[];seed.workers=[];seed.collaborations=[];seed.schedules=[];seed.activities=[];seed.notifications=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(seed));
  },{theme,lang});
  await page.reload();await loc("[data-auth-state=signed-in]").waitFor();
  await loc(`html[data-theme="${theme}"]`).waitFor();
  await openList();
  assert.equal(await page.evaluate(()=>matchMedia("(hover: hover) and (pointer: fine)").matches),!touch);
  const ella=t("艾拉","Ella"), orange=t("开发派派","Dev Pai"), manager=t("负责人","Lead"), research="研究员";
  const mainStatus = sidebar.locator(".sidebar-member-row [data-status],.sidebar-member-row .sidebar-aggregate,.sidebar-member-row .av-badge");
  assert.equal(await mainStatus.count(),0);
  assert.equal(await sidebar.locator(".sidebar-chevron-slot,.sidebar-chevron,.sidebar-fold-count,[aria-expanded]").count(),0);
  assert.equal(await main(orange).evaluate(el=>el.tagName),"BUTTON");
  assert.equal(await main(research).evaluate(el=>el.tagName),"BUTTON");
  for(const name of [ella,orange]) {
    const rows=pai(name).locator(".sidebar-session-row");
    const before=await rows.count();
    assert.ok(before>0);
    for(const target of [".avatar","strong",".list-row-text"]){
      const region=main(name).locator(target);
      const bounds=await region.boundingBox();
      await page.mouse.click(bounds.x+(target===".list-row-text"?bounds.width-2:bounds.width/2),bounds.y+bounds.height/2);
      await page.waitForSelector('.bot-workspace[data-session-id="'+(name===ella?"pattern-current":"pattern-attention")+'"]');
      await openList();
    }
    assert.equal(await rows.count(),before);
  }
  await page.mouse.move(1,1);
  if(!touch)await page.evaluate(()=>document.activeElement?.blur());
  const titles=[
    [t("登录页视觉评审","Login design review"),"running",13],
    [t("全端图标验收确认","Confirm icon review"),"attention",8],
    [t("侧栏统一头像底色","Sidebar avatar colors"),"complete-unread",8],
    [t("品牌名 PaiCo 同步","PaiCo naming sync"),"complete-read",9],
  ];
  const labels={running:t("进行中","Running"),attention:t("需要你","Needs you"),"complete-unread":t("完成（未读）","Completed (unread)"),"complete-read":t("已完成","Completed")};
  for(const [title,status,size] of titles){
    const item=row(title), dot=item.locator(".sidebar-status-mark");
    if(status==="complete-read") {
      assert.equal(await item.locator(".sidebar-status-mark").count(),0);
    } else {
      assert.equal(await dot.getAttribute("data-status"),status);
      assert.equal(await item.locator(".sidebar-status-slot").getAttribute("aria-label"),labels[status]);
      assert.equal(await item.locator(".sidebar-status-slot").getAttribute("title"),labels[status]);
      const markSize = mobile ? size : status === "running" ? 12 : 7;
      assert.ok(await dot.evaluate((el,size)=>el.offsetWidth===size&&el.offsetHeight===size,markSize));
    }
    assert.equal(await item.locator(".session-status-ring").count(),0);
    assert.equal(await item.evaluate(el=>el.firstElementChild.classList.contains("session-label")),true);
    assert.equal(await item.locator(".session-name").evaluate(el=>getComputedStyle(el).fontWeight),
      status==="complete-read"?"400":mobile?"400":"500");
  }
  assert.equal(await sidebar.locator(".new-session").count(),0);
  assert.equal(await sidebar.locator(".session-status-ring").count(),0);
  assert.equal(await row(t("整理反馈","Review feedback")).count(),0);
  const metadata=row(titles[3][0]);
  assert.equal(await metadata.locator(".session-source").count(),1);
  assert.equal(await metadata.locator(".session-channel").count(),1);
  // Every slot must line up with the rightmost header control in both shell
  // variants, including when the vertical scrollbar is present.
  const measure=async()=>await page.evaluate(()=>{
    const center=el=>{const b=el.getBoundingClientRect();return b.x+b.width/2};
    const plus=document.querySelector(".sidebar-new-pai");
    const toggle=document.querySelector(".browser-shell .workspace-titlebar-leading > .icon-button:not(.sidebar-new-pai)");
    const trailing=toggle&&toggle.getBoundingClientRect().width>0?toggle:plus;
    const root=document.querySelector(".chat-sidebar");
    const scroll=root.querySelector(".sidebar-scroll");
    const slots=[...root.querySelectorAll(".sidebar-member-row:not(.sidebar-empty) .sidebar-compose,.sidebar-status-slot")];
    const x=center(trailing), max=Math.max(...slots.map(s=>Math.abs(center(s)-x)));
    const avatarXs=[...root.querySelectorAll(".av-wrap")].map(e=>e.getBoundingClientRect().x);
    return {trailingX:x,maxDelta:max,width:trailing.getBoundingClientRect().width,
      plusBeforeToggle:trailing===plus||plus.getBoundingClientRect().right<=trailing.getBoundingClientRect().x,
      slotWidths:[...new Set(slots.map(s=>s.getBoundingClientRect().width))],
      overflow:Math.max(0,document.documentElement.scrollWidth-innerWidth,scroll.scrollWidth-scroll.clientWidth),
      avatarDelta:Math.max(...avatarXs)-Math.min(...avatarXs),scrolling:scroll.scrollHeight>scroll.clientHeight};
  });
  const alignment=await measure();
  assert.ok(alignment.maxDelta<=1,JSON.stringify(alignment));
  assert.equal(alignment.plusBeforeToggle,true,JSON.stringify(alignment));
  assert.equal(alignment.width,mobile?44:28);
  assert.deepEqual(alignment.slotWidths,[touch?44:28]);
  assert.equal(alignment.avatarDelta,0);
  assert.equal(alignment.overflow,0);
  const scaleMetrics=await page.evaluate(()=>{
    const root=document.querySelector(".chat-sidebar");
    const heading=document.querySelector(".browser-shell.chat-shell:not(.sidebar-folded) .browser-chat-title")||root.querySelector(".sidebar-head h2");
    const rowEl=root.querySelector(".sidebar-member-row");
    const av=rowEl.querySelector(".av-wrap");
    const strong=rowEl.querySelector(".list-row-text strong");
    const small=root.querySelector(".sidebar-member-row .list-row-text small");
    const chevron=root.querySelector("svg.sidebar-chevron");
    const penSvg=rowEl.querySelector(".sidebar-compose svg");
    return {
      headingSize:heading?getComputedStyle(heading).fontSize:null,
      avatarWidth:av.getBoundingClientRect().width,
      headingDelta:Math.abs(heading.getBoundingClientRect().x-av.getBoundingClientRect().x),
      memberMinHeight:rowEl.offsetHeight,
      nameSize:getComputedStyle(strong).fontSize,
      summarySize:small?getComputedStyle(small).fontSize:null,
      chevronWidth:chevron?getComputedStyle(chevron).width:null,
      penWidth:getComputedStyle(penSvg).width,
    };
  });
  assert.equal(scaleMetrics.headingSize,"15px",JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.avatarWidth,touch?30:22,JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.headingDelta,0,JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.memberMinHeight,mobile?48:touch?44:28,JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.nameSize,touch?"15px":"14px",JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.summarySize,null,JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.chevronWidth,null,JSON.stringify(scaleMetrics));
  assert.equal(scaleMetrics.penWidth,touch?"22px":"15px",JSON.stringify(scaleMetrics));
  // Drive the real scrolling element into overflow without altering its width.
  await sidebar.locator(".sidebar-scroll").evaluate(el=>el.style.maxHeight="200px");
  const withScrollbar=await measure();
  assert.ok(withScrollbar.scrolling);
  assert.ok(withScrollbar.maxDelta<=1 && withScrollbar.overflow===0,JSON.stringify(withScrollbar));
  await sidebar.locator(".sidebar-scroll").evaluate(el=>el.style.removeProperty("max-height"));
  const sessionRowMetrics=await row(titles[0][0]).evaluate(el=>{
    const list=el.parentElement;
    const header=list.previousElementSibling;
    const bounds=el.getBoundingClientRect(), group=header.getBoundingClientRect();
    return {fontSize:getComputedStyle(el.querySelector(".session-name")).fontSize,
      left:bounds.left-group.left,right:bounds.right-group.right,
      nameWeight:getComputedStyle(header.querySelector("strong")).fontWeight,
      guideWidth:getComputedStyle(list).borderLeftWidth};
  });
  assert.deepEqual(sessionRowMetrics,{fontSize:mobile?"15px":"13px",left:0,right:0,nameWeight:"400",guideWidth:"0px"});
  const sessionHeight=await row(titles[0][0]).evaluate(el=>el.offsetHeight);
  assert.equal(sessionHeight,touch?44:32);
  if(!mobile){
    const header=loc(".workspace-titlebar");
    assert.equal(await header.evaluate(el=>el.offsetHeight),42);
    assert.equal(await header.locator(".session-tab").first().evaluate(el=>el.offsetHeight),28);
    assert.equal(await header.locator(".session-tab-title").first().evaluate(el=>getComputedStyle(el).fontSize),"12px");
    assert.equal(await loc(".chat-inner .markdown").first().evaluate(el=>getComputedStyle(el).fontSize),"14px");
    if(touch){
      const misses=await header.evaluate(el=>{
        const misses=[];
        for(const button of el.querySelectorAll(".icon-button,.session-tab-close,.session-tab-select")){
          button.closest(".session-tab")?.scrollIntoView({inline:"center",behavior:"instant"});
          const rect=button.getBoundingClientRect();
          const x=rect.x+rect.width/2;
          if(rect.y+rect.height/2!==21)misses.push([button.className,"off axis"]);
          for(const dx of [-22,21])for(const y of [0,43]){
            if(!button.contains(document.elementFromPoint(x+dx,y)))misses.push([button.className,x+dx,y]);
          }
        }
        return misses;
      });
      assert.deepEqual(misses,[]);
    }
  }
  const composed=compose(manager);
  const geometry=()=>composed.evaluate(el=>{
    const row=el.parentElement, r=row.getBoundingClientRect();
    return [row.querySelector(".avatar"),row.querySelector("strong"),el.querySelector("svg")].map(item=>{
      const b=item.getBoundingClientRect();
      return [b.x,b.y,b.width,b.height,b.top+b.height/2-r.top-r.height/2];
    });
  });
  const initial=await geometry();
  assert(initial.every(item=>Math.abs(item[4])<1),JSON.stringify(initial));
  // A native window activation can move the pointer back to the system cursor.
  // Re-enter the heading and wait for the exact button to be hit-testable.
  async function hoverHeading(name) {
    for (let attempt=0; attempt<3; attempt++) {
      await page.mouse.move(1,1);
      await main(name).hover();
      try {
        await page.waitForFunction(el=>{
          const css=getComputedStyle(el);
          return css.opacity==="1" && css.pointerEvents==="auto" && el.parentElement.matches(":hover");
        },await compose(name).elementHandle(),{timeout:1200});
        return;
      } catch(error) {
        if (attempt===2 || error.name!=="TimeoutError") throw error;
      }
    }
  }
  if(touch){
    assert.ok(await composed.evaluate(el=>{
      const b=el.getBoundingClientRect(), main=el.previousElementSibling;
      return main.offsetHeight>=44 && [b.top+1,b.bottom-1].every(y=>
        el.contains(document.elementFromPoint(b.left+1,y)) && el.contains(document.elementFromPoint(b.right-1,y)) &&
        main.contains(document.elementFromPoint(b.left-1,y)));
    }));
    assert.ok(await sidebar.locator(".sidebar-compose").evaluateAll(elements=>elements.every(el=>getComputedStyle(el).opacity==="1"&&el.offsetWidth===44&&el.offsetHeight===44)));
    await shot("touch");
  }else{
    // Restoring the scroll height can move a row under the native cursor.
    await page.mouse.move(1,1);
    await page.waitForFunction(()=>[...document.querySelectorAll(".chat-sidebar .sidebar-compose")].every(el=>
      getComputedStyle(el).opacity==="0"&&getComputedStyle(el).pointerEvents==="none"));

    const textWidth=await main(manager).locator(".list-row-text").evaluate(el=>el.offsetWidth);
    await shot("rest");
    await hoverHeading(manager);
    assert.equal(await composed.evaluate(el=>getComputedStyle(el).opacity),"1");
    const surfaces=()=>composed.evaluate(el=>[el.parentElement,el].map(e=>getComputedStyle(e).backgroundColor));
    const clear="rgba(0, 0, 0, 0)";
    assert.deepEqual(await surfaces(),[theme==="light"?"rgb(238, 240, 243)":"rgb(24, 26, 29)",clear]);
    assert.equal(await main(manager).locator(".list-row-text").evaluate(el=>el.offsetWidth),textWidth);
    await shot("hover");
    await composed.hover();
    await settle();
    assert.deepEqual(await surfaces(),[clear,clear]);
    assert.equal(await composed.evaluate(el=>getComputedStyle(el,"::before").inset),"3px");
    await shot("compose-hover");
    await page.mouse.down();
    assert.deepEqual(await geometry(),initial);
    await page.mouse.move(1,1);
    await page.mouse.up();
    await composed.focus();await page.keyboard.press("Shift+Tab");await page.keyboard.press("Tab");await settle();
    await composed.evaluate(el=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    await settle();
    assert.ok(await composed.evaluate(el=>document.activeElement===el&&getComputedStyle(el).opacity==="1"&&getComputedStyle(el).outlineWidth==="2px"));
    await shot("keyboard");
    assert.deepEqual(await geometry(),initial);
  }
  const count=(await stored()).length;
  // Opening a draft keeps visible history intact.
  if(!touch)await hoverHeading(manager);
  await composed.click();
  const draft=await selected();assert.match(draft,/^[a-f0-9]{32}$/);
  assert.ok(await input().evaluate(e=>e===document.activeElement));
  if(mobile)assert.equal(await sidebar.count(),0);
  await input().fill(t("核对本周任务进度","Keep this draft"));
  await openList();
  assert.doesNotMatch(await main(manager).textContent(),/草稿|Draft/);
  assert.equal(await pai(manager).locator(".draft-preview").textContent(),t("[草稿] 核对本周任务进度","[Draft] Keep this draft"));
  assert.equal(await main(manager).evaluate(el=>el.tagName),"BUTTON");
  await main(manager).click();
  assert.equal(await selected(),draft);
  await openList();
  await shot("active-draft");
  assert.equal(await pai(manager).locator(".sidebar-shortcuts").count(),1);
  assert.equal(await mainStatus.count(),0);
  if (touch) await composed.click();
  else {
    await composed.focus();
    await page.keyboard.press("Enter");
  }
  assert.equal(await selected(),draft);
  assert.equal(await input().inputValue(),t("核对本周任务进度","Keep this draft"));
  assert.ok(await input().evaluate(e=>e===document.activeElement));
  assert.equal((await stored()).length,count);
  await openList();
  if(!touch){
    await hoverHeading(research);
    assert.equal(await compose(research).evaluate(el=>getComputedStyle(el).opacity),"1");
    assert.equal(await main(research).evaluate(el=>getComputedStyle(el).cursor),"pointer");
  }
  await shot("list");
  await main(research).click();
  const empty=await selected();assert.notEqual(empty,draft);
  assert.match(empty,/^[a-f0-9]{32}$/);
  assert.ok(await input().evaluate(e=>e===document.activeElement));
  await shot("new");
  await input().fill("   ");
  await openList();
  assert.equal(await pai(research).locator(".sidebar-shortcuts").count(),0);
  await main(research).click();assert.equal(await selected(),empty);
  assert.equal((await stored()).length,count);
  const info=page.locator(".bot-panel").getByRole("button",{name:t("信息","Info"),exact:true});
  if(!await info.isVisible()) await page.getByRole("button",{name:/展开\s*派派详情|Expand Pai Details/}).first().click();
  await info.click();
  await loc(".member-avatar-button").click();
  await page.frameLocator(".pai-avatar-modal iframe").locator("#capture").waitFor();
  assert.equal(await loc(".pai-avatar-modal .tabs").count(),0);
  await shot("editor");
  await page.keyboard.press("Escape");
  if(mobile) await loc(".phone-pai").getByRole("button",{name:t("返回","Back"),exact:true}).click();
  else if(surface!=="electron") await loc(".workspace-titlebar").getByRole("button",{name:t("收起派派详情","Collapse Pai Details"),exact:true}).click();
  await openList();
  await row(titles[3][0]).click();
  assert.equal(await selected(),"pattern-read");
  assert.ok(await input().evaluate(e=>e!==document.activeElement),"history switch stole focus");
  if(!mobile){
    assert.equal(await row(titles[3][0]).locator(".session-name").evaluate(el=>getComputedStyle(el).fontWeight),"500");
    assert.equal(await main(orange).locator("xpath=..").evaluate(el=>el.classList.contains("selected")),false);
    assert.equal(await row(titles[3][0]).evaluate(el=>el.classList.contains("selected")),true);
  }
  await page.emulateMedia({reducedMotion:"reduce"});
  if(!mobile)assert.equal(await row(titles[0][0]).locator(".sidebar-status-mark").evaluate(el=>getComputedStyle(el).animationName),"none");
  assert.deepEqual(errors,[]);
  evidence.push({surface, theme, lang,...alignment,...scaleMetrics,sessionHeight,sessionSize:sessionRowMetrics.fontSize,scrollbarMaxDelta:withScrollbar.maxDelta,mainStatusCount:await mainStatus.count()});
  console.log("PASS "+prefix,JSON.stringify(evidence.at(-1)));
}

(async()=>{
  const browser=await chromium.launch({channel:"chrome",headless:true});
  try{
    for(const [surface,width,height,touch] of [["desktop",1440,900,false],["tablet",1024,768,true],["phone",390,844,true]]){
      for(const theme of ["light","dark"]){
        const lang=process.env.SKIFF_QA_LANG || (theme==="light"?"zh":"en");
        const context=await browser.newContext({viewport:{width,height},hasTouch:touch,isMobile:touch&&surface==="phone",colorScheme:theme,locale:lang==="zh"?"zh-CN":"en-US"});
        try{await verify(await context.newPage(),surface,theme,lang,touch,surface==="phone");}finally{await context.close();}
      }
    }
  }finally{await browser.close();}
  for(const theme of ["light","dark"]){
    const profile=resolveDesktopTestUserData();
    let app;
    try{
      app=await _electron.launch({executablePath:require(join(desktopRoot,"node_modules/electron")),args:[desktopRoot,"--user-data-dir="+profile.userData],env:{...process.env,SKIFF_WEB_URL:url,SKIFF_GATEWAY_URL:"http://127.0.0.1:9",SKIFF_RUNNER_BINARY:join(profile.userData,"no-audit-runner")}});
      await assertDesktopUserData(app,profile.userData);
      const p=await app.firstWindow();
      await app.evaluate(({BrowserWindow})=>{
        const win=BrowserWindow.getAllWindows()[0];
        win.setSize(1440,900);
        win.center();
        win.focus();
      });
      await verify(p,"electron",theme,process.env.SKIFF_QA_LANG || (theme==="light"?"zh":"en"),false,false);
    }finally{await app?.close();profile.cleanup();}
  }
  writeFileSync(join(output,"measurements.json"),JSON.stringify(evidence,null,2));
})().catch(error=>{console.error(error);process.exitCode=1;});
