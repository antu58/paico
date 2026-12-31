import assert from 'node:assert/strict';
import {spawn, spawnSync} from 'node:child_process';
import {mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {text} from 'node:stream/consumers';
import test from 'node:test';
import {fileURLToPath} from 'node:url';

const adapter=fileURLToPath(new URL('host.mjs',import.meta.url));
// 16x16 red and green. A resumed request can also contain the first image.
const red='iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAF0lEQVR4nGP4z8BAEiJN9aiGUQ1DSgMAkPn/Afnh+ngAAAAASUVORK5CYII=';
const green='iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAFUlEQVR4nGNg+M9AGhrVMKph+GoAAJHq/wEkpOWMAAAAAElFTkSuQmCC';
const image={id:'fixture-image',mime_type:'image/png',path:'/not/a/cli/argument'};
function fixture(t){
  const cwd=mkdtempSync(join(tmpdir(),'pai images '));
  t.after(()=>rmSync(cwd,{recursive:true,force:true}));
  writeFileSync(join(cwd,'image-0.png'),red,'base64');
  return cwd;
}
function frame(executable,engine,options={}){
  return JSON.stringify({executable,memory:'',turn:{engine,input:{message:'color?'},allowed_tools:[],resources:[image],...options}})+'\n';
}

test('Codex attaches only the private snapshot, including after a tool callback',t=>{
  const cwd=fixture(t), executable=join(cwd,'cli');
  writeFileSync(executable,`#!${process.execPath}
const fs=require('fs');
const input=JSON.parse(fs.readFileSync(0,'utf8').split('\\n').pop());
if(input.resources[1].id!=='fixture-image'||input.resources.some(r=>r.path))process.exit(1);
fs.appendFileSync('args',JSON.stringify(process.argv.slice(2))+'\\n');
const policy=input.contracts['cards.send'].properties.attachments.description;
if(!/current resource IDs.+on this host.+exact recipient, purpose and one-time owner consent/.test(policy))process.exit(2);
const text=input.results.length?'ok':JSON.stringify({tool:'tasks.list',args:{}});
console.log(JSON.stringify({type:'item.completed',item:{type:'agent_message',text}}));
console.log(JSON.stringify({type:'turn.completed'}));`,{mode:0o700});
  const input=frame(executable,'codex',{allowed_tools:['list_tasks','dispatch_worker'],resources:[{mime_type:'text/plain',path:'/tmp/other.png'},image]})+'{"ok":true}\n';
  const r=spawnSync(process.execPath,[adapter],{cwd,env:{},input,timeout:5000});
  assert.equal(r.status,0);
  const runs=readFileSync(join(cwd,'args'),'utf8').trim().split('\n').map(JSON.parse);
  assert.equal(runs.length,2);
  for(const args of runs){
    assert.equal(args[0],'exec');
    assert.ok(args.includes('--ephemeral'));
    assert.deepEqual(args.slice(-4),['--image','image-0.png','--','-']);
    assert.equal(args.filter(a=>a==='--image').length,1);
    assert.ok(!args.includes(image.path));
  }
});

test('missing or linked snapshots and unsupported engines never guess from paths',t=>{
  const cwd=fixture(t), file=join(cwd,'image-0.png');
  for(const mode of ['gemini','missing','linked']){
    if(mode==='missing')rmSync(file);
    if(mode==='linked')symlinkSync(adapter,file);
    for(const engine of mode==='gemini'?['gemini']:['codex','agy']){
      const input=frame(process.execPath,engine);
      const r=spawnSync(process.execPath,[adapter],{cwd,input,encoding:'utf8',env:{},timeout:5000});
      assert.match(r.stdout,/当前引擎无法查看图片像素/);
    }
  }
});

test('Claude uses typed stdin, never a path expansion or file tool',t=>{
  const cwd=fixture(t), executable=join(cwd,'cli');
  writeFileSync(executable,`#!${process.execPath}
const fs=require('fs');
fs.writeFileSync('request',JSON.stringify([process.argv,JSON.parse(fs.readFileSync(0,'utf8'))]));
console.log(JSON.stringify({result:'ok'}));`,{mode:0o700});
  const r=spawnSync(process.execPath,[adapter],{cwd,input:frame(executable,'claude'),env:{},timeout:5000});
  assert.equal(r.status,0);
  const [args,row]=JSON.parse(readFileSync(join(cwd,'request')));
  assert.equal(args[args.indexOf('--input-format')+1],'stream-json');
  assert.equal(row.message.role,'user');
  assert.deepEqual(row.message.content.find(c=>c.type==='image').source,{type:'base64',media_type:'image/png',data:red});
});

test('Pi uses typed RPC images only for this prompt, including unpooled fallback',t=>{
  for(const mode of ['single','pooled','text','oversized']){
    const cwd=fixture(t), executable=join(cwd,'pi');
    const data=mode==='pooled'||mode==='oversized'?Buffer.alloc(1600000).toString('base64'):red;
    writeFileSync(join(cwd,'image-0.png'),data,'base64');
    writeFileSync(executable,`#!${process.execPath}
const emit=r=>console.log(JSON.stringify(r));
const fs=require('node:fs');
if(!process.argv.includes('rpc'))process.exit(1);
require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
  const {id,type,images,message}=JSON.parse(line);
  const model={input:${mode==='text'?"['text']":"['text','image']"}};
  emit({type:'response',id,command:type,success:true,data:{model,disposition:'started',cancelled:false}});
  if(type!=='prompt')return;
  if(message.includes('/not/a/cli/argument'))process.exit(2);
  fs.appendFileSync('requests',JSON.stringify(images??[])+'\\n');
  if(images){
    const message={role:'user',content:images};
    emit({type:'message_start',message});
    emit({type:'message_end',message});
    emit({type:'agent_end',messages:[message]});
    if(${mode==='oversized'})emit({type:'thinking',text:'x'.repeat(2<<20)});
  }
  emit({type:'message_end',message:{role:'assistant',stopReason:'stop',content:[{type:'text',text:'ok'}]}});
  emit({type:'agent_settled',aborted:false});
});`,{mode:0o700});
    const pooled=mode==='pooled';
    const input=frame(executable,'pi-agent')+(pooled?frame(executable,'pi-agent',{resources:[]}):'');
    const r=spawnSync(process.execPath,pooled?[adapter,'--pi-rpc']:[adapter],{cwd,input,encoding:'utf8',env:{PI_CODING_AGENT_DIR:cwd},timeout:5000});
    if(mode==='oversized'){
      assert.equal(JSON.parse(r.stdout).diagnostics.reason,'frame_too_large');
      continue;
    }
    assert.equal(r.status,0,r.stdout);
    if(mode==='text')assert.match(r.stdout,/当前引擎无法查看图片像素/);
    else {
      const rows=readFileSync(join(cwd,'requests'),'utf8').trim().split('\n').map(JSON.parse);
      assert.deepEqual(rows,[[{type:'image',mimeType:'image/png',data}],...(pooled?[[]]:[])]);
    }
  }
});

async function loopback(t,requests,reply=()=>'ok'){
  const server=createServer(async(req,res)=>{
    if(req.method!=='POST'){res.writeHead(404).end();return}
    requests.push(JSON.parse(await text(req)));
    const item={id:'msg_local',type:'message',role:'assistant',status:'completed',content:[{type:'output_text',text:reply(requests.length)}]};
    const events=req.url.endsWith('/responses')?[
      {type:'response.output_item.done',output_index:0,item},
      {type:'response.completed',response:{id:'resp_local',status:'completed',output:[item],usage:{input_tokens:10,output_tokens:1,total_tokens:11}}},
    ]:[{id:'local',object:'chat.completion.chunk',choices:[{index:0,delta:{role:'assistant',content:'ok'},finish_reason:'stop'}]}];
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    res.end(events.map(e=>'data: '+JSON.stringify(e)+'\n\n').join('')+'data: [DONE]\n\n');
  });
  await new Promise(r=>server.listen(0,'127.0.0.1',r));
  t.after(()=>server.close());
  return `http://127.0.0.1:${server.address().port}/v1`;
}
async function run(cwd,exe,args,input,extra={}){
  const env={PATH:process.env.PATH,HOME:cwd,CODEX_HOME:cwd,PI_CODING_AGENT_DIR:cwd,...extra};
  const p=spawn(exe,args,{cwd,env,timeout:30000,stdio:['pipe','pipe','ignore']});
  const exit=new Promise((resolve,reject)=>p.once('error',reject).once('close',resolve));
  p.stdin.end(input);
  const out=await text(p.stdout);
  assert.equal(await exit,0,out.slice(-400));
  return out.trim().split('\n').map(JSON.parse);
}

const {PAICO_TEST_CODEX:codex,PAICO_TEST_PI:pi,PAICO_TEST_AGY:agy}=process.env;
for(const [engine,exe] of [['agy',agy],['codex',codex]])if(exe)
test('warm '+engine+': one process, fresh conversation and usage after tools',async t=>{
  const cwd=realpathSync(fixture(t)),requests=[],executable=join(cwd,'fixture');
  const note='云'.repeat(1998)+'🌱',tool='{"tool":"tasks.list","args":{}}';
  writeFileSync(executable,'#!/bin/sh\necho $$ >> launches\nexec "$CLI" "$@"\n',{mode:0o700});
  const env={CLI:exe};
  let channel;
  if(engine==='agy'){
    mkdirSync(join(cwd,'.gemini','antigravity-cli'),{recursive:true});
    writeFileSync(join(cwd,'.gemini','antigravity-cli','settings.json'),'{"modelProvider":"gemini"}');
    const server=createServer(async(req,res)=>{
      if(req.method!=='POST')return res.writeHead(404).end();
      const body=JSON.parse(await text(req));
      // ACP can request a title separately. Its usage isn't in session/prompt.
      const title=req.url.includes('flash-lite');
      if(!title)requests.push(body);
      const event={candidates:[{content:{role:'model',parts:[{text:title?'fixture title':requests.length===1?tool:'ok'}]},finishReason:'STOP'}],
        usageMetadata:{promptTokenCount:1031,cachedContentTokenCount:700,candidatesTokenCount:6,thoughtsTokenCount:3,totalTokenCount:1040}};
      res.writeHead(200,{'Content-Type':'text/event-stream'}).end('data: '+JSON.stringify(event)+'\n\n');
    });
    await new Promise(r=>server.listen(0,'127.0.0.1',r));
    t.after(()=>server.close());
    Object.assign(env,{GEMINI_API_KEY:'fixture-only',GOOGLE_GEMINI_BASE_URL:'http://127.0.0.1:'+server.address().port});
  }else channel={id:'fixture',base_url:await loopback(t,requests,n=>n===1?tool:'ok')};
  const input=(message,resources)=>JSON.stringify({...JSON.parse(frame(executable,engine,{
    origin:'owner_workbench',provider:channel?.id,model:channel?'gpt-5.4':'gemini-4-neon-low',thinking:'low',
    input:{message},allowed_tools:['list_tasks'],resources})),codex:channel})+'\n';
  const rows=await run(cwd,process.execPath,[adapter,'--chat-rpc'],
    input(note,[image])+'{"ok":true,"result":"receipt-marker"}\n'+input('next-question',[]),env);
  assert.equal(readFileSync(join(cwd,'launches'),'utf8').trim().split('\n').length,1);
  assert.equal(requests.length,3);
  assert.ok(JSON.stringify(requests[0]).includes(note));
  assert.match(JSON.stringify(requests[1]),/receipt-marker/);
  assert.match(JSON.stringify(requests[2]),/next-question/);
  assert.doesNotMatch(JSON.stringify(requests[2]),/云云|receipt-marker|inlineData|input_image|fixture title/);
  const answers=rows.filter(r=>r.type==='finish');
  assert.deepEqual(answers.map(r=>r.text),['ok','ok']);
  if(engine==='agy'){
    assert.equal(requests[0].generationConfig.thinkingConfig.thinkingLevel,'LOW');
    assert.ok(requests[0].contents[0].parts.some(p=>p.inlineData?.data===red));
    assert.deepEqual(answers.map(r=>r.usage),[2,1].map(n=>({input_tokens:1031*n,cached_input_tokens:700*n,output_tokens:9*n})));
  }
});
if(agy)test('warm Agy: an empty profile requires login',t=>{
  const cwd=fixture(t);
  const r=spawnSync(process.execPath,[adapter,'--chat-rpc'],{cwd,encoding:'utf8',timeout:8000,
    env:{HOME:cwd,PATH:process.env.PATH,HTTPS_PROXY:'http://127.0.0.1:1'},
    input:frame(agy,'agy',{origin:'owner_workbench',resources:[]})});
  assert.ifError(r.error);
  assert.equal(r.status,1);
  assert.equal(JSON.parse(r.stdout).code,'CLI_AUTH_REQUIRED');
});
if(agy)test('real Agy: local Gemini reads the staged PNG and continues with a cached tool result',async t=>{
  const cwd=realpathSync(fixture(t)),requests=[],note='云'.repeat(1998)+'🌱';
  // No login, live model or ambient settings: only the loopback Gemini endpoint.
  const server=createServer(async(req,res)=>{
    if(req.method!=='POST')return res.writeHead(404).end();
    const {contents}=JSON.parse(await text(req));
    requests.push(contents);
    const part=requests.length===1?{functionCall:{name:'read_file',args:{Path:join(cwd,'image-0.png')}}}:
      {text:requests.length===2?'{"tool":"tasks.list","args":{}}':'ok '+join(cwd,'image-0.png')};
    const event={candidates:[{content:{role:'model',parts:[part]},finishReason:'STOP'}],
      usageMetadata:{promptTokenCount:1031,cachedContentTokenCount:700,candidatesTokenCount:6,totalTokenCount:1037}};
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    res.end('data: '+JSON.stringify(event)+'\n\n');
  });
  await new Promise(r=>server.listen(0,'127.0.0.1',r));
  t.after(()=>server.close());
  const executable=join(cwd,'fixture');
  writeFileSync(executable,`#!/bin/sh
exec "$AGY" --settings '{"modelProvider":"gemini"}' --print-timeout 8s "$@"`,{mode:0o700});
  const input=frame(executable,'agy',{model:'gemini-4-neon-high',input:{message:note},allowed_tools:['list_tasks']})+'{"ok":true,"result":"received"}\n';
  const rows=await run(cwd,process.execPath,[adapter],input,{AGY:agy,GEMINI_API_KEY:'fixture-only',
    GOOGLE_GEMINI_BASE_URL:'http://127.0.0.1:'+server.address().port});
  assert.equal(requests.length,3);
  const prompt=requests[0][0].parts[0].text;
  assert.ok(prompt.includes(note)&&prompt.includes('image-0.png')&&prompt.includes('read_file'));
  assert.ok(!JSON.stringify(requests).includes(image.path)&&!JSON.stringify(rows).includes(cwd));
  assert.deepEqual(requests[1].at(-1).parts[0].functionResponse.parts[0].inlineData,{mimeType:'image/png',data:red});
  assert.equal(requests[2][0].parts[0].text,prompt);
  assert.match(requests[2].at(-1).parts[0].text,/received/);
  assert.equal(rows.at(-1).type,'finish');
  assert.equal(rows.at(-1).text.trim(),'ok ./image-0.png');
  assert.deepEqual(rows.at(-1).usage,{input_tokens:3093,cached_input_tokens:2100,output_tokens:18});
});
if(codex)test('real Codex Responses: ephemeral host, native exec and resume carry current pixels',async t=>{
  const cwd=fixture(t), requests=[], base_url=await loopback(t,requests);
  const channel={id:'fixture',base_url};
  const payload=JSON.parse(frame(codex,'codex',{provider:'fixture',model:'gpt-5.4'}));
  const host=await run(cwd,process.execPath,[adapter],JSON.stringify({...payload,codex:channel})+'\n');
  assert.equal(host.at(-1).text,'ok');
  // Only the native CLI probe persists a session, in this isolated test home.
  const args=['exec','--ignore-user-config','--skip-git-repo-check','--json','--sandbox','read-only','--model','gpt-5.4',
    '-c','model_provider="fixture"','-c',`model_providers.fixture={name="fixture",base_url="${base_url}",wire_api="responses"}`];
  const first=await run(cwd,codex,[...args,'--image','image-0.png','--','-'],'first');
  const id=first.find(e=>e.type==='thread.started').thread_id;
  writeFileSync(join(cwd,'next.png'),green,'base64');
  const resumed=await run(cwd,codex,[...args,'resume','--image','next.png',id,'-'],'second');
  assert.equal(resumed.find(e=>e.type==='thread.started').thread_id,id);
  assert.equal(requests.length,3);
  for(const i of [1,2,0]){
    const body=requests[i];
    const msg=body.input.findLast(m=>m.role==='user');
    const pixels=msg.content.filter(c=>c.type==='input_image');
    assert.deepEqual(pixels.map(p=>p.image_url),['data:image/png;base64,'+(i===2?green:red)],['host','exec','resume'][i]);
  }
});
if(codex)test('real Codex: visual fix uses the Pai device contract',async t=>{
  const cwd=fixture(t), requests=[];
  const args={to:'device:desk',description:'修复截图中的对齐和名称显示问题'};
  const base_url=await loopback(t,requests,n=>n===1?JSON.stringify({tool:'cards.send',args}):'ok');
  const turn={origin:'owner_workbench',provider:'fixture',model:'gpt-6.3-astra',thinking:'medium',speed:'fast',
    input:{message:'请修改代码修复图中的视觉对齐和设备名称显示异常。'},allowed_tools:['dispatch_worker']};
  const payload=JSON.parse(frame(codex,'codex',turn));
  const out=await run(cwd,process.execPath,[adapter],JSON.stringify({...payload,codex:{id:'fixture',base_url}})+'\n{"ok":true}\n');
  assert.equal(out[0].tool,'dispatch_worker');
  assert.deepEqual(out[0].args,args);
  assert.equal(out.at(-1).text,'ok');
  assert.equal(requests.length,2);
  for(const body of requests){
    assert.equal(body.model,turn.model);
    assert.equal(body.reasoning.effort,turn.thinking);
    assert.equal(body.service_tier,'priority');
    const msg=body.input.findLast(i=>i.role==='user');
    assert.equal(msg.content.find(c=>c.type==='input_image').image_url,'data:image/png;base64,'+red);
    assert.ok(msg.content.some(c=>c.type==='input_text'&&c.text.includes('cards.send')&&c.text.includes(turn.input.message)));
  }
});
if(pi)test('real Pi RPC sends the current image to the configured model',async t=>{
  const cwd=fixture(t), requests=[], baseUrl=await loopback(t,requests);
  const provider={baseUrl,api:'openai-completions',apiKey:'fixture-only',models:[{id:'vision',input:['text','image']}]};
  writeFileSync(join(cwd,'models.json'),JSON.stringify({providers:{fixture:provider}}));
  const input=frame(pi,'pi-agent',{provider:'fixture',model:'vision'});
  const out=await run(cwd,process.execPath,[adapter,'--pi-rpc'],input);
  assert.equal(out.at(-1).text,'ok');
  const msg=requests[0].messages.findLast(m=>m.role==='user');
  assert.equal(msg.content.find(c=>c.type==='image_url').image_url.url,'data:image/png;base64,'+red);
});

if(codex)for(const speed of [undefined,'standard','priority','fast']){
  test('Codex speed '+speed,async t=>{
    const cwd=fixture(t),requests=[];
    const base_url=await loopback(t,requests,()=> 'ok');
    const payload=JSON.parse(frame(codex,'codex',{provider:'fixture',model:'gpt-6.3-astra',speed,input:{message:'test'}}));
    await run(cwd,process.execPath,[adapter],JSON.stringify({...payload,codex:{id:'fixture',base_url}})+'\n');
    assert.equal(requests.length,1);
    assert.equal(requests[0].service_tier,speed==='fast'||speed==='priority'?'priority':undefined);
  });
}

test('Claude receives interrupted inputs and both original images on every tool step',t=>{
  const cwd=fixture(t), executable=join(cwd,'cli');
  writeFileSync(join(cwd,'image-1.png'),green,'base64');
  writeFileSync(executable,`#!${process.execPath}
const fs=require('fs');
const blocks=JSON.parse(fs.readFileSync(0,'utf8')).message.content;
fs.appendFileSync('requests',JSON.stringify(blocks)+'\\n');
const input=JSON.parse(blocks[0].text.split('\\n').pop());
console.log(JSON.stringify({result:input.results.length?'done':JSON.stringify({tool:'tasks.list',args:{}})}));`,{mode:0o700});
  const input=frame(executable,'claude',{history:[{role:'user',content:'A'},{role:'user',content:'B'}],
    input:{message:'C'},resources:[image,{...image,id:'second'}],allowed_tools:['list_tasks']})+'{"ok":true}\n';
  const r=spawnSync(process.execPath,[adapter],{cwd,input,env:{},timeout:5000,encoding:'utf8'});
  assert.equal(r.status,0,r.stdout);
  const requests=readFileSync(join(cwd,'requests'),'utf8').trim().split('\n').map(JSON.parse);
  assert.equal(requests.length,2);
  for(const [prompt,...images] of requests){
    const payload=JSON.parse(prompt.text.split('\n').at(-1));
    assert.deepEqual(payload.history.map(m=>m.content),['A','B']);
    assert.equal(payload.input.message,'C');
    assert.deepEqual(images.map(i=>i.source.data),[red,green]);
  }
});

if(pi)test('real Pi RPC emits before the upstream finish reason',async t=>{
  const cwd=fixture(t);
  const gates=[Promise.withResolvers(),Promise.withResolvers()];
  const server=createServer(async(req,res)=>{
    req.resume();
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    for(const [i,content] of ['甲','乙'].entries()){
      res.write('data: '+JSON.stringify({id:'local',object:'chat.completion.chunk',choices:[{index:0,delta:{role:'assistant',content},finish_reason:null}]})+'\n\n');
      await gates[i].promise;
    }
    res.end('data: {"id":"local","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
  });
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  t.after(()=>{for(const g of gates)g.resolve();server.closeAllConnections();server.close()});
  const provider={baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',api:'openai-completions',apiKey:'fixture-only',models:[{id:'vision',input:['text','image']}]};
  writeFileSync(join(cwd,'models.json'),JSON.stringify({providers:{fixture:provider}}));
  const input=frame(pi,'pi-agent',{provider:'fixture',model:'vision'});
  const final=await blockedReply(t,cwd,gates,input,['--pi-rpc']);
  assert.equal(final.type,'finish');
});

if(codex)test('real Codex owner stream precedes output_item.done and response.completed',async t=>{
  const cwd=fixture(t);
  const gates=[Promise.withResolvers(),Promise.withResolvers()];
  const server=createServer(async(req,res)=>{
    if(req.method!=='POST')return res.writeHead(404).end();
    req.resume();
    res.writeHead(200,{'Content-Type':'text/event-stream'});
    const send=e=>res.write('data: '+JSON.stringify(e)+'\n\n');
    const item={id:'msg_local',type:'message',role:'assistant',phase:'final_answer',status:'in_progress',content:[]};
    send({type:'response.created',response:{id:'resp_local',status:'in_progress',output:[]}});
    send({type:'response.output_item.added',output_index:0,item});
    send({type:'response.content_part.added',item_id:item.id,output_index:0,content_index:0,part:{type:'output_text',text:'',annotations:[]}});
    for(const [i,delta] of ['甲','乙'].entries()){
      send({type:'response.output_text.delta',item_id:item.id,output_index:0,content_index:0,delta});
      await gates[i].promise;
    }
    item.status='completed';
    item.content=[{type:'output_text',text:'甲乙'}];
    send({type:'response.output_item.done',output_index:0,item});
    send({type:'response.completed',response:{id:'resp_local',status:'completed',output:[item],usage:{input_tokens:10,output_tokens:1,total_tokens:11}}});
    res.end();
  });
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  t.after(()=>{for(const g of gates)g.resolve();server.closeAllConnections();server.close()});
  const payload=JSON.parse(frame(codex,'codex',{origin:'owner_workbench',provider:'fixture',model:'gpt-5.4'}));
  const input=JSON.stringify({...payload,codex:{id:'fixture',base_url:'http://127.0.0.1:'+server.address().port+'/v1'}})+'\n';
  assert.deepEqual(await blockedReply(t,cwd,gates,input,[]),{type:'finish',text:'甲乙',usage:{input_tokens:10,output_tokens:1,cached_input_tokens:0}});
});

async function blockedReply(t,cwd,gates,input,args){
  const p=spawn(process.execPath,[adapter,...args],{cwd,timeout:10000,env:{HOME:cwd,PATH:process.env.PATH,CODEX_HOME:cwd,PI_CODING_AGENT_DIR:cwd}});
  t.after(()=>p.kill());
  p.stdin.end(input);
  const {createInterface}=await import('node:readline');
  const rows=createInterface({input:p.stdout})[Symbol.asyncIterator]();
  for(const [i,want] of ['甲','甲乙'].entries()){
    assert.deepEqual(JSON.parse((await rows.next()).value??'null'),{type:'stream',text:want});
    gates[i].resolve();
  }
  return JSON.parse((await rows.next()).value);
}

for(const [engine,executable] of [['codex',codex],['pi-agent',pi]])if(executable)
test(engine+' 800k projected history reaches loopback intact with current pixels',async t=>{
  const cwd=fixture(t),requests=[],base_url=await loopback(t,requests);
  const channel={id:'fixture',base_url};
  const model=engine==='codex'?'gpt-6.3-astra':'vision';
  if(engine==='pi-agent'){
    const provider={baseUrl:base_url,api:'openai-completions',apiKey:'fixture-only',models:[{id:model,input:['text','image'],contextWindow:1<<20}]};
    writeFileSync(join(cwd,'models.json'),JSON.stringify({providers:{fixture:provider}}));
  }
  const content='HEAD'+'甲'.repeat(400000)+'MIDDLE'+'乙'.repeat(400000)+'TAIL';
  const payload=JSON.parse(frame(executable,engine,{origin:'owner_workbench',provider:'fixture',model,context_window:1<<20,history:[{role:'user',content}]}));
  const body=JSON.stringify({...payload,codex:channel}),total=Buffer.byteLength(body);
  let input='',offset=0;
  for(let n=0;n<body.length;n+=30000){
    const text=body.slice(n,n+30000);
    input+=JSON.stringify({offset,total,text})+'\n';
    offset+=Buffer.byteLength(text);
  }
  const out=await run(cwd,process.execPath,[adapter,...(engine==='pi-agent'?['--pi-rpc']:[])],input);
  assert.equal(out.at(-1).text,'ok');
  assert.equal(requests.length,1);
  const msg=(requests[0].messages??requests[0].input).findLast(row=>row.role==='user');
  assert.ok(msg.content.some(part=>part.text?.includes(content)));
  assert.ok(JSON.stringify(msg.content).includes(red));
});

for(const [engine,executable] of [['codex',codex],['pi-agent',pi]])if(executable)
test(engine+' loopback receives identical prefix until grant revocation',async t=>{
  const requests=[],base_url=await loopback(t,requests),prefixes=[];
  for(let i=0;i<3;i++){
    const cwd=fixture(t),model=engine==='codex'?'gpt-6.3-astra':'vision';
    if(engine==='pi-agent'){
      const provider={baseUrl:base_url,api:'openai-completions',apiKey:'fixture-only',models:[{id:model,input:['text','image']}]};
      writeFileSync(join(cwd,'models.json'),JSON.stringify({providers:{fixture:provider}}));
    }
    const history=[{role:'summary',sections:{constraints:['fixed-quote']}},{role:'user',content:'fixed-suffix'}];
    if(i)history.push({role:'assistant',content:'previous'});
    const input={message:'new-'+i};
    if(i)input.untrusted_background=[{body:'background-'+i}];
    const payload=JSON.parse(frame(executable,engine,{origin:'owner_workbench',provider:'fixture',model,history,input,
      resources:[],profile:{name:'stable-profile'},soul:'single-soul',memory_rules:'fixed-rules',memory_count:i+1,
      allowed_tools:i===2?[]:['read_context','read_memory_index']}));
    await run(cwd,process.execPath,[adapter,...(engine==='pi-agent'?['--pi-rpc']:[])],
      JSON.stringify({...payload,codex:{id:'fixture',base_url}})+'\n');
    assert.equal(requests.length,i+1);
    const row=(requests[i].messages??requests[i].input).findLast(m=>m.role==='user');
    const prompt=typeof row.content==='string'?row.content:row.content.find(p=>p.text?.includes('fixed-suffix')).text;
    assert.equal(prompt.split('single-soul').length,2);
    assert.equal(JSON.parse(prompt.split('\n').at(-1)).memory_count,i+1);
    const end='fixed-suffix"}';
    assert.ok(prompt.includes(end));
    const head=prompt.slice(0,prompt.indexOf(end)+end.length);
    assert.ok(head.includes('fixed-quote')&&head.includes('stable-profile'));
    assert.equal(head.includes('context.read'),i!==2);
    prefixes.push(head);
  }
  assert.equal(prefixes[0],prefixes[1]);
  assert.notEqual(prefixes[1],prefixes[2]);
});
