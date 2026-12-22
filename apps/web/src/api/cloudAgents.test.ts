import { afterEach, expect, it, vi } from "vitest";
import { createPreviewCloud } from "./previewCloud";

afterEach(()=>{vi.unstubAllGlobals();vi.resetModules();});
function authenticate() {
  const memory = new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>memory.get(key)??null,setItem:(key:string,value:string)=>memory.set(key,value),removeItem:(key:string)=>memory.delete(key)});
}

it("665 limits the workspace client to provider reads and preference updates",async()=>{
  authenticate();
  const requests: [string,string,unknown][]=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    expect(init.cache).toBe("no-store");
    expect(init.redirect).toBe("error");
    requests.push([init.method!,path,init.body?JSON.parse(String(init.body)):undefined]);
    return init.method==="PATCH"?new Response(null,{status:204}):Response.json({});
  });
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  for(const method of ["startCloudLogin","createCloudAccount","discoverCloudModels","deleteCloudAgent"])expect(api).not.toHaveProperty(method);
  await api.listCloudAgents();
  await api.listCloudAgents(undefined,"demo");
  await api.cloudModels("oauth_google");
  await api.cloudModels("key_demo",undefined,true);
  const exec={account_id:"oauth_google",model:"gemini-pro",thinking:"high"};
  await api.updateCloudPreferences({exec});
  await api.updateCloudPreferences({exec:null});
  await api.executionAgents();
  await api.updateExecutionAgent(exec);
  await api.updateExecutionAgent({account_id:"a",enabled:false,next_default_id:"b"});
  expect(requests).toEqual([
    ["GET","/api/v1/cloud/agents",undefined],
    ["GET","/api/v1/cloud/agents?bot_id=demo",undefined],
    ["GET","/api/v1/cloud/agents?account_id=oauth_google",undefined],
    ["GET","/api/v1/cloud/agents?account_id=key_demo&refresh=1",undefined],
    ["PATCH","/api/v1/cloud/preferences",{exec}],
    ["PATCH","/api/v1/cloud/preferences",{exec:null}],
    ["GET","/api/v1/cloud/agents?view=execution",undefined],
    ["PATCH","/api/v1/cloud/preferences",{agent:exec}],
    ["PATCH","/api/v1/cloud/preferences",{agent:{account_id:"a",enabled:false,next_default_id:"b"}}],
  ]);
});

it("writes only the chosen Pai chat override or null, never a personal default",async()=>{
  authenticate();
  const writes:unknown[]=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(init.method==="PATCH"){
      expect(init.cache).toBe("no-store");
      writes.push([path,JSON.parse(String(init.body))]);
      return Response.json({id:"demo"});
    }
    if(path==="/api/me")return Response.json({user_id:"fixture",subject:"fixture"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    expect(path).toBe("/api/v1/workspace?message_limit=48");
    return Response.json({});
  });
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  const chat={account_id:"oauth_google",model:"gemini-pro",thinking:"low"};
  await api.mutate({type:"bot.profile",bot_id:"demo",patch:{chat}});
  await api.mutate({type:"bot.profile",bot_id:"demo",patch:{chat:null}});
  expect(writes).toEqual([["/api/v1/bots/demo",{chat}],["/api/v1/bots/demo",{chat:null}]]);
});

