import { lookup } from "node:dns/promises";
import { isIP } from "node:net";
import ipaddr from "ipaddr.js";
import { getProxyForUrl } from "proxy-from-env";
import { Agent, ProxyAgent, fetch, interceptors } from "undici";
import { fakeIPRange } from "./extension.mjs";

const fakeIP=ipaddr.parseCIDR(fakeIPRange);
function checkAddress(address,localDNS=false){
  const ip=ipaddr.parse(address);
  if(localDNS&&ip.kind()==="ipv4"&&ip.match(fakeIP))return;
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

export async function publicFetch(input,init={},resolve=lookup,local=true){
  const url=publicURL(input),headers=new Headers(init.headers);
  const credential=headers.has("authorization")||headers.has("chatgpt-account-id");
  if(credential&&(url.href!=="https://chatgpt.com/backend-api/codex/responses"||init.method!=="POST"))
    throw new Error("Blocked credential destination");
  return pinnedFetch(url,{...init,redirect:!credential&&init.redirect==="manual"?"manual":"error"},resolve,local);
}

export async function pinnedFetch(url,init,resolve=lookup,local=false){
  const uri=getProxyForUrl(url);
  if(!resolve&&(!uri||url.protocol!=="https:"||url.port))throw new Error("Expected tenant HTTPS tunnel");
  const literal=isIP(url.hostname.replace(/^\[|\]$/g,""));
  const requestTls=literal?undefined:{servername:url.hostname};
  const agent=uri?new ProxyAgent({uri,proxyTunnel:true,requestTls}):new Agent();
  // Local proxies and the tenant's guarded broker resolve the CONNECT name.
  // Direct connections and provider requests pin every checked answer.
  const dispatcher=literal||!resolve||(local&&uri) ? agent : agent.compose(interceptors.dns({lookup(origin,_,done){
    resolve(origin.hostname,{all:true,order:"ipv4first"}).then(records=>{
      for(const {address} of records)checkAddress(address,local);
      return records;
    }).then(records=>done(null,records),done);
  }}));
  try{
    return await fetch(url,{...init,dispatcher});
  }finally{void agent.close()}
}
