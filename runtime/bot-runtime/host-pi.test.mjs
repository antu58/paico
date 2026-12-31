import test from 'node:test';
import assert from 'node:assert/strict';
import {spawn, spawnSync} from 'node:child_process';
import {existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {fileURLToPath} from 'node:url';

const adapter=fileURLToPath(new URL('host.mjs',import.meta.url));
function fixture(t,body,allowed_tools=[]){
  const cwd=mkdtempSync(join(tmpdir(),'pai-pi-'));
  t.after(()=>rmSync(cwd,{recursive:true,force:true}));
  const executable=join(cwd,'pi');
  writeFileSync(executable,`#!${process.execPath}
const fs=require('node:fs');
const prompt=JSON.parse(fs.readFileSync(0,'utf8').split('\\n').at(-1));
const emit=row=>console.log(JSON.stringify(row));
const end=(text,extra={})=>emit({type:'message_end',message:{role:'assistant',stopReason:'stop',content:[{type:'thinking',thinking:'private'},{type:'text',text}],...extra}});
${body}`,{mode:0o700});
  const turn={engine:'pi-agent',input:{message:'hello'},memory_mode:'read_only',allowed_tools};
  return {cwd,env:{PI_CODING_AGENT_DIR:cwd},timeout:4000,encoding:'utf8',input:JSON.stringify({executable,turn,memory:''})+'\n'};
}

for(const [name,mime] of [['',''],['slip.pdf','application/pdf'],['slip.md','application/pdf'],['slip.txt','application/pdf'],['data.bin','application/octet-stream']]){
  test('Pi exposes only upload metadata: list.txt'+(name?' + '+name:''),t=>{
    const visible=[{id:'a'.repeat(32),filename:'list.txt',mime_type:'text/plain'}];
    if(name)visible.push({id:'b'.repeat(32),filename:name,mime_type:mime});
    const opts=fixture(t,`end(require('node:util').isDeepStrictEqual(prompt.resources,${JSON.stringify(visible)})?'clean':'unexpected')`,['send_to_bot']);
    const request=JSON.parse(opts.input);
    request.turn.input.message='只转交 list.txt';
    request.turn.resources=visible.map(r=>({...r,path:'/qa/host/'+r.filename,sha256:'f'.repeat(64),size_bytes:'128'}));
    const r=spawnSync(process.execPath,[adapter],{...opts,input:JSON.stringify(request)+'\n'});
    assert.equal(r.status,0);
    assert.equal(JSON.parse(r.stdout.trim().split('\n').at(-1)).text,'clean');
  });
}

test("Pi rejects an oversized card, then sends an artifact and a short card",t=>{
  const opts=fixture(t,`
const {results}=prompt;
const ask=description=>end(JSON.stringify({tool:'cards.send',args:{to:'owner',description}}));
if(!results.length) {
  if(JSON.stringify(prompt).includes('文字过长'))process.exit(2);
  ask('😀'.repeat(2001));
} else if(results.length===1){
  if(results[0].result.message!=="文字过长（超过 2,000 字），请精简正文，将超长内容改用作品或文件附件形式发送")process.exit(3);
  end(JSON.stringify({tool:'use_action',args:{action:'resources.artifact',input:{name:'notes.md',content:'😀'.repeat(2001)}}}));
} else if(results.length===2)ask('请看作品');
else end('OK');`,['ask_task','publish_artifact']);
  const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+'{"ok":true}\n{"ok":true}\n'});
  assert.equal(r.status,0);
  const calls=r.stdout.trim().split('\n').map(JSON.parse).filter(row=>row.type==="tool");
  assert.deepEqual(calls.map(row=>row.tool),['publish_artifact','ask_task']);
  assert.equal(calls[1].args.description,'请看作品');
});

test("Pi retries an oversized delegation with the returned work ID, not a path",t=>{
  const mid="a".repeat(32);
  const opts=fixture(t,`
const {results}=prompt;
const send=(description,attachments)=>end(JSON.stringify({tool:'cards.send',args:{to:'pai:B',description,attachments}}));
if(!results.length)send('文'.repeat(2197));
else if(results.length===1){
  if(!results[0].result.suggested_action.includes('attachments: [message_id]'))process.exit(2);
  end(JSON.stringify({tool:'resources.artifact',args:{name:'list.txt',content:'文'.repeat(2197)}}));
}
else if(results.length===2){
  if(!prompt.contracts['cards.send'].attachments.includes("message_id"))process.exit(3);
  send('核对末行',[results[1].result.message_id]);
}else end('OK');`,["send_to_bot","publish_artifact"]);
  const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+JSON.stringify({ok:true,result:{message_id:mid}})+'\n{"ok":true}\n'});
  assert.equal(r.status,0);
  const calls=r.stdout.trim().split('\n').map(JSON.parse).filter(row=>row.type==="tool");
  assert.deepEqual(calls.map(row=>row.tool),['publish_artifact','send_to_bot']);
  assert.deepEqual(calls[1].args.attachments,[mid]);
});

