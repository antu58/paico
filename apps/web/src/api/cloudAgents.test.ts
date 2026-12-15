import { afterEach, expect, it, vi } from "vitest";
import { createPreviewCloud } from "./previewCloud";
import { modelSelection, needsCloudSetup, recommendedCloudSelection, signedInCloudAgents, type PersonalCloudSelection } from "./cloudAgents";

afterEach(()=>{vi.unstubAllGlobals();vi.resetModules();});
it.each(["copilot","cursor","kimi"] as const)("completes %s without a callback and keeps both role recommendations",async engine=>{
  const {api}=createPreviewCloud("onboarding",()=>{});
  const session=await api.startCloudLogin(engine);
  expect(session.flow).toBe("device_code");
  expect(Boolean(session.user_code)).toBe(engine!=="cursor");
  for(let i=0;i<2;i++)expect((await api.getCloudLogin(session.session_id)).status).toBe("pending");
  const done=await api.getCloudLogin(session.session_id);
  expect(done.auth_url).toBeUndefined();
  const chat=recommendedCloudSelection(done.agents!,"chat",engine)!;
  const exec=recommendedCloudSelection(done.agents!,"exec",engine)!;
  expect(chat).toMatchObject({engine,thinking:""});
  expect(exec.model).not.toBe(chat.model);
  expect((await api.updateCloudPreferences({chat,exec,complete_onboarding:true})).setup_required).toBe(false);
});

it("ignores a recommendation for another engine when switching agents",async()=>{
  const {api} = createPreviewCloud("personal",()=>{});
  const login = await api.startCloudLogin("claude");
  await api.submitCloudLogin(login.session_id,"preview-code");
  const catalog = (await api.getCloudLogin(login.session_id)).agents!;
  const claude = signedInCloudAgents(catalog).find(agent=>agent.engine==="claude")!;
  claude.recommended_chat = catalog.chat_selection;
  expect(recommendedCloudSelection(catalog,"chat","claude")).toMatchObject({engine:"claude",model:"claude-sonnet"});
});

function authenticate() {
  const memory = new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>memory.get(key)??null,setItem:(key:string,value:string)=>memory.set(key,value),removeItem:(key:string)=>memory.delete(key)});
}

it("sends all seven owner requests with exact methods, bodies and no-store handling",async()=>{
  authenticate();
  const id = "1".repeat(32);
  const fixture = createPreviewCloud("personal",()=>{});
  const catalog = await fixture.api.listCloudAgents();
  const preferences = {chat:catalog.recommended_chat!,exec:catalog.recommended_exec!,complete_onboarding:true};
  const session = {session_id:id,engine:"codex",expires_at:new Date().toISOString(),status:"pending"};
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
  expect(await api.listCloudAgents(undefined,"codex")).toEqual(catalog);
  expect(await api.startCloudLogin("codex")).toEqual(session);
  await api.getCloudLogin(id);
  await api.submitCloudLogin(id,"synthetic-code");
  await api.cancelCloudLogin(id);
  await api.updateCloudPreferences(preferences);
  await api.deleteCloudAgent("codex");
  await api.deleteCloudAgent("codex",true);
  expect(requests).toEqual([
    ["GET",agents,undefined],["GET",`${agents}?engine=codex`,undefined],["POST",`${agents}/codex/login/start`,undefined],["GET",login,undefined],
    ["POST",`${login}/callback`,{callback:"synthetic-code"}],["POST",`${login}/cancel`,undefined],
    ["PATCH","/api/v1/cloud/preferences",preferences],["DELETE",`${agents}/codex`,undefined],["DELETE",`${agents}/codex?confirm=true`,undefined],
  ]);
  await expect(api.submitCloudLogin(id,"rejected-demo")).rejects.toMatchObject({status:400,code:"INVALID_CLI_CALLBACK",message:"Cloud agent request failed"});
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
    if(path==="/api/v1/workspace")return Response.json(fullResponses.shift());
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

it("filters to actual signed-in models, favors engine recommendations and normalizes to supported thinking",async()=>{
  const fixture = createPreviewCloud("personal",()=>{});
  const catalog = await fixture.api.listCloudAgents();
  expect(signedInCloudAgents(catalog).map(agent=>agent.engine)).toEqual(["codex"]);
  expect(recommendedCloudSelection(catalog,"chat")).toEqual(catalog.recommended_chat);
  expect(recommendedCloudSelection(catalog,"exec","claude")).toBeNull();
  const codex = signedInCloudAgents(catalog)[0];
  expect(modelSelection(codex,codex.models[1],"low").thinking).toBe("high");
  expect(modelSelection(codex,codex.models[2],"high")).toEqual<PersonalCloudSelection>({engine:"codex",model:"codex-fast",thinking:""});
  expect(needsCloudSetup({...catalog,user_managed_models:false,setup_required:true})).toBe(false);
  expect(needsCloudSetup(null)).toBe(false);
});
