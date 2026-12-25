// Run the preview in real Chrome (Playwright disposable context).
// SKIFF_QA_URL=<loopback preview> python3 tests/run.py ui/workspace/workspace-titlebar.audit.js
module.exports = async (page, {output=process.env.SKIFF_QA_DIR, native=false}={}) => {
  const url=page.url(), results=[], errors=[];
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
        .filter(e=>{const r=e.getBoundingClientRect();return r.height>0&&r.top+r.height/2!==21;})
        .map(e=>e.getAttribute("aria-label")||e.className);
      return {top,height,offAxis};
    });
    assert(bar.top===0&&bar.height===42&&!bar.offAxis.length,name+": expected all titlebar elements at y=21 "+JSON.stringify(bar));
  }
  async function checkTabStates(p, name, theme) {
    const strip = header(p).getByRole("tablist");
    const tabs = strip.getByRole("tab");
    const read = () => strip.evaluate(list => ({
      bar: getComputedStyle(list.closest(".workspace-titlebar")).backgroundColor,
      tabs: [...list.querySelectorAll(".session-tab")].map(tab => {
        const style = getComputedStyle(tab);
        const title = getComputedStyle(tab.querySelector(".session-tab-title"));
        const close = getComputedStyle(tab.querySelector(".session-tab-close"));
        return {
          fill: style.backgroundColor,
          flat: style.boxShadow === "none" && style.outlineStyle === "none" &&
            ["Top", "Right", "Bottom", "Left"].every(edge => style[`border${edge}Width`] === "0px"),
          radius: style.borderRadius,
          fontSize: title.fontSize,
          divider: getComputedStyle(tab, "::before").content !== "none",
          color: title.color,
          weight: title.fontWeight,
          closeOpacity: close.opacity,
          closeFill: close.backgroundColor,
          closeSize: [close.width, close.height].join(" "),
        };
      }),
    }));
    const dividerPattern = state => state.tabs.map(tab => tab.divider).join();
    const waitForHoveredClose = () => p.waitForFunction(() => {
      const close = document.querySelector(".session-tab:hover .session-tab-close");
      return close && getComputedStyle(close).opacity === "1";
    });
    const transparent = "rgba(0, 0, 0, 0)";

    assert(await tabs.count() === 4, name+": expected four tabs");
    await tabs.nth(1).click();
    await p.mouse.move(600, 65);
    const selected = await read();
    assert(dividerPattern(selected) === "false,false,false,true", name+": divider visible beside selected tab");
    await tabs.nth(1).hover();
    const selectedHovered = await read();
    assert(selectedHovered.tabs[1].fill === selected.tabs[1].fill, name+": hovering changes the selected fill");

    await tabs.last().click();
    await p.mouse.move(600, 65);
    await p.waitForFunction(() => [...document.querySelectorAll(".session-tab:not(.active) .session-tab-close")]
      .every(close => getComputedStyle(close).opacity === "0"));
    const resting = await read();
    assert(dividerPattern(resting) === "false,true,true,false", name+": resting dividers didn't return");
    const regular = resting.tabs[1];
    assert(regular.fill === transparent && regular.weight === "400", name+": wrong resting tab style");

    await tabs.nth(1).hover();
    await waitForHoveredClose();
    const hovered = await read();
    const hover = hovered.tabs[1], active = hovered.tabs[3];
    assert(dividerPattern(hovered) === "false,false,false,false", name+": divider visible beside hovered tab");
    assert(hover.flat && active.flat && hover.radius === "7px" && active.radius === "7px", name+": tab fill has a border, shadow or wrong radius");
    assert(hover.fontSize === "12px" && active.fontSize === "12px" && active.closeSize === "20px 20px",
      name+": wrong compact tab text or close button dimensions");
    const palette = theme === "light"
      ? {hover:"rgb(238, 240, 243)", selected:"rgb(223, 227, 236)", rail:"rgb(226, 229, 238)", railInk:"rgb(94, 106, 210)", send:"rgb(94, 106, 210)", sendHover:"rgb(81, 93, 196)",
        disabled:"rgb(230, 232, 236)", disabledInk:"rgb(154, 160, 170)", surface:"rgb(255, 255, 255)",
        line:"rgb(228, 230, 235)", strongLine:"rgb(200, 205, 214)"}
      : {hover:"rgb(24, 26, 29)", selected:"rgb(36, 38, 48)", rail:"rgb(34, 36, 45)", railInk:"rgb(164, 170, 255)", send:"rgb(99, 111, 224)", sendHover:"rgb(113, 124, 240)",
        disabled:"rgb(35, 37, 42)", disabledInk:"rgb(98, 102, 109)", surface:"rgb(17, 18, 21)",
        line:"rgb(35, 37, 42)", strongLine:"rgb(57, 60, 68)"};
    assert(hover.fill === palette.hover && active.fill === palette.selected,
      name+": unexpected hover or selection color "+JSON.stringify([hover.fill, active.fill]));
    assert(active.weight === "550" && hover.weight === "400" && hover.color !== regular.color &&
      hover.closeOpacity === "1" && active.closeOpacity === "1", name+": wrong active or hover text/close style");

    await strip.locator(".session-tab").nth(1).getByRole("button").hover();
    const closeHovered = await read();
    assert(closeHovered.tabs[1].fill === hover.fill &&
      closeHovered.tabs[1].closeFill !== transparent, name+": close hover changes the tab fill or has no feedback");

    const selectedRow = p.locator(".chat-sidebar .sidebar-session-row.selected");
    const rail = p.locator(".rail-button.active");
    const selectedFill = locator => locator.evaluate(el => getComputedStyle(el).backgroundColor);
    const rowTitle = await selectedRow.locator(".session-name").evaluate(el => {
      const style = getComputedStyle(el);
      return { color: style.color, size: style.fontSize, weight: style.fontWeight };
    });
    assert(await selectedFill(selectedRow) === active.fill && rowTitle.color === active.color &&
      rowTitle.size === "13px" && rowTitle.weight === "500",
    name+": sidebar and tab need the same selected colors and 13px sidebar type");
    assert(await selectedFill(rail) === palette.rail &&
      await rail.evaluate(el => getComputedStyle(el).color) === palette.railInk,
    name+": rail must use its own subtle fill and brand icon");
    for (const target of [row(p,"发布计划"), p.locator(".chat-sidebar .sidebar-member-row.sidebar-empty").first()]) {
      await target.hover();
      await target.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)));
      assert(await selectedFill(target) === hover.fill, name+": sidebar hover must use the tab hover gray");
    }

    const input = p.locator(".composer textarea");
    const send = p.locator(".composer .send-button");
    const readComposer = () => send.evaluate(el => {
      const control = getComputedStyle(el);
      const composer = el.closest(".composer");
      const frame = getComputedStyle(composer);
      return {
        send: control.backgroundColor, ink: control.color, sendShadow: control.boxShadow, disabled: el.disabled,
        surface: frame.backgroundColor, line: frame.borderTopColor, borderWidth: frame.borderTopWidth,
        shadow: frame.boxShadow, focused: composer.matches(":focus-within"),
      };
    });
    const restingComposer = await readComposer();
    assert(restingComposer.disabled && restingComposer.send === palette.disabled && restingComposer.ink === palette.disabledInk &&
      restingComposer.sendShadow === "none" && restingComposer.surface === palette.surface &&
      restingComposer.borderWidth === "1px" && restingComposer.line === palette.line && restingComposer.shadow !== "none",
    name+": wrong empty composer style "+JSON.stringify(restingComposer));
    await p.screenshot({path:`${output}/${name}-empty.png`});

    await input.fill("我会整理今天的进度，补上需要确认的事项。");
    await p.waitForFunction(color => getComputedStyle(document.querySelector(".composer")).borderTopColor === color, palette.strongLine);
    await send.hover();
    assert((await readComposer()).send === palette.sendHover, name+": wrong send hover color");
    await tabs.nth(2).hover();
    await waitForHoveredClose();
    assert(dividerPattern(await read()) === "false,true,false,false", name+": divider didn't follow the pointer");
    const focusedComposer = await readComposer();
    assert(focusedComposer.focused && !focusedComposer.disabled && focusedComposer.send === palette.send &&
      focusedComposer.ink === "rgb(255, 255, 255)" && focusedComposer.sendShadow !== "none" &&
      focusedComposer.line === palette.strongLine && focusedComposer.shadow === restingComposer.shadow,
    name+": focused composer needs a neutral edge and branded send button "+JSON.stringify(focusedComposer));
    await p.screenshot({path:`${output}/${name}-workspace.png`});
    await input.fill("");
    await input.blur();
    results.push({name:`${name}-workspace`, bar:hovered.bar, hover:hover.fill, active:active.fill, send:focusedComposer.send});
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
      const add=get(".sidebar-new-pai"), toggleEl=get(".workspace-titlebar-leading .icon-button:not(.sidebar-new-pai)"), slots=[...document.querySelectorAll(".chat-sidebar .sidebar-member-row:not(.sidebar-empty) .sidebar-compose,.chat-sidebar .sidebar-status-slot")];
      const hints=[...document.querySelectorAll(".chat-sidebar .sidebar-empty .sidebar-compose")];
      const aligned=get(".browser-shell.chat-shell:not(.sidebar-folded) .workspace-titlebar-leading > .icon-button:last-child")||add;
      const attach=get(".composer-attach"),send=get(".send-button");
      const histRow=get(".bot-panel .all-session-row"), histRing=histRow?.querySelector(".session-status-ring:not(.complete-read)"), histText=histRow?.querySelector(".all-session-text");
      const histSpacing=histRow&&histRing&&histText?{left:histRing.getBoundingClientRect().left-histRow.getBoundingClientRect().left,right:histText.getBoundingClientRect().left-histRing.getBoundingClientRect().right}:null;
      return {w:innerWidth,header:rect(get(".workspace-titlebar")),leading:rect(get(".workspace-titlebar-leading")),center:rect(get(".workspace-titlebar-center")),
        sidebar:rect(get(".chat-sidebar")),brand:rect(get(".workspace-brand")),toggle:rect(toggleEl),
        add:rect(add),delta:aligned&&Math.max(0,...slots.map(slot=>Math.abs(center(slot)-center(aligned)))),
        hintEdge:aligned&&Math.max(0,...hints.map(hint=>Math.abs(rect(hint).right-rect(aligned).right))),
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
    assert([...g.tabs,...g.chatActions].every(b=>b.height===28),name+": session tabs and action heights changed");
    assert(g.header.x===(side==="none"?48:0),name+": incorrect rail/titlebar origin");
    if(left){
      assert(g.sidebar&&near(g.leading.right,g.sidebar.right)&&g.leading.br==="1px",name+": sidebar divider mismatch");
      assert(g.delta<=1,name+": trailing header / shortcut alignment "+g.delta);
      assert(g.hintEdge<=1,name+": labeled new chat actions must align to the header edge "+g.hintEdge);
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
  async function seedTabs(p){
    await p.locator("[data-auth-state=signed-in]").waitFor();
    if(!await p.evaluate(()=>localStorage.getItem("skiff.preview.v2"))){
      await button(header(p),"新建会话").click();
      await p.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    }
    await p.evaluate(()=>{
      const data=JSON.parse(localStorage.getItem("skiff.preview.v2")),stamp=new Date().toISOString();
      const secretary=data.bots.find(b=>b.kind==="secretary");
      data.workers=[];data.tasks=[];data.collaborations=[];data.schedules=[];
      data.sessions=["发布计划","接口联调","测试报告","主聊天"].map((title,i)=>({session_id:`titlebar-${i}`,bot_id:secretary.bot_id,title,updated_at:stamp,last_message_at:stamp,last_message_preview:"进度已同步。",status:i===1?"running":"idle",has_unread:false,needs_you:i===1,unread_count:0,messages:[{message_id:`u${i}`,role:"user",content:`请同步${title}的进度。`,created_at:stamp}]}));
      localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
    });
    await p.reload();
    for (const title of ["发布计划", "接口联调", "测试报告", "主聊天"]) await row(p,title).click();
  }
  if (native) {
    page.on("pageerror", e => errors.push(e.message));
    const platform = await page.evaluate(() => window.skiffDesktop.windowChrome.platform);
    for (const theme of ["dark", "light"]) {
      await page.evaluate(theme => {
        localStorage.setItem("skiff.language", "zh");
        localStorage.setItem("skiff.theme", theme);
      }, theme);
      await page.reload();
      await seedTabs(page);
      const name = `${theme}-${platform}-native`;
      await checkAxis(page, name);
      await checkTabStates(page, name, theme);
    }
    assert(!errors.length, "Page errors: "+errors.join(" | "));
    return "PASS: "+JSON.stringify(results);
  }
  for(const theme of ["dark","light"])for(const side of ["none","left","right"]){
    const p=await page.context().newPage(), prefix=theme+"-"+(side==="none"?"web":side==="right"?"windows":"mac");
    try{
      p.on("pageerror",e=>errors.push(e.message));
      await p.setViewportSize({width:1440,height:900});
      await p.addInitScript(({theme,side,origin})=>{
        localStorage.setItem("skiff.language","zh");
        localStorage.setItem("skiff.theme",theme);
        if(side!=="none")window.skiffDesktop={isDesktop:true,hostname:"Fixture",windowChrome:{platform:side==="right"?"win32":"darwin",immersive:true,titleBarHeight:42,controlsSide:side,insetLeft:side==="left"?80:0,insetRight:0,customWindowControls:side==="right"},
          serverSettings:async()=>({baseUrl:origin,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{}};
      },{theme,side,origin:new URL(url).origin});
      await p.goto(url);
      await seedTabs(p);
      await geometry(p,prefix+"-1440",side,{panelMode:side==="none"?"none":"inline"});
      await p.setViewportSize({width:1280,height:760});
      await checkTabStates(p,prefix,theme);
      await p.setViewportSize({width:1440,height:900});
      await button(header(p),"关闭会话 主聊天").click();
      await row(p,"主聊天").waitFor({state:"detached"});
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
      await button(panel(p),"会话记录").click();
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
        await shot(p,prefix+"-780-overflow");
        await button(header(p),"收起左侧栏").click();
        await p.waitForFunction(()=>{
          const strip=document.querySelector(".session-tabs");
          return strip.scrollWidth===strip.clientWidth&&["::before","::after"].every(edge=>getComputedStyle(strip,edge).backgroundImage==="none");
        });
        await shot(p,prefix+"-780-folded");
        await button(header(p),"展开左侧栏").click();
      }
      if(side!=="none"){
        for(const route of ["任务","定时任务","技能","MCP 服务","设备"]){
          if(route==="定时任务") await p.locator(".task-schedules").click();
          else await button(p.locator(".rail"),route).click();
          await p.locator(".content-shell").waitFor();
          await checkAxis(p,prefix+"-"+route);
          if(route==="MCP 服务"){await p.getByRole("dialog",{name:route}).waitFor();await p.keyboard.press("Escape");continue;}
          const owner=["技能","设备"].includes(route)?".context-sidebar":".main-area";
          const heading=p.locator(owner+" .workspace-page-title");
          assert(await heading.innerText()===route && (await heading.boundingBox()).y>=42,"Wrong page heading placement: "+route);
          assert(!await header(p).locator(".workspace-page-header, h1, h2").count(),"Page title leaked into window controls");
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
