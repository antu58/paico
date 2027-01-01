/*
 * 在 apps/web 中设置 NODE_PATH 指向 Playwright，先构建：
 * VITE_MODE=remote VITE_API_BASE=/ npm run build && npm --prefix ../desktop run build
 * node src/components/ChatReply.audit.cjs chrome light 390 zh race  # SSE before HTTP
 * node src/components/ChatReply.audit.cjs electron dark 1152 en receipt  # lost POST + offline delta
 * node src/components/ChatReply.audit.cjs electron dark 1152 en retry
 * 用 mine / pai 核对双方的复制、回复、时间顺序与对齐，用 legacy 核对不可回复的旧消息。
 * 末项从下方 actions 选一项。真实客户端 + 本地合成 HTTP 与 SSE，不能证明服务端落库。
 * 核对所选动作 pass 1、跳过 0，按输出目录检查按钮、引文、状态及浮层边界。
 */
const {test} = require("node:test");
const assert = require("node:assert/strict");
const {createServer} = require("node:http");
const {once} = require("node:events");
const {execFileSync} = require("node:child_process");
const {mkdtempSync,realpathSync,readFileSync} = require("node:fs");
const {resolve,join,sep} = require("node:path");
const {chromium,_electron} = require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData} = require("../../../desktop/test/auth-session-harness.cjs");

const fixturePath=process.env.SKIFF_QA_HOST_FIXTURE;
const extension=fixturePath ? JSON.parse(readFileSync(fixturePath,"utf8")) : null;
const workspacePath=extension?.workspacePath ?? "/api/v1/workspace";
const [platform,theme,size,lang,action] = process.argv.slice(2);
const desktop = platform==="electron", width = Number(size), zh = lang==="zh";
const largeText=["markdown","reader"].includes(action) && width===320;
const t = (cn,en)=>zh?cn:en;
const now = new Date().toISOString();
const row = (id,role,content,fields)=>({id,role,content,created_at:now,reply_kind:"message",...fields});
const mine = row("mine","user",t("周末去看展。","Let's visit the exhibition."));
const pai = row("pai","assistant",t("我查了开放时间。","I checked the opening hours."));
const first = row("first","assistant",t("想去哪个展馆？","Which gallery?"),{reply_kind:"question",
  question_card:{kind:"item-decision",task_id:"legacy",activity_id:"first",version:6,title:"Private title"}});
const second = row("second","assistant",t("几点出发？","When shall we leave?"),{reply_kind:"question",
  question_card:{kind:"worker-decision",task_id:"event",activity_id:"second",worker_decision:{
    worker_id:"worker",question_id:"time",kind:"decision",title:"Hidden",summary:t("几点出发？","When shall we leave?"),options:[]}}});
if (action==="question" && !zh) second.content="When should we leave if we want enough time to see both exhibitions, stop for lunch and catch the last train home?";
const messages = [mine,pai,first,second];
if(action==="failure") {
  const old=t("模型未返回答复","The model returned no reply.");
  messages.splice(1,3,...[t("模型请求超时，请重试","Model request timed out. Try again."),old].map((error,i)=>
    row("failure"+i,"assistant",i?old:"",{error,status:"failed",reply_to_message_id:mine.id,retryable:true})));
  messages.push(row("queue","user",t("发送会议记录","Send the notes"),{status:"failed"}));
}
const draft = action==="retry"?t("十点见。","Let's meet at ten."):t("先看东馆。","East Gallery first.");
if (action==="long") pai.content+=t("本月每周一至周五，从上午九点开放到下午五点。","Open Monday through Friday, from nine in the morning until five.").repeat(3);
if (action==="legacy") {
  for (const message of messages) delete message.reply_kind;
  first.question_card.title=t("确认展馆","Choose gallery");
  second.question_card.worker_decision.title=t("出发时间","Departure");
}
if (action==="cycle") for(let i=0;i<10;i++) messages.push(row("note"+i,"user",String(i+1)));
if (action==="boundary") messages.push(
  row("approval","assistant","",{reply_kind:null,question_card:{kind:"agent-approval",activity_id:"approval",
    task_id:"sensitive",approval_id:"open",description:t("请求访问文件","Request file access"),
    expires_at:new Date(Date.now()+600000).toISOString()}}),
  row("resource","assistant","",{reply_kind:null,resource_card:{schema:1,id:"resource",kind:"files",rev:1,title:"Notes",
    items:[{id:"file",name:"notes.txt",preview_kind:"none",node_id:"mac",device_name:"Mac",size_bytes:5,mime_type:"text/plain"}]}}));
