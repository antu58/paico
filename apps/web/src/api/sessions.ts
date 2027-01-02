import { type Collaboration, type DecisionRef, type Message, type Session, type Worker, type WorkerSummary, now } from "./models";

export function decisionRef(message: Message): Required<DecisionRef> | undefined {
  const card = message.question_card ?? message.execution_route;
  if (typeof card?.task_id!=="string" || !card.task_id.trim() || typeof message.message_id!=="string" || !message.message_id.trim() || card.activity_id !== message.message_id) return;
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
    needs_you: false,
    unread_count: 0,
    last_read_at: null,
    messages: [],
  };
};

export function sessionDisplayTitle(s:Pick<Session,"title"|"messages"|"connector_kind"|"is_main">,lang:"zh"|"en") {
  if(s.is_main)return lang==="zh"?"主会话":"Main";
  return lang==="en"&&!s.connector_kind&&!s.messages.length&&s.title==="新会话"?"New chat":s.title;
}

/** Used by Preview when the final unbound attachment is removed. Only
 * ordinary, otherwise pristine chats can return to a hidden shell. */
export function canHideEmptyChat(s:Session):boolean {
  return (!s.title||s.title==="新会话")&&s.status==="idle"&&!s.needs_you&&!s.unread_count&&
    !s.active_turn_id&&!s.closed_at&&!s.deleting_at&&!s.connector_kind&&!s.connector_id&&!s.source_bot_id&&!s.collaboration_id&&
    !s.last_message_preview&&!s.messages.length;
}

export function recentSessions<
  T extends Pick<Session, "last_message_at" | "session_id">,
>(sessions: readonly T[]): T[] {
  return sessions.map(row => ({row, time: timestamp(row.last_message_at)}))
    .sort((a, b) => b.time - a.time || a.row.session_id.localeCompare(b.row.session_id))
    .map(({row}) => row);
}

// Sidebar and activity rows share a single status, independent of shortcut ordering.
export type SidebarSessionStatus = "attention" | "running" | "complete-unread" | "complete-read";
type SidebarStatusSession = Pick<Session, "status" | "needs_you" | "unread_count" |
  "collaboration_needs_you" | "collaboration_unread" | "background_running" | "active_turn_id" | "replying">;

export function sidebarSessionStatus(session: SidebarStatusSession): SidebarSessionStatus {
  if (session.needs_you) return "attention";
  if (session.active_turn_id || session.replying || session.status === "running" || session.background_running) return "running";
  if (session.unread_count > 0 || session.collaboration_unread) return "complete-unread";
  return "complete-read";
}

export function sessionStatusLabel(status: SidebarSessionStatus, lang: "zh" | "en") {
  switch (status) {
    case "attention": return lang === "zh" ? "需要你" : "Needs you";
    case "running": return lang === "zh" ? "进行中" : "Running";
    case "complete-unread": return lang === "zh" ? "完成（未读）" : "Completed (unread)";
    case "complete-read": return undefined;
  }
}

/** For one Pai, keep every priority chat and fill any remaining slots with history. */
export function sidebarSessions<
  T extends Pick<
    Session,
    "status" | "unread_count" | "needs_you" | "last_message_at" | "session_id"
  >,
>(sessions: readonly T[], hasDraft = false, previews?: ReadonlyMap<string, unknown>): T[] {
  const recent = recentSessions(sessions);
  const unread = recent.filter((s) => !s.needs_you && s.unread_count > 0);
  const attention = recent.filter((s) => s.needs_you).sort((a,b)=>Number(b.unread_count > 0)-Number(a.unread_count > 0));
  const running = recent.filter(
    (s) => !s.unread_count && !s.needs_you && s.status === "running",
  );
  const history = recent.filter(
    (s) => !s.unread_count && !s.needs_you && s.status !== "running",
  );
  const priority = [...attention, ...unread, ...running];
  // Keep draft rows visible without reordering the tabs on every edit.
  const drafts = history.filter(s => previews?.has(s.session_id));
  const slots = Math.max(0, 4 - priority.length - Number(hasDraft) - drafts.length);
  const ordinary = new Set(history.filter(s => !previews?.has(s.session_id)).slice(0, slots));
  return [...priority, ...history.filter(s => previews?.has(s.session_id) || ordinary.has(s))];
}

