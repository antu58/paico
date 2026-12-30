// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { HandoffCard } from "../api/models";
import { AllSessions } from "./SessionList";
import { emptySession } from "../api/sessions";
import { previewSeed } from "../api/seed";
import { CardHistory, Handoff } from "./Handoff";

let host: HTMLDivElement, root: Root;
const card: HandoffCard = {
  id:"a", task_id:"task", task_code:"T-101", kind:"request", from_kind:"pai", to_kind:"device",
  from_name:"A", to_name:"Mac", description:"Check release", status:"running",
  need_callback:true, created_seq:1, created_at:"2026-12-16T12:00:00Z",
};
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal = function(){this.open=true};
  HTMLDialogElement.prototype.close = function(){this.open=false};
  host=document.body.appendChild(document.createElement("div"));
  root=createRoot(host);
});
afterEach(() => {
  act(()=>root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});
async function click(label:string) {
  const button=Array.from(document.querySelectorAll("button")).find(b=>b.textContent?.endsWith(label));
  expect(button).toBeDefined();
  await act(async()=>button!.click());
}

async function toggle(id="a") {
  await act(async()=>host.querySelector<HTMLButtonElement>(`[data-card-id="${id}"] .activity-toggle`)!.click());
}

it.each(["zh","en"] as const)("shows direction and folds the full handoff in %s", async lang=>{
  const bots=previewSeed(lang).bots;
  const ella=bots.find(b=>b.kind==="secretary")!, dev=bots[0];
  const zh=lang==="zh";
  const current=dev;
  const request={...card,from_bot_id:ella.bot_id,to_kind:"pai",to_bot_id:dev.bot_id,
    title:"**Release**",request_preview:"### Notes",description:"### Notes\n- **Check** [file](file:///fixture)\n\n| A | B |\n|---|---|\n| 1 | 2 |\n"+"testing ".repeat(300)};
  const props={lang,bots,api:{attachmentContent:vi.fn()}};
  act(()=>root.render(<>
    <Handoff {...props} current={current} card={request}/>
    <Handoff {...props} current={ella} card={{...request,id:"send"}}/>
    <Handoff {...props} current={ella} card={{...card,id:"device"}}/>
    <Handoff {...props} current={ella} card={{...card,id:"update",kind:"receipt",receipt_source:"reply",from_kind:"device",from_name:"Mac",to_kind:"pai"}}/>
  </>));
  for (const id of ["a","send"]) {
    const button=host.querySelector(`[data-card-id="${id}"] .activity-toggle`)!;
    expect(button.textContent).toContain(id==="a" ? (zh?"← 收到 艾拉 的请求":"← Request from Ella") : (zh?"→ 向 开发派派 发起请求":"→ Request to Dev Pai"));
    expect(button.textContent).toContain("Release");
    expect(button.textContent).not.toContain("Notes");
  }
  expect(host.textContent).toContain(zh?"→ 向 Mac 发起请求":"→ Request to Mac");
  expect(host.textContent).toContain(zh?"← 收到 Mac 的回执":"← Reply from Mac");
  expect(host.querySelector(".activity-summary,.activity-toggle .task-status")).toBeNull();
  expect(host.textContent).not.toContain("testing");
  await toggle();
  expect(host.textContent).toContain("Notes Check file A B 1 2");
  expect(host.textContent).not.toMatch(/###|file:|\*\*|[|]/);
  await toggle();
  expect(host.querySelector(".activity-content")).toBeNull();
});

it("shows the latest empty anchor in topics, without echoing results on a folded handoff",async()=>{
  const reply="已核对两种布局。";
  const receipt:HandoffCard={...card,kind:"receipt",receipt_source:"reply",outcome:"done",to_kind:"pai",to_name:"B",title:"横排图规范",
    description:"",reply_preview:reply,need_callback:false};
  const session={...emptySession("topic","B","横排图规范"),source_bot_id:"missing",
    messages:[{role:"assistant" as const,content:"",task_card:receipt,message_id:"a",created_at:card.created_at}]};
  const taskCards=vi.fn(async()=>({cards:[{...receipt,description:reply+"规范".repeat(6000)+"全文末尾"}]}));
  act(()=>root.render(<>
    <AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn(),taskCards}}/>
  </>));
  expect(host.querySelector(".all-session-text small")?.textContent).toBe("← 收到 A 的回执 · 横排图规范");
  expect(host.querySelector(".activity-toggle")?.textContent).not.toContain(reply);
  expect(taskCards).not.toHaveBeenCalled();
  await toggle();
  expect(host.textContent).toContain("全文末尾");
});

