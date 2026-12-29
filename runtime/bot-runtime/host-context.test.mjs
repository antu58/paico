import test from 'node:test';
import assert from 'node:assert/strict';
import {Readable} from 'node:stream';
import {boundedLines, readStartup, echoMeter, tokens, fitHistory, keepSource} from './host-context.mjs';

test('startup joins exactly one UTF-8 body and stops at the next frame',async()=>{
  const data={turn:{history:['头','🙂'.repeat(200000),'尾']}};
  const json=JSON.stringify(data), total=Buffer.byteLength(json);
  const split=json.indexOf('🙂')+200000;
  const a={offset:0,total,text:json.slice(0,split)},b={offset:Buffer.byteLength(a.text),total,text:json.slice(split)};
  const read=(...frames)=>readStartup(async()=>frames.shift());
  assert.deepEqual(await read(a,b,{}),data);
  for(const parts of [[a],[b,a],[a,a,b],[a,{...b,offset:b.offset+1}],[a,{...b,total:total+1}],[{...a,total:9<<20}],[{...a,text:''}]]){
    await assert.rejects(read(...parts));
  }
  const lines=boundedLines(Readable.from([Buffer.from('abc'),Buffer.from('def'),Buffer.from('ghi')]),()=>5);
  await assert.rejects(lines.next());
});

test('only exact sent text and images in bounded known events are credited',()=>{
  const prompt='甲"\\'.repeat(100000), images=[{type:'image',mimeType:'image/png',data:'a'.repeat(700000)}];
  const message={role:'user',content:[{type:'text',text:prompt},...images]};
  const meter=echoMeter('pi-agent',prompt,images);
  const charge=(m,row)=>m.charge(JSON.stringify(row),row);
  for(const type of ['message_start','message_end'])charge(meter,{type,message});
  charge(meter,{type:'agent_end',messages:[message]});
  assert.throws(()=>charge(meter,{type:'message_end',message}));
  const system={role:'system',content:'policy'},last={type:'agent_end',messages:[system,message,{role:'assistant',content:'ok'}]};
  const withSystem=echoMeter('pi-agent',prompt,images);
  charge(withSystem,last);
  assert.throws(()=>charge(withSystem,last));
  assert.throws(()=>charge(echoMeter('pi-agent',prompt,images),{...last,messages:[{role:'assistant'},message]}));
  for(const row of [{type:'unexpected',message},{type:'message_start',message:{...message,content:[...message.content,{type:'toolCall'}]}},
    {type:'message_start',message:{...message,content:[message.content[0],{...images[0],data:images[0].data+'!'}]}},
    {type:'message_start',message:{...message,role:'assistant'}},{type:'message_start',message,junk:'z'.repeat(530000)}]){
    assert.throws(()=>charge(echoMeter('pi-agent',prompt,images),row));
  }
  const usr={role:'user',content:prompt};
  const claude=echoMeter('claude',prompt,[]);
  charge(claude,{type:'user',message:usr});
  assert.throws(()=>charge(claude,{type:'user',message:usr}));
  assert.throws(()=>charge(echoMeter('gemini',prompt,[]),{type:'message',role:'user',content:prompt+'!'}));
});

test('frame limit resets without reopening a used prompt or image allowance',()=>{
  const prompt='p'.repeat(2048),images=[{type:'image',mimeType:'image/png',data:'x'.repeat(1024)}];
  const meter=echoMeter('pi-agent',prompt,images,256);
  const charge=row=>meter.charge(JSON.stringify(row),row);
  const echo={type:'message_start',message:{role:'user',content:images}};
  for(let i=0;i<16;i++)charge({type:'progress',text:'a'.repeat(160)});
  charge(echo);
  assert.throws(()=>charge(echo));
  assert.throws(()=>charge({...echo,type:'message_end',junk:'a'.repeat(300)}));
  const codex=echoMeter('codex',prompt,[],256,'thread','turn');
  const row={method:'item/started',params:{threadId:'thread',turnId:'other',item:{type:'userMessage',content:[{type:'text',text:prompt}]}}};
  assert.throws(()=>codex.charge(JSON.stringify(row),row));
  row.params.turnId='turn';
  codex.charge(JSON.stringify(row),row);
  assert.throws(()=>codex.charge(JSON.stringify(row),row));
});

test('estimate is in tokens and only old, re-readable successful evidence shrinks',()=>{
  assert.equal(tokens('汉'.repeat(5000)),5000);
  assert.equal(tokens('abc'.repeat(5000)),5000);
  const result=()=>({ok:true,result:{message_id:'m',session_id:'s',content:'不能发布。'+'甲'.repeat(3800)}});
  const rows=[result(),result(),result(),{ok:false,code:'no',result:result().result},result()];
  for(const [i,r] of rows.entries())keepSource(r,['topics.read','context.read','cards.send','context.read','context.read'][i],{session_id:'s',message_id:'m',offset:20});
  const make=()=>JSON.stringify(rows), original=make();
  assert.equal(fitHistory(make,rows,40000),original);
  const shrunk=JSON.parse(fitHistory(make,rows,13000));
  assert.ok(JSON.stringify(shrunk[0]).includes('不能发布。'));
  assert.deepEqual(shrunk[0].source,{action:'topics.read',session_id:'s',message_id:'m',offset:20});
  assert.ok(shrunk[1].source);
  assert.equal(shrunk[2].result.content,rows[4].result.content);
  assert.equal(shrunk[3].code,'no');
  assert.equal(shrunk[4].result.content,result().result.content);
  assert.throws(()=>fitHistory(make,rows,20),/CLI_INPUT_TOO_LARGE/);
});
