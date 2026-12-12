import type { Session } from "./models";

export type CollapsedSession = Pick<Session, "session_id" | "last_message_at" | "unread_count" | "has_unread" | "status" | "needs_you"> & {
  message_count: number;
  last_message_id?: string;
};

export function collapsedSessionSnapshot(s: Session): CollapsedSession {
  const messages=s.messages.filter(m=>m.role!=="system");
  return {
    session_id: s.session_id, last_message_at: s.last_message_at,
    unread_count: s.unread_count, has_unread: s.has_unread,
    status: s.status, needs_you: s.needs_you,
    message_count: messages.length, last_message_id: messages.at(-1)?.message_id,
  };
}

/** New activity restores the row; falling attention states update the baseline
 * so a later transition back to running/unread/needs-you also restores it. */
export function reconcileCollapsedSessions(records: CollapsedSession[], sessions: readonly Session[]): CollapsedSession[] {
  if (!records.length) return records;
  const byId = new Map(sessions.map(s => [s.session_id, s]));
  let changed = false;
  const next = records.flatMap(previous => {
    const session = byId.get(previous.session_id);
    if (!session) { changed = true; return []; }
    const current = collapsedSessionSnapshot(session);
    if (Date.parse(current.last_message_at) > Date.parse(previous.last_message_at) ||
        current.message_count > previous.message_count ||
        (current.message_count >= previous.message_count && current.last_message_id && current.last_message_id !== previous.last_message_id) ||
        current.unread_count > previous.unread_count ||
        (current.has_unread && !previous.has_unread) ||
        (current.status === "running" && previous.status !== "running") ||
        (current.needs_you && !previous.needs_you)) {
      changed = true;
      return [];
    }
    if (JSON.stringify(current) !== JSON.stringify(previous)) { changed = true; return [current]; }
    return [previous];
  });
  return changed ? next : records;
}