const fixtures = require("../../../../packages/protocol/testdata/host-v1/http.json");
const workspace = fixtures.complete.body;
const workers = [];
let avatar="mascot:A1";
const owner="a".repeat(32);
const chat = {id:"chat",bot_id:workspace.bots[0].id,is_main:true,topic_status:null,user_id:owner,title:"Main",status:"idle",updated_at:now,last_message_at:now,needs_you:true,messages};
if (["device","thinking","steps","tool-steps","order","markdown","long-stream","final-report","final-late","final-offline","final-retry","final-revoked"].includes(action)) {
  mine.content=action==="markdown" ? "请核对 `reports/mobile` 中的交付记录。" : t("检查项目目录","Check project folder");
  mine.turn_id=chat.active_turn_id="dispatch";
  chat.status="running";
  chat.needs_you=false;
  messages.splice(1);
}
const linkedTask={id:"linked",code:"T-021",title:t("核对展览时间","Check exhibition hours"),status:"doing",activities:[],updated_at:now};
if (action==="task-links") {
  mine.content=t("展览时间确认了吗？","Are the exhibition hours confirmed?");
  pai.content=t("请查看","See ")+`[${linkedTask.title}](TaSk:t-021)`+t("，另有一项"," and ")+t("[待核实](task:T-999)","[unverified](task:T-999)");
  messages.splice(2);
  chat.needs_you=false;
}
if (action==="reader") {
  const eight="周一\n校对说明\n整理截图\n更新清单\n\n周二\n复现问题\n核对结果";
  mine.content="请逐项复核，标明需要补充的材料。🧭\n\n"+readFileSync(resolve(__dirname,"../../../../tests/fixtures/chat/markdown/reply.md"),"utf8");
  messages.splice(0,messages.length,
    row("wrap","user","i".repeat(405)),
    row("other-source","user",eight+"\n来自其他会话",{source:{kind:"forward",channel:"session"}}),
    row("eight","user",eight),
    row("nine","user",eight+"\n确认交付 🧭",{status:"failed",attachments:[{kind:"file",id:"f",filename:"Notes.txt",size_bytes:32,mime_type:"text/plain"}]}),
    row("reply","assistant","我会按这几项检查。\n\n- 标题与正文\n- 列表层级\n- 代码缩进\n- 表格列宽\n- 小窗口滚动\n- 长路径\n- 复制内容\n- 中英文切换\n- 复验记录"), mine,
    row("ack","assistant",t("我会把缺少的样本和复查结果分开列出。","I’ll list missing samples and review results separately.")));
  chat.needs_you=false;
}
const liveText="正文开始。"+"本期共有二十六个样本，逐项核对交付日期与负责人。\n".repeat(87)+"正文末尾";
let finalReads=0;
const finalText=liveText+(action==="final-late"?"":"\n\n后台报告已到");
const original="请复核以下交付记录。🧭\n\n"+"编号、日期和负责人都要逐项核实。".repeat(125)+"全文末尾";
if (action==="overflow") {
  const preview=Array.from(original).slice(0,400).join(""), full_text_length=Array.from(original).length;
  messages.splice(0,messages.length,row("mine","user",preview,{full_text_length}),row("pai","assistant",preview,{full_text_length}));
  chat.needs_you=false;
}
const toolHistory=action==="tool-steps" && width===320;
const labels=[["查看设备","Checking devices"],["搜索记忆","Searching memory"],["读取技能","Reading skill"]];
if (action==="tool-steps") {
  if(toolHistory) {
    const steps=labels.map(([label,label_en],i)=>({id:"step"+i,label,label_en,status:"succeeded"}));
    messages.unshift(...Array.from({length:334},(_,i)=>[
      row("owner"+i,"user",t("核对上一份报告。","Review the previous report."),{position:i*3+1,turn_id:"old"+i}),
      row("history"+i,"system","",{position:i*3+2,session_id:"chat",status:"sent",activity_turn_id:"old"+i,tool_steps:steps}),
      row("reply"+i,"assistant",t("测试通过。","The tests passed."),{position:i*3+3,turn_id:"old"+i})
    ]).flat());
  }
  mine.content=t("按约定在电脑上跑测试。","Run the tests on my computer using our previous settings.");
  mine.position=messages.length;
}
const historyReads=[], readThrough=[];
if(action==="order") {
  Object.assign(chat,{revision:4800,turn_revision:4799,next_before_cursor:"p4753",unread_count:0});
  Object.assign(mine,{position:4800,quote:{message_id:"early",role:"assistant",content:t("上次整理的目录","Previous project index")}});
}
if (action==="attachment") chat.draft_attachments=[{kind:"file",id:"f",filename:"map.txt",size_bytes:32}];
const other = {...chat,id:"other",is_main:false,topic_status:"active",title:"Notes",needs_you:false,messages:[row("other","assistant","Notes")]};
const uploads=new Map();
const calls = [], unexpected = [], clients = new Set();
let reread = 0;
const gated = ["race","receipt"].includes(action);
const progress=t("已在原任务中追加要求。","I updated the original task.");
const conclusion=t("本次执行失败，任务仍未结项。","This run failed. The task is still open.");
const release = Promise.withResolvers();
const server = createServer(async (req,res)=>{
  const path = new URL(req.url,"http://localhost").pathname;
  const json = (data,status=200)=>res.writeHead(status,{"Content-Type":"application/json","Cache-Control":"no-store"}).end(JSON.stringify(data));
  if (path==="/oauth2/browser-session") return json({protocol_version:1,active:true});
  const account = req.headers.authorization==="Bearer synthetic-two"?"two":"one";
  if (account==="one" && req.headers.authorization!=="Bearer synthetic-one") return json({},401);
  if (action==="task-links" && path==="/api/v1/tasks") {
    calls.push(req.url);
    return json({tasks:[]});
  }
  if (action==="media" && path==="/api/v1/attachments" && req.method==="POST") {
    const file=(await new Response(req,{headers:{"content-type":req.headers["content-type"]}}).formData()).get("file");
    const id="image-"+uploads.size, meta={id,kind:"image",filename:file.name,mime_type:file.type,size_bytes:file.size,content_url:path+"/"+id+"/content"};
    uploads.set(id,{meta,data:Buffer.from(await file.arrayBuffer())});
    return json(meta);
  }
  if (action==="media" && path.startsWith("/api/v1/attachments/")) {
    if(req.method==="DELETE") return json({});
    const file=uploads.get(path.split("/")[4]);
    await new Promise(resolve=>setTimeout(resolve,120));
    return res.writeHead(200,{"Content-Type":"image/png"}).end(file.data);
  }
  const user_id=account==="one"?owner:"b".repeat(32);
  if (path==="/api/me") return json({subject:account,user_id});
  if (path==="/notifications/stream") {
    clients.add(res);
    res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-cache"});
    res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');
    res.on("close",()=>clients.delete(res));
    return;
  }
  if (action.startsWith("final-") && path==="/api/v1/sessions/chat/messages/final/full-text"){
    if(++finalReads===1) {
      if(action==="final-offline")return json({code:"NODE_OFFLINE"},409);
      if(action==="final-revoked")return json({code:"ACCESS_REVOKED"},403);
      if(action==="final-retry"){await new Promise(done=>setTimeout(done,820));return json({code:"UNAVAILABLE"},503);}
    }
    return json({content:finalText});
  }
  if (action==="overflow" && path==="/api/v1/sessions/chat/messages/mine/full-text")return json({code:"NODE_OFFLINE"},409);
  if (action==="overflow" && path==="/api/v1/sessions/chat/messages/pai/full-text")return json({content:original});
  const main = account==="two"?{...chat,user_id,messages:[row("fresh","assistant","Welcome")]}:chat;
  const topics = action==="session"?[other]:[];
  if (path==="/api/v1/bots/"+chat.bot_id+"/topics")return json({main_session:main,items:topics,has_more:false});
  if (path==="/api/v1/workspace/streams") return json({streams:[]});
  if(action==="order" && path==="/api/v1/sessions/chat/messages") {
    const params=new URL(req.url,"http://localhost").searchParams;
    historyReads.push(Object.fromEntries(params));
    const next=params.has("after_cursor");
    const item=next ? row("later","user",t("把两个目录分开。","Keep the two folders separate."),{position:42})
      : row("early","assistant",mine.quote.content,{position:41,thinking_ms:3100});
    return json({items:[{...item,session_id:"chat"}],next_before_cursor:"p41",next_after_cursor:next?"p42":"p41"});
  }
  if(action==="order" && path==="/api/v1/sessions/chat/read") {
    readThrough.push(new URL(req.url,"http://localhost").searchParams.get("through_revision"));
    chat.unread_count=0;
    return json({});
  }
  if (path===workspacePath || path===workspacePath+"/delta") {
    if (action==="device" && extension && workspace.nodes.length===1) {
      const node_id=extension.nodeId;
      workspace.nodes.push({...fixtures.managed.body.nodes[0],node_id,owned:true,is_cloud_pc:true,managed_models:true});
      workspace.onboarding.configured_host_node_ids.push(node_id);
      workspace.onboarding.ready_host_node_ids.push(node_id);
    }
    reread=calls.length;
    if(action==="receipt" && calls.length)return json({},503);
    const sessions = [main,...topics];
    if(["order","reader","tool-steps"].includes(action) && path.endsWith("/delta")) {
      const changed=messages.slice(toolHistory?mine.position-1:0);
      sessions[0]={...main,messages:changed,changed_message_ids:changed.map(m=>m.id)};
    }
    return json({...workspace,cursor:"1",bots:[{...workspace.bots[0],name:action==="thinking"?(width===320?"Ella · Exhibition Research Assistant":t("艾拉","Ella")):"Mia",avatar,skill_ids:[]}],
      tasks:action==="task-links"?[linkedTask]:[],skills:[],workers,connectors:[],schedules:[],notifications:[],sessions});
  }
  if(action==="reader" && path==="/api/v1/sessions/chat/retry" && req.method==="POST"){
    calls.push(await new Response(req).json());
    messages.find(m=>m.id===calls.at(-1).message_id).status="sent";
    chat.revision=2;
    return json({});
  }
  if(action==="receipt" && path==="/api/v1/sessions/chat/messages"){
    const key=new URL(req.url,"http://localhost").searchParams.get("client_message_id");
    return json({items:messages.filter(m=>m.client_message_id===key)});
  }
  if (req.method==="POST" && path==="/api/v1/bots/"+chat.bot_id+"/chat") {
    const request=await new Response(req).json();
    calls.push(request);
    if(gated)await release.promise;
    if(action==="race")return json({},502);
    if (action==="late" || action==="retry" && calls.length===1) return json({},502);
    const source=messages.find(m=>m.id===request.quoted_message_id);
    const conflict=(action==="conflict" || action==="change") && calls.length===1;
    const answer=row(calls.length===2 && action==="change"?"changed":"sent","user",conflict?t("西馆。","West Gallery."):request.message,{
      client_message_id:conflict?"other-client":request.client_message_id,
      quote:source?{message_id:source.id,role:source.role,content:source.content,answered:source.reply_kind==="question"}:null});
    if (source?.reply_kind==="question") source.card_status="confirmed";
    if(action==="media") {
      answer.id="sent"+calls.length;
      answer.attachments=request.attachment_ids.map(id=>uploads.get(id).meta);
    }
    messages.push(answer);
    if (conflict) return json({},409);
    if (action==="lost" || gated) return json({},502);
    return json({queued:false,message:answer,session:chat},action==="question"?202:200);
  }
  if (req.method!=="GET" && /\/(approvals|worker-decision|execution|tasks|message-resources|workspace-action)\b/.test(path))
    unexpected.push(path);
  return json([]);
});

async function signIn(page,account) {
  await page.evaluate(async ({desktop,account})=>{
    const auth={token:"synthetic-"+account,loginId:account,email:account+"@example.test",expiresAt:Date.now()+900000};
    if (desktop) {
      const {baseUrl,clientId}=await window.skiffDesktop.serverSettings();
      await window.skiffDesktop.storeAuthSession({...auth,gateway:baseUrl,clientId});
    } else {
      const key="skiff.auth.session",oldValue=localStorage.getItem(key),newValue=JSON.stringify(auth);
      localStorage.setItem(key,newValue);
      if (account==="two") window.dispatchEvent(new StorageEvent("storage",{key,oldValue,newValue}));
    }
  },{desktop,account});
}

