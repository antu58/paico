// Project only user-visible assistant text from Pi's real JSONL RPC events.
// Thinking, tool arguments and internal events never cross this boundary.
export function assistantTextStream(write) {
  let started=false, textBlocks=0;
  return event=>{
    if(event.type==="message_start"&&event.message?.role==="assistant"){
      if(started&&textBlocks)write({type:"snapshot",text:""});
      started=true;textBlocks=0;
      return;
    }
    if(event.type!=="message_update")return;
    const update=event.assistantMessageEvent;
    if(update?.type==="text_start"){
      // The final Pi reply joins multiple text content blocks with LF.
      if(textBlocks++)write({type:"delta",delta:"\n"});
    }else if(update?.type==="text_delta"&&typeof update.delta==="string"&&update.delta){
      write({type:"delta",delta:update.delta});
    }
  };
}

// A credential or URL can straddle native token/event boundaries. Release
// only complete lexical tokens (CJK text can advance character-by-character)
// and hold any boundary that intersects a known secret/path. Re-run the
// same final redactor over that prefix; never publish raw provider chunks.
function safeBoundary(text,literals){
  let cut=text.length;
  const tail=text.match(/\S*$/u)?.[0]||"";
  if(tail&&!/^[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\u3000-\u303f\uff00-\uffef]+$/u.test(tail))cut-=tail.length;
  // An unfinished PEM header may span multiple whitespace-delimited tokens.
  const pem=text.lastIndexOf("-----BEGIN",cut);
  if(pem>=0&&!/-----BEGIN [^-]*PRIVATE KEY-----/.test(text.slice(pem,cut)))cut=pem;
  // A configured literal may itself contain whitespace. Do not cut inside
  // even a complete match, or the redactor would see just half the value.
  let moved;
  do{
    moved=false;
    for(const literal of literals){
      if(typeof literal!=="string"||!literal||!cut)continue;
      const earliest=Math.max(0,cut-literal.length+1);
      for(let start=text.lastIndexOf(literal[0],cut-1);start>=earliest;start=start>0?text.lastIndexOf(literal[0],start-1):-1){
        const available=text.slice(start,Math.min(text.length,start+literal.length));
        if(start+literal.length>cut&&literal.startsWith(available)){
          cut=start;moved=true;break;
        }
      }
    }
  }while(moved);
  return cut;
}

// The source can send cumulative assistant messages (CLI) or fine-grained
// delta/snapshot frames (Pi). Only the redacted projection leaves this layer;
// when the provider replaces a message or the redactor changes the prefix,
// a snapshot replaces the temporary bubble instead of concatenating it.
export function redactedTextProjection(write,clean,literals=()=>[]){
  let raw="",visible="",timer;
  const update=(text,final=false)=>{
    clearTimeout(timer);timer=undefined;
    raw=text;
    const next=clean(final?raw:raw.slice(0,safeBoundary(raw,literals())));
    if(next===visible)return;
    if(next.startsWith(visible))write({type:"delta",delta:next.slice(visible.length)});
    else write({type:"snapshot",text:next});
    visible=next;
  };
  // Pi may emit many tiny RPC events in one read. Coalesce the redaction
  // work before sending it to Go's independent 60ms broadcast batcher.
  const consume=frame=>{
    raw=frame.type==="snapshot"?frame.text:raw+frame.delta;
    if(timer===undefined)timer=setTimeout(()=>update(raw),25);
  };
  return {update,consume};
}

// Start streaming lazily only on the first real delta. Ending before that
// preserves the original JSON contract (including runtime retry cache hits).
// Backpressure on the internal HTTP response never blocks Pi generation.
export function chatStreamResponse(res) {
  let stopped=false;
  return frame=>{
    if(stopped||res.destroyed||res.writableEnded)return;
    if(res.writableLength>512*1024){stopped=true;return}
    if(!res.headersSent){
      res.writeHead(200,{"Content-Type":"application/x-ndjson","Cache-Control":"no-store","X-Accel-Buffering":"no"});
    }
    res.write(JSON.stringify(frame)+"\n");
  };
}
