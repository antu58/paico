// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { HandoffCard } from "../api/models";
import { CardHistory, Handoff } from "./Handoff";

let host: HTMLDivElement, root: Root;
const card: HandoffCard = {
  id:"a", task_id:"task", task_code:"T-101", kind:"request", from_kind:"pai", to_kind:"device",
  from_name:"A", to_name:"Mac", description:"Check release", status:"running",
  need_callback:true, created_seq:1, created_at:"2026-12-16T12:00:00Z",
};
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  host=document.body.appendChild(document.createElement("div"));
  root=createRoot(host);
});
afterEach(() => {
  act(()=>root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});
async function click(label:string) {
  const button=Array.from(host.querySelectorAll("button")).find(b=>b.textContent===label);
  expect(button).toBeDefined();
  await act(async()=>button!.click());
}

it("stops only the request, anchors the separate receipt and pages the referenced report", async()=>{
  const stop=vi.fn(async()=>true);
  const api={
    attachmentContent:vi.fn(),
    taskReport:vi.fn(async(_task:string,_id:string,offset:number)=>({
      text:offset?"last page":"first page",next_offset:offset+10,report_chars:20,
    })),
  };
  const receipt:HandoffCard={
    ...card,id:"b",kind:"receipt",reply_to_message_id:"source",created_seq:2,
    need_callback:false,outcome:"failed",description:"Build failed",from_kind:"device",to_kind:"pai",
    from_name:"Mac",to_name:"A",attachments:[{kind:"report",ref:"r",task_id:"shared",display_name:"Result"}],
  };
  const render=(status:string)=>act(()=>root.render(<>
    <div tabIndex={-1} id="message-source"><Handoff card={{...card,status}} lang="en" api={api} stop={stop}/></div>
    <Handoff card={receipt} lang="en" api={api} stop={stop}/>
  </>));
  render("running");
  await click("Stop");
  expect(stop).toHaveBeenCalledExactlyOnceWith("a");
  render("failed");
  expect(host.textContent).not.toContain("Stop");
  const anchor=host.querySelector<HTMLElement>("#message-source")!;
  anchor.scrollIntoView=vi.fn();
  await click("Reply to T-101");
  expect(document.activeElement).toBe(anchor);
  expect(anchor.scrollIntoView).toHaveBeenCalledOnce();
  expect(api.taskReport).not.toHaveBeenCalled();
  await click("Result");
  expect(host.textContent).toContain("first page");
  await click("Next page");
  expect(api.taskReport).toHaveBeenLastCalledWith("shared","r",10);
  expect(host.textContent).toContain("last page");
  expect(host.textContent).not.toContain("Next page");
});

it("opens history on demand and uses the last creation sequence as an exclusive cursor", async()=>{
  const taskCards=vi.fn(async(_task:string,cursor:number)=>({
    cards:Array.from({length:cursor?1:50},(_,i)=>({...card,id:String(cursor?1:51-i),created_seq:cursor?1:51-i})),
  }));
  await act(async()=>root.render(<CardHistory task="task" lang="en" api={{attachmentContent:vi.fn(),taskCards}}/>));
  expect(taskCards).not.toHaveBeenCalled();
  await click("Run history");
  expect(host.querySelectorAll("details")).toHaveLength(1);
  expect(host.querySelector("details")?.open).toBe(false);
  await click("Earlier");
  expect(taskCards.mock.calls.map(([,cursor])=>cursor)).toEqual([0,2]);
  expect(host.querySelectorAll("[data-card-id]")).toHaveLength(51);
  expect(host.textContent).not.toContain("Earlier");
});
