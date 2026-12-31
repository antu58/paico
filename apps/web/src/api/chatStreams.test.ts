import {describe,expect,it} from "vitest";
import {LiveChatStore,applyActiveStreams,applyStreamEvent,settleLiveChats,conversationReply,visibleChat,type LiveChats} from "./chatStreams";
import {previewSeed} from "./seed";
import {chatMessages,emptySession} from "./sessions";
import type {WorkspaceEvent} from "./notifications";

const startedAt="2026-12-08T12:00:00Z";
const piece=(type:string,seq:number,extra:Record<string,unknown>={},turn="turn"):WorkspaceEvent=>({event_id:`${type}-${seq}`,type:`chat.stream.${type}`,user_id:"owner",resource_type:"session",resource_id:"s",occurred_at:startedAt,payload:{session_id:"s",bot_id:"b",turn_id:turn,seq,...extra}});
const session={...emptySession("s","b"),status:"running" as const,active_turn_id:"turn"};
const workspace={...previewSeed(),sessions:[session]};

describe("cross-device streamed replies",()=>{
  it("never invents thinking time from a summary, snapshot, gap or late replay",()=>{
    const row={session_id:"s",bot_id:"b",turn_id:"turn",seq:0,text:""};
    const empty:LiveChats=new Map();
    const clock=(chats:LiveChats)=>conversationReply(chats,session)?.thinkingSince;
    expect(clock(empty)).toBeUndefined();
    const cold=applyActiveStreams(empty,empty,[row],startedAt);
    expect(clock(applyStreamEvent(cold,piece("start",0)))).toBeUndefined();
    const live=applyStreamEvent(empty,piece("start",0));
    expect(clock(live)).toEqual(expect.any(Number));
    expect(clock(applyStreamEvent(live,piece("start",0)))).toBe(clock(live));
    const gap=applyStreamEvent(live,piece("delta",3,{delta:"late"}));
    expect(clock(gap)).toBeUndefined();
    expect(clock(applyActiveStreams(gap,gap,[{...row,seq:3}],startedAt))).toBeUndefined();
    for(const status of ["failed","completed","canceled"])
      expect(clock(applyStreamEvent(live,piece("end",1,{status})))).toBeUndefined();
  });
  it("routes 100 deltas only to the same session and turn",()=>{
    const store=new LiveChatStore();
    store.update(applyStreamEvent(store.current,piece("delta",1,{delta:"first"})));
    let active=0, other=0;
    const body=store.body("s","turn");
    const unsubscribe=body.subscribe(()=>active++);
    store.body("s","retired").subscribe(()=>other++);
    store.body("other","turn").subscribe(()=>other++);
    for(let seq=2;seq<=101;seq++)
      expect(store.update(applyStreamEvent(store.current,piece("delta",seq,{delta:"x"})))).toBe(false);
    expect([active,other,store.current.get("s")?.seq]).toEqual([100,0,101]);
    expect(body.read()).toBe("first"+"x".repeat(100));
    unsubscribe();
    store.update(applyStreamEvent(store.current,piece("snapshot",101,{text:"rewrite"})));
    expect(body.read()).toBe("rewrite");
    expect(active).toBe(100);
  });
  it("shows only a live foreground reply before its first frame and fences stale session summaries",()=>{
    const chats:LiveChats=new Map();
    expect(conversationReply(chats,session)).toMatchObject({turn_id:"turn",reply:""});
    expect(conversationReply(chats,{...session,active_turn_id:null})).toBeUndefined();
    const failed={...session,messages:[{message_id:"u",role:"user" as const,turn_id:"turn",status:"failed" as const,content:"question",created_at:startedAt}]};
    expect(conversationReply(chats,failed)).toBeUndefined();
    const started=applyStreamEvent(chats,piece("start",0));
    const ended=applyStreamEvent(started,piece("end",1,{status:"canceled"}));
    expect(conversationReply(ended,session)).toBeUndefined();
    expect(conversationReply(ended,{...session,active_turn_id:"new"})).toMatchObject({turn_id:"new",reply:""});
    expect(conversationReply(settleLiveChats(ended,ended,workspace),session)).toBeUndefined();
  });
  it("appends each chunk exactly once, retains prefix on a gap, and repairs from an authenticated snapshot",()=>{
    let chats:LiveChats=new Map();
    chats=applyStreamEvent(chats,piece("start",0));
    chats=applyStreamEvent(chats,piece("delta",1,{delta:"Hello "}));
    expect(applyStreamEvent(chats,piece("delta",1,{delta:"Hello "}))).toBe(chats);
    chats=applyStreamEvent(chats,piece("delta",3,{delta:"!"}));
    expect(visibleChat(chats,session)).toMatchObject({text:"Hello ",gap:true});
    chats=applyActiveStreams(chats,chats,[{session_id:"s",bot_id:"b",turn_id:"turn",seq:3,text:"Hello world!"}],startedAt);
    expect(visibleChat(chats,session)).toMatchObject({text:"Hello world!",seq:3,gap:false});
    chats=applyStreamEvent(chats,piece("delta",4,{delta:" ✓"}));
    expect(visibleChat(chats,session)?.text).toBe("Hello world! ✓");
  });
  it("does not regress a live prefix or prematurely clear an end received during a sync",()=>{
    const first=applyStreamEvent(new Map(),piece("start",0));
    const current=applyStreamEvent(first,piece("delta",1,{delta:"partial"}));
    expect(applyActiveStreams(current,first,[],startedAt)).toBe(current);
    const stale=applyActiveStreams(current,first,[{session_id:"s",bot_id:"b",turn_id:"turn",seq:0,text:""}],startedAt);
    expect(stale).toBe(current);
    const noReply=applyStreamEvent(current,piece("end",2,{status:"completed"}));
    expect(conversationReply(noReply,session)).toBeUndefined();
    const ended=applyStreamEvent(current,piece("end",2,{status:"completed",message_id:"final"}));
    expect(settleLiveChats(ended,current,workspace)).toBe(ended);
    expect(visibleChat(ended,session)?.text).toBe("partial");
    const authoritative={...session,active_turn_id:null,status:"idle" as const,messages:[{message_id:"final",turn_id:"turn",role:"assistant" as const,content:"partial",created_at:startedAt}]};
    expect(visibleChat(ended,authoritative)).toBeUndefined();
    const settled=settleLiveChats(ended,ended,{...workspace,sessions:[authoritative]});
    expect(settled.get("s")).toMatchObject({closed:true,text:""});
    expect(applyStreamEvent(settled,piece("delta",3,{delta:"stale"}))).toBe(settled);
  });
  it("clears an ended turn missed during reconnect, but only after a durable refresh",()=>{
    const chats=applyActiveStreams(new Map(),new Map(),[{session_id:"s",bot_id:"b",turn_id:"turn",seq:4,text:"prefix"}],startedAt);
    const missing=applyActiveStreams(chats,chats,[],startedAt);
    expect(missing.get("s")).toMatchObject({ended:true,text:"prefix"});
    const settled=settleLiveChats(missing,missing,{...workspace,sessions:[{...session,status:"idle",active_turn_id:null}]});
    expect(visibleChat(settled,session)).toBeUndefined();
    const newTurn=applyStreamEvent(settled,piece("start",0,{},"next"));
    expect(visibleChat(newTurn,{...session,active_turn_id:"next"})).toMatchObject({turn_id:"next",text:""});
  });
});

