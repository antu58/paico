// Run the preview in real Chrome (Playwright disposable context).
// playwright-cli run-code --filename test/workspace-titlebar.audit.js
async (page) => {
  const url=page.url(), output="/tmp/skiff-titlebar-chrome", results=[], errors=[];
  const assert=(yes,message)=>{if(!yes)throw Error(message);};
  const near=(a,b)=>Math.abs(a-b)<=1;
  const button=(scope,name)=>scope.getByRole("button",{name,exact:true});
  const header=p=>p.locator(".workspace-titlebar");
  const row=(p,title)=>p.locator(`.chat-sidebar .sidebar-session-row[title="${title}"]`);
  const panel=p=>p.locator(".bot-panel");
  async function checkAxis(p,name){
    const bar=await header(p).evaluate(el=>{
      const {top,height}=el.getBoundingClientRect();
      const offAxis=[...el.querySelectorAll("button, .session-tab, .session-tab-title, .window-controls-divider")]
        .filter(e=>{const r=e.getBoundingClientRect();return r.height>0&&r.top+r.height/2!==24;})
        .map(e=>e.getAttribute("aria-label")||e.className);
      return {top,height,offAxis};
    });
    assert(bar.top===0&&bar.height===48&&!bar.offAxis.length,name+": expected all titlebar elements at y=24 "+JSON.stringify(bar));
  }
  const shot=async(p,name)=>{
    await p.mouse.move(600,65);
    await p.evaluate(()=>Promise.allSettled(document.getAnimations().filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished)));
    assert(await p.evaluate(()=>[...document.querySelectorAll("dialog[open]")].every(d=>{const b=d.getBoundingClientRect();return b.left>=-1&&b.top>=-1&&b.right<=innerWidth+1&&b.bottom<=innerHeight+1;})),name+": dialog overflow");
    await p.screenshot({path:`${output}/${name}.png`});
  };
  async function geometry(p,name,side,{left=true,panelMode="none"}={}){
    await checkAxis(p,name);
    const g=await p.evaluate(()=>{
      const rect=el=>el?{x:el.getBoundingClientRect().x,right:el.getBoundingClientRect().right,top:el.getBoundingClientRect().top,width:el.getBoundingClientRect().width,height:el.getBoundingClientRect().height,br:getComputedStyle(el).borderRightWidth,region:getComputedStyle(el).getPropertyValue("-webkit-app-region")||getComputedStyle(el).getPropertyValue("app-region")}:null;
      const get=s=>document.querySelector(s);
      const all=[...document.querySelectorAll(".workspace-titlebar button")];
      const center=el=>{const r=el.getBoundingClientRect();return r.x+r.width/2;};
      const add=get(".sidebar-new-pai"), toggleEl=get(".workspace-titlebar-leading .icon-button:not(.sidebar-new-pai)"), slots=[...document.querySelectorAll(".chat-sidebar .sidebar-compose,.chat-sidebar .sidebar-status-slot")];
      const aligned=get(".browser-shell.chat-shell:not(.sidebar-folded) .workspace-titlebar-leading > .icon-button:last-child")||add;
      const attach=get(".composer-attach"),send=get(".send-button");
      const histRow=get(".bot-panel .all-session-row"), histRing=histRow?.querySelector(".session-status-ring"), histText=histRow?.querySelector(".all-session-text");
      const histSpacing=histRow&&histRing&&histText?{left:histRing.getBoundingClientRect().left-histRow.getBoundingClientRect().left,right:histText.getBoundingClientRect().left-histRing.getBoundingClientRect().right}:null;
      return {w:innerWidth,header:rect(get(".workspace-titlebar")),leading:rect(get(".workspace-titlebar-leading")),center:rect(get(".workspace-titlebar-center")),
        sidebar:rect(get(".chat-sidebar")),brand:rect(get(".workspace-brand")),toggle:rect(toggleEl),
        add:rect(add),delta:aligned&&Math.max(0,...slots.map(slot=>Math.abs(center(slot)-center(aligned)))),
        sharedTabs:[...document.querySelectorAll(".session-tab .session-status-ring:not(.complete-read)")].every(e=>getComputedStyle(e).width==="15px"&&getComputedStyle(e).height==="15px"),
        tabs:[...document.querySelectorAll(".session-tab")].map(rect),
        chatActions:[...document.querySelectorAll(".workspace-titlebar-actions > button")].map(rect),
        panel:get(".bot-workspace > .bot-panel")?"inline":get("dialog.web-member-drawer[open]")?"web-drawer":get("dialog.drawer-right[open] .bot-panel")?"drawer":"none",
        actions:[...document.querySelectorAll(".workspace-titlebar-actions button")].map(b=>b.getAttribute("aria-label")),
        regions:all.map(rect), overflow:document.documentElement.scrollWidth>innerWidth+1,
        histSpacing,
        composerAligned:!attach||!send||Math.abs(attach.getBoundingClientRect().y+attach.getBoundingClientRect().height/2-send.getBoundingClientRect().y-send.getBoundingClientRect().height/2)<=1};
    });
    assert(g.header.top===0&&g.leading.top===0,name+": titlebar vertically offset");
    assert([...g.tabs,...g.chatActions].every(b=>b.height===30),name+": session tabs and action heights changed");
    assert(g.header.x===(side==="none"?48:0),name+": incorrect rail/titlebar origin");
    if(left){
      assert(g.sidebar&&near(g.leading.right,g.sidebar.right)&&g.leading.br==="1px",name+": sidebar divider mismatch");
      assert(g.delta<=1,name+": trailing header / shortcut alignment "+g.delta);
      assert(side!=="none"||g.add.right<=g.toggle.x,name+": collapse sidebar must be the rightmost browser leading action");
    }else{
      assert(!g.sidebar&&!g.add,name+": sidebar still visible");
    }
    if(g.brand)assert(g.brand.x>=(side==="left"?80:0)&&g.toggle.x>=g.brand.right,name+": native controls overlap");
    assert(near(g.center.right,g.w),name+": center controls must stay right-aligned");
    assert(g.panel===panelMode,name+": wrong detail surface "+g.panel);
    if(g.histSpacing)assert(near(g.histSpacing.left,10)&&near(g.histSpacing.right,10),name+": asymmetric history ring spacing "+JSON.stringify(g.histSpacing));
    assert(g.actions.slice(0,2).join()===`新建会话,${panelMode==="none"?"展开":"收起"}派派详情`,name+": center tab actions changed");
    if(side==="right"){
      assert(g.actions.slice(-3).join()==="最小化,最大化,关闭窗口",name+": Windows controls changed");
    }
    if(g.header.region)assert(g.header.region==="drag"&&g.regions.every(b=>b.region==="no-drag"),name+": click target intercepts desktop drag");
    assert(g.sharedTabs&&g.composerAligned&&!g.overflow,name+": tab ring, composer or overflow regression "+JSON.stringify(g));
    results.push({name,sidebarDelta:g.delta,panelMode});
  }
  async function initialize(theme,side){
    const p=await page.context().newPage();
    p.on("pageerror",e=>errors.push(e.message));
    await p.setViewportSize({width:1440,height:900});
    await p.addInitScript(({theme,side,origin})=>{
      localStorage.setItem("skiff.language","zh");
      localStorage.setItem("skiff.theme",theme);
      if(side!=="none")window.skiffDesktop={isDesktop:true,hostname:"Fixture",windowChrome:{platform:side==="right"?"win32":"darwin",immersive:true,titleBarHeight:48,controlsSide:side,insetLeft:side==="left"?80:0,insetRight:0,customWindowControls:side==="right"},
        serverSettings:async()=>({baseUrl:origin,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{}};
    },{theme,side,origin:new URL(url).origin});
    await p.goto(url);
    await p.locator("[data-auth-state=signed-in]").waitFor();
    if(!await p.evaluate(()=>localStorage.getItem("skiff.preview.v2"))){
      await button(header(p),"新建会话").click();
      await p.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    }
    await p.evaluate(()=>{
      const data=JSON.parse(localStorage.getItem("skiff.preview.v2")),stamp=new Date().toISOString();
      const secretary=data.bots.find(b=>b.kind==="secretary");
      data.workers=[];data.items=[];data.collaborations=[];data.schedules=[];
      data.sessions=["项目计划","接口联调","测试报告"].map((title,i)=>({session_id:`titlebar-${i}`,bot_id:secretary.bot_id,title,updated_at:stamp,last_message_at:stamp,last_message_preview:"进度已同步。",status:i===1?"running":"idle",has_unread:false,needs_you:i===1,unread_count:0,messages:[{message_id:`u${i}`,role:"user",content:`请同步${title}的进度。`,created_at:stamp}]}));
      localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
    });
    await p.reload();
    await row(p,"项目计划").click();await row(p,"接口联调").click();await row(p,"测试报告").click();
    return p;
  }
  for(const theme of ["dark","light"])for(const side of ["none","left","right"]){
    const p=await initialize(theme,side), prefix=theme+"-"+(side==="none"?"web":side==="right"?"windows":"mac");
    try{
      await geometry(p,prefix+"-1440",side,{panelMode:side==="none"?"none":"inline"});
      await shot(p,prefix+"-1440");
      if(side==="none"){
        await button(header(p),"展开派派详情").click();
        await p.locator("dialog.web-member-drawer[open]").waitFor();
        await geometry(p,prefix+"-drawer",side,{panelMode:"web-drawer"});
        await shot(p,prefix+"-drawer");
        await panel(p).locator(".panel-close").click();await panel(p).waitFor({state:"detached"});
      }else await button(header(p),"收起派派详情").click();
      await geometry(p,prefix+"-right-collapsed",side);await shot(p,prefix+"-right-collapsed");
      await button(header(p),"收起左侧栏").click();
      await geometry(p,prefix+"-left-collapsed",side,{left:false});await shot(p,prefix+"-left-collapsed");
      await button(header(p),"展开左侧栏").click();
      await p.setViewportSize({width:1199,height:900});
      await geometry(p,prefix+"-1199",side);await shot(p,prefix+"-1199");
      await button(header(p),"展开派派详情").click();
      await panel(p).waitFor();
      await geometry(p,prefix+"-1199-drawer",side,{panelMode:side==="none"?"web-drawer":"drawer"});
      await panel(p).locator(".panel-close").click();await panel(p).waitFor({state:"detached"});
      // Close a running chat with confirmation, reopen via its preserved history.
      await button(header(p),"关闭会话 接口联调").click();
      const confirm=p.getByRole("dialog",{name:"确认关闭会话"});
      await confirm.waitFor();
      assert((await confirm.innerText()).includes("进行中、需要你确认"),"Attention states omitted");
      await button(confirm,"取消").click();
      assert(await row(p,"接口联调").count()===1,"Cancel removed shortcut");
      await button(header(p),"关闭会话 接口联调").click();await button(confirm,"确认关闭").click();
      await row(p,"接口联调").waitFor({state:"detached"});
      await button(header(p),"展开派派详情").click();
      await button(panel(p),"打开会话 接口联调").click();
      await panel(p).waitFor({state:"detached"});
      await row(p,"接口联调").waitFor();
      assert(await header(p).getByRole("tab",{name:"艾拉 · 接口联调"}).getAttribute("aria-selected")==="true","History did not select restored tab");
      if(side==="right"){
        await p.setViewportSize({width:780,height:900});
        await button(header(p),"新建会话").click();
        await p.waitForFunction(()=>{
          const strip=document.querySelector(".session-tabs");
          return strip.scrollWidth>strip.clientWidth&&["::before","::after"].some(edge=>getComputedStyle(strip,edge).backgroundImage!=="none");
        });
        await button(header(p),"收起左侧栏").click();
        await p.waitForFunction(()=>{
          const strip=document.querySelector(".session-tabs");
          return strip.scrollWidth===strip.clientWidth&&["::before","::after"].every(edge=>getComputedStyle(strip,edge).backgroundImage==="none");
        });
        await button(header(p),"展开左侧栏").click();
      }
      if(side!=="none"){
        for(const route of ["项目","技能","设备","定时任务"]){
          await button(p.locator(".rail"),route).click();
          await p.locator(".content-shell").waitFor();
          await checkAxis(p,prefix+"-"+route);
        }
        await button(p.locator(".rail"),"对话").click();
      }
      await p.setViewportSize({width:390,height:844});
      await p.locator(".session-tabs").waitFor({state:"detached"});
      if(side==="none") await header(p).waitFor({state:"hidden"});
      else await checkAxis(p,prefix+"-compact");
      await p.locator(".mobile-list-button").click();
      await p.locator(".chat-sidebar .sidebar-new-pai").waitFor();
      assert(await p.locator(".chat-sidebar .sidebar-member-row [data-status]").count()===0,"Main Pai row shows status");
      await shot(p,prefix+"-390-list");
      await p.keyboard.press("Escape");
    }finally{await p.close();}
  }
  assert(!errors.length,"Page errors: "+errors.join(" | "));
  return "PASS: "+JSON.stringify(results);
}
