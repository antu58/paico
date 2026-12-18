import { type Collaboration, type DecisionRef, type Message, type Session, type Worker, type WorkerSummary, now } from "./models";

export function decisionRef(message: Message): Required<DecisionRef> | undefined {
  const card = message.question_card ?? message.execution_route;
  if (!card?.task_id?.trim() || !message.message_id.trim() || card.activity_id !== message.message_id) return;
  return {task_id:card.task_id, activity_id:message.message_id};
}

export function matchesDecision(message: Message, ref: DecisionRef): boolean {
  const bound = decisionRef(message);
  return !message.card_status && !!bound && bound.task_id === ref.task_id && bound.activity_id === ref.activity_id;
}

export function matchesWorkspaceAction(message: Message, ref: DecisionRef & { proposal_id: string }): boolean {
  const card = message.question_card;
  return matchesDecision(message, ref) && card?.kind === "workspace-action" &&
    card.workspace_action?.proposal_id === ref.proposal_id;
}

export const emptySession = (
  session_id: string,
  bot_id: string,
  title = "新会话",
): Session => {
  const timestamp = now();
  return {
    session_id,
    chat_engine: null,
    bot_id,
    title,
    updated_at: timestamp,
    last_message_at: timestamp,
    last_message_preview: "",
    status: "idle",
    has_unread: false,
    needs_you: false,
    unread_count: 0,
    last_read_at: null,
    messages: [],
  };
};

export function sessionDisplayTitle(s:Pick<Session,"title"|"messages"|"connector_kind">,lang:"zh"|"en") {
  return lang==="en"&&!s.connector_kind&&!s.messages.length&&s.title==="新会话"?"New chat":s.title;
}

/** Used by Preview when the final unbound attachment is removed. Only
 * ordinary, otherwise pristine chats can return to a hidden shell. */
export function canHideEmptyChat(s:Session):boolean {
  return (!s.title||s.title==="新会话")&&s.status==="idle"&&!s.has_unread&&!s.needs_you&&!s.unread_count&&
    !s.active_turn_id&&!s.closed_at&&!s.deleting_at&&!s.connector_kind&&!s.connector_id&&!s.source_bot_id&&!s.collaboration_id&&
    !s.last_message_preview&&!s.messages.length&&!s.worker_ids?.length&&!s.workers?.length;
}

export function recentSessions<
  T extends Pick<Session, "last_message_at" | "session_id">,
>(sessions: readonly T[]): T[] {
  return [...sessions].sort(
    (a, b) =>
      Date.parse(b.last_message_at) - Date.parse(a.last_message_at) ||
      a.session_id.localeCompare(b.session_id),
  );
}

// Sidebar priority is deliberately independent of the shared 15px history/tab
// ring and of shortcut ordering. Status marks belong only to session rows.
export type SidebarSessionStatus = "attention" | "running" | "complete-unread" | "complete-read";
type SidebarStatusSession = Pick<Session, "status" | "needs_you" | "has_unread" |
  "collaboration_needs_you" | "collaboration_unread" | "background_running" | "active_turn_id" | "replying">;

export function sidebarSessionStatus(session: SidebarStatusSession): SidebarSessionStatus {
  if (session.needs_you) return "attention";
  if (session.active_turn_id || session.replying || session.status === "running" || session.background_running) return "running";
  if (session.has_unread || session.collaboration_unread) return "complete-unread";
  return "complete-read";
}

/** For one Pai, keep every priority chat and fill any remaining slots with history. */
export function sidebarSessions<
  T extends Pick<
    Session,
    "status" | "has_unread" | "needs_you" | "last_message_at" | "session_id"
  >,
>(sessions: readonly T[], hasDraft = false, previews?: ReadonlyMap<string, string>): T[] {
  const recent = recentSessions(sessions);
  const unread = recent.filter((s) => !s.needs_you && s.has_unread);
  const attention = recent.filter((s) => s.needs_you).sort((a,b)=>Number(b.has_unread)-Number(a.has_unread));
  const running = recent.filter(
    (s) => !s.has_unread && !s.needs_you && s.status === "running",
  );
  const history = recent.filter(
    (s) => !s.has_unread && !s.needs_you && s.status !== "running",
  );
  const priority = [...attention, ...unread, ...running];
  // Keep draft rows visible without reordering the tabs on every edit.
  const drafts = history.filter(s => previews?.has(s.session_id));
  const remaining = Math.max(0, 4 - priority.length - Number(hasDraft) - drafts.length);
  const ordinary = history.filter(s => !previews?.has(s.session_id)).slice(0, remaining);
  return [...priority, ...recentSessions([...drafts, ...ordinary])];
}

export function needsDeleteConfirmation(
  s: Pick<Session, "status" | "has_unread" | "needs_you"> & Partial<Session>,
  hasLocalDraft = false,
): boolean {
  // A workspace summary can arrive before the full conversation.
  return hasLocalDraft || Boolean(s.messages?.length || s.last_message_preview || s.draft_attachments?.length ||
    s.unread_count || s.workers?.some(worker => isActiveWorker(worker.status) || worker.status === "waiting_user")) ||
    sidebarSessionStatus(s) !== "complete-read";
}

