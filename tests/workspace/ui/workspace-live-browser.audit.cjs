// Build: VITE_MODE=remote VITE_API_BASE=/ npm run build
// Run with NODE_PATH resolving Playwright and Chrome installed. Uses a private
// loopback fixture, two isolated profiles and the actual production renderer.
const {openTasks} = require("../../shared/task-navigation.cjs");
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const http = require('node:http');
const {spawn} = require('node:child_process');
const {mkdirSync} = require('node:fs');
const {join} = require('node:path');
const out=process.env.SKIFF_QA_DIR;
const stamp=()=>new Date().toISOString();
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
const eventually=async check=>{for(let i=0;i<100;i++){if(await check())return;await pause(50);}throw Error('Timed out waiting for fixture');};
mkdirSync(out,{recursive:true});
let state,seq,revision,turn,clients=new Set(),changes,reads,active,pendingReply;
let lazyRequest, lazyResponse, followupRequest, shellWrites, followupKeys, receipts;
let chatResourceReads = 0;
const session=(id,title,age)=>({id,title,bot_id:'member',status:'idle',chat_engine:null,active_turn_id:null,last_message_at:new Date(Date.now()-age).toISOString(),updated_at:stamp(),has_unread:false,unread_count:0,needs_you:false,messages:[]});
function reset(){
  assert.equal(clients.size,0);chatResourceReads=0;followupKeys=[];receipts=new Map();lazyRequest=undefined;lazyResponse=undefined;followupRequest=undefined;shellWrites=0;seq=0;revision=0;turn='turn-fixture';active=undefined;changes=[];reads=[];pendingReply=undefined;
  state={bots:[{id:'member',kind:'secretary',name:'测试派派',chat_engine:'agy',chat_model:'gemini',chat_thinking:'high',avatar:'mascot:A1',persona:'Fixture',memory:'',skill_ids:[]}],skills:[],tasks:[],workers:[],connectors:[],schedules:[],notifications:[],nodes:[{node_id:'fixture-host',name:'Server',device_type:"server",owned:true,online:true,supports_agents:true,default_worker_engine:'agy',agents:[{id:'agy',engine:'agy',name:'Agy',enabled:true,ready:true,model:'worker-model',thinking:'low'}],agent_probes:[{engine:'agy',found:true,available:true,models:[{id:'gemini',name:'Worker fixture',supported_thinking_levels:['low'],default_thinking:'high'}],default_model:'gemini',default_thinking:'high'}]}],sessions:[session('chat-live','实时同步会话',1000),session('chat-other','草稿中的会话',10000)]};
}
function notify(kind,resource,id,payload){
  const e={event_id:String(++seq),type:kind,user_id:'owner-fixture',resource_type:resource,resource_id:id,occurred_at:stamp(),payload};
  for(const response of clients)response.write(`id: ${e.event_id}\nevent: ${kind}\ndata: ${JSON.stringify(e)}\n\n`);
}
const updateSession=patch=>{Object.assign(state.sessions[0],patch);changes.push({rev:++revision,session:'chat-live'});notify('session.updated','session','chat-live',{});};
const stream=(type,payload)=>notify('chat.stream.'+type,'session','chat-live',{session_id:'chat-live',bot_id:'member',turn_id:turn,...payload});
const json=(res,value,status=200)=>{res.writeHead(status,{'content-type':'application/json','cache-control':'no-store'});res.end(JSON.stringify(value));};
const fixture=http.createServer(async(req,res)=>{
  const url=new URL(req.url,'http://fixture'),token=req.headers.authorization;
  if(url.pathname==='/oauth2/browser-session'){json(res,{protocol_version:1,active:true});return;}
  if(!/^Bearer fixture-/.test(token||'')){json(res,{error:'fixture auth'},401);return;}
  if(url.pathname==='/api/me'){json(res,{user_id:'owner-fixture',subject:'fixture'});return;}
  if(url.pathname==='/api/v1/bot-avatars'){json(res,[]);return;}
  if(url.pathname==='/notifications/stream'){
    assert.equal(req.headers['x-skiff-notification-features'],'chat-stream-v1,notice-v1');
    res.writeHead(200,{'content-type':'text/event-stream','cache-control':'no-cache','x-accel-buffering':'no'});
    clients.add(res);res.write('event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n');res.on('close',()=>clients.delete(res));return;
  }
  if(url.pathname==='/api/v1/workspace'){reads.push({token,kind:'full'});json(res,{...state,cursor:String(revision)});return;}
  if(url.pathname==='/api/v1/tasks'){json(res,{tasks:state.tasks});return;}
  if(url.pathname==='/api/v1/workspace/streams'){json(res,{streams:active?[active]:[]});return;}
  if(url.pathname==='/api/v1/workspace/delta'){
    const since=Number(url.searchParams.get('since')),recent=changes.filter(c=>c.rev>since),domains=url.searchParams.get('domains')?.split(',')||[],ids=new Set(url.searchParams.get('session_ids')?.split(',')||[]);
    recent.filter(c=>c.session).forEach(c=>ids.add(c.session));
    const result={cursor:String(revision)};
    if(ids.size){result.session_ids=[...ids];result.sessions=state.sessions.filter(s=>ids.has(s.id));}
    if(ids.has('chat-live'))result.collaborations=state.collaborations??[];
    if(domains.includes('nodes')||recent.some(c=>c.node))result.nodes=state.nodes;
    if(domains.includes('tasks')||recent.some(c=>c.tasks))result.tasks=state.tasks;
    if(domains.includes('workers'))result.workers=state.workers;
    reads.push({token,kind:'delta',fields:Object.keys(result)});json(res,result);return;
  }
  if(url.pathname==='/api/v1/bots/member/chat'&&req.method==='POST'){
    let body='';for await(const chunk of req)body+=chunk;
    const data=JSON.parse(body);
    if(data.new_session_id){
      assert.match(data.new_session_id,/^[0-9a-f]{32}$/);assert.match(data.client_message_id,/^[0-9a-f]{32}$/);
      assert.equal(data.session_id,undefined);assert.equal(lazyRequest,undefined);
      lazyRequest=data;lazyResponse=res;
      const id=data.new_session_id, user={id:'lazy-first',client_message_id:data.client_message_id,role:'user',turn_id:'lazy-turn',content:data.message,status:'sending',created_at:stamp()};
      state.sessions.push({...session(id,data.message,0),chat_engine:'codex',chat_model:'codex-model',chat_thinking:'off',active_turn_id:'lazy-turn',status:'running',messages:[user]});
      changes.push({rev:++revision,session:id});
      notify('session.updated','session',id,{session_id:id});
      notify('chat.stream.start','session',id,{session_id:id,bot_id:'member',turn_id:'lazy-turn',seq:0});return;
    }
    if(lazyRequest&&data.session_id===lazyRequest.new_session_id){
      assert.equal(data.new_session_id,undefined);assert.match(data.client_message_id,/^[0-9a-f]{32}$/);assert.notEqual(data.client_message_id,lazyRequest.client_message_id);
      followupRequest=data;
      const row=state.sessions.find(s=>s.id===data.session_id);
      followupKeys.push(data.client_message_id);
      const message=receipts.get(data.client_message_id)??{id:'followup-'+(receipts.size+1),client_message_id:data.client_message_id,role:'user',content:data.message,status:'queued',created_at:stamp()};
      receipts.set(data.client_message_id,message);
      // Commit, lose the response, and delay the read projection until retry.
      if(followupKeys.length===1){res.destroy();return;}
      row.messages.push(message);changes.push({rev:++revision,session:row.id});notify('session.updated','session',row.id,{session_id:row.id});
      json(res,{queued:true,session_id:row.id,message_id:message.id,session:row,message},202);return;
    }
    assert.equal(data.session_id,'chat-live');
    const user={id:'message-user',client_message_id:data.client_message_id,turn_id:turn,role:'user',content:data.message,status:'sending',created_at:stamp()};
    // Cross-chat navigation is via a pending decision, not the current chat's activity bar.
    state.collaborations=[{id:'ask',kind:'ask',from_bot_id:'other',to_bot_id:'member',origin_session_id:'source',
      target_session_id:'chat-live',title:'实时同步会话',status:'waiting_user'}];
    updateSession({status:'running',needs_you:true,active_turn_id:turn,last_message_at:stamp(),last_message_preview:data.message,messages:[user]});
    active={session_id:'chat-live',bot_id:'member',turn_id:turn,seq:0,text:''};pendingReply=res;stream('start',{seq:0});return;
  }
  if(url.pathname==='/api/v1/bots/member/sessions'&&req.method==='POST'){shellWrites++;json(res,{error:'unexpected shell creation'},409);return;}
  if(url.pathname.endsWith('/read')){res.writeHead(204);res.end();return;}
  if(url.pathname.endsWith('/connectors')){json(res,[]);return;}
  json(res,[]);
});
async function pageFor(browser,origin,options,token){
  const context=await browser.newContext({viewport:{width:options.width,height:820},colorScheme:options.theme,locale:options.lang==='zh'?'zh-CN':'en-US',serviceWorkers:'block',deviceScaleFactor:1});
  await context.addInitScript(({options,token})=>{
    localStorage.setItem('skiff.theme',options.theme);localStorage.setItem('skiff.language',options.lang);
    localStorage.setItem('skiff.auth.session',JSON.stringify({token,name:'Fixture',email:'fixture@example.test',expiresAt:Date.now()+900000}));
    if(options.desktop)window.skiffDesktop={isDesktop:true,hostname:'Fixture Mac',appVersion:'0.1',windowChrome:{platform:'darwin',immersive:true,titleBarHeight:42,controlsSide:'left',insetLeft:75,insetRight:0},serverSettings:async()=>({baseUrl:location.origin,clientId:'fixture',proxyMode:'direct',proxyUrl:''}),runnerStatus:async()=>({running:true,configured:true,node_id:'local-fixture'}),configureRunner:async()=>({running:true,configured:true,node_id:'local-fixture'}),startRunner:async()=>({running:true,configured:true,node_id:'local-fixture'}),stopRunner:async()=>({running:false,configured:true}),setTitleBarTheme:async()=>{},readAvatarCache:async()=>null,writeAvatarCache:async()=>true};
  },{options,token});
  await context.route('**/*',route=>new URL(route.request().url()).hostname==='127.0.0.1'?route.continue():route.abort());
  const page=await context.newPage(),errors=[];page.on('pageerror',error=>errors.push(error.message));
  if(process.env.SKIFF_QA_OUTBOX_ONLY){
    page.on('response',r=>{if(r.status()>=400)errors.push(String(r.status())+" "+new URL(r.url()).pathname);});
    page.on('console',m=>{
      // Only the intentionally disconnected first POST may fail.
      if(m.type()==='error'&&!m.text().includes('ERR_INTERNET_DISCONNECTED'))errors.push(m.text());
    });
  }
  await page.goto(origin);await page.locator('[data-auth-state=signed-in]').waitFor();
  if (options.width<768) await page.locator(".sidebar-pai-main").first().click();
  await page.locator('.bot-workspace[data-session-id=chat-live]').waitFor();
  return {context,page,options,errors};
}
async function selectOther(page,options){
  if(options.width<768)await page.locator('.mobile-list-button').click();
  await page.locator('.sidebar-session-row').filter({hasText:'草稿中的会话'}).click();
  await page.locator('.bot-workspace[data-session-id=chat-other]').waitFor();
}
async function audit(browser,origin,variants){
  reset();const [a,b]=await Promise.all(variants.map((o,i)=>pageFor(browser,origin,o,'fixture-'+i)));
  try {
    await eventually(()=>clients.size===2&&reads.filter(r=>r.kind==='delta').length>=2);
    const initial=reads.filter(r=>r.kind==='full').length;assert.equal(initial,2);
    await selectOther(b.page,b.options);
    const draft=b.page.locator('.composer textarea');await draft.fill('draft preserved');
    await a.page.locator('.composer textarea').fill('同账号另一端发送的真实请求');await a.page.locator('.send-button').click();
    await eventually(()=>!!pendingReply);
    active.seq=1;active.text='跨端实时生成第一段。';stream('delta',{seq:1,delta:active.text});
    await b.page.locator('.attention-bookmark').waitFor();assert.equal(await draft.inputValue(),'draft preserved');
    await b.page.locator('.attention-bookmark').click();const pop=b.page.locator('.attention-popover');await pop.waitFor();
    const bounds=await pop.boundingBox();assert.ok(bounds.x>=0&&bounds.y>=0&&bounds.x+bounds.width<=b.options.width+.5&&bounds.y+bounds.height<=820.5,'bookmark popover overflow');
    await b.page.screenshot({path:join(out,`${b.options.name}-running-list.png`),animations:'disabled'});
    await pop.locator('.running-session-item').click();
    const live=page=>page.locator('[data-live-stream=true]');
    for(const v of [a,b]){
      await live(v.page).getByText('跨端实时生成第一段。').waitFor();
      // The live stream can arrive before its persisted parent returns in the delta.
      await v.page.locator('[data-message-id="message-user"]').waitFor();
      assert.equal(await live(v.page).count(),1);
      assert.equal(await v.page.locator('.user-message').count(),1);
    }
    active.seq=2;active.text+=' 第二段继续补齐。';stream('delta',{seq:2,delta:' 第二段继续补齐。'});stream('delta',{seq:2,delta:' 第二段继续补齐。'});
    state.nodes[0].online=false;state.nodes[0].default_worker_engine='codex';changes.push({rev:++revision,node:true});notify('node.updated','node','fixture-host',{});
    await eventually(()=>reads.some(r=>r.kind==='delta'&&r.fields.includes('nodes')&&r.fields.length===2));
    for(const v of [a,b]){
      await live(v.page).getByText(active.text,{exact:true}).waitFor();
      assert.equal(await live(v.page).count(),1);assert.equal(await v.page.locator('.user-message').count(),1);
      assert.equal(await v.page.getByTestId('composer-model-status').count(),0);
      v.streamY=(await live(v.page).boundingBox()).y;
      await v.page.screenshot({path:join(out,`${v.options.name}-stream.png`),animations:'disabled'});
    }
    const fullText=active.text,assistant={id:'message-assistant',role:'assistant',turn_id:turn,reply_to_message_id:'message-user',content:fullText,created_at:stamp()};
    state.collaborations=[];
    updateSession({status:'idle',needs_you:false,active_turn_id:null,last_message_at:stamp(),last_message_preview:fullText,messages:[{...state.sessions[0].messages[0],status:'sent'},assistant]});
    active=undefined;stream('end',{seq:3,status:'completed',message_id:'message-assistant'});json(pendingReply,{text:fullText});pendingReply=undefined;
    for(const v of [a,b]){
      await v.page.locator('.assistant-message').getByText(fullText,{exact:true}).waitFor();await live(v.page).waitFor({state:'detached'});
      assert.equal(await v.page.locator('.assistant-message').count(),1);assert.deepEqual(v.errors,[]);
      assert.equal(await v.page.getByTestId('composer-model-status').count(),0);
      const finalY=(await v.page.locator('.assistant-message').boundingBox()).y;
      assert.ok(Math.abs(finalY-v.streamY)<2,'final bubble jumped vertically');
      await v.page.screenshot({path:join(out,`${v.options.name}-final.png`),animations:'disabled'});
    }
    assert.equal(reads.filter(r=>r.kind==='full').length,initial,'business SSE triggered full workspace read');
    assert.ok(reads.some(r=>r.kind==='delta'&&r.fields.includes('sessions')&&!r.fields.includes('nodes')));
    // The final SSE and the original HTTP send each trigger an on-demand
    // reconciliation. Let those settle before measuring genuinely idle time.
    await pause(350);
    const count=reads.length;await pause(900);assert.equal(reads.length,count,'idle polling');
    assert.equal(chatResourceReads,0,'unused chat resources fetched');
    console.log(variants.map(v=>v.name).join(' / '),JSON.stringify({full:initial,delta:reads.filter(r=>r.kind==='delta').length}), 'PASS');
  }finally{await Promise.all([a.context.close(),b.context.close()]);await eventually(()=>clients.size===0);}
}