async function verify(page,shot) {
  const loc=selector=>page.locator(selector);
  const msg=id=>loc("#message-"+id);
  const header=clip=>clip ? loc('.pai-motion [data-motion="'+clip+'"]').waitFor()
    : loc(".pai-motion [data-motion]").waitFor({state:"detached"});
  if(action==="task-links") {
    const links=msg("pai").getByRole("link");
    await links.first().waitFor();
    await shot("links");
    await links.first().click();
    await loc(".task-detail h2").waitFor();
    assert.equal(await loc(".task-detail h2").innerText(),linkedTask.title);
    assert.deepEqual(calls,[]);
    await shot("detail");
    await loc(".task-detail").getByRole("button",{name:t("关闭","Close"),exact:true}).click();
    await links.last().click();
    await loc(".toast").getByText(t("任务不存在或无法查看","Task not found or unavailable")).waitFor();
    assert.deepEqual(calls,["/api/v1/tasks?status=all&task_code=T-999"]);
    await shot("missing");
    return;
  }
  if(action==="overflow") {
    await page.evaluate(()=>Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){window.copied=value;}}}));
    const count=Array.from(original).length;
    for (const id of ["mine","pai"]) {
      assert.equal(await msg(id).locator(".read-message").innerText(),t("查看全文（共 "+count+" 字）","Read more ("+count+" characters)"));
      assert.ok(await msg(id).locator(".message-preview").evaluate(el=>getComputedStyle(el).maskImage.includes("linear-gradient")));
    }
    await shot("previews");
    await msg("mine").locator(".read-message").click();
    await page.getByText(t("派派所在电脑当前离线，连上后可查看完整内容","This Pai’s computer is offline. Reconnect to read the full message.")).waitFor();
    await shot("offline");
    await msg("pai").locator(".read-message").click();
    const modal=loc(".message-reader");
    assert.ok((await modal.innerText()).includes("全文末尾"));
    await modal.getByRole("button",{name:t("复制全文","Copy full text")}).click();
    assert.equal(await page.evaluate(()=>window.copied),original);
    await shot("original");
    return;
  }
  if(action==="reader") {
    const trigger=msg("mine").locator(".read-message"),modal=loc(".message-reader");
    const view=loc(".chat-scroll"), count=Array.from(mine.content).length;
    const anchor=()=>trigger.evaluate(el=>[el.getBoundingClientRect().top,el.closest(".chat-scroll").scrollTop,el.closest(".chat-scroll").scrollHeight]);
    const focus=el=>el.evaluate(e=>e.scrollIntoView({block:"center",behavior:"instant"}));
    const open=async()=>{
      await trigger.press("Enter");
      await modal.waitFor();
      await modal.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
    };
    await page.evaluate(()=>{
      Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){window.copied=value;}}});
      document.execCommand=()=>false;
    });
    for (const id of ["reply","other-source","ack"]) assert.equal(await msg(id).locator(".message-preview,.read-message").count(),0);
    const eight=msg("eight").locator(".message-preview");
    assert.equal(await eight.innerText(),messages.find(m=>m.id==="eight").content);
    assert.equal(await eight.evaluate(el=>el.inert),false);
    assert.equal(await trigger.innerText(),t("查看全文（"+count+" 字）","Read more ("+count+" characters)"));
    const preview=msg("mine").locator(".message-preview");
    assert.ok(await preview.evaluate(el=>getComputedStyle(el).maskImage.includes("linear-gradient") && el.scrollHeight>el.clientHeight));
    if (width<768) assert.ok((await trigger.boundingBox()).height>=44);
    await view.evaluate(el=>el.scrollTop=el.scrollHeight);
    await shot("bubble");
    const position=await anchor();
    await open();
    const body=modal.locator(".reply-markdown");
    assert.equal(await body.locator("h1").innerText(),"交付检查记录");
    assert.equal(await body.locator("ul ul li").count(),2);
    assert.equal(await body.locator(".code-head span").innerText(),"bash");
    assert.equal(await body.locator("tbody tr").count(),10);
    assert.ok(await body.evaluate(el=>el.scrollWidth<=el.clientWidth+1 && getComputedStyle(el).userSelect!=="none"));
    await shot("reader");
    await body.locator("h1").selectText();
    assert.equal(await page.evaluate(()=>getSelection().toString()),"交付检查记录");
    await shot("selected");
    await modal.getByRole("button",{name:t("复制全文","Copy full text")}).click();
    assert.equal(await page.evaluate(()=>window.copied),mine.content);
    assert.equal(await loc(".toast[data-tone=success]").innerText(),t("已复制","Copied"));
    await shot("copied");
    await focus(body.locator(".code-block"));
    await loc(".toast[data-tone=success]").waitFor({state:"hidden"});
    await shot("code");
    await body.locator(".table-expand").click();
    assert.equal(await body.locator("tbody tr").count(),12);
    await body.getByRole("button",{name:t("全屏查看表格","View table full screen")}).click();
    await loc(".table-modal").waitFor();
    await page.keyboard.press("Escape");
    await loc(".table-modal").waitFor({state:"detached"});
    await modal.locator(".modal-body").evaluate(el=>el.scrollTop=el.scrollHeight);
    await shot("end");
    for (const close of ["escape","button","backdrop"]) {
      if(close!=="escape") await open();
      if(close==="button") await modal.getByRole("button",{name:t("关闭","Close")}).click();
      else if(close==="escape") await page.keyboard.press("Escape");
      else await page.mouse.click(2,2);
      await modal.waitFor({state:"detached"});
      assert.ok(await trigger.evaluate(el=>el===document.activeElement));
      assert.deepEqual(await anchor(),position);
    }
    await page.evaluate(()=>window.copied=null);
    await msg("mine").locator(".message-copy").click();
    assert.equal(await page.evaluate(()=>window.copied),mine.content);
    const wrap=msg("wrap").locator(".user-bubble");
    if (width>=1152) assert.equal(await wrap.locator(".read-message").count(),0);
    await wrap.evaluate(el=>el.style.width="120px");
    await wrap.locator(".read-message").waitFor();
    await wrap.evaluate(el=>el.style.removeProperty("width"));
    if (width>=1152) await wrap.locator(".read-message").waitFor({state:"detached"});
    const nine=msg("nine");
    await eight.evaluate(el=>el.closest(".user-message").scrollIntoView({block:"start",behavior:"instant"}));
    await view.evaluate(el=>el.scrollTop-=24);
    await loc(".toast[data-tone=success]").waitFor({state:"hidden"});
    assert.match(await nine.locator(".message-attachments").textContent(),/Notes\.txt/);
    assert.equal(await nine.locator(".message-copy").count(),0);
    if (await nine.evaluate(el=>el.getBoundingClientRect().bottom>el.closest(".chat-scroll").getBoundingClientRect().bottom-16)) {
      await shot("eight");
      await focus(nine);
    }
    await shot("boundary");
    await nine.locator(".read-message").click();
    assert.equal(await modal.locator(".modal-body").innerText(),messages.find(m=>m.id==="nine").content);
    await shot("plain");
    await page.keyboard.press("Escape");
    await nine.locator(".failed-turn button").click();
    await nine.locator(".message-copy").waitFor();
    assert.deepEqual(calls,[{message_id:"nine"}]);
    assert.equal(await nine.locator(".failed-turn").count(),0);
    assert.equal(await nine.locator(".read-message").count(),1);
    assert.equal(await nine.locator(".message-attachments").count(),1);
    console.log(JSON.stringify({count,position,closed:3,selection:true,clipboard:true,retry:true}));
    return;
  }
  if(action==="media") {
    const files=await page.evaluate(()=>["teal","orange","indigo"].map((color,i)=>{
      const canvas=document.createElement("canvas");
      canvas.width=i?120:320;canvas.height=i?320:120;
      const ctx=canvas.getContext("2d");ctx.fillStyle=color;ctx.fillRect(0,0,canvas.width,canvas.height);
      return canvas.toDataURL().split(",")[1];
    }));
    for(let round=1;round<=2;round++){
      await loc(".composer input[type=file]").first().setInputFiles(files.map((data,i)=>({
        name:"test"+i+".png",mimeType:"image/png",buffer:Buffer.from(data,"base64")
      })));
      await page.waitForFunction(()=>{
        const images=[...document.querySelectorAll(".draft-image img")];
        return images.length===3 && images.every(img=>img.naturalWidth>0 && getComputedStyle(img).objectFit==="cover");
      });
      await loc(".composer .send-button:enabled").waitFor();
      assert.deepEqual(await loc(".draft-image").evaluateAll(items=>items.map(el=>{
        const rect=el.getBoundingClientRect(),close=el.querySelector(".draft-attachment-remove").getBoundingClientRect();
        return rect.height===rect.width && Math.abs(close.right-rect.right)<5 && Math.abs(close.top-rect.top)<5 && !el.innerText.trim();
      })),[true,true,true]);
      await shot("draft"+round);
      await loc(".draft-attachment-remove").nth(1).click();
      await page.waitForFunction(()=>document.querySelectorAll(".draft-image").length===2);
      await loc(".composer .send-button:enabled").click();
      const sent=msg("sent"+round);
      await sent.locator("img").nth(1).waitFor();
      assert.equal(calls[round-1].attachment_ids.length,2);
      await loc(".chat-scroll").hover();
      await page.mouse.wheel(0,-1000);
      await page.waitForTimeout(300);
      await page.mouse.wheel(0,2400);
      await page.waitForFunction(()=>{const v=document.querySelector(".chat-scroll");return v.scrollHeight-v.clientHeight-v.scrollTop<2;});
      assert(await sent.evaluate(el=>el.getBoundingClientRect().bottom<=document.querySelector(".composer").getBoundingClientRect().top+1));
      await shot("sent"+round);
    }
    return;
  }
  if(action==="failure") {
    for(const m of messages.slice(1)) {
      await msg(m.id).locator(".failed-turn button:enabled").waitFor();
      assert.equal((await msg(m.id).innerText()).split(m.error || m.content).length,2);
    }
    return shot("failure");
  }
  const input=loc(".composer textarea"),send=loc(".composer .send-button");
  const cancel=loc(".composer .quote-cancel"),quote=loc(".composer .quote-link");
  const pill=loc(".composer-overlay .reply-bookmark");
  const count=async n=>pill.filter({hasText:String(n)}).waitFor();
  const highlight=async id=>loc("#message-"+id+".search-message-highlight").waitFor();
  async function select(source) {
    const reply=msg(source.id).locator(".message-reply");
    const copy=msg(source.id).locator(".message-copy");
    assert.equal(await reply.getAttribute("aria-label"),t("回复","Reply"));
    assert.equal(await copy.getAttribute("aria-label"),t("复制","Copy"));
    const l=await copy.boundingBox(),r=await reply.boundingBox();
    assert.ok(l.x+l.width<=r.x+0.5 && Math.abs(l.y-r.y)<1,"Copy must precede reply");
    const heights=await msg(source.id).locator(".message-time svg").evaluateAll(icons=>icons.map(icon=>{
      const box=icon.getBBox(), scale=icon.getScreenCTM().d;
      return (box.height+parseFloat(getComputedStyle(icon).strokeWidth))*scale;
    }));
    const time=await msg(source.id).locator(".message-time time").boundingBox();
    assert.ok(r.x+r.width<=time.x+0.5, "Time must follow reply outside the hit area");
    const edge=await msg(source.id).locator(source.role==="user"?".user-bubble":".message-content").boundingBox();
    const copyIcon=await copy.locator("svg").boundingBox();
    assert.ok(Math.abs(source.role==="user"?edge.x+edge.width-time.x-time.width:copyIcon.x+copyIcon.width/2-edge.x-12)<1);
    if(source.reply_kind==="question") {
      const badge=await reply.locator(".reply-status.pending").boundingBox();
      assert.equal(heights.length,1);
      assert.equal(await reply.getAttribute("aria-description"),null);
      assert.ok(badge.width < (zh ? 44 : 65));
      assert.ok(badge.x>=r.x && badge.x+badge.width<=r.x+r.width);
      assert.ok(Math.abs(badge.y+badge.height/2-time.y-time.height/2)<1);
    } else {
      const replyIcon=await reply.locator("svg").boundingBox();
      const distance=replyIcon.x+replyIcon.width/2-copyIcon.x-copyIcon.width/2;
      assert.ok(distance>=27 && distance<=31);
      assert.equal(heights.length,2);
    }
    assert.ok(heights.every(h=>h>=8 && h<=10.5), "Keep ink close to the 11px clock digits");
    assert.ok([l,r].every(b=>Math.abs(b.y+b.height/2-time.y-time.height/2)<1));
    if (!desktop && width<768) assert.ok([l.width,l.height,r.width,r.height].every(v=>v>=44));
    if (action==="question" && width>=768) {
      await reply.hover();
      await page.waitForFunction(el=>getComputedStyle(el,"::after").opacity==="1",await reply.elementHandle());
      assert.equal(await reply.evaluate(el=>getComputedStyle(el,"::after").content),JSON.stringify(t("回复","Reply")));
      await page.mouse.move(0,0);
      await copy.press("Tab");
      assert.ok(await reply.evaluate(el=>el.matches(":focus-visible")));
      await shot("focus");
      await reply.press("Enter");
      await quote.filter({hasText:source.content}).waitFor();
      await cancel.click();
      assert.equal(await quote.count(),0);
      assert.equal(await input.inputValue(),draft);
      assert.deepEqual(calls,[]);
    }
    if (action==="mine") {
      await copy.press("Tab");
      assert.ok(await reply.evaluate(el=>el===document.activeElement));
    } else if (action==="pai" && width>=768) await reply.hover();
    if (action==="mine" || (action==="pai" && width>=768)) {
      await page.waitForFunction(el=>getComputedStyle(el,"::after").opacity==="1",await reply.elementHandle());
      assert.equal(await reply.evaluate(el=>getComputedStyle(el,"::after").content),JSON.stringify(t("回复","Reply")));
      await shot("tooltip");
    }
    if (action==="mine") await reply.press("Enter");
    else await reply.click();
    assert.ok(await input.evaluate(el=>el===document.activeElement));
    await quote.filter({hasText:source.content}).waitFor();
    assert.equal(await quote.locator("strong").innerText(),source.role==="assistant"?"Mia":t("我","Me"));
    assert.equal(await input.inputValue(),draft);
  }
  let seq=0;
  function emit(type, fields={},message) {
    const payload={session_id:"chat",bot_id:chat.bot_id,turn_id:chat.active_turn_id,...fields};
    const data={type,event_id:String(++seq),user_id:owner,resource_type:"session",resource_id:"chat",occurred_at:new Date().toISOString(),payload};
    if(message)Object.assign(data,{resource_type:"message",resource_id:message.id,payload:{session_id:"chat",role:message.role,...fields}});
    assert.ok(clients.size);
    for (const res of clients) res.write("id: "+seq+"\nevent: "+type+"\ndata: "+JSON.stringify(data)+"\n\n");
  }
  async function streamMetrics() {
    const perf=await page.context().newCDPSession(page);
    await perf.send("Performance.enable");
    return async()=>Object.fromEntries((await perf.send("Performance.getMetrics")).metrics.map(({name,value})=>[name,value]));
  }
  if (action.startsWith("final-")) {
    const late=action==="final-late", live=loc("[data-live-stream] .markdown");
    const full=liveText,saved=finalText;
    await loc(".stream-thinking").waitFor();
    emit("chat.stream.start",{seq:0});
    emit("chat.stream.delta",{seq:1,delta:full.slice(0,-4)});
    await live.filter({hasText:"正文开始"}).waitFor();
    const tail=()=>emit("chat.stream.delta",{turn_id:"dispatch",seq:2,delta:"正文末尾"});
    if (!late) { tail(); await live.filter({hasText:"正文末尾"}).waitFor(); }
    const final=row("final","assistant",saved.slice(0,480),
      {full_text_length:saved.length,turn_id:"dispatch",reply_to_message_id:"mine"});
    messages.push(final); chat.status="idle"; chat.active_turn_id=null;
    if (late) { emit("message.created",{operation:"insert"},final); await msg("final").waitFor(); tail(); }
    const updated=page.waitForResponse(r=>r.url().includes("workspace") && r.status()===200);
    emit("chat.stream.end",{turn_id:"dispatch",seq:3,status:"completed",message_id:"final"});
    await updated; await msg("final").waitFor();
    if(action==="final-offline"){
      await page.getByText(t("派派所在电脑当前离线，连上后可查看完整内容","This Pai’s computer is offline. Reconnect to read the full message.")).waitFor();
    }
    if(action==="final-revoked"){
      await msg("final").locator(".read-message").waitFor();
      assert.ok(!(await msg("final").innerText()).includes("正文末尾"));
      return;
    }
    if(action==="final-retry" || action==="final-offline"){
      const retry=msg("final").getByRole("button",{name:t("重试同步","Retry sync")});
      await retry.waitFor();
      assert.ok((await msg("final").innerText()).includes("正文末尾"));
      assert.equal(await msg("final").locator(".read-message").count(),0);
      await shot("pending");
      await retry.click();
    }
    await msg("final").filter({hasText:late?"正文末尾":"后台报告已到"}).waitFor({timeout:3000});
    assert.equal(await msg("final").locator(".read-message").count(),0);
    await shot("current");
    const rowText=await msg("final").innerText();
    assert.ok(rowText.includes("正文末尾") && (late||rowText.includes("后台报告已到")),"当前页缺正文末尾");
    await page.reload();
    await msg("final").locator(".read-message").waitFor();
    assert.ok(!(await msg("final").innerText()).includes("正文末尾"));
    return;
  }
  if(action==="long-stream") {
    const live=loc("[data-live-stream] .markdown");
    await loc(".stream-thinking").waitFor();
    const metrics=await streamMetrics();
    const atTail=()=>page.waitForFunction(()=>{
      const el=document.querySelector(".chat-scroll");
      return el.scrollHeight-el.scrollTop-el.clientHeight<2;
    });
    emit("chat.stream.start",{seq:0});
    let part=0,content="";
    const deltas=24,rows=720,items=1400;
    for(const kind of ["table","list"]) {
      const table=kind==="table",n=table?rows:items;
      const line=i=>table ? "| Q"+i+" | **Audit** | Web | Mac | 42 | 100% | 3 | Ready |" : "- Q"+i+" **Audit** Web · Mac · Ready";
      content+=(table?"| ID | Task | App | OS | Items | Rate | Runs | State |\n|---|---|---|---|---|---|---|---|\n":"\n\n")+
        Array.from({length:n},(_,i)=>line(i+1)).join("\n");
      emit("chat.stream.snapshot",{seq:++part,text:content});
      await live.getByText(table?"Q1":"Q"+items,{exact:table}).first().waitFor();
      await atTail();
      const track=await live.evaluateHandle(el=>{
        let frames=0,queued=false,previous=performance.now(),maxGap=0;
        const observer=new MutationObserver(()=>{
          if(queued)return;
          queued=true;
          requestAnimationFrame(()=>{
            queued=false;
            const now=performance.now();
            maxGap=Math.max(maxGap,now-previous);previous=now;frames++;
          });
        });
        observer.observe(el,{subtree:true,characterData:true,childList:true});
        return ()=>{observer.disconnect();return {frames,maxGap:Math.round(maxGap)};};
      });
      const before=await metrics(),start=performance.now();
      for(let i=1;i<=deltas;i++) {
        await new Promise(resolve=>setTimeout(resolve,60));
        const delta="\n"+line(n+i);
        content+=delta;
        emit("chat.stream.delta",{seq:++part,delta});
      }
      await live.filter({hasText:table?String(n+deltas):"Q"+(n+deltas)}).waitFor();
      await atTail();
      const paint=await track.evaluate(stop=>new Promise(resolve=>requestAnimationFrame(()=>resolve(stop()))));
      const after=await metrics(),ms=name=>Math.round((after[name]-before[name])*1000);
      console.log(JSON.stringify({kind,deltas,...paint,elapsedMs:Math.round(performance.now()-start),
        scriptMs:ms("ScriptDuration"),layoutMs:ms("LayoutDuration"),layouts:after.LayoutCount-before.LayoutCount}));
      await shot(kind);
    }
    const view=loc(".chat-scroll");
    await view.hover();
    await page.mouse.wheel(0,-320);
    await page.waitForFunction(()=>{
      const el=document.querySelector(".chat-scroll");
      return el.scrollHeight-el.scrollTop-el.clientHeight>200;
    });
    const top=await view.evaluate(el=>el.scrollTop);
    const delta="\n- Final item";
    content+=delta;
    emit("chat.stream.delta",{seq:++part,delta});
    await live.getByText("Final item").waitFor();
    assert.ok(Math.abs(await view.evaluate(el=>el.scrollTop)-top)<2);
    messages.push(row("final","assistant",content.slice(0,400),{full_text_length:Array.from(content).length,turn_id:"dispatch",reply_to_message_id:"mine"}));
    chat.active_turn_id=null;
    chat.status="idle";
    emit("chat.stream.end",{turn_id:"dispatch",seq:part+1,status:"completed",message_id:"final"});
    const md=msg("final").locator(".markdown");
    await md.locator(".markdown-table").scrollIntoViewIfNeeded();
    await shot("sealed");
    await md.locator(".table-expand").click();
    assert.equal(await md.locator("tbody tr").count(),rows+deltas);
    assert.equal(await md.locator("li").count(),items+deltas+1);
    assert.equal(await md.locator("li").last().innerText(),"Final item");
    assert.equal(await loc(".stream-cursor").count(),0);
    return;
  }
  if(action==="markdown") {
    const content=readFileSync(resolve(__dirname,"../../../../tests/fixtures/chat/markdown/reply.md"),"utf8");
    const live=loc("[data-live-stream] .markdown"),view=loc(".chat-scroll");
    await loc(".stream-thinking").waitFor();
    await page.evaluate(()=>{
      Object.defineProperty(navigator,"clipboard",{value:{async writeText(value){window.copied=value;}}});
      document.execCommand=()=>false;
    });
    emit("chat.stream.start",{seq:0});
    const split=content.indexOf("| 主题 |");
    let part=0;
    async function feed(text) {
      for(const delta of text.match(/[\s\S]{1,5}/gu)) {
        emit("chat.stream.delta",{seq:++part,delta});
        await new Promise(resolve=>setTimeout(resolve,8));
      }
    }
    const metrics=await streamMetrics();
    const before=await metrics(),start=performance.now();
    await feed(content.slice(0,split));
    await live.locator("tbody tr").nth(8).waitFor();
    await page.waitForFunction(()=>{
      const el=document.querySelector(".chat-scroll");
      return el.scrollHeight-el.scrollTop-el.clientHeight<2;
    });
    const h1=await live.locator("h1").elementHandle();
    await view.hover();
    await page.mouse.wheel(0,-240);
    await page.waitForFunction(()=>{
      const el=document.querySelector(".chat-scroll");
      return el.scrollHeight-el.scrollTop-el.clientHeight>120;
    });
    const track=await view.evaluateHandle(el=>{
      const position=()=>el.querySelector(".code-block").getBoundingClientRect().top;
      const top=el.scrollTop,y=position();
      let peakDrift=0,frames=0,id;
      function sample() {
        peakDrift=Math.max(peakDrift,Math.abs(el.scrollTop-top),Math.abs(position()-y));
        frames++;
        id=requestAnimationFrame(sample);
      }
      sample();
      return ()=>{cancelAnimationFrame(id);return {frames,peakDrift,scrollDrift:Math.abs(el.scrollTop-top),anchorDrift:Math.abs(position()-y)};};
    });
    await feed(content.slice(split));
    await live.locator("p").filter({hasText:"模块并更新报告。"}).locator(".stream-cursor").waitFor({state:"attached"});
    assert.ok(await h1.evaluate(el=>el.isConnected));
    const after=await metrics();
    const ms=name=>Math.round((after[name]-before[name])*1000);
    console.log(JSON.stringify({deltas:part,elapsedMs:Math.round(performance.now()-start),
      layouts:after.LayoutCount-before.LayoutCount,layoutMs:ms("LayoutDuration"),scriptMs:ms("ScriptDuration")}));
    const body=await live.innerText();
    await shot("stream");
    messages.push(row("final","assistant",content,{turn_id:"dispatch",reply_to_message_id:"mine"}));
    chat.active_turn_id=null;
    chat.status="idle";
    emit("chat.stream.end",{turn_id:"dispatch",seq:part+1,status:"completed",message_id:"final"});
    const md=msg("final").locator(".markdown");
    await md.waitFor();
    assert.equal(await md.innerText(),body);
    assert.equal(await loc(".stream-cursor").count(),0);
    const drift=await track.evaluate(stop=>stop());
    console.log(JSON.stringify(drift));
    assert.ok(drift.frames>1 && drift.peakDrift<2 && drift.scrollDrift<2 && drift.anchorDrift<2);
    assert.match(await view.evaluate(el=>getComputedStyle(el).maskImage),/28px/);
    const fontSize=largeText?18:width<768?14:15;
    assert.equal(await msg("mine").locator("code").evaluate(el=>getComputedStyle(el).borderWidth),"1px");
    assert.deepEqual(await md.evaluate(el=>{
      const s=getComputedStyle(el),code=getComputedStyle(el.querySelector("p code"));
      return [s.fontSize,parseFloat(s.lineHeight).toFixed(2),s.color,code.fontSize,code.borderWidth,code.color,code.backgroundColor];
    }),[fontSize+"px",(fontSize*1.78).toFixed(2),theme==="light"?"rgb(31, 35, 41)":"rgb(230, 232, 236)",largeText?"18px":"12px","0px",
      theme==="light"?"rgb(59, 70, 168)":"rgb(180, 185, 255)",theme==="light"?"rgba(94, 106, 210, 0.09)":"rgba(164, 170, 255, 0.13)"]);
    assert.equal(await md.locator("ul ul li").count(),2);
    assert.deepEqual(await md.evaluate(el=>{
      const style=selector=>getComputedStyle(el.querySelector(selector));
      const h2=style("h2"),pre=style("pre");
      return [style("p").marginBottom,h2.marginTop,h2.borderTopWidth,h2.fontWeight,h2.fontSize,h2.columnGap,style("h2 + h3").marginTop,
        style("li").marginTop,style("blockquote").borderLeftWidth,style(".code-block").borderRadius,
        parseFloat(pre.lineHeight)/parseFloat(pre.fontSize),style(".table-frame").borderRadius,style("th").whiteSpace,style("td").padding];
    }),["13px","23px","0px","600",(largeText?18:fontSize+1)+"px","8px","0px","4px","2px","7px",1.5,"8px","nowrap","6px 10px"]);
    assert.equal(await md.locator(".code-head span").innerText(),"bash");
    assert.deepEqual(await md.locator("th").evaluateAll(cells=>cells.map(c=>getComputedStyle(c).textAlign)),["start","right","right","start","start"]);
    assert.equal(await md.locator("tbody td").nth(1).evaluate(el=>getComputedStyle(el).fontVariantNumeric),"tabular-nums");
    await view.evaluate(el=>el.scrollTop=0);
    await shot("head");
    const focus=target=>target.evaluate(el=>el.scrollIntoView({block:"center",behavior:"instant"}));
    await focus(md.locator(".code-block"));
    const button=md.locator(".code-block button");
    if(width<768) assert.ok(await button.evaluate(el=>el.offsetWidth>=44 && el.offsetHeight>=44));
    if(largeText) {
      const left=(await button.boundingBox()).x;
      assert.ok(await md.locator("pre").evaluate(el=>{el.scrollLeft=el.scrollWidth;return el.scrollLeft>0;}));
      assert.equal((await button.boundingBox()).x,left);
    }
    await button.click();
    assert.equal(await page.evaluate(()=>window.copied),content.split("```bash\n")[1].split("```")[0]);
    assert.equal(await loc(".toast[data-tone=success]").innerText(),t("已复制","Copied"));
    await shot("code");
    const table=md.locator(".markdown-table"),toggle=table.locator(".table-expand");
    assert.equal(await table.locator("tbody tr").count(),10);
    await table.getByRole("button",{name:t("复制表格","Copy table")}).click();
    const cells=content.split("\n").filter(line=>line.startsWith("| ")&&!line.includes("---"))
      .map(line=>line.slice(2,-2).split(" | ").join("\t")).join("\n");
    assert.equal(await page.evaluate(()=>window.copied),cells);
    await loc(".toast[data-tone=success]").waitFor({state:"hidden"});
    await focus(table);
    await shot("folded");
    await table.getByRole("button",{name:t("全屏查看表格","View table full screen")}).click();
    const modal=loc(".table-modal");
    await modal.waitFor();
    await modal.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
    assert.equal(await modal.locator("tbody tr").count(),12);
    await shot("full");
    await page.evaluate(()=>window.copied=null);
    await modal.getByRole("button",{name:t("复制表格","Copy table")}).click();
    assert.equal(await page.evaluate(()=>window.copied),cells);
    await page.keyboard.press("Escape");
    await modal.waitFor({state:"detached"});
    await toggle.click();
    assert.equal(await table.locator("tbody tr").count(),12);
    await toggle.click();
    assert.equal(await table.locator("tbody tr").count(),10);
    const viewport=table.locator(".table-viewport");
    const overflow=await viewport.evaluate(el=>el.scrollWidth>el.clientWidth+1);
    if(width<768) assert.ok(overflow);
    if(overflow) {
      await table.locator(".table-frame[data-more]").waitFor();
      await viewport.evaluate(el=>el.scrollTo({left:el.scrollWidth,behavior:"instant"}));
      await table.locator(".table-frame:not([data-more])").waitFor();
      await view.evaluate(el=>el.scrollTop=el.scrollHeight);
      await loc(".toast[data-tone=success]").waitFor({state:"hidden"});
      await shot("end");
    }
    return;
  }
  if(action==="order") {
    await loc(".stream-thinking").waitFor();
    emit("chat.stream.start",{turn_revision:4799,seq:0,waiting_ms:4900,started_at:now});
    await loc(".thinking-time").filter({hasText:t("已思考","Thinking")}).waitFor();
    const answer=t("两个目录都找到了。","I found both folders.");
    emit("chat.stream.delta",{turn_revision:4799,seq:1,thinking_ms:5100,delta:answer});
    emit("chat.stream.start",{turn_id:"retired",turn_revision:1,seq:0});
    emit("chat.stream.delta",{turn_id:"retired",turn_revision:1,seq:1,delta:"obsolete"});
    await loc("[data-live-stream] .thinking-duration").filter({hasText:t("已思考 5 秒","Thought for 5s")}).waitFor();
    await loc("[data-live-stream] .markdown").filter({hasText:answer}).waitFor();
    await shot("stream");
    await msg("mine").locator(".quote-link").click();
    await highlight("early");
    assert.equal(await loc("#message-mine,[data-live-stream]").count(),0);
    assert.deepEqual(historyReads,[{message_limit:"48",message_id:"early"}]);
    messages.push(row("done","assistant",answer,{position:4801,turn_id:"dispatch",thinking_ms:5100,reply_to_message_id:"mine"}));
    Object.assign(chat,{active_turn_id:null,status:"idle",revision:4802,unread_count:1});
    emit("chat.stream.end",{seq:2,status:"completed",turn_id:"dispatch",turn_revision:4799,message_id:"done"});
    await loc(".history-latest").filter({hasText:"1"}).waitFor();
    assert.ok(await loc(".history-return button").evaluateAll(row=>row.length===3 && row.every(el=>el.offsetWidth>=44 && el.offsetHeight>=44)));
    await loc(".history-next").click();
    await msg("later").waitFor();
    assert.deepEqual(historyReads[1],{message_limit:"48",after_cursor:"p41"});
    assert.equal(await loc("#message-done,#message-mine,[data-live-stream]").count(),0);
    assert.deepEqual(readThrough,[]);
    await shot("history");
    await loc(".history-latest").click();
    await msg("done").waitFor();
    await page.waitForFunction(()=>!document.querySelector(".history-return"));
    assert.equal(await loc("#message-early,#message-later,[data-live-stream]").count(),0);
    assert.equal(await loc(".message-content").filter({hasText:answer}).count(),1);
    assert.equal(await loc(".chat-inner").filter({hasText:"obsolete"}).count(),0);
    assert.equal(historyReads.length,2,JSON.stringify(historyReads));
    await shot("latest");
    assert.deepEqual(readThrough,["4802"]);
    return;
  }
  if (action==="tool-steps") {
    await loc(".stream-thinking").waitFor();
    await header("ponder");
    emit("chat.stream.start",{seq:0});
    const group=row("tools","system","",{activity_turn_id:"dispatch",position:mine.position+1,session_id:"chat",status:"sent",reply_kind:null,tool_steps:[]});
    const text=row("transition","assistant",t("找到了之前的约定。","I found the previous settings."),{activity_turn_id:"dispatch",position:mine.position+2});
    const view=loc(".chat-scroll");
    const end=async()=>{
      const gap=await view.evaluate(v=>v.scrollHeight-v.clientHeight-v.scrollTop);
      assert.ok(gap<2,"gap below the current step: "+gap+"px");
    };
    let historyPage;
    if(toolHistory) {
      const ids=[];
      for(const page of await loc(".chat-page").all()) {
        await page.scrollIntoViewIfNeeded();
        await page.locator('[data-message-id^="reply"]').first().waitFor();
        const batch=await page.locator('[data-message-id^="reply"]').evaluateAll(rows=>rows.map(r=>r.dataset.messageId));
        if(batch.includes("reply30"))historyPage=page;
        ids.push(...batch);
      }
      assert.deepEqual(ids,Array.from({length:334},(_,i)=>"reply"+i));
      await view.evaluate(v=>v.scrollTop=v.scrollHeight);
    }
    messages.push(group);
    for(const [label,label_en] of labels) {
      const index=group.tool_steps.length;
      group.tool_steps.push({id:"step"+index,label,label_en,status:"running"});
      emit("message.created",{operation:index?"update":"insert"},group);
      await header("work");
      assert.equal(await msg("tools").count(),0);
      if(toolHistory)assert.ok(await loc(".chat-page [data-message-id]").count()<=160);
      assert.equal(await loc(".tool-steps").count(),0);
      await loc(".stream-thinking").waitFor();
      if(index===2){await shot("running");await end();}
      group.tool_steps[index].status="succeeded";
      emit("message.created",{operation:"update"},group);
      assert.equal(await msg("tools").count(),0);
      if(index===1) {
        messages.push(text);
        emit("message.created",{operation:"insert"},text);
        await msg(text.id).filter({hasText:text.content}).waitFor();
      }
    }
    text.content+=t("先跑单元测试，完成后再核对报告。"," I’ll run the unit tests first and then review the report.");
    emit("message.created",{operation:"update"},text);
    await msg(text.id).filter({hasText:text.content}).waitFor();
    await shot("collapsed");
    await end();
    assert.equal(await loc(".tool-steps").count(),0);
    if(toolHistory) {
      await historyPage.scrollIntoViewIfNeeded();
      await msg("reply30").scrollIntoViewIfNeeded();
      const top=(await msg("reply30").boundingBox()).y;
      text.content+=t("确认后我会告诉你结果。"," I’ll let you know the result.");
      emit("message.created",{operation:"update"},text);
      await msg(text.id).filter({hasText:text.content}).waitFor();
      assert.equal((await msg("reply30").boundingBox()).y,top);
      await view.evaluate(v=>v.scrollTop=v.scrollHeight);
    }
    await input.focus();
    const card=row("device","assistant","",{position:mine.position+3,activity_turn_id:"dispatch",task_card:{id:"device",
      kind:"request",created_at:now,created_seq:1,task_code:"T-021",from_kind:"pai",to_kind:"device",to_name:"MacBook Pro",
      status:"running",description:mine.content,need_callback:true}});
    workers.push({id:"device",session_id:"chat",bot_id:chat.bot_id,node_id:workspace.nodes[0].node_id,task:mine.content,status:"running",engine:"codex"});
    messages.push(card);
    emit("message.created",{operation:"insert"},card);
    await msg("device").getByRole("button",{name:t("发给 MacBook Pro","To MacBook Pro")}).waitFor();
    await header();
    assert.deepEqual(await loc(".chat-inner > .chat-page > [data-message-id]").evaluateAll(rows=>rows.slice(-3).map(r=>r.dataset.messageId)),
      ["mine","transition","device"]);
    assert.ok(await input.evaluate(el=>el===document.activeElement));
    await shot("dispatch");
    return;
  }
  if (action==="steps") {
    const dots=loc(".stream-thinking"),stop=loc(".stop-response");
    await dots.waitFor();
    await header("ponder");
    const first=t("项目里有两个目录。","The project has two folders.");
    const second=t("两个目录都包含测试。","Both folders contain tests.");
    for (const [id,body] of [["step1",first],["step2",second]]) {
      messages.push(row(id,"assistant",body,{activity_turn_id:"dispatch"}));
      emit("message.created");
      await msg(id).filter({hasText:body}).waitFor();
      await dots.waitFor();
      await stop.waitFor();
      await header("work");
      await shot(id);
    }
    const answer=t("检查完成。","Review complete.");
    emit("chat.stream.delta",{seq:1,delta:answer});
    await loc("[data-live-stream] .markdown").filter({hasText:answer}).waitFor();
    await header();
    messages.push(row("final","assistant",answer,{turn_id:"dispatch",reply_to_message_id:"mine"}));
    chat.active_turn_id=null;
    chat.status="idle";
    emit("chat.stream.end",{turn_id:"dispatch",seq:2,status:"completed",message_id:"final"});
    await msg("final").waitFor();
    for(const body of [first,second,answer])assert.equal(await loc(".message-content").filter({hasText:body}).count(),1);
    assert.equal(await stop.count(),0);
    return shot("final");
  }
  if (action==="thinking") {
    const dots=loc(".stream-thinking"),timer=loc(".stream-thinking .thinking-time");
    await dots.waitFor();
    await page.waitForFunction(()=>document.fonts.status==="loaded");
    const before=await dots.boundingBox();
    emit("chat.stream.start",{seq:0});
    await header("ponder");
    await shot("before");
    assert.equal(await timer.isVisible(),false);
    await timer.filter({hasText:t("已思考 3 秒","Thinking · 3s")}).waitFor();
    assert.equal((await dots.boundingBox()).x,before.x);
    const name=await dots.locator("i").last().boundingBox(),time=await timer.boundingBox();
    assert.ok(Math.abs(time.y+time.height/2-name.y-name.height/2)<5 && Math.abs(time.x-name.x-name.width-9)<1);
    assert.equal(await timer.getAttribute("aria-hidden"),"true");
    await shot("thinking");
    const delta=t("我查到了项目目录。","I found the project folder.");
    emit("chat.stream.delta",{seq:1,delta});
    await loc("[data-live-stream] .markdown").filter({hasText:delta}).waitFor();
    assert.equal(await dots.count()+await timer.count(),0);
    await header();
    return shot("first");
  }
  if (action==="device") {
    const dots=loc(".stream-thinking"),bubble=loc("[data-live-stream=true]"),stop=loc(".stop-response");
    const device=workspace.nodes.at(-1),name=device.is_cloud_pc?t(extension.zh,extension.en):"MacBook Pro";
    const work=loc(".chat-signal");
    const label=t("进行中","In progress");
    await dots.waitFor();
    await stop.waitFor();
    await header("ponder");
    await shot("thinking");
    for (const id of ["one","two"]) {
      workers.push({id,stop_id:id,session_id:"chat",bot_id:chat.bot_id,node_id:device.node_id,task:mine.content,status:"running",engine:"codex"});
      messages.push(row(id,"assistant","",{activity_turn_id:"dispatch",task_card:{id,kind:"request",created_at:now,
        created_seq:workers.length,title:mine.content,from_kind:"pai",to_kind:"device",to_name:name,status:"running",description:mine.content,need_callback:true}}));
    }
    emit("message.created");
    await work.filter({hasText:label}).waitFor();
    assert.equal(await loc(".handoff-card").count(),2);
    assert.equal(await bubble.count(),0);
    await stop.waitFor();
    await header();
    await shot("parallel");
    await work.click();
    const panel=loc("dialog.chat-hub[open]");
    await panel.locator("[data-kind=device]").waitFor();
    assert.equal(await panel.locator("[data-kind=device]").count(),1);
    await page.keyboard.press("Escape");
    await panel.waitFor({state:"detached"});
    assert.equal(await bubble.count(),0);
    function finish(index) {
      workers[index].status=index?"succeeded":"canceled";
      messages[index+1].task_card.status=index?"done":"canceled";
      emit("worker.updated");
    }
    const title=t("发给 "+name,"To "+name)+" · "+mine.content;
    assert.deepEqual(await loc(".handoff-card .activity-toggle").evaluateAll(rows=>rows.map(item=>item.getAttribute("aria-label"))),[title,title]);
    const note=t("已追加引导","Guidance added");
    messages[2].task_card.progress_note=note;
    emit("worker.updated");
    await msg("two").locator(".activity-toggle").click();
    assert.equal(await msg("two").locator(".activity-content").filter({hasText:note}).count(),0);
    await msg("two").locator(".activity-toggle").click();
    assert.equal(await loc(".handoff-card").count(),2);
    assert.equal(await bubble.count(),0);
    await work.filter({hasText:label}).waitFor();
    finish(0);
    await msg("one").locator(".activity-toggle").click();
    await msg("one").locator(".activity-stop").waitFor({state:"detached"});
    await msg("one").locator(".activity-toggle").click();
    assert.equal(await msg("one").locator(".activity-toggle").getAttribute("aria-label"),title);
    await work.filter({hasText:label}).waitFor();
    assert.equal(await bubble.count(),0);
    await shot("remaining");
    emit("chat.stream.start",{seq:0});
    emit("chat.stream.delta",{seq:1,delta:progress});
    await bubble.filter({hasText:progress}).waitFor();
    await shot("progress");
    chat.active_turn_id=null;
    emit("chat.stream.end",{turn_id:"dispatch",seq:2,status:"completed"});
    await stop.waitFor({state:"detached"});
    await bubble.waitFor({state:"detached"});
    await input.fill(draft);
    assert.ok(await send.isEnabled());
    await input.fill("");
    await shot("async");
    messages.push(row("receipt","assistant","",{task_card:{id:"receipt",kind:"receipt",created_at:now,
      created_seq:3,receipt_source:"reply",from_kind:"device",to_kind:"pai",from_name:name,status:"pending",outcome:"succeeded",reply_to_message_id:"two",description:"",need_callback:false}}));
    finish(1);
    await work.waitFor({state:"detached"});
    await msg("receipt").waitFor();
    assert.equal(await msg("receipt").locator(".activity-toggle").getAttribute("aria-label"),t("来自 "+name,"From "+name));
    assert.equal(await bubble.count(),0);
    assert.ok(await msg("receipt").locator(".activity-peer strong").evaluate(el=>el.scrollWidth<=el.clientWidth),
      "a short device name must fit even without a subject");
    chat.active_turn_id="wake";
    emit("chat.stream.start",{seq:0});
    await dots.waitFor();
    await header("ponder");
    await shot("wake");
    const reply=t("检查完毕。","Review complete.");
    emit("chat.stream.delta",{seq:1,delta:reply});
    await bubble.filter({hasText:reply}).waitFor();
    await header();
    await shot("reply");
    messages.push(row("final","assistant",reply,{turn_id:"wake"}));
    chat.active_turn_id=null;
    chat.status="idle";
    emit("chat.stream.end",{turn_id:"wake",seq:2,status:"completed",message_id:"final"});
    await msg("final").waitFor();
    assert.equal(await bubble.count(),0);
    assert.equal(await stop.count(),0);
    return shot("final");
  }
  if (action==="fast-failure") {
    chat.active_turn_id="dispatch";
    emit("chat.stream.start",{seq:0});
    emit("chat.stream.delta",{seq:1,delta:progress});
    await page.getByText(progress,{exact:false}).first().waitFor();
    for(const [index,kind] of ["request","receipt"].entries()){
      const receipt=index===1,created_at=new Date(Date.now()+index).toISOString();
      messages.push(row(kind,"assistant","",{created_at,activity_turn_id:receipt?null:"dispatch",
        task_card:{id:kind,kind,created_at,created_seq:index+1,task_id:"work",task_code:"T-020",description:"",
          need_callback:!receipt,from_kind:receipt?"device":"pai",to_kind:receipt?"pai":"device",from_name:"Mac",to_name:"Mac",
          receipt_source:receipt?"dispatch":undefined,status:receipt?"pending":"failed",outcome:"failed",reply_to_message_id:receipt?"request":null}}));
      emit("message.created");
      const line=msg(kind).locator(".handoff-card .activity-toggle");
      await line.waitFor();
      assert.equal(await line.getAttribute("aria-label"),receipt?t("来自 调度系统 · Mac","From Dispatch · Mac"):t("发给 Mac","To Mac"));
    }
    emit("chat.stream.end",{seq:2,status:"completed"});
    chat.active_turn_id=null;
    chat.status="idle";
    await page.getByText(progress,{exact:false}).first().waitFor({state:"detached"});
    await shot("fast-failure");
    messages.push(row("final","assistant",conclusion,{created_at:new Date(Date.now()+2).toISOString(),turn_id:"receipt-turn"}));
    emit("message.created");
    await msg("final").waitFor();
    assert.equal(await page.getByText(conclusion,{exact:false}).count(),1);
    assert.equal(await page.getByText(progress,{exact:false}).count(),0);
    assert.deepEqual(await loc("#message-request,#message-receipt,#message-final").evaluateAll(rows=>rows.map(r=>r.id)),
      ["message-request","message-receipt","message-final"]);
    await shot("conclusion");
    return;
  }
  if (action==="legacy") {
    assert.equal(await loc(".worker-decision-card").count(),2);
    assert.equal(await loc(".message-reply,.reply-bookmark,.reply-status").count(),0);
    for (const id of ["mine","pai"]) {
      const copy=await msg(id).locator(".message-copy").boundingBox();
      const time=await msg(id).locator(".message-time time").boundingBox();
      assert.ok(time.x>=copy.x+copy.width && time.x-copy.x-copy.width<=6);
    }
    await shot("legacy");
    return;
  }
  await count(2);
  if (action==="question") await shot("pending");
  const mark=await pill.locator("i").boundingBox(),box=await pill.boundingBox();
  assert.ok(mark.x>box.x && Math.abs(mark.y+mark.height/2-box.y-box.height/2)<1,"Pending indicator outside pill");
  assert.equal(await quote.count(),0);
  assert.equal(await loc("#message-first .question-card,#message-second .question-card").count(),0);
  assert.equal(await loc(".message-author .reply-status,.message-reply:has(.pending) svg").count(),0);
  for(const id of ["first","second"])
    assert.equal(await msg(id).locator(".message-time .message-reply .pending").innerText(),t("回复","Reply"));
  assert.equal(await loc(".topbar .reply-bookmark,.workspace-titlebar .reply-bookmark").count(),0);
  if (action==="cycle") {
    assert.ok((await msg("first").boundingBox()).y<0);
    await pill.click();
    await highlight("first");
    await quote.filter({hasText:first.content}).waitFor();
    await page.waitForFunction(()=>document.querySelector("#message-first").getBoundingClientRect().top>50);
    await pill.click();
    await highlight("second");
    await quote.filter({hasText:second.content}).waitFor();
    await input.fill(draft);
    await pill.click();
    await highlight("first");
    assert.equal(await input.inputValue(),draft);
    assert.ok((await quote.innerText()).includes(second.content));
    await page.waitForFunction(async ()=>{
      const top=()=>document.querySelector("#message-first").getBoundingClientRect().top;
      const start=top();
      for(let i=0;i<5;i++) await new Promise(requestAnimationFrame);
      return start===top() && start>(document.querySelector(".toast")?.getBoundingClientRect().bottom??0);
    });
    await shot("cycle");
    return;
  }
  await input.fill(draft);
  if (action==="session" || action==="account") {
    const switchChat=async title=>{
      await loc(".chat-avatar-entry").click();
      await loc(".chat-hub [role=tab]").first().click();
      await loc(".chat-hub .session-row").filter({hasText:title}).click();
    };
    await select(pai);
    if (action==="session") {
      await switchChat("Notes");
      await msg("other").waitFor();
    } else {
      await signIn(page,"two");
      await msg("fresh").waitFor();
    }
    assert.equal(await quote.count(),0);
    assert.equal(await input.inputValue(),"");
    await shot("switched");
    if (action==="session") {
      await switchChat(t("主会话","Main"));
      await quote.filter({hasText:pai.content}).waitFor();
      assert.equal(await input.inputValue(),draft);
    }
    return;
  }
  if (action==="attachment") {
    await select(first);
    const file=loc(".draft-attachment").filter({hasText:"map.txt"});
    await file.waitFor();
    await send.click();
    await loc(".toast").filter({hasText:t("附件","attachment")}).waitFor();
    await shot("blocked");
    await cancel.click();
    assert.equal(await quote.count(),0);
    assert.equal(await input.inputValue(),draft);
    assert.ok(await file.isVisible());
    assert.deepEqual(calls,[]);
    return;
  }
  if (action==="reconnect") {
    await select(mine);
    messages.push(row("sent","user","See you!",{quote:{message_id:mine.id}}));
    first.card_status="expired";
    assert.ok(clients.size);
    clients.forEach(res=>res.end());
    await count(1);
    await msg("sent").waitFor();
    assert.ok(!(await msg("sent").innerText()).includes(mine.content));
    assert.equal(await msg("sent").locator("button.quote-link:enabled").count(),0);
    assert.equal(await msg("first").locator(".message-reply").count(),0);
    assert.equal(await input.inputValue(),draft);
    await shot("reconnected");
    return;
  }
  const source=({mine,pai,long:pai,question:first,race:first,receipt:first,body:first,late:first,lost:first,conflict:first,change:first,retry:second})[action];
  if (action==="body") {
    await msg(first.id).getByRole("button",{name:first.content,exact:true}).click();
    await quote.filter({hasText:first.content}).waitFor();
    assert.ok(await input.evaluate(el=>el===document.activeElement));
    assert.equal(await input.inputValue(),draft);
    await shot("selected");
  } else if (source) await select(source);
  const text=action==="boundary"?t("同意","I agree"):draft;
  if (action==="boundary") {
    await input.fill(text);
    assert.equal(await loc("#message-approval .message-reply,#message-resource .message-reply").count(),0);
    assert.equal(await loc("#message-resource .lucide-eye,#message-resource .lucide-download").count(),0);
    await loc("#message-resource .inline-result-link").filter({hasText:"notes.txt"}).click();
    const preview=loc("dialog.preview-surface:modal");
    await preview.locator(".lucide-download").waitFor();
    await page.keyboard.press("Escape");
    await preview.waitFor({state:"detached"});
    assert.equal(await input.inputValue(),text);
  }
  if (["mine","pai","question","long"].includes(action)) await shot("selected");
  async function post(number,target=source) {
    const read=page.waitForResponse(r=>r.url().includes("/workspace") && reread===number);
    if(gated){
      void read.catch(()=>{});
      const color=target=>page.waitForFunction(c=>getComputedStyle(document.querySelector(".composer .send-button")).backgroundColor===c,target);
      assert.ok(await send.isEnabled());
      await color(theme==="light"?"rgb(94, 106, 210)":"rgb(99, 111, 224)");
      await shot("ready");
      const posted=page.waitForRequest(r=>r.url().endsWith("/chat")&&r.method()==="POST");
      await send.evaluate(el=>{for(let i=0;i<5;i++)el.click();});
      await posted;
      await loc('[data-local-send="sending"]').waitFor();
      assert.equal(await input.inputValue(),"");
      assert.equal(await quote.count(),0);
      assert.ok(await send.isDisabled());
      assert.equal(await loc(".toast").filter({hasText:t("只能发送文字","Questions take text only")}).count(),0);
      await color(theme==="light"?"rgb(230, 232, 236)":"rgb(35, 37, 42)");
      await shot("locked");
      if(action==="race"){
        assert.ok(clients.size);
        first.card_status="confirmed";
        messages.push(row("sent","user",draft,{client_message_id:calls[0].client_message_id,
          quote:{message_id:first.id,role:first.role,content:first.content,answered:true}}));
        clients.forEach(res=>res.end());
        await msg("sent").waitFor();
        await count(1);
      }
      release.resolve();
    }else await send.click();
    await read;
    assert.equal(calls.length,number);
    const req=calls.at(-1);
    assert.ok(req.client_message_id);
    assert.equal(req.message,text);
    assert.equal(req.session_id,"chat");
    assert.equal(req.quoted_message_id,target?.id);
    assert.equal(req.expected_version,target===first?6:undefined);
    assert.ok(!("reply_to_message_id" in req));
    if (target) assert.ok(!("execute" in req));
    if (target?.reply_kind==="question") {
      assert.equal(req.delivery,"queue");
      for(const key of ["attachment_ids","local_files"]) assert.ok(!(key in req));
    }
  }
  await post(1);
  if (action==="late") {
    await loc(".send-failure").waitFor();
    await count(2);
    assert.equal(await input.inputValue(),draft);
    assert.ok((await quote.innerText()).includes(first.content));
    await shot("unconfirmed");
    assert.ok(clients.size);
    first.card_status="confirmed";
    messages.push(row("sent","user",draft,{client_message_id:calls[0].client_message_id,
      quote:{message_id:first.id,role:first.role,content:first.content}}));
    clients.forEach(res=>res.end());
  }
  if (action==="retry") {
    await page.waitForFunction(()=>document.querySelector(".composer textarea").value);
    await count(2);
    assert.equal(await input.inputValue(),draft);
    assert.ok((await quote.innerText()).includes(second.content));
    await shot("failed-send");
    await post(2);
    assert.deepEqual(calls[1],calls[0]);
  }
  await msg("sent").waitFor();
  await count(source?.reply_kind==="question"?1:2);
  if (action==="conflict" || action==="change") {
    assert.equal(await input.inputValue(),draft);
    assert.ok(!(await loc(".composer").innerText()).includes(second.content));
    assert.equal(calls.length,1);
    if (action==="change") {
      await select(second);
      await post(2,second);
      await msg("changed").waitFor();
      await pill.waitFor({state:"detached"});
      assert.notEqual(calls[0].client_message_id,calls[1].client_message_id);
    }
    await shot(action);
  } else {
    await quote.waitFor({state:"detached"});
    assert.equal(await input.inputValue(),"");
    assert.equal(await loc(".user-bubble").filter({hasText:text}).count(),1);
    if (action==="boundary") {
      assert.equal(await loc(".agent-approval button").count(),2);
      assert.ok(await loc("#message-resource .inline-result-link").isVisible());
    }
    await shot("sent");
    if (source) {
      await msg("sent").locator(".quote-link").filter({hasText:source.content}).click();
      await highlight(source.id);
      if (source.reply_kind==="question") {
        assert.equal(await msg(source.id).locator(".reply-question").count(),0);
        assert.equal(await msg(source.id).locator(".message-reply").count(),0);
        await msg(source.id).locator(".message-author .reply-status").filter({hasText:t("已回复","Replied")}).click();
        await highlight("sent");
      }
    }
  }
  assert.equal(calls.length,action==="retry" || action==="change"?2:1);
}

