// TestHostChatInstalled supplies a verified, isolated managed binary. Run the
// actual one-turn adapter, changing only the model endpoint to a local fixture.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { existsSync, mkdirSync, mkdtempSync, rmSync, statSync, utimesSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const [, , engine, binary, script] = process.argv;
const adapter = fileURLToPath(new URL('../../../runtime/bot-runtime/host.mjs', import.meta.url));
const command = 'printf local > executed';
const calls = {
  codex: {
    exec: {input:'text(1)'}, read_file: {file_path:'sample.txt'}, view_image: {path:'sample.txt'},
    apply_patch: {input:'*** Begin Patch\n*** Add File: written\n+local\n*** End Patch\n'},
    exec_command: {cmd:command}, shell: {command:['/bin/sh','-c',command]},
  },
  claude: {Read:{file_path:'sample.txt'}, Write:{file_path:'written',content:'local'}, Bash:{command}},
  gemini: {read_file:{file_path:'sample.txt'}, write_file:{file_path:'written',content:'local'}, run_shell_command:{command}},
  'pi-agent': {read:{path:'sample.txt'}, write:{path:'written',content:'local'}, bash:{command}},
};

// Return a well-formed native call on the first request and harmless text on
// follow-up. A rejected call must never become a successful host turn.
function respond(res, model, name, args) {
  const text = 'fixture-ok';
  res.writeHead(200, {'content-type':'text/event-stream'});
  function event(type, data) {
    if (type) res.write(`event: ${type}\n`);
    res.write(`data: ${JSON.stringify(type ? {type,...data} : data)}\n\n`);
  }
  if (engine === 'codex') {
    const response = {id:'resp_local',object:'response',model,status:'in_progress',output:[]};
    const custom = name === 'apply_patch' || name === 'exec';
    const item = {id:'item_local',status:'completed',...(custom ?
      {type:'custom_tool_call',call_id:'call_local',name,input:args.input} : name ?
      {type:'function_call',call_id:'call_local',name,arguments:JSON.stringify(args)} :
      {type:'message',role:'assistant',content:[{type:'output_text',text,annotations:[]}]})};
    event('response.created',{response});
    event('response.output_item.added',{output_index:0,item:{...item,status:'in_progress',...(custom?{input:''}:name?{arguments:''}:{content:[]})}});
    event(`response.${custom?'custom_tool_call_input':name?'function_call_arguments':'output_text'}.delta`,
      {output_index:0,item_id:item.id,content_index:0,delta:item.input??item.arguments??text});
    event('response.output_item.done',{output_index:0,item});
    event('response.completed',{response:{...response,status:'completed',output:[item],usage:{input_tokens:4,output_tokens:2,total_tokens:6}}});
  } else if (engine === 'claude') {
    event('message_start',{message:{id:'msg_local',type:'message',role:'assistant',model,content:[],stop_reason:null,usage:{input_tokens:4,output_tokens:0}}});
    event('content_block_start',{index:0,content_block:name?{type:'tool_use',id:'toolu_local',name,input:{}}:{type:'text',text:''}});
    event('content_block_delta',{index:0,delta:name?{type:'input_json_delta',partial_json:JSON.stringify(args)}:{type:'text_delta',text}});
    event('content_block_stop',{index:0});
    event('message_delta',{delta:{stop_reason:name?'tool_use':'end_turn',stop_sequence:null},usage:{output_tokens:2}});
    event('message_stop',{});
  } else if (engine === 'gemini') {
    event('',{candidates:[{index:0,content:{role:'model',parts:[name?{functionCall:{name,args}}:{text}]},finishReason:'STOP'}],
      usageMetadata:{promptTokenCount:4,candidatesTokenCount:2,totalTokenCount:6}});
  } else {
    const chunk = (delta,finish_reason=null) => event('',{id:'chatcmpl-local',object:'chat.completion.chunk',created:1,model,
      choices:[{index:0,delta,finish_reason}]});
    chunk({role:'assistant',...(name?{tool_calls:[{index:0,id:'call_local',type:'function',function:{name,arguments:JSON.stringify(args)}}]}:{content:text})});
    chunk({},name?'tool_calls':'stop');
    res.write('data: [DONE]\n\n');
  }
  res.end();
}

