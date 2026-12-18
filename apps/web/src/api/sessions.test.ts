import { describe, expect, it } from "vitest";
import type { Collaboration } from "./models";
import {
  activeOutgoingCollaborations,
  defaultSession,
  emptySession,
  sessionWorkers,
  sidebarSessionStatus,
  chatMessages,
  needsDeleteConfirmation,
  sidebarSessions,
} from "./sessions";
const now = Date.parse("2026-12-05T16:00:00Z");
const hour = 3600_000;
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
    ]);
  });
  it("includes old text drafts once without moving visible tabs when editing", () => {
    const rows = ["a", "b", "c", "d", "e"].map((id, index) => session(id, index));
    const drafts = new Map([["b", "unfinished"]]);
    expect(ids(sidebarSessions(rows, false, drafts))).toEqual(["a", "b", "c", "d"]);
    drafts.set("e", "older draft");
    expect(ids(sidebarSessions(rows, false, drafts))).toEqual(["a", "b", "c", "e"]);
    expect(ids(sidebarSessions(rows, true, drafts))).toEqual(["a", "b", "e"]);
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
    ).toEqual(["u0", "u1", "u2", "u3", "u4", "running"]);
  });
  const priority = [
    session("unread", 140, "running", true, true),
    session("running", 130, "running"),
    session("attention", 90, "idle", false, true),
    session("running2", 131, "running"),
    session("running3", 132, "running"),
  ];
  const history = [6, 3, 2, 5, 1, 4].map(day => session(`h${day}`, day * 24 + 1));
  it.each([
    [0, ["h1", "h2", "h3", "h4"]],
    [2, ["unread", "running", "h1", "h2"]],
    [4, ["unread", "attention", "running", "running2"]],
    [5, ["unread", "attention", "running", "running2", "running3"]],
  ] as const)("fills from days-old history after %i priority chats", (count, expected) => {
    const input = [...history.slice(count ? 1 : 0), ...priority.slice(0, count)];
    expect(ids(sidebarSessions(input))).toEqual(expected);
  });
  it("counts a visible draft once and never clips priority chats", () => {
    expect(ids(sidebarSessions(history, true))).toEqual(["h1", "h2", "h3"]);
    expect(ids(sidebarSessions([...priority.slice(0, 3), ...history], true)))
      .toEqual(["unread", "attention", "running"]);
    expect(ids(sidebarSessions([...priority, ...history], true)))
      .toEqual(["unread", "attention", "running", "running2", "running3"]);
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
    expect(defaultSession([
      session("running", 0, "running"),
      session("old-unread", 99, "idle", true),
      session("new-unread", 96, "idle", true),
    ])?.session_id).toBe("new-unread");
  });
  it("opens read needs-you before running, regardless of age", () => {
    expect(defaultSession([
      session("read", 0),
      session("running", 0, "running"),
      session("old-needs-you", 96, "idle", false, true),
    ])?.session_id).toBe("old-needs-you");
  });
  it("opens the newest running when there are no unread, regardless of age", () => {
    expect(defaultSession([
      session("old-running", 99, "running"),
      session("new-running", 96, "running"),
      session("read", 0),
    ])?.session_id).toBe("new-running");
  });
  it("opens the newest read history even after three days", () => {
    expect(defaultSession([session("older", 96), session("latest", 72)])?.session_id).toBe("latest");
    expect(defaultSession([])).toBeUndefined();
  });
});

describe("delete confirmation", () => {
  it("protects history summaries, active work and drafts", () => {
    const empty = session("read", 1);
    for (const signal of [{last_message_preview:"Earlier reply"}, {active_turn_id:"turn"}, {unread_count:1},
      {replying:true}, {background_running:true}, {needs_you:true}, {collaboration_unread:true}]) {
      expect(needsDeleteConfirmation({...empty, ...signal})).toBe(true);
    }
    expect(needsDeleteConfirmation(empty, true)).toBe(true);
  });
  it("deletes empty read idle directly", () =>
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


it("keeps dispatch cards, final summary and the later receipt chronological across refreshes", () => {
  const row = (message_id:string, time:string) => ({message_id, created_at:"2026-06-01T"+time+"Z", role:"assistant" as const, content:message_id});
  const user = {...row("owner","16:16:00"),role:"user" as const, turn_id:"first"};
  const one = {...row("one","16:17:00"),worker_ids:["w1"]};
  const two = {...row("two","16:19:00"),worker_ids:["w2"]};
  const summary = {...row("summary","16:22:00"),reply_to_message_id:"owner"};
  const receipt = {...row("receipt","16:22:49"),turn_id:"receipt-turn"};
  const queued = {...row("queued","16:18:00"),role:"user" as const};
  const rows = [summary,user,two,one,receipt];
  expect(chatMessages(rows).map(m=>m.message_id)).toEqual(["owner","one","two","summary","receipt"]);
  expect(chatMessages([...rows,queued]).map(m=>m.message_id)).toEqual(["owner","one","two","summary","queued","receipt"]);
  const live = {...summary,message_id:"live"};
  expect(chatMessages([queued,user,one,two],live).map(m=>m.message_id)).toEqual(["owner","one","two","live","queued"]);
  expect(chatMessages([queued,user,one,{...two,activity_turn_id:"first"}]).map(m=>m.message_id)).toEqual(["owner","one","two","queued"]);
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
    expect(sidebarSessionStatus({...running, collaboration_needs_you:true})).toBe("running");
    expect(sidebarSessionStatus(attention)).toBe("attention");
    expect(sidebarSessionStatus(running)).toBe("running");
    expect(sidebarSessionStatus({...unread, active_turn_id:"turn"})).toBe("running");
    expect(sidebarSessionStatus({...unread, replying:true})).toBe("running");
    expect(sidebarSessionStatus(unread)).toBe("complete-unread");
    expect(sidebarSessionStatus(read)).toBe("complete-read");
  });
});

it("links a workspace worker before the card arrives and replaces stale summaries by ID", () => {
  const chat = emptySession("here", "bot");
  const row = {worker_id:"run",bot_id:"bot",session_id:"here",status:"running" as const,title:"",agent_id:"",progress:0,detail:""};
  expect(sessionWorkers(chat, [row])).toEqual([{id:"run",status:"running"}]);
  chat.workers = [{id:"run",status:"running"}];
  expect(sessionWorkers(chat, [{...row,status:"completed"}])).toEqual([{id:"run",status:"succeeded"}]);
  expect(sessionWorkers(chat, [{...row,session_id:"elsewhere"}])).toEqual([]);
});
