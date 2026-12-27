import { lookup } from "node:dns/promises";
import { isIP } from "node:net";
import ipaddr from "ipaddr.js";
import { getProxyForUrl } from "proxy-from-env";
import { Agent, ProxyAgent, fetch, interceptors } from "undici";

function checkAddress(address){
  const ip=ipaddr.parse(address);
  if(address==="168.63.129.16"||ip.range()!=="unicast"||ip.kind()==="ipv6"&&!ip.match(ipaddr.parse("2000::"),3))
    throw new Error("Blocked non-public address");
}

export function publicURL(input){
  const url=new URL(input),host=url.hostname.replace(/^\[|\]$/g,"").replace(/\.$/,"");
  if(!/^https?:$/.test(url.protocol)||url.username||url.password)throw new Error("Expected public HTTP(S) URL");
  if(isIP(host))checkAddress(host);
  else if(!host.includes(".")||/\.(localhost|local|internal|docker|lan)$/.test(host)||!/^([a-z0-9-]+\.)+[a-z0-9-]+$/.test(host))
    throw new Error("Blocked internal hostname");
  return url;
}

// The package preflights DNS but resolves again at connect time. Pin the
// validated IP in direct connections AND proxy tunnels, retaining Host/SNI.
export async function publicFetch(input,init={},resolve=lookup){
  const url=publicURL(input),headers=new Headers(init.headers);
  const credential=headers.has("authorization")||headers.has("chatgpt-account-id");
  if(credential&&(url.href!=="https://chatgpt.com/backend-api/codex/responses"||init.method!=="POST"))
    throw new Error("Blocked credential destination");
  return pinnedFetch(url,{...init,redirect:!credential&&init.redirect==="manual"?"manual":"error"},resolve);
}

export async function pinnedFetch(url,init,resolve=lookup){
  const uri=getProxyForUrl(url);
  if(!resolve&&(!uri||url.protocol!=="https:"||url.port))throw new Error("Expected tenant HTTPS tunnel");
  const requestTls=isIP(url.hostname.replace(/^\[|\]$/g,""))?undefined:{servername:url.hostname};
  const agent=uri?new ProxyAgent({uri,proxyTunnel:true,requestTls}):new Agent();
  // Tenant containers have no DNS. Their guarded CONNECT broker checks all answers and dials the checked IP.
  const dispatcher=!resolve ? agent : agent.compose(interceptors.dns({lookup(origin,_,done){
    resolve(origin.hostname.replace(/^\[|\]$/g,""),{all:true,order:"ipv4first"}).then(records=>{
      for(const {address} of records)checkAddress(address);
      return records;
    }).then(records=>done(null,records),done);
  }}));
  try{
    return await fetch(url,{...init,dispatcher});
  }finally{void agent.close()}
}
