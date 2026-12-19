import { afterEach, expect, it, vi } from "vitest";
import { createPreviewCloud } from "./previewCloud";
import { modelSelection, needsCloudSetup, accountName } from "./cloudAgents";

afterEach(()=>{vi.unstubAllGlobals();vi.resetModules();});
it("keeps credentials out of the catalog and execution independent",async()=>{
  const {api,setup}=createPreviewCloud("onboarding",()=>{});
  expect(needsCloudSetup(setup())).toBe(true);
  const login=await api.startCloudLogin("oauth_google","browser");
  const result=await api.submitCloudLogin(login.session_id,"fixture#state");
  expect(result.auth_url).toBeUndefined();
  const exec={account_id:"oauth_google",model:"gemini-pro"};
  await api.updateCloudPreferences({exec});
  const {id}=await api.createCloudAccount({provider:"google",name:"Second",model:"one",api_key:"fixture-only"});
  await api.updateCloudPreferences({chat:modelSelection(id,{id:"one"},"high")});
  const catalog=await api.listCloudAgents();
  expect(catalog.exec).toEqual(exec);
  expect(catalog.chat).toEqual({account_id:id,model:"one"});
  expect(accountName(catalog.accounts.at(-1)!)).toBe("Second · Google Gemini");
  expect(JSON.stringify(catalog)).not.toMatch(/fixture|api_key|#state/);
  expect(needsCloudSetup(setup())).toBe(false);
  await expect(api.deleteCloudAgent(id)).rejects.toMatchObject({status:409});
  await expect(api.deleteCloudAgent(id,"stale")).rejects.toMatchObject({status:409});
});

function authenticate() {
  const memory = new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>memory.get(key)??null,setItem:(key:string,value:string)=>memory.set(key,value),removeItem:(key:string)=>memory.delete(key)});
}

it("sends cloud account requests with exact methods, bodies and no-store handling",async()=>{
  authenticate();
  const id = "1".repeat(32);
  const fixture = createPreviewCloud("personal",()=>{});
  const catalog = await fixture.api.listCloudAgents();
  const preferences = {chat:catalog.chat!};
  const input={provider:"deepseek",model:"one",name:"Example",api_key:"fixture"};
  const session = {session_id:id,expires_at:new Date().toISOString(),status:"pending"};
  const requests: [string,string,unknown][] = [];
  const fetcher = vi.fn(async (path:string,init:RequestInit) => {
    requests.push([init.method!,path,init.body ? JSON.parse(String(init.body)) : undefined]);
    expect(init.cache).toBe("no-store");
    expect(init.redirect).toBe("error");
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture");
    if (path.endsWith("/cancel")) expect(init.keepalive).toBe(true);
    if (path.endsWith("/callback") && JSON.parse(String(init.body)).callback === "rejected-demo") {
      return Response.json({code:"INVALID_CLI_CALLBACK",error:"Echo rejected-demo (must not surface)"},{status:400});
    }
    return Response.json(path.includes("/login") ? session : catalog);
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi} = await import("./remote");
  const api = createRemoteApi("");
  const agents = "/api/v1/cloud/agents", login = `${agents}/login/${id}`;
  expect(await api.listCloudAgents()).toEqual(catalog);
  await api.cloudModels("oauth_google");
  const discover={provider:"openai-completions" as const,base_url:"https://fixture.invalid/v1",api_key:"fixture"};
  await api.discoverCloudModels(discover,new AbortController().signal);
  await api.cloudModels("key_one",undefined,true);
  await api.createCloudAccount(input);
  await api.updateCloudAccount("key_one",{name:"Two"});
  await api.testCloudAccount("key_one");
  await api.chatResources();
  expect(await api.startCloudLogin("oauth_google","browser")).toEqual(session);
  await api.getCloudLogin(id);
  await api.submitCloudLogin(id,"synthetic-code");
  await api.cancelCloudLogin(id);
  await api.updateCloudPreferences(preferences);
  await api.deleteCloudAgent("oauth_google");
  await api.deleteCloudAgent("oauth_google","revision2");
  expect(requests).toEqual([
    ["GET",agents,undefined],["GET",`${agents}?account_id=oauth_google`,undefined],
    ["POST",agents+"/discover",discover],["GET",agents+"?account_id=key_one&refresh=1",undefined],
    ["POST",agents,input],["PATCH",`${agents}/key_one`,{name:"Two"}],["POST",`${agents}/key_one/test`,undefined],
    ["GET","/api/v1/chat-resources",undefined],["POST",`${agents}/oauth_google/login/start`,{method:"browser"}],["GET",login,undefined],
    ["POST",`${login}/callback`,{callback:"synthetic-code"}],["POST",`${login}/cancel`,undefined],
    ["PATCH","/api/v1/cloud/preferences",preferences],["DELETE",`${agents}/oauth_google`,undefined],["DELETE",`${agents}/oauth_google?confirm=revision2`,undefined],
  ]);
  await expect(api.submitCloudLogin(id,"rejected-demo")).rejects.toMatchObject({status:400,code:"INVALID_CLI_CALLBACK",message:"Cloud agent request failed"});
});

it("does not replay credential writes or pass through diagnostics on rejection",async()=>{
  authenticate();
  const fetcher=vi.fn(async()=>Response.json({error:"untrusted-upstream"},{status:401}));
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  await expect(api.updateCloudAccount("key_fixture",{api_key:"fixture"})).rejects.toMatchObject({status:401});
  expect(fetcher).toHaveBeenCalledOnce();
  await expect(api.discoverCloudModels({provider:"openai-completions",base_url:"https://fixture.invalid/v1",api_key:"fixture"},new AbortController().signal))
    .rejects.toMatchObject({status:401});
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("distinguishes omitted cloud_setup on a delta from an explicit clear and handles older snapshots",async()=>{
  authenticate();
  const full = createPreviewCloud("onboarding",()=>{}).setup();
  const platform = createPreviewCloud("platform",()=>{}).setup();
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
  const {api}=createPreviewCloud("personal",()=>{});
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
