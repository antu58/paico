import {describe,it,expect} from "vitest";
import {emptySession,sidebarSessionStatus} from "./sessions";

import {previewSeed} from "./seed";
import {reconcileWorkspace,sameSnapshot,mergeSessionDelta,mergeChatReceipt,mergeMessageChanges} from "./workspaceSync";
describe("SSE snapshot reconciliation",()=>{
 it("keeps a read during a run across stop and late reconnect snapshots",()=>{
   const seed=previewSeed();
   const busy={...seed.sessions[0],revision:5,status:"running" as const,unread_count:2,needs_you:false};
   const read={...busy,revision:6,unread_count:0};
   const stopped={...read,revision:7,status:"idle" as const};
   const state={...seed,sessions:[stopped]};
   for(const stale of [busy,read]){
     const [row]=reconcileWorkspace(state,{...seed,sessions:[stale]}).sessions;
     expect(sidebarSessionStatus(row)).toBe("complete-read");
     expect(row.unread_count).toBe(0);
   }
 });
 it("drops both loaded windows and stale receipts across an offline history clear",()=>{
   const m={message_id:"deleted",position:1,role:"assistant" as const,created_at:"",content:"old"};
   const old={...emptySession("chat","pai"),revision:3,messages:[m],historyFocus:{messages:[m]},next_before_cursor:"past"};
   const next={...emptySession("chat","pai"),revision:9,history_cleared_through:7,messages:[{...m,message_id:"new",position:8}]};
   const updated=mergeMessageChanges(old,next,["new"]);
   expect(updated.messages).toEqual(next.messages);
   expect(updated.historyFocus).toBeUndefined();
   expect(updated.next_before_cursor).toBeUndefined();
   expect(mergeMessageChanges(updated,old)).toBe(updated);
   const state={...previewSeed(),sessions:[updated]};
   expect(mergeChatReceipt(state,old,m)).toBe(state);
 });
 it("keeps paged history only on an overlapping full resync of the same revision",()=>{
   const rows=["earlier","latest"].map(message_id=>({message_id,role:"assistant" as const,created_at:"",content:message_id}));
   const old={...emptySession("chat","pai"),revision:5,messages:rows,next_before_cursor:"older"};
   const snapshot={...old,messages:rows.slice(1),next_before_cursor:"older-page"};
   expect(mergeMessageChanges(old,snapshot)).toEqual(old);
   for (const next of [{...snapshot,revision:6},{...snapshot,messages:[]},{...snapshot,bot_id:"other"}])
     expect(mergeMessageChanges(old,next)).toEqual(next);
 });
 it("never revives a terminal split from a late main or focus edit",()=>{
  const main={...emptySession("main","bot"),is_main:true};
  const split={proposal_id:"p",title:"Plan",context_summary:"Notes",status:"pending" as const};
  const pending={message_id:"p",role:"assistant" as const,created_at:"",content:"Plan",topic_split:split};
  for(const status of ["accepted","declined","expired"] as const) {
    const row={...pending,topic_split:{...split,status,session_id:status==="accepted"?"new":undefined}};
    const old={...main,messages:[row],historyFocus:{messages:[row]}};
    const update={...main,messages:[pending]};
    const edit=mergeMessageChanges(old,update,["p"]);
    expect(edit.messages).toEqual([row]);
    expect(edit.historyFocus?.messages).toEqual([row]);
    expect(mergeMessageChanges(old,update).messages).toEqual([row]);
  }
 });
 it("preserves the loaded window, never regresses sent and applies explicit tombstones",()=>{
  const row=previewSeed().sessions.find(s=>s.messages.length)!;
  const sent={...row.messages[0],role:"user" as const,status:"sent" as const,turn_id:"claimed"};
  const old={...row,messages:[sent],next_before_cursor:"older"};
  const summary={...row,messages:[]};
  expect(mergeMessageChanges(old,summary,[]).messages).toBe(old.messages);
  expect(mergeMessageChanges(old,{...row,messages:[{...sent,status:"queued"}]},[sent.message_id]).messages).toEqual([sent]);
  expect(mergeMessageChanges(old,summary,[sent.message_id])).toMatchObject({messages:[],next_before_cursor:"older"});
 });
 it("keeps the original React state on equivalent ready/heartbeat snapshots",()=>{const state=previewSeed();expect(reconcileWorkspace(state,structuredClone(state))).toBe(state);expect(sameSnapshot({a:1,b:2},{b:2,a:1})).toBe(true);});
 it("updates actual device and session changes while a reply is active",()=>{const previous=previewSeed(),next=structuredClone(previous),session=previous.sessions[0];next.nodes[1].online=false;next.sessions[0].title="server title";const updated=reconcileWorkspace(previous,next);expect(updated).not.toBe(previous);expect(updated.nodes[1].online).toBe(false);expect(updated.sessions[0]).toEqual({...session,title:"server title"});});
 it("keeps a server-side close while the local chat is still streaming", () => {
  const previous = previewSeed(), session = previous.sessions[0], next = structuredClone(previous);
  next.sessions[0].closed_at = "2026-12-09T10:00:00Z";
  const updated = reconcileWorkspace(previous,next).sessions[0];
  expect(updated.closed_at).toBe(next.sessions[0].closed_at);
  expect(updated.messages).toEqual(session.messages);
 });
 it("accepts the server's engine lock and current summary while streaming",()=>{
  const previous=previewSeed(),session=previous.sessions[1],next=structuredClone(previous);
  next.sessions[1].chat_engine="agy";
  next.sessions[1].title="server title";
  const updated=reconcileWorkspace(previous,next);
  expect(updated.sessions[1]).toEqual({...session,chat_engine:"agy",title:"server title"});
  expect(updated.sessions[1].messages).toEqual(session.messages);
 });
});