it("fences late old end, start, snapshot and deltas after an interrupt has started another turn",()=>{
  let chats=applyStreamEvent(new Map(),piece("start",0));
  chats=applyStreamEvent(chats,piece("delta",1,{delta:"old"}));
  chats=applyStreamEvent(chats,piece("start",0,{},"next"));
  chats=applyStreamEvent(chats,piece("delta",1,{delta:"new"},"next"));
  const later=(event:WorkspaceEvent)=>({...event,occurred_at:"2026-12-08T12:00:05Z"});
  for(const event of [piece("end",2,{status:"canceled",message_id:"stopped"}),piece("delta",3,{delta:"stale"}),piece("snapshot",4,{text:"stale prefix"}),piece("start",0)]) {
    expect(applyStreamEvent(chats,later(event))).toBe(chats);
  }
  const nextSession={...session,active_turn_id:"next",messages:[{message_id:"stopped",turn_id:"turn",role:"assistant" as const,content:"old",interrupted:true,created_at:startedAt}]};
  const nextChat=settleLiveChats(chats,chats,{...workspace,sessions:[nextSession]});
  expect(visibleChat(nextChat,nextSession)).toMatchObject({turn_id:"next",text:"new",seq:1});
  expect(visibleChat(applyStreamEvent(nextChat,piece("end",2,{status:"canceled"},"next")),nextSession)).toBeUndefined();
});

it("keeps the follow-up stream across worker, configuration and stale history updates",()=>{
  const old=applyStreamEvent(new Map(),piece("start",0));
  const canceled=applyStreamEvent(old,piece("end",1,{status:"canceled"}));
  const current={...session,active_turn_id:"follow"};
  const workers=[{...workspace.workers[0],session_id:"s",bot_id:"b",status:"running" as const}];
  const started=applyStreamEvent(canceled,piece("start",0,{},"follow"));
  const waiting=settleLiveChats(started,started,{...workspace,workers,sessions:[current]});
  expect(conversationReply(waiting,current)).toMatchObject({turn_id:"follow",reply:""});
  const live=applyStreamEvent(waiting,piece("delta",1,{delta:"new"},"follow"));
  for(const type of ["bot.updated","node.updated","worker.updated"])
    expect(applyStreamEvent(live,{...piece("start",0),type})).toBe(live);
  const refreshed=settleLiveChats(live,old,{...workspace,workers});
  expect(conversationReply(refreshed,current)).toMatchObject({turn_id:"follow",reply:"new"});
  expect(applyStreamEvent(refreshed,piece("end",2,{status:"canceled"}))).toBe(refreshed);
});

