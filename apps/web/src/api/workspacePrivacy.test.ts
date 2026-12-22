import { afterEach, expect, it, vi } from "vitest";
import { createPreviewApi } from "./preview";
import { createRemoteApi } from "./remote";
import { previewSeed } from "./seed";
import { cleanBot, reconcileWorkspace } from "./workspaceSync";
import { memoryStatusPayload } from "./memorySaveStatus";

afterEach(() => vi.unstubAllGlobals());
const marker = "W1-private-713";
const injected = {memory:marker, memory_change:{source:"chat", at:marker}, last_memory_upkeep_at:marker,
  entries:[{body:marker}], content_hash:marker, memory_url:marker, future_field:marker};

it("rebuilds mixed Bot details before restore, optimistic reconciliation and preview persistence", async () => {
  const seed = previewSeed();
  const original = seed.bots[0];
  seed.bots[0] = {...original,...injected};
  Object.assign(seed.projects[0],injected);
  Object.assign(seed.groups[0],injected);
  expect(cleanBot(seed.bots[0])).toEqual(original);
  const restored = reconcileWorkspace(null,seed);
  expect(reconcileWorkspace(restored,seed)).toBe(restored);
  expect(restored.sessions).toBe(seed.sessions);
  expect(restored.projects).toEqual(previewSeed().projects);
  expect(restored.groups).toEqual(previewSeed().groups);
  const data = new Map([["skiff.preview.v2",JSON.stringify({...seed,preview_format:3,cursor:marker,raw:marker,memory:marker})],["draft","keep"]]);
  const preview = createPreviewApi({getItem:key=>data.get(key)??null,setItem:(k,v)=>data.set(k,v)},0);
  for (const state of [await preview.load(),await preview.load()]) {
    expect(JSON.stringify(state)).not.toContain(marker);
    expect(state.sessions.map(s=>s.session_id)).toEqual(seed.sessions.map(s=>s.session_id));
    expect(data.get("skiff.preview.v2")).not.toContain(marker);
    expect(data.get("draft")).toBe("keep");
  }
  expect(JSON.stringify(memoryStatusPayload({...injected,summary:marker,status:"saved",count:1}))).not.toContain(marker);
});

it("expires retired project prompts on disk while preserving pending task decisions",async()=>{
  const seed = previewSeed(), [first,second]=seed.sessions;
  const old={message_id:"old",role:"assistant" as const,content:"History",created_at:first.updated_at,
    question_card:{kind:"project-relation",description:marker}};
  const current={...old,message_id:"decision",question_card:{kind:"item-decision",task_id:"task",activity_id:"activity",version:1}};
  first.messages=[old]; second.messages=[old,current];
  first.needs_you=second.needs_you=true;
  const data=new Map([["skiff.preview.v2",JSON.stringify({...seed,preview_format:3})]]);
  const api=createPreviewApi({getItem:key=>data.get(key)??null,setItem:(key,value)=>data.set(key,value)},0);
  const restored=await api.load();
  expect(restored.sessions[0].needs_you).toBe(false);
  expect(restored.sessions[0].messages[0]).toMatchObject({content:"History",card_status:"expired"});
  expect(restored.sessions[1].needs_you).toBe(true);
  expect(restored.sessions[1].messages[1]).toEqual(current);
  expect(data.get("skiff.preview.v2")).not.toContain(marker);
});

it("drops injected fields in full, partial and missing-domain responses and preserves conversation history", async () => {
  const auth = JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
  const bot = {id:"member",name:"Member",...injected};
  const responses = [
    {cursor:"first",bots:[bot],sessions:[{id:"s",bot_id:bot.id,messages:[{id:"m",role:"user",content:"keep"}]}]},
    {cursor:"second",bots:[bot]}, {cursor:"third"},
  ];
  vi.stubGlobal("fetch",async (url:string, init:RequestInit) => {
    if (url==="/api/me") return Response.json({user_id:"test",subject:"owner"});
    if (url==="/api/v1/bot-avatars") return Response.json([]);
    expect(url).toMatch(/^\/api\/v1\/workspace/);
    expect(init.cache).toBe("no-store");
    return Response.json(responses.shift());
  });
  const api=createRemoteApi("");
  for (const state of [await api.load(), await api.sync!(), await api.sync!()]) {
    expect(JSON.stringify(state)).not.toContain(marker);
    expect(state.sessions[0].messages[0].content).toBe("keep");
    expect(state.bots[0].name).toBe("Member");
  }
});
