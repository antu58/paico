// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ToastProvider } from "./Toast";
import { WorkerDecisionQuestion } from "./WorkerDecisionQuestion";
import { SessionWorkerCard } from "./BotView";
import { previewSeed } from "../api/seed";

let root: Root, host: HTMLDivElement;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const card = (kind: "permission" | "decision", lang: "zh" | "en" = "zh") =>
  previewSeed(lang).sessions.find(s => s.session_id === "session-preview-" + kind)!.messages[1].question_card!.worker_decision!;

it("shows native commands verbatim without treating shell characters as Markdown",async()=>{
  const request={...card("permission"),live_request:"one",summary:"printf `date` **/*.md"};
  await act(async()=>root.render(<WorkerDecisionQuestion card={request} lang="zh" disabled={false} submit={vi.fn()}/>));
  expect(host.textContent).toContain(request.summary);
  expect(host.textContent).toContain("权限申请");
});

it("renders an accessible permission request with path, guide and cancel option", async () => {
  const submit = vi.fn(async () => true);
  await act(async () => root.render(<WorkerDecisionQuestion card={card("permission")} lang="zh" disabled={false} submit={submit}/>));
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("系统权限受阻");
  expect(host.querySelector(".worker-decision-node")?.textContent).toBe("MacBook Pro");
  expect(host.querySelector("code")?.textContent).toBe(card("permission").blocked_path);
  expect(host.textContent).toContain(card("permission").guide);
  expect(host.querySelector("input")).toBeNull();
  expect(host.querySelector(".decision-option div")?.textContent).toBe("已放行，重试");
  await act(async () => host.querySelector<HTMLButtonElement>(".worker-decision-cancel")!.click());
  expect(submit).toHaveBeenCalledWith("cancel", undefined);
});

it("submits a custom note once, disables every control while pending, and unlocks after a failed request", async () => {
  let resolve: (value: boolean) => void = () => {};
  const submit = vi.fn(() => new Promise<boolean>(r => { resolve = r; }));
  await act(async () => root.render(<ToastProvider lang="en"><WorkerDecisionQuestion card={card("decision", "en")} lang="en" disabled={false} submit={submit}/></ToastProvider>));
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("Decision needed");
  expect(host.querySelectorAll("button")).toHaveLength(4);
  expect(host.querySelector(".worker-decision-guide")).toBeNull();
  const input = host.querySelector("input")!;
  expect(input.placeholder).toBe("Add a note or enter your own decision…");
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "  Keep dates  ");
    input.dispatchEvent(new Event("input", {bubbles: true}));
  });
  const button = host.querySelector<HTMLButtonElement>("button.primary")!;
  expect(button.disabled).toBe(false);
  const choice = host.querySelector<HTMLButtonElement>(".decision-option")!;
  act(()=>choice.click());
  expect(submit).not.toHaveBeenCalled();
  act(() => { button.click(); button.click(); });
  expect(submit).toHaveBeenCalledExactlyOnceWith("merge", "Keep dates");
  expect(button.textContent).toBe("Submitting…");
  expect([...host.querySelectorAll("button,input")].every(el => (el as HTMLButtonElement).disabled)).toBe(true);
  await act(async () => resolve(false));
  expect(document.querySelector(".toast [role=alert]")?.textContent).toBe("Could not submit. Try again.");
  expect(button.disabled).toBe(false);
  await act(async () => root.render(<ToastProvider lang="en"><WorkerDecisionQuestion card={card("decision", "en")} lang="en" disabled submit={submit}/></ToastProvider>));
  expect([...host.querySelectorAll("button,input")].every(el => (el as HTMLButtonElement).disabled)).toBe(true);
  button.click();
  expect(submit).toHaveBeenCalledTimes(1);
});

it.each([["zh","取消任务"],["en","Cancel task"]] as const)("adds an independent soft cancel to a %s card without one", async (lang,label) => {
  const submit=vi.fn(async()=>true);
  const question={...card("decision",lang),options:[{id:"continue",label:"Continue",style:"primary" as const}]};
  await act(async()=>root.render(<WorkerDecisionQuestion card={question} lang={lang} disabled={false} submit={submit}/>));
  const buttons=host.querySelectorAll<HTMLButtonElement>("button");
  expect(buttons).toHaveLength(3);
  expect(buttons[1].textContent).toBe(label);
  expect(buttons[1].classList.contains("worker-decision-cancel")).toBe(true);
  act(()=>{buttons[1].click();buttons[1].click();});
  expect(submit).toHaveBeenCalledExactlyOnceWith("cancel",undefined);
});

it.each([
  {id:"cancel",label:"Cancel"}, {id:"reject",label:"Reject"},
  {id:"danger-cancel",label:"Stop",style:"danger" as const},
  {id:"deny_access",label:"Deny",style:"danger" as const},
])("does not duplicate a cancellation option $id",async option=>{
  await act(async()=>root.render(<WorkerDecisionQuestion card={{...card("decision"),options:[option]}} lang="en" disabled={false} submit={async()=>true}/>));
  expect(host.querySelectorAll(".worker-decision-cancel")).toHaveLength(1);
  expect(host.querySelector("button")?.textContent).toBe("Cancel task");
});

it("localizes the waiting worker status", async () => {
  await act(async () => root.render(<SessionWorkerCard worker={{id:"worker",status:"waiting_user"}} lang="en"/>));
  expect(host.querySelector(".task-status")?.textContent).toBe("Waiting for you");
  await act(async () => root.render(<SessionWorkerCard worker={{id:"worker",status:"waiting_user"}} lang="zh"/>));
  expect(host.querySelector(".task-status")?.textContent).toBe("等待你确认");
});

it("submits text alone without inventing an option", async () => {
  const submit = vi.fn(async () => true);
  await act(async () => root.render(<WorkerDecisionQuestion card={card("decision")} lang="zh" disabled={false} submit={submit}/>));
  const input = host.querySelector("input")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(input, "  只汇总风险  ");
    input.dispatchEvent(new Event("input", {bubbles:true}));
  });
  await act(async () => host.querySelector<HTMLButtonElement>("button.primary")!.click());
  expect(submit).toHaveBeenCalledExactlyOnceWith("", "只汇总风险");
});
