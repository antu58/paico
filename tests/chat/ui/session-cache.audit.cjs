// Build both clients in remote mode. Exercise the actual network stack against a disposable loopback gateway.
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const {once} = require("node:events");
const {createServer} = require("node:http");
const {join, resolve, sep} = require("node:path");
const {realpathSync, readFileSync, readdirSync} = require("node:fs");
const {chromium, _electron} = require("playwright");
const desktop = resolve(__dirname, "../../../apps/desktop");
const {createPageServer} = require(join(desktop, "dist/page-server"));
const {resolveDesktopTestUserData, assertDesktopUserData} = require(join(desktop, "test/auth-session-harness.cjs"));
const workspace = require("../../../packages/protocol/testdata/host-v1/http.json").complete.body;
workspace.bots[0].avatar = require("../../../server/assets/default-photos.json")["mascot:ella"];
const out = realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(resolve(__dirname, "../../.runs") + sep));
assert.equal(process.argv.length, 2);

async function check(platform,width,theme,chrome,restart=false) {
  const app=platform==="electron", mobile=width<768, height=mobile?844:886;
  const name=[platform,width,theme].join("-");
  const bot=workspace.bots[0].id, user="a".repeat(32), now=new Date().toISOString();
  const row=(id,title,status="active")=>({id,user_id:user,bot_id:bot,title,is_main:!status,topic_status:status,
    revision:7,created_at:now,updated_at:now,last_message_at:now,status:"idle",unread_count:0,messages:[]});

  const main=row(workspace.onboarding.first_session_id,"主会话",null);
  const topic=row("d".repeat(32),"春季发布会");
  const rows=[main,topic], clients=new Set(), unexpected=[];
  const message=(id,role,content,fields)=>({id,session_id:main.id,role,content,status:"sent",created_at:now,...fields});
  const file=(id,filename,type)=>({id,filename,kind:type.startsWith("image/")?"image":"file",mime_type:type,size_bytes:284919,cleared:true});
  const original="春季发布会主视觉提案与线上渠道物料尺寸说明（校对版）.pdf";
  main.messages=[
    message("design","user","按这份设计，帮我做一个活动页。",{attachments:[
      file("photo","海报草图.png","image/png"),file("guide",original,"application/pdf")]}),
    message("page","assistant","活动页已经做好了，手机上也能预览。",{resource_card:{schema:1,id:"page",kind:"artifact",title:"活动页",rev:2,
      status:"cleared",versions:[{version:1,name:"活动页.html",mime_type:"text/html",size_bytes:3783}]}}),
    message("source","assistant","生成页面用的脚本也放在这里。",{resource_card:{schema:1,id:"source",kind:"files",title:"脚本",rev:2,
      items:[{name:"build-page.py",id:"script",node_id:"desk",device_name:"电脑",status:"cleared",size_bytes:122,mime_type:"text/plain"}]}}),
    message("notes","user","再帮我看看这份说明。",{attachments:[{...file("notes","修改说明.txt","text/plain"),cleared:false}]}),
  ];
  topic.messages=[{...message("note","user","请检查流程。",{}),session_id:topic.id}];
  topic.last_message_preview="请检查流程。";
  const range=Promise.withResolvers(), cancelled=Promise.withResolvers();
  main.messages.push(message("pdf","user","报告",{attachments:[{...file("report","大报告.pdf","application/pdf"),size_bytes:5242880,cleared:false}]}));
  const pixel=readFileSync(resolve(__dirname,"../../../packages/flat-avatars/png-256/01-cloudlet.png"));
  const cold=width===1360,hardReload=cold && theme==="dark";
  const video=Promise.withResolvers(),closedVideo=Promise.withResolvers();
  if(cold)main.messages.push(message("film","user","预览",{attachments:[{...file("film","演示.mp4","video/mp4"),size_bytes:5242880,cleared:false}]}));
  const picture=(id,position)=>message(id,"assistant","![沿河散步](/api/v1/attachments/"+id+"/content)",{position});
  if(!app)main.messages.push(picture("before",7));
  const retry=Promise.withResolvers();
  let calls=0,before=0,after=0,offline=false,reportOpened=false;
  let model=structuredClone(workspace);
  const server = createServer(async (req, res) => {
    const {pathname:path, searchParams} = new URL(req.url, "http://localhost");
    const send = (data, status = 200) => res.writeHead(status, {"Content-Type":"application/json", "Cache-Control":"no-store"}).end(JSON.stringify(data));
    if (path === "/oauth2/browser-session") return send({protocol_version:1, active:true});
    if (path==="/identity-api/oauth2/token" || path==="/oauth2/token")return send({access_token:"synthetic",refresh_token:"rotated",expires_in:900});
    if (req.headers.authorization !== "Bearer synthetic") return send({}, 401);
    if (path === "/api/me" || path==="/identity-api/api/me")return send({id:user,subject:user,user_id:user,name:"林舟",email:"tester@example.test",email_verified:true});
    if(cold && path==="/api/v1/attachments/film/content"){
      video.resolve(req.headers.range);
      res.on("close",closedVideo.resolve);
      return;
    }
    if(path==="/api/v1/attachments/report/content"){
      if(!reportOpened)unexpected.push(path);
      range.resolve(req.headers.range);
      res.on("close",cancelled.resolve);
      return;
    }
    if(path==="/api/v1/attachments/before/content"||path==="/api/v1/attachments/after/content"){
      path.includes("/before/")?before++:after++;
      if(offline)return send({code:"NODE_OFFLINE"},409);
      if(app && path.includes("/before/") && before>1)await retry.promise;
      return res.writeHead(200,{"Content-Type":"image/png","Content-Length":pixel.length,"Cache-Control":"no-store"}).end(pixel);
    }
    if (path === "/notifications/stream") {
      clients.add(res);
      res.on("close", () => clients.delete(res));
      res.writeHead(200, {"Content-Type":"text/event-stream"});
      res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      return;
    }
    if(app && path==="/api/v1/nodes/register-device"){
      let raw="";for await(const chunk of req)raw+=chunk;
      model=JSON.parse(JSON.stringify(workspace).replaceAll("desk-1",JSON.parse(raw).node_id));
      return send({});
    }
    if (path === "/api/v1/workspace/streams") return send({streams:[]});

    if(/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path))
      return send({...model,show_onboarding_guide:false,sessions:rows,tasks:[],skills:[],schedules:[],workers:[],connectors:[],notifications:[]});
    if(path==="/api/v1/bots/"+bot+"/topics")return send({main_session:main,items:searchParams.get("status")==="archived"?[]:[topic],has_more:false});
    const current=rows.find(s=>path.startsWith("/api/v1/sessions/"+s.id+"/"));
    if(current && path.endsWith("/read"))return send({});
    if(current && path.endsWith("/messages"))return send({items:current.messages,has_more:false});
    if(current && path.endsWith("/history")){
      if(req.method==="GET")return send({version:"v1"});
      if(req.method==="DELETE" && searchParams.get("version")==="v1" && current===main){
        calls++;
        main.messages=[];
        main.history_cleared_through=++main.revision;
        main.updated_at=new Date().toISOString();
        return send({pending:false,history_cleared_through:main.revision});
      }
      unexpected.push(path);
    }
    if(path.includes("/attachments/") || path.includes("/message-resources/") || req.method==="DELETE")unexpected.push(path);
    send([]);
  });
  // Disposable gateway. The actual renderer, preload, authenticated desktop
  // pipe and runner own every file operation, including publication and size.
  let ws,ready,removed=false;
  if(app){
    const {WebSocketServer}=require(join(desktop,"node_modules/ws"));
    ws=new WebSocketServer({server,path:"/ws/node"});
    ready=new Promise(resolve=>ws.on("connection",socket=>{
      const generation="1".repeat(32),identity="2".repeat(32),version="3".repeat(64);
      const send=m=>socket.send(JSON.stringify({connection_id:generation,...m}));
      const rpc=(op,request_id,data)=>send({type:"resource_request",request_id,user_id:user,
        node_id:model.nodes[0].node_id,bot_id:bot,session_id:main.id,resource:{op,identity,
          artifact:"artifact-"+"4".repeat(32)+".html"},data});
      const init="5".repeat(32);
      socket.on("message",bytes=>{
        const m=JSON.parse(bytes);
        if(m.type==="register"){
          model=JSON.parse(JSON.stringify(workspace).replaceAll("desk-1",m.node_id));
          send({type:"registered",node_id:m.node_id,user_id:user});
          rpc("put_artifact",init,Buffer.from("<p>draft</p>".padEnd(32768)).toString("base64"));
        }else if(m.type==="session_files"){
          if(m.session_id!==main.id)return send({type:"session_files_result",request_id:m.request_id,payload:{size_bytes:0}});
          if(m.payload && m.payload!==version)unexpected.push("unconfirmed files");
          rpc(m.payload?"clear_session_cache":"session_cache_size",m.request_id);
        }else if(m.type==="resource_result"){
          if(m.error)unexpected.push(m.error);
          if(m.request_id===init)return resolve();
          if(m.resource?.op==="clear_session_cache")removed=true;
          send({type:"session_files_result",request_id:m.request_id,payload:{size_bytes:m.resource?.size_bytes??0,version}});
        }
      });
    }));
  }
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const url = "http://127.0.0.1:" + server.address().port;
  const profile = app && resolveDesktopTestUserData();
  async function restartUI(){
    const screenRoot=resolve(desktop,'../web/dist');
    const create=()=>createPageServer({webRoot:screenRoot,packaged:true,gateway:()=>url,proxyFor:async()=>undefined});
    const a=create(),b=create();
    const shell=join(desktop,"test/media-restart.fixture.cjs");
    main.messages.push(picture('before',7));
    retry.resolve();
    const trace=[];
    async function open(entry,phase){
      const app=await _electron.launch({executablePath:require(join(desktop,'node_modules/electron')),
        args:[shell,'--user-data-dir='+profile.userData,'--use-mock-keychain'],env:{...process.env,SKIFF_WEB_URL:entry,SKIFF_GATEWAY_URL:url}});
      let p;
      try{
        await assertDesktopUserData(app,profile.userData);
        assert.equal(await app.evaluate(({session})=>session.defaultSession.storagePath),profile.userData);
        p=await app.firstWindow();
        p.setDefaultTimeout(8000);
        p.on('pageerror',e=>unexpected.push(e.message.slice(0,76)));
        await p.emulateMedia({reducedMotion:'reduce',colorScheme:theme});
        await p.addInitScript(({theme})=>{
          localStorage.setItem("skiff.language","zh");localStorage.setItem("skiff.theme",theme);
        },{theme});
        await p.goto(entry);
        const loc=s=>p.locator(s),btn=t=>p.getByRole('button',{name:t,exact:true}).first();
        const pic=loc('.chat-scroll .attachment-image img'),placeholder=loc('.chat-scroll .reload-picture');
        await loc('.sidebar-member-row .sidebar-pai-main').first().click();
        await pic.first().waitFor();
        if(phase==='clear'){
          assert.equal(before,1);
          await btn('设备').click();
          await loc('.device-local').first().click();
          await loc('.node-detail-scroll .storage-entry').filter({hasText:"KB"}).click();
          await btn('清理临时缓存').click();
          await loc('.storage-view').getByText('暂无缓存',{exact:true}).first().waitFor();
          await btn('对话').click();await placeholder.first().waitFor();
        }else if(phase==='new_server'||phase==='return_control'){
          await p.waitForFunction(()=>document.querySelectorAll('.chat-scroll .attachment-image img,.chat-scroll .reload-picture').length===2);
        }else{
          await placeholder.first().waitFor();
        }
        await p.waitForTimeout(400);
        const requestsBeforeScroll=[before,after];
        await loc('.chat-scroll .attachment-image img,.chat-scroll .reload-picture').last().evaluate(el=>el.scrollIntoView({block:'end',behavior:'instant'}));
        await p.waitForTimeout(200);
        assert.deepEqual([before,after],requestsBeforeScroll,'counts must be established before scrolling');
        const root=join(profile.userData,"media-cache");
        const {copies,positions}=JSON.parse(readFileSync(join(root,"index.json")));
        const sizes=readdirSync(root).filter(f=>f.endsWith(".bin")).map(f=>readFileSync(join(root,f)).length);
        assert.deepEqual(sizes,copies.map(c=>c.size));
        const marks=positions.map(([,m])=>m.position);
        if(phase==="return_control")assert.deepEqual(marks,[]);
        else assert.ok(marks.includes(7));
        const sample={phase,before,after,images:await pic.count(),placeholders:await placeholder.count(),sizes,marks};
        await p.screenshot({path:join(out,name+'-'+phase+'.png'),scale:'css',animations:'disabled'});
        if(phase==="new_server"){
          await p.evaluate(()=>window.skiffDesktop.clearAuthSession());
          await p.waitForFunction(()=>!!document.querySelector(".login-screen"));
          assert.deepEqual(readdirSync(root),[]);
        }
        trace.push(sample);
        return sample;
      }catch(e){
        await p?.screenshot({path:join(out,name+'-error.png'),scale:'css'}).catch(()=>{});
        console.error('phase',phase,'errors',unexpected,'requests',before,after);
        throw e;
      }finally{await app.close()}
    }
    try{
      const ua=await a.pageURL(),ub=await b.pageURL();
      assert.notEqual(new URL(ua).port,new URL(ub).port);
      const first=await open(ua,'clear');
      assert.equal(first.placeholders,1);assert.deepEqual(first.sizes,[]);
      main.revision=8;main.messages.push(picture('after',8));
      assert.equal(main.messages.at(-1).created_at,main.messages.at(-2).created_at);
      for(const phase of ['same_server','same_server_again']){
        const r=await open(ua,phase);
        assert.deepEqual([r.images,r.placeholders,r.before,r.after],[1,1,1,1]);
        assert.deepEqual(r.sizes,[pixel.length]);
      }
      const next=await open(ub,'new_server');
      assert.deepEqual(next.sizes,[pixel.length]);
      assert.deepEqual(unexpected,[]);
      assert.deepEqual([next.images,next.placeholders,next.before,next.after],[1,1,1,1],'after relaunch old should stay manual and new should be cached');
      const back=await open(ua,"return_control");
      assert.deepEqual([back.images,back.placeholders,back.before,back.after],[2,0,2,2]);
      console.log(JSON.stringify({name,sameProfile:true,originChanged:ua!==ub,trace,unexpected}));
      assert.deepEqual(unexpected,[]);
    }finally{
      a.close();b.close();
    }
  }
  let browser, page, relay;
  try {
    if(restart)return await restartUI();
    if (app) {
      const runner=join(profile.userData,"node-runner");
      require("node:child_process").execFileSync("go",["build","-o",runner,"./node-runner"],{cwd:resolve(__dirname,"../../..")});
      browser = await _electron.launch({executablePath:require(join(desktop,"node_modules/electron")),
        args:[desktop, "--user-data-dir="+profile.userData, "--use-mock-keychain"],
        env:{...process.env, SKIFF_WEB_URL:"", SKIFF_GATEWAY_URL:url, HOME:profile.userData, SKIFF_RUNNER_BINARY:runner}});
      await assertDesktopUserData(browser, profile.userData);
      page = await browser.firstWindow();
      await browser.evaluate(({BrowserWindow}, [w,h]) => BrowserWindow.getAllWindows()[0].setContentSize(w,h), [width,height]);
      await page.waitForLoadState();
    } else {
      relay = createPageServer({webRoot:resolve(desktop,"../web/dist"), packaged:true, gateway:()=>url, proxyFor:async()=>undefined});
      browser = await chrome.newContext({viewport:{width,height}, hasTouch:mobile, serviceWorkers:cold?"allow":"block"});
      page = await browser.newPage();
      await page.goto(await relay.pageURL());
    }
    page.setDefaultTimeout(5500);
    page.on("pageerror", error => unexpected.push(error.name));
    await page.emulateMedia({reducedMotion:"reduce",colorScheme:theme});
    await page.addInitScript(theme=>{
      localStorage.setItem("skiff.theme",theme);
      if(!localStorage.getItem("skiff.language"))localStorage.setItem("skiff.language","zh");
    },theme);
    if(hardReload)await page.waitForFunction(()=>navigator.serviceWorker.controller?.state==="activated");
    await page.evaluate(async ({app}) => {
      const login = {token:"synthetic", refreshToken:"fixture", loginId:"fixture", email:"tester@example.test", expiresAt:Date.now()+900000};
      if (app) {
        const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
        await window.skiffDesktop.storeAuthSession({...login,gateway:baseUrl,clientId});
      } else localStorage.setItem("skiff.auth.session", JSON.stringify(login));
    }, {app});
    if(hardReload){
      // Chrome's hard refresh leaves the page outside the active worker's control.
      const cdp=await browser.newCDPSession(page);
      await Promise.all([page.waitForEvent("load"),cdp.send("Page.reload",{ignoreCache:true})]);
      await cdp.detach();
    }else{
      await page.reload();
    }
    const loc = selector => page.locator(selector);
    const button = (scope, label) => scope.getByRole("button", {name:label,exact:true});

    const shot=async step=>{
      await page.evaluate(()=>document.fonts.ready);
      assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1 &&
        [...document.querySelectorAll(".cleared-file, dialog[open], .agent-menu, .storage-row, .storage-danger, .storage-hero, .storage-entry")].every(el=>{
          const r=el.getBoundingClientRect();return r.width===0 ||
            r.left>=-1 && r.right<=innerWidth+1 && r.height>=44 && el.scrollWidth<=el.clientWidth+1 &&
            (!el.matches("dialog,.agent-menu") || r.top>=0 && r.bottom<=innerHeight+1);
        })),step+" overflow");
      await page.screenshot({path:join(out,name+"-"+step+".png"),scale:"css",animations:"disabled"});
    };
    const mainRow=loc(".sidebar-member-row").first();
    await mainRow.waitFor();
    if(app){
      await Promise.race([ready,new Promise((_,reject)=>setTimeout(()=>reject(Error("local runner unavailable")),16000).unref())]);
      // The first desktop snapshot may still contain the bootstrap host ID.
      // Make the image available once the runner's actual grant has arrived.
      main.messages.push(picture("before",7));
      await page.reload();
      await mainRow.waitFor();
    }
    if(!mobile)await mainRow.hover();
    assert.equal(await mainRow.locator("button").count(),1);
    if(mobile)await shot("list");
    await mainRow.locator(".sidebar-pai-main").click();
    await loc(".cleared-file").nth(3).waitFor();
    const checkCards=async count=>{
      const files=loc(".chat-scroll .cleared-file");
      assert.equal(await files.count(),count);
      assert.equal(await files.locator("img,button,a,iframe").count(),0);
      assert.equal(await files.getByText("文件已清理",{exact:true}).count(),count);
      assert.equal(await files.locator(".resource-name").filter({hasText:original}).count(),1);
      assert.equal(await loc(".chat-scroll iframe").count(),0);
    };
    await checkCards(4);
    await loc(".chat-scroll .attachment-image img").waitFor();
    assert.equal(before,1);
    const stores=()=>page.evaluate(async()=>(await indexedDB.databases()).filter(db=>db.name?.startsWith("paico.media.")).length);
    assert.equal(await stores(),0);
    if(app){
      const partition=await browser.evaluate(({app})=>app.getPath("sessionData"));
      assert.equal(readdirSync(join(partition,"media-cache")).filter(f=>f.endsWith(".bin")).length,1);
      if(!partition.startsWith(profile.userData+sep) && partition!==profile.userData)
        assert.ok(!readdirSync(profile.userData).includes("media-cache"));
    }
    const wait=event=>Promise.race([event,new Promise((_,reject)=>setTimeout(()=>reject(Error("Media range timeout")),5500).unref())]);
    reportOpened=true;
    if(cold){
      if(hardReload)assert.ok(await page.evaluate(()=>!navigator.serviceWorker.controller));
      await button(page,"预览文件 演示.mp4").click();
      assert.equal(await wait(video.promise),"bytes=0-524287");
      assert.ok(await page.evaluate(()=>!!navigator.serviceWorker.controller));
      await loc("dialog.preview-surface[open]").getByRole("button",{name:/返回对话|关闭预览/}).click();
      await wait(closedVideo.promise);
    }
    await button(page,"预览文件 大报告.pdf").click();
    assert.equal(await wait(range.promise),"bytes=0-262143");
    await loc("dialog.preview-surface[open]").getByRole("button",{name:/返回对话|关闭预览/}).click();
    await wait(cancelled.promise);
    const peer=width===1360 && await browser.newPage();
    const initial=peer?2:1;
    if(peer){
      peer.setDefaultTimeout(5500);
      await peer.goto(page.url());
      await peer.locator(".sidebar-pai-main").first().click();
      await peer.locator(".chat-scroll .attachment-image img").first().waitFor();
      assert.equal(before,initial);
      await page.bringToFront();
    }
    if(app){
      // A previous process may have quit before finishing account cleanup.
      const orphan="paico.media."+"f".repeat(64);
      await page.evaluate(key=>new Promise((resolve,reject)=>{
        localStorage.setItem(key,JSON.stringify({time:1,positions:[]}));
        const request=indexedDB.open(key,1);
        request.onupgradeneeded=()=>request.result.createObjectStore("copies").put(new Blob(["previous account"]),"old");
        request.onsuccess=()=>{request.result.close();resolve();};
        request.onerror=reject;
      }),orphan);
      assert.equal(await stores(),1);
      await page.reload();
      await loc(".host-onboarding").waitFor({state:"hidden"});
      await mainRow.locator(".sidebar-pai-main").click();
      await loc(".chat-scroll .attachment-image img").first().waitFor();
      assert.equal(before,1,"desktop reopening must use its authorized copy");
      assert.equal(await stores(),0);
      assert.equal(await page.evaluate(key=>localStorage.getItem(key),orphan),null);
      await button(page,"设备").first().click();
      await loc(".device-local").first().click();
      await loc(".node-detail-scroll .storage-entry").filter({hasText:"KB"}).waitFor();
      await shot("device");
      await loc(".node-detail-scroll .storage-entry").click();
      const storage=loc(".storage-view");
      await storage.getByText("本机文件 32 KB",{exact:true}).first().waitFor();
      await shot("storage");
      await button(storage,"清理临时缓存").click();
      await storage.getByText("暂无缓存",{exact:true}).waitFor();
      await storage.locator(".storage-row").first().click();
      await storage.locator(".storage-topic").first().click();
      await button(storage,"清理本机文件缓存").click();
      const confirm=loc("dialog.storage-confirm[open]");
      await confirm.waitFor();
      await shot("files");
      await page.keyboard.press("Escape");
      await confirm.waitFor({state:"hidden"});
      assert.equal(removed,false);
      await button(storage,"清理本机文件缓存").click();
      await confirm.waitFor();
      await button(confirm,"清理 32 KB").click();
      await storage.getByText("暂无缓存",{exact:true}).waitFor();
      assert.equal(removed,true);
      assert.equal(await loc(".toast").filter({hasText:"已释放"}).count(),1);
      assert.equal(calls,0);
      await button(page,"对话").first().click();
      await checkCards(4);
      await loc(".reload-picture").waitFor();
      assert.equal(before,1);
    }else{
      if(mobile)await button(page,"打开 对话列表").click();
      await button(page,"我的").first().click();
      await button(page,mobile?"账号中心":"账号").click();
      const account=loc(".account-center-modal");
      await button(account,"管理聊天记录").click();
      const history=account.locator(".storage-view");
      await history.locator("h1").filter({hasText:"管理聊天记录"}).waitFor();
      assert.doesNotMatch(await history.innerText(),/缓存|当前浏览器|本机文件|0 B/);
      await shot("history");
      await history.locator(".storage-row").first().click();
      await button(history,"删除派派").click();
      const remove=loc("dialog.member-delete-modal[open]");
      await remove.waitFor();
      assert.match(await remove.innerText(),/长期记忆/);
      assert.equal(await button(remove,"删除").isDisabled(),true);
      await button(remove,"取消").click();
      await history.locator(".storage-topic").nth(1).click();
      await button(history,"删除话题").click();
      await button(loc("dialog.storage-confirm[open]"),"取消").click();
      await button(account,"关闭").click();
    }
    main.revision=8;main.messages.push(picture("after",8));
    await page.reload();
    if(mobile||app)await mainRow.locator(".sidebar-pai-main").click();
    if(app){
      await loc(".chat-scroll .reload-picture").first().waitFor();
      await loc(".chat-scroll .attachment-image img").first().waitFor();
      assert.equal(before,initial);assert.equal(after,1);
      await shot("placeholder");
      offline=true;
      await loc(".chat-scroll .reload-picture").first().click();
      await loc(".chat-scroll .reload-picture").filter({hasText:"来源电脑离线，稍后再试"}).waitFor();
      assert.equal(before,initial+1);
      await shot("offline");
      offline=false;
      await page.evaluate(()=>window.dispatchEvent(new Event("online")));
      await loc(".chat-scroll .reload-picture").filter({hasText:"重试"}).waitFor();
      assert.equal(before,initial+1);
      await loc(".chat-scroll .reload-picture").first().click();
      await loc(".chat-scroll .reload-picture").filter({hasText:"正在加载…"}).waitFor();
      await shot("loading");
      retry.resolve();
    }
    await loc(".chat-scroll .attachment-image img").nth(1).waitFor();
    assert.equal(before,initial+(app?2:1));
    assert.equal(after,1);
    if(!app){
      assert.equal(await stores(),0);
      assert.equal(await loc(".reload-picture").count(),0);
      assert.deepEqual(await page.evaluate(()=>[...Object.keys(localStorage),...Object.keys(sessionStorage)].filter(k=>k.startsWith("paico.media."))),[]);
    }
    await loc(".chat-scroll .attachment-image img").nth(1).click();
    const preview=loc(".attachment-preview-modal");
    await button(preview,"更多").click();
    await button(page,"下载").waitFor();
    await shot("download");
    if(app){
      const path=join(profile.userData,"saved.png");
      const task=await browser.evaluateHandle(({BrowserWindow},path)=>({
        done:new Promise(resolve=>{
          setTimeout(()=>resolve("timeout"),5500).unref();
          BrowserWindow.getAllWindows()[0].webContents.session.once("will-download",(_,item)=>{
            item.setSavePath(path);
            item.once("done",(_,state)=>resolve(state));
          });
        })
      }),path);
      await button(page,"下载").click();
      assert.equal(await task.evaluate(task=>task.done),"completed");
      assert.deepEqual(readFileSync(path),pixel);
    }else{
      const [file]=await Promise.all([page.waitForEvent("download"),button(page,"下载").click()]);
      assert.equal(await file.failure(),null);
      assert.deepEqual(readFileSync(await file.path()),pixel);
      await file.delete();
    }
    await page.keyboard.press("Escape");
    if(await preview.isVisible())await button(preview,"返回对话").click();
    const details=loc(mobile?".phone-pai":".bot-panel:visible");
    const openDetails=async()=>{
      if(!await details.isVisible())await button(page,mobile?"展开 派派详情":"展开派派详情").click();
    };
    await openDetails();
    await button(details,"派派更多操作").click();
    const menu=loc(".agent-menu");
    await menu.waitFor();
    const manage=app?"管理聊天记录与文件":"管理聊天记录";
    assert.deepEqual((await menu.locator("button").allTextContents()).map(s=>s.trim()),["修改名称","更换头像","编辑简介",manage,"删除"]);
    await shot("menu");
    await button(menu,manage).click();
    const view=details.locator(".storage-view");
    await view.locator(".storage-topic").first().waitFor();
    assert.match(await view.locator(".storage-topic").first().innerText(),/主会话/);
    await shot("topics");
    await view.locator(".storage-topic").first().click();
    if(!app)assert.doesNotMatch(await view.innerText(),/缓存|当前浏览器|本机文件|0 B|删除话题/);
    await shot("detail");
    await view.locator(".storage-danger").click();
    const dialog=loc("dialog.storage-confirm[open]");
    await dialog.waitFor();
    assert.match(await dialog.innerText(),/所有设备.*长期记忆/);
    assert.equal(await dialog.locator("button:focus").innerText(),"取消");
    assert.equal(calls,0);
    await page.waitForFunction(()=>!document.querySelector("dialog.storage-confirm button.danger")?.disabled);
    await shot("confirm");
    for(const key of ["Tab","Shift+Tab"])for(const label of ["清空记录","取消"]){
      await page.keyboard.press(key);
      assert.ok(await dialog.evaluate(el=>document.hasFocus() && el.contains(document.activeElement)));
      assert.equal(await dialog.locator("button:focus").innerText(),label);
    }
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"hidden"});
    assert.ok(await view.locator(".storage-danger").evaluate(el=>document.activeElement===el));
    assert.equal(calls,0);
    await view.locator(".storage-danger").click();
    await button(dialog,"清空记录").click();
    await dialog.waitFor({state:"hidden"});
    assert.equal(calls,1);
    await view.getByText("暂无聊天记录").waitFor();
    assert.equal(await loc(".chat-scroll .attachment-image,.chat-scroll .cleared-file").count(),0);
    if(peer){
      const requests=before+after;
      await peer.reload();
      await peer.locator(".sidebar-pai-main").first().click();
      await peer.locator(".chat-scroll").waitFor();
      assert.equal(await peer.locator(".chat-scroll .attachment-image,.chat-scroll .cleared-file").count(),0);
      assert.equal(before+after,requests);
      await peer.close();
    }
    await shot("cleared");
    await view.locator(".storage-back").click();
    await view.locator(".storage-back").click();
    await button(details,"话题").click();
    await details.locator(".topic-more").first().click();
    await button(menu,"删除话题").click();
    await dialog.waitFor();
    assert.match(await dialog.innerText(),/长期记忆/);
    assert.match(await dialog.innerText(),/离线设备/);
    await shot("delete");
    await button(dialog,"取消").click();
    await page.evaluate(()=>localStorage.setItem("skiff.language","en"));
    await page.reload();
    await mainRow.locator(".sidebar-pai-main").click();
    if(!await details.isVisible())await page.getByRole("button",{name:/Expand Pai Details/i}).first().click();
    await button(details,"More Pai actions").click();
    await button(menu,app?"Manage chats and files":"Manage chat history").click();
    await view.locator(".storage-topic").first().click();
    await view.getByText("No chat history").waitFor();
    await shot("english");
    if(app){
      const root=join(await browser.evaluate(({app})=>app.getPath("sessionData")),"media-cache");
      await page.evaluate(()=>window.skiffDesktop.clearAuthSession());
      assert.deepEqual(readdirSync(root),[]);
      await page.waitForFunction(async()=>!(await indexedDB.databases()).some(db=>db.name.startsWith("paico.media.")));
    }
    assert.deepEqual(unexpected,[]);
    console.log("PASS", name);
  } catch (error) {
    if(unexpected.length)console.error("Unexpected operations",unexpected);
    await page?.screenshot({path:join(out,name+"-failed.png"), timeout:2000}).catch(()=>{});
    throw error;
  } finally {
    await browser?.close();
    relay?.close();
    if (profile) profile.cleanup();
    if(ws){ws.clients.forEach(socket=>socket.terminate());ws.close();}
    server.closeAllConnections();
    server.close();
  }
}

(async()=>{
  const cases=selectCases([["chrome",390],["chrome",820],["chrome",1360],["electron",1240]]
    .flatMap(row=>["light","dark"].map(theme=>[...row,theme])));
  const chrome=cases.some(row=>row[0]==="chrome") && await chromium.launch({channel:"chrome",args:["--use-mock-keychain"]});
  try {
    for(const [platform,width,theme] of cases){
      if(platform==="electron")await check(platform,width,theme,chrome,true);
      await check(platform,width,theme,chrome);
    }
  }
  finally {if(chrome)await chrome.close();}
})().catch(error=>{console.error(error);process.exitCode=1});
