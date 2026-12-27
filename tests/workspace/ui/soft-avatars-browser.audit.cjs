// Build: VITE_MODE=preview VITE_BASE_PATH=/skiff/ npm run build
// Serve: VITE_BASE_PATH=/skiff/ npm run preview -- --port 49288
// Run with NODE_PATH resolving Playwright. Every Chrome context is isolated.
const { chromium, _electron } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join, resolve } = require("node:path");
const url = process.env.SKIFF_QA_URL || "http://127.0.0.1:49288/skiff/";
const out = process.env.SKIFF_QA_DIR;
mkdirSync(out, {recursive:true});

async function checkAvatarFrames(page, selector, theme, circle = false) {
  await page.waitForFunction(selector => {
    const imgs = [...document.querySelectorAll(selector + " img")];
    return imgs.length && imgs.every(img => img.complete && img.naturalWidth > 0);
  }, selector);
  assert.ok(await page.locator(selector).evaluateAll((avatars, {theme, circle}) => avatars.length && avatars.every(el => {
    const s = getComputedStyle(el), r = el.getBoundingClientRect(), image = el.querySelector("img");
    const color = circle ? (theme === "light" ? "rgb(241, 242, 246)" : "rgb(30, 33, 42)") : "rgba(0, 0, 0, 0)";
    const headphones = ["mascot:cat","mascot:dino","mascot:panda"].includes(el.dataset.avatarId);
    const scale = el.closest(".assistant-message") ? 1 : circle ? 0.86 : headphones ? 1.12 : 1.18;
    const inner = image.getBoundingClientRect();
    return Math.abs(r.width-r.height)<1 && s.padding==="0px" && s.borderWidth==="0px" &&
      s.backgroundColor===color && s.borderRadius===(circle ? "50%" : "0px") && s.overflow==="visible" &&
      Math.abs(inner.width-r.width*scale)<1 && Math.abs(inner.height-r.height*scale)<1 &&
      Math.abs(inner.x-r.x-(r.width-inner.width)/2)<1 && Math.abs(inner.y-r.y-(r.height-inner.height)/2)<1 &&
      getComputedStyle(image).objectFit==="contain" && image.src.includes("/flat-avatars/") && /\.png\?v=[a-f0-9]{64}$/.test(image.src) && !el.querySelector("canvas");
  }), {theme, circle}), selector + " must use " + (circle ? "a borderless circle" : "transparent artwork") + " in " + theme);
}

async function checkShutter(camera) {
  const shutter = await camera.locator("#capture").boundingBox();
  assert.ok(await camera.locator("#capture").evaluate(button => {
    const rect = id => document.getElementById(id).getBoundingClientRect();
    const action = button.getBoundingClientRect(), photo = rect("photo"), extras = rect("extras");
    if (action.height < 44 || Math.abs(innerHeight-action.bottom)>16) return false;
    if (innerWidth <= 560) return Math.abs(action.left*2+action.width-innerWidth)<1;
    return photo.right < action.left && Math.abs(photo.bottom-action.bottom)<1 &&
      Math.abs(extras.left-action.left)<1 && Math.abs(extras.right-action.right)<1;
  }));
  return shutter;
}

