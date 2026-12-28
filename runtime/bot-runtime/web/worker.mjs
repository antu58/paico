import { fields } from "./extension.mjs";
import { publicFetch, publicURL } from "./network.mjs";

process.on("disconnect",()=>process.exit());
const mode=process.argv[2];
globalThis.fetch=(url,init)=>publicFetch(url,init,mode==="--tenant"?null:undefined,mode==="--local");
const {default:install}=await import("pi-web-access/dist/index.js");
const tools=new Map(),credentials=new Set();
install({
  on(){},registerShortcut(){},registerCommand(){},appendEntry(){},
  registerTool(tool){if(Object.hasOwn(fields,tool.name))tools.set(tool.name,tool)}
});
process.send({id:0,result:Object.entries(fields).map(([name,keys])=>{
  const {label,description,parameters}=tools.get(name);
  const properties=Object.fromEntries(keys.map(k=>[k,parameters.properties[k]]));
  return {name,label,description:name==="fetch_content"?"Read public web pages and PDFs.":description,
    parameters:{...parameters,properties,additionalProperties:false}};
})});

const interrupted=new Set(["UND_ERR_SOCKET","UND_ERR_CONNECT_TIMEOUT","ECONNRESET","ETIMEDOUT","EPIPE"]);
// pi-web-access refuses GitHub routes under same-origin redirects. Read only
// the original HTML's public post, without its clone, API or cookie paths.
async function issuePage(url,signal){
  // Only this credential-free GET is replayable. Keep both reads inside the tool deadline.
  const read=()=>readPost(url,AbortSignal.any([signal,AbortSignal.timeout(15000)]));
  try{return await read()}
  catch(err){
    signal.throwIfAborted();
    if(err.name!=="TimeoutError"&&!interrupted.has(err.cause?.code??err.code))throw err;
    return read();
  }
}

async function readPost(url,signal){
  const res=await fetch(url,{signal,redirect:"manual"});
  if(!res.ok){
    await res.body?.cancel();
    throw Error(res.status>=300&&res.status<400?"redirect":"http");
  }
  const chunks=[];
  let size=0;
  for await(const chunk of res.body){
    if((size+=chunk.length)>(4<<20))throw Error("parse");
    chunks.push(chunk);
  }
  const html=Buffer.concat(chunks).toString();
  for(const [,data] of html.matchAll(/<script\b[^>]*\btype=["']application\/ld\+json["'][^>]*>(.*?)<\/script>/gis)){
    const {url:source,headline,articleBody,datePublished,author}=JSON.parse(data);
    if(typeof source!=="string"||source.toLowerCase()!==url.toLowerCase())continue;
    if(![headline,articleBody,datePublished].every(v=>typeof v==="string"&&v.trim())||!Number.isFinite(Date.parse(datePublished)))break;
    const name=author?.name;
    const by=typeof name==="string"&&/^[a-z0-9][a-z0-9-]{0,38}$/i.test(name)&&author.url==="https://github.com/"+name?"\nAuthor: "+name:"";
    return {content:[{type:"text",text:headline+by+"\nPublished: "+datePublished+"\n"+source+"\n\n"+articleBody}]};
  }
  throw Error("parse");
}

function failure(message=""){
  if(/timed? ?out|timeout/i.test(message))return "timeout";
  if(/cross-origin redirect|^redirect$|too many redirects/i.test(message))return "redirect";
  if(/^http\b/i.test(message))return "http";
  if(interrupted.has(message)||/fetch failed|proxy|connect|network|resolve|certificate|ECONN|ENOTFOUND|EAI_AGAIN/i.test(message))return "network";
  if(/parse|failed to extract|empty content/i.test(message))return "parse";
  return "plugin";
}

process.on("message",async({id,name,args,access,model})=>{
  let code="policy";
  try{
    if(name==="fetch_content"){
      const urls=args.urls??[args.url];
      if(!Array.isArray(urls)||!urls.length||urls.length>8)throw new Error();
      args={urls:urls.map(u=>publicURL(u).href)};
    }
    code="plugin";
    const ctx={hasUI:false};
    if(access){
      credentials.add(access);
      ctx.model={id:model,provider:"openai-codex"};
      ctx.modelRegistry={getAll:()=>[ctx.model],getApiKeyAndHeaders:()=>({ok:true,apiKey:access})};
    }
    const signal=AbortSignal.timeout(90000);
    const issue=name==="fetch_content"&&args.urls.length===1&&args.urls[0].match(/^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/issues\/[1-9]\d*(?=\/?(?:[?#]|$))/i);
    const result=issue?await issuePage(issue[0],signal):await tools.get(name).execute(String(id),args,signal,undefined,ctx);
    if(result.isError)throw Error(result.details?.error);
    const content=result.content.filter(c=>c.type==="text").map(({type,text})=>({
      type,text:text.replaceAll(process.env.HOME,"[private]").replace(/^PDF extracted and saved to: .*\n+/,"")
    }));
    for(const value of credentials)if(content.some(c=>c.text.includes(value)))throw new Error();
    process.send({id,result:{content,code:issue?"issue":"ok"}});
  }catch(err){
    if(code!=="policy")code=err instanceof SyntaxError?"parse":failure(err.cause?.code||err.message);
    process.send({id,result:{isError:true,code,content:[{type:"text",text:"Web request blocked or unavailable"}]}});
  }
});
