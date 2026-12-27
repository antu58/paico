// Run against an isolated preview with tests/shared/browser.cjs and real Chrome.
// The desktop window audit also checks the native macOS controls with Electron.
const assert = require("node:assert/strict");
module.exports = async page => {
  const errors = [], output = process.env.SKIFF_QA_DIR;
  for (const platform of ["web","win32","darwin"]) for (const theme of ["light","dark"]) {
    const web=platform==="web", reduce=theme==="dark";
    const name=platform+"-"+theme;
    const context=await page.context().browser().newContext({
      viewport:{width:1380,height:845}, reducedMotion:reduce?"reduce":"no-preference", serviceWorkers:"block",
    });
    const p=await context.newPage();
    p.setDefaultTimeout(6500);
    p.on("pageerror",e=>errors.push(name+": "+e.message));
    const loc=s=>p.locator(s);
    const rect=s=>loc(s).boundingBox();
    const shot=async label=>{
      await p.mouse.move(3,120);
      await p.screenshot({path:output+"/"+name+"-"+label+".png",animations:"disabled"});
    };
    const layer=loc(".rail-layer[open]"), list=layer.locator(".rail-list");
    const closed=async()=>layer.waitFor({state:"detached"});
    const lift=async()=>{
      await layer.locator(".rail-detail").waitFor();
      const durations=await list.evaluate(async el=>{
        const animations=el.getAnimations();
        await Promise.all(animations.map(a=>a.finished));
        return animations.map(a=>a.effect.getTiming().duration);
      });
      assert.deepEqual(durations,reduce?[]:[565]);
      const box=await list.boundingBox();
      assert.equal(box.x,web?48:56);
      assert.equal(box.y,(await rect(".rail-detail")).y);
      await p.mouse.click(p.viewportSize().width-10,140);
      assert(await layer.isVisible(),"detail closed on backdrop");
    };
    const open=async trigger=>{
      const target=loc(".rail "+trigger);
      const before=await target.boundingBox();
      await target.click();
      assert.deepEqual(await rect(".rail-close"),before,"close target moved");
      const box=await list.boundingBox();
      assert.equal(box.x,84);
      assert.equal(box.y+box.height,await p.evaluate(()=>innerHeight-20));
      assert(await loc(".rail").isHidden());
      assert(await list.locator("button").first().evaluate(el=>parseFloat(getComputedStyle(el).fontSize)>=16));
    };
    try {
      await p.addInitScript(({platform,theme})=>{
        localStorage.setItem("skiff.language",theme==="dark"?"en":"zh");
        localStorage.setItem("skiff.theme",theme);
        if(platform==="web")return;
        const left=platform==="darwin";
        window.skiffDesktop={isDesktop:true,hostname:"Fixture",
          windowChrome:{platform,immersive:true,titleBarHeight:44,controlsSide:left?"left":"right",insetLeft:left?80:0,insetRight:0,customWindowControls:!left},
          serverSettings:async()=>({baseUrl:location.origin,clientId:"skiff-local-cli",proxyMode:"direct",proxyUrl:""}),
          runnerStatus:async()=>({running:false,configured:false}),setTitleBarTheme:async()=>{}};
      },{platform,theme});
      await p.goto(page.url());
      await loc(".sidebar-session-row").first().waitFor();
      await p.evaluate(()=>{
        const data=JSON.parse(localStorage.getItem("skiff.preview.v2"));
        const date=new Date().toISOString();
        data.notifications=[{id:"failure",kind:"bot.delete",status:"pending",title:"删除派派失败",title_en:"Could not delete Pai",
          message:"仍有任务在执行。",message_en:"Tasks are running.",resource_type:"bot",resource_id:"bot-orange",
          resource_name:"Dev Pai",error_code:"ACTIVE_WORKERS_EXIST",retry_action:"bot.delete",attempts:1,created_at:date,updated_at:date}];
        data.sessions=Array.from({length:5},(_,i)=>({
          session_id:"title-"+i,bot_id:"bot-orange",title:"检查长标题与多话题布局".repeat(3)+i,
          updated_at:date,last_message_at:date,last_message_preview:"OK",status:"idle",has_unread:false,unread_count:0,
          messages:Array.from({length:24},(_,n)=>({message_id:"m-"+i+"-"+n,role:n%2?"user":"assistant",content:"Message "+n,created_at:date})),
        }));
        localStorage.setItem("skiff.preview.v2",JSON.stringify(data));
      });
      await p.reload();
      await loc(".sidebar-session-row").last().click();
      await loc(".composer textarea").fill("draft "+name);
      if(web) await loc(".anchor-right").click();
      await loc(".bot-workspace > .bot-panel").waitFor();
      assert.equal((await rect(".chat-area")).y,0);
      assert.equal((await rect(".rail")).width,60);
      const axis=await p.evaluate(()=>{
        const mid=el=>{const r=el.getBoundingClientRect();return r.y+r.height/2;};
        return {
          titles:[...document.querySelectorAll(".search-rail-button,.chat-sidebar .sidebar-head,.bot-panel .tabs")].map(mid),
          chrome:[...document.querySelectorAll(".workspace-titlebar button")].map(mid),
          buttons:[...document.querySelectorAll(".rail-button")].map(el=>[el.offsetWidth,el.offsetHeight,mid(el)]),
        };
      });
      const y=web?47:72;
      assert.deepEqual(axis.titles,[y,y,y]);
      assert.equal(axis.chrome.length,web?0:platform==="darwin"?3:6);
      assert.deepEqual(axis.chrome,axis.chrome.map(()=>22));
      assert.deepEqual(axis.buttons,axis.buttons.map((_,i)=>[40,40,y+i*50]));
      assert.equal(await loc(".session-tabs .session-tab-close,.workspace-titlebar .session-tabs,.bot-panel .panel-close").count(),0);
      const active=loc('.session-tabs [aria-selected="true"]');
      const selected=await active.getAttribute("aria-label");
      await shot("open");
      for(const side of ["right","left"]) {
        const toggle=loc(".anchor-"+side);
        const before=await toggle.boundingBox();
        await toggle.click();
        assert.deepEqual(await toggle.boundingBox(),before,"folded "+side+" anchor moved");
      }
      await shot("folded");
      const scroll=loc(".chat-scroll");
      const top=await scroll.evaluate(el=>{el.scrollTop=85;return el.scrollTop;});
      assert(top>0);
      await open(".account-button");
      await shot("account");
      await p.mouse.click(p.viewportSize().width-10,140);
      await closed();
      await open(".account-button");
      await list.locator("button").first().click();
      await lift();
      await list.locator("button").nth(1).click();
      assert.equal(await list.evaluate(el=>el.getAnimations().filter(a=>a.playState==="running").length),0);
      await shot("settings");
      await layer.locator(".rail-back").click();
      await closed();
      await open(".notification-trigger");
      await shot("notifications");
      await list.locator("button").last().click();
      await lift();
      assert.equal(await loc(".rail-detail .notification-actions button").count(),2);
      await shot("failure");
      await p.keyboard.press("Escape");
      await closed();
      assert.equal(await active.getAttribute("aria-label"),selected);
      assert.equal(await loc(".composer textarea").inputValue(),"draft "+name);
      assert.equal(await scroll.evaluate(el=>el.scrollTop),top);
      assert.equal(await loc('.panel-anchor[aria-expanded="false"]').count(),2);
      await loc(".anchor-left").click();
      await p.setViewportSize({width:844,height:265});
      await open(".account-button");
      await list.locator("button").nth(1).click();
      await lift();
      await shot("short");
      await p.keyboard.press("Escape");
      await closed();
      await p.setViewportSize({width:700,height:680});
      await loc(".mobile-list-button").waitFor();
      assert.equal(await loc(".workspace-titlebar").count(),web?0:1);
      await shot("compact");
    } finally { await context.close(); }
  }
  assert.deepEqual(errors,[]);
  return "PASS Web, Windows and macOS layouts, both themes, reduced motion, topic, draft, panel and scroll restoration";
};
