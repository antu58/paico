import type {Workspace,Session,Message} from "./models";
import { reconcileResources } from "./messageResources";

// Snapshot equality ignores object insertion order but preserves array order.
// A heartbeat or reconnect that carries no new facts must not replace state.
export function sameSnapshot(a:unknown,b:unknown):boolean{
 if(Object.is(a,b))return true;
 if(a===null||b===null||typeof a!=="object"||typeof b!=="object")return false;
 if(Array.isArray(a)||Array.isArray(b))return Array.isArray(a)&&Array.isArray(b)&&a.length===b.length&&a.every((v,i)=>sameSnapshot(v,b[i]));
 const x=a as Record<string,unknown>,y=b as Record<string,unknown>,keys=Object.keys(x);
 return keys.length===Object.keys(y).length&&keys.every(k=>Object.hasOwn(y,k)&&sameSnapshot(x[k],y[k]));
}
// Durable snapshots replace transcripts even during an outstanding send.
// Only transient bubbles belong to the local request; queue transitions and
// final/interrupted assistant rows must not wait for its HTTP response.
export function reconcileWorkspace(previous:Workspace|null,next:Workspace):Workspace {
 if(!previous)return next;
 if(previous.account && previous.account.user_id===next.account?.user_id && previous.sessions!==next.sessions)
   next={...next,sessions:reconcileResources(previous.sessions,next.sessions)};
 if(sameSnapshot(previous,next))return previous;
 // Background updates to other domains should not reload an open CLI catalog.
 if(next.cloud_setup && next.cloud_setup!==previous.cloud_setup && sameSnapshot(previous.cloud_setup,next.cloud_setup))
   return {...next,cloud_setup:previous.cloud_setup};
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
 const row={...existing,...authoritative,
   messages:message?[...(existing?.messages??authoritative.messages).filter(m=>m.message_id!==message.message_id),message]:
    existing?.messages??authoritative.messages};
 return {...state,sessions:[...state.sessions.filter(s=>s.session_id!==row.session_id),row]};
}
