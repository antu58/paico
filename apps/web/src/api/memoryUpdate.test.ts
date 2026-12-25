import { afterEach, expect, it, vi } from "vitest";
import { collapsedSessionSnapshot } from "./collapsedSessions";
import { chatMessages } from "./sessions";
import { memoryLabels } from "../components/MemoryUpdate";

afterEach(() => { vi.unstubAllGlobals(); vi.resetModules(); });

it("memory update uses ordered, bilingual counts and keeps full speech in compact mode", () => {
  expect(memoryLabels({added:1, edited:0, removed:2}, "zh")).toEqual({
    full:"记忆已更新 · 已添加 1 项、已移除 2 项", short:"记忆已更新 · 共变更 3 项",
  });
  expect(memoryLabels({added:1, edited:1, removed:2}, "en")).toEqual({
    full:"Memory updated · 1 added, 1 edited, 2 removed", short:"Memory updated · 4 changes",
  });
  expect(memoryLabels({added:0, edited:1, removed:0}, "en").short).toBe("Memory updated · 1 change");
  expect(memoryLabels({added:0, edited:0, removed:2}, "zh").full).toBe("记忆已更新 · 已移除 2 项");
});

it("memory update decodes only committed counts, deduplicates pages and deltas, and isolates accounts", async () => {
  let user = "owner";
  vi.stubGlobal("sessionStorage", {getItem:(k:string)=>k==="skiff.auth.session"
    ? JSON.stringify({token:user,email:user+"@example.test",expiresAt:Date.now()+900_000}) : null});
  const counts = {added:1,edited:0,removed:0};
  const at = "2026-12-01T02:03:04Z";
  const row = {id:"b",session_id:"s",created_at:at,role:"system",status:"sent",content:"",engine_switch:null,
    memory_update:{...counts,body:"PRIVATE"},error:"PRIVATE"};
  const bad = [{status:"failed"},{id:" "},{created_at:"bad"},{session_id:"other"},{content:"PRIVATE"},
    ...[null,{}, {...counts,added:0}, ...[-1,0.5,"2",true,{toString:"3"},Number.MAX_SAFE_INTEGER].map(edited=>({...counts,edited}))]
      .map(memory_update=>({memory_update}))];
  const session = {id:"s",bot_id:"bot",unread_count:0,last_message_preview:"Normal",next_before_cursor:"older"};
  const normal = {id:"normal",role:"system",created_at:"2026-12-02T00:00:00Z",content:"Normal"};
  const early = {...row,id:"early",created_at:"2026-11-01T00:00:00Z"};
  vi.stubGlobal("fetch",async (url:string) => {
    if (url==="/api/me") return Response.json({user_id:user,subject:user});
    if (url==="/api/v1/bot-avatars") return Response.json([]);
    if (url.includes("/sessions/s/messages?")) return Response.json(url.includes("before_cursor=older")
      ? {items:[row,early,early],next_before_cursor:"next"}
      : {items:[early,{...normal,id:"aa",created_at:at}]});
    if (url.includes("/workspace/delta?")) return Response.json({cursor:"next",session_ids:["s"],
      sessions:[{...session,changed_message_ids:["a","b"],messages:[row,{...row,id:"a"}]}]});
    if (url.includes("/workspace?")) return Response.json({cursor:"first",bots:[{id:"bot",kind:"member"}],
      sessions:[{...session,messages:user!=="owner"?[normal]:[normal,row,row,
        {...row,id:"switch",engine_switch:{from_engine:"codex",to_engine:"agy",to_model:"old"},memory_update:null,error:null},
        ...bad.map((patch,i)=>({...row,id:"bad"+i,...patch}))]}]});
    throw Error(url);
  });
  const api = (await import("./remote")).createRemoteApi("");
  const first = (await api.load()).sessions[0];
  expect(JSON.stringify(first)).not.toContain("PRIVATE");
  expect(chatMessages(first.messages).map(m=>m.message_id)).toEqual(["b","normal"]);
  expect(chatMessages(first.messages)[0].memory_update).toEqual(counts);
  const page = (await api.sync!({history:{id:"s",before:"older",through:"aa"}})).sessions[0];
  expect(chatMessages(page.messages).map(m=>m.message_id)).toEqual(["early","aa","b","normal"]);
  for(let replay=0;replay<2;replay++) {
    const next = await api.sync!({sessionIds:["s"]});
    expect(chatMessages(next.sessions[0].messages).map(m=>m.message_id)).toEqual(["early","a","aa","b","normal"]);
    expect(next.sessions[0]).toMatchObject({unread_count:0,last_message_preview:"Normal"});
    expect(collapsedSessionSnapshot(next.sessions[0])).toEqual(collapsedSessionSnapshot(first));
  }
  user = "other";
  expect((await api.load()).sessions[0].messages.map(m=>m.message_id)).toEqual(["normal"]);
});

it("memory update drops retired status and wrong-owner frames, never pushes a notification", async () => {
  const storage = {getItem:()=>JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})};
  vi.stubGlobal("sessionStorage",storage);
  vi.stubGlobal("navigator",{userAgent:"Chrome"});
  const event = {event_id:"cursor",type:"message.created",user_id:"owner",resource_type:"message",resource_id:"row",
    occurred_at:"2026-12-01T00:00:00Z",payload:{session_id:"s",role:"system",memory_update:{added:1,edited:0,removed:0}}};
  const frames = [{...event,type:"memory.save.status",event_id:"old"},{...event,user_id:"other"},event]
    .map(e=>"event: "+e.type+"\ndata: "+JSON.stringify(e)+"\n\n").join("");
  vi.stubGlobal("fetch",async()=>new Response(frames,{headers:{"content-type":"text/event-stream"}}));
  const {subscribeWorkspace,applyNotificationEvent}=await import("./notifications");
  const {eventPush}=await import("./push");
  const workspace=(await import("./seed")).previewSeed();
  const stop=new AbortController(), received:unknown[]=[];
  await subscribeWorkspace("","owner",stop.signal,e=>{
    if(e)received.push([e.resource_id,e.payload]);
    if(e?.event_id==="cursor")stop.abort();
  });
  expect(received).toEqual([["row",{session_id:"s"}]]);
  expect(applyNotificationEvent(workspace,event)).toBe(workspace);
  expect(eventPush(event,workspace,false)).toBeUndefined();
});
