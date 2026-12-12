import { describe, expect, it } from "vitest";
import { collapsedSessionSnapshot, reconcileCollapsedSessions } from "./collapsedSessions";
import { emptySession } from "./sessions";

describe("locally collapsed sessions", () => {
  it("keeps attention states collapsed until new activity, and tracks falling states", () => {
    const session = { ...emptySession("s", "bot"), status: "running" as const, has_unread: true, unread_count: 2, needs_you: true };
    const records = [collapsedSessionSnapshot(session)];
    expect(reconcileCollapsedSessions(records, [session])).toBe(records);
    expect(reconcileCollapsedSessions(records, [{...session, unread_count: 3}])).toEqual([]);
    const quiet = {...session, status: "idle" as const, has_unread: false, unread_count: 0, needs_you: false};
    const cleared = reconcileCollapsedSessions(records, [quiet]);
    expect(cleared).toEqual([collapsedSessionSnapshot(quiet)]);
    expect(reconcileCollapsedSessions(cleared, [{...quiet, status: "running"}])).toEqual([]);
    expect(reconcileCollapsedSessions(cleared, [{...quiet, needs_you: true}])).toEqual([]);
    expect(reconcileCollapsedSessions(cleared, [{...quiet, has_unread: true, unread_count: 1}])).toEqual([]);
  });
  it("restores on a new message even when its timestamp has not advanced and discards deleted records", () => {
    const session = emptySession("s", "bot");
    const records = [collapsedSessionSnapshot(session)];
    expect(reconcileCollapsedSessions(records, [{...session, messages: [{message_id: "m", role: "assistant", content: "Hi", created_at: session.last_message_at}]}])).toEqual([]);
    expect(reconcileCollapsedSessions(records, [])).toEqual([]);
  });
});

it("forgets a collapsed attachment-only chat when the server hides its empty shell",()=>{
 const chat={...emptySession("a".repeat(32),"bot"),draft_attachments:[{id:"upload",filename:"x.txt",size_bytes:1,mime_type:"text/plain",kind:"file" as const,content_url:"/attachment"}]};
 const entries=[collapsedSessionSnapshot(chat)];
 expect(reconcileCollapsedSessions(entries,[])).toEqual([]);
 // A new local draft is never fed to collapse reconciliation.
 expect(reconcileCollapsedSessions([], [chat])).toEqual([]);
});