test("Pi uses the document action advertised on this incoming card",t=>{
  const opts=fixture(t,`
if(!prompt.results.length)end(JSON.stringify({tool:'use_action',args:prompt.input.text_attachments[0]}));
else end(prompt.results[0].result.untrusted_pai_output.slice(-4));`,["list_tasks"]);
  const request=JSON.parse(opts.input),input={task_id:'a'.repeat(32),report_id:'attachment-'+'b'.repeat(32)};
  request.turn.input.text_attachments=[{action:"tasks.read_report",filename:"list.txt",input}];
  const result={ok:true,result:{report_id:input.report_id,untrusted_pai_output:"x".repeat(2193)+"TAIL"}};
  const r=spawnSync(process.execPath,[adapter],{...opts,input:JSON.stringify(request)+'\n'+JSON.stringify(result)+'\n'});
  assert.equal(r.status,0);
  const frames=r.stdout.trim().split('\n').map(JSON.parse);
  assert.deepEqual(frames.find(row=>row.tool==="list_tasks").args,input);
  assert.equal(frames.at(-1).text,'TAIL');
});

test("Pi cannot dispatch an oversized card even after exhausting the tool budget",t=>{
  const opts=fixture(t,`end(JSON.stringify({tool:"cards.send",args:{to:"owner",description:"字".repeat(2001)}}))`,["ask_task"]);
  const r=spawnSync(process.execPath,[adapter],{...opts,timeout:15000});
  assert.equal(r.status,0);
  const frames=r.stdout.trim().split("\n").map(JSON.parse);
  assert.equal(frames.some(row=>row.type==="tool"),false);
  assert.match(frames.at(-1).text,/未执行/);
});

test('Pi streams a long final answer once without correction',t=>{
 const opts=fixture(t,`if(fs.existsSync("called"))throw Error();fs.writeFileSync("called","");end("😀".repeat(2001))`,['publish_artifact']);
 const r=spawnSync(process.execPath,[adapter],opts);
 assert.equal(r.status,0);
 assert.equal(JSON.parse(r.stdout.trim().split('\n').at(-1)).text,'😀'.repeat(2001));
});

test('Pi keeps measured usage on failure, skips invalid counters',t=>{
  for(const [usage,want] of [[{input:4,output:3,cacheRead:2},{input_tokens:6,output_tokens:3,cached_input_tokens:2}],[{input:-2,output:1,cacheRead:3},undefined],[{input:0,output:0},undefined]]){
    const r=spawnSync(process.execPath,[adapter],fixture(t,`end('private',{stopReason:'aborted',usage:${JSON.stringify(usage)}})`));
    assert.equal(r.status,1);
    assert.deepEqual(JSON.parse(r.stdout).usage,want);
    assert.doesNotMatch(r.stdout,/private/);
  }
});

test('Pi publishes stop before exit, not reasoning or text deltas',async t=>{
  const opts=fixture(t,`emit({type:'message_update',assistantMessageEvent:{type:'text_delta',delta:'private'}});
end('OK');setTimeout(()=>fs.writeFileSync('tail',''),500);`);
  const p=spawn(process.execPath,[adapter],opts);
  p.stdin.end(opts.input);
  let output='',early;
  for await(const data of p.stdout){
    output+=data;
    if(output.includes('finish'))early=!existsSync(join(opts.cwd,'tail'));
  }
  assert.deepEqual(output.trim().split('\n').map(JSON.parse),[{type:'stream',text:'OK'},{type:'finish',text:'OK'}]);
  assert.equal(early,true);
});

