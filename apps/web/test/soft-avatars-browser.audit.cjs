// Build: VITE_MODE=preview VITE_BASE_PATH=/skiff/ npm run build
// Serve: VITE_BASE_PATH=/skiff/ npm run preview -- --port 49288
// Run with NODE_PATH resolving Playwright. Every Chrome context is isolated.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49288/skiff/";
const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-flat-avatars-qa";
mkdirSync(out, {recursive:true});

async function checkAvatarFrames(page, selector, theme, circle = false) {
  await page.waitForFunction(selector => {
    const imgs = [...document.querySelectorAll(selector + " img")];
    return imgs.length && imgs.every(img => img.complete && img.naturalWidth > 0);
  }, selector);
  assert.ok(await page.locator(selector).evaluateAll((avatars, {theme, circle}) => avatars.length && avatars.every(el => {
    const s = getComputedStyle(el), r = el.getBoundingClientRect(), image = el.querySelector("img");
    const color = circle ? (theme === "light" ? "rgb(241, 242, 246)" : "rgb(30, 33, 42)") : "rgba(0, 0, 0, 0)";
    const retired = ["mascot:scallop","mascot:shroom","mascot:flutter","mascot:wisp","mascot:seraph"].includes(el.dataset.avatarId);
    const scale = circle ? 0.86 : retired ? 1 : 1.18;
    const inner = image.getBoundingClientRect();
    return Math.abs(r.width-r.height)<1 && s.padding==="0px" && s.borderWidth==="0px" &&
      s.backgroundColor===color && s.borderRadius===(circle ? "50%" : "0px") && s.overflow==="visible" &&
      Math.abs(inner.width-r.width*scale)<1 && Math.abs(inner.height-r.height*scale)<1 &&
      Math.abs(inner.x-r.x-(r.width-inner.width)/2)<1 && Math.abs(inner.y-r.y-(r.height-inner.height)/2)<1 &&
      getComputedStyle(image).objectFit==="contain" && image.src.includes("/flat-avatars/") && !el.querySelector("canvas");
  }), {theme, circle}), selector + " must use " + (circle ? "a borderless circle" : "transparent artwork") + " in " + theme);
}

