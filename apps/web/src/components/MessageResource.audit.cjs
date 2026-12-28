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
 * 分别核对折叠与键盘预览、ZIP 和离线项、仅失败子集再次确认、版本与无执行源码。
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
async function liveFixture(kind, partial) {
  const url = process.env.RESOURCE_SNAPSHOT || "";
  assert.match(url,/^http:\/\/127\.0\.0\.1:\d+\/api\/v1\/sessions\/[\w-]+\/messages$/);
  const get = path=>fetch(new URL(url).origin+path,{redirect:"error"});
  const snapshot = await (await fetch(url,{redirect:"error"})).json();
  const message = snapshot.items.find(m=>m.role==="assistant" && m.resource_card?.kind===kind &&
    (kind!=="transfer" || (partial ? m.resource_card.status==="partial" :
        m.resource_card.operation==="move" && m.resource_card.status==="pending")));
  assert.ok(message,"No matching synthetic message");
  const card = message.resource_card;
  assert.equal(card.id,message.id);
  assert.match(card.id,/^[\w-]+$/);
  const path = "/api/v1/message-resources/"+card.id;
  for (const item of card.items||[]) assert.match(item.id,/^[\w-]+$/);
  const allow = new Set([path,...(card.items||[]).map(i=>path+"/files/"+encodeURIComponent(i.id)),
    ...(card.versions||[]).map(v=>path+"/versions/"+v.version)]);
  async function forward(resource,method,body) {
    if (method==="POST") {
      assert.equal(kind,"transfer");
      assert.equal(resource,path+"/confirm");
      assert.deepEqual(JSON.parse(body),{rev:card.rev});
    } else assert.ok(method==="GET" && allow.has(resource));
    return fetch(new URL(url).origin+resource,{method,redirect:"error",...(body?{body,headers:{"Content-Type":"application/json"}}:{})});
  }
  return {message,card,path,get,forward};
}
function fixture(card, lang, live, scenario, gallery) {
  const calls = [], clients = new Set();
  let sequence = 0, release;
  function publish(next, type) {
    card = next;
    if (live) live.message.resource_card = next;
    for (const client of clients) {
      if (!type) { client.end(); continue; }
      const event = {type,event_id:String(++sequence),user_id:"fixture",resource_type:"session",resource_id:workspace.onboarding.first_session_id,payload:{}};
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
      messages:[{id:card.id,role:"assistant",created_at:now,content:lang==="zh"?"请查看这份报告。":"Here is the report.",resource_card:card}]};
    if (live) session.messages = [live.message];
    if (scenario==="artifact/inline") Object.assign(session.messages[0],{status:"sent",content:card.title});
    if (switched) session.messages[0].resource_card = {...card,items:[{...file,name:"second.txt"}]};
    if (path === "/api/me") return json({subject:"fixture",user_id:switched?"second":"fixture"});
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
    if(live && card.kind==="files" && req.method==="GET" && req.url===live.path) return json(card);
    if(scenario==="files/legacy" && req.method==="GET" && req.url==="/api/v1/message-resources/"+card.id)
      return json({...card,items:[file,card.items[1]]});
    if (scenario==="transfer/conflict" && req.method==="GET" && path==="/api/v1/message-resources/"+card.id)
      return json({...card,rev:card.rev+1,status:"completed",items:card.items.map(i=>({...i,status:"completed",retryable:false}))});
    if (!path.startsWith("/api/v1/message-resources/"+card.id+"/")) return json({},403);
    if (live) {
      try {
        const upstream = await live.forward(path,req.method,body);
        const bytes = Buffer.from(await upstream.arrayBuffer());
        res.writeHead(upstream.status,{"cache-control":"no-store","content-type":upstream.headers.get("content-type")||"application/octet-stream"});
        return res.end(bytes);
      } catch { return json({},502); }
    }
    if(scenario==="artifact/inline"){
      if(suffix==="versions/1/canvas")return json({schema:1,owner:"fixture",session_id:session.id,message_id:card.id,
        version:1,mode:"standalone",assets:[],state:{},state_rev:0,delivered_rev:0,edit_id:"",saved_at:null,surface:[],
        expires_at:new Date(Date.now()+240000).toISOString(),html:inlineHTML,size_bytes:Buffer.byteLength(inlineHTML),
        sha256:require("node:crypto").createHash("sha256").update(inlineHTML).digest("hex")});
      if(suffix==="versions/1")return res.end(inlineHTML);
      return json({},403);
    }
    if(gallery)return gallery.send(req,res,suffix,json);
    if(scenario.startsWith("files/") && !gallery &&
        new URL(req.url,"http://localhost").search !== (["files/preview","files/legacy","files/switch","files/image","files/offline"].includes(scenario)?"?preview=1":""))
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
          serviceWorkers:gallery || name==="artifact/inline" ? "allow" : "block",acceptDownloads:true,downloadsPath:dir});
        page = context.pages()[0];
      }
      page.setDefaultTimeout(6500);
      page.on("pageerror",e=>unexpected.push(e.name));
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
      if(name==="files/reveal") {
        assert.ok(desktop);
        const origin=new URL(page.url()).origin;
        const next=app.waitForEvent("window");
        await app.evaluate(({BrowserWindow},width)=>{
          globalThis.fixture=new BrowserWindow({width,height:820,frame:false,webPreferences:{partition:"file-reveal"}});
          globalThis.fixture.loadURL("about:blank");
        },width);
        page=await next;
        page.setDefaultTimeout(8000);
        await page.addInitScript(({lang,theme})=>{
          localStorage.setItem("skiff.theme",theme);
          localStorage.setItem("skiff.language",lang);
          window.reveals=[];
          window.skiffDesktop={
            isDesktop:true,hostname:"Studio",serverSettings:async()=>({baseUrl:location.origin,clientId:"test"}),
            authSession:async()=>({token:"synthetic",loginId:"synthetic",email:"fixture@example.test",expiresAt:Date.now()+900000}),
            runnerStatus:async()=>({running:true,configured:true,node_id:"desk-1"}),
            configureRunner:async()=>({configured:true}),startRunner:async()=>({running:true}),
            readAvatarCache:async()=>null,writeAvatarCache:async()=>false,toolboxStatus:async()=>[],
            revealResourceFile:async(...args)=>{window.reveals.push(args);if(window.reveals.length>1)throw Error("NOT_FOUND");}
          };
        },{lang,theme});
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
      const card = page.locator(".message-resource, .inline-canvas");
      if (width < 768) {
        const conversation=page.locator(".sidebar-pai-main:visible").first();
        await card.or(conversation).first().waitFor();
        if(!await card.count())await conversation.first().click();
      }
      await card.waitFor();
      await page.locator(':is(.chat-heading,.sidebar-pai-main) .sr-only').filter({hasText:/在线|Online/}).first().waitFor();
      assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),theme);
      assert.equal(await page.evaluate(()=>localStorage.getItem("skiff.language")),lang);
      if (desktop) await page.locator(".toast-close").first().click({timeout:1000}).catch(()=>{});
      assert.equal(await card.count(),1);
      if(name!=="live/download"&&name!=="artifact/inline")assert.deepEqual(calls,[]);
      if (!live && name!=="artifact/inline") assert.ok((await page.locator(".assistant-message").innerText()).includes(lang==="zh"?"报告":"report"));
      const shot = async id => {
        assert.ok(await card.evaluate(e=>e.scrollWidth<=e.clientWidth+1));
        await page.screenshot({path:join(dir,id+".png"),animations:"disabled",scale:"css"});
      };
      await action({page,card,calls,shot,lang,app,dir,live,publish,release,gallery});
      assert.deepEqual(unexpected,[]);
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