export function sessionAttentionLabels(s: Pick<Session, "status" | "unread_count" | "needs_you">, lang: "zh" | "en"): string[] {
  return [
    ...(s.unread_count > 0 ? [lang === "zh" ? "有未读消息" : "Unread messages"] : []),
    ...(s.status === "running" ? [lang === "zh" ? "进行中" : "In progress"] : []),
    ...(s.needs_you ? [lang === "zh" ? "需要你确认" : "Needs your attention"] : []),
  ];
}

/** Bot-level navigation is distinct from explicitly choosing an older session. */
export function defaultSession<
  T extends Pick<
    Session,
    "status" | "unread_count" | "needs_you" | "last_message_at" | "session_id"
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

export function sessionWorkers(session: Session, workers: readonly Worker[]): WorkerSummary[] {
  const ids = new Set<string>();
  for (const message of session.messages) {
    const workerId = deviceRequestId(message) ??
      (message.question_card?.kind === "worker-decision" ? message.question_card.worker_decision?.worker_id : undefined);
    if (workerId) ids.add(workerId);
  }
  return workers.filter(w => w.session_id ? w.session_id === session.session_id : ids.has(w.worker_id))
    .map(w=>({id:w.worker_id, updated_at:w.updated_at, task_id:w.task_id??undefined, status:w.status==="completed"?"succeeded":w.status}));
}

/** The composer only tracks outgoing work that will report back to this chat. */
export function activeOutgoingCollaborations(sessionId: string, collaborations: readonly Collaboration[] = []): Collaboration[] {
  return collaborations.filter(c => c.origin_session_id === sessionId && c.expect_reply !== false &&
    (c.status === "queued" || c.status === "running"));
}


// PostgreSQL timestamps can differ below millisecond precision. Stable sort
// preserves the server order for ties (and interrupted replies in old caches).
export function timestamp(value: string) {
  const ms = Date.parse(value);
  const fraction = value?.match(/\.(\d+)/)?.[1] ?? "";
  return Number.isFinite(ms) ? ms * 1000 + Number(fraction.padEnd(6, "0").slice(3, 6)) : 0;
}

const messageTime = (message: Message) => timestamp(message.created_at);

export function isSystemNote(m: Message) {
  return m.role === "system" && !!(m.memory_update || m.context_compaction);
}

export function chatMessages(messages: readonly Message[], liveReply?: Message): Message[] {
  const rows = messages.filter(m => m.role !== "system" || !m.engine_switch);
  // Only old caches need to reconstruct the boundary between two turns.
  if (rows.every(m => Number.isSafeInteger(m.position) && m.position! > 0)) {
    rows.sort((a, b) => a.position! - b.position!);
    if (liveReply) rows.push(liveReply);
    return rows;
  }

  // Replayed updates may share a timestamp with ordinary rows. Break the
  // entire tie by ID, preserving legacy turn order at other timestamps.
  const updates = new Set(rows.filter(isSystemNote).map(messageTime));
  rows.sort((a,b) => {
    const time = messageTime(a);
    return time - messageTime(b) || (updates.has(time) ? a.message_id.localeCompare(b.message_id) : 0);
  });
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
    if (row.role !== "assistant" && !row.tool_steps) continue;
    const turn = row.activity_turn_id || row.turn_id;
    let owner = row.reply_to_message_id ? users.get(row.reply_to_message_id) : turn ? turns.get(turn) : undefined;
    if (row.reply_to_message_id) legacyOwner = owner;
    // Pre-upgrade activity cards have no turn identity. Only infer ownership
    // inside a crossed reply boundary, never for plain background receipts.
    if (!turn && !row.reply_to_message_id &&
        (row.task_card?.kind === "request" || row.question_card?.kind === "bot-collaboration")) {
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

export function clearedHistory(session:Session,through:number):Session {
  return {...session,revision:through,history_cleared_through:through,messages:[],historyFocus:undefined,
    next_before_cursor:undefined,history_pending:false,draft_attachments:[],last_message_preview:"",unread_count:0,needs_you:false};
}
