const assert=require("node:assert/strict");
const {join,resolve}=require("node:path");
const {chromium,_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const {selectCases}=require("../../shared/browser.cjs");
const url=new URL(process.env.SKIFF_QA_URL);
assert.equal(url.hostname,"127.0.0.1");
const cases=selectCases(["chrome","electron","mobile"],name=>name);

async function audit(name) {
  const desktop=name==="electron", mobile=name==="mobile";
  const width=mobile?390:1290, height=mobile?844:840;
  const profile=desktop&&resolveDesktopTestUserData();
  let app,page;
  try{
    app=desktop ? await _electron.launch({
      executablePath:require("../../../apps/desktop/node_modules/electron"),
      args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData,"--use-mock-keychain"],
      env:{...process.env,SKIFF_WEB_URL:url.href,SKIFF_GATEWAY_URL:"http://127.0.0.1:1",SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")},
    }) : await chromium.launch({channel:"chrome"});
    if(desktop) await assertDesktopUserData(app,profile.userData);
    page=desktop?await app.firstWindow():await app.newPage({viewport:{width,height},hasTouch:mobile,isMobile:mobile,locale:"zh-CN",serviceWorkers:"block"});
    if(desktop){
      await page.waitForURL("http://127.0.0.1:*/**");
      await app.evaluate(({BrowserWindow},{width,height})=>BrowserWindow.getAllWindows()[0].setContentSize(width,height),{width,height});
    }
    const base=desktop?new URL(page.url()).origin:url.origin;
    await page.context().route("**/*",r=>new URL(r.request().url()).origin===base?r.continue():r.abort());
    page.setDefaultTimeout(4800);
    const errors=[];
    page.on("pageerror",error=>errors.push(error.name));
    const loc=s=>page.locator(s);
    const shot=async suffix=>page.screenshot({path:join(process.env.SKIFF_QA_DIR,name+suffix+".png"),scale:"css",animations:"disabled"});
    await page.goto(base);
    assert.equal(await page.evaluate(async()=>(await import("/src/api/index.ts")).api.mode),"preview");
    await loc("[data-auth-state=signed-in]").waitFor();
    assert.equal(await page.evaluate(()=>!!window.skiffDesktop?.isDesktop),desktop);
    await page.evaluate(async mobile=>{
      const {previewStage2}=await import("/src/api/preview.ts");
      const {emptySession}=await import("/src/api/sessions.ts");
      const state=previewStage2("zh");
      const now=Date.now();
      const at=n=>new Date(now-(45-n)*60000).toISOString();
      const bot=state.bots.find(b=>b.kind==="secretary");
      state.bots=state.bots.slice(0,4);
      bot.name="小岚";
      const bot_id=bot.bot_id, session_id="photo-project";
      const input=[
        "先把上周拍的照片按地点放好，想做一期城市漫步的图集。",
        "照片已分成三组，分别是旧街、河岸和车站。每组我都挑了几张光线和构图比较合适的。",
        "河边黄昏那组再多留两张，和早晨的放在一起。",
        "好，已保留河面倒影和桥上行人的两张照片。接下来可以按一天的时间顺序排列。",
        "这次展览的时间定下来了吗？",
        "展厅周六开放，布展时间是周五下午。需要先把照片目录和说明交给策展人。",
        "照片说明也帮我统一一下格式，地点放在日期前面。",
        "好的，我会用「地点 · 拍摄日期」的格式，标题和说明分开排。",
        "现在进展怎么样了？",
        "已经建好任务 [T-018](task:T-018)，正在整理照片。你也可以查看 [T-018 整理城市漫步图集](task:T-018) 的最新进展。",
        "照片清单也发给我看看。",
        "可查看 [T-019 展览作品目录与说明](task:T-019)，第一版已经归档。",
        "想用一张留白多一点的照片做封面。",
        "建议选清晨的河岸。天空很干净，适合在右上角放标题。也可以挑一张有人物的，和内页呼应。",
        "再帮我列一下明天要准备的东西。",
        "带上相纸、卷尺、备用电池和照片目录。到场后先确认光源，再调整画框间距。",
        "还要准备标签纸。",
        "已补上标签纸，按每张照片一张准备，另外多留五张备用。"
      ];
      const messages=input.map((content,i)=>({message_id:"note-"+i,role:i%2?"assistant":"user",content,created_at:at(i),status:"sent"}));
      const session={...emptySession(session_id,bot_id,"城市漫步摄影展"),is_main:true,messages,needs_you:false,status:"idle",unread_count:0,last_message_at:at(17),last_message_preview:messages.at(-1).content};
      state.sessions=[session];state.notifications=[];state.collaborations=[];state.workers=[];
      const task={...state.tasks[0],id:"photobook",code:"T-018",title:"整理城市漫步图集与展览说明",bot_id,bot_name:bot.name,session_id,session_title:session.title,created_at:at(8),updated_at:at(24),
        description:"从旧街、河岸和车站三组照片中选出 18 张，按清晨到黄昏的顺序排列。每张附上拍摄地点、日期和一句简短的说明。",summary:"已完成初选，正在核对河岸组的拍摄时间。",
        activities:["returned","disconnected","returned"].map((channel_status,i)=>({
          id:"entry"+i,activity_type:"device_run",action_title:["整理照片目录","","核对拍摄日期"][i],task_id:"photobook",bot_id,session_id,message_id:"note-2",node_name:"工作室电脑",status:i===1?"failed":"succeeded",updated_at:at(12+i*6),channel_status,
        }))};
      state.tasks=[task];
      state.task_history=[{...task,id:"photobook-2",code:"T-019",status:"done",title:"城市漫步摄影展的作品目录与展陈说明，含拍摄时间、展区分布及每张作品对应的文字标签和装裱规格",description:("从河岸的晨光到傍晚的街巷，展览分为三个章节。每个章节按拍摄时间排列，附上地点和作品说明。\n").repeat(20),activities:[],summary:""}];
      localStorage.setItem("skiff.language","zh");
      localStorage.setItem("skiff.theme",mobile?"dark":"light");
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    },mobile);
    await page.reload();
    await loc("[data-auth-state=signed-in]").waitFor();
    const link=loc(".markdown [role=link]"),composer=loc(".composer textarea"),scroll=loc(".chat-scroll");
    if(!await link.count())await loc(".sidebar-pai-main:visible").first().click();
    await link.nth(2).waitFor();
    const draft="我再确认一下入选作品。";
    await composer.fill(draft);
    await link.first().evaluate(e=>e.scrollIntoView({block:"center"}));
    await page.waitForTimeout(400);
    const dialog=loc("dialog.message-task[open]"),inner=dialog.locator(".task-detail"),close=dialog.locator("header [aria-label=关闭]"),more=dialog.locator(".task-more"),menu=dialog.locator(".task-action-menu");
    const pos=()=>scroll.evaluate(el=>el.scrollTop);
    const click=el=>mobile?el.tap():el.click();
    const esc=()=>page.keyboard.press("Escape");
    async function open(n){
      const source=link.nth(n);
      await source.scrollIntoViewIfNeeded();
      const top=await pos();
      await click(source);
      await dialog.waitFor();
      await page.waitForTimeout(180);
      assert.equal(await dialog.count(),1);
      assert.equal(await dialog.locator(".task-code").innerText(),n===2?"T-019":"T-018");
      assert(await dialog.evaluate(el=>el.contains(document.activeElement)));
      const rect=await dialog.boundingBox();
      const size=await page.evaluate(()=>[innerWidth,innerHeight]);
      console.log(name,n,rect,size);
      assert(Math.abs(rect.x*2+rect.width-size[0])<2);
      assert(Math.abs(rect.y*(mobile?1:2)+rect.height-size[1])<2);
      if(!mobile)assert.equal(rect.width,660);
      assert.equal(await inner.evaluate(el=>el.scrollWidth-el.clientWidth),0);
      return async ()=>{
        await dialog.waitFor({state:"detached"});
        await page.waitForTimeout(100);
        assert.equal(await composer.inputValue(),draft);
        assert.equal(await pos(),top);
        assert(await source.evaluate(el=>el===document.activeElement));
      };
    }
    let verify=await open(0);
    assert.equal(await dialog.locator('[data-tone=error]').count(),1);
    assert.equal(await inner.evaluate(el=>el.scrollHeight-el.clientHeight),0);
    await shot("");
    for(const key of ["Tab","Tab","Shift+Tab"]){
      await page.keyboard.press(key);
      assert(await dialog.evaluate(el=>el.contains(document.activeElement)));
    }
    await click(close);await verify();
    verify=await open(1);
    await click(more);await menu.waitFor();await esc();await menu.waitFor({state:"hidden"});assert(await dialog.isVisible());
    await click(more);await menu.waitFor();
    const box=await menu.boundingBox();
    assert(box.x+box.width<=width+1 && box.y+box.height<=height+1);
    await page.mouse.click(15,30);await menu.waitFor({state:"hidden"});assert(await dialog.isVisible());
    await click(more);
    await click(menu.getByText("编辑标题/摘要"));
    const editor=loc(".message-task-edit");
    await editor.locator("textarea").last().fill("已校对照片说明。");
    await click(editor.getByText("保存"));
    await editor.waitFor({state:"hidden"});
    await dialog.getByText("已校对照片说明。").waitFor();
    await click(dialog.locator(".task-state"));
    await editor.waitFor();
    if(mobile){
      await editor.locator("textarea").last().focus();
      await page.evaluate(()=>{
        Object.defineProperties(visualViewport,{height:{value:390,configurable:true},offsetTop:{value:40,configurable:true}});
        visualViewport.dispatchEvent(new Event("resize"));
      });
      await page.waitForTimeout(225);
      const b=await editor.boundingBox();
      assert(b.y>=40 && b.y+b.height<=431);
      await page.evaluate(()=>{delete visualViewport.height;delete visualViewport.offsetTop;visualViewport.dispatchEvent(new Event("resize"))});
    }
    await esc();await editor.waitFor({state:"hidden"});assert(await dialog.isVisible());
    await esc();await verify();
    verify=await open(1);
    await page.mouse.click(15,30);await verify();
    if(mobile){
      verify=await open(0);
      const grip=await dialog.locator(".message-task-grip").boundingBox();
      for (const target of [grip,await more.boundingBox(),await close.boundingBox()]) {
        assert(target.width>=44 && target.height>=44);
      }
      assert(grip.x+grip.width<=(await more.boundingBox()).x);
      const cdp=await page.context().newCDPSession(page);
      const swipe=async (x,y,dy)=>{
        const send=(type,at)=>cdp.send("Input.dispatchTouchEvent",{type,touchPoints:at?[{x,y:at}]:[]});
        await send("touchStart",y);
        await send("touchMove",y+dy);
        await send("touchEnd");
      };
      await swipe(190,grip.y+10,20);assert(await dialog.isVisible());
      await swipe(grip.x+grip.width-1,grip.y+grip.height-1,125);
      await verify();
      await page.setViewportSize({width:320,height:568});
      await page.addStyleTag({content:":root {font-size:20px}"});
    }
    verify=await open(2);
    assert(await inner.evaluate(el=>el.scrollHeight>el.clientHeight));
    if(mobile){
      await loc(".toast").waitFor({state:"hidden"});
      await shot("-large");
    }
    await inner.evaluate(el=>el.scrollTop=el.scrollHeight);
    await page.waitForTimeout(100);
    assert(await close.evaluate(el=>el.getBoundingClientRect().top>=0));
    await click(close);await verify();
    await open(0);
    await click(dialog.locator("button.task-owner"));await dialog.waitFor({state:"detached"});
    await open(0);await click(dialog.locator("button.timeline-row").first());
    await loc("#message-note-2.search-message-highlight").waitFor();
    assert.equal(await composer.inputValue(),draft);
    assert.deepEqual(errors,[]);
    console.log("PASS",name);
  }finally{
    await app?.close();
    if(profile)profile.cleanup();
  }
}
(async()=>{for(const name of cases)await audit(name)})().catch(error=>{console.error(error);process.exitCode=1;});