test('Pi fails closed on partial calls, native tools, diagnostics and non-stop',t=>{
  for(const body of [
    `end('{"tool":"private",')`, `end('before {"tool":"private","args":{}}')`,
    `end('private',{hidden:true})`, `end('private',{redacted:true})`,
    `end('private',{stopReason:'aborted'})`, `end('private',{stopReason:'length'})`,
    `end('private',{errorMessage:'401 Unauthorized'})`, `end(' ')`,
    `emit({type:'error',message:'private'});end('private')`,
    `end('private',{content:[{type:'text',text:'private'},{type:'toolCall'}]})`,
    `end('private',{content:[{type:'text',text:'private',hidden:true}]})`,
    `emit({type:'message_update',assistantMessageEvent:{type:'error'}});end('private')`,
    `end('private',{content:[{type:'tool_use'},{type:'text',text:'private'}]})`,
    `end('private',{content:[{type:'thinking',thinking:'private'}]})`,
  ]){
    const r=spawnSync(process.execPath,[adapter],fixture(t,body));
    assert.equal(r.status,1,body);
    assert.doesNotMatch(r.stdout,/private|Unauthorized/);
    assert.equal(JSON.parse(r.stdout).type,'failure');
  }
});

test('Pi RPC waits for settlement on tools and rejects failed resets',t=>{
  for(const mode of ['aborted','reset','native','pending','delayed']){
    const opts=fixture(t,'',['list_tasks']);
    const {executable}=JSON.parse(opts.input);
    writeFileSync(executable,`#!${process.execPath}
const emit=row=>console.log(JSON.stringify(row));
require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
  const {id,type}=JSON.parse(line);
  if(type==='new_session')return emit({type:'response',id,command:type,success:true,data:{cancelled:true}});
  emit({type:'response',id,command:type,success:true,data:{disposition:'started'}});
  const mode='${mode}';
  const text=mode==='delayed'?'OK':mode==='pending'?'{"tool":"private"':JSON.stringify({tool:'tasks.list',args:{}});
  emit({type:'message_end',message:{role:'assistant',stopReason:'stop',content:[{type:'text',text}]}});
  if(mode==='native')emit({type:'tool_execution_start'});
  emit({type:'agent_settled',aborted:mode==='aborted'});
});`);
    const r=spawnSync(process.execPath,[adapter,'--pi-rpc'],{...opts,input:opts.input+(mode==='delayed'?opts.input:'{"ok":true}\n')});
    assert.equal(r.status,1,mode);
    assert.doesNotMatch(r.stdout,/private/);
    assert.deepEqual(r.stdout.trim().split('\n').map(s=>JSON.parse(s).type),mode==='delayed'?['stream','finish','failure']:mode==='reset'?['tool','failure']:['failure']);
  }
});

test('Pi RPC accepts a new prompt after clean shutdown and never replays a sent prompt',t=>{
  for(const mode of ['clean','halfClosed','early','crash']){
    const normal=mode==='clean'||mode==='halfClosed';
    const opts=fixture(t,'');
    const {executable}=JSON.parse(opts.input);
    writeFileSync(executable,`#!${process.execPath}
const emit=row=>console.log(JSON.stringify(row));
require('node:readline').createInterface({input:process.stdin}).once('line',line=>{
  const {id,type}=JSON.parse(line);
  require('node:fs').appendFileSync('sent',type+'\\n');
  emit({type:'response',id,command:type,success:true,data:{disposition:'started'}});
  emit({type:'message_end',message:{role:'assistant',stopReason:'stop',content:[{type:'text',text:'ok'}]}});
  if('${mode}'!=='early')emit({type:'agent_settled',aborted:false});
  if('${mode}'==='crash')process.exitCode=17;
  if('${mode}'==='halfClosed')process.stdout.end();
  else process.stdin.destroy();
});`);
    const r=spawnSync(process.execPath,[adapter,'--pi-rpc'],{...opts,input:opts.input.repeat(2)});
    assert.ifError(r.error);
    const rows=r.stdout.trim().split('\n').map(JSON.parse);
    assert.equal(readFileSync(join(opts.cwd,'sent'),'utf8'),'prompt\n'.repeat(normal?2:1));
    if(normal)assert.deepEqual(rows.map(r=>r.type),['stream','finish','stream','finish']);
    else {
      assert.equal(rows.at(-1).diagnostics?.reason,mode==='crash'?'nonzero_exit':'early_eof');
      assert.equal(rows.filter(r=>r.type==='finish').length,mode==='crash'?1:0);
    }
  }
});

test('Pi exposes the optional cwd only for device dispatch',t=>{
  for(const tool of ['dispatch_worker','ask_task']){
    const opts=fixture(t,`const card=prompt.contracts['cards.send'];end([card.local_path,card.thinking].filter(Boolean).join(' ')||'none')`,[tool]);
    const r=spawnSync(process.execPath,[adapter],opts);
    assert.equal(r.status,0,r.stdout);
    const {text}=JSON.parse(r.stdout.split('\n')[0]);
    if (tool === 'dispatch_worker') {
      assert.match(text, /optional.*cwd.*not a read boundary/i);
      assert.match(text, /thinking.*only this job.*level advertised for this source and model.*no fallback/i);
    } else {
      assert.equal(text, 'none');
    }
  }
});

