import { describe, expect, it } from "vitest";
import type { Collaboration } from "./models";
import {
  activeOutgoingCollaborations,
  defaultSession,
  sidebarSessionStatus,
  chatMessages,
  needsDeleteConfirmation,
  sidebarSessions as sidebar,
} from "./sessions";
const now = Date.parse("2026-12-05T16:00:00Z");
const hour = 3600_000;
const sidebarSessions=(sessions:ReturnType<typeof session>[])=>sidebar(sessions,now);
function session(
  session_id: string,
  ageHours: number,
  status: "idle" | "running" = "idle",
  has_unread = false,
  needs_you = false,
) {
  return {
    session_id,
    status,
    has_unread,
    needs_you,
    last_message_at: new Date(now - ageHours * hour).toISOString(),
  };
}
const ids = (s: { session_id: string }[]) => s.map((x) => x.session_id);

describe("ordinary session priority", () => {
  it("unread > running without unread > read and newest first within each bucket", () => {
    const sessions = [
      session("read-0", 0),
      session("running-1", 1, "running"),
      session("unread-4", 4, "idle", true),
      session("unread-running-2", 2, "running", true),
      session("running-3", 3, "running"),
    ];
    expect(ids(sidebarSessions(sessions))).toEqual([
      "unread-running-2",
      "unread-4",
      "running-1",
      "running-3",
      "read-0",
    ]);
    expect(ids(sessions)).toEqual([
      "read-0",
      "running-1",
      "unread-4",
      "unread-running-2",
      "running-3",
    ]);
  });
  it("groups already-read needs-you before running, but never ahead of unread", () => {
    const input = [
      session("read", 0),
      session("running", 0, "running"),
      session("attention-old", 99, "running", false, true),
      session("attention-new", 96, "idle", false, true),
      session("unread", 120, "idle", true, true),
    ];
    expect(ids(sidebarSessions(input))).toEqual([
      "unread",
      "attention-new",
      "attention-old",
      "running",
      "read",
    ]);
  });
  it("does not clip any attention-needed conversations", () => {
    const input = Array.from({ length: 5 }, (_, i) =>
      session(`a${i}`, i, "idle", false, true),
    );
    expect(ids(sidebarSessions([...input, session("read", 0)]))).toEqual([
      "a0",
      "a1",
      "a2",
      "a3",
      "a4",
      "read",
    ]);
  });
  it("does not clip five unread sessions including a four-day-old one", () => {
    const unread = [0, 1, 2, 3, 96].map((age, i) =>
      session(`u${i}`, age, "idle", true),
    );
    expect(
      ids(
        sidebarSessions([
          ...unread,
          session("read", 0),
          session("running", 1, "running"),
        ]),
      ),
    ).toEqual(["u0", "u1", "u2", "u3", "u4", "running","read"]);
  });
  it("keeps all recent read histories with old unread sessions", () => {
    expect(
      ids(
        sidebarSessions(
          [3, 1, 4, 2]
            .map((age) => session(`h${age}`, age))
            .concat(session("unread", 96, "idle", true)),
        ),
      ),
    ).toEqual(["unread", "h1", "h2", "h3","h4"]);
  });
  it("hides ordinary read history older than 24 hours", () => {
    expect(
      ids(
        sidebarSessions([25,24,7,4,2,1,3].map((age) => session(`h${age}`, age))),
      ),
    ).toEqual(["h1", "h2", "h3", "h4","h7","h24"]);
  });
  it("does not clip running sessions or count a running unread twice", () => {
    const running = Array.from({ length: 6 }, (_, i) =>
      session(`r${i}`, i, "running", i === 4),
    );
    expect(ids(sidebarSessions(running))).toEqual([
      "r4",
      "r0",
      "r1",
      "r2",
      "r3",
      "r5",
    ]);
  });
});

describe("Bot default selection", () => {
  it("opens the newest unread before a running chat, regardless of age", () => {
    expect(
      defaultSession(
        [
          session("running", 0, "running"),
          session("old-unread", 99, "idle", true),
          session("new-unread", 96, "idle", true),
        ],
        now,
      )?.session_id,
    ).toBe("new-unread");
  });
  it("opens read needs-you before running, regardless of age", () => {
    expect(
      defaultSession(
        [
          session("read", 0),
          session("running", 0, "running"),
          session("old-needs-you", 96, "idle", false, true),
        ],
        now,
      )?.session_id,
    ).toBe("old-needs-you");
  });
  it("opens the newest running when there are no unread, regardless of age", () => {
    expect(
      defaultSession(
        [
          session("old-running", 99, "running"),
          session("new-running", 96, "running"),
          session("read", 0),
        ],
        now,
      )?.session_id,
    ).toBe("new-running");
  });
  it("opens read history within 24 hours", () => {
    expect(
      defaultSession([session("current", 24 - 1 / hour), session("old", 25)], now)
        ?.session_id,
    ).toBe("current");
    expect(defaultSession([session("exactly-24", 24)], now)?.session_id).toBe("exactly-24");
    expect(
      defaultSession([session("older", 24 + 1 / hour)], now),
    ).toBeUndefined();
    expect(defaultSession([], now)).toBeUndefined();
  });
});

