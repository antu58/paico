import { useReducer, useRef } from "react";
import type { Attachment, LocalFileRef, Session } from "./models";

type LocalTurn = {
  session_id: string;
  controller: AbortController;
  clientMessageId:string;
  user: string;
  attachments: Attachment[];
  local_files: LocalFileRef[];
  startedAt: string;
  accepted?: string;
};

/** HTTP requests can overlap, but only the first unacknowledged foreground
 * request has an optimistic bubble. Durable rows and stream turn IDs own UI
 * as soon as they arrive, even while the original synchronous POST is pending. */
export function useLocalChatTurns() {
  const turns = useRef(new Set<LocalTurn>());
  const [, render] = useReducer((n: number) => n + 1, 0);
  function accepted(turn:LocalTurn,messageId:string) {
    if(turn.accepted)return;
    turn.accepted=messageId;
    render();
  }
  return {
    begin(session:Session, user: string, attachments: Attachment[],clientMessageId:string,local_files:LocalFileRef[]=[]) {
      const turn: LocalTurn = {session_id:session.session_id, user, attachments,local_files,clientMessageId, startedAt:new Date().toISOString(), controller:new AbortController()};
      turns.current.add(turn);
      render();
      return turn;
    },
    accepted,
    observe(sessions:Session[]) {
      // A 200 request is acknowledged through SSE long before its HTTP reply.
      // Match each new durable user row at most once among outstanding requests.
      const claimed=new Set([...turns.current].map(t=>t.accepted).filter(Boolean));
      for(const turn of turns.current) {
        if(turn.accepted)continue;
        const message=sessions.find(s=>s.session_id===turn.session_id)?.messages.find(m=>m.role==="user"&&!claimed.has(m.message_id)&&m.client_message_id===turn.clientMessageId);
        if(message){claimed.add(message.message_id);accepted(turn,message.message_id);}
      }
    },
    reservedAttachments(id:string) {
      return new Set([...turns.current].filter(t=>t.session_id===id&&!t.accepted).flatMap(t=>t.attachments.map(a=>a.id)));
    },
    pending(id:string) {
      return [...turns.current].find(t=>t.session_id===id&&!t.accepted);
    },
    finish(turn: LocalTurn) {
      if (turns.current.delete(turn)) render();
    },
    abort(id?: string) {
      for (const turn of turns.current) {
        if (id !== undefined && id !== turn.session_id) continue;
        turns.current.delete(turn);
        turn.controller.abort();
      }
      render();
    },
  };
}