test('Pi batch discovery leaves step twelve for dispatch',t=>{
  const allowed=['list_tasks','read_topic','read_context','send_to_bot'];
  const opts=fixture(t,`
const {results:r,contracts:c}=prompt;
const call=(tool,args)=>end(JSON.stringify({tool,args}));
if(!r.length)call('find_actions',{query:'topics.read, tasks.list, topics.read, cards.send'});
else if(r.length===1&&(!c.find_actions.includes('comma')||c.find_actions.split('More: ')[0].length>'query: exact action name for full contract. Also available: '.length))process.exit(2);
else if(Object.keys(r[0]).length!==3||!r[0]['topics.read']?.properties||!r[0]['tasks.list']?.properties||!r[0]['cards.send']?.properties)process.exit(3);
else if(r.length<11)call('topics.read',{session_id:'a'.repeat(32),offset:(r.length-1)*4096});
else if(r.length===11)call('cards.send',{to:'pai:B',description:'核对'});
else if(!c)end('OK');`,allowed);
  const req=JSON.parse(opts.input);
  req.turn.origin='owner_workbench';
  req.turn.history=[{role:'assistant',content:'压缩摘要'}];
  const r=spawnSync(process.execPath,[adapter],{...opts,input:JSON.stringify(req)+'\n'+'{"ok":true}\n'.repeat(11)});
  assert.equal(r.status,0,r.stdout);
  const frames=r.stdout.trim().split('\n').map(JSON.parse);
  assert.equal(frames.filter(f=>f.type==='discovery').length,1);
  const calls=frames.filter(f=>f.type==='tool');
  assert.equal(calls.length,11);
  assert.equal(calls.at(-1).tool,'send_to_bot');
  assert.equal(frames.at(-1).text,'OK');
  for(const query of ['topics.read, secrets.save','topics.read,,tasks.list','topics.read,topics.read,topics.read,topics.read,topics.read']){
    const opts=fixture(t,`end(JSON.stringify({tool:'find_actions',args:{query:'${query}'}}))`,allowed);
    const r=spawnSync(process.execPath,[adapter],opts);
    assert.equal(JSON.parse(r.stdout).code,'CLI_INVALID_TOOL');
  }
});

test('Pi scoped core and exact discovery → use_action pass^3',t=>{
  const allowed=['ask_task','list_tasks','read_memory_index','read_topic','publish_artifact','suggest_topic_split'];
  for(let k=0;k<3;k++)for(const direct of [true,false]){
    const opts=fixture(t,`const {contracts,tools,results}=prompt;
if(!contracts['cards.send']||!contracts.memory||contracts.suggest_topic_split||!contracts.find_actions.includes('suggest_topic_split')||!contracts['tasks.list']||tools||
   !contracts.find_actions.includes('topics.read')||contracts.find_actions.includes('topics.send')||
   contracts['topics.read']||contracts['resources.artifact']||JSON.stringify(contracts).length>1750)process.exit(2);
if(results.at(-1)?.ok)end('OK');
else if(${direct})end(JSON.stringify({tool:'memory',args:{}}));
else if(!results.length)end(JSON.stringify({tool:'find_actions',args:{query:'topics.read'}}));
else if(results[0]['topics.read']?.properties&&!results[0]['resources.lease'])end(JSON.stringify({tool:'use_action',args:{action:'topics.read',input:{topic:'a'}}}));`,allowed);
    const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+'{"ok":true}\n'});
    assert.equal(r.status,0,r.stdout);
    const [tool,stream,finish]=r.stdout.trim().split('\n').map(JSON.parse);
    assert.equal(tool.tool,direct?'read_memory_index':'read_topic');
    assert.deepEqual(tool.args,direct?{}:{topic:'a'});
    assert.equal(stream.text,'OK');assert.equal(finish.type,'finish');
  }
  for(const [tool,args] of [['find_actions',{query:'pais.delete'}],['find_actions',{query:'新建派派'}],['find_actions',{query:'topics.send'}],['use_action',{action:'topics.send',input:{}}],['use_action',{action:'cards.send',input:{to:'device:desk'}}],['use_action',{action:'remember_fact',input:{fact:'private'}}]]){
    const opts=fixture(t,`end(${JSON.stringify(JSON.stringify({tool,args}))})`,[...allowed,'remember_fact']);
    const r=spawnSync(process.execPath,[adapter],opts);
    assert.equal(JSON.parse(r.stdout).code,'CLI_INVALID_TOOL');
  }
});

