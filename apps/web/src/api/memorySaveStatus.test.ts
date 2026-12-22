import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createMemorySaveStatusStore,
  MEMORY_SAVED_DISPLAY_MS,
  MEMORY_SAVED_FADE_MS,
  MEMORY_SAVE_TIMEOUT_MS,
  parseMemorySaveStatusEvent,
  previewMemorySaveMode,
  previewMemorySaveSample,
} from "./memorySaveStatus";
import { applyNotificationEvent, type WorkspaceEvent } from "./notifications";
import { eventPush } from "./push";
import { previewSeed } from "./seed";

function memoryEvent(
  payload: Record<string, unknown>,
  overrides: Partial<WorkspaceEvent> = {},
): WorkspaceEvent {
  const sessionId = typeof payload.session_id === "string" ? payload.session_id : "session-1";
  return {
    event_id: `evt-${Math.random().toString(36).slice(2)}`,
    type: "memory.save.status",
    user_id: "owner",
    resource_type: "session",
    resource_id: sessionId,
    occurred_at: "2026-12-10T12:00:00Z",
    payload,
    ...overrides,
  };
}

describe("memory.save.status transient store", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  it("ignores empty session_id, mismatched resource_id, and invalid status values", () => {
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "", status: "saving", changed: false }, { resource_id: "" }))).toBeUndefined();
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "   ", status: "saving", changed: false }, { resource_id: "   " }))).toBeUndefined();
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "s-1", status: "unknown", changed: false }))).toBeUndefined();
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "s-1", status: "saving", changed: false }, { resource_id: "s-2" }))).toBeUndefined();
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "s-1", status: "saving", changed: false }, { resource_type: "bot" }))).toBeUndefined();
    expect(parseMemorySaveStatusEvent(memoryEvent({ session_id: "s-1", status: "saving", changed: false }, { type: "session.updated" }))).toBeUndefined();

    const onChange = vi.fn();
    const store = createMemorySaveStatusStore(onChange);
    expect(store.applyEvent(memoryEvent({ session_id: "", status: "saving", changed: false }, { resource_id: "" }))).toBe(false);
    expect(store.applyEvent(memoryEvent({ session_id: "s-1", status: "bogus", changed: true }))).toBe(false);
    expect(store.snapshot().size).toBe(0);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("transitions saving -> saved (without keeping summary) and smoothly fades out after 3s", () => {
    vi.useFakeTimers();
    const store = createMemorySaveStatusStore();
    expect(store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false }))).toBe(true);
    expect(store.get("s-1")).toEqual({ session_id: "s-1", bot_id: "bot-1", status: "saving" });

    expect(store.applyEvent(memoryEvent({
      bot_id: "bot-1",
      session_id: "s-1",
      status: "saved",
      changed: true,
      count: 2,
      summary: "新增：长期规则；更正：旧偏好",
    }))).toBe(true);
    expect(store.get("s-1")).toEqual({
      session_id: "s-1",
      bot_id: "bot-1",
      status: "saved",
      count: 2,
      exiting: false,
    });

    vi.advanceTimersByTime(MEMORY_SAVED_DISPLAY_MS - MEMORY_SAVED_FADE_MS - 1);
    expect(store.get("s-1")?.exiting).toBe(false);

    vi.advanceTimersByTime(1);
    expect(store.get("s-1")?.exiting).toBe(true);

    vi.advanceTimersByTime(MEMORY_SAVED_FADE_MS);
    expect(store.get("s-1")).toBeUndefined();
    expect(store.snapshot().size).toBe(0);
  });

  it("clears silently on saving -> idle and treats saved with changed=false as idle", () => {
    vi.useFakeTimers();
    const store = createMemorySaveStatusStore();
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false }));
    expect(store.get("s-1")?.status).toBe("saving");

    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "idle", changed: false }));
    expect(store.get("s-1")).toBeUndefined();

    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-2", status: "saving", changed: false }));
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-2", status: "saved", changed: false }));
    expect(store.get("s-2")).toBeUndefined();
  });

  it("expires stuck saving state after 90s fallback timeout and resets timer on renewed saving", () => {
    vi.useFakeTimers();
    const store = createMemorySaveStatusStore();
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false }));
    vi.advanceTimersByTime(MEMORY_SAVE_TIMEOUT_MS - 1_000);
    expect(store.get("s-1")?.status).toBe("saving");

    // Renewed saving resets the 90s fallback timer.
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false }));
    vi.advanceTimersByTime(2_000);
    expect(store.get("s-1")?.status).toBe("saving");

    vi.advanceTimersByTime(MEMORY_SAVE_TIMEOUT_MS - 2_000);
    expect(store.get("s-1")).toBeUndefined();
  });

  it("isolates states across sessions and clears everything on reconnect/account reset", () => {
    vi.useFakeTimers();
    const store = createMemorySaveStatusStore();
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false }));
    store.applyEvent(memoryEvent({ bot_id: "bot-2", session_id: "s-2", status: "saved", changed: true, count: 1, summary: "已记录偏好" }));

    expect(store.get("s-1")?.status).toBe("saving");
    expect(store.get("s-2")?.status).toBe("saved");
    expect(store.get("s-3")).toBeUndefined();

    // Clearing s-1 leaves s-2 intact.
    store.applyEvent(memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "idle", changed: false }));
    expect(store.get("s-1")).toBeUndefined();
    expect(store.get("s-2")?.status).toBe("saved");

    // Clear all (e.g. SSE reconnect or sign-out).
    store.clear();
    expect(store.snapshot().size).toBe(0);
  });

  it("counts successive direct saves and surfaces noop or rejected outcomes briefly", () => {
    vi.useFakeTimers();
    const store = createMemorySaveStatusStore();
    for (let index=0;index<14;index++)
      store.applyEvent(memoryEvent({session_id:"s-1",status:"saved",changed:true,count:1,summary:"已保存长期记忆"}));
    expect(store.get("s-1")?.count).toBe(14);
    for (const status of ["noop","rejected"]) {
      store.applyEvent(memoryEvent({session_id:"s-1",status,changed:false,count:0,summary:"未写入"}));
      expect(store.get("s-1")).toMatchObject({status});
      vi.advanceTimersByTime(3300);
      expect(store.get("s-1")).toBeUndefined();
    }
  });

  it("never enters notifications or push reminders", () => {
    const workspace = previewSeed();
    const saving = memoryEvent({ bot_id: "bot-secretary", session_id: "s-1", status: "saving", changed: false });
    const saved = memoryEvent({ bot_id: "bot-secretary", session_id: "s-1", status: "saved", changed: true, count: 2, summary: "偏好" });

    expect(applyNotificationEvent(workspace, saving)).toBe(workspace);
    expect(applyNotificationEvent(workspace, saved)).toBe(workspace);
    expect(eventPush(saving, workspace, false)).toBeUndefined();
    expect(eventPush(saved, workspace, false)).toBeUndefined();
    expect(eventPush(saved, workspace, true)).toBeUndefined();
  });

  it("parses preview sample query modes cleanly", () => {
    expect(previewMemorySaveMode("")).toBeUndefined();
    expect(previewMemorySaveMode("?foo=bar")).toBeUndefined();
    expect(previewMemorySaveMode("?preview_memory_save=idle")).toBeUndefined();
    expect(previewMemorySaveMode("?preview_memory_save=saving")).toBe("saving");
    expect(previewMemorySaveMode("?preview_memory_save=saved")).toBe("saved");
    expect(previewMemorySaveSample("saving", "s-1", "zh")).toEqual({ session_id: "s-1", status: "saving" });
    expect(previewMemorySaveSample("saved", "s-1", "en")).toMatchObject({ session_id: "s-1", status: "saved", count: 2 });
  });

  it("notifies onDisconnect when SSE stream drops so callers clear stale memory status", async () => {
    vi.resetModules();
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0);
    const values = new Map([["skiff.auth.session", JSON.stringify({ token: "fixture", email: "fixture@test", expiresAt: Date.now() + 900_000 })]]);
    const storage = {
      getItem: (key: string) => values.get(key) || null,
      setItem: (key: string, value: string) => { values.set(key, value); },
      removeItem: (key: string) => { values.delete(key); },
    };
    vi.stubGlobal("sessionStorage", storage);
    vi.stubGlobal("localStorage", storage);
    const event = memoryEvent({ bot_id: "bot-1", session_id: "s-1", status: "saving", changed: false,
      summary:"W1-private-713", memory:"W1-private-713" }, { event_id: "mem-1" });
    const frame = "event: memory.save.status\ndata: " + JSON.stringify(event) + "\n\n";
    let attempts = 0;
    vi.stubGlobal("fetch", vi.fn(async () => {
      attempts++;
      if (attempts === 1) {
        return new Response("event: ready\ndata: {}\n\n" + frame, { headers: { "content-type": "text/event-stream" } });
      }
      throw Error("disconnect");
    }));

    const controller = new AbortController();
    const store = createMemorySaveStatusStore();
    const onDisconnect = vi.fn(() => {
      store.clear();
      controller.abort();
    });
    const { subscribeWorkspace } = await import("./notifications");
    const received: WorkspaceEvent[] = [];
    const task = subscribeWorkspace("", "owner", controller.signal, (incoming) => {
      if (!incoming) store.clear();
      else if (incoming.type === "memory.save.status") {received.push(incoming); store.applyEvent(incoming);}
    }, onDisconnect);

    await vi.advanceTimersByTimeAsync(0);
    await task;
    expect(onDisconnect).toHaveBeenCalledTimes(1);
    expect(received).toHaveLength(1);
    expect(JSON.stringify(received)).not.toContain("W1-private-713");
    expect(store.snapshot().size).toBe(0);
  });
});
