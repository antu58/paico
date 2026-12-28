import type { ActiveChatStream, Session, Workspace } from "./models";
import type { WorkspaceEvent } from "./notifications";

export type LiveChat = ActiveChatStream & {
  startedAt: string;
  // Monotonic client time relative to a live start or a server wait sample.
  thinking?: {since:number} | {elapsed:number; restored:boolean};
  ended?: boolean;
  closed?: boolean;
  showedBody?: boolean;
  gap?: boolean;
  highestSeq?: number;
  message_id?: string;
  canceled?: boolean;
  firstDeltaAt?: number;
  endStatus?: string;
  completedAt?: number;
  retired?: readonly string[];
};
export type LiveChats = ReadonlyMap<string, LiveChat>;

// Keep reducer state authoritative. The shell observes membership and phase;
// the leaf subscribes to a single session/turn and reads the latest prefix.
export class LiveChatStore {
  current: LiveChats = new Map();
  private listeners = new Map<string,Set<()=>void>>();
  body(id:string, turn:string) {
    const key=JSON.stringify([id,turn]);
    return {
      read:()=>{const row=this.current.get(id);return row?.turn_id===turn ? row.text : "";},
      subscribe:(listener:()=>void)=>{
        const set=this.listeners.get(key)??new Set();
        set.add(listener);this.listeners.set(key,set);
        return ()=>{set.delete(listener);if(!set.size)this.listeners.delete(key);};
      }
    };
  }
  update(next:LiveChats) {
    const previous=this.current;
    if(previous===next)return false;
    this.current=next;
    let structural=next.size!==previous.size;
    for(const [id,row] of next) {
      const old=previous.get(id);
      if(row===old)continue;
      if(old?.turn_id!==row.turn_id || old.ended!==row.ended || old.closed!==row.closed ||
          old.thinking!==row.thinking || old.thinking_ms!==row.thinking_ms ||
          old.showedBody!==row.showedBody || !!old.text.trim()!==!!row.text.trim()) structural=true;
      else if(old.text!==row.text)this.listeners.get(JSON.stringify([id,row.turn_id]))?.forEach(notify=>notify());
    }
    return structural;
  }
}

function duration(value:unknown): value is number {
  return typeof value==="number" && Number.isSafeInteger(value) && value>=0;
}

// Delivery order, clocks and even turn IDs cannot order two simultaneous
// subscriptions. Only a newer turn of this Pai may replace the current one.
function acceptsTurn(current: LiveChat|undefined, row:ActiveChatStream) {
  if(row.turn_revision!==undefined && (!duration(row.turn_revision) || !row.turn_revision))return false;
  if(!current)return true;
  if(current.bot_id!==row.bot_id || current.retired?.includes(row.turn_id))return false;
  if(current.turn_revision===undefined)return true;
  if(row.turn_revision===undefined)return false;
  return current.turn_id===row.turn_id ? current.turn_revision===row.turn_revision : current.turn_revision<row.turn_revision;
}

export function streamEvent(event: WorkspaceEvent): LiveChat | undefined {
  const p=event.payload;
  if(!["chat.stream.start","chat.stream.delta","chat.stream.snapshot","chat.stream.end"].includes(event.type)
    ||typeof p.session_id!=="string"||!p.session_id||p.session_id!==event.resource_id
    ||typeof p.bot_id!=="string"||!p.bot_id||typeof p.turn_id!=="string"||!p.turn_id
    ||typeof p.seq!=="number"||!Number.isSafeInteger(p.seq)||p.seq<0)return;
  if(event.type==="chat.stream.delta"&&typeof p.delta!=="string")return;
  if(event.type==="chat.stream.snapshot"&&typeof p.text!=="string")return;
  if(p.turn_revision!==undefined && !duration(p.turn_revision))return;
  return {session_id:p.session_id,bot_id:p.bot_id,turn_id:p.turn_id,seq:p.seq,
    turn_revision:p.turn_revision,
    ...(duration(p.thinking_ms)?{thinking_ms:p.thinking_ms}:{}),
    ...(duration(p.waiting_ms)?{waiting_ms:p.waiting_ms}:{}),
    text:event.type==="chat.stream.delta"?p.delta as string:event.type==="chat.stream.snapshot"?p.text as string:"",
    startedAt:typeof p.started_at==="string"?p.started_at:event.occurred_at,ended:event.type==="chat.stream.end",canceled:event.type==="chat.stream.end"&&p.status==="canceled",
    ...(event.type==="chat.stream.end" ? {endStatus: typeof p.status==="string"?p.status:"unknown",
      completedAt:p.status==="completed"?Date.now():undefined} : {}),
    ...(event.type==="chat.stream.delta"&&p.delta ? {firstDeltaAt:Date.now()} : {}),
    message_id:typeof p.message_id==="string"?p.message_id:undefined};
}

