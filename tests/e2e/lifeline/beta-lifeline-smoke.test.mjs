import test from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import { Gateway, Stream, parseArgs, parseSSE, Smoke } from './beta-lifeline-smoke.mjs';

test('argument selection and safe endpoint validation', () => {
  const env = {SKIFF_BASE_URL:'http://127.0.0.1:9000', SKIFF_ACCESS_TOKEN:'fixture'};
  assert.deepEqual(parseArgs(['--suite','memory'],env).cases,['M1','M2','M3','M4']);
  assert.deepEqual(parseArgs(['--case','C2','--node','fixture-node','--root','/fixture','--subdir','/fixture/src','--keep'],env).cases,['C2']);
  assert.deepEqual(parseArgs(['M3'],env).cases,['M3']);
  assert.throws(()=>parseArgs(['--suite','wrong'],env));
  assert.throws(()=>parseArgs(['--suite','control'],env),/explicit test/);
  assert.throws(()=>parseArgs(['C2','--node','fixture-node'],env),/root/);
  assert.throws(()=>parseArgs(['--case','M9'],env));
  for (const host of ['10.1.2.3', '172.16.0.1', '172.31.255.254', '192.168.1.42', '169.254.1.2',
    '100.64.0.1', '[fd00::1]', '[fe80::1]', '[::ffff:10.1.2.3]', '0x0a000001']) {
    assert.throws(()=>parseArgs(['M1'],{...env,SKIFF_BASE_URL:'https://'+host}),/private or forbidden/);
  }
  const blocked = {...env,SKIFF_FORBIDDEN_HOSTS:'other.example.test, BLOCKED.example.test localhost'};
  for (const host of ['blocked.example.test.:9443','localhost','other.example.test','10.1.2.3'])
    assert.throws(()=>parseArgs(['M1'],{...blocked,SKIFF_BASE_URL:'https://'+host}),/private or forbidden/);
  for (const host of ['172.32.0.1','allowed.example.test','[::1]'])
    assert.equal(parseArgs(['M1'],{...blocked,SKIFF_BASE_URL:'https://'+host}).base,'https://'+host);
  assert.throws(()=>parseArgs(['M1'],{...env,SKIFF_BASE_URL:'https://u:p@example.test'}));
  assert.ok(parseArgs(['--help'],{}).help);
  const patEnv = {SKIFF_BASE_URL:env.SKIFF_BASE_URL,SKIFF_PAT:'fixture-pat'};
  assert.equal(parseArgs(['M1'],patEnv).pat,'fixture-pat');
  assert.equal(parseArgs(['M1'],{SKIFF_BASE_URL:env.SKIFF_BASE_URL,SKIFF_API_KEY:'fixture-key'}).pat,'fixture-key');
  assert.equal(parseArgs(['M1'],patEnv).resource,env.SKIFF_BASE_URL+'/api/skiff');
  assert.equal(parseArgs(['M1'],patEnv).clientID,'skiff-client');
});

test('offline selectors preserve the inventory and missing devices block only dependent cases', () => {
  const all = parseArgs(['--list'], {}).cases;
  assert.equal(all.length, 10);
  assert.deepEqual(parseArgs(['--dry-run','--case','C2'], {}).cases, ['C2']);
  assert.throws(() => parseArgs(['--suite','memory','--case','C2','--dry-run'], {}));
  assert.throws(() => parseArgs(['--case','M1'], {}, true), /BLOCKED M1/);
  const opts = parseArgs(['--suite','all'], {PAICO_E2E_ISOLATED:'1', SKIFF_BASE_URL:'https://fixture.test', SKIFF_PAT:'fixture'}, true);
  assert.deepEqual(opts.cases, all.slice(0, 4));
  assert.deepEqual(Object.keys(opts.blocked), all.slice(3));
});

test('SSE handles split UTF-8, CRLF, comments, multiline data and incomplete EOF', async () => {
  const data = Buffer.from(': ping\r\nevent: ready\r\ndata: {"requires_snapshot":true}\r\n\r\nid: 1\nevent: test\ndata: {"text":\ndata: "工程"}\n\ndata: {"partial":true}');
  async function* chunks(){ for(const byte of data) yield Uint8Array.of(byte); }
  const events = [];
  for await(const frame of parseSSE(chunks())) events.push(frame);
  assert.deepEqual(events,[{type:'ready',id:'',data:{requires_snapshot:true}},{type:'test',id:'1',data:{text:'工程'}}]);
});

