/*
 * 在 apps/web 运行，NODE_PATH 指向装有 Playwright 的目录，安装 Chrome。
 * Chrome 可指定 RESOURCE_SITE="$SKIFF_QA_DIR/site" 对应 Vite 构建的 --outDir。
 * VITE_MODE=remote VITE_API_BASE=/ npm run build && (cd ../desktop && npm run build)
 * 单动作只启动一个客户端，换 RESOURCE_PLATFORM=electron 即为 Electron 真窗口。
 * RESOURCE_PLATFORM=chrome node --test --test-name-pattern='^messages/files/preview$' src/components/MessageResource.audit.cjs
 * RESOURCE_PLATFORM=electron node --test --test-name-pattern='^messages/files/batch$' src/components/MessageResource.audit.cjs
 * RESOURCE_PLATFORM=chrome node --test --test-name-pattern='^messages/transfer/retry$' src/components/MessageResource.audit.cjs
 * RESOURCE_PLATFORM=electron node --test --test-name-pattern='^messages/artifact/version$' src/components/MessageResource.audit.cjs
 * 核对命中指定名称、tests 1、pass 1、skipped 0 和当次截图，零命中无效。
 * 分别核对链接与键盘预览、ZIP 和离线项、仅失败子集再次确认、版本与无执行源码。
 * 每项独立回环服务、合成登录和临时 profile，记录在 tests/.runs/。推荐根目录单动作入口：
 * python3 tests/run.py ui/chat/message-resource.audit.cjs chrome light files/preview
 * 逐张检查长名扩展名、错误与按钮热区、弹窗边界、源码滚动与时间位置。
 * 可选 RESOURCE_THEME=light|dark RESOURCE_LANG=zh|en RESOURCE_WIDTH=390|1280。
 * 本机 TestMessageResourcePreview 打印的 Synthetic message snapshot URL 放入 RESOURCE_SNAPSHOT。
 * RESOURCE_PLATFORM=chrome node --test --test-name-pattern='^messages/live/download$' src/components/MessageResource.audit.cjs
 * 同上替换为 messages/live/version 或 messages/live/move，分别核对作品源码和移动确认后的原卡。
 * move 仅对新启动的合成服务运行一次，换端前重启。代理检查合成登录后移除所有身份头。
 * 单独选 messages/artifact/reconnect 检查断线补同步与乱序旧版，
 * messages/files/switch 检查读取期间切换账号后无旧预览、无错位或重复卡。
 * messages/artifact/download 检查选中的旧版原字节下载，没有自动打开。
 * messages/files/image 检查 PNG 签名解码、缩放和全屏返回后草稿、焦点与锚点。
 * messages/live/partial 检查本机服务实际部分失败和可重试状态。
 * messages/transfer/outcomes 逐行核对送达、源文件保留、结果未明、设备忙和配额，不可误重发。
 * messages/transfer/copyRetry 检查复制重试直接运行，messages/transfer/conflict 检查 409 后刷新原卡、设备忙提示且不重发。
 * messages/files/boundary 检查 10 项完整 ZIP 和尾项操作，messages/artifact/boundary 检查第 50 版全文和滚动。
 */
