import test from 'node:test';
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync,rmSync,writeFileSync,readFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';

const adapter=fileURLToPath(new URL('host.mjs',import.meta.url));
for(const engine of ['pi-agent','codex','claude','gemini']){
  test('Host usage across tools: '+engine,t=>{
    const cwd=mkdtempSync(join(tmpdir(),'host-count-'));
    t.after(()=>rmSync(cwd,{recursive:true,force:true}));
    const executable=join(cwd,'agent');
    writeFileSync(executable,`#!${process.execPath}
const input=require('fs').readFileSync(0,'utf8').trim();
const {results}=JSON.parse(input.split('\\n').at(-1));
const text=results.length?'ok':JSON.stringify({tool:'tasks.list',args:{}});
const send=row=>console.log(JSON.stringify(row));
switch('${engine}'){
  case 'pi-agent':
    const message={role:'assistant',stopReason:'stop',content:[{type:'text',text}],usage:{input:5,cacheRead:3,cacheWrite:2,output:4}};
    for(const type of ['message_update','message_end','turn_end'])send({type,message});
    break;
  case 'codex':
    if(!process.argv.includes('--ignore-user-config')||!process.argv.includes('model_provider="channel-7"')||!process.argv.some(v=>v.startsWith('model_providers.channel-7=')))process.exit(1);
    send({type:'item.completed',item:{type:'agent_message',text}});
    send({type:'turn.completed',usage:{input_tokens:10,cached_input_tokens:3,output_tokens:4,reasoning_output_tokens:2}});
    break;
  case 'claude':
    send({type:'assistant',message:{usage:{input_tokens:5,output_tokens:4}}});
    send({type:'result',result:text,usage:{input_tokens:5,cache_read_input_tokens:3,cache_creation_input_tokens:2,output_tokens:4}});
    break;
  case 'gemini':
    send({response:text,stats:{models:{fixture:{tokens:{prompt:10,cached:3,candidates:2,thoughts:2,total:14}}}}});
}`,{mode:0o700});
    const turn={engine,model:'fixture',history:[{role:'user',content:'prior'}],allowed_tools:['list_tasks'],input:{}};
    const codex=engine==='codex'?{id:'channel-7',base_url:'https://example.invalid/v1'}:undefined;
    turn.provider=codex?.id;
    const r=spawnSync(process.execPath,[adapter],{cwd,env:{PI_CODING_AGENT_DIR:cwd},encoding:'utf8',timeout:5000,
      input:JSON.stringify({turn,codex,executable,script:executable,memory:''})+'\n{"ok":true}\n'});
    assert.equal(r.status,0);
    const frames=r.stdout.trim().split('\n').map(JSON.parse);
    assert.equal(frames[0].type,'tool');
    assert.deepEqual(frames.at(-1),{type:'finish',text:'ok',usage:{input_tokens:20,cached_input_tokens:6,output_tokens:8}});
  });
}

function agyReplay(t,turn,answers,results,usage){
  const cwd=mkdtempSync(join(tmpdir(),'host-agy-'));
  t.after(()=>rmSync(cwd,{recursive:true,force:true}));
  const executable=join(cwd,'agent');
  writeFileSync(join(cwd,'image-0.png'),'fixture');
  writeFileSync(executable,`#!${process.execPath}
const fs=require('fs'),answers=${JSON.stringify(answers)};
let n=0;
require('readline').createInterface({input:process.stdin}).on('line',line=>{
  const {event,message}=JSON.parse(line);
  if(event!=='user'||process.argv.some(a=>a.includes('prior'))||!process.argv.includes('--input-format=stream-json')||
    !process.argv.includes('stream-json')||process.argv.includes('--dangerously-skip-permissions'))process.exit(2);
  fs.appendFileSync('requests',JSON.stringify({pid:process.pid,prompt:message.content})+'\\n');
  const response=answers[n++]??'stop';
  console.log(JSON.stringify({event:'result',result:{status:'SUCCESS',num_turns:n,response,
    usage:${JSON.stringify(usage)}??{input_tokens:n*3,cache_read_tokens:n*7,output_tokens:n*2,thinking_tokens:n,total_tokens:n*6}}}));
});`,{mode:0o700});
  const input=[{executable,turn:{engine:'agy',origin:'owner_workbench',allowed_tools:['read_context'],input:{},...turn}},...results]
    .map(r=>JSON.stringify(r)+'\n').join('');
  const r=spawnSync(process.execPath,[adapter],{cwd,env:{},encoding:'utf8',timeout:5000,input});
  assert.ifError(r.error);
  const frames=r.stdout.trim().split('\n').map(JSON.parse);
  assert.equal(r.status,0,frames.at(-1).code);
  const requests=readFileSync(join(cwd,'requests'),'utf8').trim().split('\n').map(JSON.parse);
  assert.equal(new Set(requests.map(r=>r.pid)).size,1);
  return {frames,prompts:requests.map(r=>r.prompt)};
}

test('Agy null cache preserves inclusive cached input',t=>{
  const {frames}=agyReplay(t,{},['ok'],[],{input_tokens:10,cache_read_tokens:null,cached_input_tokens:5,output_tokens:1});
  assert.deepEqual(frames.at(-1).usage,{input_tokens:10,cached_input_tokens:5,output_tokens:1});
});

const read=args=>JSON.stringify({tool:'context.read',args});
test('Agy keeps one private conversation and sends only new results, not previous images or history',t=>{
  const message='云'.repeat(1998)+'🌱';
  const {frames,prompts}=agyReplay(t,{history:[{role:'user',content:'prior'}],input:{message},
    resources:[{id:'r',mime_type:'image/png',path:'/private/original'}]},
    [read({query:'q'}),read({message_id:'m'}),'ok'],[{ok:true,result:{message_id:'m'}},{ok:true,result:'receipt'}]);
  assert.equal(prompts.length,3);
  assert.ok(prompts[0].includes(message)&&prompts[0].includes('image-0.png')&&prompts[0].includes('prior'));
  assert.doesNotMatch(prompts.join(''),/private\/original|host-agy-/);
  assert.doesNotMatch(prompts.slice(1).join(''),/prior|云|image-0|contracts/);
  assert.match(prompts[2],/receipt/);
  assert.doesNotMatch(prompts[2],/message_id/);
  assert.deepEqual(frames.at(-1),{type:'finish',text:'ok',usage:{input_tokens:30,cached_input_tokens:21,output_tokens:9}});
});

test('context.read explains invalid arguments and stops repeated denied reads',t=>{
  const bad=read({message_id:'bad'}),denied={ok:false,code:'permission_denied'};
  const corrected=agyReplay(t,{},[read(null),read({query:'q'}),'ok'],[{ok:false,code:'invalid_arguments'},{ok:true}]);
  assert.match(corrected.prompts[1],/previous_canvases/);
  assert.match(corrected.prompts[1],/query/);
  assert.equal(corrected.frames.filter(r=>r.type==='tool').length,2);
  const {prompts,frames}=agyReplay(t,{},Array(15).fill(bad),Array(15).fill(denied));
  assert.match(prompts[1],/previous_canvases/);
  assert.equal(frames.filter(r=>r.type==='tool').length,2);
  assert.ok(prompts.length<=4);
  assert.doesNotMatch(frames.at(-1).text,/context.read/);
});
