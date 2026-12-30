import type {Workspace,Session,Message,Bot} from "./models";
import { reconcileResources } from "./messageResources";
import {keepDecisions,knownSplit} from "./topics";

const botFields = new Set<keyof Bot>([
  "bot_id","host_node_id","setup_status","setup_error","kind","role_type","deleting_at","last_node_id","last_engine",
  "name","summary","avatar","avatar_file_id","avatar_filename","color","soul","skill_ids","connectors",
  "chat_engine","chat_model","chat_thinking",
]);

// Keep identity for clean rows. Old snapshots must not reintroduce removed fields.
function cleanRow<T extends object>(row: T, fields: Set<keyof T>): T {
  const keys = Object.keys(row) as (keyof T)[];
  if (keys.every(key => fields.has(key))) return row;
  return Object.fromEntries(keys.filter(key => fields.has(key)).map(key => [key,row[key]])) as T;
}
export const cleanBot = (bot: Bot) => cleanRow(bot,botFields);

function cleanRows<T extends object>(rows:T[], fields:Set<keyof T>):T[] {
  const clean = rows.map(row => cleanRow(row,fields));
  return clean.every((row,i) => row === rows[i]) ? rows : clean;
}
export function cleanWorkspace<T extends Workspace>(state: T): T {
  const bots = cleanRows(state.bots,botFields);
  return bots===state.bots ? state : {...state,bots};
}

// Snapshot equality ignores object insertion order but preserves array order.
// A heartbeat or reconnect that carries no new facts must not replace state.
export function sameSnapshot(a:unknown,b:unknown):boolean{
 if(Object.is(a,b))return true;
 if(a===null||b===null||typeof a!=="object"||typeof b!=="object")return false;
 if(Array.isArray(a)||Array.isArray(b))return Array.isArray(a)&&Array.isArray(b)&&a.length===b.length&&a.every((v,i)=>sameSnapshot(v,b[i]));
 const x=a as Record<string,unknown>,y=b as Record<string,unknown>,keys=Object.keys(x);
 return keys.length===Object.keys(y).length&&keys.every(k=>Object.hasOwn(y,k)&&sameSnapshot(x[k],y[k]));
}
export function shareRows<T>(before:T[],after:T[],key:(row:T)=>string) {
 if(before===after)return before;
 const old=new Map(before.map(row=>[key(row),row]));
 const rows=after.map(row=>{
   const previous=old.get(key(row));
   return previous && sameSnapshot(previous,row) ? previous : row;
 });
 return rows.length===before.length && rows.every((row,i)=>row===before[i]) ? before : rows;
}
// Durable snapshots replace transcripts even during an outstanding send.
// Only transient bubbles belong to the local request; queue transitions and
// final/interrupted assistant rows must not wait for its HTTP response.
export function reconcileWorkspace(previous:Workspace|null,next:Workspace,deviceStore=false):Workspace {
 next=cleanWorkspace(next);
 if(!previous)return next;
 if(previous.account && previous.account.user_id===next.account?.user_id && previous.sessions!==next.sessions){
   const known=new Map(previous.sessions.map(s=>[s.session_id,s]));
   const rows=next.sessions.map(row=>{
     const saved=known.get(row.session_id);
     return saved && isOlder(row,saved) ? saved : row;
   });
   next={...next,sessions:reconcileResources(previous.sessions,rows)};
 }
 // Device details subscribe directly to the committed probes. Do not repaint
 // conversations for telemetry when membership and all other facts are equal.
 if(deviceStore && previous.nodes!==next.nodes && previous.nodes.length===next.nodes.length &&
    next.nodes.every((node,i)=>node===previous.nodes[i] ||
      sameSnapshot({...node,agent_probes:previous.nodes[i].agent_probes},previous.nodes[i])))
   next={...next,nodes:previous.nodes};
 if(sameSnapshot(previous,next))return previous;
 return next;
}

function isOlder(next:Session, current:Session) {
  return next.bot_id === current.bot_id && (!current.created_at || !next.created_at || current.created_at===next.created_at) && current.revision !== undefined &&
    (next.revision === undefined || next.revision < current.revision);
}

