import { pathStart, providerKeyPrefix } from "./cloud-agents.mjs";

const dottedCredential=new RegExp("eyJ|"+providerKeyPrefix.source);

// Opaque, unlabelled credentials have no distinctive first byte. Keep just
// the unfinished ASCII word, not the surrounding CJK sentence or Markdown.
// Scan backwards: an unanchored /[...]+$/ can be quadratic on long inputs.
function wordStart(text,end){
  let start=end;
  while(start&&/[A-Za-z0-9_+./-]/.test(text[start-1]))start--;
  // A dot ends an ordinary word, but not a JWT or dotted provider key.
  const word=text.slice(start,end);
  const marker=word.search(dottedCredential);
  return start+word.lastIndexOf(".",marker<0?word.length:marker)+1;
}

function safeBoundary(text,literals){
  let cut=text.length;
  if(/[\uD800-\uDBFF]/.test(text[cut-1]))cut--;
  // Hold the entire candidate: brackets may enclose a managed path segment.
  let start=cut;
  while(start&&!/[\n\r\x60"'<>,;，。、；：（）【】“”‘’！？《》]/.test(text[start-1]))start--;
  const tail=text.slice(start,cut);
  const path=pathStart.exec(tail);
  if(path)cut=start+path.index+path[1].length;
  else if(/(?:^|[^a-z])(?:[a-z]|file):\/{0,2}$/i.test(tail))cut=start+tail.lastIndexOf(":");
  let moved;
  do{
    cut=wordStart(text,cut);
    // Until the authority closes, even Unicode or punctuation may be part
    // of user:password. Do not release any of it before the final '@'.
    const scheme=text.lastIndexOf("://",cut-1);
    if(scheme>=0&&scheme+1<cut&&!/[/\s"<>?#]/.test(text.slice(scheme+3,cut)))cut=scheme+1;
    // PEM headers can span spaces. Once complete the final redactor also
    // masks a block that does not yet have an END line.
    const pem=text.lastIndexOf("-----BEGIN",cut);
    if(pem>=0&&pem<cut&&!/-----BEGIN [^-]*-----/.test(text.slice(pem,cut)))cut=pem;
    // A configured literal may itself contain whitespace. If moving the
    // cut intersects another candidate, guard the new prefix as well.
    moved=false;
    for(const item of literals){
      if(typeof item!=="string"||!cut)continue;
      const literal=item.replaceAll("\0","");
      if(!literal)continue;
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

function maskOpaqueToken(token){
  const counts=new Map();
  for(const c of token)counts.set(c,(counts.get(c)||0)+1);
  let entropy=0;
  for(const count of counts.values()){
    const p=count/token.length;
    entropy-=p*Math.log2(p);
  }
  // UUIDs, URLs and engineering paths are often long but structured. Check
  // their components separately unless the whole looks like encoded data.
  const encoded=/[+=]/.test(token)||entropy>=4.5||entropy>=4.2&&/[a-z][A-Z]/.test(token);
  if(/[_/-]/.test(token)&&!encoded)return token.replace(/[A-Za-z0-9]{24,}/g,maskOpaqueToken);
  const threshold=/^[0-9a-f]+$/i.test(token)?3.4:4;
  return entropy>=threshold?"[redacted]":token;
}

// Apply the same extra check to projected and committed chat text only.
// Protocol IDs, CLI session references and model catalogs are not replies.
export function redactReply(value,clean){
  return clean(value).replace(/[A-Za-z0-9_+/-]{24,}={0,2}/g,maskOpaqueToken);
}

// The source can send cumulative assistant messages (CLI) or fine-grained
// delta/snapshot frames (CLI). Only the redacted projection leaves this layer;
// when the provider replaces a message or the redactor changes the prefix,
// a snapshot replaces the temporary bubble instead of concatenating it.
export function redactedTextProjection(write,clean,literals=()=>[]){
  let raw="",visible="",timer;
  const update=(text,final=false)=>{
    clearTimeout(timer);timer=undefined;
    // Match the redactor's normalization before checking partial literals.
    raw=text.replaceAll("\0","");
    const next=redactReply(final?raw:raw.slice(0,safeBoundary(raw,literals())),clean);
    if(next===visible||!final&&!next)return;
    if(next.startsWith(visible))write({type:"delta",delta:next.slice(visible.length)});
    else write({type:"snapshot",text:next});
    visible=next;
  };
  // CLI may emit many tiny events in one read. Coalesce the redaction
  // work before sending it to Go's independent 60ms broadcast batcher.
  const consume=frame=>{
    raw=frame.type==="snapshot"?frame.text:raw+frame.delta;
    if(timer===undefined)timer=setTimeout(()=>update(raw),25);
  };
  return {update,consume};
}

// Start streaming lazily only on the first real delta. Ending before that
// preserves the original JSON contract (including runtime retry cache hits).
// Backpressure on the internal HTTP response never blocks CLI generation.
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