test('PAT OAuth exchange, pre-expiry renewal, one 401 retry and explicit credential isolation', async () => {
  let exchanges=0, rejectToken, denyAll=false, exchangeDenied=false;
  const forms=[], authorizations=[];
  const pat='fixture-pat-not-a-real-secret';
  const server=http.createServer(async(req,res)=>{
    res.setHeader('Content-Type','application/json');
    if(req.url==='/oauth2/token') {
      let raw=''; for await(const chunk of req) raw+=chunk;
      forms.push({method:req.method,type:req.headers['content-type'],fields:Object.fromEntries(new URLSearchParams(raw))});
      if(exchangeDenied) {res.statusCode=401;return res.end(JSON.stringify({error:pat}));}
      exchanges++;
      return res.end(JSON.stringify({access_token:'fixture-access-'+exchanges,expires_in:900}));
    }
    const auth=req.headers.authorization;
    authorizations.push(auth);
    if(denyAll || !auth || auth===rejectToken || auth!=='Bearer fixture-access-'+exchanges)res.statusCode=401;
    res.end(JSON.stringify({ok:res.statusCode===200}));
  });
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  const base='http://127.0.0.1:'+server.address().port;
  const opts=parseArgs(['M1'],{SKIFF_BASE_URL:base,SKIFF_PAT:pat,SKIFF_CLIENT_ID:'fixture-client',SKIFF_RESOURCE:'https://fixture.test/api/skiff'});
  const api=new Gateway(opts);
  try {
    await Promise.all([api.get('/api/v1/me'),api.get('/api/v1/me')]);
    assert.equal(exchanges,1,'initial requests must share exchange');
    assert.deepEqual(forms[0],{method:'POST',type:'application/x-www-form-urlencoded',fields:{
      grant_type:'urn:identity:params:oauth:grant-type:personal_access_token',personal_access_token:pat,
      client_id:'fixture-client',resource:'https://fixture.test/api/skiff',scope:'openid profile skiff.access'}});
    assert.ok(api.expiresAt>Date.now()+899_000);
    api.expiresAt=Date.now()+59_999;
    await api.get('/api/v1/me');
    assert.equal(exchanges,2,'renew before expiry');
    api.expiresAt=Date.now()-1;
    await api.get('/api/v1/me');
    assert.equal(exchanges,3,'renew expired token');
    rejectToken='Bearer fixture-access-3';
    await api.get('/api/v1/me');
    assert.equal(exchanges,4,'401 refresh once');
    assert.deepEqual(authorizations.slice(-2),['Bearer fixture-access-3','Bearer fixture-access-4']);
    await api.call('POST','/api/v1/me',{},[401],'');
    await api.call('POST','/api/v1/me',{},[401],'other-fixture');
    assert.equal(exchanges,4,'explicit unauthorized credentials must never refresh');
    assert.deepEqual(authorizations.slice(-2),[undefined,'Bearer other-fixture']);
    denyAll=true;
    await assert.rejects(api.get('/api/v1/me'),/HTTP 401/);
    assert.equal(exchanges,5,'second 401 must not loop');
    const staticApi=new Gateway({...opts,token:'fixture-explicit-access'});
    await assert.rejects(staticApi.get('/api/v1/me'),/HTTP 401/);
    assert.equal(exchanges,5,'explicit access token takes precedence over PAT');
    exchangeDenied=true;
    api.expiresAt=0;
    await assert.rejects(api.get('/api/v1/me'),err=>err.message==='PAT exchange: HTTP 401'&&!err.message.includes(pat));
    assert.equal(api.redact(pat+' fixture-access-1 fixture-access-5'),'[REDACTED] [REDACTED] [REDACTED]');
  } finally {server.closeAllConnections(); await new Promise(resolve=>server.close(resolve));}
});

