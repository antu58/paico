import type { WorkspaceEvent } from "./notifications";

export const MEMORY_SAVE_TIMEOUT_MS = 90_000;
export const MEMORY_SAVED_DISPLAY_MS = 3_000;
export const MEMORY_SAVED_FADE_MS = 240;

export type MemorySavePhase = "saving" | "saved" | "noop" | "rejected";

type MemoryOperation = "add" | "update" | "forget";

export type MemorySaveStatus = {
  operation?: MemoryOperation;
  session_id: string;
  bot_id?: string;
  status: MemorySavePhase;
  count?: number;
  summary?: string;
  exiting?: boolean;
};

export type MemorySaveStatuses = ReadonlyMap<string, MemorySaveStatus>;

export type ParsedMemorySaveEvent = {
  operation?: MemoryOperation;
  session_id: string;
  bot_id?: string;
  status: MemorySavePhase | "idle";
  changed: boolean;
  count?: number;
  summary?: string;
};

export function parseMemorySaveStatusEvent(event: WorkspaceEvent): ParsedMemorySaveEvent | undefined {
  if (!event || event.type !== "memory.save.status") return;
  if (event.resource_type && event.resource_type !== "session") return;
  const payload = event.payload;
  if (!payload || typeof payload !== "object") return;
  const sessionId = typeof payload.session_id === "string" ? payload.session_id.trim() : "";
  if (!sessionId) return;
  if (event.resource_id && event.resource_id.trim() !== sessionId) return;
  const status = payload.status;
  if (status !== "saving" && status !== "saved" && status !== "noop" && status !== "rejected" && status !== "idle") return;
  const changed = payload.changed === true;
  const botId = typeof payload.bot_id === "string" && payload.bot_id.trim() ? payload.bot_id.trim() : undefined;
  const count = typeof payload.count === "number" && Number.isInteger(payload.count) && payload.count > 0
    ? payload.count
    : undefined;
  const summary = typeof payload.summary === "string" && payload.summary.trim() ? payload.summary.trim() : undefined;
  const op = payload.operation;
  const operation = op === "add" || op === "update" || op === "forget" ? op
    : summary === "已更新长期记忆" || summary === "Long-term memory updated." ? "update"
    : summary === "已移除长期记忆" || summary === "Long-term memory removed." ? "forget"
    : summary === "已保存长期记忆" || summary === "Long-term memory saved." ? "add" : undefined;
  return { session_id: sessionId, bot_id: botId, status, changed, count, summary, operation };
}

type SessionTimers = {
  expire?: ReturnType<typeof setTimeout>;
  fade?: ReturnType<typeof setTimeout>;
};

export type MemorySaveStatusStore = {
  snapshot(): MemorySaveStatuses;
  get(sessionId?: string | null): MemorySaveStatus | undefined;
  applyEvent(event: WorkspaceEvent): boolean;
  clearSession(sessionId: string): void;
  clear(): void;
};

export type MemorySaveStatusStoreOptions = {
  timeoutMs?: number;
  savedDisplayMs?: number;
  savedFadeMs?: number;
};

/**
 * In-memory transient store for per-session `memory.save.status` SSE events.
 * Never persists to storage, never feeds notifications, and clears cleanly on
 * timeout, idle, SSE reconnect/disconnect, or account change.
 */
export function createMemorySaveStatusStore(
  onChange?: (statuses: MemorySaveStatuses) => void,
  options?: MemorySaveStatusStoreOptions,
): MemorySaveStatusStore {
  const timeoutMs = options?.timeoutMs ?? MEMORY_SAVE_TIMEOUT_MS;
  const savedDisplayMs = options?.savedDisplayMs ?? MEMORY_SAVED_DISPLAY_MS;
  const savedFadeMs = Math.min(options?.savedFadeMs ?? MEMORY_SAVED_FADE_MS, savedDisplayMs);
  const entries = new Map<string, MemorySaveStatus>();
  const timers = new Map<string, SessionTimers>();
  let current: MemorySaveStatuses = new Map();

  function emit() {
    current = new Map(entries);
    onChange?.(current);
  }

  function clearTimers(sessionId: string) {
    const active = timers.get(sessionId);
    if (!active) return;
    if (active.fade !== undefined) clearTimeout(active.fade);
    if (active.expire !== undefined) clearTimeout(active.expire);
    timers.delete(sessionId);
  }

  function clearSession(sessionId: string) {
    clearTimers(sessionId);
    if (entries.delete(sessionId)) emit();
  }

  function clear() {
    for (const active of timers.values()) {
      if (active.fade !== undefined) clearTimeout(active.fade);
      if (active.expire !== undefined) clearTimeout(active.expire);
    }
    timers.clear();
    if (entries.size > 0) {
      entries.clear();
      emit();
    }
  }

  function applyEvent(event: WorkspaceEvent): boolean {
    const parsed = parseMemorySaveStatusEvent(event);
    if (!parsed) return false;
    const { session_id, bot_id, status, changed, count, summary, operation } = parsed;
    if (status === "idle" || (status === "saved" && !changed)) {
      clearSession(session_id);
      return true;
    }
    clearTimers(session_id);
    if (status === "saving") {
      entries.set(session_id, { session_id, bot_id, status: "saving" });
      const expire = setTimeout(() => clearSession(session_id), timeoutMs);
      timers.set(session_id, { expire });
      emit();
      return true;
    }
    const last = entries.get(session_id);
    const total = status === "saved" && last?.status === "saved" && !last.exiting && count && last.count &&
      operation === last.operation && (operation !== undefined || last.summary === summary)
      ? count + last.count : count;
    entries.set(session_id, { session_id, bot_id, status, operation, count:total, summary, exiting: false });
    const sessionTimers: SessionTimers = {};
    if (savedFadeMs > 0 && savedDisplayMs > savedFadeMs) {
      sessionTimers.fade = setTimeout(() => {
        const existing = entries.get(session_id);
        if (!existing || existing.status === "saving" || existing.exiting) return;
        entries.set(session_id, { ...existing, exiting: true });
        emit();
      }, savedDisplayMs - savedFadeMs);
    }
    sessionTimers.expire = setTimeout(() => clearSession(session_id), savedDisplayMs);
    timers.set(session_id, sessionTimers);
    emit();
    return true;
  }

  return {
    snapshot: () => current,
    get: (sessionId) => (sessionId ? entries.get(sessionId) : undefined),
    applyEvent,
    clearSession,
    clear,
  };
}

export function previewMemorySaveMode(search: string): MemorySavePhase | undefined {
  if (!search) return;
  const value = new URLSearchParams(search).get("preview_memory_save")?.trim();
  return value === "saving" || value === "saved" ? value : undefined;
}

export function previewMemorySaveSample(
  mode: MemorySavePhase,
  sessionId: string,
  lang: "zh" | "en",
): MemorySaveStatus {
  if (mode === "saving") {
    return { session_id: sessionId, status: "saving" };
  }
  return {
    session_id: sessionId,
    status: "saved",
    count: 2,
    summary: lang === "zh" ? "新增：长期规则；更正：旧偏好" : "Added: long-term rule; Updated: preference",
  };
}