it("merges durable user rows and collaboration cards once even before the sending response returns", () => {
 const state = previewSeed(), origin = state.sessions[1], next = structuredClone(state);
 const card = {message_id:"collab-card",role:"assistant" as const,created_at:"2026-12-08T00:00:01Z",content:"",
   question_card:{kind:"bot-collaboration",collaboration:{id:"order",kind:"ask" as const,status:"running" as const,
     title:"Review",from_bot_id:origin.bot_id,to_bot_id:"receiver",origin_session_id:origin.session_id,target_session_id:"target"}}};
 const posted = {message_id:"local-user",role:"user" as const,content:"Progress?",created_at:"2026-12-08T00:00:00Z"};
 next.sessions[1].messages.push(posted, card);
 const updated = reconcileWorkspace(state,next);
 expect(updated.sessions[1].messages.filter(m => m.message_id === posted.message_id)).toHaveLength(1);
 expect(updated.sessions[1].messages.at(-1)).toEqual(card);
 next.sessions[1].messages.at(-1)!.question_card!.collaboration!.status = "waiting_user";
 next.sessions[1].needs_you = true;
 const synced = reconcileWorkspace(updated,next);
 expect(synced.sessions[1].needs_you).toBe(true);
 expect(synced.sessions[1].messages.filter(m => m.message_id === card.message_id)).toHaveLength(1);
 expect(synced.sessions[1].messages.at(-1)?.question_card?.collaboration?.status).toBe("waiting_user");
});

it("merges an absent targeted row as a deletion, without dropping other conversations",()=>{
 const state=previewSeed(),[first,...rest]=state.sessions;
 expect(mergeSessionDelta(state.sessions,undefined,[first.session_id])).toEqual(rest);
 expect(mergeSessionDelta(state.sessions,[],[first.session_id])).toEqual(rest);
 expect(mergeSessionDelta(state.sessions,undefined,undefined)).toBe(state.sessions);
});

it("applies explicit answer receipts without dismissing another decision or duplicating the answer",()=>{
 const state=previewSeed(),session=emptySession("answer",state.bots[0].bot_id);
 const question={message_id:"q",role:"assistant" as const,reply_kind:"question" as const,content:"When?",created_at:session.updated_at};
 const answer={message_id:"a",role:"user" as const,content:"Monday",created_at:session.updated_at,quote:{message_id:"q",answered:true}};
 session.messages=[question,{...question,message_id:"other"},answer];
 session.needs_you=true;
 const merged=mergeChatReceipt(state,session,answer).sessions.at(-1)!;
 expect(merged.messages.map(m=>m.card_status)).toEqual(["confirmed",undefined,undefined]);
 expect(merged.needs_you).toBe(true);
 expect(mergeChatReceipt(state,session,{...answer,quote:{message_id:"q"}}).sessions.at(-1)!.messages[0].card_status).toBeUndefined();
});

it("promotes a first receipt once and never overwrites a later durable snapshot",()=>{
 const state=previewSeed(),session=emptySession("a".repeat(32),state.bots[0].bot_id);
 const message={message_id:"first",role:"user" as const,content:"Hello",created_at:session.updated_at};
 const promoted=mergeChatReceipt(state,session,message);
 expect(promoted.sessions.find(row=>row.session_id===session.session_id)?.messages).toEqual([message]);
 expect(mergeChatReceipt(promoted,session,message)).toBe(promoted);
 const latest={...promoted,sessions:promoted.sessions.map(s=>s.session_id===session.session_id?{...s,messages:[message,{...message,message_id:"next"}]}:s)};
 expect(mergeChatReceipt(latest,session,message)).toBe(latest);
});

it("conversation order keeps a newer session after an old receipt, full refresh or delta",()=>{
 const state=previewSeed(),row={...state.sessions[0],revision:42,active_turn_id:null};
 const old={...row,revision:40,status:"running" as const,active_turn_id:"old",updated_at:"2099-01-01T00:00:00Z"};
 state.sessions=[row];
 expect(mergeChatReceipt(state,old)).toBe(state);
 expect(mergeMessageChanges(row,old,[])).toBe(row);
 expect(reconcileWorkspace(state,{...state,sessions:[old]})).toBe(state);
 expect(reconcileWorkspace(state,{...state,sessions:[]} ).sessions).toEqual([]);
});

it("conversation order keeps edits and tombstones inside a historical window without splicing in the tail",()=>{
 const base=previewSeed().sessions.find(s=>s.messages.length)!;
 const [card,removed,latest,future]=["card","removed","latest","future"].map(message_id=>({...base.messages[0],message_id}));
 const current={...base,messages:[latest],historyFocus:{messages:[card,removed],after:"p38"}};
 const edit={...card,content:"changed"};
 const next=mergeMessageChanges(current,{...base,messages:[edit,future]},["card","removed","future"]);
 expect(next.historyFocus).toEqual({messages:[edit],after:"p38"});
 expect(next.messages).toEqual([latest,future]);
});
