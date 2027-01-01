// Run against an isolated preview with tests/shared/browser.cjs and real Chrome.
// The desktop window audit also checks the native macOS controls with Electron.
const assert = require("node:assert/strict");
const full=process.env.SKIFF_QA_CASE==="all";
const choices=["web","win32","darwin"].flatMap(platform=>["light","dark"].flatMap(theme=>
  (full?["all"]:["header","account","notifications","short","tasks","devices"]).map(scene=>({platform,theme,scene}))));
const cases=require("../../shared/browser.cjs").selectCases(choices,x=>x.platform+"-"+x.theme+"/"+x.scene);
module.exports = async page => {
  const errors = [], output = process.env.SKIFF_QA_DIR;
  for (const {platform,theme,scene} of cases) {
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
    const centeredPai=async()=>{
      const face=await rect(".pai-motion");
      const chat=await rect(".chat-area");
      const center=web ? chat.x+chat.width/2 : p.viewportSize().width/2;
      assert(Math.abs(face.x+face.width/2-center)<=0.5,name+" Pai center");
      assert(face.y+face.height<=(await rect(".chat-top-boundary")).y);
      assert.equal(face.height,54);
    };
    const shot=async label=>{
      if(!await menu.count())await p.mouse.move(3,120);
      const clip=label==="devices"?{x:0,y:0,width:324,height:845}:undefined;
      await p.screenshot({path:output+"/"+name+"-"+label+".png",animations:"disabled",clip});
    };
    const menu=loc(".popover:has(.account-options),.popover.notification-center");
    const card=loc("dialog.modal[open]");
    const closed=()=>loc("dialog.modal[open],.popover").waitFor({state:"detached"});
    const open=async trigger=>{
      const target=loc(".rail "+trigger);
      const before=await target.boundingBox();
      await target.hover();
      await loc(".rail "+trigger+'[aria-expanded="true"]').waitFor();
      await menu.waitFor();
      await menu.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
      assert.deepEqual(await target.boundingBox(),before);
      assert.equal(await card.count(),0);
      const box=await menu.boundingBox();
      assert(box.x>=before.x+before.width && box.x<=before.x+before.width+12);
      assert(box.y>=0 && box.y+box.height<=p.viewportSize().height);
      await p.mouse.move(box.x-2,before.y+5);
      await p.waitForTimeout(80);
      await p.mouse.move(box.x+30,box.y+18,{steps:8});
      await p.waitForTimeout(320);
      assert(await menu.isVisible());
    };
    const centered=async()=>{
      await card.waitFor();
      await card.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
      const b=await card.boundingBox(),v=p.viewportSize();
      assert.equal(await menu.count(),0);
      assert(b.width<v.width && b.height<v.height && Math.abs(2*b.x+b.width-v.width)<2 && Math.abs(2*b.y+b.height-v.height)<2);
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
      const canvas=theme==="light"?"rgb(255, 255, 255)":"rgb(8, 9, 10)";
      const pane=theme==="light"?"rgb(248, 249, 251)":"rgb(16, 17, 20)";
      const selection=theme==="light"?"rgb(238, 240, 244)":"rgb(29, 32, 38)";
      const checkSelection=async selector=>{
        assert.deepEqual(await loc(selector).evaluate(async el=>{
          await Promise.allSettled(el.getAnimations({subtree:true}).filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished));
          const css=getComputedStyle(el);
          const title=getComputedStyle(el.querySelector(".session-name, .node-card-heading strong, .list-row-text strong"));
          return [css.backgroundColor,css.borderRadius,css.borderWidth,css.boxShadow,title.fontWeight];
        }),[selection,"7px","0px","none","600"],name+" "+selector);
      };
      const checkPlane=async (selector,fill=canvas)=>{
        assert.deepEqual(await loc(selector).evaluate(async el=>{
          await Promise.allSettled(el.getAnimations({subtree:true}).filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished));
          const css=getComputedStyle(el);
          return [css.backgroundColor,css.borderWidth,css.boxShadow,css.backdropFilter,css.backgroundImage];
        }),[fill,"0px","none","none","none"],name+" "+selector);
      };
      const content=async()=>{
        if(full || scene==="tasks"){
          await loc(".rail").getByRole("button",{name:theme==="dark"?"Tasks":"任务",exact:true}).click();
          await loc(".workspace-tasks .structured-task-link").first().click();
          await checkPlane(".app-shell > .tasks-page",pane);
          await checkPlane(".main-area > .task-detail");
          await shot("task-detail");
        }
        if(full || scene==="devices"){
          await loc(".rail").getByRole("button",{name:theme==="dark"?"Devices":"设备",exact:true}).click();
          await loc(".device-node-card").first().click();
          await checkPlane(".app-shell > .device-sidebar",pane);
          await checkSelection(".device-row.selected");
          assert.equal(await loc(".bot-panel").count(),0);
          await shot("devices");
          await loc(".rail").getByRole("button",{name:theme==="dark"?"Chats":"对话",exact:true}).click();
          await loc(".sidebar-pai-main").first().click();
          await checkSelection(".sidebar-pai-main.selected");
        }
      };
      if(scene==="tasks" || scene==="devices"){await content();continue;}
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
      for(const selector of [".rail",".main-area",".bot-workspace > .bot-panel"]) await checkPlane(selector);
      await checkPlane(".app-shell > .context-sidebar",pane);
      assert.deepEqual(await loc(".bot-workspace > .bot-panel").evaluate(el=>{
        const line=getComputedStyle(el,"::before");
        return [line.width,line.top,line.bottom,line.backgroundColor];
      }),["1px","10px","4px",theme==="light"?"rgb(232, 235, 239)":"rgb(32, 35, 41)"]);
      assert.equal(await loc(".composer").evaluate(el=>getComputedStyle(el).boxShadow),"none");
      assert.equal((await rect(".chat-area")).y,0);
      await centeredPai();
      assert.equal((await rect(".rail")).width,60);
      const axis=await p.evaluate(()=>{
        const mid=el=>{const r=el.getBoundingClientRect();return r.y+r.height/2;};
        return {
          titles:[...document.querySelectorAll(".search-rail-button,.chat-sidebar .sidebar-head")].map(mid),
          chrome:[...document.querySelectorAll(".workspace-titlebar button")].map(mid),
          buttons:[...document.querySelectorAll(".rail-button")].map(el=>[el.offsetWidth,el.offsetHeight,mid(el)]),
        };
      });
      const y=web?47:72;
      assert.deepEqual(axis.titles,[y,y]);
      assert.equal(axis.chrome.length,web?0:platform==="darwin"?3:6);
      assert.deepEqual(axis.chrome,axis.chrome.map(()=>22));
      assert.deepEqual(axis.buttons,axis.buttons.map((_,i)=>[40,40,y+i*50]));
      assert.equal(await loc(".session-tabs .session-tab-close,.workspace-titlebar .session-tabs,.bot-panel .panel-close").count(),0);
      const active=loc(".bot-workspace");
      const selected=await active.getAttribute("data-session-id");
      assert(selected);
      if(full || scene==="header")await shot("open");
      await checkSelection(".sidebar-session-row.selected");
      const other=loc(".sidebar-session-row:not(.selected)").first();
      await other.hover();
      await other.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
      assert(![selection,"rgba(0, 0, 0, 0)"].includes(await other.evaluate(el=>getComputedStyle(el).backgroundColor)));
      assert(await other.evaluate(el=>{
        const title=el.querySelector(".session-name");
        const more=el.parentElement.querySelector(".session-more");
        const r=more.getBoundingClientRect();
        return title.scrollWidth>title.clientWidth && getComputedStyle(title).textOverflow==="ellipsis" &&
          el.title===title.innerText && r.width>=28 && r.height>=28 && more.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
      }),name+" truncated topic and accessible menu");
      await p.keyboard.press("Tab");
      await other.focus();
      assert(await other.evaluate(el=>el.matches(":focus-visible") && getComputedStyle(el).outlineStyle!=="none"));
      for(const side of ["right","left"]) {
        const toggle=loc(".anchor-"+side);
        const before=await toggle.boundingBox();
        await toggle.click();
        assert.deepEqual(await toggle.boundingBox(),before,"folded "+side+" anchor moved");
        await centeredPai();
      }
      assert.equal(await loc(".bot-workspace > .bot-panel").count(),0);
      if(full || scene==="header")await shot("folded");
      if(scene==="header")continue;
      const scroll=loc(".chat-scroll");
      await scroll.hover();
      await p.mouse.wheel(0,-400);
      await p.waitForFunction(()=>{
        const el=document.querySelector(".chat-scroll");
        return el.scrollTop>0 && el.scrollHeight-el.scrollTop-el.clientHeight>100;
      });
      const top=await scroll.evaluate(el=>el.scrollTop);
      if(full || scene==="account"){
        await open(".account-button");
        await shot("account");
        await p.mouse.move(420,130);
        await closed();
        await open(".notification-trigger");
        await open(".account-button");
        await p.mouse.click(p.viewportSize().width-10,140);
        await closed();
        const account=loc(".account-button");
        await account.focus();
        await p.keyboard.press("Enter");
        await loc(".account-options button").first().waitFor();
        assert(await loc(".account-options button").first().evaluate(b=>document.activeElement===b));
        await p.keyboard.press("Escape");
        await closed();
        assert(await account.evaluate(b=>document.activeElement===b));
        await open(".account-button");
        await loc(".account-options button").nth(1).click();
        await centered();
        await shot("settings");
        await p.keyboard.press("Escape");
        await closed();
      }
      if(full || scene==="notifications"){
        await open(".notification-trigger");
        await shot("notifications");
        await menu.locator(".notification-item").last().click();
        await centered();
        assert.equal(await card.locator(".notification-actions button").count(),2);
        await shot("failure");
        await p.keyboard.press("Escape");
        await closed();
      }
      assert.equal(await active.getAttribute("data-session-id"),selected);
      assert.equal(await loc(".composer textarea").inputValue(),"draft "+name);
      assert.equal(await scroll.evaluate(el=>el.scrollTop),top);
      assert.equal(await loc('.panel-anchor[aria-expanded="false"]').count(),2);
      if(scene==="account" || scene==="notifications")continue;
      await loc(".anchor-left").click();
      if(full || scene==="short"){
        await p.setViewportSize({width:844,height:265});
        await open(".account-button");
        await loc(".account-options button").nth(1).click();
        await centered();
        await shot("short");
        await p.keyboard.press("Escape");
        await closed();
        await p.setViewportSize({width:700,height:680});
        await loc(".mobile-list-button").waitFor();
        assert.equal(await loc(".workspace-titlebar").count(),web?0:1);
        await shot("compact");
        await p.setViewportSize({width:1380,height:845});
      }
      if(full)await content();
    } finally { await context.close(); }
  }
  assert.deepEqual(errors,[]);
  return "PASS "+process.env.SKIFF_QA_CASE;
};
