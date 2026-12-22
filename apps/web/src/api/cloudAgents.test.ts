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
  await api.cloudModels("oauth_google");
  await api.cloudModels("key_demo",undefined,true);
  const exec={account_id:"oauth_google",model:"gemini-pro",thinking:"high"};
  await api.updateCloudPreferences({exec});
  await api.updateCloudPreferences({exec:null});
  expect(requests).toEqual([
    ["GET","/api/v1/cloud/agents",undefined],
    ["GET","/api/v1/cloud/agents?account_id=oauth_google",undefined],
    ["GET","/api/v1/cloud/agents?account_id=key_demo&refresh=1",undefined],
    ["PATCH","/api/v1/cloud/preferences",{exec}],
    ["PATCH","/api/v1/cloud/preferences",{exec:null}],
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