async function run() {
  const browser = await chromium.launch({executablePath:process.env.CHROME_PATH || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true,args:["--enable-unsafe-swiftshader"]});
  const results=[], errors=[];
  async function context(theme, width, state, noGpu=false, reducedMotion="no-preference") {
    const c=await browser.newContext({viewport:{width,height:width<768?844:900},colorScheme:theme,locale:"zh-CN",reducedMotion});
    await c.addInitScript(({theme,state,noGpu})=>{
      localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language","zh");
      if(state&&!sessionStorage.getItem("avatar-qa-seeded")){
        localStorage.setItem("skiff.preview.v2",JSON.stringify(state));sessionStorage.setItem("avatar-qa-seeded","1");
      }
      window.avatarGLCalls=0;
      const get=HTMLCanvasElement.prototype.getContext;
      HTMLCanvasElement.prototype.getContext=function(type,...args){
        if(type==="webgl"||type==="experimental-webgl"){
          window.avatarGLCalls++;
          if(noGpu) return null;
          const gl=get.call(this,type,...args);window.avatarGL=gl;return gl;
        }
        return get.call(this,type,...args);
      };
    },{theme,state,noGpu});
    const page=await c.newPage();
    page.setDefaultTimeout(15000);
    page.on("pageerror",e=>errors.push(e.message));
    page.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
    await page.goto(url);
    await page.locator("[data-auth-state=signed-in]").waitFor();
    return {c,page};
  }
  const shot=async(page,name)=>{
    if (!name.includes("idea") && !name.includes("complete")) await page.evaluate(async()=>{
      await document.fonts.ready;
      await Promise.allSettled(document.getAnimations().filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished));
    });
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),name+" overflow");
    await page.screenshot({path:join(out,name+".png")});
  };
  const glCalls=page=>page.evaluate(()=>window.avatarGLCalls);
  try {
    const boot=await context("dark",1440,null,true,"reduce");
    await boot.page.getByRole("button",{name:"新建会话",exact:true}).first().click();
    await boot.page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    const initial=await boot.page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
    await boot.c.close();
    const stamp=new Date().toISOString();
    const session={session_id:"qa-avatar",bot_id:"bot-secretary",title:"头像验收",updated_at:stamp,last_message_at:stamp,last_message_preview:"静态历史",
      status:"idle",active_turn_id:null,needs_you:false,has_unread:false,unread_count:0,chat_engine:"codex",
      messages:[{message_id:"qa-user",role:"user",content:"请梳理一下需求。",created_at:stamp},
        {message_id:"qa-reply",role:"assistant",content:"已经整理好，接下来逐项核对。",created_at:stamp}]};
    const state={...initial,sessions:[session],workers:[],items:[],collaborations:[],schedules:[],notifications:[],activities:[]};
    const ids = {"bot-secretary":"ella", "bot-orange":"cloudlet", "bot-research":"scallop", "bot-server":"wisp", "bot-web-manager":"crescent", "bot-notes-manager":"snowpuff"};
    state.bots=state.bots.map(b=>ids[b.bot_id]?{...b,avatar:"mascot:"+ids[b.bot_id]}:b);
    for(const theme of ["dark","light"]){
      const {c,page}=await context(theme,1440,state);
      try {
        await page.locator(".bot-workspace[data-session-id=qa-avatar]").waitFor();
        await checkAvatarFrames(page,".sidebar-member-row .avatar",theme);
        assert.equal(await page.locator(".sidebar-member-row .avatar[data-avatar-id=\"mascot:ella\"]").count(),1);
        const secretary = page.locator(".sidebar-pai-main").first();
        await secretary.click();
        assert.equal(await secretary.getAttribute("role"),"heading");
        assert.equal(await page.locator(".sidebar-session-row.selected").count(),1);
        await checkAvatarFrames(page,".assistant-message > .avatar",theme,true);
        await shot(page,theme+"-member-list");
        await page.getByRole("button",{name:"展开派派详情",exact:true}).click();
        await page.getByRole("button",{name:"信息",exact:true}).click();
        await checkAvatarFrames(page,".member-avatar-field .avatar",theme,true);
        await shot(page,theme+"-member-info");
        await page.getByRole("button",{name:"更换头像",exact:true}).click();
        const picker=page.locator("dialog[open] .avatar-picker");
        assert.equal(await picker.locator("button").count(),27);
        assert.equal(await picker.locator('[data-avatar-id="mascot:ella"]').count(),1);
        await checkAvatarFrames(page,".avatar-picker .avatar",theme,true);
        assert.equal(await picker.locator("button[aria-pressed=true] .avatar-choice-check").count(),1);
        assert.equal(await picker.locator("button[aria-pressed=true]").evaluate(el=>getComputedStyle(el).borderWidth),"0px");
        await shot(page,theme+"-ella-picker-27");
        await picker.locator("button").filter({has:page.locator('[data-avatar-id="mascot:design"]')}).click();
        await picker.waitFor({state:"detached"});
        assert.equal(await page.locator(".member-avatar-field .avatar").getAttribute("data-avatar-id"),"mascot:design");
        await page.getByRole("button",{name:"更换头像",exact:true}).click();
        await picker.locator("button").filter({has:page.locator('[data-avatar-id="mascot:ella"]')}).click();
        await picker.waitFor({state:"detached"});
        assert.equal(await page.locator(".member-avatar-field .avatar").getAttribute("data-avatar-id"),"mascot:ella");
        await page.locator("dialog.web-member-drawer[open]").getByRole("button",{name:"折叠派派详情",exact:true}).click();
        await page.locator(".sidebar-pai-main").nth(1).click();
        await page.getByRole("button",{name:"展开派派详情",exact:true}).click();
        await page.getByRole("button",{name:"信息",exact:true}).click();
        await page.getByRole("button",{name:"更换头像",exact:true}).click();
        assert.deepEqual(await picker.locator("section").evaluateAll(groups => groups.map(g=>g.querySelectorAll("button").length)),[7,19]);
        assert.equal(await picker.locator('[data-avatar-id="mascot:scallop"]').count(),0);
        assert.equal(await picker.locator('[data-avatar-id="mascot:ella"]').count(),0);
        await checkAvatarFrames(page,".avatar-picker .avatar",theme,true);
        await shot(page,theme+"-ordinary-picker-26");
        await page.locator("dialog[open]").last().getByRole("button",{name:"关闭",exact:true}).click();
        await page.locator("dialog.web-member-drawer[open]").getByRole("button",{name:"折叠派派详情",exact:true}).click();
        await page.locator(".rail-button").filter({has:page.locator("svg.lucide-folder")}).click();
        await checkAvatarFrames(page,".project-avatars .avatar",theme);
        await shot(page,theme+"-project-stacks");
        await page.evaluate(async()=>{await navigator.serviceWorker.ready;});
        const cached=await page.evaluate(async()=>{
          const cache=await caches.open((await caches.keys()).find(key=>key.startsWith("skiff-shell-v")));return (await cache.keys()).filter(r=>r.url.includes("/flat-avatars/")&&/\.(png|svg)$/.test(r.url)).length;
        });
        assert.equal(cached,64);
        await c.setOffline(true);
        await page.evaluate(async()=>{const img=new Image();img.src=new URL("flat-avatars/png-512/24-panda.png",location.href).href;await img.decode();});
        await c.setOffline(false);
        assert.equal(await glCalls(page),0);
        results.push({theme,contextCalls:0,ellaPickerCount:27,ordinaryPickerCount:26,cached});
      } finally {await c.close();}
      if (process.argv.includes("--with-download-preview")) {
        const download=await browser.newContext({viewport:{width:1440,height:1000}, colorScheme:theme, locale:"zh-CN"});
        try {
          const page=await download.newPage();
          await page.goto(new URL("download/",url).href);
          const ella=page.locator('#heroSidebar img[src*="00-ella.svg"]');
          await ella.waitFor();
          await ella.evaluate(img=>img.decode());
          assert.ok(await ella.evaluate(img=>getComputedStyle(img).objectFit==="contain" && getComputedStyle(img.parentElement).backgroundColor==="rgba(0, 0, 0, 0)"));
          await shot(page,theme+"-download-hero");
        } finally {await download.close();}
      }
      const mobile=await context(theme,390,state);
      try {
        await mobile.page.locator(".compact-chat-heading .chat-heading strong").waitFor();
        assert.equal(await mobile.page.locator(".compact-chat-heading :is(.avatar,.status-dot)").count(),0);
        await checkAvatarFrames(mobile.page,".assistant-message > .avatar",theme,true);
        await shot(mobile.page,theme+"-mobile-header");
        assert.equal(await glCalls(mobile.page),0);
      } finally {await mobile.c.close();}
    }
    assert.deepEqual(errors,[]);
    writeFileSync(join(out,"results.json"),JSON.stringify({results,errors},null,2));
    console.log(JSON.stringify({results,errors},null,2));
  } finally {await browser.close();}
}
// Run the same built renderer directly through the production Electron loopback
// server (no SKIFF_WEB_URL override): build once with VITE_MODE=preview and
// VITE_BASE_PATH=/, then SKIFF_QA_SURFACE=electron node this script.
async function electronFlow(){
  const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../desktop/test/auth-session-harness.cjs");
  const profile=resolveDesktopTestUserData();
  let app;
  try{
    const env={...process.env,SKIFF_GATEWAY_URL:"http://127.0.0.1:9",SKIFF_RUNNER_BINARY:join(profile.userData,"nonexistent-runner")};
    delete env.SKIFF_WEB_URL;
    app=await _electron.launch({executablePath:require("../../desktop/node_modules/electron"),args:[resolve(__dirname,"../../desktop"),"--user-data-dir="+profile.userData],env,timeout:30000});
    await assertDesktopUserData(app,profile.userData);
    const p=await app.firstWindow(), errors=[];
    p.on("pageerror",e=>errors.push(e.message));
    p.on("console",m=>{if(m.type()==="error")errors.push(m.text());});
    await p.locator("[data-auth-state=signed-in]").waitFor();
    await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1440,900));
    await p.locator(".sidebar-member-row").first().waitFor();
    await p.waitForFunction(()=>[...document.querySelectorAll(".sidebar-member-row .avatar img")].every(img=>img.complete&&img.naturalWidth===256));
    const origin=new URL(p.url()).origin;
    const asset=await p.evaluate(async()=>{
      const response=await fetch("/flat-avatars/manifest.json"), data=await response.json();
      return {type:response.headers.get("content-type"),count:data.count};
    });
    assert.equal(asset.count,26);assert.match(asset.type,/application\/json/);
    assert.equal(new URL(await p.locator(".sidebar-member-row .avatar img").first().getAttribute("src"),p.url()).origin,origin);
    for (const theme of ["light","dark"]) {
      await p.evaluate(theme => localStorage.setItem("skiff.theme",theme),theme);
      await p.reload();
      await p.locator("[data-auth-state=signed-in]").waitFor();
      await p.waitForFunction(() => [...document.querySelectorAll(".sidebar-member-row .avatar img")].every(img=>img.complete&&img.naturalWidth===256));
      await checkAvatarFrames(p,".sidebar-member-row .avatar",theme);
      await p.screenshot({animations:"disabled",path:join(out,"electron-"+theme+"-member-list.png")});
      const info=p.locator(".bot-panel").getByRole("button",{name:"信息",exact:true});
      if(!await info.isVisible())await p.getByRole("button",{name:"展开派派详情",exact:true}).click();
      await info.click();
      await p.getByRole("button",{name:"更换头像",exact:true}).click();
      await p.waitForFunction(()=>[...document.querySelectorAll(".avatar-picker img")].length===27&&[...document.querySelectorAll(".avatar-picker img")].every(img=>img.complete&&img.naturalWidth>0&&img.src.includes("/flat-avatars/")));
      await checkAvatarFrames(p,".avatar-picker .avatar",theme,true);
      await p.screenshot({animations:"disabled",path:join(out,"electron-"+theme+"-picker.png")});
      await p.locator("dialog[open] .avatar-picker").locator("..").locator("..").getByRole("button",{name:"关闭",exact:true}).click();
    }
    assert.deepEqual(errors,[]);
    console.log("Electron isolated loopback root: 26 ordinary static Pai avatars and Ella exclusive avatar, all picker images decoded, no page errors");
  }finally{await app?.close();profile.cleanup();}
}
(process.env.SKIFF_QA_SURFACE==="electron"?electronFlow():run()).catch(e=>{console.error(e);process.exitCode=1;});