it("never copies an unfiltered request into a folded card and simplifies cached topic links",async()=>{
  const request={...card,to_kind:"pai",status:"pending",progress_note:"",description:"请核对 token=QA1063CANARY 完成情况。"};
  const session={...emptySession("topic","B"),collaboration_id:"a",last_message_preview:"排队中 · 复核 [资料](file:///fixture)"};
  act(()=>root.render(<>
    <AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={request} lang="zh" api={{attachmentContent:vi.fn()}}/>
    <Handoff card={{...request,id:"b",request_preview:"请核对 token=[redacted] 完成情况。"}} lang="zh" api={{attachmentContent:vi.fn()}}/>
  </>));
  expect(host.textContent).not.toContain("QA1063CANARY");
  expect(host.textContent).not.toContain("token=");
  expect(host.querySelector(".all-session-text small")?.textContent).toBe("排队中 · 复核 资料");
  await toggle();
  expect(host.querySelector(".activity-content")?.textContent).toContain("QA1063CANARY");
});

it("keeps a direction without a title and does not replace a newer message with a card",()=>{
  const anchor={role:"assistant" as const,content:"",message_id:"a",created_at:card.created_at,task_card:{...card,status:"canceled"}};
  const session={...emptySession("topic","B"),messages:[anchor]};
  const next={...session,session_id:"next",last_message_preview:"后续回复",messages:[anchor,{...anchor,message_id:"b",task_card:undefined,content:"后续回复"}]};
  act(()=>root.render(<AllSessions sessions={[session,next]} select={vi.fn()} mutate={vi.fn()}/>));
  expect([...host.querySelectorAll(".all-session-text small")].map(el=>el.textContent)).toEqual(["→ 向 Mac 发起请求","后续回复"]);
});

it("discloses the dispatched model and native effort only on expansion",async()=>{
  act(()=>root.render(<Handoff card={{...card,model:"fixture",thinking:"max"}} lang="zh" api={{attachmentContent:vi.fn()}}/>));
  expect(host.textContent).not.toContain("fixture · 最大");
  await toggle();
  expect(host.textContent).toContain("fixture · 最大");
});

it("keeps details usable while stopping only the expanded request once", async()=>{
  let finish!: (ok:boolean)=>void;
  const stop=vi.fn(()=>new Promise<boolean>(resolve=>{finish=resolve}));
  const openTask=vi.fn();
  const render=(status:string)=>act(()=>root.render(<Handoff card={{...card,status}} lang="en"
    api={{attachmentContent:vi.fn()}} openTask={openTask} stop={stop}/>));
  render("running");
  await toggle();
  await click("View task details");
  expect(stop).not.toHaveBeenCalled();
  await click("Stop");
  expect(host.querySelector(".activity-stop:disabled")).toBeTruthy();
  await click("Stop");
  expect(stop).toHaveBeenCalledExactlyOnceWith(card.id);
  await click("View task details");
  expect(openTask).toHaveBeenCalledTimes(2);
  render("done");
  await act(async()=>finish(true));
  expect(host.querySelector(".activity-stop")).toBeNull();
  expect(host.querySelector(".activity-task")).toBeTruthy();
  expect(host.querySelector(".activity-toggle")?.getAttribute("aria-expanded")).toBe("true");
});

it("omits unavailable actions and never shows stop on an incoming request",async()=>{
  const current=previewSeed("en").bots[0];
  const props={lang:"en" as const,api:{attachmentContent:vi.fn()},current};
  act(()=>root.render(<>
    <Handoff {...props} card={card}/>
    <Handoff {...props} card={{...card,id:"b",to_kind:"pai",to_bot_id:current.bot_id}} stop={vi.fn()} openTask={vi.fn()}/>
  </>));
  await toggle();
  expect(host.querySelector(".activity-actions")).toBeNull();
  await toggle("b");
  expect(host.querySelector(".activity-task")).toBeTruthy();
  expect(host.querySelector(".activity-stop")).toBeNull();
});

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
  await toggle();
  await click("Stop");
  expect(stop).toHaveBeenCalledExactlyOnceWith("a");
  render("failed");
  expect(host.textContent).not.toContain("Stop");
  const anchor=host.querySelector<HTMLElement>("#message-source")!;
  anchor.scrollIntoView=vi.fn();
  await toggle("b");
  await click("Reply to T-101");
  expect(document.activeElement).toBe(anchor);
  expect(anchor.scrollIntoView).toHaveBeenCalledOnce();
  expect(api.taskReport).not.toHaveBeenCalled();
  expect(host.textContent).toContain("Build failed");
  expect(host.textContent).toContain("Result");
  await click("Result");
  expect(host.textContent).toContain("first page");
  await click("Next page");
  expect(api.taskReport).toHaveBeenLastCalledWith("shared","r",10);
  expect(host.textContent).toContain("last page");
  expect(host.textContent).not.toContain("Next page");
});

