import { useReducer, useMemo } from "react";
import type { Attachment, LocalFileRef, Session, ReplyTarget } from "./models";
import { chatID } from "./chatDrafts";

type Intent = {
  bot_id: string;
  lazySession: boolean;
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
  failed: false | "offline" | "unconfirmed" | "hostOffline";
};

// Never put provisional messages in a workspace snapshot or match by content.
// Map order keeps every unacknowledged send at the tail, including during a reply.
export function useLocalChatTurns(account?:string) {
  const turns = useMemo(()=>new Map<string, LocalTurn>(),[account]);
  const [, render] = useReducer((n: number) => n + 1, 0);
  const outstanding = (id:string) => [...turns.values()].filter(t => t.session_id === id);
  function finish(turn:LocalTurn) {
    if (turns.get(turn.clientMessageId) !== turn) return;
    turns.delete(turn.clientMessageId);
    render();
  }
  function accepted(turn:LocalTurn, messageId:string) {
    turn.accepted = messageId;
    finish(turn);
  }
  return {
    begin(intent:Intent, retry?:LocalTurn, replyKey?:string) {
      if (replyKey) retry = turns.get(replyKey);
      if (retry && (!retry.failed || turns.get(retry.clientMessageId) !== retry)) return;
      const turn:LocalTurn = {...intent, clientMessageId:retry?.clientMessageId ?? replyKey ?? chatID(),
        startedAt:retry?.startedAt ?? new Date().toISOString(), controller:new AbortController(), failed:false};
      turns.set(turn.clientMessageId, turn);
      render();
      return turn;
    },
    accepted, finish,
    fail(turn:LocalTurn, reason:LocalTurn["failed"]="unconfirmed") {
      if (!turn.accepted && !turn.controller.signal.aborted) { turn.failed = reason; render(); }
    },
    observe(sessions:Session[]) {
      if (!turns.size) return;
      for (const session of sessions) for (const m of session.messages) {
        const turn = m.role === "user" && m.client_message_id && turns.get(m.client_message_id);
        if (turn && turn.bot_id === session.bot_id && turn.session_id === session.session_id && turn.reply?.id===m.quote?.message_id) accepted(turn, m.message_id);
      }
    },
    visible(session:Session) {
      return outstanding(session.session_id).filter(t => t.bot_id === session.bot_id && !session.messages.some(m =>
        m.role === "user" && m.client_message_id === t.clientMessageId && m.quote?.message_id===t.reply?.id));
    },
    reservedAttachments(id:string) {
      return new Set(outstanding(id).flatMap(t => t.attachments.map(a => a.id)));
    },
    pending(id:string) { return outstanding(id).find(t => !t.failed); },
    has(id:string) { return outstanding(id).length > 0; },
    sessionIds() { return [...turns.values()].map(t => t.session_id); },
    abort(id?:string) {
      for (const turn of turns.values()) {
        if (id !== undefined && id !== turn.session_id) continue;
        finish(turn);
        turn.controller.abort();
      }
    },
  };
}