it("fences a late confirmation draft as soon as its split card arrives",()=>{
  const live=applyStreamEvent(applyStreamEvent(new Map(),piece("start",0)),piece("delta",1,{delta:"Confirm?"}));
  const chat={...session,messages:[{message_id:"p",created_at:startedAt,role:"assistant" as const,content:"Plan",activity_turn_id:"turn",
    topic_split:{proposal_id:"p",title:"Plan",context_summary:"Notes",status:"pending" as const}}]};
  expect(conversationReply(live,chat)).toBeUndefined();
  expect(settleLiveChats(live,live,{...workspace,sessions:[chat]}).get(chat.session_id)?.closed).toBe(true);
});
it("keeps public steps separate without restarting thinking or ending the live turn",()=>{
  const steps=["one","two"].map((content,i)=>({message_id:String(i),created_at:startedAt,role:"assistant" as const,content,activity_turn_id:"turn"}));
  const chat={...session,messages:steps};
  const live=applyStreamEvent(new Map(),piece("start",0));
  const current=settleLiveChats(live,live,{...workspace,sessions:[chat]});
  expect(conversationReply(current,chat)?.thinkingSince).toBe(conversationReply(live,session)?.thinkingSince);
  const final=applyStreamEvent(current,piece("delta",1,{delta:"final"}));
  expect(conversationReply(final,chat)?.reply).toBe("final");
  expect(chatMessages([...steps,{...steps[0],message_id:"done",content:"final",activity_turn_id:undefined,turn_id:"turn"}]).map(m=>m.content)).toEqual(["one","two","final"]);
});

describe("conversation order",()=>{
  const current={...session,revision:25,turn_revision:22};
  const start=piece("start",0,{turn_revision:22,started_at:startedAt});
  const fresh=applyStreamEvent(new Map(),start);
  it("discards previously unseen turns even with newer delivery dates, and never crosses Pais",()=>{
    const next=applyStreamEvent(fresh,piece("delta",1,{turn_revision:22,delta:"current",thinking_ms:5140}));
    for(const extra of [{turn_revision:19},{turn_revision:22},{turn_revision:23,bot_id:"other"},{turn_revision:-1},{}]){
      expect(applyStreamEvent(next,{...piece("start",0,extra,"older"),occurred_at:"2030-01-01T00:00:00Z"})).toBe(next);
    }
    const late={bot_id:"b",session_id:"s",turn_id:"old",turn_revision:4,seq:22,text:"wrong"};
    expect(applyActiveStreams(next,next,[late],startedAt)).toBe(next);
    expect(visibleChat(next,current)).toMatchObject({text:"current",thinking_ms:5140});
    expect(visibleChat(next,{...current,bot_id:"other"})).toBeUndefined();
    const stale={...current,turn_revision:20,active_turn_id:"old"};
    expect(settleLiveChats(next,next,{...workspace,sessions:[stale]})).toBe(next);
    const finished={...current,active_turn_id:null};
    expect(visibleChat(next,finished)).toBeUndefined();
    expect(settleLiveChats(next,new Map(),{...workspace,sessions:[finished]}).get("s")?.closed).toBe(true);
  });
  it("uses a server sample on reconnect and only retires waiting for work from this turn",()=>{
    const snapshot={bot_id:"b",session_id:"s",turn_id:"turn",turn_revision:22,seq:0,text:"",started_at:startedAt,waiting_ms:4700};
    const restored=applyActiveStreams(new Map(),new Map(),[snapshot],startedAt);
    const workers=[{...workspace.workers[0],session_id:"s",status:"running" as const}];
    const chat=settleLiveChats(restored,restored,{...workspace,workers,sessions:[current]});
    const since=conversationReply(chat,current)?.thinkingSince;
    expect(performance.now()-since!).toBeGreaterThanOrEqual(4700);
    expect(conversationReply(new Map(),current)).toBeUndefined();
    const next=applyStreamEvent(chat,piece("delta",1,{delta:"answer",turn_revision:22,thinking_ms:5120}));
    expect(conversationReply(next,current)).toMatchObject({thinkingMs:5120,reply:"answer"});
    const blank=applyStreamEvent(next,piece("snapshot",2,{text:"",turn_revision:22}));
    expect(conversationReply(blank,current)).toMatchObject({showedBody:true,thinkingMs:5120});
  });
  it("orders committed messages by session position, including background replies",()=>{
    const old={message_id:"old",created_at:startedAt,position:3,role:"user" as const,content:"A"};
    const next={...old,message_id:"next",position:6,content:"B"};
    const receipt={...old,role:"assistant" as const,position:7,message_id:"receipt",content:"done"};
    expect(chatMessages([receipt,next,old]).map(m=>m.message_id)).toEqual(["old","next","receipt"]);
  });
});
