import { describe, expect, it, vi } from "vitest";
import { avatarState } from "./avatarState";
import { applyStreamEvent, settleLiveChats } from "./chatStreams";
import { emptySession } from "./sessions";
import { previewSeed } from "./seed";
import type { WorkspaceEvent } from "./notifications";

describe("avatar states follow the current chat", () => {
  const idle = {status: "idle" as const, needs_you: false};
  const active = {...idle, active_turn_id: "t", status: "running" as const};
  const stream = {turn_id: "t", reply: "text"};
  it("maps idle, sending, user decision, thinking, and independent execution", () => {
    expect(avatarState({session: idle}, 1000).state).toBe(0);
    expect(avatarState({session: idle, sending: true}, 1000).state).toBe(1);
    expect(avatarState({session: {...idle, needs_you: true}}, 1000).state).toBe(1);
    expect(avatarState({session: active}, 1000).state).toBe(2);
    expect(avatarState({session: active, stream}, 1000).state).toBe(3);
    expect(avatarState({session: idle, working: true}, 1000).state).toBe(3);
  });
  it("plays idea for 1.2 seconds on first text and complete for 2.5 seconds only on success", () => {
    const turn = {turn_id: "t", firstDeltaAt: 1000};
    expect(avatarState({session: active, stream, turn}, 1000)).toEqual({state: 4, until: 2200});
    expect(avatarState({session: active, stream, turn}, 2200).state).toBe(3);
    const end = {...turn, completedAt: 3000, endStatus: "completed"};
    expect(avatarState({session: idle, turn: end}, 3000)).toEqual({state: 5, until: 5500});
    expect(avatarState({session: idle, turn: end}, 5500).state).toBe(0);
    for (const status of ["canceled", "failed"]) expect(avatarState({session: idle, turn: {...turn, endStatus:status}}, 3000).state).toBe(0);
    expect(avatarState({session: {...active, active_turn_id:"new"}, turn:end}, 3000).state).toBe(2);
  });
  it("records accepted SSE delta and successful end once even if the durable transcript beats the end", () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(1000);
      const e = (kind:string, seq:number, extra:Record<string,unknown>={}): WorkspaceEvent =>
        ({event_id:kind+seq,type:"chat.stream."+kind,user_id:"owner",resource_type:"session",resource_id:"s",
          occurred_at:new Date().toISOString(),payload:{session_id:"s",bot_id:"b",turn_id:"t",seq,...extra}});
      let chats=applyStreamEvent(new Map(),e("start",0));
      chats=applyStreamEvent(chats,e("delta",1,{delta:"Hi"}));
      vi.setSystemTime(2000);
      chats=applyStreamEvent(chats,e("delta",2,{delta:"!"}));
      expect(chats.get("s")?.firstDeltaAt).toBe(1000);
      const session={...emptySession("s","b"),messages:[{message_id:"m",role:"assistant" as const,turn_id:"t",content:"Hi!",created_at:new Date().toISOString()}]};
      chats=settleLiveChats(chats,chats,{...previewSeed(),sessions:[session]});
      expect(chats.get("s")?.closed).toBe(true);
      chats=applyStreamEvent(chats,e("end",3,{status:"completed",message_id:"m"}));
      expect(chats.get("s")?.completedAt).toBe(2000);
      vi.setSystemTime(2200);
      expect(applyStreamEvent(chats,e("end",3,{status:"completed"}))).toBe(chats);
    } finally {vi.useRealTimers();}
  });
});