function put(chats: LiveChats, next: LiveChat): LiveChats {
  const previous=chats.get(next.session_id);
  if(previous&&previous.turn_id!==next.turn_id)
    next={...next,retired:[...(previous.retired??[]),previous.turn_id].slice(-128)};
  if (!next.closed && (next.text.trim() || next.thinking_ms!==undefined || (previous?.turn_id === next.turn_id && previous.showedBody)))
    next = {...next, showedBody: true};
  if(next.thinking && (next.showedBody || next.ended || next.gap ||
    (previous?.turn_id===next.turn_id && next.seq>previous.seq+1)))
    next={...next,thinking:undefined};
  const map=new Map(chats);
  map.delete(next.session_id);map.set(next.session_id,next);
  // Closed turns are short tombstones for late Pub/Sub fragments. They retain
  // no transcript and are bounded independently of the active sessions.
  if(map.size>512)for(const [key,value] of map){if(value.closed){map.delete(key);if(map.size<=512)break;}}
  return map;
}

export function pauseThinking(chats:LiveChats, now=performance.now()):LiveChats {
  let next:Map<string,LiveChat>|undefined;
  for(const [id,row] of chats) {
    const clock=row.thinking;
    if(!clock)continue;
    const elapsed="since" in clock ? now-clock.since : clock.elapsed;
    (next??=new Map(chats)).set(id,{...row,thinking:{elapsed,restored:false}});
  }
  return next??chats;
}

export function applyStreamEvent(chats: LiveChats, event: WorkspaceEvent, connected=true): LiveChats {
  const next=streamEvent(event);
  if(!next)return chats;
  const existing=chats.get(next.session_id);
  if(!acceptsTurn(existing,next))return chats;
  if(existing?.turn_id===next.turn_id){
    if(next.seq<existing.seq)return chats;
    // The transcript can settle before the explicit end event. Record its
    // actual outcome once, without reopening the closed stream.
    if(event.type==="chat.stream.end"&&!existing.endStatus){
      const closed=existing.closed||next.canceled||(next.endStatus==="completed"&&!next.message_id);
      return put(chats,{...existing,...next,text:closed?"":existing.text,closed,startedAt:existing.startedAt,gap:false});
    }
    if(existing.closed||existing.ended)return chats;
    if(event.type==="chat.stream.snapshot")return put(chats,{...existing,...next,startedAt:existing.startedAt,gap:(existing.highestSeq??0)>next.seq});
    if(event.type!=="chat.stream.delta"||next.seq<=existing.seq)return chats;
    if(next.seq!==existing.seq+1)return existing.highestSeq!==undefined&&next.seq<=existing.highestSeq?chats:put(chats,{...existing,gap:true,highestSeq:next.seq});
    return put(chats,{...existing,text:existing.text+next.text,thinking_ms:existing.thinking_ms??next.thinking_ms,
      firstDeltaAt:existing.firstDeltaAt??(!existing.text?next.firstDeltaAt:undefined),seq:next.seq,gap:(existing.highestSeq??0)>next.seq});
  }
  // A late end/delta carries its own arrival timestamp, not its turn's
  // start time. Never let a different turn finish or replace this prefix.
  // A new start or an authenticated stream snapshot can advance the turn.
  if(event.type==="chat.stream.end")return chats;
  if(existing && next.turn_revision===undefined) {
    if(!existing.ended&&!existing.closed&&event.type!=="chat.stream.start")return chats;
    if(Date.parse(next.startedAt)<Date.parse(existing.startedAt))return chats;
  }
  if(event.type==="chat.stream.delta"&&next.seq!==1)return put(chats,{...next,seq:0,text:"",firstDeltaAt:undefined,gap:true,highestSeq:next.seq});
  if(connected && event.type==="chat.stream.start" && next.seq===0)next.thinking={since:performance.now()-(next.waiting_ms??0)};
  return put(chats,next);
}