const raw="### Report\n| input | result |\n[file](file:///fixture)\n"+"details ".repeat(300);
it.each([{outcome:"done"},{outcome:"failed",phase:"succeeded"}])("keeps the handoff neutral when preparing a reply fails: %o",async state=>{
  const receipt:HandoffCard={...card,...state,kind:"receipt",receipt_source:"reply",from_kind:"device",from_name:"dev",to_kind:"pai",status:"failed",description:"设备输出"};
  act(()=>root.render(<Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn()}}/>));
  expect(host.textContent).toBe("← 收到 dev 的回执");
  expect(host.querySelector(".task-status")).toBeNull();
  await toggle();
  expect(host.textContent).not.toMatch(/重新整理|已完成|未能完成|失败|受阻|[!✓]/);
  expect(host.textContent).toContain("设备输出");
});

it.each(["device","pai"])("keeps cached %s references out of the transcript",async from_kind=>{
  const receipt:HandoffCard={...card,from_kind,to_kind:"pai",kind:"receipt",outcome:"done",
    description:raw,result_summary:raw,progress_note:raw,need_callback:false};
  act(()=>root.render(<Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn()}}/>));
  expect(host.textContent).not.toMatch(/###|file:|details/);
  await toggle();
  expect(host.textContent).not.toContain("资料已交给派派整理");
  expect(host.textContent).toContain("details");
  expect(host.textContent).not.toMatch(/###|file:/);
});
it("loads only the exact activity, not the most recent page of task history",async()=>{
  const receipt:HandoffCard={...card,kind:"receipt",from_kind:"pai",to_kind:"pai",outcome:"failed",
    description:"",reason:"No access",need_callback:false};
  const taskCards=vi.fn(async()=>({cards:[{...receipt,description:raw}]}));
  act(()=>root.render(<Handoff card={receipt} lang="en" api={{attachmentContent:vi.fn(),taskCards}}/>));
  expect(taskCards).not.toHaveBeenCalled();
  await toggle();
  expect(host.textContent).toContain("No access");
  expect(taskCards).toHaveBeenCalledWith("task",0,expect.any(AbortSignal),"a");
  expect(host.textContent).toContain("details");
  expect(host.textContent).not.toMatch(/###|file:/);
});
it("opens the device output directly, not an incoming report attachment",async()=>{
  const receipt:HandoffCard={...card,kind:"receipt",from_kind:"device",to_kind:"pai",outcome:"done",
    description:"",output_report_id:"out",attachments:[{kind:"report",ref:"in",display_name:"Input"}],need_callback:false};
  const taskReport=vi.fn(async(_task:string,_id:string,offset:number)=>({text:offset?"end":raw,next_offset:offset+10,report_chars:20}));
  act(()=>root.render(<Handoff card={receipt} lang="en" api={{attachmentContent:vi.fn(),taskReport}}/>));
  expect(taskReport).not.toHaveBeenCalled();
  await toggle();
  expect(taskReport).toHaveBeenCalledWith("task","out",0);
  expect(host.textContent).toContain("Input");
  await click("Next page");
  expect(taskReport).toHaveBeenCalledWith("task","out",10);
  expect(host.textContent).toContain("end");
});

it.each(["canceled","failed","done"])("keeps a terminal %s request compact without inventing a receipt",async status=>{
  const terminal={...card,status,need_callback:status==="canceled",result_summary:raw};
  act(()=>root.render(<Handoff card={terminal} lang="en" api={{attachmentContent:vi.fn()}}/>));
  expect(host.textContent).not.toMatch(/file:|###|Reply to|sent to Pai/);
  await toggle();
  expect(host.textContent).toContain("details");
  expect(host.textContent).not.toMatch(/###|file:/);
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

it("attributes a lost connection to dispatch and ignores a cached result label",()=>{
  const receipt:HandoffCard={...card,kind:"receipt",from_kind:"device",from_name:"dev",to_kind:"pai",
    receipt_source:"dispatch",status:"failed",title:"桌面版预览",reason:"设备离线",description:"检查执行工具状态和任务要求"};
  const session={...emptySession("topic","B"),last_message_preview:"失败 · 桌面版预览",
    messages:[{role:"assistant" as const,content:"",task_card:receipt,message_id:"a",created_at:card.created_at}]};
  act(()=>root.render(<><AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn()}}/></>));
  for (const node of [".activity-toggle",".all-session-text small"]) {
    expect(host.querySelector(node)?.textContent).toBe("← 收到调度反馈 · dev · 桌面版预览");
  }
});
