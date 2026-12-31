import test from 'node:test';
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';

const adapter=fileURLToPath(new URL('host.mjs',import.meta.url));
for(const engine of ['pi-agent','codex','claude','gemini','agy']){
  test('Host usage across tools: '+engine,t=>{
    const cwd=mkdtempSync(join(tmpdir(),'host-count-'));
    t.after(()=>rmSync(cwd,{recursive:true,force:true}));
    const executable=join(cwd,'agent');
    writeFileSync(executable,`#!${process.execPath}
const input=require('fs').readFileSync(0,'utf8').trim();
const agy='${engine}'==='agy';
const prompt=agy?JSON.parse(input).message.content:input;
const {results,history}=JSON.parse(prompt.split('\\n').at(-1));
if(agy&&(JSON.parse(input).event!=='user'||history[0].content!=='prior'||process.argv.some(a=>a.includes('prior'))||
   !process.argv.includes('--input-format=stream-json')||!process.argv.includes('stream-json')||process.argv.includes('--dangerously-skip-permissions')))process.exit(2);
const text=results.length?'ok':JSON.stringify({tool:'tasks.list',args:{}});
const send=row=>console.log(JSON.stringify(row));
switch('${engine}'){
  case 'agy':
    send({event:'step_update',step_type:'CORTEX_STEP_TYPE_AGENT_RESPONSE',step_update:{text_delta:text}});
    send({event:'result',result:{status:'SUCCESS',response:text,usage:{promptTokenCount:10,cachedContentTokenCount:3,candidatesTokenCount:2,totalTokenCount:14}}});
    break;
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