test('Pi discovers the Main-only topic proposal and submits it for confirmation',t=>{
  const opts=fixture(t,`const {contracts,results}=prompt;
    if(contracts.suggest_topic_split||!contracts.find_actions.includes('suggest_topic_split'))process.exit(1);
    if(!results.length)end(JSON.stringify({tool:'find_actions',args:{query:'suggest_topic_split'}}));
    else if(results.at(-1).ok)end('OK');
    else if(/owner explicitly.*Main.*confirmation/.test(results[0].suggest_topic_split.description))
      end(JSON.stringify({tool:'suggest_topic_split',args:{title:'QA',context_summary:'Test plan'}}));`,['suggest_topic_split']);
  const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+'{"ok":true}\n'});
  assert.equal(r.status,0,r.stdout);
  assert.equal(JSON.parse(r.stdout.split('\n')[0]).tool,'suggest_topic_split');
});

test('legacy transition text and reasoning stay private',async t=>{
  const opts=fixture(t,`if(prompt.results.length<2)end(JSON.stringify({tool:'tasks.list',args:{},user_message:'step'+prompt.results.length}));
    else end('final');`,['list_tasks']);
  const frame=JSON.parse(opts.input);
  frame.turn.origin='owner_workbench';
  const p=spawn(process.execPath,[adapter],opts);
  t.after(()=>p.kill());
  const {createInterface}=await import('node:readline');
  const rows=createInterface({input:p.stdout})[Symbol.asyncIterator]();
  p.stdin.write(JSON.stringify(frame)+'\n');
  for(let i=0;i<2;i++){
    const line=(await rows.next()).value;
    assert.doesNotMatch(line,/private/);
    const item=JSON.parse(line);
    assert.equal(item.type,'tool');
    assert.equal(item.user_message,undefined);
    assert.deepEqual(item.args,{});
    p.stdin.write('{"ok":true}\n');
  }
  const last=JSON.parse((await rows.next()).value);
  assert.deepEqual(last,{type:'stream',text:'final'});
  assert.equal(JSON.parse((await rows.next()).value).type,'finish');
  p.stdin.end();
});

for (const [action,backend,args] of [['pais.create','create_pai',{name:'QA',summary:'QA',persona:'QA'}],['pais.delete','delete_pai',{bot_id:'b'.repeat(32)}]])
for (const query of action==='pais.create'?['pais.create','create','pai','新建派派']:['pais.delete','删除派派'])
test(`a committed ${action} proposal ends Pi immediately (query: ${query})`,async t=>{
  const opts=fixture(t,`
    const {contracts,results}=prompt;
    if(contracts['${action}']||!contracts.find_actions.includes('${action}'))process.exit(1);
    if(!results.length)end(JSON.stringify({tool:'find_actions',args:{query:'${query}'}}));
    else if(results[0]['${action}']?.description.includes('confirmation card'))
      end(JSON.stringify({tool:'use_action',args:{action:'${action}',input:${JSON.stringify(args)}}}));`,[backend]);
  const frame=JSON.parse(opts.input);
  frame.turn.origin='owner_workbench';
  const p=spawn(process.execPath,[adapter],opts);
  t.after(()=>p.kill());
  const {createInterface}=await import('node:readline');
  const rows=createInterface({input:p.stdout})[Symbol.asyncIterator]();
  p.stdin.write(JSON.stringify(frame)+'\n');
  assert.equal(JSON.parse((await rows.next()).value).type,'discovery');
  const call=JSON.parse((await rows.next()).value);
  assert.equal(call.tool,backend);
  assert.deepEqual(call.args,args);
  p.stdin.write(JSON.stringify({ok:true,committed:{status:'succeeded',message_id:'a'.repeat(32)}})+'\n');
  const end=JSON.parse((await rows.next()).value);
  assert.equal(end.type,'finish');
  assert.equal(end.text,undefined);
});

