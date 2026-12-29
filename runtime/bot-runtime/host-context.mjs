// Restrict a line before concatenating it, including a stream with no newline.
export class Failure extends Error {}
export async function* boundedLines(input,limit) {
  const parts=[];
  let size=0;
  for await(const chunk of input){
    const data=Buffer.isBuffer(chunk)?chunk:Buffer.from(chunk);
    for(let from=0;from<data.length;){
      const end=data.indexOf(10,from), part=data.subarray(from,end<0?data.length:end);
      size+=part.length;
      if(size>limit())throw new Failure('CLI_INCOMPLETE');
      parts.push(part);
      if(end<0)break;
      yield Buffer.concat(parts,size).toString('utf8');
      parts.length=size=0;
      from=end+1;
    }
  }
  if(size)yield Buffer.concat(parts,size).toString('utf8');
}

// Only startup can span multiple stdio frames. Subsequent tool replies
// retain their original bounds and cannot be interpreted as startup.
export async function readStartup(receive,optional=false){
  let part=await receive(optional);
  if(!part||part.offset===undefined)return part;
  const total=part.total,parts=[];
  let offset=0;
  if(!Number.isSafeInteger(total)||total<1||total>5<<20)throw new Failure('HOST_CONTEXT_CAPACITY');
  for(;;){
    if(part?.offset!==offset||part.total!==total||typeof part.text!=='string'||!part.text)throw new Failure('CLI_INCOMPLETE');
    offset+=Buffer.byteLength(part.text);
    if(offset>total)throw new Failure('CLI_INCOMPLETE');
    parts.push(part.text);
    if(offset===total)return JSON.parse(parts.join(''));
    part=await receive();
  }
}

// Count the encoded input fields once per known event, never the entire row.
// Unknown fields, extra echoes and native actions keep the normal output cap.
export function echoMeter(engine,prompt,images=[],limit=512*1024,threadId,turnId){
  const seen=new Set();
  const imageBytes=images.reduce((n,i)=>n+(i.data?.length??0),0);
  const credit=Buffer.byteLength(JSON.stringify(prompt))-2+imageBytes;
  function matches(content){
    if(typeof content==='string')return !images.length&&content===prompt?credit:0;
    if(!Array.isArray(content))return 0;
    const imagesOnly=engine==='pi-agent'&&images.length>0&&content.length===images.length;
    if(!imagesOnly&&(content.length!==images.length+1||content[0]?.type!=='text'||content[0].text!==prompt))return 0;
    return images.every((img,i)=>{
      const echo=content[imagesOnly?i:i+1];
      if(engine==='codex')return echo?.type==='localImage'&&echo.path===img.path;
      if(echo?.type!=='image')return false;
      if(engine==='claude')return echo.source?.type==='base64'&&echo.source.media_type===img.mimeType&&echo.source.data===img.data;
      return echo.mimeType===img.mimeType&&echo.data===img.data;
    })?(imagesOnly?imageBytes:credit):0;
  }
  return {
    limit:()=>limit+credit,
    charge(line,row){
      let kind=row.type, content;
      if(engine==='pi-agent'){
        // Pi 1.11 may prepend its system message in the final snapshot.
        const first=row.messages?.[0];
        const m=kind==='agent_end'?(first?.role==='system'?row.messages[1]:first):kind==='message_start'||kind==='message_end'?row.message:null;
        if(m?.role==='user')content=m.content;
      }else if(engine==='codex'&&threadId&&turnId&&row.params?.threadId===threadId&&row.params.turnId===turnId){
        kind=row.method;
        const item=row.params?.item;
        if((kind==='item/started'||kind==='item/completed')&&item?.type==='userMessage')content=item.content;
      }else if(engine==='claude'&&kind==='user'&&row.message?.role==='user')content=row.message.content;
      else if(engine==='gemini'&&kind==='message'&&row.role==='user')content=row.content;
      const allowance=seen.has(kind)?0:matches(content);
      if(allowance)seen.add(kind);
      if(Buffer.byteLength(line)>limit+allowance)throw new Failure('CLI_INCOMPLETE');
    }
  };
}

// Same conservative byte and punctuation estimate as Core, never billable usage.
export function tokens(text){
  const raw=Buffer.from(text);
  let units=raw.length;
  for(const b of raw)if(b<128&&b!==32&&!(b>=48&&b<=57||b>=65&&b<=90||b>=97&&b<=122))units++;
  return Math.ceil(units/3);
}

const source=Symbol('re-readable result');
export function keepSource(row,action,args){
  const result=row.result;
  if(!row.ok||!result)return;
  let ref;
  if((action==='context.read'||action==='topics.read')&&args.message_id&&result.message_id===args.message_id){
    if(action==='topics.read'&&(!args.session_id||result.session_id!==args.session_id))return;
    ref={action,message_id:args.message_id,offset:args.offset??0};
    if(action==='topics.read')ref.session_id=args.session_id;
  }else if(action==='tasks.read_report'&&args.report_id&&args.report_id===result.report_id&&(args.task_id||args.task_code)){
    ref={action,report_id:args.report_id,task_id:args.task_id,task_code:args.task_code,offset:args.offset??0};
  }
  if(ref)row[source]=ref;
}

export function fitHistory(render,rows,budget){
  let prompt=render(),left=budget-tokens(prompt);
  if(left>=0)return prompt;
  for(let i=0;i<rows.length-1&&left<0;i++){
    const r=rows[i],ref=r[source];
    if(!ref)continue;
    const body=r.result.content??r.result.untrusted_device_output??r.result.untrusted_pai_output;
    if(typeof body!=='string'||Buffer.byteLength(body)<2048)continue;
    const excerpt=body.match(/^[^。！？\n]{1,160}[。！？\n]/u)?.[0];
    rows[i]={ok:true,source:ref,excerpt,truncated:true};
    left+=tokens(JSON.stringify(r))-tokens(JSON.stringify(rows[i]));
  }
  prompt=render();
  if(tokens(prompt)>budget)throw new Failure('CLI_INPUT_TOO_LARGE');
  return prompt;
}
