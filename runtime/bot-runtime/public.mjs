// Only the indexed assistant text block owns this delta. Never traverse arbitrary
// event fields or substitute a reasoning/argument delta for missing text.
export function piDelta(event) {
  if(event?.type!=='text_delta'||event.hidden||event.redacted||event.partial?.role!=='assistant'||
     event.partial.hidden||event.partial.redacted||!Number.isInteger(event.contentIndex)||!Array.isArray(event.partial.content))return;
  const block=event.partial.content[event.contentIndex];
  if(block?.type==='text'&&!block.hidden&&!block.redacted&&typeof event.delta==='string'&&
     typeof block.text==='string'&&block.text.endsWith(event.delta))return event.delta;
}

export const maxAnswer=128<<10;

export function publicStream(send) {
  let raw='', last='', step;
  return (value,snapshot=false)=>{
    if(typeof value!=='string'||!value)return;
    if(!snapshot&&raw.length>=512*1024)return;
    raw=snapshot?value:raw+value;
    if(raw.length>=512*1024)return;
    const start=raw.trimStart();
    // Hold ambiguous delimiters, JSON wrappers and code fences, not normal prose.
    if(!start||/^(?:<|[`"\[]\s*(?:$|[`"{\[<]))/.test(start))return;
    const action=start.startsWith('{');
    let body=raw, tool;
    if(action){
      // Complete only a top-level open string. Nested args cannot close with
      // this suffix. Never guess unescaped text from malformed JSON.
      let call;
      for(const suffix of ['', '"}', '}']){
        try{call=JSON.parse(start+suffix);break}catch{}
      }
      if(typeof call?.tool!=='string'||!call.tool||
         call.args!==undefined&&(!call.args||typeof call.args!=='object'||Array.isArray(call.args))||
         Object.keys(call).some(k=>!['tool','args','user_message'].includes(k))||
         typeof call.user_message!=='string')return;
      tool=call.tool==='use_action'?call.args?.action:call.tool;
      if(typeof tool!=='string'||!tool||tool==='secrets.save'||tool==='save_secret')return;
      body=call.user_message;
    }
    if(!body.trim()||body===last||!body.startsWith(last)||step!==undefined&&step!==action||
       /[\uD800-\uDBFF]$/.test(body)||Buffer.byteLength(body)>=maxAnswer)return;
    last=body;
    step=action;
    send(body,action,tool);
  };
}