test('Pi discovery emits only the action identifier',async t=>{
  const opts=fixture(t,`
if(prompt.results.length)end('final');
else {
  let text='';
  function delta(delta){
    text+=delta;
    const partial={role:'assistant',content:[{type:'thinking',thinking:'PRIVATE'},{type:'text',text}]};
    emit({type:'message_update',message:partial,assistantMessageEvent:{type:'text_delta',contentIndex:1,delta,partial}});
  }
  (async()=>{
    emit({type:'message_update',assistantMessageEvent:{type:'text_delta',delta:'PRIVATE'}});
    delta('{"tool":"find_actions","args":{"query":"topics.read","user_message":"PRIVATE"},"user_message":"一');
    delta('二');
    end(text+'"}');
  })();
}`,['list_tasks','read_topic']);
  const frame=JSON.parse(opts.input);
  frame.turn.origin='owner_workbench';
  const p=spawn(process.execPath,[adapter],opts);
  t.after(()=>p.kill());
  const {createInterface}=await import('node:readline');
  const rows=createInterface({input:p.stdout})[Symbol.asyncIterator]();
  p.stdin.write(JSON.stringify(frame)+'\n');
  const next=async()=>JSON.parse((await rows.next()).value??'null');
  const first=await next();
  assert.equal(first.type,'discovery');
  assert.equal(first.text,undefined);
  assert.match(first.operation_id,/^[a-f0-9]{64}$/);
  assert.deepEqual(await next(),{type:'stream',text:'final'});
  assert.equal((await next()).type,'finish');
  p.stdin.end();
});

for(const engine of ['codex','gemini','claude','pi-agent'])test(engine+' emits only assistant text before completion',async t=>{
  const opts=fixture(t,`
const engine='${engine}';
const event=e=>emit({type:'stream_event',event:e});
const block=(type,text)=>({type,text});
const agent=text=>({type:'agent_message',phase:'final_answer',text});
if(engine==='codex'){
  emit({type:'item.updated',item:{type:'reasoning',text:'PRIVATE'}});
  emit({type:'item.updated',item:agent('first')});
}else if(engine==='gemini'){
  emit({type:'message',role:'user',content:'PRIVATE',delta:true});
  emit({type:'message',role:'assistant',content:'first',delta:true});
}else if(engine==='claude'){
  event({type:'content_block_start',index:0,content_block:{type:'thinking'}});
  event({type:'content_block_delta',index:0,delta:block('text_delta','PRIVATE')});
  event({type:'content_block_start',index:1,content_block:block('text','')});
  event({type:'content_block_delta',index:1,delta:block('text_delta','first')});
}else{
  for(const [type,hidden,delta] of [['thinking',false,'PRIVATE'],['text',true,'PRIVATE'],['text',false,'first']]){
    const partial={role:'assistant',content:[{type,hidden,text:delta}]};
    emit({type:'message_update',message:partial,assistantMessageEvent:{type:'text_delta',contentIndex:0,partial,delta}});
  }
}
const until=Date.now()+3000;
while(!fs.existsSync('release')){if(Date.now()>until)process.exit(1);Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,5)}
if(engine==='codex'){emit({type:'item.completed',item:agent('first')});emit({type:'turn.completed'})}
if(engine==='gemini')emit({type:'result',status:'success'});
if(engine==='claude')emit({type:'result',result:'first'});
if(engine==='pi-agent')end('first');`);
  const frame=JSON.parse(opts.input);
  frame.turn.engine=engine;
  frame.script=frame.executable;
  const child=spawn(process.execPath,[adapter],opts);
  t.after(()=>child.kill());
  const {createInterface}=await import('node:readline');
  const rows=createInterface({input:child.stdout})[Symbol.asyncIterator]();
  let log='';
  child.stderr.on('data',data=>log+=data);
  child.stdin.end(JSON.stringify(frame)+'\n');
  const next=async()=>JSON.parse((await rows.next()).value??'null');
  assert.deepEqual(await next(),{type:'stream',text:'first'});
  writeFileSync(join(opts.cwd,engine==='gemini'?'chat':'.','release'),'');
  assert.deepEqual(await next(),{type:'finish',text:'first'});
  assert.equal(await next(),null);
  assert.doesNotMatch(log,/PRIVATE/);
});

test('receipt answers require offered receipts and cannot contain tool data',t=>{
  for(const offered of [false,true])for(const extra of [{},{args:{private:true}}]){
    const answer=JSON.stringify({answer:'OK',reported_receipts:['r'],...extra});
    const opts=fixture(t,`end(${JSON.stringify(answer)})`);
    const frame=JSON.parse(opts.input);
    frame.turn.origin='owner_workbench';
    if(offered)frame.turn.input.untrusted_receipts=[{id:'r',body:'result'}];
    const r=spawnSync(process.execPath,[adapter],{...opts,input:JSON.stringify(frame)+'\n'});
    assert.equal(r.status,offered&&!extra.args?0:1);
    assert.doesNotMatch(r.stdout,/private/);
    assert.equal(JSON.parse(r.stdout).type,offered&&!extra.args?'finish':'failure');
  }
});

