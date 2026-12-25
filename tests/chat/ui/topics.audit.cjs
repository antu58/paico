// Build both clients in remote mode. Exercise the actual network stack against a disposable loopback gateway.
const assert = require("node:assert/strict");
const {once} = require("node:events");
const {createServer} = require("node:http");
const {join, resolve, sep} = require("node:path");
const {realpathSync} = require("node:fs");
const {chromium, _electron} = require("playwright");
const desktop = resolve(__dirname, "../../../apps/desktop");
const {createPageServer} = require(join(desktop, "dist/page-server"));
const {resolveDesktopTestUserData, assertDesktopUserData} = require(join(desktop, "test/auth-session-harness.cjs"));
const workspace = require("../../../packages/protocol/testdata/host-v1/http.json").complete.body;
const out = realpathSync(process.env.SKIFF_QA_DIR);
assert(out.startsWith(resolve(__dirname, "../../.runs") + sep));
assert.equal(process.argv.length, 2);

async function check(platform, width, theme, lang, chrome) {
  const app = platform === "electron", mobile = width < 768;
  const t = (zh, en) => lang === "zh" ? zh : en;
  const name = [platform, width, theme, lang].join("-");
  const bot=workspace.bots[0].id, user="fixture", now=new Date().toISOString();
  const row=(id,title,status="active")=>({id,user_id:user,bot_id:bot,title,is_main:!status,topic_status:status,
    updated_at:now,last_message_at:now,status:"idle",unread_count:0,messages:[]});
  const main=row(workspace.onboarding.first_session_id,"default",null);
  const split={proposal_id:"proposal",status:"pending",title:t("项目排期","Project schedule"),context_summary:t("整理里程碑和交付日期。","Collect milestones and delivery dates.")};
  const message=(id,fields)=>({id,session_id:main.id,role:"assistant",content:"compatibility text",status:"sent",created_at:now,...fields});
  main.messages=[message("external",{role:"user",source:{kind:"forward",channel:"feishu"},content:t("安排下周的评审","Plan next week’s review")}),
    message("regular",{content:t("周三上午还有空。","Wednesday morning is free.")}),
    message("note",{topic_message:{source_session_id:"source",source_bot_id:bot,ask:false,conclusion:t("已确认场地","Venue confirmed")}}),
    message("proposal",{topic_split:split})];
  const topics=Array.from({length:31},(_,i)=>row("row"+i,i<2?t("同名","Duplicate"):t("备忘 ","Notes ")+i));
  topics[1].unread_count=1;
  topics[1].messages=[message("same",{session_id:topics[1].id,content:"Second ID"})];
  const external={...row("inbound","Not a topic"),connector_kind:"feishu"};
  const clients=new Set(),unexpected=[],writes=[];
  let reads=0;
  let sequence=0, mode="accept", release;
  function emit(type,id,payload) {
    const event={type,user_id:user,event_id:"e"+(++sequence),occurred_at:now,resource_type:type.split(".")[0],resource_id:id,payload};
    for(const client of clients)client.write("event: "+type+"\ndata: "+JSON.stringify(event)+"\n\n");
  }
  const update=()=>emit("message.created",split.proposal_id,{operation:"update",session_id:main.id,role:"assistant"});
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
    const rows=[external,...topics,main];
    if(/^\/api\/v1\/(pc\/)?workspace(\/delta)?$/.test(path))
      return send({...workspace,sessions:rows.map(({topic_status,...s})=>s),tasks:[],skills:[],workers:[],schedules:[],connectors:[],notifications:[]});
    const current=rows.find(s=>path.startsWith("/api/v1/sessions/"+s.id+"/"));
    if(current && path.endsWith("/read")){current.unread_count=0;return send({});}
    if(current && path.endsWith("/messages"))return send({items:current.messages,has_more:false});
    if(path==="/api/v1/bots/"+bot+"/topics" && req.method==="GET"){
      const offset=Number(searchParams.get("offset")),limit=Number(searchParams.get("limit"));
      const list=topics.filter(s=>s.topic_status===searchParams.get("status"));
      return send({main_session:main,items:list.slice(offset,offset+limit),has_more:offset+limit<list.length});
    }
    if(path==="/api/v1/message-resources/files/files/f" && searchParams.get("preview")==="1"){
      res.writeHead(200,{"Content-Type":"text/plain","Cache-Control":"private, no-store"});
      if(++reads===1)return res.end("topic-only");
      return res.write("pending");
    }
    if(req.method==="GET")return send([]);
    let raw="";for await(const chunk of req)raw+=chunk;
    const data=JSON.parse(raw||"{}");
    if(current===main && path.endsWith("/topic-split")){
      writes.push(data);
      if(mode==="retry"){mode="accept";return send({code:"TOPIC_BUSY"},409);}
      if(data.decision==="decline"){split.status="declined";update();return send({topic_split:split});}
      const target=row("new-"+sequence,data.title||split.title);
      Object.assign(split,{status:"accepted",session_id:target.id,title:target.title});
      target.messages=[message("summary",{session_id:target.id,topic_context:{source_session_id:main.id,proposal_id:"proposal",context_summary:split.context_summary}})];
      target.messages.push(message("files",{session_id:target.id,content:"",resource_card:{
        schema:1,id:"files",kind:"files",rev:1,title:"Review",items:[{id:"f",name:"plan.txt",size_bytes:10,
          node_id:"mac",device_name:"Mac",mime_type:"text/plain",preview_kind:"text"}]}}));
      topics.unshift(target); update();
      if(mode==="conflict")return send({code:"TOPIC_SPLIT_RESOLVED"},409);
      const body={session:target,session_id:target.id,topic_split:{...split}};
      if(mode==="late"){release=()=>send(body);return;}
      return setTimeout(()=>send(body),480);
    }
    if(path==="/api/v1/bots/"+bot+"/topics" && req.method==="POST"){
      const target=row("manual",data.title);topics.unshift(target);return send(target,201);
    }
    if(current&&current!==main&&path.endsWith("/topic")&&req.method==="PATCH"){
      current.topic_status=data.status;return send(current);
    }
    if(current && path.endsWith("/title/generate"))return send({title:"Team review"});
    if(current && path.endsWith("/state") && typeof data.title==="string"){
      current.title=data.title;current.updated_at=new Date().toISOString();return send(current);
    }
    if(path.includes("/sessions/")||path.endsWith("/sessions"))unexpected.push(path);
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
      await browser.evaluate(({BrowserWindow}, w) => BrowserWindow.getAllWindows()[0].setContentSize(w, 820), width);
      await page.waitForLoadState();
    } else {
      relay = createPageServer({webRoot:resolve(desktop,"../web/dist"), packaged:true, gateway:()=>url, proxyFor:async()=>undefined});
      browser = await chrome.newContext({viewport:{width,height:820}, hasTouch:mobile, serviceWorkers:"block"});
      page = await browser.newPage();
      await page.goto(await relay.pageURL());
    }
    page.setDefaultTimeout(5500);
    page.on("pageerror", error => unexpected.push(error.name));
    await page.emulateMedia({reducedMotion:"reduce"});
    await page.evaluate(async ({theme,lang,app}) => {
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
      const login = {token:"synthetic", loginId:"fixture", email:"tester@example.test", expiresAt:Date.now()+900000};
      if (app) {
        const {baseUrl,clientId} = await window.skiffDesktop.serverSettings();
        await window.skiffDesktop.storeAuthSession({...login,gateway:baseUrl,clientId});
      } else localStorage.setItem("skiff.auth.session", JSON.stringify(login));
    }, {theme,lang,app});
    await page.reload();
    const loc = selector => page.locator(selector);
    const button = (scope, label) => scope.getByRole("button", {name:label,exact:true});
    const shot=async step=>{
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
        [...document.querySelectorAll(".topic-split button,.topic-context button")].every(el=>{
          const r=el.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1;
        })));
      await page.screenshot({path:join(out,name+"-"+step+".png")});
    };
    const heading=loc(".sidebar-pai-main").first(), rows=loc(".sidebar-session-row");
    const proposal=loc(".topic-split"),create=proposal.locator(".primary");
    const editor=loc('dialog[open] input'),save=loc('dialog[open] .primary');
    await loc('[data-auth-state="signed-in"]').waitFor();
    if(mobile && await heading.isVisible())await heading.click();
    await create.waitFor();
    assert.equal(await page.getByText("compatibility text",{exact:true}).count(),0);
    assert.equal(await loc(".session-tab-close,.sidebar-compose").count(),0);
    if(!mobile){
      await rows.nth(3).waitFor();assert.equal(await rows.count(),4);
      assert.equal(await loc(".session-tab").count(),1);
      assert.equal(await rows.nth(1).locator('[data-status="complete-unread"]').count(),1);
      assert.equal(await heading.locator('[data-status="complete-unread"]').count(),0);
      await shot("unread");
      await rows.nth(1).click();await page.getByText("Second ID",{exact:true}).first().waitFor();
      await heading.click();
    }
    const composer=loc(".composer textarea");
    await composer.fill("Main only");
    await shot("main");
    await proposal.locator(".topic-edit").click();
    await editor.fill("🪴".repeat(61));assert(await save.isDisabled());
    await editor.fill("🪴".repeat(60));assert(await save.isEnabled());
    const title=t("周三评审","Wednesday review");
    await editor.fill("  "+title+"  ");await save.click();
    mode="retry";await create.click();await proposal.getByRole("alert").waitFor();
    assert.equal(writes.length,1);
    await create.evaluate(el=>{el.click();el.click()});
    await loc(".topic-context button").waitFor();
    assert.equal(writes.length,2);assert.equal(writes[1].title,title);
    assert.equal(await composer.inputValue(),"");
    assert.equal(await page.getByText("compatibility text",{exact:true}).count(),0);
    const preview=button(page,t("预览","Preview")+" plan.txt");
    await preview.click();
    await loc(".resource-preview pre").filter({hasText:"topic-only"}).waitFor();
    await shot("context");
    await loc(".topic-context button").click();
    await loc(".topic-created").waitFor();
    assert.equal(await composer.inputValue(),"Main only");
    assert.equal(await loc(".resource-preview").count(),0);
    await shot("accepted");
    await loc(".topic-created").click();
    await loc(".topic-context button").waitFor();
    if(!mobile){
      const details=loc(".bot-panel:visible");
      if(!await details.count())await button(page,t("展开派派详情","Expand Pai Details")).click();
      await button(details,t("话题","Topics")).click();
      const first=loc(".all-session-row").first();
      await first.hover();await shot("topics");
      await button(details,t("下一页","Next")).click();
      await loc(".history-title strong").filter({hasText:"30"}).waitFor();
      await button(details,t("上一页","Previous")).click();
      await first.locator(".topic-more").click();
      await button(page,t("编辑话题标题","Edit topic title")).click();
      await loc("dialog .title-generate").click();
      await page.waitForFunction(()=>document.querySelector("dialog[open] input")?.value==="Team review");
      assert.equal(topics[0].title,title);
      await save.click();
      await first.filter({hasText:"Team review"}).waitFor();
      await loc(".session-tab.active").filter({hasText:"Team review"}).waitFor();
      assert.equal(await loc(".resource-preview").count(),0);
      const reading=page.waitForResponse(r=>r.url().endsWith("/files/f?preview=1"));
      await preview.click();
      const response=await reading;
      const aborted=page.waitForEvent("requestfailed",request=>request===response.request());
      assert.equal(reads,2);
      await first.locator(".topic-more").click();
      await button(page,t("归档话题","Archive topic")).click();
      await loc(".topic-archived").waitFor();
      assert.equal(await loc(".resource-preview").count(),0);
      await aborted;
      assert.equal(await loc(".composer textarea:enabled").count(),0);
      await button(details,t("已归档","Archived")).click();
      await first.filter({hasText:"Team review"}).waitFor();
      await shot("archived");
      await loc(".topic-archived button").click();
      await composer.waitFor();
      await loc(".new-topic").click();
      await editor.fill("  Review  ");await save.click();
      await loc(".session-tab.active").filter({hasText:"Review"}).waitFor();
      await heading.click();
    } else await loc(".topic-context button").click();
    await loc(".topic-created").waitFor();
    // New proposal, decided on a different client before our conflict response.
    function next(id){
      split.proposal_id=id;split.status="pending";delete split.session_id;
      main.messages.at(-1).id=id;
      emit("message.created",id,{operation:"insert",session_id:main.id,role:"assistant"});
    }
    next("remote");mode="conflict";await create.click();
    await loc(".topic-created").waitFor();
    assert.equal(await composer.inputValue(),"Main only");
    next("keep");await button(proposal,t("留在主会话","Keep in Main")).click();
    await loc(".topic-kept").waitFor();
    assert.deepEqual(writes.at(-1),{proposal_id:"keep",decision:"decline"});
    await shot("kept");
    if(!mobile){
      next("late");mode="late";
      const received=page.waitForResponse(r=>r.url().endsWith("/topic-split"));
      await create.click();
      await loc(".topic-created").waitFor();
      await rows.filter({hasText:"Review"}).first().click();
      const current=loc(".bot-workspace");
      const selected=await current.getAttribute("data-session-id");
      assert.notEqual(selected,main.id);
      assert.notEqual(selected,topics[0].id);
      release();
      await (await received).finished();
      const reread=page.waitForResponse(r=>r.url().includes("/workspace"));
      for(const client of clients)client.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
      await (await reread).finished();
      assert.equal(await current.getAttribute("data-session-id"),selected);
    }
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
  const chrome = await chromium.launch({channel:"chrome"});
  try {
    for (const width of [1360,360]) {
      await check("chrome",width,"light","zh",chrome);
      await check("chrome",width,"dark","en",chrome);
    }
  } finally { await chrome.close(); }
  await check("electron",1360,"light","zh");
  await check("electron",1040,"dark","en");
})().catch(error=>{console.error(error);process.exitCode=1;});