const {test} = require("node:test");
const assert = require("node:assert/strict");
const {createServer} = require("node:http");
const {once} = require("node:events");
const {execFileSync} = require("node:child_process");
const {mkdtempSync,realpathSync,readFileSync,openSync,readSync,closeSync,statSync} = require("node:fs");
const {resolve,join,sep} = require("node:path");
const {chromium,_electron} = require("playwright");
const {unzipSync} = require("fflate");
const workspace = require("../../../../packages/protocol/testdata/host-v1/http.json").complete.body;
const desktop = process.env.RESOURCE_PLATFORM === "electron";
assert.ok(["chrome","electron"].includes(process.env.RESOURCE_PLATFORM));
const tests = resolve(__dirname,"../../../../tests");
const root = realpathSync(process.env.SKIFF_QA_DIR || execFileSync("python3",[join(tests,"run.py"),"--start"],{encoding:"utf8"}).trim());
assert.ok(root.startsWith(join(tests,".runs")+sep));
const base = resolve(__dirname,"../../../desktop");
const {resolveDesktopTestUserData,assertDesktopUserData} = require(join(base,"test/auth-session-harness.cjs"));
const file = {id:"f",preview_kind:"text",name:"report.txt",node_id:"mac",device_name:"Mac",size_bytes:5,mime_type:"text/plain"};
const hostile = '<svg onload="window.escaped=true"><script>fetch(\'/leak\')</script><image href="/leak"/></svg>';
const payload = [null,"old",hostile];
const pixel = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAKAAAABQCAIAAAARP+ljAAAA3UlEQVR4nO3YQQnAQBAEwVUaAZEbF5dfHJyKcNAUlICB/s2s9yNsji/gVwLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRwncJzAcQLHCRw31/0QJnCcwHECxwkcJ3CcwHECxwkc58mKEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4DiB4wSOEzhO4LgNmdLDbqCqimsAAAAASUVORK5CYII=","base64");
const inlineHTML = `<!doctype html><style>
body{margin:0;padding:20px;border-radius:12px;font:16px system-ui;background:#223458;color:white}
button{display:block;margin-top:14px;border:0;border-radius:20px;padding:10px 20px}
svg{vertical-align:middle;margin-right:12px;transition:transform .2s}body.active svg{transform:translateX(5px)}
</style><svg width="28" height="28"><circle fill="#9cecd0" cx="14" cy="14" r="12"/></svg>Studio / Motion
<button onclick="document.body.classList.toggle('active');this.textContent='Active'">Start</button>
<script>fetch('/leak').catch(()=>document.body.dataset.blocked='yes')</script>`;
const files = {kind:"files",items:[file]};
const now = new Date().toISOString();
const fixtureOwner = "f".repeat(32);
async function liveFixture(kind, partial) {
  const url = process.env.RESOURCE_SNAPSHOT || "";
  assert.match(url,/^http:\/\/127\.0\.0\.1:\d+\/api\/v1\/sessions\/[\w-]+\/messages$/);
  const get = path=>fetch(new URL(url).origin+path,{redirect:"error"});
  const snapshot = await (await fetch(url,{redirect:"error"})).json();
  const message = snapshot.items.find(m=>m.role==="assistant" && (kind==="transfer"
    ? m.resource_card?.kind===kind && (partial ? m.resource_card.status==="partial" :
        m.resource_card.operation==="move" && m.resource_card.status==="pending")
    : m.resource_links?.some(card=>card.kind===kind)));
  assert.ok(message,"No matching synthetic message");
  const card = message.resource_card ?? message.resource_links.find(item=>item.kind===kind);
  if(kind==="transfer") assert.equal(card.id,message.id);
  else assert.notEqual(card.id,message.id);
  assert.match(card.id,/^[\w-]+$/);
  const path = "/api/v1/message-resources/"+card.id;
  for (const item of card.items||[]) assert.match(item.id,/^[\w-]+$/);
  const allow = new Set([path,...(card.items||[]).flatMap(i=>["","?preview=1"].map(query=>path+"/files/"+encodeURIComponent(i.id)+query)),
    ...(card.versions||[]).map(v=>path+"/versions/"+v.version)]);
  for(const files of message.resource_links??[])if(files.kind==="files")for(const f of files.items){
    const file="/api/v1/message-resources/"+files.id+"/files/"+encodeURIComponent(f.id);
    allow.add(file);
    allow.add(file+"?preview=1");
  }
  let owner=fixtureOwner;
  if(kind==="artifact"){
    const latest=card.versions.at(-1);
    const route=path+"/versions/"+latest.version+"/canvas?reply_id="+encodeURIComponent(message.id);
    const grant=await (await get(route)).json();
    assert.equal(grant.session_id,new URL(url).pathname.split("/")[4]);
    assert.equal(grant.message_id,card.id);
    assert.equal(grant.mode,"standalone");
    assert.match(grant.owner,/^[\w-]+$/);
    owner=grant.owner;
    workspace.onboarding.first_session_id=grant.session_id;
    allow.add(route);
  }
  async function forward(resource,method,body) {
    if (method==="POST") {
      assert.equal(kind,"transfer");
      assert.equal(resource,path+"/confirm");
      assert.deepEqual(JSON.parse(body),{rev:card.rev});
    } else assert.ok(method==="GET" && allow.has(resource));
    return fetch(new URL(url).origin+resource,{method,redirect:"error",...(body?{body,headers:{"Content-Type":"application/json"}}:{})});
  }
  return {message,card,path,get,forward,owner,user:snapshot.items.find(m=>m.role==="user")};
}
function fixture(card, lang, live, scenario, gallery) {
  const calls = [], clients = new Set();
  let sequence = 0, release;
  function message(card) {
    const summary=lang==="zh"?"请查看这份报告。":"Here is the report.";
    const row={id:card.id,role:"assistant",status:"sent",created_at:now,content:summary};
    if (card.kind==="transfer" || scenario.endsWith("/legacy") ||
        card.versions?.length>1 || scenario==="artifact/reconnect") return {...row,resource_card:card};
    const base="/api/v1/message-resources/"+card.id;
    const links=card.kind==="files"
      ? card.items.map(f=>(scenario==="files/image"?"!":"")+"["+f.name+"]("+base+"/files/"+f.id+")")
      : card.versions.map(v=>"["+v.name+"]("+base+"/versions/"+v.version+")");
    return {...row,id:"reply",resource_links:[card],content:[summary,...links].join("\n\n")};
  }
  function publish(next, type) {
    card = next;
    if (live) live.message.resource_card = next;
    for (const client of clients) {
      if (!type) { client.end(); continue; }
      const event = {type,event_id:String(++sequence),user_id:live?.owner??fixtureOwner,resource_type:"session",resource_id:workspace.onboarding.first_session_id,payload:{}};
      client.write("event: "+type+"\ndata: "+JSON.stringify(event)+"\n\n");
    }
  }
  const server = createServer(async (req,res) => {
    const path = new URL(req.url,"http://localhost").pathname;
    const json = (data,status=200) => res.writeHead(status,{"Content-Type":"application/json","Cache-Control":"no-store"}).end(JSON.stringify(data));
    if (path === "/oauth2/browser-session") return json({protocol_version:1,active:true});
    const switched = req.headers.authorization === "Bearer synthetic-two";
    if (!switched && req.headers.authorization !== "Bearer synthetic") return json({},401);
    const name = lang === "en" ? "Review" : "交付检查";
    const session = {id:workspace.onboarding.first_session_id,is_main:true,title:name,status:"idle",bot_id:workspace.onboarding.first_bot_id,updated_at:now,last_message_at:now,
      messages:scenario==="live/timeline"?[live.user,live.message]:[live ? live.message : message(switched ? {...card,items:[{...file,name:"second.txt"}]} : card)]};
    if (path === "/api/me") return json({subject:"fixture",user_id:switched?"e".repeat(32):live?.owner??fixtureOwner});
    if (/^\/api\/v1\/(?:pc\/)?workspace(?:\/delta)?$/.test(path)) return json({...workspace,capabilities:{canvas:1},cursor:"1",tasks:[],skills:[],workers:[],connectors:[],schedules:[],notifications:[],sessions:[session]});
    if (path === `/api/v1/bots/${session.bot_id}/topics`) return json({main_session:session,items:[],has_more:false});
    if (path === "/api/v1/workspace/streams") return json({streams:[]});
    if (path === "/notifications/stream") {
      clients.add(res);
      res.writeHead(200,{"content-type":"text/event-stream","cache-control":"no-cache"});
      res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      res.on("close",()=>clients.delete(res)); return;
    }
    if (!path.startsWith("/api/v1/message-resources/")) return json([]);
    const suffix = path.slice(("/api/v1/message-resources/"+card.id+"/").length);
    let body = "";
    for await (const chunk of req) body+=chunk;
    calls.push([req.method,suffix,body]);
    if (req.headers.cookie) return json({},403);

    if(scenario==="files/legacy" && req.method==="GET" && req.url==="/api/v1/message-resources/"+card.id)
      return json({...card,items:[file,card.items[1]]});
    if (scenario==="transfer/conflict" && req.method==="GET" && path==="/api/v1/message-resources/"+card.id)
      return json({...card,rev:card.rev+1,status:"completed",items:card.items.map(i=>({...i,status:"completed",retryable:false}))});
    if (!live && !path.startsWith("/api/v1/message-resources/"+card.id+"/")) return json({},403);
    if (live) {
      try {
        const upstream = await live.forward(req.url,req.method,body);
        const bytes = Buffer.from(await upstream.arrayBuffer());
        res.writeHead(upstream.status,{"cache-control":"no-store","content-type":upstream.headers.get("content-type")||"application/octet-stream"});
        return res.end(bytes);
      } catch { return json({},502); }
    }
    if(scenario==="artifact/legacy" && suffix==="versions/1")return res.end(inlineHTML);
    if(scenario==="artifact/inline"){
      if(suffix==="versions/1/canvas" && req.url.endsWith("?reply_id=reply"))return json({schema:1,owner:fixtureOwner,session_id:session.id,message_id:card.id,
        version:1,mode:"standalone",assets:[],state:{},state_rev:0,delivered_rev:0,edit_id:"",saved_at:null,surface:[],
        expires_at:new Date(Date.now()+240000).toISOString(),html:inlineHTML,size_bytes:Buffer.byteLength(inlineHTML),
        sha256:require("node:crypto").createHash("sha256").update(inlineHTML).digest("hex")});
      if(suffix==="versions/1")return res.end(inlineHTML);
      return json({},403);
    }
    if(gallery)return gallery.send(req,res,suffix,json);
    if(scenario.startsWith("files/") && !["files/reveal","files/batch","files/boundary","files/image"].includes(scenario) &&
        new URL(req.url,"http://localhost").search !== (["files/preview","files/legacy","files/switch","files/offline"].includes(scenario)?"?preview=1":""))
      return json({},400);
    if (suffix === "files/off") return json({code:"NODE_OFFLINE"},503);
    if (scenario==="files/switch") await new Promise(resolve=>{release=resolve;});
    if (suffix === "retry" || suffix === "confirm") {
      if (scenario==="transfer/conflict") return json({code:"BUSY"},409);
      const status = suffix === "retry" && card.operation==="move" ? "pending" : "running";
      card = {...card,rev:card.rev+1,status,items:card.items.map(i=>i.status==="completed"?i:{...i,status,retryable:false,error_code:undefined})};
      return json(card);
    }
    res.writeHead(200,{"Cache-Control":"no-store","Content-Type":suffix==="files/png"?"image/png":"text/plain","Content-Disposition":"attachment"});
    if (scenario==="files/boundary") return res.end(Buffer.alloc(20*1024**2,65));
    if (scenario==="artifact/boundary") return res.end("a".repeat(65536));
    res.end(suffix.startsWith("versions/") ? payload[Number(suffix.split("/")[1])] : suffix==="files/png" ? pixel : "hello");
  });
  return {server,calls,clients,publish,release:()=>release()};
}
async function dismissSetup(page) {
  await page.getByRole("button",{name:/^(暂不|Not now)$/}).click();
  await page.locator("dialog[open]").waitFor({state:"hidden"});
}
function audit(name, spec, action) {
  test("messages/"+name, {timeout:60000}, async t => {
    execFileSync("git",["check-ignore","-q",join(root,"check.png")]);
    assert.equal(execFileSync("git",["ls-files",root]).length,0);
    const dir = mkdtempSync(join(root,process.env.RESOURCE_PLATFORM+"-"+name.replace("/","-")+"-"));
    t.diagnostic(dir);
    const theme = process.env.RESOURCE_THEME || (desktop ? "dark" : "light");
    const lang = process.env.RESOURCE_LANG || (desktop ? "en" : "zh");
    const width = Number(process.env.RESOURCE_WIDTH || (desktop ? 1050 : 390));
    const live = name.startsWith("live/") && await liveFixture(spec.kind,name==="live/partial");
    const win=desktop && process.env.RESOURCE_WINDOWS==="1";
    const timeline=name==="live/timeline";
    const gallery = ["files/gallery","files/movie"].includes(name) && require("./ResourceFile.fixture.cjs")(name==="files/movie",dir,pixel);
    if (gallery) spec={kind:"files",items:gallery.items};
    const {server,calls,clients,publish,release} = fixture(live ? live.card : {schema:1,id:"m",rev:1,title:lang==="zh"?"设计稿":"Design",...spec},lang,live,name,gallery);
    server.listen(0,"127.0.0.1"); await once(server,"listening");
    const url = "http://127.0.0.1:"+server.address().port;
    let app,context,page,vite,profile;
    const offlineArgs=["--disable-background-networking","--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost"];
    const tmpdir = process.env.TMPDIR;
    const unexpected = [];
    try {
      if (desktop) {
        process.env.TMPDIR=dir;
        profile = resolveDesktopTestUserData();
        app = await _electron.launch({executablePath:require(join(base,"node_modules/electron")),
          args:[base,...offlineArgs,"--user-data-dir="+profile.userData,"--use-mock-keychain"],
          env:{...process.env,SKIFF_WEB_URL:"",SKIFF_GATEWAY_URL:url,SKIFF_RUNNER_BINARY:join(dir,"no-runner"),TMPDIR:dir}});
        await assertDesktopUserData(app,profile.userData);
        page = await app.firstWindow();
        context = app.context();
        await app.evaluate(({BrowserWindow},width)=>BrowserWindow.getAllWindows()[0].setContentSize(width,820),width);
      } else {
        process.env.VITE_GATEWAY_URL = url;
        const outDir = process.env.RESOURCE_SITE ? realpathSync(process.env.RESOURCE_SITE) : "dist";
        assert(outDir==="dist" || outDir.startsWith(root+sep));
        vite = await (await import("vite")).preview({build:{outDir},preview:{port:0,host:"127.0.0.1"}});
        context = await chromium.launchPersistentContext(join(dir,"profile"),{channel:"chrome",args:offlineArgs,headless:true,viewport:{width,height:820},
          // Playwright's blocker reads navigator.serviceWorker in every frame, including opaque sandboxes.
          hasTouch:timeline && width<768,
          serviceWorkers:timeline || gallery || name.startsWith("artifact/") || name==="live/version" ? "allow" : "block",acceptDownloads:true,downloadsPath:dir});
        page = context.pages()[0];
      }
      page.setDefaultTimeout(6500);
      // The real v2 fixture throws the number 1 inside its sandbox.
      page.on("pageerror",e=>unexpected.push(e.name==="" && e.message==="1" ? "throw 1" : e.name));
      page.on("request",req=>{
        const target = new URL(req.url());
        if (target.pathname === "/leak" || (["http:","https:"].includes(target.protocol) && target.hostname!=="127.0.0.1")) unexpected.push(target.protocol);
      });
      if (!desktop) await page.goto("http://127.0.0.1:"+vite.httpServer.address().port);
      await page.waitForLoadState();
      await page.addInitScript(({theme,lang})=>{
        if (self !== top) return;
        localStorage.setItem("skiff.theme",theme);
        localStorage.setItem("skiff.language",lang);
      },{theme,lang});
      if(name==="files/reveal" || win) {
        assert.ok(desktop);
        const origin=new URL(page.url()).origin;
        const next=app.waitForEvent("window");
        await app.evaluate(({BrowserWindow},width)=>{
          globalThis.fixture=new BrowserWindow({width,height:820,frame:false,webPreferences:{partition:"file-reveal"}});
          globalThis.fixture.loadURL("about:blank");
        },width);
        page=await next;
        page.setDefaultTimeout(8000);
        await page.addInitScript(({lang,theme,win})=>{
          if(self!==top)return;
          localStorage.setItem("skiff.theme",theme);
          localStorage.setItem("skiff.language",lang);
          window.reveals=[];
          window.skiffDesktop={
            ...(win?{windowChrome:{platform:"win32",immersive:true,titleBarHeight:42,controlsSide:"right",customWindowControls:true,insetLeft:0,insetRight:0},
              isWindowMaximized:async()=>false,onWindowMaximizedChanged:()=>()=>{},claimSetupHint:async()=>false}:{}),
            isDesktop:true,hostname:"Studio",serverSettings:async()=>({baseUrl:location.origin,clientId:"test"}),
            authSession:async()=>({token:"synthetic",loginId:"synthetic",email:"fixture@example.test",expiresAt:Date.now()+900000}),
            runnerStatus:async()=>({running:true,configured:true,node_id:"desk-1"}),
            configureRunner:async()=>({configured:true}),startRunner:async()=>({running:true}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>false,toolboxStatus:async()=>[],
            revealResourceFile:async(...args)=>{window.reveals.push(args);if(window.reveals.length>1)throw Error("NOT_FOUND");}
          };
        },{lang,theme,win});
        await page.goto(origin);
      } else {
        await page.evaluate(async desktop=>{
          const session = {token:"synthetic",loginId:"synthetic",email:"fixture@example.test",expiresAt:Date.now()+900000};
          if (desktop) {
            const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
            await window.skiffDesktop.storeAuthSession({...session,gateway:baseUrl,clientId});
          } else localStorage.setItem("skiff.auth.session",JSON.stringify(session));
        },desktop);
        await page.reload();
      }
      await page.locator("[data-auth-state=signed-in]").waitFor();
      const transfer=spec.kind==="transfer";
      const card = page.locator(transfer ? ".transfer-resource" : ".assistant-message:has([data-resource-id])");
      const panel = page.locator("dialog.preview-surface:modal");
      const links = card.locator("[data-resource-id]");
      if (width < 768) {
        const conversation=page.locator(".sidebar-pai-main:visible").first();
        await card.or(conversation).first().waitFor();
        if(!await card.count())await conversation.first().click();
      }
      await card.waitFor();
      await page.locator(':is(.chat-heading,.sidebar-pai-main) .sr-only').filter({hasText:/在线|Online/}).first().waitFor();
      assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
      assert.equal(await page.evaluate(()=>localStorage.getItem("skiff.language")),lang);
      if(desktop && !win && name!=="files/reveal")await dismissSetup(page);
      assert.equal(await card.count(),1);
      if(!timeline && !["files/image","files/legacy","live/download"].includes(name))assert.deepEqual(calls,[]);
      if(!transfer){
        assert.equal(await page.locator(".message-resource").count(),0);
        assert.equal(await panel.count(),0);
      }
      if (!live && name!=="artifact/inline") assert.ok((await page.locator(".assistant-message").innerText()).includes(lang==="zh"?"报告":"report"));
      const shot = async id => {
        if(await panel.count()){
          assert.ok(await panel.evaluate(dialog=>{
            const rect=dialog.getBoundingClientRect();
            const body=dialog.querySelector(".preview-body").getBoundingClientRect();
            const tools=dialog.querySelector(".preview-toolbar");
            return rect.width===innerWidth && rect.height===innerHeight &&
              Math.abs(body.bottom-innerHeight)<=1 && body.width===innerWidth &&
              tools.scrollWidth<=tools.clientWidth+1 &&
              tools.querySelector("bdi").offsetWidth>0 &&
              [...tools.querySelectorAll("button")].every(b=>b.offsetWidth>=44 && b.offsetHeight>=44);
          }),"Full viewport and complete toolbar");
        }
        assert.ok(await card.evaluate(e=>e.scrollWidth<=e.clientWidth+1));
        await page.screenshot({path:join(dir,id+".png"),animations:"disabled",scale:"css"});
      };
      const stop=timeline && process.env.RESOURCE_RECORD==="1" && await record(page,dir);
      try {
        await action({page,card,panel,links,calls,shot,lang,app,dir,live,publish,release,gallery});
      } finally {
        if(stop)await stop();
      }
      assert.deepEqual(unexpected,name==="live/version"?["throw 1"]:[]);
    } catch(error) {
      await page?.screenshot({path:join(dir,"failed.png"),timeout:2000}).catch(()=>{});
      throw error;
    } finally {
      clients.forEach(res=>res.end());
      server.closeAllConnections(); server.close();
      if (app) await app.close(); else await context?.close();
      profile?.cleanup();
      if (tmpdir === undefined) delete process.env.TMPDIR; else process.env.TMPDIR=tmpdir;
      await vite?.close();
    }
  });
}

audit("files/preview",files,async ({page,links,panel,calls,shot})=>{
  await links.focus();
  assert.ok(await links.evaluate(e=>e===document.activeElement));
  await page.keyboard.press("Enter");
  assert.equal(await panel.locator("pre").innerText(),"hello");
  assert.deepEqual(calls,[["GET","files/f",""]]);
  await shot("preview");
  await panel.getByRole("button",{name:/返回对话|Back to chat/}).press("Enter");
  assert.equal(await page.locator(".preview-surface").count(),0);
  assert.ok(await links.evaluate(e=>e===document.activeElement));
});

const longName = "../财务报表-Q4-Annual-review-detailed-financial-summary-final-revision.txt";
audit("files/boundary",{kind:"files",items:Array.from({length:10},(_,i)=>({...file,preview_kind:"none",id:"f"+i,name:i+".txt",size_bytes:20*1024**2}))},
  async ({page,links,panel,calls,shot,app,dir})=>{
    assert.equal(await links.count(),10);
    await links.last().click();
    const path=join(dir,"all.zip");
    await downloadTo(page,app,path,panel.getByRole("button",{name:/^(全部下载|Download all)$/}));
    assert.deepEqual(calls,Array.from({length:10},(_,i)=>["GET","files/f"+i,""]));
    const end=Buffer.alloc(22), size=statSync(path).size;
    assert.ok(size>200*1024**2);
    const fd=openSync(path,"r");
    try { assert.equal(readSync(fd,end,0,22,size-22),22); } finally { closeSync(fd); }
    assert.equal(end.readUInt32LE(0),0x06054b50);
    assert.equal(end.readUInt16LE(10),10);
    await shot("ten");
  });

audit("artifact/boundary",{kind:"artifact",versions:Array.from({length:50},(_,i)=>({name:"source.txt",version:i+1,mime_type:"text/plain",size_bytes:65536}))},
  async ({links,panel,calls,shot})=>{
    await links.click();
    assert.equal((await panel.locator("pre").textContent()).length,65536);
    assert.equal(await panel.locator("option").count(),50);
    assert.deepEqual(calls,[["GET","versions/50",""]]);
    await shot("fifty");
  });

audit("transfer/outcomes",{kind:"transfer",operation:"move",target_node_id:"cloud",target_name:"Cloud",status:"partial",
  items:[null,"SOURCE_RETAINED","DELIVERY_UNKNOWN","BUSY","CLOUD_STORAGE_QUOTA_EXCEEDED"].map((code,i)=>({
    ...file,id:"f"+i,name:["report","original","review","draft","archive"][i]+".txt",
    status:i?"failed":"completed",error_code:code||undefined,retryable:i<3}))},
  async ({card,calls,shot,lang})=>{
    assert.equal(await card.locator(".resource-name").count(),5);
    assert.equal(await card.locator("button").count(),0);
    const rows=lang==="zh"?["已完成","已送达，源文件保留","送达未确认，请先核对接收目录","设备忙","个人云空间不足，请清理文件后重试"]:
      ["Completed","Delivered, original retained","Delivery unconfirmed. Check the receiving folder first.","Device busy","Personal cloud storage is full. Delete files and try again."];
    for(const [i,text] of rows.entries()) assert.ok((await card.locator(".resource-row").nth(i+1).innerText()).includes(text));
    assert.deepEqual(calls,[]);
    await shot("outcomes");
  });

async function downloadTo(page, app, path, button) {
    if (app) await app.evaluate(({BrowserWindow},path)=>{
      globalThis.downloaded = new Promise(resolve=>(globalThis.fixture ?? BrowserWindow.getAllWindows()[0]).webContents.session.once("will-download",(_,item)=>{
        item.setSavePath(path);
        item.once("done",(_,state)=>resolve(state));
      }));
    },path);
    const download = !app && page.waitForEvent("download");
    await button.click();
    if (!app) await (await download).saveAs(path);
    else assert.equal(await app.evaluate(()=>globalThis.downloaded),"completed");
}
audit("files/batch",{kind:"files",items:[{...file,name:longName},{...file,id:"two",name:longName},{...file,id:"off"}]},
  async ({page,links,panel,calls,shot,app,dir,lang})=>{
    assert.equal(await links.count(),3);
    await links.first().click();
    await panel.locator("pre").waitFor();
    const path = join(dir,"download.zip");
    await downloadTo(page, app, path, panel.getByRole("button",{name:/^(全部下载|Download all)$/}));
    const feedback=page.locator('.toast[data-tone="error"]').filter({hasText:lang==="zh"?"已读取 2 项，1 项失败":"2 ready, 1 failed"});
    await feedback.evaluate(el=>Promise.all(el.getAnimations().map(animation=>animation.finished)));
    assert.ok((await feedback.boundingBox()).y<120);
    assert.match(await feedback.innerText(),lang==="zh"?/设备离线/:/Device offline/);
    assert.deepEqual(calls,["f","f","two","off"].map(id=>["GET","files/"+id,""]));
    const archive = unzipSync(readFileSync(path));
    assert.equal(Object.keys(archive).length,2);
    for (const [name,data] of Object.entries(archive)) {
      assert.match(name,/^[12]-[^/\\]+\.txt$/);
      assert.equal(Buffer.from(data).toString(),"hello");
    }
    await shot("partial");
  });

const copy={kind:"transfer",operation:"copy",target_node_id:"cloud",target_name:"Cloud",status:"failed",
  items:[{...file,status:"failed",retryable:true}]};
audit("transfer/copyRetry",copy,async ({page,card,calls,shot})=>{
  await card.locator("button.secondary").click();
  await card.getByText("0 B / 5 B").waitFor();
  assert.equal(await page.getByRole("dialog").count(),0);
  assert.deepEqual(calls,[["POST","retry",'{"rev":1}']]);
  await shot("copy");
});
audit("transfer/conflict",copy,async ({page,card,calls,shot,lang})=>{
  await card.locator("button.secondary").click();
  await card.getByText(lang==="zh"?"已完成":"Completed",{exact:true}).first().waitFor();
  const feedback=page.locator('.toast[data-tone="error"]').filter({hasText:lang==="zh"?"设备忙":"Device busy"});
  await feedback.evaluate(el=>Promise.all(el.getAnimations().map(animation=>animation.finished)));
  assert.deepEqual(calls,[["POST","retry",'{"rev":1}'],["GET","",""]]);
  assert.equal(await card.count(),1);
  assert.equal(await card.locator("button").count(),0);
  await shot("conflict");
});

audit("transfer/retry",{kind:"transfer",operation:"move",target_node_id:"cloud",target_name:"Cloud",status:"partial",
  items:[{...file,status:"completed",name:"done.txt"},{...file,id:"two",status:"failed",error_code:"NODE_OFFLINE",retryable:true}]},
  async ({page,card,calls,shot})=>{
    await card.locator("button.secondary").click();
    await card.locator("button.primary").waitFor();
    assert.doesNotMatch(await card.innerText(),/done.txt/);
    await card.locator("button.primary").click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    assert.match(await dialog.innerText(),/report.txt/);
    assert.deepEqual(calls,[["POST","retry",'{"rev":1}']]);
    await shot("confirm");
    await dialog.locator("button.danger").click();
    await card.getByText("0 B / 5 B").waitFor();
    assert.deepEqual(calls,[["POST","retry",'{"rev":1}'],["POST","confirm",'{"rev":2}']]);
    await shot("running");
  });

const artifact = {kind:"artifact",versions:[1,2].map(version=>({version,name:"design.svg",mime_type:"image/png",size_bytes:Buffer.byteLength(payload[version])}))};
audit("artifact/version",artifact, async ({page,links,panel,calls,shot})=>{
  await links.click();
  assert.equal(await panel.locator("pre").innerText(),hostile);
  assert.equal(await page.evaluate(()=>window.escaped),undefined);
  assert.equal(await panel.locator("iframe,script,image,img,object,a").count(),0);
  await shot("source-full");
  await panel.locator("select").selectOption("1");
  await panel.getByText("old",{exact:true}).waitFor();
  assert.deepEqual(calls,[["GET","versions/2",""],["GET","versions/1",""]]);
  await shot("version");
  await panel.getByRole("button",{name:/返回对话|Back to chat/}).click();
  await shot("source");
});

audit("artifact/download",artifact,async ({page,links,panel,app,calls,dir,shot})=>{
  await links.click();
  await panel.locator("pre").waitFor();
  await panel.locator("select").selectOption("1");
  await panel.getByText("old",{exact:true}).waitFor();
  const path = join(dir,"version.bin"), url=page.url();
  await downloadTo(page,app,path,panel.locator("button:has(.lucide-download)"));
  assert.equal(readFileSync(path,"utf8"),"old");
  assert.deepEqual(calls,[["GET","versions/2",""],["GET","versions/1",""],["GET","versions/1",""]]);
  assert.equal(page.url(),url);
  assert.equal(page.context().pages().length,1);
  await shot("download");
});

audit("files/image",{kind:"files",items:[{...file,id:"png",preview_kind:"image",name:"pixel.png",size_bytes:pixel.length}]},
  async ({page,card,panel:full,shot,calls,app,dir})=>{
    const draft = page.locator(".composer textarea");
    await draft.fill("A draft");
    const chat = page.locator(".chat-scroll");
    const anchor = await chat.evaluate(e=>e.scrollTop);
    const trigger = card.locator(".inline-result-image");
    await trigger.locator("img").waitFor();
    assert.equal(await trigger.locator("img").evaluate(el=>el.naturalWidth),160);
    await shot("inline");
    await trigger.press("Enter");
    const image=full.locator("img");
    await image.waitFor();
    assert.equal(await image.evaluate(img=>img.naturalWidth),160);
    assert.match(await image.getAttribute("src"),/^blob:/);
    await full.locator("button:has(.lucide-plus)").click();
    await shot("image-full");
    assert.deepEqual(calls,[["GET","files/png",""]]);
    const path=join(dir,"image.png");
    await downloadTo(page,app,path,full.locator("button:has(.lucide-download)"));
    assert.deepEqual(readFileSync(path),pixel);
    await page.keyboard.press("Escape");
    await full.waitFor({state:"detached"});
    assert.ok(await trigger.evaluate(e=>e===document.activeElement));
    assert.equal(await chat.evaluate(e=>e.scrollTop),anchor);
    assert.equal(await draft.inputValue(),"A draft");
    assert.deepEqual(calls,[["GET","files/png",""],["GET","files/png",""]]);
    await shot("image");
  });

audit("live/partial",{kind:"transfer"},async ({card,live,shot,lang})=>{
  assert.equal(await card.locator(".resource-name").count(),live.card.items.length);
  assert.match(await card.innerText(),lang==="zh"?/部分失败/:/Partially failed/);
  assert.equal(await card.locator("button.secondary").count(),Number(live.card.items.some(i=>i.retryable)));
  await shot("partial");
});

audit("live/download",{kind:"files"},async ({page,card,calls,shot,app,dir,live})=>{
  await card.locator(`[data-resource-id="${live.card.id}"]`).first().click();
  const panel=page.locator("dialog:modal");
  await panel.locator(".markdown, pre").first().waitFor();
  const item = live.card.items[0];
  const suffix = "files/"+encodeURIComponent(item.id);
  const response = await live.get(live.path+"/"+suffix);
  assert.equal(response.status,200);
  const bytes = Buffer.from(await response.arrayBuffer());
  assert.equal(bytes.length,item.size_bytes);
  const path = join(dir,"saved.bin");
  await downloadTo(page,app,path,panel.locator("button:has(.lucide-download)"));
  assert.deepEqual(readFileSync(path),bytes);
  assert.deepEqual(calls,[["GET",suffix,""],["GET",suffix,""]]);
  await shot("saved");
});
audit("live/version",{kind:"artifact"},async ({card,panel,calls,shot,live})=>{
  assert.equal(live.card.versions.length,1);
  const [version]=live.card.versions;
  assert.ok(version.version>1);
  await card.locator(`[data-resource-id="${live.card.id}"]`).click();
  const suffix = "versions/"+version.version;
  const content = await (await live.get(live.path+"/"+suffix)).text();
  const frame=panel.locator("iframe.artifact-page");
  await frame.contentFrame().frameLocator("iframe").getByRole("heading",{name:"v2"}).waitFor();
  await fillsBody(frame);
  await shot("preview");
  await panel.getByRole("button",{name:/^(查看源码|View source)$/}).click();
  await panel.locator("pre").filter({hasText:content}).waitFor();
  assert.equal(await panel.locator("pre").textContent(),content);
  assert.equal(await panel.locator("select").count(),0);
  assert.deepEqual(calls,[["GET",suffix+"/canvas",""],["GET",suffix,""]]);
  await shot("version");
  await panel.getByRole("button",{name:/返回对话|Back to chat/}).click();
  await panel.waitFor({state:"detached"});
  await card.locator(`[data-resource-id="${live.card.id}"]`).waitFor();
});
audit("live/move",{kind:"transfer"},async ({page,card,calls,shot,live,publish,lang})=>{
  await card.locator("button.primary").click();
  await shot("confirm");
  assert.deepEqual(calls,[]);
  await page.getByRole("dialog").locator("button.danger").click();
  await card.locator("button.primary").waitFor({state:"detached"});
  assert.deepEqual(calls,[["POST","confirm",JSON.stringify({rev:live.card.rev})]]);
  const after = await (await live.get(live.path)).json();
  assert.ok(after.rev>live.card.rev && after.status!=="pending");
  assert.equal(await card.count(),1);
  await shot("updated");
  // The preview supplies real resource endpoints but no notification stream.
  // Wait for this synthetic transfer in the test process only.
  let refreshed = after;
  for (let attempt=0; attempt<30 && refreshed.status==="running"; attempt++) {
    await new Promise(resolve=>setTimeout(resolve,100));
    refreshed = await (await live.get(live.path)).json();
  }
  assert.equal(refreshed.status,"completed");
  publish(refreshed,"session.updated");
  await card.getByText(lang==="en"?"Completed":"已完成",{exact:true}).first().waitFor();
  assert.equal(await card.count(),1);
  assert.equal(await card.locator("button").count(),0);
  await shot("completed");
});

audit("artifact/reconnect",{kind:"artifact",versions:[{version:1,name:"design.html",size_bytes:3,mime_type:"text/html"}]},
  async ({page,card,publish,shot})=>{
    const report = rev=>({schema:1,id:"m",kind:"artifact",title:"Design",rev,
      versions:[{version:rev,name:"draft-"+rev+".html",size_bytes:3,mime_type:"text/html"}]});
    publish(report(3),"message.created");
    await card.locator(".inline-result-link[aria-label*=draft-3]").waitFor();
    const stale = page.waitForResponse(r=>r.url().includes("/workspace/delta"));
    publish(report(2),"session.updated");
    await stale;
    await shot("stale");
    assert.equal(await card.locator(".inline-result-link[aria-label*=draft-3]").count(),1);
    publish(report(4));
    await card.locator(".inline-result-link[aria-label*=draft-4]").waitFor();
    assert.equal(await card.count(),1);
    await shot("reconnected");
  });

audit("files/switch",files,async ({page,card,calls,shot,release})=>{
  await card.locator("[data-resource-id]").click();
  await page.locator('dialog:modal [role="status"]').waitFor();
  await shot("loading");
  await page.evaluate(async desktop=>{
    const next = {token:"synthetic-two",loginId:"second",email:"second@example.test",expiresAt:Date.now()+900000};
    if (desktop) {
      const {baseUrl,clientId}=await window.skiffDesktop.serverSettings();
      await window.skiffDesktop.storeAuthSession({...next,gateway:baseUrl,clientId});
    } else {
      const key="skiff.auth.session",oldValue=localStorage.getItem(key),newValue=JSON.stringify(next);
      localStorage.setItem(key,newValue);
      window.dispatchEvent(new StorageEvent("storage",{key,oldValue,newValue}));
    }
  },desktop);
  await card.getByText("second.txt",{exact:true}).waitFor();
  if(desktop)await dismissSetup(page);
  release();
  await shot("switched");
  assert.equal(await page.locator("pre,.preview-surface").count(),0);
  assert.equal(calls.length,1);
});

audit("files/gallery",files,async({page,links:previews,panel,shot,gallery})=>{
  assert.equal(await previews.count(),6);
  await shot("files");
  const draft=page.locator(".composer textarea");
  await draft.fill("A draft");
  for(const [i,selector] of [".markdown h1","img","canvas","pre"].entries()){
    await previews.nth(i).click();
    await panel.locator(selector).waitFor();
    assert.equal(await panel.locator("a,script,iframe,object,svg[onload]").count(),0);
    if(i===0)assert.equal(await panel.locator("img").count(),0);
    if(i===3)assert.match(await panel.innerText(),/1 MiB/);
    assert.ok(await panel.locator(".preview-toolbar .resource-name").evaluate(name=>
      name.lastChild.textContent.startsWith(".") && name.scrollWidth<=name.clientWidth+1));
    if(i===2){
      await panel.locator(".lucide-chevron-right").click();
      await panel.getByText("2 / 2",{exact:true}).waitFor();
      await panel.locator("canvas").waitFor();
      assert.ok(gallery.ranges.some(r=>r.status===206));
    }
    if(i===1||i===2){
      await panel.locator(".lucide-plus").click();
      await panel.locator(selector).waitFor();
      if(i===1)assert.ok(await panel.locator("img").evaluate(img=>{
        const box=img.getBoundingClientRect(), parent=img.parentElement;
        const origin=parent.getBoundingClientRect();
        return Math.abs(box.x+box.width/2-origin.x-parent.clientWidth/2)<2 &&
          Math.abs(box.y+box.height/2-origin.y-parent.clientHeight/2)<2;
      }));
      if(i===2)await panel.locator(".lucide-minus").click();
      await panel.locator(selector).waitFor();
    }
    await shot("full-"+i);
    await page.keyboard.press("Escape");
    await panel.waitFor({state:"detached"});
    assert.ok(await previews.nth(i).evaluate(e=>e===document.activeElement));
    assert.equal(await draft.inputValue(),"A draft");
  }
  await previews.nth(4).click();
  await panel.getByText(/下载后查看此文件|Download to view this file/).waitFor();
  assert.equal(await panel.locator("button:has(.lucide-download)").count(),1);
  await shot("unsupported");
  await page.keyboard.press("Escape");
  await previews.last().click();
  await panel.getByText(/访问权限已撤销|Access revoked/).waitFor();
  await shot("revoked");
});

audit("files/movie",files,async({page,card,shot,gallery})=>{
  await card.locator("[data-resource-id]").click();
  let cancelled=0;
  page.on("requestfailed",req=>{
    if(new URL(req.url()).pathname.endsWith("/files/clip"))cancelled++;
  });
  const video=page.locator("dialog:modal video");
  await video.evaluate(v=>v.play());
  await page.waitForFunction(()=>document.querySelector("video")?.currentTime>0.1);
  await video.evaluate(v=>v.pause());
  const box=await video.boundingBox();
  const timeline=box.y+box.height-22;
  await page.mouse.move(box.x+24,timeline);
  await page.mouse.down();
  await page.mouse.move(box.x+box.width*0.84,timeline,{steps:4});
  await page.mouse.up();
  await page.waitForFunction(()=>{const v=document.querySelector("video");return v.paused&&!v.seeking&&v.currentTime>30;});
  console.log("Dragged to",await video.evaluate(v=>v.currentTime));
  await shot("seek");
  assert.ok(gallery.ranges.some(r=>r.start>gallery.items[0].size_bytes/2));
  await page.keyboard.press("Escape");
  assert.equal(await page.locator("dialog:modal video").count(),0);
  const status=await page.evaluate(async()=>{
    return (await fetch("/api/v1/message-resources/m/files/clip?preview=1",{headers:{Authorization:"Bearer synthetic",Range:"bytes=999999999-999999999"}})).status;
  });
  assert.equal(status,416);
  assert.ok(gallery.ranges.filter(r=>r.status===206).every(r=>r.end-r.start<524288));
  console.log("Video ranges",gallery.ranges,"Aborted browser reads",cancelled);
});

audit("files/reveal",{kind:"files",items:[
  {...file,name:longName,node_id:"desk-1",device_name:"Mac Studio"},
  {...file,id:"remote",device_name:"Work laptop"}
]},async({page,links,panel,shot,calls,app,dir})=>{
  assert.equal(await links.count(),2);
  await links.first().click();
  const reveal=panel.getByRole("button",{name:/^(Show in folder|在文件夹中打开)/});
  await panel.locator("pre").waitFor();
  await reveal.click();
  assert.deepEqual(await page.evaluate(()=>window.reveals),[["m","f","desk-1"]]);
  await shot("local");
  await reveal.click();
  await page.getByText(/moved or deleted|移动或删除/).waitFor();
  assert.deepEqual(calls,[["GET","files/f",""]]);
  await shot("missing");
  await page.keyboard.press("Escape");
  await links.last().click();
  await panel.locator("pre").waitFor();
  assert.equal(await reveal.count(),0);
  const path=join(dir,"remote.txt");
  await downloadTo(page,app,path,panel.locator("button:has(.lucide-download)"));
  assert.equal(readFileSync(path,"utf8"),"hello");
  assert.deepEqual(calls,["f","remote","remote"].map(id=>["GET","files/"+id,""]));
});

audit("files/legacy",{kind:"files",items:[{...file,preview_kind:undefined},{...file,id:"other",preview_kind:"future"}]},
  async({page,links,panel,calls,shot})=>{
    assert.equal(await links.count(),2);
    await links.last().click();
    await panel.getByText(/下载后查看此文件|Download to view this file/).waitFor();
    await page.keyboard.press("Escape");
    await links.first().click();
    assert.equal(await panel.locator("pre").textContent(),"hello");
    assert.deepEqual(calls,[["GET","",""],["GET","files/f",""]]);
    await shot("legacy");
  });

audit("files/offline",files,async({page,links,panel,calls,shot})=>{
  await links.click();
  await panel.locator("pre").waitFor();
  await page.evaluate(()=>{
    Object.defineProperty(navigator,"onLine",{value:false,configurable:true});
    window.dispatchEvent(new Event("offline"));
  });
  await panel.waitFor({state:"detached"});
  await links.click();
  await page.getByText(/设备离线|Device offline/).first().waitFor();
  assert.equal(await panel.count(),0);
  assert.equal(calls.length,1);
  await shot("offline");
  await page.evaluate(()=>{
    delete navigator.onLine;
    window.dispatchEvent(new Event("online"));
  });
  await links.click();
  await panel.locator("pre").waitFor();
  assert.equal(calls.length,2);
});

async function fillsBody(frame) {
  assert.ok(await frame.evaluate(e=>{
    const rect=e.getBoundingClientRect();
    const parent=e.closest(".preview-body").getBoundingClientRect();
    return ["width","height","x","y"].every(key=>Math.abs(rect[key]-parent[key])<=1);
  }),"The web page must fill all space below the toolbar");
}

audit("artifact/legacy",{kind:"artifact",versions:[{name:"old.html",version:1,mime_type:"text/html",
  size_bytes:Buffer.byteLength(inlineHTML),canvas:{}}]},async({card,links,panel:dialog,calls,shot})=>{
    assert.equal(await card.locator("iframe").count(),0);
    await links.click();
    const frame=dialog.locator("iframe");
    assert.equal(await frame.getAttribute("sandbox"),"");
    const button=frame.contentFrame().getByRole("button");
    await button.click();
    assert.equal(await button.innerText(),"Start");
    await fillsBody(frame);
    await shot("static");
    await dialog.getByRole("button",{name:/^(源码|Source)$/}).click();
    assert.equal(await dialog.locator("pre").textContent(),inlineHTML);
    await dialog.getByRole("button",{name:/^(预览|Preview)$/}).click();
    await button.waitFor();
    assert.deepEqual(calls,[["GET","versions/1",""]]);
  });

audit("artifact/inline",{kind:"artifact",versions:[{name:"demo.html",version:1,mime_type:"text/html",
  size_bytes:Buffer.byteLength(inlineHTML),canvas:{schema:1,kind:"html",complete:true,mode:"standalone",assets:[]}}]},
  async ({page,links,panel,shot,calls,app,dir})=>{
    const frame=panel.locator("iframe.artifact-page");
    assert.equal(await frame.count(),0);
    await shot("reply");
    await links.click();
    await panel.waitFor();
    await frame.waitFor();
    assert.equal(await frame.getAttribute("sandbox"),"allow-scripts");
    const inner=frame.contentFrame().frameLocator("iframe");
    const button=inner.getByRole("button");
    await button.waitFor();
    assert.equal(await button.evaluate(()=>document.body.dataset.blocked),"yes");
    assert.ok(await button.evaluate(()=>{
      try { return !navigator.serviceWorker; } catch (e) { return e.name==="SecurityError"; }
    }));
    assert.ok(await button.evaluate(()=>!window.skiffDesktop&&!window.require&&!window.open&&!window.RTCPeerConnection&&origin==="null"));
    await button.click();
    assert.equal(await button.innerText(),"Active");
    await fillsBody(frame);
    await shot("full");
    assert.ok(calls.every(([method,path])=>method==="GET"&&path==="versions/1/canvas"));
    await panel.locator("button:has(.lucide-code-xml)").click();
    await panel.locator("pre").filter({hasText:inlineHTML}).waitFor();
    assert.equal(await panel.locator("pre").textContent(),inlineHTML);
    assert.equal(await page.locator("dialog.preview-surface:modal").count(),1);
    await shot("source");
    await panel.locator("button:has(.lucide-eye)").click();
    await button.waitFor();
    const path=join(dir,"original.bin");
    await downloadTo(page,app,path,panel.locator("button:has(.lucide-download)"));
    assert.equal(readFileSync(path,"utf8"),inlineHTML);
    assert.equal(await button.innerText(),"Active");
    await button.evaluate(()=>{location.href="/leak"});
    await panel.getByRole("button",{name:/^(重新载入预览|Reload preview)$/}).waitFor();
    assert.equal(await frame.count(),0);
  });

// Capture the isolated test renderer only. Both the page and the desktop
// branch use the same browser screencast, including the full-window viewer.
async function record(page,dir){
  const cdp=await page.context().newCDPSession(page);
  const frames=[];
  function receive({sessionId,data,metadata}){
    const ack=cdp.send("Page.screencastFrameAck",{sessionId});
    frames.push({time:metadata.timestamp,data,ack});
  }
  cdp.on("Page.screencastFrame",receive);
  await cdp.send("Page.startScreencast",{format:"jpeg",quality:85});
  return async()=>{
    await cdp.send("Page.stopScreencast");
    cdp.off("Page.screencastFrame",receive);
    await Promise.all(frames.map(f=>f.ack));
    await cdp.detach();
    const {writeFileSync,unlinkSync}=require("node:fs");
    const inputs=frames.map(({time,data},i)=>{
      writeFileSync(join(dir,i+".jpg"),Buffer.from(data,"base64"));
      return "file "+i+".jpg\nduration "+(i+1<frames.length ? Math.max(.01,frames[i+1].time-time) : .4);
    });
    writeFileSync(join(dir,"frames.txt"),inputs.join("\n"));
    execFileSync("ffmpeg",["-v","error","-f","concat","-i","frames.txt","-vf","pad=ceil(iw/2)*2:ceil(ih/2)*2,fps=25,format=yuv420p",
      "-c:v","libx264","-preset","veryfast","-movflags","+faststart","interaction.mp4"],{cwd:dir});
    for(const i of frames.keys())unlinkSync(join(dir,i+".jpg"));
    unlinkSync(join(dir,"frames.txt"));
  };
}

audit("live/timeline",{kind:"artifact"},async({page,card,panel,live,shot,dir,app,calls})=>{
  const v=live.card.versions.at(-1),{points,initial}=v.timeline;
  const files=live.message.resource_links.flatMap(c=>c.items??[]);
  const range=card.locator(".media-cover input");
  const controls=card.locator(".media-controls button");
  const plot=card.locator(".media-plot");
  const close=()=>panel.getByRole("button",{name:/^(Back to chat|返回对话)$/}).click();
  const place=async e=>{
    await e.evaluate(node=>node.scrollIntoView({block:"center",behavior:"instant"}));
    await e.waitFor();
    await page.evaluate(()=>document.fonts.ready);
  };
  const loaded=async image=>{
    await image.waitFor();
    await image.evaluate(e=>e.decode());
  };
  const cover=card.locator(".media-cover img");
  const thumbs=card.locator(".reply-pair img");
  await place(range);
  await loaded(cover);
  assert.ok(await cover.evaluate(img=>img.width>510 ||
    getComputedStyle(img).objectFit==="cover" && Math.abs(img.height-img.parentElement.clientHeight)<2),
    "compact interactive cover fills its bounds");
  assert.equal(await panel.count(),0);
  assert.equal(await card.locator("iframe").count(),0);
  assert.ok(!calls.some(c=>c[1].includes("/canvas")));
  assert.equal(+await range.inputValue(),initial);
  assert.equal(await card.locator(".reply-pair").count(),1);
  const lead=await cover.getAttribute("src");
  await shot("01-cover");
  await controls.click();
  await page.waitForFunction(t=>+document.querySelector(".media-cover input").value!==t,initial);
  await controls.click();
  const first=points[0].minute;
  await range.press("Home");
  assert.equal(+await range.inputValue(),first);
  await page.waitForFunction(old=>document.querySelector(".media-cover img")?.src && document.querySelector(".media-cover img").src!==old,lead);
  await loaded(cover);
  await shot("02-start");
  await place(card.locator(".reply-pair"));
  await loaded(thumbs.nth(0));await loaded(thumbs.nth(1));
  assert.equal(await thumbs.count(),2);
  const [a,b]=await Promise.all([thumbs.first().boundingBox(),thumbs.last().boundingBox()]);
  assert.ok(Math.abs(a.y-b.y)<1 && Math.abs(a.width-b.width)<1);
  await shot("03-pair");
  const y=(e)=>e.evaluate(node=>node.getBoundingClientRect().top);
  const before=await y(thumbs.first());
  await thumbs.last().click();
  await loaded(panel.locator("img"));
  const title=await panel.getAttribute("aria-label");
  await panel.getByRole("button",{name:/^(放大|Zoom in)$/}).click();
  await shot("04-zoom");
  await panel.getByRole("button",{name:/^(上一张|Previous image)$/}).click();
  const previous=await panel.getAttribute("aria-label");
  assert.notEqual(previous,title);
  await loaded(panel.locator("img"));
  await panel.getByRole("button",{name:/^(下一张|Next image)$/}).click();
  assert.equal(await panel.getAttribute("aria-label"),title);
  const saved=join(dir,"picture.jpg");
  await downloadTo(page,app,saved,panel.getByRole("button",{name:/^(下载 |Download )/}));
  assert.equal(statSync(saved).size,files.find(f=>f.name===title).size_bytes);
  await close();
  assert.ok(Math.abs(await y(thumbs.first())-before)<3,"photo scroll restoration");
  await place(plot);
  const box=await plot.boundingBox();
  if(await page.evaluate(()=>navigator.maxTouchPoints>0)){
    const cdp=await page.context().newCDPSession(page);
    for(const [type,f] of [["touchStart",.25],["touchMove",.39],["touchMove",.62],["touchEnd",0]])
      await cdp.send("Input.dispatchTouchEvent",{type,touchPoints:f?[{x:box.x+f*box.width,y:box.y+box.height/2}]:[]});
    const cursor=await range.inputValue();
    for(const [type,dy] of [["touchStart",0],["touchMove",-36],["touchMove",-80],["touchEnd",null]])
      await cdp.send("Input.dispatchTouchEvent",{type,touchPoints:dy===null?[]:[{x:box.x+.35*box.width,y:box.y+box.height/2+dy}]});
    await page.waitForFunction(top=>document.querySelector(".media-plot").getBoundingClientRect().y<top-20,box.y);
    assert.equal(await range.inputValue(),cursor,"scrolling through a plot keeps its time");
    await cdp.detach();
    await place(plot);
  }else await page.mouse.move(box.x+box.width*.62,box.y+65,{steps:12});
  const selected=+await range.inputValue();
  assert.ok(Math.abs(selected-first-.62*(points.at(-1).minute-first))<=5,"pointer/touch selected correct time");
  const value=await card.locator(".media-controls time").textContent();
  assert.ok((await plot.innerText()).includes(value));
  await loaded(card.locator(".media-thumb img"));
  await shot("05-chart");
  await card.locator(".media-expand").click();
  assert.equal(await card.locator(".media-data button").count(),points.length);
  await shot("06-data");
  await card.locator(".media-data button").last().click();
  assert.equal(+await range.inputValue(),points.at(-1).minute);
  await place(card.locator(".media-page-link"));
  await loaded(card.locator(".media-page-link img"));
  await shot("07-delivery");
  await card.locator(".media-page-link").click();
  const frame=panel.locator("iframe.artifact-page");
  await frame.waitFor();
  await fillsBody(frame);
  assert.equal(await frame.getAttribute("sandbox"),"allow-scripts");
  const clock=frame.contentFrame().frameLocator("iframe").locator("time");
  const slider=panel.locator("input[type=range]");
  assert.equal(+await slider.inputValue(),points.at(-1).minute);
  await slider.press("Home");
  await slider.press("ArrowRight");
  const target=await panel.locator(".media-controls time").textContent();
  await clock.getByText(target,{exact:true}).or(frame.contentFrame().frameLocator("iframe").getByText(target,{exact:true})).first().waitFor();
  await shot("08-full");
  const path=join(dir,"work.html");
  await downloadTo(page,app,path,panel.getByRole("button",{name:/^(下载 |Download )/}));
  assert.equal(statSync(path).size,v.size_bytes);
  await close();
  assert.equal(+await range.inputValue(),first+1);
  assert.equal(await card.locator(".media-controls time").textContent(),target);
  await place(plot);
  await card.locator(".media-thumb").click();
  await frame.waitFor();
  await fillsBody(frame);
  await close();
  const link=card.locator("button.inline-result-link[data-version]").first();
  await link.click();
  await frame.waitFor();
  await close();
  const longImage=card.locator("button.inline-result-image").filter({has:page.locator("img[alt*=全图]")});
  if(await card.locator(".code-block").count()){
    const single=card.locator("p:not(.reply-pair) > .inline-result-image").first();
    await place(single);
    await loaded(single.locator("img"));
    assert.equal(await longImage.count(),1);
    assert.ok(await single.locator("img").evaluate(img=>img.naturalHeight>img.naturalWidth && getComputedStyle(img).objectFit==="contain"));
    await shot("09-long");
    await place(card.locator(".code-block").first());
    await shot("10-markdown");
  }
});