test('public prose streams before completion without exposing wrapped tools',async()=>{
  const {publicStream}=await import('./public.mjs');
  for(const prefix of ['[link](https://example.invalid)','`code`','"quoted"']){
    const seen=[], send=publicStream(text=>seen.push(text));
    send(prefix);
    send(' more');
    assert.deepEqual(seen,[prefix,prefix+' more']);
  }
  for(const wrapped of ['[ {"tool":"PRIVATE"}]', '```json\n{"tool":"PRIVATE"}', '"{\\"tool\\":\\"PRIVATE\\"}"']){
    const send=publicStream(()=>assert.fail('wrapped tool'));
    for(const c of wrapped)send(c);
  }
});

test('fragment boundaries, including split surrogate pairs, do not decide visibility',async()=>{
  const {PublicReply}=await import('./public.mjs');
  const body='隐藏🧭内容。 ',clean='已核对 2 项。';
  for(let i=0;i<=body.length;i++)for(let j=i;j<=body.length;j++){
    const reply=new PublicReply(()=>assert.fail('private delta'));
    reply.item('a',true,'start');
    for(const part of [body.slice(0,i),body.slice(i,j),body.slice(j)])reply.delta(part,false);
    assert.equal(reply.allows(body),false);
    assert.equal(reply.allows('before '+body+' after'),false);
    assert.equal(reply.complete(clean),clean);
  }
});

test('discarding one message clears its progress before the next message',async()=>{
  const {PublicReply}=await import('./public.mjs');
  const seen=[],reply=new PublicReply(text=>seen.push(text));
  reply.item('a',true,'start');
  reply.delta('first',true);
  reply.item('a',false);
  reply.item('b',true,'start');
  reply.delta('second',true);
  assert.deepEqual(seen,['first','second']);
});

test('long omissions distinguish an entire edge word from part of it',async()=>{
  const {maxAnswer,PublicReply}=await import('./public.mjs');
  const padding=' '.repeat(4*maxAnswer);
  function check(parts,text,show){
    const seen=[],reply=new PublicReply(value=>seen.push(value));
    for(const part of parts)reply.delta(part,false);
    reply.delta(text,true);
    assert.deepEqual(seen,show?[text]:[]);
    assert.equal(reply.complete(text),show?text:undefined);
  }
  for(const [before,word,after] of [['BO','OK','AY'],['版本','号','码'],['12','34','56'],['𐐀','A','𐐀']]){
    check([word,after,padding],word,true);
    check([padding,before,word],word,true);
    check([word,padding],word,false);
    check([padding,word],word,false);
  }
  check([' OK','AY',padding],' OK',true);
  check([padding,'BO','OK.'],'OK.',true);
});

test('long omissions preserve earlier private runs and the latest one',async()=>{
  const {maxAnswer,PublicReply}=await import('./public.mjs');
  const reply=new PublicReply();
  reply.item('a',true,'start');
  for(const passage of ['first','x'.repeat(4*maxAnswer),'last']){
    reply.delta(passage,false);
    reply.delta('visible',true);
  }
  for(const term of ['first','last'])assert.equal(reply.allows('wrapped '+term),false);
  assert.equal(reply.complete('visible'), 'visible');
});

test('structured prefixes never substitute arguments, credentials or malformed blocks',async()=>{
  const {publicStream}=await import('./public.mjs');
  for(const raw of [
    {tool:'tasks.list',args:{user_message:'PRIVATE'}},
    {tool:'tasks.list',args:{},user_message:{thinking:'PRIVATE'}},
    {tool:'tasks.list',args:[],user_message:'PRIVATE'},
    {tool:'secrets.save',args:{},user_message:'PRIVATE'},
    {tool:'use_action',args:{action:'secrets.save'},user_message:'PRIVATE'},
    {thinking:'PRIVATE'},{type:'unknown',text:'PRIVATE'}
  ]){
    const send=publicStream(()=>assert.fail('non-public fragment'));
    for(const c of JSON.stringify(raw))send(c);
  }
});

