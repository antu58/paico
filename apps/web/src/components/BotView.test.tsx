// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { BotView } from "./BotView";
import { previewSeed } from "../api/seed";
import { createPreviewApi } from "../api/preview";
import { emptySession } from "../api/sessions";
import type { Message } from "../api/models";

afterEach(() => vi.unstubAllGlobals());

it("keeps pure worker cards compact, renders mixed historical messages and retains cancellation and status", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  const state = previewSeed();
  const bot = state.bots[0];
  const worker = {...state.workers[0], status: "running" as const};
  state.workers = [worker];
  const created_at = new Date().toISOString();
  const message = (message_id: string, content: string, fields: Partial<Message> = {}): Message =>
    ({message_id, role: "assistant", content, created_at, ...fields});
  const session = {...emptySession("worker-card-test", bot.bot_id, "Tasks"), messages: [
    message("pure", "", {worker_ids: [worker.worker_id]}),
    message("whitespace", " \n ", {workers: [{id: "summarized", status: "queued"}]}),
    message("reply", "I will follow up."),
    message("legacy", "**Historical explanation**", {worker_ids: [worker.worker_id]}),
    message("thinking", "", {worker_ids: [worker.worker_id], thinking: "Checking requirements"}),
  ]};
  const api = createPreviewApi({getItem: () => null, setItem: () => {}}, 0);
  const noop = () => {};
  const ok = async () => true;
  const markup = renderToStaticMarkup(<BotView
    state={state} bot={bot} session={session} sessions={[session]}
    selectSession={noop} newSession={noop} closeSession={noop} mutate={ok}
    cancelWorker={ok} cancelCollaboration={ok} send={ok} chatOperation={ok}
    attachmentApi={api} attachmentDrafts={[]} draftSessionIds={[]} uploadFiles={async()=>{}} removeAttachment={noop}
    attachmentError={noop} openList={noop} openNode={noop} openProject={noop} openGroup={noop}
    panel={false} panelLayout="inline" requestDeleteMember={noop} setPanel={noop}
  />);
  const doc = new DOMParser().parseFromString(markup, "text/html");
  const row = (id: string) => doc.querySelector(`[data-message-id="${id}"]`)!;
  for (const id of ["pure", "whitespace"]) {
    const element = row(id);
    expect(element.classList.contains("worker-only-message")).toBe(true);
    expect(element.querySelector(".markdown, .message-author, .avatar")).toBeNull();
    expect(element.querySelector(".worker-card .task-status")).not.toBeNull();
    expect(element.querySelector(".worker-card .worker-cancel")).not.toBeNull();
    expect(element.querySelector(".worker-only-time")?.textContent).not.toBe("");
  }
  expect(row("reply").querySelector(".markdown")?.textContent).toBe("I will follow up.");
  expect(row("legacy").classList.contains("worker-only-message")).toBe(false);
  expect(row("legacy").querySelector(".markdown strong")?.textContent).toBe("Historical explanation");
  expect(row("legacy").querySelector(".worker-card")).not.toBeNull();
  expect(row("thinking").classList.contains("worker-only-message")).toBe(false);
  expect(row("thinking").querySelector(".thinking")).not.toBeNull();
  expect(row("thinking").querySelector(".message-content > .markdown")).toBeNull();
});
