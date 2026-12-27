// The real production bundle runs in a fresh Chrome profile. No request leaves routing.
const assert = require("node:assert/strict");
const {join,resolve,sep} = require("node:path");
// Exercise Electron's renderer without starting a runner or opening a keychain.
if(process.versions.electron){
  const {app,BrowserWindow}=require("electron");
  app.whenReady().then(()=>{new BrowserWindow({show:false,frame:false}).loadURL("about:blank");});
  return;
}
const {chromium,_electron} = require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const dist=resolve(__dirname,"../../../apps/web/dist");
const origin="http://127.0.0.1:47819";
const root="/api/v1/seats";

async function check(browser,width,height,lang,theme,limit,desktop=false) {
  const context=desktop?browser.context():await browser.newContext({viewport:{width,height},serviceWorkers:"block",colorScheme:theme});
  const page=desktop?await browser.firstWindow():await context.newPage();
  if(desktop)await page.setViewportSize({width,height});
  const devices=Array.from({length:limit},(_,i)=>({
    seat_id:"s"+i,name:["Edge","Tablet","iPhone","Office"][i]||"Computer "+(i+1),
    kind:["web","tablet","phone"][i]||"desktop",busy:i===3,seat_state:"active",
    connected:i>0,recommended:i<Math.min(limit-1,3),last_used_at:new Date(Date.now()-(i+1)*86400000).toISOString()
  }));
  const errors=[],unexpected=[],writes=[];
  let seat={status:"pending",attempt_id:"attempt",limit,used:limit,devices},loads=0;
  const watch=p=>{p.on("pageerror",e=>errors.push(e.message));p.setDefaultTimeout(4500);};
  watch(page);
  await context.addInitScript(({theme,lang,desktop})=>{
    localStorage.setItem("skiff.language",lang);
    localStorage.setItem("skiff.theme",theme);
    if(!localStorage.getItem("skiff.auth.session"))localStorage.setItem("skiff.auth.session",JSON.stringify({
      loginId:"test",token:"fixture",email:"test@example.test",expiresAt:Date.now()+900000
    }));
    if(desktop){
      window.skiffDesktop={isDesktop:true,windowChrome:{immersive:true,titleBarHeight:44,insetLeft:80},
        serverSettings:async()=>({baseUrl:location.origin,clientId:"skiff-client"}),
        authState:async()=>({status:"authenticated",session:JSON.parse(localStorage.getItem("skiff.auth.session"))}),
        clearAuthSession:async()=>{},runnerStatus:async()=>{window.runnerRead=true;return {running:false};}
      };
    }
  },{theme,lang,desktop});
  await context.route("**/*",route=>{
    const req=route.request(),url=new URL(req.url()),path=url.pathname;
    if(url.origin!==origin)return route.abort();
    const json=value=>route.fulfill({json:value});
    if((path==="/api/me"||path.startsWith(root))&&
      (req.headers()["x-skiff-client"]!==(desktop?"desktop":"web")||req.headers().authorization!=="Bearer fixture"))errors.push("auth "+path);
    if(path==="/api/me")return json({user_id:"owner",subject:"subject",seat});
    if(path==="/oauth2/browser-session")return json({protocol_version:1,active:true});
    if(path===root)return json(seat);
    if(path===root+"/stream")return route.fulfill({contentType:"text/event-stream",body:"event: seat\ndata: "+JSON.stringify(seat)+"\n\n"});
    if(req.method()==="POST"&&path.startsWith(root+"/")){
      const body=req.postDataJSON();
      writes.push(body);
      if(path===root+"/cancel")return route.fulfill({status:204});
      if(path===root+"/swap"){
        if(body.seat_id==="s3")seat={...seat,waiting:{seat_id:"s3",name:"Office",reservation_id:"wait"}};
        else seat={...seat,status:"active",activation_id:"activated"};
        return json(seat);
      }
    }
    if(path==="/api/logout")return json({});
    if(/^\/(api|notifications|push)\//.test(path)){
      if(seat.status!=="active")unexpected.push(path);
      if(path==="/api/v1/workspace"){loads++;return json({bots:[],nodes:[],sessions:[],tasks:[],cursor:"1"});}
      if(path==="/api/v1/bot-avatars")return json([]);
      return route.fulfill({status:404});
    }
    const file=resolve(dist,"."+(path==="/" ? "/index.html":path));
    return file.startsWith(dist+sep)?route.fulfill({path:file}).catch(()=>route.abort()):route.abort();
  });
  const cancel=page.getByRole("button",{name:/^(取消登录|Cancel sign-in)$/i});
  const shot=async name=>{
    const box=await cancel.boundingBox();
    assert(box&&box.x>=0&&box.y>=0&&box.y+box.height<=height&&box.height>=44);
    assert(await page.locator(".seat-gate").evaluate(n=>n.scrollWidth<=n.clientWidth+1));
    if(limit===4 && (name==="home" || name==="list") && process.env.SKIFF_QA_CASE!=="all")return;
    await page.screenshot({animations:"disabled",path:join(process.env.SKIFF_QA_DIR,[width,theme,lang,limit,name].join("-")+".png")});
  };
  try{
    await page.goto(origin);
    await cancel.waitFor();
    if(height<450)await page.addStyleTag({content:".seat-gate{padding-top:44px!important;padding-bottom:34px!important}"});
    const rows=page.locator(".seat-row");
    if(limit!==20){
      await shot("home");
      await page.getByRole("button",{name:/退出一台设备以继续|sign out.*device/i}).click();
    }
    await rows.first().waitFor();
    assert.equal(await rows.count(),limit);
    await shot("list");
    assert.deepEqual(writes,[]);
    assert.equal(await page.locator(".app-shell").count(),0);
    if(desktop){
      assert.equal(await page.locator(".window-bar").count(),1);
      assert.equal(await page.evaluate(()=>!!window.runnerRead),false);
    }
    if(limit===20){
      await rows.last().scrollIntoViewIfNeeded();
      await shot("end");
      await rows.last().click();
      await page.keyboard.press("Escape");
      await page.locator("dialog").waitFor({state:"hidden"});
      assert.deepEqual(writes,[]);
      await cancel.click();
      await page.locator(".login-screen").waitFor();
    }else if(limit===4){
      await rows.last().click();
      await page.locator("dialog").waitFor();
      await shot("busy");
      await page.getByRole("button",{name:/等待任务完成后退出|wait.*sign out|sign out.*task/i}).click();
      await rows.first().waitFor({state:"hidden"});
      await shot("waiting");
      assert.deepEqual(writes,[{attempt_id:"attempt",seat_id:"s3"}]);
      if(width>800){
        seat={...seat,status:"active",activation_id:"activated"};
        await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
        await page.locator(".app-shell").waitFor();
        assert.equal(loads,1);
      }else{
        const other=await context.newPage();
        watch(other);
        await other.goto(origin);
        await other.locator(".seat-gate").waitFor();
        await cancel.click();
        await other.locator(".login-screen").waitFor();
        await page.locator(".login-screen").waitFor();
        assert.deepEqual(writes.at(-1),{attempt_id:"attempt"});
      }
    }else{
      await rows.first().click();
      await page.getByRole("button",{name:/确认退出并登录|sign out and sign in/i}).click();
      await page.locator(".app-shell").waitFor();
      assert.deepEqual(writes,[{attempt_id:"attempt",seat_id:"s0"}]);
      assert.equal(loads,1);
    }
    assert.deepEqual(unexpected,[]);
    assert.deepEqual(errors,[]);
    console.log("PASS",width,height,lang,theme,limit);
  }finally{if(!desktop)await context.close();}
}
(async()=>{
  const scenes=require("../../shared/browser.cjs").selectCases([
    ["chrome",390,844,"zh","light",4],["chrome",1440,900,"zh","dark",4],
    ["chrome",320,380,"zh","dark",20],["chrome",1024,680,"en","light",20],
    ["chrome",390,720,"en","dark",2],["chrome",1280,760,"zh","light",2],
    ["electron",1120,760,"zh","light",4],["electron",780,560,"en","dark",20]
  ],([client,width,,,,limit])=>[client,width,limit===4?"busy":limit===20?"end":"login"].join("-"));
  let browser;
  try{
    for(const [client,...scene] of scenes)if(client==="chrome"){
      browser??=await chromium.launch({channel:"chrome"});
      await check(browser,...scene);
    }
  }finally{await browser?.close();}
  for(const [client,...scene] of scenes)if(client==="electron"){
    const profile=resolveDesktopTestUserData();
    let electron;
    try{
      electron=await _electron.launch({executablePath:require("../../../apps/desktop/node_modules/electron"),
        args:[__filename,"--user-data-dir="+profile.userData,"--use-mock-keychain"]});
      await assertDesktopUserData(electron,profile.userData);
      await check(electron,...scene,true);
    }finally{await electron?.close();profile.cleanup();}
  }
})().catch(error=>{console.error(error);process.exitCode=1;});