describe("delete confirmation", () => {
  it("deletes ordinary read idle directly", () =>
    expect(needsDeleteConfirmation(session("read", 1))).toBe(false));
  it("confirms unread or running, including both", () => {
    expect(needsDeleteConfirmation(session("unread", 1, "idle", true))).toBe(
      true,
    );
    expect(needsDeleteConfirmation(session("running", 1, "running"))).toBe(
      true,
    );
    expect(needsDeleteConfirmation(session("both", 1, "running", true))).toBe(
      true,
    );
    expect(
      needsDeleteConfirmation(session("attention", 1, "idle", false, true)),
    ).toBe(true);
  });
});

it("requires deletion confirmation for drafts discovered on a different client",()=>{
 expect(needsDeleteConfirmation({...session("remote-draft",1),draft_attachments:[{id:"draft",filename:"notes",kind:"file",mime_type:"text/plain",size_bytes:12,content_url:"/api/v1/attachments/draft/content"}]})).toBe(true);
});


it("groups a stopped or completed reply beside its original user row rather than a later queued message",()=>{
 const stamp=new Date().toISOString();
 const messages=[{message_id:"first",role:"user" as const,content:"One",created_at:stamp},
   {message_id:"queued",role:"user" as const,status:"queued",content:"Two",created_at:stamp},
   {message_id:"stopped",role:"assistant" as const,reply_to_message_id:"first",interrupted:true,content:"Partial",created_at:stamp},
   {message_id:"next",role:"user" as const,content:"Three",created_at:stamp},
   {message_id:"reply",role:"assistant" as const,reply_to_message_id:"queued",content:"Response",created_at:stamp}];
 expect(chatMessages(messages).map(m=>m.message_id)).toEqual(["first","stopped","queued","reply","next"]);
 expect(messages.map(m=>m.message_id)).toEqual(["first","queued","stopped","next","reply"]);
});

it("selects only queued or running collaborations that report back to the exact originating chat", () => {
  const queued: Collaboration = {id:"queued", kind:"ask", title:"Question", status:"queued",
    from_bot_id:"a", to_bot_id:"b", origin_session_id:"current", target_session_id:"receiving"};
  const collaborations: Collaboration[] = [
    queued,
    {...queued,id:"running",status:"running",expect_reply:true},
    {...queued,id:"one-way",status:"running",expect_reply:false},
    {...queued,id:"same-pai-other-chat",origin_session_id:"elsewhere"},
    {...queued,id:"incoming",from_bot_id:"b",to_bot_id:"a",origin_session_id:"elsewhere",target_session_id:"current"},
    {...queued,id:"needs-review",status:"waiting_user"},
    {...queued,id:"finished",status:"completed"},
  ];
  expect(activeOutgoingCollaborations("current", collaborations).map(c => c.id)).toEqual(["queued","running"]);
  expect(activeOutgoingCollaborations("receiving", collaborations)).toEqual([]);
  expect(activeOutgoingCollaborations("draft")).toEqual([]);
});

describe("sidebar-only status priority", () => {
  const read = session("read", 0);
  const unread = {...read, collaboration_unread:true};
  const running = {...unread, background_running:true};
  const attention = {...running, needs_you:true};
  it("uses attention, activity, collaboration receipt, then read", () => {
    expect(sidebarSessionStatus({...running, collaboration_needs_you:true})).toBe("attention");
    expect(sidebarSessionStatus(attention)).toBe("attention");
    expect(sidebarSessionStatus(running)).toBe("running");
    expect(sidebarSessionStatus({...unread, active_turn_id:"turn"})).toBe("running");
    expect(sidebarSessionStatus({...unread, replying:true})).toBe("running");
    expect(sidebarSessionStatus(unread)).toBe("complete-unread");
    expect(sidebarSessionStatus(read)).toBe("complete-read");
  });
});