/** Restore a new subscriber's prefix without overwriting events received while
 * the request was in flight. Missing unchanged turns need a final sync. */
export function applyActiveStreams(chats:LiveChats, before:LiveChats, snapshots:ActiveChatStream[], at:string, connected=true):LiveChats {
  let next=chats;
  const seen=new Set<string>();
  for(const row of snapshots){
    if(!row||typeof row.session_id!=="string"||!row.session_id||typeof row.bot_id!=="string"||
      typeof row.turn_id!=="string"||!row.turn_id||!Number.isSafeInteger(row.seq)||row.seq<0||typeof row.text!=="string")continue;
    seen.add(row.session_id);
    const existing=next.get(row.session_id);
    if(!acceptsTurn(existing,row))continue;
    if(existing?.turn_id===row.turn_id){
      if(existing.closed||existing.ended||row.seq<existing.seq)continue;
    }else if(existing && row.turn_revision===undefined && existing!==before.get(row.session_id))continue;
    const highestSeq=existing?.turn_id===row.turn_id?existing.highestSeq:undefined;
    const same=existing?.turn_id===row.turn_id && existing.bot_id===row.bot_id && row.seq===existing.seq;
    let thinking=same?existing.thinking:undefined;
    // A matching stream alone cannot rule out a pending decision. Wait for
    // the session refresh scheduled after this snapshot before resuming.
    if(connected && duration(row.waiting_ms) && row.thinking_ms===undefined && !row.text.trim())
      thinking={since:performance.now()-row.waiting_ms};
    else if(connected && thinking && "elapsed" in thinking && existing===before.get(row.session_id))
      thinking={...thinking,restored:true};
    const prior=existing?.turn_id===row.turn_id ? existing : undefined;
    next=put(next,{...row,thinking,retired:prior?.retired,startedAt:prior?.startedAt??row.started_at??at,
      thinking_ms:prior?.thinking_ms??row.thinking_ms,firstDeltaAt:prior?.firstDeltaAt,highestSeq,gap:(highestSeq??0)>row.seq});
  }
  for(const [id,old] of before){
    if(!seen.has(id)&&!old.closed&&!old.ended&&next.get(id)===old)next=put(next,{...old,ended:true,gap:false});
  }
  return next;
}

const completed = new WeakMap<Session["messages"], {turns:Set<string>; replies:Set<string>}>();

export function persistedTurn(session:Session|undefined, stream:Pick<LiveChat,"turn_id"|"message_id">):boolean {
  if(!session)return false;
  let index=completed.get(session.messages);
  if(!index){
    const turns=new Set<string>(), replies=new Set<string>(), parents=new Set<string>();
    for(const m of session.messages){
      if(m.role==="assistant" && m.activity_turn_id && m.topic_split?.proposal_id===m.message_id)turns.add(m.activity_turn_id);
      if(m.role!=="assistant"||m.task_card||m.activity_turn_id||m.question_card?.kind==="bot-collaboration"||
        m.question_card?.kind==="agent-approval"||m.question_card?.kind==="workspace-action")continue;
      replies.add(m.message_id);
      if(m.turn_id)turns.add(m.turn_id);
      if(m.reply_to_message_id)parents.add(m.reply_to_message_id);
    }
    for(const m of session.messages)
      if(m.role==="user"&&m.turn_id&&(m.status==="failed"||parents.has(m.message_id)))turns.add(m.turn_id);
    index={turns,replies};
    completed.set(session.messages,index);
  }
  return index.turns.has(stream.turn_id)||!!stream.message_id&&index.replies.has(stream.message_id);
}

