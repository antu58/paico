// Build both clients in remote mode. Exercise the actual network stack against a disposable loopback gateway.
const assert = require("node:assert/strict");
const {selectCases} = require("../../shared/browser.cjs");
const {once} = require("node:events");
const {createServer} = require("node:http");
const {join, resolve, sep} = require("node:path");
const {realpathSync} = require("node:fs");
const {chromium, _electron} = require("playwright");
const desktop = resolve(__dirname, "../../../apps/desktop");
const {createPageServer} = require(join(desktop, "dist/page-server"));
const {resolveDesktopTestUserData, assertDesktopUserData} = require(join(desktop, "test/auth-session-harness.cjs"));
const workspace = require("../../../packages/protocol/testdata/host-v1/http.json").complete.body;
workspace.bots[0].avatar = require("../../../server/assets/default-photos.json")["mascot:ella"];
const out = realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(resolve(__dirname, "../../.runs") + sep));
assert.equal(process.argv.length, 2);

async function check(platform,width,theme,chrome) {
  const app=platform==="electron", mobile=width<768, lang="zh", height=mobile?844:886;
  const name=[platform,width,theme].join("-");
  const bot=workspace.bots[0].id, user="fixture", now=new Date().toISOString();
  const row=(id,title,status="active")=>({id,user_id:user,bot_id:bot,title,is_main:!status,topic_status:status,
    updated_at:now,last_message_at:now,status:"idle",unread_count:0,messages:[]});

  const main=row(workspace.onboarding.first_session_id,"主会话",null);
  const topic=row("draft","春季发布会");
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
  let calls=0;
  const server = createServer(async (req, res) => {
    const {pathname:path, searchParams} = new URL(req.url, "http://localhost");
    const send = (data, status = 200) => res.writeHead(status, {"Content-Type":"application/json", "Cache-Control":"no-store"}).end(JSON.stringify(data));
    if (path === "/oauth2/browser-session") return send({protocol_version:1, active:true});
    if (req.headers.authorization !== "Bearer synthetic") return send({}, 401);
    if (path === "/api/me") return send({subject:"fixture", user_id:"fixture"});
    if (path === "/notifications/stream") {
      clients.add(res);
      res.on("close", () => clients.delete(res));
      res.writeHead(200, {"Content-Type":"text/event-stream"});
      res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      return;
    }
    if (path === "/api/v1/workspace/streams") return send({streams:[]});

    if(/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path))
      return send({...workspace,sessions:rows,tasks:[],skills:[],schedules:[],workers:[],connectors:[],notifications:[]});
    if(path==="/api/v1/bots/"+bot+"/topics")return send({main_session:main,items:[topic],has_more:false});
    const current=rows.find(s=>path.startsWith("/api/v1/sessions/"+s.id+"/"));
    if(current && path.endsWith("/read"))return send({});
    if(current && path.endsWith("/messages"))return send({items:current.messages,has_more:false});
    if(current && path.endsWith("/cache")){
      if(req.method==="GET")return send({size_bytes:2621440,estimated:current===topic,version:"v1"});
      if(req.method==="DELETE" && searchParams.get("version")==="v1" && current===main){
        calls++;
        main.messages.at(-1).attachments[0].cleared=true;
        main.updated_at=new Date().toISOString();
        return send({pending:false});
      }
      unexpected.push(path);
    }
    if(path.includes("/attachments/") || path.includes("/message-resources/") || req.method==="DELETE")unexpected.push(path);
    send([]);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const url = "http://127.0.0.1:" + server.address().port;
  const profile = app && resolveDesktopTestUserData();
  let browser, page, relay;
  try {
    if (app) {
      browser = await _electron.launch({executablePath:require(join(desktop,"node_modules/electron")),
        args:[desktop, "--user-data-dir="+profile.userData, "--use-mock-keychain"],
        env:{...process.env, SKIFF_WEB_URL:"", SKIFF_GATEWAY_URL:url, SKIFF_RUNNER_BINARY:join(profile.userData,"no-runner")}});
      await assertDesktopUserData(browser, profile.userData);
      page = await browser.firstWindow();
      await browser.evaluate(({BrowserWindow}, [w,h]) => BrowserWindow.getAllWindows()[0].setContentSize(w,h), [width,height]);
      await page.waitForLoadState();
    } else {
      relay = createPageServer({webRoot:resolve(desktop,"../web/dist"), packaged:true, gateway:()=>url, proxyFor:async()=>undefined});
      browser = await chrome.newContext({viewport:{width,height}, hasTouch:mobile, serviceWorkers:"block"});
      page = await browser.newPage();
      await page.goto(await relay.pageURL());
    }
    page.setDefaultTimeout(5500);
    page.on("pageerror", error => unexpected.push(error.name));
    await page.emulateMedia({reducedMotion:"reduce",colorScheme:theme});
    await page.addInitScript(({theme,lang})=>{
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
    },{theme,lang});
    await page.evaluate(async ({app}) => {
      const login = {token:"synthetic", loginId:"fixture", email:"tester@example.test", expiresAt:Date.now()+900000};
      if (app) {
        const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
        await window.skiffDesktop.storeAuthSession({...login,gateway:baseUrl,clientId});
      } else localStorage.setItem("skiff.auth.session", JSON.stringify(login));
    }, {app});
    await page.reload();
    const loc = selector => page.locator(selector);
    const button = (scope, label) => scope.getByRole("button", {name:label,exact:true});

    const shot=async step=>{
      await page.evaluate(()=>document.fonts.ready);
      assert.equal(await page.locator("html").getAttribute("data-theme"),theme);
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1 &&
        [...document.querySelectorAll(".cleared-file, dialog[open], .agent-menu")].every(el=>{
          const r=el.getBoundingClientRect();return r.width===0 ||
            r.left>=-1 && r.right<=innerWidth+1 && r.height>=44 && el.scrollWidth<=el.clientWidth+1 &&
            (!el.matches("dialog,.agent-menu") || r.top>=0 && r.bottom<=innerHeight+1);
        })),step+" overflow");
      await page.screenshot({path:join(out,name+"-"+step+".png"),scale:"css",animations:"disabled"});
    };
    const mainRow=loc(".sidebar-member-row").first();
    await mainRow.waitFor();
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
      assert.equal(await loc(".chat-scroll .attachment-image, .chat-scroll iframe").count(),0);
    };
    await checkCards(4);
    const details=loc(mobile?".phone-pai":".bot-panel:visible");
    const openDetails=async()=>{
      if(!await details.isVisible())await button(page,mobile?"展开 派派详情":"展开派派详情").click();
    };
    await openDetails();
    await button(details,"派派更多操作").click();
    const menu=loc(".agent-menu");
    await menu.waitFor();
    assert.deepEqual((await menu.locator("button").allTextContents()).map(s=>s.trim()),["修改名称","更换头像","编辑简介","清理会话缓存","删除"]);
    await shot("menu");
    await button(menu,"清理会话缓存").click();
    const dialog=loc("dialog.session-cache-dialog[open]");
    await dialog.getByText("2.5 MB").waitFor();
    assert.match(await dialog.innerText(),/仅清理「主会话」.*保留聊天记录和记忆/);
    assert.equal(calls,0);
    await shot("confirm");
    await button(dialog,"确认清理").click();
    await dialog.waitFor({state:"hidden"});
    assert.equal(calls,1);
    if(mobile)await button(details,"返回").click();
    await loc(".chat-scroll .cleared-file").nth(4).waitFor();
    await checkCards(5);
    await page.mouse.move(2,2);
    await page.getByText("会话缓存已清理",{exact:true}).waitFor({state:"hidden"});
    await loc(".chat-scroll").evaluate(el=>el.scrollTo({top:0,behavior:"instant"}));
    await loc(".cleared-file").first().scrollIntoViewIfNeeded();
    assert(await loc(".cleared-file").first().evaluate(el=>el.getBoundingClientRect().top>=el.closest(".chat-scroll").getBoundingClientRect().top-1));
    await shot("cleared");
    await openDetails();
    await button(details,"话题").click();
    await details.locator(".topic-more").first().click();
    await button(menu,"清理会话缓存").waitFor();
    await button(menu,"删除话题").click();
    await dialog.getByText("2.5 MB").waitFor();
    assert.match(await dialog.innerText(),/项目代码/);
    assert.match(await dialog.innerText(),/上线后自动清理/);
    await shot("delete");
    await button(dialog,"取消").click();
    assert.deepEqual(unexpected,[]);
    console.log("PASS", name);
  } catch (error) {
    await page?.screenshot({path:join(out,name+"-failed.png"), timeout:2000}).catch(()=>{});
    throw error;
  } finally {
    await browser?.close();
    relay?.close();
    if (profile) profile.cleanup();
    server.closeAllConnections();
    server.close();
  }
}

(async()=>{
  const cases=selectCases([["chrome",390],["chrome",820],["chrome",1360],["electron",1240]]
    .flatMap(row=>["light","dark"].map(theme=>[...row,theme])));
  const chrome=cases.some(row=>row[0]==="chrome") && await chromium.launch({channel:"chrome",args:["--use-mock-keychain"]});
  try { for(const [platform,width,theme] of cases)await check(platform,width,theme,chrome); }
  finally {if(chrome)await chrome.close();}
})().catch(error=>{console.error(error);process.exitCode=1});