async function auditOutbox(browser,origin,options){
  reset();
  const v=await pageFor(browser,origin,options,'fixture-outbox'),{page}=v;
  try{
    const zh=options.lang==='zh';
    const content=zh?'帮我整理一下今天的会议记录。':"Summarize today's meeting notes.";
    const attempts=[];
    let disconnect;
    const lookups=[];
    await page.route('**/sessions/chat-live/messages?client_message_id=*',async route=>{
      const request=route.request();
      lookups.push([request.method(),Object.fromEntries(new URL(request.url()).searchParams)]);
      await route.fulfill({json:{items:[{id:'different',role:'user',client_message_id:'other',content}],has_more:false}});
    });
    await page.route('**/bots/member/chat',async route=>{
      const data=route.request().postDataJSON();
      attempts.push(data);
      if(attempts.length===1){
        await new Promise(resolve=>{disconnect=resolve;});
        return route.abort('internetdisconnected');
      }
      const message={id:'receipt',role:'user',client_message_id:data.client_message_id,content:data.message,created_at:stamp(),status:'sent'};
      updateSession({messages:[message],last_message_at:stamp(),last_message_preview:data.message});
      await route.fulfill({json:{queued:true,session_id:'chat-live',message_id:message.id,session:state.sessions[0],message}});
    });
    const capture=async stage=>{
      assert.equal(await page.locator('.user-message').count(),1);
      assert.equal(await page.locator('.composer textarea').inputValue(),'');
      assert.equal(await page.locator('.user-message .markdown').innerText(),content);
      assert.ok(await page.locator('.user-bubble').evaluate(el=>{
        const rect=el.getBoundingClientRect();
        return rect.left>=0&&rect.right<=innerWidth&&rect.bottom<=document.querySelector('.composer').getBoundingClientRect().top;
      }));
      await page.screenshot({path:join(out,options.name+'-'+stage+'.png'),animations:'disabled'});
    };
    await page.locator('.composer textarea').fill(content);
    await page.locator('.send-button').click();
    await eventually(()=>!!disconnect);
    await page.locator('[data-local-send=sending]').waitFor();
    await capture('sending');
    disconnect();
    await page.locator('[data-local-send=failed]').waitFor();
    assert.equal(await page.locator('.send-failure').count(),1);
    await capture('failed');
    assert.deepEqual(lookups,[['GET',{client_message_id:attempts[0].client_message_id}]]);
    await page.locator('.send-failure').click();
    const dialog=page.getByRole('dialog',{name:zh?'发送失败':'Send failed'});
    assert.ok((await dialog.innerText()).includes(zh?'未能确认':'couldn’t be confirmed'));
    await capture('unconfirmed');
    assert.equal(attempts.length,1);
    await dialog.getByRole('button',{name:zh?'重新发送':'Resend',exact:true}).click();
    await page.locator('#message-receipt').waitFor();
    await eventually(()=>reads.some(r=>r.fields?.includes('sessions')));
    await page.mouse.move(0,0);
    await capture('confirmed');
    assert.equal(attempts.length,2);
    assert.match(attempts[0].client_message_id,/^[0-9a-f]{32}$/);
    assert.deepEqual(attempts[1],attempts[0]);
    assert.deepEqual(v.errors,[]);
    console.log(options.name,'sending, disconnected, same-key retry + SSE, one confirmed row PASS');
  }finally{await v.context.close();await eventually(()=>clients.size===0);}
}
async function auditLazyChat(browser,origin,options){
  reset();
  const v=await pageFor(browser,origin,options,'fixture-lazy'),page=v.page;
  const zh=options.lang==='zh',mobile=options.width<768,t=(a,b)=>zh?a:b;
  try{
    await eventually(()=>clients.size===1);
    const create=page.locator(mobile?'.topbar-actions':'.workspace-titlebar-actions').getByRole('button',{name:t('新建会话','New chat'),exact:true});
    await create.click();const id=await page.locator('.bot-workspace').getAttribute('data-session-id');
    assert.match(id,/^[0-9a-f]{32}$/);assert.equal(await page.getByTestId('composer-model-status').count(),0);
    const input=page.locator('.composer textarea');
    await input.fill('Unsent on remote');await create.click();
    assert.equal(await page.locator('.bot-workspace').getAttribute('data-session-id'),id);
    assert.equal(await input.inputValue(),'Unsent on remote');
    assert.equal(shellWrites,0);assert.equal(state.sessions.length,2);
    await page.screenshot({path:join(out,options.name+'-lazy-draft.png'),animations:'disabled'});
    await page.locator('.send-button').click();await eventually(()=>!!lazyRequest);
    assert.equal(lazyRequest.new_session_id,id);
    // The fixture holds the 202 until both the SSE promotion and a regular
    // follow-up are visible. A delayed receipt cannot reselect its own tab.
    await page.locator('[data-message-id=lazy-first]').waitFor();
    assert.equal(await page.locator('.bot-workspace').getAttribute('data-session-id'),id);
    assert.equal(await page.getByTestId('composer-model-status').count(),0);
    await page.screenshot({path:join(out,options.name+'-lazy-promoted.png'),animations:'disabled'});
    await input.fill('Follow-up on real ID');await page.locator('.send-button').click();
    await eventually(()=>!!followupRequest);assert.equal(followupRequest.session_id,id);
    await page.locator('[data-local-send=failed]').waitFor();
    assert.equal(await input.inputValue(),'');
    await page.locator('.send-failure').click();
    await page.locator('.resend-dialog .primary').click();
    await page.locator('[data-message-id=followup-1]').waitFor();
    await input.fill('Follow-up on real ID');await page.locator('.send-button').click();
    await page.locator('[data-message-id=followup-2]').waitFor();assert.equal(receipts.size,2);
    assert.equal(followupKeys[0],followupKeys[1]);assert.notEqual(followupKeys[1],followupKeys[2]);
    await selectOther(page,options);
    const row=state.sessions.find(s=>s.id===id);
    json(lazyResponse,{queued:true,session_id:id,message_id:'lazy-first',session:row,message:row.messages[0]},202);
    lazyResponse=undefined;
    await eventually(()=>reads.some(r=>r.kind==='delta'&&r.fields.includes('sessions')));
    await pause(250);
    assert.equal(await page.locator('.bot-workspace').getAttribute('data-session-id'),'chat-other');
    assert.equal(shellWrites,0);assert.deepEqual(v.errors,[]);
    console.log(options.name,'lazy wire IDs, zero shell writes, SSE before 202, conventional follow-up, uncertain retry retains key, deliberate same text gets new key PASS');
  }finally{await v.context.close();await eventually(()=>clients.size===0);}
}
async function auditTasks(browser, origin) {
  reset();
  const task = {id:"notes",code:"T-001",title:"Draft release notes",status:"todo",activities:[],
    bot_id:"member",session_id:"chat-live",version:1,epoch:1,created_at:stamp(),updated_at:stamp()};
  state.sessions[0].is_main=true;
  state.tasks=[task];
  const list = await pageFor(browser, origin, { width: 1280, theme: "light", lang: "en" }, "fixture-list");
  const detail = await pageFor(browser, origin, { width: 390, theme: "dark", lang: "zh" }, "fixture-detail");
  try {
    await eventually(() => clients.size === 2 && reads.filter(r => r.kind === "delta").length >= 2);
    const initial = reads.filter(r => r.kind === "full").length;
    await list.page.locator(".rail").getByRole("button",{name:"Tasks",exact:true}).click();
    await openTasks(detail.page,"zh");
    const cards = [list,detail].map(view => view.page.locator('[data-task-id="notes"]'));
    for(const row of cards) assert.equal(await row.getAttribute("data-status"),"todo");
    await cards[1].locator(".structured-task-link").click();
    const opened=detail.page.locator(".task-detail");
    await opened.waitFor();
    const change = (tasks, event, resource) => {
      state.tasks = tasks;
      changes.push({rev:++revision,tasks:true});
      notify(event,resource,task.id,{operation:"update"});
    };
    const activity={id:"run",task_id:task.id,activity_id:"run",activity_type:"device_run",node_id:"fixture-host",
      status:"running",summary:"Generating release notes",updated_at:stamp()};
    const running={...task,status:"doing",version:2,activities:[activity]};
    change([running],"task.updated","task");
    for(const row of [cards[0],opened]) await eventually(async()=>await row.getAttribute("data-status")==="doing");
    await opened.getByText("处理中",{exact:true}).waitFor();
    notify("worker.updated","worker",activity.id,{operation:"update"});
    await eventually(()=>reads.slice(-2).every(r=>r.fields?.includes("workers")&&!r.fields.includes("tasks")));
    await opened.getByText("处理中",{exact:true}).waitFor();
    change([{...running,activities:[{...activity,status:"succeeded"}]}],"task.updated","task");
    await opened.getByText("节点完成",{exact:true}).waitFor();
    assert.equal(await cards[0].getAttribute("data-status"),"doing");
    changes.push({rev:++revision,node:true});
    notify("node.updated","node","fixture-host",{operation:"update"});
    await eventually(()=>reads.slice(-2).every(r=>r.fields?.includes("nodes")&&!r.fields.includes("tasks")));
    assert.equal(await opened.getAttribute("data-status"),"doing");
    await opened.locator("header .icon-button").last().click();
    await detail.page.getByRole("button",{name:"返回我的"}).click();
    const entry=detail.page.locator(".profile-page").getByRole("button",{name:"任务",exact:true});
    assert.equal(await entry.innerText(),"任务");
    change([{...running,status:"needs-you",version:3}],"task.updated","task");
    await eventually(async()=>await entry.getAttribute("aria-description")==="待你处理");
    assert.equal(await entry.innerText(),"任务");
    await detail.page.screenshot({path:join(out,"needs-you.png")});
    await entry.click();
    await cards[1].locator(".structured-task-link").click();
    await opened.waitFor();
    change([],"item.updated","item");
    await opened.waitFor({state:"detached"});
    for(const row of cards) await row.waitFor({state:"detached"});
    for(const view of [list,detail]) assert.equal(await view.page.locator(".structured-task").count(),0);
    await detail.page.getByRole("button",{name:"返回我的"}).click();
    assert.equal(await entry.innerText(),"任务");
    assert.equal(await entry.getAttribute("aria-description"),null);
    await detail.page.screenshot({path:join(out,"removed.png")});
    assert.equal(reads.filter(r => r.kind === "full").length,initial);
    assert.deepEqual([...list.errors,...detail.errors],[]);
    console.log("PASS list and open detail, task, worker and item SSE, omitted domain, terminal removal");
  } finally {
    await Promise.all([list.context.close(), detail.context.close()]);
    await eventually(() => clients.size === 0);
  }
}
(async()=>{
  await new Promise(resolve=>fixture.listen(0,'127.0.0.1',resolve));
  const proxy=`http://127.0.0.1:${fixture.address().port}`,port=process.env.SKIFF_QA_PORT||'43852',origin=`http://127.0.0.1:${port}${process.env.VITE_BASE_PATH||'/'}`;
  const dist = process.env.SKIFF_QA_DIST || "dist";
  const preview=spawn('node',['node_modules/vite/bin/vite.js','preview','--outDir',dist,'--port',port,'--strictPort'],{cwd:join(__dirname,'../../../apps/web'),env:{...process.env,VITE_GATEWAY_URL:proxy},stdio:'inherit'});
  let browser;
  try{
    await eventually(async()=>{try{return (await fetch(origin)).ok;}catch{return false;}});
    browser=await chromium.launch({channel:"chrome",executablePath:process.env.CHROME_PATH,headless:true});
    if(process.env.SKIFF_QA_OUTBOX_ONLY){
      for(const variant of [
        {name:'desktop-dark',width:1240,theme:'dark',lang:'zh',desktop:true},
        {name:'mobile-light',width:390,theme:'light',lang:'zh'},
        {name:'mobile-dark',width:360,theme:'dark',lang:'en'},
      ])await auditOutbox(browser,origin,variant);
      return;
    }
    if(process.env.SKIFF_QA_TASKS_ONLY){await auditTasks(browser,origin);return;}
    if(!process.env.SKIFF_QA_DRAFT_ONLY){
    await audit(browser,origin,[{name:'web-wide-light-zh',width:1440,theme:'light',lang:'zh'},{name:'web-mobile-dark-en',width:390,theme:'dark',lang:'en'}]);
    await audit(browser,origin,[{name:'desktop-wide-dark-zh',width:1440,theme:'dark',lang:'zh',desktop:true},{name:'desktop-narrow-light-en',width:1023,theme:'light',lang:'en',desktop:true}]);
    await auditTasks(browser,origin);
    }
    await auditLazyChat(browser,origin,{name:'remote-wide-light-zh',width:1440,theme:'light',lang:'zh'});
    await auditLazyChat(browser,origin,{name:'remote-mobile-dark-en',width:390,theme:'dark',lang:'en'});
    await auditLazyChat(browser,origin,{name:'remote-desktop-dark-zh',width:1440,theme:'dark',lang:'zh',desktop:true});
    await auditLazyChat(browser,origin,{name:'remote-desktop-narrow-light-en',width:1023,theme:'light',lang:'en',desktop:true});
  }finally{await browser?.close();preview.kill();for(const res of clients)res.destroy();fixture.closeAllConnections();fixture.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
