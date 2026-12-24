import type {Workspace,Session,Message,Bot} from "./models";
import { reconcileResources } from "./messageResources";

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
 if(previous.account && previous.account.user_id===next.account?.user_id && previous.sessions!==next.sessions)
   next={...next,sessions:reconcileResources(previous.sessions,next.sessions)};
 // Device details subscribe directly to the committed probes. Do not repaint
 // conversations for telemetry when membership and all other facts are equal.
 if(deviceStore && previous.nodes!==next.nodes && previous.nodes.length===next.nodes.length &&
    next.nodes.every((node,i)=>node===previous.nodes[i] ||
      sameSnapshot({...node,agent_probes:previous.nodes[i].agent_probes},previous.nodes[i])))
   next={...next,nodes:previous.nodes};
 if(sameSnapshot(previous,next))return previous;
 return next;
}

export function mergeMessageChanges(old: Session | undefined, row: Session, changed?: string[]): Session {
 if (!changed) return row;
 const base = old?.messages ?? [];
 const updates = new Map(row.messages.map(m => [m.message_id,m]));
 const removed = new Set(changed);
 const messages = !changed.length ? base : base.flatMap(m => {
   if (!removed.has(m.message_id)) return [m];
   const update = updates.get(m.message_id);
   updates.delete(m.message_id);
   if (m.status==="sent" && update?.status==="queued") return [m];
   return update ? [update] : [];
 }).concat([...updates.values()]);
 return {...row, messages, history_pending:old ? old.history_pending : true, next_before_cursor:old?.next_before_cursor};
}

/** A targeted delta can explicitly invalidate a session without a replacement row. */
export function mergeSessionDelta(previous:Session[], rows:Session[]|undefined, ids:string[]|undefined):Session[] {
 if(ids)return [...previous.filter(s=>!ids.includes(s.session_id)),...(rows||[])];
 return rows??previous;
}

/** A receipt is durable, but a later SSE transcript always wins. */
export function mergeChatReceipt(state:Workspace, authoritative:Session, message?:Message):Workspace {
 const existing=state.sessions.find(s=>s.session_id===authoritative.session_id);
 if(existing&&(existing.messages.some(m=>m.message_id===message?.message_id||
   message?.role==="user"&&message.client_message_id&&m.role==="user"&&m.client_message_id===message.client_message_id)||
   Date.parse(existing.updated_at)>Date.parse(authoritative.updated_at)))return state;
 const messages=existing?.messages??authoritative.messages.filter(m=>m.message_id!==message?.message_id);
 const answered=message?.role==="user" && message.quote?.answered && message.quote.message_id;
 const history=answered ? messages.map(m=>m.message_id===answered && m.reply_kind==="question" && !m.card_status
   ? {...m,card_status:"confirmed" as const} : m) : messages;
 const row={...existing,...authoritative,messages:message?[...history,message]:history};
 return {...state,sessions:[...state.sessions.filter(s=>s.session_id!==row.session_id),row]};
}