export function suppressWaitingRow(session:Session, turn:string) {
  return session.messages.some(m=>
    (m.activity_turn_id===turn && (m.tool_steps?.length || (m.role==="assistant" && !m.question_card && !m.task_card && !!m.content.trim()))) ||
    ((m.turn_id===turn || m.activity_turn_id===turn) && !m.card_status &&
      (m.execution_route || m.task_card?.kind==="request" || (m.question_card && m.question_card.kind!=="bot-collaboration"))));
}

function superseded(session:Session, stream:LiveChat) {
  if(stream.bot_id!==session.bot_id)return true;
  if(session.turn_revision===undefined || stream.turn_revision===undefined)return false;
  return session.turn_revision>stream.turn_revision ||
    session.turn_revision===stream.turn_revision && session.active_turn_id!==stream.turn_id;
}

// Once an authoritative refresh fences the stream, drop its text and keep only
// a bounded tombstone. The caller supplies the streams seen before the request,
// so a response from before a new turn started cannot accidentally clear it.
export function settleLiveChats(chats:LiveChats, before:LiveChats, workspace:Workspace):LiveChats {
  if(workspace.offline)return chats;
  let result=chats;
  const sessions=new Map(workspace.sessions.map(s=>[s.session_id,s]));
  for(const [id,stream] of chats){
    if(stream.closed)continue;
    const session=sessions.get(id);
    if(session?.bot_id===stream.bot_id && (session.turn_revision??0)<(stream.turn_revision??0))continue;
    const observed=before.get(id);
    const requested=observed?.turn_id===stream.turn_id;
    if((session && superseded(session,stream)) || persistedTurn(session,stream)||(requested&&(!session||observed?.ended||
      (session.active_turn_id!==undefined&&session.active_turn_id!==stream.turn_id))))
      result=put(result,{...stream,text:"",ended:true,closed:true,gap:false});
    else if(stream.thinking && session) {
      if(suppressWaitingRow(session,stream.turn_id))
        result=put(result,{...stream,thinking:undefined});
      else if(observed===stream && "elapsed" in stream.thinking && stream.thinking.restored && session.active_turn_id===stream.turn_id)
        result=put(result,{...stream,thinking:{since:performance.now()-stream.thinking.elapsed}});
    }
  }
  return result;
}

export function visibleChat(chats:LiveChats, session?:Session):LiveChat|undefined {
  if(!session)return;
  const stream=chats.get(session.session_id);
  return stream&&!stream.closed&&!superseded(session,stream)&&!persistedTurn(session,stream)?stream:undefined;
}

// The session summary can precede the start frame or lag behind the end.
export function conversationReply(chats: LiveChats, session?: Session) {
  if (!session || session.historyFocus) return;
  const stream = visibleChat(chats, session);
  const active = session.active_turn_id;
  if (stream && (!stream.ended || !active || active === stream.turn_id)) {
    return {session_id: session.session_id, turn_id: stream.turn_id, ended: stream.ended,
      reply: stream.text, showedBody: stream.showedBody, thinkingMs:stream.thinking_ms,
      thinkingSince: active===stream.turn_id && stream.bot_id===session.bot_id && stream.thinking && "since" in stream.thinking
        ? stream.thinking.since : undefined};
  }
  const last = chats.get(session.session_id);
  if (!active || last?.turn_id === active || last?.retired?.includes(active) || persistedTurn(session, {turn_id: active})) return;
  if(session.turn_revision!==undefined && !session.messages.some(m=>m.role==="user" && m.turn_id===active))return;
  return {session_id: session.session_id, turn_id: active, reply: ""};
}