audit("files/preview",files,async ({page,card,calls,shot})=>{
  await card.locator("button:has(.lucide-eye)").press("Enter");
  await card.locator("pre").waitFor();
  assert.equal(await card.locator("pre").innerText(),"hello");
  assert.deepEqual(calls,[["GET","files/f",""]]);
  await shot("preview");
  await card.locator("button:has(.lucide-x)").press("Enter");
  assert.equal(await page.locator(".resource-preview").count(),0);
});

const longName = "../财务报表-Q4-Annual-review-detailed-financial-summary-final-revision.txt";
audit("files/boundary",{kind:"files",items:Array.from({length:10},(_,i)=>({...file,id:"f"+i,name:i+".txt",size_bytes:20*1024**2}))},
  async ({page,card,calls,shot,app,dir})=>{
    await card.locator(".resource-summary").click();
    const path=join(dir,"all.zip");
    await downloadTo(page,app,path,card.locator("button.secondary"));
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
  async ({card,calls,shot})=>{
    assert.equal(await card.locator("option").count(),50);
    await card.locator("button:has(.lucide-eye)").click();
    assert.equal((await card.locator("pre").textContent()).length,65536);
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
  async ({page,card,calls,shot,app,dir,lang})=>{
    await card.locator(".resource-summary").click();
    const path = join(dir,"download.zip");
    await downloadTo(page, app, path, card.locator("button.secondary"));
    await card.locator(".resource-error").waitFor();
    const feedback=page.locator('.toast[data-tone="error"]').filter({hasText:lang==="zh"?"已读取 2 项，1 项失败":"2 ready, 1 failed"});
    await feedback.evaluate(el=>Promise.all(el.getAnimations().map(animation=>animation.finished)));
    assert.ok((await feedback.boundingBox()).y<120);
    assert.match(await card.innerText(),lang==="zh"?/设备离线/:/Device offline/);
    assert.deepEqual(calls,["f","two","off"].map(id=>["GET","files/"+id,""]));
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
audit("artifact/version",artifact,
  async ({page,card,calls,shot})=>{
    const inspect=card.locator("button:has(.lucide-eye)");
    await inspect.click();
    await card.locator("pre").waitFor();
    await card.locator(".resource-preview button[aria-expanded]").click();
    assert.equal(await card.locator("pre").innerText(),hostile);
    assert.equal(await card.locator("iframe,script,image,img,object,a").count(),0);
    assert.equal(await page.evaluate(()=>window.escaped),undefined);
    await card.getByRole("button",{name:/^(全屏|Full screen)$/}).click();
    const full = card.locator("dialog:modal");
    assert.equal(await full.locator("pre").innerText(),hostile);
    assert.equal(await full.locator("iframe,script,image,img,object,a").count(),0);
    await shot("source-full");
    await full.getByRole("button",{name:/^(退出全屏|Exit full screen)$/}).click();
    await shot("source");
    await card.locator("select").selectOption("1");
    await card.getByText("old",{exact:true}).waitFor();
    assert.deepEqual(calls,[["GET","versions/2",""],["GET","versions/1",""]]);
    await shot("version");
  });

audit("artifact/download",artifact,async ({page,card,app,calls,dir,shot})=>{
  await card.locator("select").selectOption("1");
  const path = join(dir,"version.bin"), url=page.url();
  await downloadTo(page,app,path,card.locator("button:has(.lucide-download)"));
  assert.equal(readFileSync(path,"utf8"),"old");
  assert.deepEqual(calls,[["GET","versions/1",""],["GET","versions/1",""]]);
  assert.equal(page.url(),url);
  assert.equal(page.context().pages().length,1);
  await shot("download");
});

audit("files/image",{kind:"files",items:[{...file,id:"png",preview_kind:"image",name:"pixel.png",size_bytes:pixel.length}]},
  async ({page,card,shot,calls})=>{
    await card.locator("button:has(.lucide-eye)").click();
    const image = card.locator(".resource-preview img");
    await image.waitFor();
    assert.equal(await image.evaluate(img=>img.naturalWidth),160);
    assert.match(await image.getAttribute("src"),/^blob:/);
    const draft = page.locator(".composer textarea");
    await draft.fill("A draft");
    await card.locator("button:has(.lucide-plus)").click();
    const expand = card.getByRole("button",{name:/^(全屏|Full screen)$/});
    await expand.focus();
    const chat = page.locator(".chat-scroll");
    const anchor = await chat.evaluate(e=>e.scrollTop);
    const node = await image.elementHandle();
    await expand.press("Enter");
    const full = card.locator("dialog:modal");
    await full.waitFor();
    assert.ok(await full.evaluate(e=>e.clientWidth===innerWidth && e.clientHeight===innerHeight));
    assert.equal(await image.evaluate(img=>img.style.width),"200%");
    await full.locator("button:has(.lucide-minus)").click();
    await shot("image-full");
    await page.keyboard.press("Escape");
    await full.waitFor({state:"detached"});
    assert.ok(await image.evaluate((img,original)=>img===original,node));
    assert.equal(await image.evaluate(img=>img.style.width),"");
    assert.ok(await expand.evaluate(e=>e===document.activeElement));
    assert.equal(await chat.evaluate(e=>e.scrollTop),anchor);
    assert.equal(await draft.inputValue(),"A draft");
    assert.deepEqual(calls,[["GET","files/png",""]]);
    await shot("image");
  });

audit("live/partial",{kind:"transfer"},async ({card,live,shot,lang})=>{
  assert.equal(await card.locator(".resource-name").count(),live.card.items.length);
  assert.match(await card.innerText(),lang==="zh"?/部分失败/:/Partially failed/);
  assert.equal(await card.locator("button.secondary").count(),Number(live.card.items.some(i=>i.retryable)));
  await shot("partial");
});

audit("live/download",{kind:"files"},async ({page,card,calls,shot,app,dir,live})=>{
  if(live.card.items.length>1)await card.locator(".resource-summary").click();
  const item = live.card.items[0];
  const suffix = "files/"+encodeURIComponent(item.id);
  const response = await live.get(live.path+"/"+suffix);
  assert.equal(response.status,200);
  const bytes = Buffer.from(await response.arrayBuffer());
  assert.equal(bytes.length,item.size_bytes);
  const path = join(dir,"saved.bin");
  await downloadTo(page,app,path,card.locator("button:has(.lucide-download)").first());
  assert.deepEqual(readFileSync(path),bytes);
  const refresh=live.card.items.some(f=>f.preview_kind==null) ? [["GET","",""]] : [];
  assert.deepEqual(calls,[...refresh,["GET",suffix,""]]);
  await shot("saved");
});
audit("live/version",{kind:"artifact"},async ({card,calls,shot,live})=>{
  const versions = live.card.versions;
  assert.ok(versions.length>1);
  assert.equal(await card.locator("select").inputValue(),String(versions.at(-1).version));
  await card.locator("select").selectOption(String(versions[0].version));
  if(versions[0].mime_type==="text/html") {
    assert.deepEqual(calls,[]);
    await card.locator("button:has(.lucide-code-xml)").click();
  }
  const suffix = "versions/"+versions[0].version;
  const content = await (await live.get(live.path+"/"+suffix)).text();
  assert.equal(await card.locator("pre").textContent(),content);
  assert.deepEqual(calls,[["GET",suffix,""]]);
  await shot("version");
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
    await card.getByText("draft-3",{exact:true}).waitFor();
    const stale = page.waitForResponse(r=>r.url().includes("/workspace/delta"));
    publish(report(2),"session.updated");
    await stale;
    await shot("stale");
    assert.equal(await card.locator("select").inputValue(),"3");
    publish(report(4));
    await card.getByText("draft-4",{exact:true}).waitFor();
    assert.equal(await card.count(),1);
    await shot("reconnected");
  });

audit("files/switch",files,async ({page,card,calls,shot,release})=>{
  await card.locator("button:has(.lucide-eye)").click();
  await card.locator('[role="status"]').waitFor();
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
  await card.getByText("second",{exact:true}).waitFor();
  release();
  await shot("switched");
  assert.equal(await card.locator("pre").count(),0);
  assert.equal(await card.locator(".resource-preview").count(),0);
  assert.equal(calls.length,1);
});

audit("files/gallery",files,async({page,card,shot,gallery})=>{
  await card.locator(".resource-summary").click();
  const previews=card.locator("button:has(.lucide-eye)");
  assert.equal(await previews.count(),5);
  await shot("files");
  for(const button of await card.locator("button").all()){
    const box=await button.boundingBox();
    assert.ok(box.width>=44 && box.height>=44);
  }
  const draft=page.locator(".composer textarea");
  await draft.fill("A draft");
  for(const [i,selector] of [".markdown h1","img","canvas","pre"].entries()){
    await previews.nth(i).click();
    const panel=card.locator(".resource-preview");
    await panel.locator(selector).waitFor();
    assert.equal(await panel.locator("a,script,iframe,object,svg[onload]").count(),0);
    if(i===0)assert.equal(await panel.locator("img").count(),0);
    if(i===3)assert.match(await panel.innerText(),/1 MiB/);
    const expand=panel.getByRole("button",{name:/^(全屏|Full screen)$/});
    await expand.click();
    await panel.locator("dialog:modal").waitFor();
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
    await expand.waitFor();
    await panel.locator(".lucide-x").click();
    assert.ok(await previews.nth(i).evaluate(e=>e===document.activeElement));
    assert.equal(await draft.inputValue(),"A draft");
  }
  await previews.last().click();
  await card.getByText(/访问权限已撤销|Access revoked/).waitFor();
  await shot("revoked");
});

audit("files/movie",files,async({page,card,shot,gallery})=>{
  await card.locator("button:has(.lucide-eye)").click();
  let cancelled=0;
  page.on("requestfailed",req=>{
    if(new URL(req.url()).pathname.endsWith("/files/clip"))cancelled++;
  });
  const video=card.locator("video");
  await video.evaluate(v=>v.play());
  await page.waitForFunction(()=>document.querySelector("video")?.currentTime>0.1);
  await card.getByRole("button",{name:/^(全屏|Full screen)$/}).click();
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
  await card.locator(".resource-preview .lucide-x").click();
  assert.equal(await card.locator("video").count(),0);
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
]},async({page,card,shot,calls,app,dir})=>{
  await card.locator(".resource-summary").click();
  const reveal=card.getByRole("button",{name:/^(Show in folder|在文件夹中打开)/});
  await reveal.waitFor();
  assert.equal(await card.locator(".lucide-download").count(),1);
  assert.equal(await card.locator(".lucide-eye").count(),2);
  await reveal.click();
  assert.deepEqual(await page.evaluate(()=>window.reveals),[["m","f","desk-1"]]);
  await shot("local");
  await reveal.click();
  await page.getByText(/moved or deleted|移动或删除/).waitFor();
  assert.deepEqual(calls,[]);
  await shot("missing");
  const path=join(dir,"remote.txt");
  await downloadTo(page,app,path,card.locator("button:has(.lucide-download)"));
  assert.equal(readFileSync(path,"utf8"),"hello");
  assert.deepEqual(calls,[["GET","files/remote",""]]);
});

audit("files/legacy",{kind:"files",items:[{...file,preview_kind:undefined},{...file,id:"other",preview_kind:"future"}]},
  async({card,calls,shot})=>{
    const toggle=card.locator(".resource-summary");
    await toggle.click();
    const preview=card.locator("button:has(.lucide-eye)");
    await preview.waitFor();
    await toggle.click();
    await toggle.click();
    await preview.click();
    assert.equal(await card.locator("pre").textContent(),"hello");
    assert.deepEqual(calls,[["GET","",""],["GET","files/f",""]]);
    await shot("legacy");
  });

audit("files/offline",files,async({page,card,calls,shot})=>{
  const button=card.locator("button:has(.lucide-eye)");
  await button.click();
  await card.locator("pre").waitFor();
  await card.getByRole("button",{name:/^(全屏|Full screen)$/}).click();
  await page.evaluate(()=>{
    Object.defineProperty(navigator,"onLine",{value:false,configurable:true});
    window.dispatchEvent(new Event("offline"));
  });
  await card.locator("pre").waitFor({state:"detached"});
  assert.equal(await page.locator("dialog:modal").count(),0);
  assert.ok(await button.isDisabled());
  await shot("offline");
  await page.evaluate(()=>{
    delete navigator.onLine;
    window.dispatchEvent(new Event("online"));
  });
  await button.click();
  await card.locator("pre").waitFor();
  assert.equal(calls.length,2);
});

audit("artifact/inline",{kind:"artifact",versions:[{name:"demo.html",version:1,mime_type:"text/html",
  size_bytes:Buffer.byteLength(inlineHTML),canvas:{schema:1,kind:"html",complete:true,mode:"standalone",assets:[]}}]},
  async ({page,card,shot,calls,app,dir,lang})=>{
    const frame=card.locator("iframe.artifact-page");
    await frame.waitFor();
    assert.equal(await frame.getAttribute("sandbox"),"allow-scripts");
    const inner=frame.contentFrame().frameLocator("iframe");
    const button=inner.getByRole("button");
    await button.waitFor();
    assert.equal(await card.locator(".file-line,select,.resource-name,.lucide-x").count(),0);
    assert.equal(await card.locator(".preview-toolbar button").count(),3);
    const title=lang==="zh"?"设计稿":"Design";
    assert.equal(await page.locator(".assistant-message").getByText(title,{exact:true}).count(),1);
    assert.equal(await button.evaluate(()=>document.body.dataset.blocked),"yes");
    assert.ok(await button.evaluate(()=>{
      try { return !navigator.serviceWorker; } catch (e) { return e.name==="SecurityError"; }
    }));
    assert.ok(await button.evaluate(()=>!window.skiffDesktop&&!window.require&&!window.open&&!window.RTCPeerConnection&&origin==="null"));
    const resize=(min,max)=>page.waitForFunction(([min,max])=>{
      const h=document.querySelector(".artifact-page")?.offsetHeight;return h>=min && h<=max;
    },[min,max],{timeout:3000});
    await resize(110,180);
    await shot("inline");
    await button.click();
    await card.getByRole("button",{name:/^(全屏|Full screen)$/}).click();
    assert.equal(await button.innerText(),"Active");
    await resize(600,820);
    await shot("full");
    await card.getByRole("button",{name:/^(退出全屏|Exit full screen)$/}).click();
    assert.equal(await button.innerText(),"Active");
    await button.evaluate(()=>document.body.style.height="2000px");
    await resize(400,560);
    assert.ok(await button.evaluate(()=>document.body.scrollHeight>innerHeight));
    await button.evaluate(()=>document.body.style.height="");
    await resize(110,180);
    assert.ok(calls.every(([method,path])=>method==="GET"&&path==="versions/1/canvas"));
    await card.locator("button:has(.lucide-code-xml)").click();
    assert.equal(await card.locator("pre").textContent(),inlineHTML);
    await shot("source");
    await card.locator("button:has(.lucide-eye)").click();
    await button.waitFor();
    const path=join(dir,"original.bin");
    await downloadTo(page,app,path,card.locator("button:has(.lucide-download)"));
    assert.equal(readFileSync(path,"utf8"),inlineHTML);
    assert.equal(await button.innerText(),"Active");
    await button.evaluate(()=>{location.href="/leak"});
    await card.getByRole("button",{name:/^(重新载入预览|Reload preview)$/}).waitFor();
    assert.equal(await frame.count(),0);
  });
