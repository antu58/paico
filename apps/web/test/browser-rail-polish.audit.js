// Isolated, production preview in real Headless Chrome:
// VITE_MODE=preview npm run build && npm run preview -- --port 43547
// mkdir -p /tmp/skiff-web-rail-polish-qa
// playwright-cli -s=skiff-rail-polish open http://127.0.0.1:43547 --browser chrome
// playwright-cli -s=skiff-rail-polish run-code --filename test/browser-rail-polish.audit.js
// Open /?baseline=1 against the pre-change build to save side-by-side reference shots.
async (page) => {
  const url = new URL(page.url()), baseline = url.searchParams.has("baseline");
  url.searchParams.delete("baseline");
  const output = "/tmp/skiff-web-rail-polish-qa" + (baseline ? "/baseline" : "");
  const results = [], errors = [];
  const assert = (condition, message) => { if (!condition) throw Error(message); };
  const button = (scope, name) => scope.getByRole("button", {name, exact: true});
  const close = (a, b) => Math.abs(a - b) < .5;
  async function check(p, platform, name, expanded) {
    const g = await p.evaluate(() => {
      const el = s => document.querySelector(s);
      const rect = s => {
        const e = el(s);
        if (!e) return null;
        const r = e.getBoundingClientRect(), c = getComputedStyle(e);
        return {x:r.x,y:r.y,w:r.width,h:r.height,right:r.right,bottom:r.bottom,
          borderRight:c.borderRightWidth,borderLeft:c.borderLeftWidth,borderBottom:c.borderBottomWidth,
          borderTop:c.borderTopWidth,radius:c.borderTopLeftRadius,shadow:c.boxShadow,text:e.textContent};
      };
      return {rail:rect(".rail"), brand:rect(".rail-brand"), brandIcon:rect(".rail-brand .app-icon"),
        header:rect(".workspace-titlebar"), leading:rect(".workspace-titlebar-leading"),
        desktopBrand:rect(".workspace-brand"), desktopIcon:rect(".workspace-brand .app-icon"),
        toggle:rect(".workspace-titlebar-leading .icon-button"), center:rect(".workspace-titlebar-center"),
        sidebar:rect(".context-sidebar"), content:rect(".main-area"),
        controls:rect(".window-controls"), firstNav:rect(".rail-button"), avatar:rect(".account-button"),
        side:el(".workspace-titlebar")?.dataset.controlsSide,
        inset:el(".workspace-titlebar")?.style.getPropertyValue("--titlebar-inset-left"),
        width:innerWidth,height:innerHeight,overflow:document.documentElement.scrollWidth>innerWidth,
        errors:[...document.querySelectorAll(".app-icon")].filter(i=>!i.complete||!i.naturalWidth).length};
    });
    const verify = (ok, detail) => assert(ok, name + ": " + detail + "\n" + JSON.stringify(g));
    verify(g.rail.w===48&&g.rail.bottom===g.height&&g.firstNav.y===50&&g.avatar.bottom===g.height-8, "rail geometry");
    verify((!g.header||g.header.h===42)&&!g.overflow&&g.errors===0, "titlebar height, viewport and image");
    if (!baseline) {
      if (platform==="web") {
        verify(g.rail.y===0&&/ 1px 0px 0px 0px$/.test(g.rail.shadow), "1px rail divider must run to top");
        verify(!g.desktopBrand&&g.brand.text===""&&g.brand.y===0&&g.brand.h===42&&g.brand.w===48, "icon-only brand region");
        verify(g.brandIcon.w>=24&&g.brandIcon.w<=28&&g.brandIcon.w===g.brandIcon.h&&close(g.brandIcon.x+g.brandIcon.w/2,24)&&close(g.brandIcon.y+g.brandIcon.h/2,21), "centered logo");
        if (name.includes("chat-")) {
          verify(g.header.x===48&&g.header.y===0, "Chat titlebar starts beside the rail");
          if (expanded) verify(g.leading.borderRight==="1px"&&g.leading.right===g.sidebar.right&&g.toggle.right<=g.sidebar.right-8, "Bot sidebar/titlebar edges");
          else {
            verify(g.leading.borderRight==="0px"&&g.toggle.x===56, "collapsed toggle near rail with no floating divider");
            verify(g.content.x===48&&g.content.y===42&&g.content.radius==="9px"&&g.content.borderTop==="1px"&&g.center.borderBottom==="0px", "rounded top-left edge");
          }
        } else {
          verify(!g.header&&g.content.y===0&&g.content.radius==="0px"&&g.content.borderTop==="0px", "non-chat content starts at the viewport top without rounded edge");
          const surface=g.sidebar||g.content;
          verify(surface.x===48&&surface.y===0&&surface.radius==="0px"&&surface.borderLeft==="0px"&&surface.borderTop==="0px", "no extra seam next to rail");
        }
      } else {
        verify(g.rail.y===42&&g.header.x===0&&!g.brand&&g.desktopBrand.text==="派派协作"&&g.leading.borderBottom==="0px", "desktop titlebar structure");
        if (expanded) verify(g.leading.borderRight==="1px"&&g.leading.right===g.sidebar.right&&g.leading.w===48+g.sidebar.w, "desktop sidebar alignment");
        else verify(g.content.y===42&&g.content.radius==="9px"&&g.content.borderTop==="1px"&&g.leading.borderRight==="0px", "desktop rounded content edge");
        if (platform==="win32") {
          verify(!!g.desktopIcon&&g.desktopIcon.w===20&&g.desktopIcon.h===20&&g.controls&&g.controls.right===g.width-10&&g.side==="right"&&g.inset==="0px", "Windows brand and custom controls");
          verify(await p.locator(".window-controls button").count()===3, "three Windows controls");
        } else {
          verify(!g.desktopIcon&&!g.controls&&g.side==="left"&&g.inset==="80px"&&g.desktopBrand.x>=80, "native left controls inset");
        }
      }
    }
    results.push(name + ": " + JSON.stringify(g));
  }
  for (const theme of ["dark","light"]) for (const platform of ["web","darwin","linux","win32"]) {
    const context = await page.context().browser().newContext({viewport:{width:1440,height:900},reducedMotion:"reduce",serviceWorkers:"block"});
    const p = await context.newPage();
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
          windowChrome:{platform,immersive:true,controlsSide:left?"left":"right",titleBarHeight:42,insetLeft:left?80:0,insetRight:0,customWindowControls:!left},
          serverSettings:async()=>({baseUrl:location.origin,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{},
          isWindowMaximized:async()=>false,
        };
      },{platform,theme});
      await p.goto(url.href);
      await button(p.locator(".workspace-titlebar"),"新建会话").click();
      await p.locator(".composer").waitFor();
      await p.evaluate(()=>{
        const data=JSON.parse(localStorage.getItem("skiff.preview.v2")), stamp=new Date().toISOString();
        data.workers=[];
        data.sessions=["项目计划","接口联调"].map((title,i)=>({
          session_id:"rail-polish-"+i,bot_id:"bot-secretary",title,updated_at:stamp,last_message_at:stamp,last_message_preview:"进度已同步。",
          status:"idle",has_unread:false,needs_you:false,unread_count:0,
          messages:[{message_id:"u"+i,role:"user",content:"请同步"+title+"的进度。",created_at:stamp},{message_id:"a"+i,role:"assistant",content:"进度已同步。",created_at:stamp}]
        }));
        localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
      });
      await p.reload();
      await p.locator('.session-row[title="接口联调"]').click();
      await p.locator('.session-row[title="项目计划"]').click();
      await p.locator(".composer").waitFor();
      async function capture(label, expanded=false) {
        const name=theme+"-"+platform+"-"+label;
        await p.mouse.move(700,65);
        await p.evaluate(()=>document.fonts.ready);
        await check(p,platform,name,expanded);
        await p.screenshot({path:output+"/"+name+".png",animations:"disabled"});
      }
      await capture("chat-expanded",true);
      await button(p.locator(".workspace-titlebar"),"收起左侧栏").click();
      await capture("chat-folded");
      await button(p.locator(".workspace-titlebar"),"展开左侧栏").click();
      for (const [label, nav] of [["projects","项目"],["schedules","定时任务"],
        ...(platform==="web"&&!baseline?[["skills","技能"],["nodes","设备"]]:[])]) {
        await button(p.locator(".rail"),nav).click();
        await capture(label);
      }
      if (platform==="web"&&!baseline) {
        await button(p.locator(".rail"),"派派协作").click();
        await p.locator(".chat-shell .context-sidebar").waitFor();
        for (const width of [1024,768]) {
          await p.setViewportSize({width,height:900});
          const expand=button(p.locator(".workspace-titlebar"),"展开派派详情");
          if (await expand.count()) await expand.click();
          const drawer=p.locator("dialog.drawer-right[open]");
          await drawer.waitFor();
          const bounds=await drawer.boundingBox();
          assert(bounds.x>=0&&bounds.x+bounds.width<=width&&bounds.y>=0&&bounds.y+bounds.height<=900,"Member drawer overflow");
          await capture("chat-"+width+"-drawer",true);
          await button(drawer,"折叠派派详情").click();
          await drawer.waitFor({state:"detached"});
          await capture("chat-"+width,true);
        }
        await button(p.locator(".rail"),"用户菜单").click();
        const menu=p.locator('.popover[aria-label="用户菜单"]');
        await menu.waitFor();
        const bounds=await menu.boundingBox();
        assert(bounds.x>=0&&bounds.y>=0&&bounds.x+bounds.width<=768&&bounds.y+bounds.height<=900,"Account menu overflow");
        await capture("chat-768-account",true);
        await p.keyboard.press("Escape");
      }
    } finally { await context.close(); }
  }
  assert(errors.length===0,"Page errors: "+errors.join(" | "));
  return results.join("\n")+"\nPASS: "+await page.evaluate(()=>navigator.userAgent);
}