const actions = ["task-links","final-late","final-report","final-offline","final-retry","final-revoked","overflow","reader","markdown","long-stream","order","media","steps","tool-steps","thinking","device","failure","fast-failure","race","receipt","mine","pai","plain","question","cycle","attachment","retry","lost","conflict","change","boundary","session","account","reconnect","legacy","long","body","late"];
assert.ok(process.argv.length===7 && actions.includes(action) && ["chrome","electron"].includes(platform) &&
  ["light","dark"].includes(theme) && ["zh","en"].includes(lang) && Number.isInteger(width) && width>=(desktop?780:320) && width<=1920);
test([platform,theme,size,lang,action].join("/"),{timeout:45000},async t=>{
  const tests=resolve(__dirname,"../../../../tests");
  const root=realpathSync(process.env.SKIFF_QA_DIR || execFileSync("python3",[join(tests,"run.py"),"--start"],{encoding:"utf8"}).trim());
  assert.ok(root.startsWith(join(tests,".runs")+sep));
  execFileSync("git",["check-ignore","-q",join(root,"check.png")]);
  assert.equal(execFileSync("git",["ls-files",root]).length,0);
  const dir=mkdtempSync(join(root,process.argv.slice(2).join("-")+"-"));
  t.diagnostic(dir);
  const tmp=process.env.TMPDIR;
  let app,profile,context,page,vite;
  try {
    server.listen(0,"127.0.0.1");
    await once(server,"listening");
    const url="http://127.0.0.1:"+server.address().port;
    if (desktop) {
      process.env.TMPDIR=dir;
      profile=resolveDesktopTestUserData();
      const base=resolve(__dirname,"../../../desktop");
      app=await _electron.launch({executablePath:require(join(base,"node_modules/electron")),
        args:[base,"--user-data-dir="+profile.userData,"--use-mock-keychain"],
        env:{...process.env,SKIFF_WEB_URL:"",SKIFF_GATEWAY_URL:url,SKIFF_RUNNER_BINARY:join(dir,"no-runner")}});
      await assertDesktopUserData(app,profile.userData);
      page=await app.firstWindow();
      await app.evaluate(({BrowserWindow},w)=>BrowserWindow.getAllWindows()[0].setContentSize(w,820),width);
    } else {
      process.env.VITE_GATEWAY_URL=url;
      const outDir=process.env.SKIFF_QA_DIST ? realpathSync(process.env.SKIFF_QA_DIST) : "dist";
      assert.ok(outDir==="dist" || outDir.startsWith(root+sep));
      vite=await (await import("vite")).preview({root:resolve(__dirname,"../.."),build:{outDir},preview:{port:0,host:"127.0.0.1"}});
      context=await chromium.launchPersistentContext("",{channel:"chrome",headless:true,viewport:{width,height:820},
        args:largeText?["--blink-settings=minimumFontSize=18"]:[],serviceWorkers:"block",hasTouch:width<768});
      page=context.pages()[0];
      await page.goto("http://127.0.0.1:"+vite.httpServer.address().port);
    }
    page.setDefaultTimeout(7000);
    page.on("pageerror",e=>unexpected.push(e.name));
    page.on("request",req=>{
      const target=new URL(req.url());
      if (["http:","https:"].includes(target.protocol)&&target.hostname!=="127.0.0.1") unexpected.push(target.protocol);
    });
    await page.waitForLoadState();
    await page.addInitScript(({theme,lang})=>{
      localStorage.setItem("skiff.theme",theme);
      localStorage.setItem("skiff.language",lang);
    },{theme,lang});
    if(["thinking","steps","tool-steps","device"].includes(action)) {
      avatar=require("../../../../server/assets/default-photos.json")["mascot:ella"];
      await page.emulateMedia({reducedMotion:"no-preference"});
    }
    await signIn(page,"one");
    await page.reload();
    await page.locator('[data-auth-state="signed-in"]').waitFor();
    if(width<768) {
      const session=page.locator(".sidebar-pai-main").first();
      await page.locator("#message-mine").or(session).first().waitFor();
      if(await session.isVisible()) await session.click();
    }
    await page.locator("#message-mine").waitFor();
    assert.deepEqual(await page.evaluate(()=>[innerWidth,document.documentElement.dataset.theme,localStorage.getItem("skiff.language")]),[width,theme,lang]);
    if(desktop) {
      const guide=page.locator("dialog.host-onboarding");
      await guide.getByRole("button",{name:/^(暂不|Not now)$/}).click();
      await guide.waitFor({state:"hidden"});
    }
    await verify(page,async id=>{
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1 &&
        [...document.querySelectorAll(".composer,.chat-scroll,.user-bubble,.quote-link")].every(el=>el.scrollWidth<=el.clientWidth+1)));
      await page.screenshot({path:join(dir,id+".png"),animations:"disabled",scale:["markdown","reader"].includes(action)?"device":"css"});
    });
    assert.deepEqual(unexpected,[]);
  } catch (error) {
    await page?.screenshot({path:join(dir,"failed.png"),timeout:2000}).catch(()=>{});
    throw error;
  } finally {
    release.resolve();
    clients.forEach(res=>res.end());
    server.closeAllConnections();
    server.close();
    if (app) await app.close(); else await context?.close();
    profile?.cleanup();
    if (tmp===undefined) delete process.env.TMPDIR; else process.env.TMPDIR=tmp;
    await vite?.close();
  }
});