export function mergeMessageChanges(old: Session | undefined, row: Session, changed?: string[]): Session {
  if (old && isOlder(row, old)) return old;
  // A delta may omit every old message ID, including the loaded focus page.
  if(old && (old.created_at && row.created_at && old.created_at!==row.created_at ||
    (row.history_cleared_through??0)>(old.history_cleared_through??0)))return row;
  if(old?.is_main && row.is_main && old.bot_id===row.bot_id && old.session_id===row.session_id && old.user_id===row.user_id) {
    const messages=keepDecisions(row.messages,id=>knownSplit(old,id));
    if(messages!==row.messages)row={...row,messages};
  }
  if (!changed) {
    // An equal revision is the only full snapshot that cannot hide earlier
    // edits or deletions. Keep its loaded prefix and cursor, not stale tail rows.
    if (old && row.revision !== undefined && row.revision === old.revision && row.next_before_cursor &&
        row.session_id === old.session_id && row.user_id === old.user_id && row.bot_id === old.bot_id) {
      const start = old.messages.findIndex(m=>m.message_id === row.messages[0]?.message_id);
      if (start > 0) return {...row, messages:[...old.messages.slice(0,start), ...row.messages],
        next_before_cursor:old.next_before_cursor, historyFocus:old.historyFocus};
    }
    return row;
  }
  const updates = new Map(row.messages.map(m => [m.message_id, m]));
  const changedIds = new Set(changed);
  const loaded = new Set<string>();
  function update(page: Message[]) {
    if (!changedIds.size) return page;
    return page.flatMap(message => {
      if (!changedIds.has(message.message_id)) return [message];
      loaded.add(message.message_id);
      const edit = updates.get(message.message_id);
      if (message.status === "sent" && edit?.status === "queued") return [message];
      return edit ? [edit] : [];
    });
  }
  const focus = old?.historyFocus;
  const historyFocus = focus && {...focus, messages:update(focus.messages)};
  const messages = update(old?.messages ?? []);
  for (const [id, message] of updates) {
    if (!loaded.has(id) && changedIds.has(id)) messages.push(message);
  }
  return {...row, messages, historyFocus, history_pending:old ? old.history_pending : true, next_before_cursor:old?.next_before_cursor};
}

/** A targeted delta can explicitly invalidate a session without a replacement row. */
export function mergeSessionDelta(previous:Session[], rows:Session[]|undefined, ids:string[]|undefined):Session[] {
 if(ids)return [...previous.filter(s=>!ids.includes(s.session_id)),...(rows||[])];
 return rows??previous;
}

/** A receipt is durable, but a later SSE transcript always wins. */
export function mergeChatReceipt(state:Workspace, authoritative:Session, message?:Message):Workspace {
 const existing=state.sessions.find(s=>s.session_id===authoritative.session_id);
 if(existing&&(existing.bot_id!==authoritative.bot_id ||
   existing.created_at && authoritative.created_at && existing.created_at!==authoritative.created_at ||
   existing.history_cleared_through && (message?.position??authoritative.revision??0)<=existing.history_cleared_through || isOlder(authoritative,existing) ||
   existing.messages.some(m=>m.message_id===message?.message_id||
   message?.role==="user"&&message.client_message_id&&m.role==="user"&&m.client_message_id===message.client_message_id)||
   existing.revision===undefined && Date.parse(existing.updated_at)>Date.parse(authoritative.updated_at)))return state;
 const messages=existing?.messages??authoritative.messages.filter(m=>m.message_id!==message?.message_id);
 const answered=message?.role==="user" && message.quote?.answered && message.quote.message_id;
 const history=answered ? messages.map(m=>m.message_id===answered && m.reply_kind==="question" && !m.card_status
   ? {...m,card_status:"confirmed" as const} : m) : messages;
 const row={...existing,...authoritative,messages:message?[...history,message]:history};
 return {...state,sessions:[...state.sessions.filter(s=>s.session_id!==row.session_id),row]};
}