it("distinguishes omitted cloud_setup on a delta from an explicit clear and handles older snapshots",async()=>{
  authenticate();
  const full = createPreviewCloud("unconfigured",()=>{}).setup();
  const platform = createPreviewCloud("pool",()=>{}).setup();
  const fullResponses = [{cursor:"first",cloud_setup:full},{cursor:"legacy"}];
  const deltas = [{cursor:"second"},{cursor:"third",cloud_setup:platform},{cursor:"fourth",cloud_setup:null}];
  vi.stubGlobal("fetch",vi.fn(async(path:string)=>{
    if(path==="/api/me")return Response.json({user_id:"fixture",subject:"fixture"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=48")return Response.json(fullResponses.shift());
    expect(path).toContain("domains=cloud_setup");
    return Response.json(deltas.shift());
  }));
  const {createRemoteApi} = await import("./remote");
  const api = createRemoteApi("");
  const sync = () => api.sync!({domains:["cloud_setup"]});
  expect((await api.load()).cloud_setup).toEqual(full);
  expect((await sync()).cloud_setup).toEqual(full);
  expect((await sync()).cloud_setup).toEqual(platform);
  expect((await sync()).cloud_setup).toBeNull();
  expect((await api.load()).cloud_setup).toBeUndefined();
});

it("shares model reads, bounds stale data, and rejects late results from a replaced login",async()=>{
  const {CloudDirectory,directoryKey,fresh}=await import("./cloudDirectory");
  const {api}=createPreviewCloud("pool",()=>{});
  const directory=new CloudDirectory();
  const account=(await api.listCloudAgents()).accounts.find(a=>a.status==="ready")!;
  const key=directoryKey(account);
  const clock=vi.spyOn(performance,"now").mockReturnValue(1);
  const read=vi.spyOn(api,"cloudModels");
  try {
    await Promise.all([directory.models(api,account),directory.models(api,account)]);
    await directory.models(api,account);
    expect(read).toHaveBeenCalledTimes(1);
    clock.mockReturnValue(60_001);
    expect(directory.snapshot(key)).toBeDefined();
    expect(fresh(directory.snapshot(key))).toBe(false);
    clock.mockReturnValue(300_001);
    expect(directory.snapshot(key)).toBeUndefined();
    let complete!:()=>void;
    read.mockImplementationOnce(id=>new Promise(resolve=>{complete=()=>resolve({id,models:[{id:"old"}]});}));
    const late=directory.models(api,account);
    vi.spyOn(api,"listCloudAgents").mockResolvedValueOnce({accounts:[{...account,revision:"changed"}],chat:null});
    await directory.catalog(api,2);
    complete();
    await expect(late).rejects.toThrow();
    expect(directory.snapshot(key)).toBeUndefined();
  } finally {clock.mockRestore();}
});

it("691 scopes summaries by Pai and execution, merges reads, and keeps stale values read-only for at most five minutes",async()=>{
  const {CloudDirectory}=await import("./cloudDirectory");
  const cache=new CloudDirectory();
  const {api}=createPreviewCloud("pool",()=>{});
  const read=vi.spyOn(api,"listCloudAgents");
  const now=vi.spyOn(performance,"now").mockReturnValue(1);
  try{
    await Promise.all([cache.effective(api,"one"),cache.effective(api,"one"),cache.effective(api,"two"),cache.effective(api)]);
    expect(read).toHaveBeenCalledTimes(3);
    now.mockReturnValue(60_000);
    await cache.effective(api,"one");
    expect(read).toHaveBeenCalledTimes(3);
    now.mockReturnValue(60_001);
    const stale=cache.summary("one");
    const unavailable=await createPreviewCloud("empty",()=>{}).api.listCloudAgents(undefined,"one");
    read.mockResolvedValueOnce({...unavailable,effective_bot_chat:{...unavailable.effective_bot_chat!,status:"unverified"}});
    await expect(cache.effective(api,"one")).rejects.toThrow();
    expect(cache.summary("one")).toBe(stale);
    expect(stale?.dirty).toBe(true);
    now.mockReturnValue(300_001);
    expect(cache.summary("one")).toBeUndefined();
  }finally{now.mockRestore();}
});

it("691 rejects responses crossing invalidation or sign-out and honors an authoritative removal",async()=>{
  const {CloudDirectory}=await import("./cloudDirectory");
  const cache=new CloudDirectory();
  const {api}=createPreviewCloud("pool",()=>{});
  const old=await api.listCloudAgents(undefined,"one");
  const cleared=await createPreviewCloud("empty",()=>{}).api.listCloudAgents(undefined,"one");
  let finish!:()=>void;
  const read=vi.spyOn(api,"listCloudAgents");
  await cache.effective(api,"two");
  read.mockImplementationOnce(()=>new Promise(resolve=>{finish=()=>resolve(old);}));
  const late=cache.effective(api,"one");
  cache.expire("one");
  read.mockResolvedValueOnce(cleared);
  await cache.effective(api,"one");
  finish();
  await expect(late).rejects.toThrow();
  expect(cache.summary("one")?.catalog.effective_bot_chat?.status).toBe("unconfigured");
  expect(cache.summary("two")?.catalog.effective_bot_chat?.status).toBe("ready");
  read.mockRejectedValueOnce({status:401});
  await expect(cache.effective(api)).rejects.toMatchObject({status:401});
  expect(cache.summary("two")).toBeUndefined();
});

it("691 preserves a failed directory refresh for display but retries before reuse",async()=>{
  const {CloudDirectory,directoryKey,fresh}=await import("./cloudDirectory");
  const cache=new CloudDirectory();
  const {api}=createPreviewCloud("pool",()=>{});
  const account=(await api.listCloudAgents()).accounts.find(a=>a.status==="ready")!;
  const previous=await cache.models(api,account);
  const read=vi.spyOn(api,"cloudModels").mockRejectedValueOnce({status:503});
  await expect(cache.models(api,account,true)).rejects.toMatchObject({status:503});
  expect(cache.snapshot(directoryKey(account))).toBe(previous);
  expect(fresh(previous)).toBe(false);
  expect(fresh(await cache.models(api,account))).toBe(true);
  expect(read).toHaveBeenCalledTimes(2);
});

it("691 revalidates summaries on cloud events and only reuses the same catalog revision and purpose",async()=>{
  const {CloudDirectory}=await import("./cloudDirectory");
  const cache=new CloudDirectory();
  const {api}=createPreviewCloud("pool",()=>{});
  const list=vi.spyOn(api,"listCloudAgents");
  const catalog=(await cache.effective(api)).catalog;
  const account=catalog.accounts.find(a=>a.status==="ready")!;
  const read=vi.spyOn(api,"cloudModels");
  const source={...account,revision:catalog.catalog_revision,purpose:"chat" as const};
  await cache.models(api,source);
  cache.expire();
  const current=await cache.effective(api);
  expect(list).toHaveBeenCalledTimes(2);
  await cache.models(api,{...source,revision:current.catalog.catalog_revision});
  await cache.models(api,{...source,purpose:"exec"});
  await cache.models(api,{...source,revision:"b"});
  expect(read).toHaveBeenCalledTimes(3);
});

it("698 refuses a legacy 200 acknowledgement and surfaces only safe error codes",async()=>{
  authenticate();
  const fetch=vi.fn().mockResolvedValueOnce(Response.json({})).mockResolvedValueOnce(
    Response.json({code:"CLOUD_NEXT_DEFAULT_REQUIRED",message:"private"},{status:409}));
  vi.stubGlobal("fetch",fetch);
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  await expect(api.updateExecutionAgent({account_id:"a",enabled:false})).rejects.toMatchObject({status:200});
  await expect(api.updateExecutionAgent({account_id:"a",enabled:false})).rejects.toMatchObject({
    status:409,code:"CLOUD_NEXT_DEFAULT_REQUIRED",message:"Cloud agent request failed"
  });
  expect(fetch).toHaveBeenCalledTimes(2);
});
