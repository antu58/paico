// Build with VITE_MODE=remote VITE_API_BASE=/ npm run build. The fixture serves
// that production bundle and same-origin REST/SSE to isolated real Chrome tabs.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { mkdirSync, createReadStream, existsSync, writeFileSync } = require("node:fs");
const { join, resolve, extname, sep } = require("node:path");
const { createServer } = require("node:http");

const out = process.env.SKIFF_QA_DIR || "/tmp/skiff-collab-evidence/web/chrome";
mkdirSync(out, {recursive:true});
const dist = resolve(__dirname, "../dist");
const states = ["queued", "running", "waiting_user", "completed", "failed", "canceled"];
const now = () => new Date().toISOString();
const variants = ["zh", "en"].flatMap(lang => ["light", "dark"].flatMap(theme =>
  [{width:1440,desktop:false}, {width:390,desktop:false}, {width:1024,desktop:true}].map(v => ({lang,theme,...v}))));
let state, streams, clients = new Set(), cursor, evidence;
const json = (res, data, status = 200) => {res.writeHead(status, {"content-type":"application/json"});res.end(JSON.stringify(data));};
function fixture(lang) {
  const t = (zh,en) => lang === "zh" ? zh : en;
  const member = (id,name,kind) => ({id, name, kind, avatar:"mascot:A1", color:"teal", skill_ids:[]});
  const session = (id, bot_id, title) => ({id, bot_id, title, status:"idle", active_turn_id:null, chat_engine:"codex",
    last_message_at:now(), updated_at:now(), has_unread:false, needs_you:false, unread_count:0, messages:[]});
  const origin = {...session("origin","author",t("本周发布准备","Release preparation")),status:"running",needs_you:true};
  const sessions=[origin];
  const titles=t(["核对发布清单","检查平板排版","确认更新说明","整理测试结果","验证预览环境","收集宣传素材"],
    ["Check release tasks","Check tablet layout","Review release notes","Summarize tests","Check preview build","Collect assets"]);
  const notes=t(["等待排版检查完成。","已检查首页，正在核对设置页。","更新说明已就绪，等待你确认用词。","六项定向检查均已通过。","预览服务未响应。","素材清单已归档。"],
    ["Waiting for the layout review.","Home is checked. Reviewing Settings.","The release notes are ready for your review.","All six checks passed.","The preview service did not respond.","The asset list is archived."]);
  const collaborations=states.map((status,i)=>{
    const target = session("target-"+i,"receiver",titles[i]);
    Object.assign(target,{source_bot_id:"author",collaboration_id:"order-"+i,needs_you:status==="waiting_user",status:i<=2?"running":"idle"});
    target.messages=[{id:"context-"+i,role:"assistant",content:notes[i],created_at:now()}];
    const order={id:"order-"+i,title:titles[i],status,kind:"delegate",from_bot_id:"author",to_bot_id:"receiver",origin_session_id:"origin",
      origin_message_id:"card-"+i,target_session_id:target.id,progress_note:i<=2?notes[i]:"",result_summary:i>=3&&i<=4?notes[i]:""};
    sessions.push(target);
    origin.messages.push({id:order.origin_message_id,role:"assistant",content:"",created_at:now(),
      question_card:{kind:"bot-collaboration",collaboration:{...order}}});
    return order;
  });
  const question = (id, title) => ({id,role:"assistant",content:"",created_at:now(),question_card:{kind:"worker-decision",task_id:"task-"+id,activity_id:id,
    worker_decision:{worker_id:"worker-"+id,question_id:id,kind:"decision",title,summary:t("请核对后继续。","Review before continuing."),
      options:[{id:"approve",style:"primary",label:t("确认","Confirm")}]}}});
  origin.messages.push(question("local-decision", t("选择发布窗口","Choose a release window")));
  sessions[3].messages.push(question("remote-decision", t("核对更新说明","Approve release notes")));
  const idle = session("idle", "author", t("空闲会话","Idle chat"));
  const stream = {...session("stream-only", "author", t("仅回复","Foreground reply")),status:"running",active_turn_id:"foreground"};
  stream.messages.push({id:"stream-user",role:"user",content:t("发布准备得怎么样？","How is the release going?"),turn_id:"foreground",created_at:now()});
  const other = {...session("other-active","author",t("另一项发布准备","Another release")),status:"running",worker_ids:["other-worker"]};
  sessions.push(idle,stream,other);
  origin.worker_ids=["origin-worker"];
  streams=[{session_id:stream.id,bot_id:stream.bot_id,turn_id:"foreground",seq:0,text:""}];
  state = {sessions, collaborations, bots:[member("author",t("艾拉","Ella"),"secretary"),member("receiver",t("设计","Design"),"project")],
    projects:[],groups:[],skills:[],nodes:[],items:[],connectors:[],schedules:[],notifications:[],
    workers:[{id:"origin-worker",bot_id:"author",engine:"codex",task:t("整理发布资料","Prepare release assets"),status:"running"},
      {id:"other-worker",bot_id:"author",engine:"codex",task:t("整理其他资料","Prepare other assets"),status:"queued"}]};
  cursor=1;evidence={full:0,delta:0,cancels:0,workerCancels:0,chats:0,decisions:0};
}
function changed(kind,id,payload={}) {
  const event={event_id:String(++cursor),type:kind,user_id:"fixture",
    resource_type:kind.startsWith("chat.stream.")?"session":kind.split(".")[0],resource_id:id,occurred_at:now(),payload};
  for (const res of clients) res.write("id: "+cursor+"\nevent: "+kind+"\ndata: "+JSON.stringify(event)+"\n\n");
}
const server = createServer(async(req,res) => {
  const {pathname,searchParams}=new URL(req.url,"http://fixture");
  if (pathname === "/notifications/stream") {
    res.writeHead(200, {"content-type":"text/event-stream","cache-control":"no-cache"});
    clients.add(res);res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
    res.on("close",()=>clients.delete(res));return;
  }
  if (pathname === "/api/me") return json(res,{user_id:"fixture",subject:"fixture"});
  if (pathname === "/api/v1/workspace") {evidence.full++;return json(res,{...state,cursor:String(cursor)});}
  if (pathname === "/api/v1/workspace/delta") {
    evidence.delta++;
    if (Number(searchParams.get("since")) >= cursor) return json(res,{cursor:String(cursor)});
    return json(res,{cursor:String(cursor),collaborations:state.collaborations,workers:state.workers,session_ids:state.sessions.map(s=>s.id),sessions:state.sessions});
  }
  if (pathname === "/api/v1/workspace/streams") return json(res,{streams});
  if (pathname === "/api/v1/collaborations/order-0/cancel" && req.method==="POST") {
    evidence.cancels++;state.collaborations[0].status="canceled";state.collaborations[0].progress_note="";state.sessions[1].status="idle";
    changed("collaboration.updated","order-0");return json(res,state.collaborations[0]);
  }
  if (pathname === "/api/v1/workers/origin-worker/cancel" && req.method==="POST") {
    evidence.workerCancels++;state.workers[0].status="canceled";
    changed("worker.updated","origin-worker");return json(res,{});
  }
  if (pathname.endsWith("/worker-decision") && req.method==="POST") {
    const id=pathname.split("/")[4],s=state.sessions.find(s=>s.id===id);
    let input="";for await(const c of req)input+=c;
    const {question_id}=JSON.parse(input),message=s?.messages.find(m=>m.id===question_id);
    if (!message || message.card_status) return json(res,{},409);
    message.card_status="confirmed";
    if(id==="target-2") {state.collaborations[2].status="completed";state.collaborations[2].completed_at=now();s.status="idle";}
    state.sessions[0].needs_you=state.collaborations[2].status==="waiting_user" || !state.sessions[0].messages.find(m=>m.id==="local-decision").card_status;
    if(id!=="origin")s.needs_you=false;
    evidence.decisions++;changed("session.updated",id);return json(res,{});
  }
  if (pathname === "/api/v1/bots/author/chat" && req.method==="POST") {
    let body="";for await(const chunk of req)body+=chunk;
    const {session_id,message}=JSON.parse(body);
    if(session_id!=="origin"||message!=="Progress?")return json(res,{},400);
    evidence.chats++;
    const s=state.sessions[0];s.messages.push({id:"followup",role:"user",content:message,created_at:now()},
      {id:"progress-reply",role:"assistant",content:"Reply in the origin.",created_at:now()});
    changed("message.created","progress-reply");return json(res,{text:"Reply in the origin."});
  }
  if (pathname.startsWith("/api/")) return json(res,[]);
  const file=resolve(dist,"."+ (pathname==="/"?"/index.html":pathname));
  if (!file.startsWith(dist+sep)||!existsSync(file)) {res.writeHead(404);res.end();return;}
  const types={".html":"text/html",".css":"text/css",".js":"application/javascript",".svg":"image/svg+xml",".json":"application/json",".png":"image/png"};
  res.writeHead(200,{"content-type":types[extname(file)]||"application/octet-stream"});createReadStream(file).pipe(res);
});
async function audit(browser,origin,v) {
  fixture(v.lang);
  const {theme,lang,width,desktop}=v, mobile=width<768, prefix=[desktop?"desktop":"web",width,theme,lang].join("-");
  const t=(zh,en)=>lang==="zh"?zh:en;
  const context=await browser.newContext({viewport:{width,height:mobile?844:1024},colorScheme:theme,locale:t("zh-CN","en-US"),serviceWorkers:"block",reducedMotion:"reduce"});
  try {
    await context.route("**/*",route=>new URL(route.request().url()).origin===origin ? route.continue() : route.abort());
    await context.addInitScript(({theme,lang,desktop})=>{
      localStorage.setItem("skiff.theme",theme);localStorage.setItem("skiff.language",lang);
      localStorage.setItem("skiff.auth.session",JSON.stringify({token:"isolated-fixture",name:"Tester",email:"fixture@example.test",expiresAt:Date.now()+900000}));
      if (desktop) window.skiffDesktop={isDesktop:true,hostname:"Fixture Mac",appVersion:"0.1",
        windowChrome:{platform:"darwin",immersive:true,titleBarHeight:42,controlsSide:"left",insetLeft:75,insetRight:0},
        serverSettings:async()=>({baseUrl:location.origin,clientId:"fixture",proxyMode:"direct",proxyUrl:""}),
        runnerStatus:async()=>({running:true,node_id:"local"}),configureRunner:async()=>({running:true}),startRunner:async()=>({running:true}),stopRunner:async()=>({running:false}),readAvatarCache:async()=>null,writeAvatarCache:async()=>true,setTitleBarTheme:async()=>{}};
    },v);
    const page=await context.newPage();page.setDefaultTimeout(7000);
    const errors=[];page.on("pageerror",e=>errors.push(e.message));
    const capture=name=>page.screenshot({path:join(out,prefix+"-"+name+".png"),animations:"disabled"});
    const chat=id=>page.locator('.bot-workspace[data-session-id="'+id+'"]');
    const card=status=>page.locator('.collaboration-card[data-status="'+status+'"]');
    const bounds=async locator=>{
      const box=await locator.boundingBox();assert.ok(box && box.x>=0 && box.y>=0 && box.x+box.width <= width+1 &&
        box.y+box.height <= page.viewportSize().height+1,JSON.stringify(box));
    };
    await page.goto(origin);await chat("origin").waitFor();
    // Mobile may open the conversation list first.
    if(await page.locator(".context-sidebar:visible").count() && mobile) {
      const row=page.locator(".context-sidebar:visible .session-row").filter({hasText:state.sessions[0].title});
      if(await row.isVisible()) await row.click();
    }
    for(const status of states) {
      const item=card(status);await item.scrollIntoViewIfNeeded();await bounds(item);
      await item.screenshot({path:join(out,prefix+"-card-"+status+".png"),animations:"disabled"});
    }
    await card("waiting_user").scrollIntoViewIfNeeded();await capture("conversation");
    const bookmark=page.locator(".runtime-tabs [data-kind=collaboration]");
    const pop=page.locator(".runtime-panel");
    const label=n=>t(`协作中 · ${n}`,`Collaborating · ${n}`);
    async function openList() {if(mobile && !await page.locator(".context-sidebar:visible").count())await page.locator(".mobile-list-button:visible").click();}
    async function openChat(id) {
      await openList();
      await page.locator(".context-sidebar:visible .session-row").filter({hasText:state.sessions.find(s=>s.id===id).title}).click();
      await chat(id).waitFor();
    }
    const openOrigin=()=>openChat("origin");
    await openChat("idle");
    await bookmark.waitFor({state:"detached"});
    await openList();
    await page.locator(".context-sidebar:visible .session-row").filter({hasText:state.sessions.find(s=>s.id==="other-active").title})
      .locator('.sidebar-status-mark[data-status="running"]').waitFor();

    await openChat("stream-only");
    const bubble=page.locator("[data-live-stream=true]");
    const thinking=bubble.locator(".stream-thinking");
    const author=bubble.locator(".message-author");
    await thinking.waitFor();await bookmark.waitFor({state:"detached"});
    await page.locator(".session-runtime").getByRole("button",{name:t("停止思考","Stop thinking"),exact:true}).waitFor();
    assert.equal(await author.innerText(),t("艾拉","Ella"));
    assert.equal(await author.locator("*").count(),0);
    assert.equal(await thinking.innerText(),"");
    const dots=thinking.locator("i");
    assert.deepEqual(await dots.evaluateAll(nodes=>nodes.map(n=>getComputedStyle(n).animationName)),["none","none","none"]);
    await bounds(thinking);await capture("thinking");
    await page.emulateMedia({reducedMotion:"no-preference"});
    // Sample the animated keyframes deterministically without timing sleeps.
    const frames=await dots.evaluateAll(nodes=>{
      const animations=nodes.map(n=>n.getAnimations()[0]);
      animations.forEach(a=>a.pause());
      return [100,750,1250,1600].map(time=>{
        animations.forEach(a=>a.currentTime=time);
        return [nodes.map(n=>getComputedStyle(n).opacity).join(""), Math.round(nodes[1].getBoundingClientRect().right)];
      });
    });
    assert.ok(new Set(frames.map(([opacity])=>opacity)).size > 1);
    assert.equal(new Set(frames.map(([,right])=>right)).size,1);
    await page.emulateMedia({reducedMotion:"reduce"});
    const first=t("已整理发布清单。","The release checklist is ready.");
    const turn={session_id:"stream-only",bot_id:"author",turn_id:"foreground"};
    Object.assign(streams[0], {seq:1,text:first});
    changed("chat.stream.delta","stream-only",{...turn,seq:1,delta:first});
    await bubble.locator(".markdown").getByText(first,{exact:true}).waitFor();
    await thinking.waitFor({state:"detached"});
    assert.equal(await author.innerText(),t("艾拉","Ella"));
    assert.equal(await author.locator("*").count(),0);
    const cursor=bubble.locator(".markdown p > .stream-cursor");
    assert.deepEqual(await cursor.evaluate(mark=>{
      const previous=document.createRange();
      previous.selectNodeContents(mark.previousSibling);
      const last=Array.from(previous.getClientRects()).at(-1);
      const bounds=mark.getBoundingClientRect(), style=getComputedStyle(mark,"::after");
      return [style.width,style.animationName,Math.abs(bounds.left-last.right)<1,Math.abs(bounds.top-last.top)<1];
    }),["2px","none",true,true]);
    await bookmark.waitFor({state:"detached"});await capture("first-token");
    const stream=state.sessions.find(s=>s.id==="stream-only");
    Object.assign(stream,{status:"idle",active_turn_id:null});
    stream.messages.push({id:"stream-reply",role:"assistant",content:first,turn_id:turn.turn_id,created_at:now()});
    streams=[];
    changed("chat.stream.end","stream-only",{...turn,seq:2,status:"completed",message_id:"stream-reply"});
    await bubble.waitFor({state:"detached"});
    await openOrigin();

    assert.equal(await bookmark.innerText(),label(2));
    const attention=page.locator(".attention-bookmark");
    assert.equal(await attention.innerText(),t("2 项待处理","2 awaiting action"));
    await attention.click();const questions=page.locator(".attention-popover");await bounds(questions);
    assert.equal(await questions.locator("button").count(),2);await capture("needs-you");
    await questions.getByText(t("选择发布窗口","Choose a release window"),{exact:true}).click();
    await page.locator("#message-local-decision.attention-highlight").waitFor();
    await bounds(bookmark);await bookmark.click();await bounds(pop);
    const workerRow=page.locator(".runtime-tabs [data-kind=device]");
    assert.equal(await workerRow.count(),1);
    assert.equal(await pop.locator('[data-kind="collaboration"]').count(),2);
    const targetLink=pop.locator('[data-kind="collaboration"] .runtime-title').filter({hasText:state.collaborations[1].title});
    await capture("bookmark");
    await targetLink.click();
    await page.locator("#message-card-1.search-message-highlight").waitFor();
    await card("running").locator(".collaboration-open").click();await chat("target-1").waitFor();
    await openList();const source=page.locator(".context-sidebar:visible .session-source").first();
    await source.waitFor();assert.equal(await source.innerText(),t("来自 艾拉","From Ella"));await capture("source");
    await openOrigin();
    await card("waiting_user").locator(".collaboration-open").click();await chat("target-2").waitFor();
    await page.getByText(state.sessions[3].messages[0].content,{exact:true}).first().waitFor();
    await openOrigin();
    // An active source projection, including a waiting confirmation in Bot2,
    // must let the owner ask Bot1 for progress while its foreground turn is free.
    await page.locator(".composer textarea").fill("Progress?");assert.equal(await page.locator(".send-button").isEnabled(),true);
    await page.locator(".send-button").click();await page.getByText("Reply in the origin.",{exact:true}).waitFor();
    // Both cards remain actionable after an unrelated reply. Resolving the
    // local one leaves only the cross-Bot target. Resolving that hides the tab.
    await page.locator("#message-local-decision .decision-option").first().click();
    await page.locator("#message-local-decision .primary").click();
    await page.getByRole("button",{name:t("1 项待处理","1 awaiting action")}).click();
    await page.locator(".attention-popover .running-session-item").click();await chat("target-2").waitFor();
    await page.locator("#message-remote-decision.attention-highlight .decision-option").first().click();
    await page.locator("#message-remote-decision .primary").click();
    await attention.waitFor({state:"detached"});await openOrigin();
    state.sessions[2].status="idle";state.collaborations[1].status="completed";state.collaborations[1].result_summary=t("平板排版已核对。","Tablet layout checked.");
    state.sessions[0].messages.push({id:"receipt",role:"assistant",content:t("排版检查已完成。","The layout review is complete."),created_at:now()});
    changed("collaboration.updated","order-1");
    await page.getByText(state.collaborations[1].result_summary,{exact:true}).waitFor();
    await page.getByText(state.sessions[0].messages.at(-1).content,{exact:true}).waitFor();
    assert.equal(await bookmark.innerText(),label(1));
    await bookmark.click();
    await pop.locator('[data-kind="collaboration"] .runtime-stop').click();
    await card("queued").waitFor({state:"detached"});
    await pop.waitFor({state:"detached"});
    await workerRow.click();
    await page.locator(".session-runtime").getByRole("button",{name:t(/^停止 .+ 执行$/, /^Stop .+ execution$/)}).click();
    await pop.waitFor({state:"detached"});await bookmark.waitFor({state:"detached"});await chat("origin").waitFor();
    assert.equal(state.workers[1].status,"queued");
    const oneWay = state.collaborations[1];
    Object.assign(oneWay, {status:"running",expect_reply:false,progress_note:t("单向更新已发出。","One-way update sent.")});
    Object.assign(state.sessions[0], {status:"idle",needs_you:false,has_unread:false});
    Object.assign(state.sessions[2], {status:"running"});
    changed("collaboration.updated",oneWay.id);
    await card("running").getByText(oneWay.progress_note,{exact:true}).waitFor();
    await bookmark.waitFor({state:"detached"});
    Object.assign(oneWay, {status:"waiting_user",progress_note:t("请确认这个版本。","Please approve this version.")});
    state.sessions[2].needs_you=true;
    changed("collaboration.updated",oneWay.id);
    await card("waiting_user").waitFor();
    await openList();
    const originRow = page.locator(".context-sidebar:visible .session-row").filter({hasText:state.sessions[0].title});
    await originRow.waitFor();
    // Read and idle rows do not render a sidebar mark.
    await originRow.locator(".sidebar-status-mark").waitFor({state:"detached"});
    await openOrigin();
    await card("waiting_user").scrollIntoViewIfNeeded();await capture("one-way");
    assert.equal(evidence.full,1);assert.ok(evidence.delta>1);assert.equal(evidence.cancels,1);assert.equal(evidence.workerCancels,1);assert.equal(evidence.chats,1);assert.equal(evidence.decisions,2);assert.deepEqual(errors,[]);
    console.log(prefix,JSON.stringify(evidence),"PASS");
    return {variant:prefix,...evidence};
  } finally {await context.close();}
}
(async()=>{
  await new Promise(done=>server.listen(0,"127.0.0.1",done));
  let browser;
  try {
    browser=await chromium.launch({executablePath:process.env.CHROME_PATH||"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true});
    const evidence=[];for(const v of variants)evidence.push(await audit(browser,"http://127.0.0.1:"+server.address().port,v));
    writeFileSync(join(out,"checks.json"),JSON.stringify(evidence,null,2));
  } finally {
    await browser?.close();for(const res of clients)res.destroy();server.closeAllConnections();server.close();
  }
})().catch(e=>{console.error(e);process.exitCode=1;});
