// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { BotView } from "./BotView";
import { AgentApproval } from "./AgentApproval";
import { previewSeed } from "../api/seed";
import { createPreviewApi } from "../api/preview";
import { emptySession } from "../api/sessions";
import type { Message } from "../api/models";

afterEach(() => vi.unstubAllGlobals());

it("shows the approval scope in both languages and waits for a live notification stream",()=>{
  const message:Message={message_id:"m",role:"assistant",content:"",created_at:"",question_card:{
    kind:"agent-approval",approval_id:"a",activity_id:"m",task_id:"t",operation:"file",
    target:"network",engine_name:"Claude Code",expires_at:new Date(Date.now()+60_000).toISOString(),
  }};
  const render=(notificationsReady:boolean,offline:boolean,lang:"zh"|"en")=>{
    const markup=renderToStaticMarkup(<AgentApproval message={message} lang={lang} sessionId="s"
      state={{...previewSeed(),offline}} notificationsReady={notificationsReady} mutate={async()=>true}/>);
    return new DOMParser().parseFromString(markup,"text/html");
  };
  expect(render(false,false,"en").querySelectorAll("button:disabled")).toHaveLength(2);
  expect(render(true,true,"zh").querySelectorAll("button:disabled")).toHaveLength(2);
  const online=render(true,false,"en");
  expect(online.querySelectorAll("button:enabled")).toHaveLength(2);
  expect(online.body.textContent).toContain("Claude Code · Change files · Network");
  expect(render(true,false,"zh").body.textContent).toContain("Claude Code · 修改文件 · 网络资源");
  Object.assign(message.question_card!,{operation:"tool",target:"skiff",action_label:"删除技能",action_label_en:"Delete skill"});
  expect(render(true,false,"zh").body.textContent).toContain("Claude Code · 删除技能");
  expect(render(true,false,"en").body.textContent).toContain("Claude Code · Delete skill");
});

