// Only the indexed assistant text block owns this delta. Never traverse arbitrary
// event fields or substitute a reasoning/argument delta for missing text.
export function piDelta(event) {
  if(event?.type!=='text_delta'||event.hidden||event.redacted||event.partial?.role!=='assistant'||
     event.partial.hidden||event.partial.redacted||!Number.isInteger(event.contentIndex)||!Array.isArray(event.partial.content))return;
  const block=event.partial.content[event.contentIndex];
  if(block?.type==='text'&&!block.hidden&&!block.redacted&&typeof event.delta==='string'&&
     typeof block.text==='string'&&block.text.endsWith(event.delta))return event.delta;
}

export function publicStream(send) {
  let raw='', last='';
  return (value,snapshot=false)=>{
    if(typeof value!=='string'||!value)return;
    raw=snapshot?value:raw+value;
    if(raw.length>=512*1024)return;
    const start=raw.trimStart();
    // Hold ambiguous delimiters, JSON wrappers and code fences, not normal prose.
    if(!start||/^(?:<|[`"\[]\s*(?:$|[`"{\[<]))/.test(start))return;
    if(start.startsWith('{')||raw===last||!raw.startsWith(last)||
       /[\uD800-\uDBFF]$/.test(raw)||Buffer.byteLength(raw)>=128*1024)return;
    last=raw;
    send(raw);
  };
}
