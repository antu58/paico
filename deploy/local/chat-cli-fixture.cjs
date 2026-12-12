#!/usr/bin/env node
// Deterministic Codex stand-in for an isolated local stack. No provider or network login.
const {mkdirSync, readFileSync, appendFileSync} = require('node:fs');
const {join} = require('node:path');
const {randomUUID} = require('node:crypto');
const {setTimeout: sleep} = require('node:timers/promises');
const args = process.argv.slice(2);
const emit = event => console.log(JSON.stringify(event));

async function dispatch() {
  const address = args.find(arg => arg.startsWith('mcp_servers.skiff.url='));
  const url = JSON.parse(address.slice(address.indexOf('=') + 1));
  if (!/^http:\/\/127\.0\.0\.1:\d+\/mcp$/.test(url)) throw Error('Expected local MCP');
  const response = await fetch(url, {method: 'POST', redirect: 'error', headers: {
    Authorization: 'Bearer ' + process.env.SKIFF_MCP_TOKEN,
    'Content-Type': 'application/json', Accept: 'application/json, text/event-stream',
  }, body: JSON.stringify({jsonrpc:'2.0', id:1, method:'tools/call', params:{name:'device_tasks', arguments:{
    action:'dispatch', task:'SKIFF_QUEUE_BACKGROUND_TASK', node_id:'queue-test-device', engine:'codex',
  }}})});
  const reply = await response.json();
  if (!response.ok || reply.error || reply.result?.isError) throw Error('Fixture dispatch failed');
  return 'Background task dispatched.';
}

async function run() {
  if (args.includes('--version')) return console.log('codex-cli 0.117.0');
  if (args[0] !== 'exec' || !args.includes('--json')) throw Error('Only fixture exec is supported');
  const ref = args[1] === 'resume' ? args[2] : randomUUID();
  if (!/^[a-f0-9-]{36}$/.test(ref)) throw Error('Invalid session');
  const folder = join(process.env.HOME, '.codex', 'sessions');
  const file = join(folder, ref + '.jsonl');
  mkdirSync(folder, {recursive:true});
  const last = args.at(-1);
  emit({type:'thread.started',thread_id:ref});
  if (last.includes('test model failure')) throw Error('Test failure');
  let text;
  if (last.includes('SKIFF_QUEUE_TEST_DISPATCH')) text = await dispatch();
  else if (/SKIFF_QUEUE_LONG_(ALPHA|BRAVO)/.test(last)) {
    const word = last.includes('SKIFF_QUEUE_LONG_ALPHA') ? 'Alpha' : 'Bravo';
    text = `**${word} partial reply** `;
    emit({type:'item.updated',item:{type:'agent_message',text}});
    await sleep(120000);
    text += ' completed.';
  } else if (last.includes('SKIFF_QUEUE_SHORT')) text = 'Short reply completed.';
  else if (last.includes('ATTACHMENT_FOLLOWUP')) {
    if (!readFileSync(file, 'utf8').includes('multimodal-first-ok')) throw Error('Missing prior turn');
    text = 'multimodal-followup-ok';
  } else if (last.includes('Image attachment:')) {
    const image = last.match(/Image attachment: (attachments\/[a-z0-9.-]+)/)?.[1];
    if (!image || !readFileSync(image).length) throw Error('Missing image');
    text = last.includes('ATTACHMENT_FIRST') && last.includes('attachment-document-marker') ? 'multimodal-first-ok' : 'multimodal-image-ok';
  } else if (last.includes('attachment-document-marker')) text = 'attachment-document-ok';
  else {
    await sleep(1300);
    text = '普通聊天测试回复：' + (last.includes("普通聊天第一条") ? "普通聊天第一条" : last.includes("x".repeat(1024)) ? "x".repeat(1024) : "OK");
  }
  appendFileSync(file, JSON.stringify({text}) + '\n', {mode:0o600});
  emit({type:'item.completed',item:{type:'agent_message',text}});
  emit({type:'turn.completed'});
}
run().catch(() => {emit({type:'turn.failed'}); process.exitCode=1;});