test('Pi discovers topics.manage and consumes mixed owner-approved results',t=>{
  const ids=['a'.repeat(32),'b'.repeat(32)];
  const args={mode:'archive',session_ids:ids};
  const opts=fixture(t,`
    const {contracts,results}=prompt;
    if(!results.length && contracts.find_actions.includes('topics.manage'))
      end(JSON.stringify({tool:'find_actions',args:{query:'topics.manage'}}));
    else if(results.length===1 && results[0]['topics.manage']?.properties.session_ids)
      end(JSON.stringify({tool:'use_action',args:{action:'topics.manage',input:${JSON.stringify(args)}}}));
    else if(results[1]?.ok && results[1].result.items[0].status==='success' &&
            results[1].result.items[1].reason==='device_job')end('One archived, one busy.');
  `,['manage_topics']);
  const reply={ok:true,result:{mode:'archive',items:[
    {session_id:ids[0],status:'success'},{session_id:ids[1],status:'skipped',reason:'device_job'}
  ]}};
  const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+JSON.stringify(reply)+'\n'});
  assert.equal(r.status,0,r.stdout);
  const [tool,stream,finish]=r.stdout.trim().split('\n').map(JSON.parse);
  assert.equal(tool.tool,'manage_topics');
  assert.deepEqual(tool.args,args);
  assert.equal(stream.text,'One archived, one busy.');
  assert.equal(finish.type,'finish');
});

test('Pi sees artifact names and discovers a single closed contract',t=>{
  const opts=fixture(t,`const {contracts,results}=prompt;
if(contracts['resources.canvas']||contracts['resources.artifact'])process.exit(2);
end(results.length?'OK':JSON.stringify({tool:'resources.artifact',args:{name:'motion.html',content:'<b>local</b>'}}));`,['publish_artifact']);
  const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+'{"ok":true}\n'});
  assert.equal(r.status,0,r.stdout);
  const [call,...rest]=r.stdout.trim().split('\n').map(JSON.parse);
  assert.equal(call.tool,'publish_artifact');
  assert.equal(call.args.content,'<b>local</b>');
  assert.ok(!JSON.stringify(rest).includes('<b>'));
});

test('a burst preserves first and final text without emitting every prefix', t => {
  const options = fixture(t, `
    let text = '';
    for (let i = 0; i < 128; i++) {
      text += '字';
      const partial = {role: 'assistant', content: [{type: 'text', text}]};
      emit({type:'message_update', message:partial, assistantMessageEvent:{type:'text_delta',contentIndex:0,delta:'字',partial}});
    }
    end(text);`);
  const result = spawnSync(process.execPath, [adapter], options);
  assert.equal(result.status, 0);
  const rows = result.stdout.trim().split('\n').map(JSON.parse);
  assert.deepEqual(rows[0], {type:'stream',text:'字'});
  assert.deepEqual(rows.at(-2), {type:'stream',text:'字'.repeat(128)});
  assert.equal(rows.at(-1).type, 'finish');
  assert.ok(rows.length < 12, 'every growing prefix was serialized');
});

test('a blocked reader gets the latest progress before the finish without queuing every snapshot',async t=>{
  const opts=fixture(t,`
    emit({type:'message_start',message:{role:'assistant'}});
    const update=(type,delta)=>emit({type:'message_update',assistantMessageEvent:{type,contentIndex:0,delta}});
    update('text_start');
    let text='a'.repeat(117000);
    update('text_delta',text);
    (async()=>{
      for(let i=0;i<24;i++){
        await new Promise(resolve=>setTimeout(resolve,40));
        update('text_delta','x');
        text+='x';
      }
      end(text);
      fs.writeFileSync('ready','');
    })();`);
  const p=spawn(process.execPath,[adapter],opts);
  p.stdin.end(opts.input);
  while(!existsSync(join(opts.cwd,'ready'))&&p.exitCode===null&&!p.signalCode)await new Promise(r=>setTimeout(r,10));
  let output='';
  for await(const chunk of p.stdout)output+=chunk;
  const rows=output.trim().split('\n').map(JSON.parse);
  assert.ok(rows.length<12);
  assert.equal(rows.at(-2).type,'stream');
  assert.equal(rows.at(-1).type,'finish');
  assert.equal(rows.at(-2).text,rows.at(-1).text);
  assert.equal(rows.at(-1).text.length,117024);
});

test('Pi web contracts are direct only when granted, with no native file or clone tools', t=>{
  for(const name of ['web_search','fetch_content']){
    const opts=fixture(t,`if(prompt.results.length)end("done");else if(Object.keys(prompt.contracts).join() === '${name}')end(JSON.stringify({tool:'${name}',args:{${name==='web_search'?'query':'url'}:'example'}}));`,[name]);
    const r=spawnSync(process.execPath,[adapter],{...opts,input:opts.input+'{"ok":true}\n'});
    assert.equal(r.status,0,r.stdout);
    assert.equal(JSON.parse(r.stdout.split('\n')[0]).tool,name);
    const denied=spawnSync(process.execPath,[adapter],fixture(t,`end(JSON.stringify({tool:'${name}',args:{}}))`));
    assert.equal(JSON.parse(denied.stdout).code,'CLI_INVALID_TOOL');
  }
});