// Test the actual isolated renderer, including cancellation after a capture and
// re-opening from the saved image. No model code should run in a list row.
async function takePhoto(page, name, touch = false) {
  const dialog = page.locator(".pai-avatar-modal");
  const camera = dialog.frameLocator("iframe"), model = camera.locator("#model");
  const profile = page.locator(".member-avatar-field img");
  const original = await profile.getAttribute("src");
  const open = async () => {
    await page.locator(".member-avatar-button").click();
    await model.waitFor();
    assert.equal(await dialog.locator(".tabs, .avatar-picker").count(),0);
    assert.equal(await camera.locator("#presets").count(),0);
    assert.equal(await model.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    assert.equal(await model.evaluate(() => document.documentElement.dataset.theme),name.split("-")[1]);
  };
  const shot = suffix => page.screenshot({animations:"disabled",path:join(out,name+"-"+suffix+".png")});
  const close = () => dialog.locator(".modal-title .icon-button").click();
  const digest = () => model.evaluate(async canvas => {
    const bytes = await (await new Promise(done=>canvas.toBlob(done))).arrayBuffer();
    return Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",bytes))).join(",");
  });
  await page.locator(".toast").first().waitFor({state:"hidden"});
  await open();
  await camera.locator('[data-style="8"]').click();
  await shot("camera");
  if (touch) {
    const viewport = page.viewportSize();
    await page.setViewportSize({width:320,height:568});
    await camera.locator('[data-style="8"]').click();
    assert.ok(await model.evaluate(canvas=>canvas.getBoundingClientRect().top>=0), "Sailboat must fit above the controls");
    await shot("small");
    await page.setViewportSize(viewport);
  }
  const capture = camera.locator("#capture"), home = camera.getByRole("button",{name:"恢复视角"});
  const shutter = await checkShutter(camera);
  assert.equal(await home.getAttribute("title"),"恢复视角");
  assert.ok(await home.evaluate(button=>{
    const r=button.getBoundingClientRect(), box=button.parentElement.getBoundingClientRect();
    return r.width>=44 && r.height>=44 && r.right===box.right && r.bottom===box.bottom && !button.innerText;
  }));
  await camera.locator("#hex").fill("#357A9E");
  const selected = camera.locator('#extras [aria-pressed=true]');
  const accent = name.includes("-dark") ? "rgb(164, 170, 255)" : "rgb(94, 106, 210)";
  assert.ok(await selected.evaluate((el,color)=>getComputedStyle(el).boxShadow.includes(color)
    && getComputedStyle(el,"::after").content!=="none",accent));
  await camera.locator("#hex").press("Tab");
  assert.ok(await camera.locator("#palette button").first().evaluate(el=>el.matches(":focus-visible")));
  assert.deepEqual(await capture.boundingBox(),shutter);
  assert.equal(await camera.locator("canvas").count(), 1);
  assert.equal(await camera.getByRole("button",{name:"无饰品"}).locator("svg").count(), 1);
  const thumbs = camera.locator("#extras img");
  assert.equal(await thumbs.count(), 8);
  assert.ok(await thumbs.evaluateAll(async images => {
    const canvas = document.createElement("canvas"), ctx = canvas.getContext("2d");
    for (const image of images) {
      await image.decode();
      const size = canvas.width = canvas.height = image.naturalWidth;
      ctx.drawImage(image,0,0);
      const pixels = ctx.getImageData(0,0,size,size).data;
      let left=size, right=0, top=size, bottom=0;
      for (let i=0;i<size*size;i++) if (pixels[i*4+3]) {
        const x=i%size, y=Math.floor(i/size);
        left=Math.min(left,x); right=Math.max(right,x);
        top=Math.min(top,y); bottom=Math.max(bottom,y);
      }
      const span = Math.max(right-left,bottom-top)/size;
      if (span<0.70 || span>0.88 || Math.abs(left+right+1-size)>2 || Math.abs(top+bottom+1-size)>2) return false;
      // Headphones and glasses must be hollow, with no bell behind them.
      if (["1","7"].includes(image.parentElement.dataset.style) && pixels[4*(Math.round(size*.6)*size+size/2)+3]) return false;
    }
    return true;
  }));
  assert.equal(await camera.locator("#hex").evaluate(input=>input.scrollWidth<=input.clientWidth),true);
  await camera.locator("#capture").click();
  await close();
  assert.equal(await profile.getAttribute("src"), original);
  await open();
  await camera.locator('[data-color="#388DE4"]').click();
  await camera.locator('[data-style="8"]').click();
  const standard = await digest();
  const {x,y,width} = await model.boundingBox();
  if (touch) {
    const client = await page.context().newCDPSession(page);
    for (const [type,offset] of [["touchStart",0],["touchMove",36],["touchEnd",0]]) {
      await client.send("Input.dispatchTouchEvent",{type,touchPoints:type==="touchEnd"?[]:[{x:x+width/2-offset,y:y+width/2+offset/2}]});
    }
    await client.detach();
  } else {
    await page.mouse.move(x+width/2,y+width/2);
    await page.mouse.down();
    await page.mouse.move(x+width*.37,y+width*.56,{steps:3});
    await page.mouse.up();
  }
  const posed = await model.evaluate(() => [state.yaw,state.tilt]);
  if (touch) {
    const viewport = page.viewportSize();
    const rotated = await digest();
    await page.setViewportSize({width:844,height:390});
    await checkShutter(camera);
    assert.equal(await digest(), rotated);
    await capture.click();
    const image = await camera.locator("#still").getAttribute("src");
    await page.setViewportSize(viewport);
    assert.equal(await camera.locator("#still").getAttribute("src"), image);
    await camera.locator("#again").click();
    assert.equal(await digest(), rotated);
  }
  await camera.locator('[data-color="#FA795E"]').click();
  assert.equal(await camera.locator('#extras [aria-pressed=true]').getAttribute("data-style"), "8");
  for (let n=0; n<=8; n++) {
    await camera.locator('[data-style="'+n+'"]').click();
    assert.deepEqual(await model.evaluate(() => [state.yaw,state.tilt,state.color,state.acc]), [...posed,"#FA795E",n]);
    assert.equal(await camera.locator('#extras [aria-pressed=true]').getAttribute("data-style"), String(n));
    if (n===3) await shot("accessories");
  }
  await camera.locator('[data-color="#388DE4"]').click();
  await camera.locator("#capture").click();
  const frozen = await camera.locator("#still").getAttribute("src");
  assert.equal(await profile.getAttribute("src"), original);
  await camera.locator("#again").click();
  assert.notEqual(await digest(), standard);
  await camera.locator("#capture").click();
  assert.equal(await camera.locator("#still").getAttribute("src"), frozen);
  await camera.locator("#again").click();
  await camera.locator("#home").click();
  assert.equal(await digest(), standard);
  await model.press("ArrowRight");
  await camera.locator("#capture").click();
  await shot("frozen");
  const save = await camera.locator("#save").boundingBox(), again = await camera.locator("#again").boundingBox();
  assert.equal(save.y, shutter.y);
  assert.equal(again.y, shutter.y);
  if (!touch) {
    assert.equal(again.x, shutter.x);
    assert.equal(save.x + save.width, shutter.x + shutter.width);
  }
  await camera.locator("#save").click();
  await dialog.waitFor({state:"detached"});
  const saved = await profile.getAttribute("src");
  assert.match(saved,/^data:image\/png;base64,/);
  const png = Buffer.from(saved.split(",")[1], "base64");
  for (let offset=8; offset<png.length; offset+=12+png.readUInt32BE(offset)) {
    assert.ok(["IHDR","IDAT","IEND"].includes(png.toString("ascii",offset+4,offset+8)));
  }
  await profile.evaluate(img=>img.decode());
  assert.equal(await profile.evaluate(img=>img.naturalWidth),128);
  assert.equal(await page.locator(".sidebar-member-row canvas, .assistant-message canvas").count(),0);
  const savedRow = page.locator('.sidebar-pai-main [data-avatar-mode="photo"] img').first();
  if (!touch) assert.equal(await savedRow.evaluate(img=>getComputedStyle(img).scale), "1.18");
  await shot("saved");
  await open();
  assert.equal(await digest(),standard);
  await close();
  assert.equal(await profile.getAttribute("src"),saved);
}

async function run() {
  const browser = await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH,headless:true,args:["--enable-unsafe-swiftshader"]});
  const results=[], errors=[];
  async function context(theme, width, state, noGpu=false, reducedMotion="no-preference") {
    const c=await browser.newContext({viewport:{width,height:width<768?844:900},colorScheme:theme,locale:"zh-CN",hasTouch:width<768,reducedMotion});
    await c.addInitScript(({theme,state,noGpu})=>{
      if(window.top!==window)return;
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
    await boot.page.locator(".sidebar-pai-main").first().click();
    await boot.page.waitForFunction(()=>localStorage.getItem("skiff.preview.v2"));
    const initial=await boot.page.evaluate(()=>JSON.parse(localStorage.getItem("skiff.preview.v2")));
    await boot.c.close();
    const stamp=new Date().toISOString();
    const session={session_id:"qa-avatar",bot_id:"bot-secretary",title:"头像验收",updated_at:stamp,last_message_at:stamp,last_message_preview:"静态历史",
      status:"idle",active_turn_id:null,needs_you:false,has_unread:false,unread_count:0,chat_engine:"codex",
      messages:[{message_id:"qa-user",role:"user",content:"请梳理一下需求。",created_at:stamp},
        {message_id:"qa-reply",role:"assistant",content:"已经整理好，接下来逐项核对。",created_at:stamp}]};
    const tasks=["bot-server","bot-research"].map((bot_id,i)=>({id:"qa-task-"+i,code:"T-00"+(i+1),bot_id,
      title:["复核发布文案","整理设计反馈"][i],description:"",summary:"",status:"todo",activities:[],created_at:stamp,updated_at:stamp}));
    const state={...initial,sessions:[session],workers:[],tasks,collaborations:[],schedules:[],notifications:[],activities:[]};
    const ids = {"bot-secretary":"ella", "bot-orange":"cloudlet", "bot-research":"design", "bot-server":"product", "bot-web-manager":"D1", "bot-notes-manager":"wisp"};
    state.bots=state.bots.map(b=>ids[b.bot_id]?{...b,avatar:"mascot:"+ids[b.bot_id]}:b);
    for(const theme of ["dark","light"]){
      const {c,page}=await context(theme,1440,state);
      try {
        await page.locator(".sidebar-session-row", {hasText:"头像验收"}).click();
        await page.locator(".bot-workspace[data-session-id=qa-avatar]").waitFor();
        await checkAvatarFrames(page,".sidebar-member-row .avatar",theme);
        assert.equal(await page.locator(".sidebar-member-row .avatar[data-avatar-id=\"mascot:ella\"]").count(),1);
        const secretary = page.locator(".sidebar-pai-main").first();
        await secretary.click();
        assert.equal(await secretary.evaluate(el=>el.tagName),"BUTTON");
        assert.equal(await page.locator(".sidebar-pai-main.selected").count(),1);
        await checkAvatarFrames(page,".pai-motion > .avatar",theme);
        await shot(page,theme+"-member-list");
        await page.getByRole("button",{name:"展开派派详情",exact:true}).click();
        await page.getByRole("button",{name:"信息",exact:true}).click();
        await checkAvatarFrames(page,".member-avatar-field .avatar",theme,true);
        await shot(page,theme+"-member-info");
        await page.evaluate(async()=>{await navigator.serviceWorker.ready;});
        await c.setOffline(true);
        await takePhoto(page,"chrome-"+theme);
        await c.setOffline(false);
        await page.getByRole("button",{name:"收起派派详情",exact:true}).click();
        const saved = await page.locator(".pai-motion > .avatar img").getAttribute("src");
        assert.match(saved,/^data:image\/png;base64,/);
        assert.equal(await secretary.locator("img").getAttribute("src"),saved);
        await page.reload();
        await page.locator(".pai-motion > .avatar img").waitFor();
        assert.equal(await secretary.locator("img").getAttribute("src"),saved);
        await page.locator(".sidebar-pai-main").nth(1).click();
        await page.getByRole("button",{name:"展开派派详情",exact:true}).click();
        await page.getByRole("button",{name:"信息",exact:true}).click();
        await page.getByRole("button",{name:"更换头像",exact:true}).click();
        const editor=page.frameLocator(".pai-avatar-modal iframe");
        await editor.locator("#capture").waitFor();
        await shot(page,theme+"-ordinary-editor");
        await editor.locator("#model").evaluate(()=>send("error"));
        await page.locator(".pai-avatar-modal [role=alert]").waitFor();
        await shot(page,theme+"-editor-error");
        await page.locator(".pai-avatar-modal").getByRole("button",{name:"重试",exact:true}).click();
        await editor.locator("#capture").waitFor();
        await page.locator(".pai-avatar-modal .modal-title .icon-button").click();
        assert.equal(await page.locator(".member-avatar-field .avatar").getAttribute("data-avatar-id"),"mascot:cloudlet");
        await page.getByRole("button",{name:"收起派派详情",exact:true}).click();
        if (!process.argv.includes("--editor-only")) {
          await page.locator(".rail").getByRole("button",{name:"任务",exact:true}).click();
          await checkAvatarFrames(page,'.task-meta .avatar[data-avatar-mode="preset"]',theme);
          await shot(page,theme+"-task-avatars");
        }
        await page.evaluate(async()=>{await navigator.serviceWorker.ready;});
        const cached=await page.evaluate(async()=>{
          const cache=await caches.open((await caches.keys()).find(key=>key.startsWith("skiff-shell-v")));
          return (await cache.keys()).map(r=>r.url).filter(url=>url.includes("/flat-avatars/png-256/")&&/\.png\?v=[a-f0-9]{64}$/.test(url));
        });
        assert.equal(cached.length,32);
        await c.setOffline(true);
        await page.evaluate(async url=>{const img=new Image();img.src=url;await img.decode();},cached.find(url=>url.includes("/png-256/24-panda.png?")));
        await c.setOffline(false);
        assert.equal(await glCalls(page),0);
        results.push({theme,contextCalls:0,cached:cached.length});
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
        await mobile.page.locator(".sidebar-pai-main").first().click();
        await mobile.page.locator(".compact-chat-heading .chat-heading strong").waitFor();
        assert.equal(await mobile.page.locator(".compact-chat-heading .status-dot").count(),0);
        await checkAvatarFrames(mobile.page,".pai-motion > .avatar",theme);
        await shot(mobile.page,theme+"-mobile-header");
        await mobile.page.getByRole("button",{name:/展开\s*派派详情/}).click();
        await mobile.page.getByRole("button",{name:"信息",exact:true}).click();
        await takePhoto(mobile.page,"touch-"+theme,true);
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
  const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
  const profile=resolveDesktopTestUserData();
  let app;
  try{
    const env={...process.env,SKIFF_GATEWAY_URL:"http://127.0.0.1:9",SKIFF_RUNNER_BINARY:join(profile.userData,"nonexistent-runner")};
    delete env.SKIFF_WEB_URL;
    app=await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),args:[resolve(__dirname,"../../../apps/desktop"),"--user-data-dir="+profile.userData],env,timeout:30000});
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
      await p.waitForFunction(() => [...document.querySelectorAll(".sidebar-member-row .avatar img")].every(img=>
        img.complete && img.naturalWidth === (img.parentElement.dataset.avatarMode==="photo" ? 128 : 256)));
      await checkAvatarFrames(p,'.sidebar-member-row .avatar[data-avatar-mode="preset"]',theme);
      await p.screenshot({animations:"disabled",path:join(out,"electron-"+theme+"-member-list.png")});
      const info=p.locator(".bot-panel").getByRole("button",{name:"信息",exact:true});
      if(!await info.isVisible())await p.getByRole("button",{name:"展开派派详情",exact:true}).click();
      await info.click();
      await takePhoto(p,"electron-"+theme);
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(780,560));
      await p.waitForFunction(()=>innerWidth===780);
      await p.locator(".toast").first().waitFor({state:"hidden"});
      await p.locator(".member-avatar-button").click();
      const camera=p.frameLocator(".pai-avatar-modal iframe");
      await camera.locator("#capture").waitFor();
      await camera.locator('[data-style="8"]').click();
      await p.screenshot({animations:"disabled",path:join(out,"electron-"+theme+"-narrow.png")});
      const capture=await checkShutter(camera);
      const body=await p.locator(".pai-avatar-modal .modal-body").boundingBox();
      assert.ok(capture && capture.y+capture.height<=body.y+body.height);
      await camera.locator("#capture").click();
      await p.screenshot({animations:"disabled",path:join(out,"electron-"+theme+"-narrow-frozen.png")});
      await camera.locator("#again").click();
      assert.deepEqual(await checkShutter(camera),capture);
      await p.locator(".pai-avatar-modal .modal-title .icon-button").click();
      await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1440,900));
    }
    assert.deepEqual(errors,[]);
    console.log("Electron isolated loopback root: static avatars, direct photo editing, cancellation and save, no page errors");
  }finally{await app?.close();profile.cleanup();}
}
(process.env.SKIFF_QA_SURFACE==="electron"?electronFlow():run()).catch(e=>{console.error(e);process.exitCode=1;});
