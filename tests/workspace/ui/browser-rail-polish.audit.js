// Use the isolated preview. One state per run, one browser for the explicit release group.
const full=process.env.SKIFF_QA_CASE==="all";
const plans=["web","darwin","linux","win32"].flatMap(platform=>["light","dark"].flatMap(theme=>
  (full?["all"]:["chat","tasks","schedules","skills","nodes","mcp",
    ...(platform==="web"?["inline-1024","inline-768","account","count-1","count-2"]:[])])
  .map(scene=>({platform,theme,scene}))));
const cases=require("../../shared/browser.cjs").selectCases(plans,x=>x.platform+"-"+x.theme+"/"+x.scene);
module.exports = async (page) => {
  const url = new URL(page.url());
  const output = process.env.SKIFF_QA_DIR;
  const results = [], errors = [];
  const assert = (condition, message) => { if (!condition) throw Error(message); };
  const button = (scope, name) => scope.getByRole("button", {name, exact: true});
  async function check(p, platform, name, expanded) {
    const g = await p.evaluate(() => {
      const el = s => document.querySelector(s);
      const rect = s => {
        const e = el(s);
        if (!e) return null;
        const r = e.getBoundingClientRect(), c = getComputedStyle(e);
        return {x:r.x,y:r.y,w:r.width,h:r.height,right:r.right,bottom:r.bottom,
          borderRight:c.borderRightWidth,borderLeft:c.borderLeftWidth,borderBottom:c.borderBottomWidth,
          borderTop:c.borderTopWidth,radius:c.borderTopLeftRadius,shadow:c.boxShadow,background:c.backgroundColor,text:e.textContent};
      };
      return {rail:rect(".rail"), brand:rect(".rail-brand"), brandIcon:rect(".rail-brand .app-icon"),
        header:rect(".workspace-titlebar"), leading:rect(".workspace-titlebar-leading"),
        desktopBrand:rect(".workspace-brand"), desktopIcon:rect(".workspace-brand .app-icon"),
        toggle:rect(".anchor-left"), center:rect(".workspace-titlebar-center"),
        sidebar:rect(".context-sidebar"), content:rect(".main-area"),
        controls:rect(".window-controls"), firstNav:rect(".rail-button"), avatar:rect(".account-button"),
        side:el(".workspace-titlebar")?.dataset.controlsSide,
        inset:el(".workspace-titlebar")?.style.getPropertyValue("--titlebar-inset-left"),
        width:innerWidth,height:innerHeight,overflow:document.documentElement.scrollWidth>innerWidth,
        errors:[...document.querySelectorAll(".app-icon")].filter(i=>!i.complete||!i.naturalWidth).length};
    });
    const verify = (ok, detail) => assert(ok, name + ": " + detail + "\n" + JSON.stringify(g));
    const web = platform==="web";
    verify(!g.overflow && !g.errors, "viewport and image");
    verify(g.rail.w===60 && g.rail.bottom===g.height && g.avatar.bottom===g.height-22, "rail geometry");
    verify(g.firstNav.w===40 && g.firstNav.h===40 && g.firstNav.x===10 && g.firstNav.y===(web?27:52), "search target");
    verify(!g.brand && !g.desktopIcon, "duplicated branding");
    if (web) verify(!g.header && g.rail.y===0, "browser titlebar");
    else {
      verify(g.rail.y===44 && g.header.h===44 && g.header.x===0 && g.desktopBrand.text==="PaiCo", "desktop titlebar");
      if (platform==="win32") {
        verify(g.controls?.right===g.width && g.side==="right" && g.inset==="0px", "Windows chrome");
        verify(await p.locator(".window-controls button").count()===3, "three Windows controls");
      } else verify(!g.controls && g.side==="left" && g.inset==="80px" && g.desktopBrand.x>=80,"native controls");
    }
    if(g.sidebar) verify(g.sidebar.x===60 && g.sidebar.w===(g.width<1200?200:264) && g.sidebar.y===(web?16:44) && g.sidebar.radius==="16px" && g.sidebar.shadow==="none" && g.sidebar.borderRight==="0px" && g.sidebar.background!==g.rail.background, "inset list");
    if(name.includes("chat-")) {
      verify(g.content.y===0 && g.content.x===(expanded?g.sidebar?.right:60) && g.content.borderTop==="0px", "chat canvas");
      if(web) verify(g.toggle.x===70 && g.toggle.y===27, "left anchor moved");
    } else verify(!await p.locator(".bot-panel,.anchor-right").count(),"unexpected Pai inspector");
    results.push(name);
  }
  for (const {theme,platform,scene} of cases) {
    const context = await page.context().browser().newContext({viewport:{width:1440,height:900},reducedMotion:"reduce",serviceWorkers:"block"});
    const p = await context.newPage();
    p.setDefaultTimeout(5500);
    p.on("pageerror", e => errors.push(e.message));
    try {
      await p.clock.setFixedTime(new Date("2026-12-07T13:30:00Z"));
      await p.addInitScript(({platform,theme})=>{
        localStorage.setItem("skiff.language","zh");
        localStorage.setItem("skiff.theme",theme);
        if (platform==="web") return;
        const left=platform!=="win32";
        window.skiffDesktop={
          isDesktop:true,hostname:"Fixture",
          windowChrome:{platform,immersive:true,controlsSide:left?"left":"right",titleBarHeight:44,insetLeft:left?80:0,insetRight:0,customWindowControls:!left},
          serverSettings:async()=>({baseUrl:location.origin,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{},
          isWindowMaximized:async()=>false,
        };
      },{platform,theme});
      await p.goto(url.href);
      await p.locator(".sidebar-pai-main").first().waitFor();
      await p.locator(".composer").waitFor();
      async function capture(label, expanded=false) {
        const name=theme+"-"+platform+"-"+label;
        await p.mouse.move(700,65);
        await p.evaluate(()=>document.fonts.ready);
        await check(p,platform,name,expanded);
        const clip=label.startsWith("nodes")?{x:0,y:0,width:324,height:900}:undefined;
        await p.screenshot({path:output+"/"+name+".png",animations:"disabled",clip});
      }
      const nav=label=>button(p.locator(".rail"),label).click();
      if(full || scene==="chat"){
        await capture("chat-expanded",true);
        await button(p.locator(".app-shell"),"收起左侧栏").click();
        await capture("chat-folded");
        await button(p.locator(".app-shell"),"展开左侧栏").click();
      }
      for (const [label,link] of [["tasks","任务"],["schedules","定时任务"],["skills","技能"],["nodes","设备"],["mcp","MCP 服务"]]) {
        if(!full && label!==scene)continue;
        if (label==="schedules"){
          if (!full)await nav("任务");
          await p.locator(".task-schedules").click();
        }else await nav(link);
        await capture(label);
      }
      if (platform==="web" && (full || /^(inline|account|count)/.test(scene))) {
        if(full)await nav("对话");
        await p.locator(".chat-shell .context-sidebar").waitFor();
        for (const width of [1024,768]) {
          if(!full && scene!=="inline-"+width)continue;
          await p.setViewportSize({width,height:900});
          const expand=button(p.locator(".app-shell"),"展开派派详情");
          if (await expand.count()) await expand.click();
          const panel=p.locator(".bot-workspace > .bot-panel");
          await panel.waitFor();
          const bounds=await panel.boundingBox();
          assert(bounds.x>=0&&bounds.x+bounds.width===width-16&&bounds.y>=0&&bounds.y+bounds.height<=900,"Member panel overflow");
          await capture("chat-"+width+"-inline",width>=960);
          await button(p.locator(".app-shell"),"收起派派详情").click();
          await panel.waitFor({state:"detached"});
          await capture("chat-"+width,true);
        }
        if(!full && scene.startsWith("inline"))continue;
        if(full || scene==="account"){
          await p.setViewportSize({width:768,height:900});
          await nav("我的");
          const menu=p.locator('.popover:has(.account-options)');
          await menu.waitFor();
          const bounds=await menu.boundingBox();
          assert(bounds.x>=0&&bounds.y>=0&&bounds.x+bounds.width<=768&&bounds.y+bounds.height<=900,"Account menu overflow");
          await capture("chat-768-account",true);
          await p.keyboard.press("Escape");
          if(!full)continue;
        }
        await p.setViewportSize({width:1440,height:900});
        const frame=async()=>JSON.stringify(await p.locator(".context-sidebar").boundingBox());
        const chat=await frame();
        await button(p.locator(".rail"),"设备").click();
        await p.locator(".device-node-card").first().waitFor();
        const devices=await frame();
        for (const count of [2,1]) {
          if(!full && scene!=="count-"+count)continue;
          await p.evaluate(count=>{
            const data=JSON.parse(localStorage.getItem("skiff.preview.v2"));
            data.bots=["bot-secretary","bot-orange"].slice(0,count).map(id=>data.bots.find(b=>b.bot_id===id));
            data.nodes=["node-mac","node-linux"].slice(0,count).map(id=>data.nodes.find(n=>n.node_id===id));
            data.sessions=data.sessions.filter(s=>s.is_main && data.bots.some(b=>b.bot_id===s.bot_id));
            data.workers=[];
            localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
          },count);
          await p.reload();
          await button(p.locator(".rail"),"对话").click();
          await p.locator(".sidebar-pai-main").first().click();
          assert(await p.locator(".sidebar-pai-main").count()===count && await frame()===chat,"Pai list resized");
          await capture("chat-"+count+"-pai",true);
          await button(p.locator(".rail"),"设备").click();
          await p.locator(".device-node-card").first().click();
          assert(await p.locator(".device-node-card").count()===count && await frame()===devices,"Device list resized");
          await capture("nodes-"+count);
        }
      }
    } finally { await context.close(); }
  }
  assert(errors.length===0,"Page errors: "+errors.join(" | "));
  return results.length+" layouts PASS: "+await page.evaluate(()=>navigator.userAgent);
}
