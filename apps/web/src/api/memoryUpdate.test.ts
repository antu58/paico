import { afterEach, expect, it, vi } from "vitest";
import { chatMessages } from "./sessions";
import { memoryLabels } from "../components/MemoryUpdate";

afterEach(() => { vi.unstubAllGlobals(); vi.resetModules(); });

it("accepts only committed tool steps for this session, projects labels and replaces the group in place",async()=>{
  vi.stubGlobal("sessionStorage",{getItem:()=>JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})});
  const step={id:"one",label:"查看设备",label_en:"Checking devices",status:"running"};
  const row={id:"steps",session_id:"s",activity_turn_id:"turn",role:"system",status:"sent",content:"",
    created_at:"2026-12-01T00:00:00Z",tool_steps:[{...step,args:"PRIVATE"}],error:"PRIVATE"};
  const bad=[{session_id:"other"},{status:"failed"},{activity_turn_id:""},{content:"PRIVATE"},
    {memory_update:{added:1,edited:0,removed:0}},{context_compaction:{summarized_messages:1}},
    ...[[],{},[null],[{...step,status:"unknown"}],[{...step,label:""}],[{...step,label_en:42}],
      [{...step,id:"a".repeat(129)}],[{...step,label:"查看\n设备"}],[{...step,label_en:"a".repeat(49)}],
      Array.from({length:13},(_,i)=>({...step,id:String(i),status:"succeeded"})),
      [step,{...step,id:"next"}],[{...step,status:"succeeded"},step]].map(tool_steps=>({tool_steps}))];
  const session={id:"s",bot_id:"bot",active_turn_id:"turn"};
  const finished=[{...step,status:"succeeded"},{...step,id:"two",label:"读取技能",label_en:"Reading skill",status:"failed"}];
  vi.stubGlobal("fetch",async(url:string)=>Response.json(url==="/api/me"?{user_id:"owner",subject:"owner"}:
    url.includes("/workspace/delta?")?{cursor:"next",session_ids:["s"],sessions:[{...session,changed_message_ids:["steps"],
      messages:[{...row,tool_steps:finished}]}]}:
    url.includes("/workspace?")?{cursor:"first",bots:[{id:"bot",kind:"member"}],sessions:[{...session,
      messages:[row,row,...bad.map((patch,i)=>({...row,id:"bad"+i,...patch}))]}]}:[]));
  const api=(await import("./remote")).createRemoteApi("");
  const initial=(await api.load()).sessions[0];
  expect(initial.messages).toMatchObject([{message_id:"steps",activity_turn_id:"turn",tool_steps:[step]}]);
  expect(JSON.stringify(initial)).not.toContain("PRIVATE");
  const owner={message_id:"user",role:"user" as const,content:"Hi",turn_id:"turn",created_at:row.created_at};
  const queued={...owner,message_id:"queued",turn_id:"next"};
  expect(chatMessages([owner,queued,...initial.messages]).map(m=>m.message_id)).toEqual(["user","steps","queued"]);
  for(let i=0;i<2;i++)expect((await api.sync!({sessionIds:["s"]})).sessions[0].messages)
    .toMatchObject([{message_id:"steps",tool_steps:finished}]);
});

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

