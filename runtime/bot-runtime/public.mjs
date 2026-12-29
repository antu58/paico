import {hash} from 'node:crypto';

export const maxAnswer=128<<10;
export const visible=(...frames)=>frames.every(f=>!f?.hidden&&!f?.redacted&&(!f?.phase||f.phase==='final_answer'));
// A CLI id can itself occupy most of a frame.
const key=id=>typeof id==='string'?hash('sha256',id,'buffer').readBigUInt64LE():id;

// A window edge can cut through a word. Ignore a match confined to
// part of that word, including any separators on the outside.
function edgeReplay(head,tail,text){
  return head.startsWith(text)&&!(/^\P{ID_Continue}*\p{ID_Continue}+$/u.test(text)&&
                                   /^\p{ID_Continue}/u.test(head.slice(text.length)))||
         tail.endsWith(text)&&!(/^\p{ID_Continue}+\P{ID_Continue}*$/u.test(text)&&
                                 /\p{ID_Continue}$/u.test(tail.slice(0,-text.length)));
}

// Flat replacements have no block ids. Compare a whole omitted passage,
// never a wire fragment or an arbitrary substring of the private text.
class Omissions {
  // UTF-16 preserves split surrogate pairs. Keep both ends of a long
  // passage and compact once per answer window, independent of chunking.
  buffer=Buffer.allocUnsafe(6*maxAnswer);
  used=0;
  spans=[];
  slot=0;
  saved=0;

  append(text){
    for(let i=0;i<text.length;){
      if(this.used===this.buffer.length){
        this.buffer.copyWithin(2*maxAnswer,4*maxAnswer);
        this.used=4*maxAnswer;
      }
      const bytes=this.buffer.write(text.slice(i),this.used,'utf16le');
      this.used+=bytes;
      i+=bytes/2;
    }
  }

  seal(){
    if(!this.used)return;
    const size=2*maxAnswer;
    const head=this.buffer.toString('utf16le',0,Math.min(this.used,size));
    const tail=this.used>size?this.buffer.toString('utf16le',this.used-size,this.used):undefined;
    // Outer separators can be absent in a replacement or shared with prose.
    const body=!tail&&head.match(/[^\s\p{P}](?:.*[^\s\p{P}])?/su)?.[0];
    // Keep the first answer window of passages, then reuse the last slot.
    this.spans[this.slot]={head,tail,body};
    if(this.saved<maxAnswer){
      this.slot++;
      this.saved+=head.length;
    }
    this.used=0;
  }

  allows(text){
    this.seal();
    return !this.spans.some(({head,tail,body})=>tail?edgeReplay(head,tail,text):
      head===text||body&&text.includes(body));
  }
}

// A block belongs to exactly one message. Compact updates carry only
// its index. Full snapshots can also mark other blocks private.
export class TextBlocks {
  #hidden=new Set();

  show(i,...frames){
    if(!visible(...frames))this.#hidden.add(i);
    return !this.#hidden.has(i);
  }

  update(event,message){
    const partial=event?.partial;
    if(!visible(message,partial))this.hidden=true;
    if(this.hidden)return;
    for(const row of [message,partial]){
      if(Array.isArray(row?.content))row.content.forEach((b,i)=>this.show(i,b));
    }
    const i=event?.contentIndex;
    if(!Number.isInteger(i)||i<0)return;
    const show=this.show(i,event);
    if(event.type==='text_start')this.current=i;
    else if(event.type==='text_end'&&i===this.current)this.current=undefined;
    else if(event.type==='text_delta'&&show&&typeof event.delta==='string'){
      const b=partial?.content?.[i];
      if(message||partial){
        if(partial?.role!=='assistant'||b?.type!=='text'||typeof b.text!=='string'||!b.text.endsWith(event.delta))return;
      }else if(i!==this.current)return;
      return event.delta;
    }
  }

  text(message,separator=''){
    if(this.hidden||!visible(message))return '';
    return message.content.filter((b,i)=>b.type==='text'&&typeof b.text==='string'&&this.show(i,b))
      .map(b=>b.text).join(separator);
  }
}

// Each inference has one public answer. Only private identities survive
// the end of a message, so a late event cannot borrow the next item's id.
export class PublicReply {
  #hidden=new Set();
  #omissions;
  constructor(send,invalid){
    this.send=send;
    this.invalid=invalid;
    this.#clear();
  }

  #clear(){
    this.active=this.#omissions=undefined;
    this.blocks=new TextBlocks();
    this.progress=publicStream(this.send&&((text,action,tool)=>{
      if(this.allows(text))this.send(text,action,tool);
    }));
  }

  item(id,show,phase){
    const start=phase==='start';
    if(start||phase==='update'&&this.owner===undefined)this.owner=id??Symbol();
    id??=this.owner;
    // An anonymous start can acquire an id on its first full snapshot.
    if(typeof this.owner==='symbol'&&this.owner!==id){
      if(this.active===this.owner)this.active=id;
      if(this.#hidden.delete(this.owner))show=false;
      this.owner=id;
    }
    if(phase==='end'&&id===this.owner)this.owner=undefined;
    const k=key(id);
    if(!show)this.#hidden.add(k);
    if(this.#hidden.has(k)){
      if(this.active===id)this.#clear();
      return false;
    }
    if(this.answer!==undefined||start&&this.active!==undefined)throw this.invalid('duplicate_item');
    if(this.active!==undefined&&this.active!==id)throw this.invalid('item_mismatch');
    this.active=id;
    return true;
  }

  delta(text,show){
    if(typeof text!=='string'||!text)return;
    if(!show)return (this.#omissions??=new Omissions()).append(text);
    this.#omissions?.seal();
    this.progress(text);
  }

  allows(text){
    return !this.#omissions||this.#omissions.allows(text);
  }

  complete(text){
    if(!this.allows(text)){
      this.item(this.active,false);
      return;
    }
    this.active=undefined;
    this.answer=text;
    return text;
  }
}

export function publicStream(send) {
  let raw='', last='', step;
  return (value,snapshot=false)=>{
    if(typeof value!=='string'||!value)return raw;
    if(!snapshot&&raw.length>=512*1024)return;
    raw=snapshot?value:raw+value;
    if(send&&raw.length<512*1024)emit();
    return raw;
  };
  function emit(){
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
  }
}