export function sessionAttentionLabels(s: Pick<Session, "status" | "has_unread" | "needs_you">, lang: "zh" | "en"): string[] {
  return [
    ...(s.has_unread ? [lang === "zh" ? "有未读消息" : "Unread messages"] : []),
    ...(s.status === "running" ? [lang === "zh" ? "进行中" : "In progress"] : []),
    ...(s.needs_you ? [lang === "zh" ? "需要你确认" : "Needs your attention"] : []),
  ];
}

/** Bot-level navigation is distinct from explicitly choosing an older session. */
export function defaultSession<
  T extends Pick<
    Session,
    "status" | "has_unread" | "needs_you" | "last_message_at" | "session_id"
  >,
>(sessions: readonly T[]): T | undefined {
  return sidebarSessions(sessions)[0];
}


export function isActiveWorker(status: WorkerSummary["status"] | Worker["status"]): boolean {
  return status === "queued" || status === "running";
}

export function deviceRequestId(message: Message): string | undefined {
  const card = message.task_card;
  return card?.kind === "request" && card.to_kind === "device" ? card.id : undefined;
}

/** Resolve only workers linked to this conversation, including decision-only references.
 * The workspace worker record is authoritative when present; embedded summaries
 * also support sessions without a matching workspace record.
 */
export function sessionWorkers(session: Session, workers: readonly Worker[]): WorkerSummary[] {
  const summaries = new Map<string, WorkerSummary>();
  const ids = new Set<string>();
  for (const source of [...session.messages, session]) {
    source.worker_ids?.forEach(id => ids.add(id));
    source.workers?.forEach(worker => {
      ids.add(worker.id);
      summaries.set(worker.id, worker);
    });
  }
  for (const message of session.messages) {
    const workerId = deviceRequestId(message) ??
      (message.question_card?.kind === "worker-decision" ? message.question_card.worker_decision?.worker_id : undefined);
    if (workerId) ids.add(workerId);
  }
  for (const worker of workers) {
    const id = worker.worker_id;
    if (worker.session_id && worker.session_id !== session.session_id) {
      ids.delete(id);
      continue;
    }
    if (!worker.session_id && !ids.has(id)) continue;
    ids.add(id);
    summaries.set(id, {...summaries.get(id), id, ...(worker.task_id ? {task_id:worker.task_id} : {}),
      status: worker.status === "completed" ? "succeeded" : worker.status});
  }
  return [...ids].flatMap(id => summaries.get(id) ?? []);
}

/** The composer only tracks outgoing work that will report back to this chat. */
export function activeOutgoingCollaborations(sessionId: string, collaborations: readonly Collaboration[] = []): Collaboration[] {
  return collaborations.filter(c => c.origin_session_id === sessionId && c.expect_reply !== false &&
    (c.status === "queued" || c.status === "running"));
}


// PostgreSQL timestamps can differ below millisecond precision. Stable sort
// preserves the server order for ties (and interrupted replies in old caches).
function messageTime(message: Message) {
  const ms = Date.parse(message.created_at);
  const fraction = message.created_at?.match(/\.(\d+)/)?.[1] ?? "";
  return Number.isFinite(ms) ? ms * 1000 + Number(fraction.padEnd(6, "0").slice(3, 6)) : 0;
}

export function chatMessages(messages: readonly Message[], liveReply?: Message): Message[] {
  const rows = messages.filter(m => m.role !== "system" || !m.engine_switch)
    .sort((a, b) => messageTime(a) - messageTime(b));
  if (liveReply) rows.push(liveReply);

  // Keep chronology unless another user was admitted before this turn
  // finished. Move the turn's products to just before that next user, not
  // to just after the original user. Receipts are independent turns.
  const users = new Map<string, number>();
  const turns = new Map<string, number>();
  const nextUser = new Map<number, number>();
  let previous: number | undefined;
  rows.forEach((row, index) => {
    if (row.role !== "user") return;
    users.set(row.message_id, index);
    if (row.turn_id) turns.set(row.turn_id, index);
    if (previous !== undefined) nextUser.set(previous, index);
    previous = index;
  });
  const before = new Map<number, Message[]>();
  const moved = new Set<Message>();
  let legacyOwner: number | undefined;
  for (let index = rows.length - 1; index >= 0; index--) {
    const row = rows[index];
    if (row.role !== "assistant" || row.task_card) continue;
    const turn = row.activity_turn_id || row.turn_id;
    let owner = row.reply_to_message_id ? users.get(row.reply_to_message_id) : turn ? turns.get(turn) : undefined;
    if (row.reply_to_message_id) legacyOwner = owner;
    // Pre-upgrade activity cards have no turn identity. Only infer ownership
    // inside a crossed reply boundary, never for plain background receipts.
    if (!turn && !row.reply_to_message_id &&
        (row.worker_ids?.length || row.workers?.length || row.question_card?.kind === "bot-collaboration")) {
      owner = legacyOwner;
    }
    const boundary = owner === undefined ? undefined : nextUser.get(owner);
    if (boundary === undefined || index < boundary) continue;
    const group = before.get(boundary) ?? [];
    group.push(row);
    before.set(boundary, group);
    moved.add(row);
  }
  if (!moved.size) return rows;
  return rows.flatMap((row, index) => moved.has(row) ? [] : [...(before.get(index)?.reverse() ?? []), row]);
}