it("memory update and context compaction decode only committed counts, deduplicate pages and deltas, and isolate accounts", async () => {
  let user = "owner";
  vi.stubGlobal("sessionStorage", {getItem:(k:string)=>k==="skiff.auth.session"
    ? JSON.stringify({token:user,email:user+"@example.test",expiresAt:Date.now()+900_000}) : null});
  const counts = {added:1,edited:0,removed:0};
  const at = "2026-12-01T02:03:04Z";
  const row = {id:"b",session_id:"s",created_at:at,role:"system",status:"sent",content:"",engine_switch:null,
    memory_update:{...counts,body:"PRIVATE"},error:"PRIVATE"};
  const compact = {...row,id:"c",memory_update:null,context_compaction:{summarized_messages:18,body:"PRIVATE"}};
  const invalid = [...[undefined,null,false,["sent"],{},"Sent","failed","queued","completed"].map(status=>({status})),
    {session_id:"other"},{created_at:"bad"},{id:" "},
    ...[undefined,null,{},[],true,18,"18",{unknown:18},...[null,0,-1,1.5,"18",true,{},[18]]
      .map(summarized_messages=>({summarized_messages}))].map(context_compaction=>({context_compaction}))];
  const bad = [{status:"failed"},{id:" "},{created_at:"bad"},{session_id:"other"},{content:"PRIVATE"},
    ...[null,{}, {...counts,added:0}, ...[-1,0.5,"2",true,{toString:"3"},Number.MAX_SAFE_INTEGER].map(edited=>({...counts,edited}))]
      .map(memory_update=>({memory_update}))];
  const session = {id:"s",bot_id:"bot",unread_count:2,last_message_preview:"Normal",active_turn_id:"turn",next_before_cursor:"older"};
  const normal = {id:"normal",role:"system",created_at:"2026-12-02T00:00:00Z",content:"Normal"};
  const early = {...compact,id:"early",created_at:"2026-11-01T00:00:00Z"};
  vi.stubGlobal("fetch",async (url:string) => {
    if (url==="/api/me") return Response.json({user_id:user,subject:user});
    if (url==="/api/v1/bot-avatars") return Response.json([]);
    if (url.includes("/sessions/s/messages?")) return Response.json(url.includes("before_cursor=older")
      ? {items:[compact,row,early,early],next_before_cursor:"next"}
      : {items:[early,{...normal,id:"aa",created_at:at}]});
    if (url.includes("/workspace/delta?")) return Response.json({cursor:"next",session_ids:["s"],
      sessions:[{...session,changed_message_ids:["a","b","c"],messages:[compact,row,{...compact,id:"a",content:"PRIVATE"}]}]});
    if (url.includes("/workspace?")) return Response.json({cursor:"first",bots:[{id:"bot",kind:"member"}],
      sessions:[{...session,messages:user!=="owner"?[normal]:[normal,{...compact,context_compaction:[]},compact,row,row,compact,
        ...invalid.map((patch,i)=>({...compact,id:"wrong"+i,...patch})),
        {...row,id:"switch",engine_switch:{from_engine:"codex",to_engine:"agy",to_model:"old"},memory_update:null,error:null},
        ...bad.map((patch,i)=>({...row,id:"bad"+i,...patch}))]}]});
    throw Error(url);
  });
  const api = (await import("./remote")).createRemoteApi("");
  const first = (await api.load()).sessions[0];
  expect(JSON.stringify(first)).not.toContain("PRIVATE");
  expect(chatMessages(first.messages).map(m=>m.message_id)).toEqual(["b","c","normal"]);
  expect(chatMessages(first.messages)[0].memory_update).toEqual(counts);
  expect(chatMessages(first.messages)[1].context_compaction).toEqual({summarized_messages:18});
  await api.sync!({history:{id:"s",before:"older"}});
  const page = (await api.sync!({history:{id:"s",before:"next"}})).sessions[0];
  expect(chatMessages(page.messages).map(m=>m.message_id)).toEqual(["early","aa","b","c","normal"]);
  for(let replay=0;replay<2;replay++) {
    const next = await api.sync!({sessionIds:["s"]});
    expect(chatMessages(next.sessions[0].messages).map(m=>m.message_id)).toEqual(["early","a","aa","b","c","normal"]);
    expect(JSON.stringify(next.sessions[0])).not.toContain("PRIVATE");
    expect(next.sessions[0]).toMatchObject({unread_count:2,last_message_preview:"Normal",active_turn_id:"turn"});
    expect(next.sessions[0].last_message_preview).toBe("Normal");
  }
  user = "other";
  expect((await api.load()).sessions[0].messages.map(m=>m.message_id)).toEqual(["normal"]);
});

it("context compaction ignores other roles and preserves ordinary system text",async()=>{
  vi.stubGlobal("sessionStorage",{getItem:()=>JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})});
  const messages=["user","assistant","system"].map(role=>({id:role,role,session_id:"s",status:"sent",
    content:"已整理较早对话上下文",created_at:"2026-11-01T00:00:00Z",context_compaction:{summarized_messages:role==="system"?"18":18}}));
  vi.stubGlobal("fetch",async(url:string)=>Response.json(url==="/api/me"?{user_id:"owner",subject:"owner"}:
    url.includes("workspace?")?{bots:[{id:"bot",kind:"member"}],sessions:[{id:"s",bot_id:"bot",messages}]}:[]));
  const api=(await import("./remote")).createRemoteApi("");
  const session=(await api.load()).sessions[0];
  expect(chatMessages(session.messages).map(m=>[m.role,m.content,m.context_compaction])).toEqual(
    messages.map(m=>[m.role,m.content,undefined]));
});

it("memory update and context compaction drop retired status and wrong-owner frames, never push a notification", async () => {
  const storage = {getItem:()=>JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})};
  vi.stubGlobal("sessionStorage",storage);
  vi.stubGlobal("navigator",{userAgent:"Chrome"});
  const event = {event_id:"cursor",type:"message.created",user_id:"owner",resource_type:"message",resource_id:"row",
    occurred_at:"2026-12-01T00:00:00Z",payload:{session_id:"s",role:"system",memory_update:{added:1,edited:0,removed:0}}};
  const summary = {...event,event_id:"42",resource_id:"m1",payload:{session_id:"s",operation:"insert",role:"system",
    created_at:event.occurred_at,context_compaction:{summarized_messages:18}}};
  const frames = [summary,{...summary,event_id:"43"},{...event,type:"memory.save.status",event_id:"old"},{...event,user_id:"other"},event]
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
  expect(received).toEqual([["m1",{session_id:"s"}],["m1",{session_id:"s"}],["row",{session_id:"s"}]]);
  expect(applyNotificationEvent(workspace,event)).toBe(workspace);
  expect(eventPush(summary,workspace,false)).toBeUndefined();
  expect(eventPush(event,workspace,false)).toBeUndefined();
});
