import { useReducer, useRef } from "react";
import type { Attachment, LocalFileRef, Session, ReplyTarget } from "./models";
import { chatID } from "./chatDrafts";

type Intent = {
  reply?: ReplyTarget;
  session_id: string;
  content: string;
  attachments: Attachment[];
  local_files: LocalFileRef[];
  agent_id: string;
  dispatch?: boolean;
  project_id?: string;
  delivery: "queue" | "interrupt" | "enqueue";
};
export type LocalTurn = Intent & {
  controller: AbortController;
  clientMessageId: string;
  startedAt: string;
  accepted?: string;
  failed: boolean;
};

// Never put provisional messages in a workspace snapshot or match by content.
// Map order keeps every unacknowledged send at the tail, including during a reply.
export function useLocalChatTurns() {
  const turns = useRef(new Map<string, LocalTurn>());
  const [, render] = useReducer((n: number) => n + 1, 0);
  const outstanding = (id:string) => [...turns.current.values()].filter(t => t.session_id === id);
  function finish(turn:LocalTurn) {
    if (turns.current.get(turn.clientMessageId) !== turn) return;
    turns.current.delete(turn.clientMessageId);
    render();
  }
  function accepted(turn:LocalTurn, messageId:string) {
    turn.accepted = messageId;
    finish(turn);
  }
  return {
    begin(intent:Intent, retry?:LocalTurn, replyKey?:string) {
      if (retry && (!retry.failed || turns.current.get(retry.clientMessageId) !== retry)) return;
      if(replyKey && turns.current.has(replyKey))return;
      const turn:LocalTurn = {...intent, clientMessageId:retry?.clientMessageId ?? replyKey ?? chatID(),
        startedAt:retry?.startedAt ?? new Date().toISOString(), controller:new AbortController(), failed:false};
      turns.current.set(turn.clientMessageId, turn);
      render();
      return turn;
    },
    accepted, finish,
    fail(turn:LocalTurn) {
      if (!turn.accepted && !turn.controller.signal.aborted) { turn.failed = true; render(); }
    },
    observe(sessions:Session[]) {
      if (!turns.current.size) return;
      for (const session of sessions) for (const m of session.messages) {
        const turn = m.role === "user" && m.client_message_id && turns.current.get(m.client_message_id);
        if (turn && turn.session_id === session.session_id && (!turn.reply || turn.reply.id===m.quote?.message_id)) accepted(turn, m.message_id);
      }
    },
    visible(session:Session) {
      return outstanding(session.session_id).filter(t => !session.messages.some(m =>
        m.role === "user" && m.client_message_id === t.clientMessageId));
    },
    reservedAttachments(id:string) {
      return new Set(outstanding(id).flatMap(t => t.attachments.map(a => a.id)));
    },
    pending(id:string) { return outstanding(id).find(t => !t.failed); },
    has(id:string) { return outstanding(id).length > 0; },
    sessionIds() { return [...turns.current.values()].map(t => t.session_id); },
    abort(id?:string) {
      for (const turn of turns.current.values()) {
        if (id !== undefined && id !== turn.session_id) continue;
        finish(turn);
        turn.controller.abort();
      }
    },
  };
}