test('SSE reconnects after EOF and failed handshake without interrupting waiters; explicit close stays closed', async () => {
  let attempts=0, exchanges=0, connection;
  const server=http.createServer(async(req,res)=>{
    if(req.url==='/oauth2/token') {
      let raw='';for await(const chunk of req)raw+=chunk;
      assert.equal(new URLSearchParams(raw).get('personal_access_token'),'fixture-pat');
      assert.equal(new URLSearchParams(raw).get('client_id'),'skiff-client');
      assert.equal(new URLSearchParams(raw).get('resource'),'http://127.0.0.1:'+server.address().port+'/api/skiff');
      res.writeHead(200,{'Content-Type':'application/json'});
      return res.end(JSON.stringify({access_token:'fixture-access-'+ ++exchanges,expires_in:900}));
    }
    assert.equal(req.url,'/notifications/stream');
    attempts++;
    if(attempts===2){assert.equal(req.headers.authorization,'Bearer fixture-access-1');res.writeHead(401);return res.end();}
    assert.equal(req.headers.authorization,'Bearer fixture-access-'+exchanges);
    if(attempts===3){res.writeHead(503);return res.end();}
    connection=res;
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    res.write('event: ready\ndata: {"requires_snapshot":true}\n\n');
    if(attempts===1)res.write('event: before\ndata: {"value":1}\n\n');
    if(attempts===4)res.write('event: after\ndata: {"value":2}\n\n');
  });
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  const stream=new Stream(new Gateway({base:'http://127.0.0.1:'+server.address().port,pat:'fixture-pat',timeout:3000}));
  try {
    await stream.open();
    await stream.wait(frame=>frame.type==='before');
    const mark=stream.events.length;
    const waiting=stream.wait(frame=>frame.type==='after',mark);
    connection.end();
    assert.equal((await waiting).data.value,2);
    assert.equal(attempts,4);
    assert.equal(exchanges,2,'reconnect refreshes a rejected SSE credential');
    assert.deepEqual(stream.events.map(frame=>frame.type),['ready','before','ready','after']);
    await stream.close();
    await new Promise(resolve=>setTimeout(resolve,600));
    assert.equal(attempts,4,'explicit close must not reconnect');
    await stream.open();
    assert.equal(attempts,5,'explicit reopen still gets ready');
  } finally {await stream.close();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
});

async function fixture({ failMemory = false, fault } = {}) {
  const state = {bots:new Map(),projects:new Map(),sessions:new Map(),tasks:new Map(),workers:new Map(),hooks:new Map(),streams:new Set(),stop:null};
  // An unrelated pre-existing member/project must survive all cleanup.
  state.bots.set('real-bot',{id:'real-bot',name:'unchanged member',memory:'existing'});
  state.projects.set('real-project',{id:'real-project',name:'unchanged project',code:'P-REAL'});
  let next = 0;
  const id = () => 'id-' + ++next;
  const emit = (type, resource, payload={}) => {
    const body = {type,user_id:'fixture',resource_id:resource,payload};
    for (const res of state.streams) res.write('id: '+next+'\nevent: '+type+'\ndata: '+JSON.stringify(body)+'\n\n');
  };
  const send = (res,status,body) => {
    res.writeHead(status,{'Content-Type':'application/json'});
    res.end(body===undefined?'':JSON.stringify(body));
  };
  const all = map => [...map.values()];
  const rows = (map,sid) => all(map).filter(row => row.session_id===sid);
  const botOf = sid => state.bots.get(state.sessions.get(sid)?.bot_id);
  const session = (bot,title,extra={}) => {
    const row={id:id(),bot_id:bot,title,messages:[],...extra}; state.sessions.set(row.id,row); return row;
  };
  function msg(s,role,content,extra={}) {
    const row={id:id(),role,content,status:'sent',...extra}; s.messages.push(row); emit('message.created',row.id,{session_id:s.id}); return row;
  }
  function project(body) {const row={...body,id:id(),code:'P-'+next};state.projects.set(row.id,row);return row}
  function task(s,p) {const row={id:id(),code:'T-'+next,bot_id:s.bot_id,session_id:s.id,project_id:p.id,status:'doing',closed_at:null,activities:[]};state.tasks.set(row.id,row);emit('task.updated',row.id);return row}
  function worker(s,t,status,summary) {
    const w={id:id(),task_id:t.id,session_id:s.id,node_id:'fixture-node',status,log_summary:summary};
    state.workers.set(w.id,w);t.activities.push({id:w.id,activity_type:'device_run',status});emit('worker.updated',w.id);return w;
  }
  function setWorker(w,status,result) {w.status=status;w.log_summary=result;state.tasks.get(w.task_id).activities.find(x=>x.id===w.id).status=status;emit('worker.updated',w.id);}
  const snapshot=()=>({cursor:'cursor-'+next,bots:all(state.bots),projects:all(state.projects),sessions:all(state.sessions),tasks:all(state.tasks).filter(t=>!t.closed_at),workers:all(state.workers)});
  const server=http.createServer(async(req,res)=>{
    try {
      const url=new URL(req.url,'http://fixture'); const path=url.pathname;
      const method=req.method; const tok=req.headers.authorization;
      if(path==='/api/me' && method==='GET')return send(res,200,{user_id:tok==='Bearer other-fixture'?'other':'owner'});
      if(tok!=='Bearer owner-fixture') return send(res,tok==='Bearer other-fixture'&&method==='GET'?404:401,{error:'denied'});
      if(path==='/notifications/stream') {
        res.writeHead(200,{'Content-Type':'text/event-stream'}); state.streams.add(res);
        res.write('event: re');res.write('ady\r\ndata: {"protocol_version":1,');res.write('"requires_snapshot":true}\r\n\r\n');
        res.on('close',()=>state.streams.delete(res)); return;
      }
      let raw=''; for await(const chunk of req) raw+=chunk; const body=raw?JSON.parse(raw):{};
      const p=path.replace(/^\/api\/v1\//,'').split('/');
      const [type,key,sub,action,decisionAction]=p;
      if(method==='GET' && type==='me')return send(res,200,{enabled:true});
      if(method==='GET' && type==='nodes')return send(res,200,[{id:'fixture-node',online:true,device_type:'desktop'}]);
      if(method==='GET' && type==='workspace')return send(res,200,sub?null:key==='delta'?(fault==='expired'?{resync_required:true}:{...snapshot(),resync_required:false}):snapshot());
      if(method==='GET' && type==='collaborations')return send(res,200,{items:[]});
      if(type==='bots') {
        if(!key) {
          if(method==='GET')return send(res,200,all(state.bots));
          if(method==='POST'){const b={...body,id:id(),memory:''};state.bots.set(b.id,b);return send(res,201,b)}
        }
        if(!state.bots.has(key))return send(res,404,{error:'not found'});
        const b=state.bots.get(key);
        if(method==='DELETE'&&!sub){state.bots.delete(key);return send(res,204)}
        if(sub==='memory'){
          if(method==='GET')return send(res,200,{content:b.memory,content_hash:'fixture-hash'});
          if(method==='POST')return send(res,400,{error:'managed marker'});
        }
        if(sub==='sessions'){
          if(method==='GET')return send(res,200,{items:all(state.sessions).filter(s=>s.bot_id===key)});
          if(method==='POST')return send(res,201,session(key,body.title));
        }
        if(sub==='connectors'){
          if(method==='GET')return send(res,200,all(state.hooks).filter(h=>h.bot_id===key));
          if(method==='POST'&&!action){assert.equal(body.kind,'webhook');const h={id:id(),bot_id:key,deliveries:[]};state.hooks.set(h.id,h);return send(res,201,h)}
          if(method==='POST'&&decisionAction==='test'){
            assert.equal(url.searchParams.get('sample'),'true');
            const s=session(key,'webhook',{connector_kind:'webhook'}),task_id=id();
            state.hooks.get(action).deliveries.push({id:task_id,is_sample:true,signature_valid:true,status:'succeeded'});
            return send(res,202,{session_id:s.id,task_id});
          }
          if(method==='DELETE'){state.hooks.delete(action);return send(res,204)}
        }
        if(sub==='chat'&&method==='POST'){
          const s=state.sessions.get(body.session_id); assert.equal(s.bot_id,key);
          const text=body.message;
          const user=msg(s,'user',text);
          let reply='fixture response',question_card;
          if(text.startsWith('请长期记住')){
            const fact=text.split('保留原文：')[1];
            if(!failMemory)b.memory=fact;
            emit('memory.save.status',s.id,{session_id:s.id,status:'saved',changed:true,count:1,summary:'已保存长期记忆'});
          } else if(text.startsWith('我之前让你'))reply=b.memory;
          else if(text.startsWith('请查询共享项目'))reply=all(state.projects).find(p=>text.includes(p.code)).context_note;
          else if(text.startsWith('更正 ')){b.memory=b.memory.replace('12 小时','18 小时');emit('memory.save.status',s.id,{session_id:s.id,status:'saved',changed:true,count:1,summary:'已更新长期记忆'});}
          else if(text.startsWith('这是明确的全新')){
            const name=text.match(/名称必须为「([^」]+)」/)[1];const c=name.match(/ C([1256]) /)[1];
            const p=project({name,bot_ids:[key]});const t=task(s,p);
            const w=worker(s,t,c==='5'?'waiting_user':c==='6'?'running':'succeeded',c==='1'?'C1-OK':c==='2'?'/fixture/root C2-OK':'');
            if(c==='2')w.local_path='/fixture/root/src';
            if(c==='5'){
              w.pending_question_id=id();
              question_card={task_id:w.task_id,kind:'worker-decision',worker_decision:{worker_id:w.id,question_id:w.pending_question_id,allow_custom_input:true,options:[{id:'retry',style:'primary'},{id:'cancel',style:'danger'}]}};
              question_card.activity_id=msg(s,'assistant','需要选择',{question_card,card_status:null}).id;
            } else if(c!=='6'){t.status='done';t.closed_at='now'}
          } else if(text.startsWith('继续刚才')){const t=rows(state.tasks,s.id)[0];if(fault==='renumber')t.code='T-9900';t.status='doing';t.closed_at=null;emit('task.updated',t.id)}
          else if(text.startsWith('现在这个项目')){task(s,state.projects.get(rows(state.tasks,s.id)[0].project_id))}
          else if(text.startsWith('我发现两个')){
            if(fault==='relink')all(state.projects).at(-1).bot_ids=[];
            reply=fault==='vague'?'确认。':'请确认归属，选择晨星开发还是晨星改造？';
          }
          else if(text.startsWith('C6 前台')){state.stop={res,s,user};emit('chat.stream.start',s.id,{session_id:s.id});return}
          else if(text.includes(' C6-queue-')){user.status='queued';return send(res,202,{message_id:user.id,session_id:s.id,queued:true})}
          msg(s,'assistant',reply,{reply_to_message_id:user.id});
          return send(res,200,{message_id:user.id,queued:true,session_id:s.id});
        }
      }
      if(type==='projects') {
        if(!key&&method==='GET')return send(res,200,all(state.projects));
        if(!key&&method==='POST')return send(res,201,project(body));
        if(method==='GET')return send(res,200,state.projects.get(key));
        if(method==='DELETE'){
          state.projects.delete(key);
          for(const [tid,t] of state.tasks)if(t.project_id===key){state.tasks.delete(tid);for(const [wid,w] of state.workers)if(w.task_id===tid)state.workers.delete(wid)}
          return send(res,204)
        }
      }
      if(type==='tasks') {
        if(!key&&method==='GET')return send(res,200,{tasks:rows(state.tasks,url.searchParams.get('session_id'))});
        if(method==='PATCH'||method==='POST'&&sub==='reopen'){const t=state.tasks.get(key);t.status=sub==='reopen'?'doing':body.status;t.closed_at=t.status==='doing'?null:'now';emit('task.updated',key);return send(res,200,t)}
      }
      if(type==='workers'){
        if(!key&&method==='GET')return send(res,200,all(state.workers));
        if(method==='GET')return send(res,200,state.workers.get(key));
        if(method==='POST'&&sub==='cancel'){setWorker(state.workers.get(key),'canceled','canceled');return send(res,200,{})}
      }
      if(type==='sessions'){
        const s=state.sessions.get(key);if(!s)return send(res,404,{error:'not found'});
        if(method==='DELETE'){state.sessions.delete(key);return send(res,204)}
        if(method==='GET'&&sub==='messages')return send(res,200,{items:s.messages});
        if(method==='POST'&&sub==='stop'){
          if(state.stop?.s.id===key){const stopped=state.stop;state.stop=null;send(stopped.res,200,{message_id:stopped.user.id,text:'stopped'});for(const m of s.messages.filter(row=>row.status==='queued')){
              m.status='sent';
              msg(s,'assistant','确认',{reply_to_message_id:m.id});
              if(fault==='duplicate reply')msg(s,'assistant','重复',{reply_to_message_id:m.id});
            }
            const w=rows(state.workers,s.id)[0];setWorker(w,'succeeded','C6-OK');
            if(fault==='missing activity')state.tasks.get(w.task_id).activities=[];
          }
          return send(res,200,{});
        }
        if(method==='POST'&&sub==='worker-decision'){
          const w=state.workers.get(body.worker_id);
          if(w.status!=='waiting_user')return send(res,409,{error:'already answered'});
          assert.equal(w.pending_question_id,body.question_id);assert.match(body.custom_input,/C5 continue/);setWorker(w,'succeeded','C5-OK');return send(res,200,{});
        }
      }
      throw new Error('unexpected fixture request: '+method+' '+path);
    } catch(err){send(res,500,{error:err.message});}
  });
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  const env={SKIFF_BASE_URL:'http://127.0.0.1:'+server.address().port,SKIFF_ACCESS_TOKEN:'owner-fixture',SKIFF_OTHER_ACCESS_TOKEN:'other-fixture'};
  return {state,env,close:async()=>{for(const res of state.streams)res.destroy();server.closeAllConnections();await new Promise(resolve=>server.close(resolve))}};
}

test('duplicate selectors cannot silently broaden the run', () => {
  assert.throws(()=>parseArgs(['--case','C1','--case','C6','--list'],{}));
  assert.throws(()=>parseArgs(['--suite','control','--suite','all','--list'],{}));
});

for (const [id,fault] of [['C3','renumber'],['C4','vague'],['C4','relink'],['C6','missing activity'],['C6','duplicate reply']]) {
  test(id+' rejects '+fault,async()=>{
    const f=await fixture({fault});
    try {
      const opts=parseArgs([id,'--node','fixture-node','--timeout-ms','2000'],f.env);
      await assert.rejects(new Smoke(opts,{log:()=>{}}).run(),new RegExp(id));
    } finally { await f.close(); }
  });
}

test('C6 reloads authoritative history on expired cursor', async()=>{
  const f=await fixture({fault:'expired'});
  try {
    const opts=parseArgs(['C6','--node','fixture-node','--timeout-ms','2000'],f.env);
    await new Smoke(opts,{log:()=>{}}).run();
  } finally { await f.close(); }
});

test('all ten cases exercise formal HTTP and SSE contracts, with cleanup', async()=>{
  const f=await fixture();
  const logs=[];
  try {
    const opts=parseArgs(['--suite','all','--node','fixture-node','--root','/fixture/root','--subdir','/fixture/root/src','--timeout-ms','3000'],f.env);
    await new Smoke(opts,{log:x=>logs.push(x)}).run();
    assert.equal(logs.filter(x=>x.startsWith('PASS ')).length,10,logs.join('\n'));
    assert.deepEqual([...f.state.bots.keys()],['real-bot']);
    assert.deepEqual([...f.state.projects.keys()],['real-project']);
    for(const key of ['sessions','tasks','workers','hooks','streams'])assert.equal(f.state[key].size,0,key);
  }finally{await f.close()}
});

test('failed scenario still cleans fixtures, keep mode retains only requested resources',async()=>{
  const f=await fixture({failMemory:true});
  try{
    const opts=parseArgs(['M1','--timeout-ms','3000'],f.env);
    await assert.rejects(new Smoke(opts,{log:()=>{}}).run(),/M1/);
    assert.deepEqual([...f.state.bots.keys()],['real-bot']);
    assert.equal(f.state.sessions.size,0);
    await assert.rejects(new Smoke({...opts,keep:true},{log:()=>{}}).run(),/M1/);
    assert.equal(f.state.bots.size,2);
    assert.equal(f.state.sessions.size,1);
  }finally{await f.close()}
});
