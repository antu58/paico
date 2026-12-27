import type { Session } from "./models";

export type CollapsedSession = Pick<Session, "session_id" | "last_message_at" | "unread_count" | "status" | "needs_you"> & {
  message_count: number;
  last_message_id?: string;
};

export function collapsedSessionSnapshot(s: Session): CollapsedSession {
  const messages=s.messages.filter(m=>m.role!=="system");
  return {
    session_id: s.session_id, last_message_at: s.last_message_at,
    unread_count: s.unread_count,
    status: s.status, needs_you: s.needs_you,
    message_count: messages.length, last_message_id: messages.at(-1)?.message_id,
  };
}
