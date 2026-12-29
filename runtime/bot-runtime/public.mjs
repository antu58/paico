import {hash} from 'node:crypto';

export const visible=item=>!item.hidden&&!item.redacted&&(!item.phase||item.phase==='final_answer');
export const maxAnswer=128<<10;
const fingerprint=text=>hash('sha256',text,'buffer').readBigUInt64LE();

// One inference only. A private item stays private across snapshots.
// A private delta in a public item may be omitted by a clean final answer.
export class PublicReply {
  #hidden=new Set();
  #masked=new Map();

  constructor(send){
    let checked=0;
    this.progress=send?publicStream((text,action,tool)=>{
      if(!this.allows(text,checked))return;
      checked=text.length;
      send(text,action,tool);
    }):()=>{};
  }

  item(id,...frames){
    // A CLI id can itself occupy most of a frame. Keep only its fingerprint.
    const key=typeof id==='string'?fingerprint(id):id;
    if(!frames.every(visible))this.#hidden.add(key);
    return !this.#hidden.has(key);
  }

  omit(text){
    if(typeof text!=='string'||!text||text.length>=maxAnswer)return;
    // Group candidates by length and endpoints. A match needs the full
    // fragment's fingerprint, even when a snapshot wraps it in other text.
    const length=text.length,first=text[0],last=text.at(-1);
    const key=first+length+last;
    if(!this.#masked.has(key))this.#masked.set(key,{first,last,length,ids:new Set()});
    this.#masked.get(key).ids.add(fingerprint(text));
  }

  delta(text,show){
    if(show)this.progress(text);
    else this.omit(text);
  }

  // Only an indexed assistant text block owns a Pi delta.
  piDelta(event){
    const {type,partial,contentIndex,delta}=event;
    if(type!=='text_delta'||partial?.role!=='assistant'||
       !Number.isInteger(contentIndex)||!Array.isArray(partial.content))return;
    const block=partial.content[contentIndex];
    if(block?.type!=='text'||typeof delta!=='string'||
       typeof block.text!=='string'||!block.text.endsWith(delta))return;
    this.delta(delta,visible(event)&&visible(partial)&&visible(block));
  }

  allows(text,checked=0){
    for(const {first,last,length,ids} of this.#masked.values()){
      if(length>text.length)continue;
      // Public progress only grows. Retain the overlap with the previous update.
      const from=Math.max(0,checked-length+1);
      for(let i=text.indexOf(first,from);i>=0&&i+length<=text.length;i=text.indexOf(first,i+1)){
        if(text[i+length-1]===last&&ids.has(fingerprint(text.slice(i,i+length))))return false;
      }
    }
    return true;
  }
}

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