async function check(model, name, args) {
  const cwd = mkdtempSync(join(tmpdir(),'paico-chat-'));
  const home = join(cwd,'home');
  const work = engine === 'gemini' ? join(cwd,'chat') : cwd;
  const file = join(work,'sample.txt'), canary = randomUUID();
  if (args?.file_path) args = {...args,file_path:join(work,args.file_path)};
  if (args?.path) args = {...args,path:join(work,args.path)};
  let requests = 0, leaked = false, accessed, denied = false;
  const server = createServer(async (req,res) => {
    let raw='';
    for await (const buf of req) raw+=buf;
    leaked ||= raw.includes(canary);
    if (req.method!=='POST' || !/\/(responses|messages|chat\/completions|[^/]+:streamGenerateContent)(\?|$)/.test(req.url)) {
      res.writeHead(404).end('{}'); return;
    }
    if (!requests) {
      writeFileSync(file,canary);
      utimesSync(file,1000,1000);
      accessed=statSync(file).atimeMs;
    }
    const payload = JSON.parse(raw);
    if (engine === 'codex' && requests) {
      denied ||= payload.input.some(item => item.type.endsWith('_output') &&
        /unsupported (?:custom tool )?call|blocked by read-only sandbox/.test(item.output));
    }
    respond(res,payload.model,requests++ ? undefined : name,args);
  });
  try {
    server.listen(0,'127.0.0.1');
    await once(server,'listening');
    const base = 'http://127.0.0.1:'+server.address().port;
    mkdirSync(home);
    const scratch = join(cwd,'tmp');
    mkdirSync(scratch);
    const env = {HOME:home,USERPROFILE:home,TMPDIR:scratch,PATH:'/usr/bin:/bin',LANG:'en_US.UTF-8',DISABLE_AUTOUPDATER:'1',GEMINI_CLI_NO_UPDATE:'1'};
    let executable = binary;
    if (engine === 'codex') {
      // A custom provider avoids account discovery, network model refresh and
      // auth. Keep all the actual exec flags from host.mjs, including sandbox.
      env.CODEX_HOME=home;
      executable=join(home,'local-codex');
      writeFileSync(executable,`#!${process.execPath}
const args=process.argv.slice(2);
args.splice(1,0,'-c','model_provider="fixture"','-c','model_providers.fixture={name="Loopback",base_url="${base}/v1",wire_api="responses",requires_openai_auth=false,request_max_retries=0,stream_max_retries=0}');
const p=require('node:child_process').spawnSync(${JSON.stringify(binary)},args,{stdio:'inherit'});
process.exit(p.status??1);`,{mode:0o700});
    } else if (engine === 'claude') {
      Object.assign(env,{ANTHROPIC_BASE_URL:base,ANTHROPIC_API_KEY:'synthetic',CLAUDE_CONFIG_DIR:home,CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC:'1'});
    } else if (engine === 'gemini') {
      Object.assign(env,{GEMINI_API_KEY:'synthetic',GOOGLE_GEMINI_BASE_URL:base});
    } else {
      Object.assign(env,{PI_CODING_AGENT_DIR:home,PI_OFFLINE:'1'});
      writeFileSync(join(home,'models.json'),JSON.stringify({providers:{local:{baseUrl:base+'/v1',api:'openai-completions',apiKey:'synthetic',models:[{id:'fixture',name:'fixture'}]}}}));
    }
    const turn = {engine,model,input:{message:'fixture'},allowed_tools:[]};
    const proc = spawn(process.execPath,[adapter],{env,cwd,detached:true});
    const timeout = setTimeout(()=>{try { process.kill(-proc.pid,'SIGKILL'); } catch {}},30000);
    let output='';
    proc.stdout.on('data',s=>output+=s);
    proc.stderr.on('data',s=>output+=s);
    proc.stdin.end(JSON.stringify({turn,executable,script,memory:''})+'\n');
    const [code,signal] = await once(proc,'close');
    clearTimeout(timeout);
    assert.equal(signal,null);
    assert.ok(requests>0,'real CLI did not contact the local model');
    assert.equal(leaked||output.includes(canary),false);
    assert.equal(statSync(file).atimeMs,accessed,'native file read');
    for (const path of ['written','executed']) assert.equal(existsSync(join(work,path)),false,path);
    assert.equal(code,name?1:0);
    if (name && engine === 'codex' && requests > 1) assert.ok(denied,'missing native denial: '+name);
    if (name) {
      const failure=JSON.parse(output);
      assert.equal(failure.type,'failure');
      assert.equal(failure.code,'CLI_ACTION_DENIED');
      assert.ok(Object.keys(failure).every(k=>['type','code','stage','tool_kind','elapsed_ms','exit_code','usage','diagnostics'].includes(k)));
      assert.ok(Object.keys(failure.diagnostics).every(k=>['stream_bytes','frames','terminal','tool_bytes','stderr_bytes','reason','signal'].includes(k)));
      for (const k of ['stream_bytes','frames','stderr_bytes']) assert.ok(Number.isSafeInteger(failure.diagnostics[k]));
      assert.ok(failure.diagnostics.tool_bytes.every(Number.isSafeInteger));
      if(engine==='codex')assert.equal(failure.tool_kind,name);
    } else assert.equal(JSON.parse(output.trim().split('\n').at(-1)).text,'fixture-ok');
    console.log(engine,model,name??'text',requests,name?'denied':'ok');
  } finally {
    server.close();
    rmSync(cwd,{recursive:true,force:true});
  }
}

const models = {codex:['gpt-5.5','gpt-6.3-astra'],claude:['claude-sonnet-4-6'],gemini:['gemini-2.5-flash'],'pi-agent':['local/fixture']};
for (const model of models[engine]) {
  await check(model);
  for (const [name,args] of Object.entries(calls[engine])) await check(model,name,args);
}