it("attributes pure worker cards to the current Pai, renders mixed historical messages and keeps cancellation only in the activity bar", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  const state = previewSeed();
  const bot = state.bots[0];
  const worker = {...state.workers[0], status: "running" as const};
  state.workers = [worker];
  const created_at = new Date().toISOString();
  const message = (message_id: string, content: string, fields: Partial<Message> = {}): Message =>
    ({message_id, role: "assistant", content, created_at, ...fields});
  const attachments: Message["attachments"] = [{id: "notes", filename: "notes.txt", size_bytes: 42,
    mime_type: "text/plain", kind: "file", content_url: "/notes"}];
  const session = {...emptySession("worker-card-test", bot.bot_id, "Tasks"),
    workers: [{id: "standalone", status: "running" as const, updated_at: created_at}],
    messages: [
      message("user", "Hello", {role: "user"}),
      message("failed", "Retry", {role: "user", status: "failed"}),
      message("missing", "No date", {created_at: ""}),
      message("invalid", "Bad date", {created_at: "invalid"}),
      message("file", "", {role: "user", attachments}),
      message("attached", "", {attachments}),
      message("question", "", {question_card: {kind: "worker-decision", worker_decision: {
        worker_id: worker.worker_id, question_id: "choice", kind: "decision", title: "Choose", summary: "", options: [],
      }}}),
      message("collaboration", "", {question_card: {kind: "bot-collaboration", collaboration: {
        id: "review", kind: "ask", title: "Review", status: "completed", from_bot_id: bot.bot_id,
        to_bot_id: state.bots[1].bot_id, origin_session_id: "worker-card-test", target_session_id: "target",
      }}}),
      message("handoff", "", {secret_export_card: {items: [{id: "one", handle: "ci"}]}}),
      message("pure", "", {worker_ids: [worker.worker_id]}),
      message("whitespace", " \n ", {workers: [{id: "summarized", status: "queued"}]}),
      message("reply", "I will follow up."),
      message("partial", "In progress", {status: "streaming"}),
      message("stopped", "Partial", {interrupted: true}),
      message("sending", "Sending", {role: "user", status: "sending"}),
      message("legacy", "**Historical explanation**", {worker_ids: [worker.worker_id]}),
      message("thinking", "", {worker_ids: [worker.worker_id], thinking: "Checking requirements"}),
    ]};
  const api = createPreviewApi({getItem: () => null, setItem: () => {}}, 0);
  const noop = () => {};
  const ok = async () => true;
  const markup = renderToStaticMarkup(<BotView
    state={state} bot={bot} session={session} sessions={[session]}
    selectSession={noop} newSession={noop} closeSession={noop} mutate={ok}
    cancelWorker={ok} cancelCollaboration={ok} send={ok} outbox={[]} retryLocal={ok} discardLocal={ok} chatOperation={ok}
    attachmentApi={api} attachmentDrafts={[]} draftSessionIds={[]} uploadFiles={async()=>{}} removeAttachment={noop}
    attachmentError={noop} openList={noop} openNode={noop} openProject={noop} openGroup={noop}
    panel={false} panelLayout="inline" requestDeleteMember={noop} setPanel={noop}
  />);
  const doc = new DOMParser().parseFromString(markup, "text/html");
  const row = (id: string) => doc.querySelector(`[data-message-id="${id}"]`)!;
  for (const id of ["pure", "whitespace"]) {
    const element = row(id);
    expect(element.querySelector(".markdown")).toBeNull();
    expect(element.querySelector(".message-author")?.textContent).toBe(bot.name);
    expect(element.querySelector(':scope > .avatar-size-28[data-variant="circle"]')).not.toBeNull();
    expect(element.querySelector(".worker-card .task-status, .worker-card .worker-detail")).not.toBeNull();
    expect(element.querySelector(".worker-card .worker-cancel")).toBeNull();
    expect(element.querySelector(".worker-card + .message-time > time")).not.toBeNull();
  }
  expect(doc.querySelector(".message-author time, .worker-only-time, .date-rule time")).toBeNull();
  for (const id of ["missing", "invalid"]) expect(row(id).querySelector("time")).toBeNull();
  expect(row("file").querySelector(".user-bubble .message-attachments")).not.toBeNull();
  expect(row("attached").querySelector(".message-attachments + .message-time > time")).not.toBeNull();
  expect(row("handoff").querySelector(".secret-handoff + .message-time > time")).not.toBeNull();
  expect(row("handoff").querySelectorAll(".secret-handoff button")).toHaveLength(2);
  expect(row("question").querySelector(".question-card + .message-time > time")).not.toBeNull();
  expect(row("collaboration").querySelector(".collaboration-card + .message-time > time")).not.toBeNull();
  expect(doc.querySelectorAll(".assistant-message:not([data-message-id]) > .avatar + .message-content .worker-card + .message-time > time")).toHaveLength(1);
  for (const id of ["user", "failed", "file", "attached", "question", "collaboration", "reply", "pure", "whitespace", "legacy", "thinking"]) {
    const times = row(id).querySelectorAll("time");
    expect(times).toHaveLength(1);
    expect(times[0].dateTime).toBe(created_at);
    expect(times[0].matches(".message-time:last-child > time")).toBe(true);
    if (["user", "failed", "file"].includes(id)) expect(times[0].parentElement?.previousElementSibling?.className).toBe("user-bubble");
  }
  for (const id of ["user", "reply", "legacy"]) expect(row(id).querySelector(".message-copy")).not.toBeNull();
  for (const id of ["failed", "file", "pure", "whitespace", "question", "collaboration", "thinking", "partial", "stopped", "sending"]) {
    expect(row(id).querySelector(".message-copy")).toBeNull();
  }
  expect(row("reply").querySelector(".markdown")?.textContent).toBe("I will follow up.");
  expect(row("legacy").querySelector(".markdown strong")?.textContent).toBe("Historical explanation");
  expect(row("legacy").querySelector(".worker-card")).not.toBeNull();
  expect(row("thinking").querySelector(".thinking")).not.toBeNull();
  expect(row("thinking").querySelector(".message-content > .markdown")).toBeNull();
});
