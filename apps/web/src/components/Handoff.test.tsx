// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { HandoffCard } from "../api/models";
import { SessionPreview } from "./CollaborationCard";
import { mergeMessageChanges } from "../api/workspaceSync";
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
    title:"**Release**",description:"### Notes\n- **Check** [file](file:///fixture)\n\n| A | B |\n|---|---|\n| 1 | 2 |\n"+"testing ".repeat(300)};
  const props={lang,bots,api:{attachmentContent:vi.fn()}};
  act(()=>root.render(<>
    <Handoff {...props} current={current} card={request}/>
    <Handoff {...props} current={ella} card={{...request,id:"send"}}/>
    <Handoff {...props} current={ella} card={{...card,id:"device"}}/>
    <Handoff {...props} current={ella} card={{...card,id:"update",kind:"receipt",receipt_source:"reply",from_kind:"device",from_name:"Mac",to_kind:"pai"}}/>
  </>));
  for (const id of ["a","send"]) {
    const button=host.querySelector(`[data-card-id="${id}"] .activity-toggle`)!;
    expect(button.getAttribute("aria-label")).toContain(id==="a" ? (zh?"来自 艾拉":"From Ella") : (zh?"发给 开发派派":"To Dev Pai"));
    expect(button.textContent).toContain("Release");
    expect(button.textContent).not.toContain("Notes");
  }
  expect(host.querySelector('[data-card-id="device"] button')?.getAttribute("aria-label")).toBe(zh?"发给 Mac":"To Mac");
  expect(host.querySelector('[data-card-id="update"] button')?.getAttribute("aria-label")).toBe(zh?"来自 Mac":"From Mac");
  expect(host.querySelector(".activity-toggle .task-status")).toBeNull();
  expect(host.querySelectorAll(".activity-peer .avatar")).toHaveLength(2);
  expect(host.querySelectorAll(".activity-peer svg")).toHaveLength(2);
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
    description:"",need_callback:false};
  const session={...emptySession("topic","B","横排图规范"),source_bot_id:"missing",
    messages:[{role:"assistant" as const,content:"",task_card:receipt,message_id:"a",created_at:card.created_at}]};
  const taskCards=vi.fn(async()=>({cards:[{...receipt,description:reply+"规范".repeat(6000)+"全文末尾"}]}));
  act(()=>root.render(<>
    <AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn(),taskCards}}/>
  </>));
  expect(host.querySelector(".all-session-text small")?.textContent).toBe("来自 A · 横排图规范");
  expect(host.querySelector(".activity-toggle")?.textContent).not.toContain(reply);
  expect(taskCards).not.toHaveBeenCalled();
  await toggle();
  expect(host.textContent).toContain("全文末尾");
});

it("keeps peer handoffs through a cold snapshot, delta and open without showing normal text",()=>{
  const session={...emptySession("topic","B"),source_bot_id:"A",collaboration_id:null,history_pending:true,
    handoff_preview:true,last_message_preview:"发给 A · 主题"};
  const render=(s:ReturnType<typeof emptySession>)=>{
    act(()=>root.render(<SessionPreview compact session={s} bots={[]} lang="zh"/>));
    return host.textContent;
  };
  expect(render(session)).toBe("发给 A · 主题");
  const receipt={...card,kind:"receipt" as const,from_kind:"pai" as const,from_bot_id:"B",to_kind:"pai" as const,to_bot_id:"A",to_name:"A",title:"主题"};
  const delta=mergeMessageChanges(session,{...session,messages:[{message_id:"r",role:"assistant",content:"",created_at:card.created_at,task_card:receipt}]},["r"]);
  expect(render(delta)).toBe("发给 A · 主题");
  const opened=mergeMessageChanges(delta,{...delta,history_pending:false});
  expect(render(opened)).toBe("发给 A · 主题");
  const body="发给 A · 普通正文";
  const normal=mergeMessageChanges(opened,{...opened,handoff_preview:false,last_message_preview:body,
    messages:[{message_id:"n",role:"assistant",content:body,created_at:card.created_at}]},["n"]);
  expect(render(normal)).toBe("");
  expect(render({...normal,history_pending:true,messages:[]})).toBe("");
});

it("never copies an unfiltered request into a folded card and simplifies cached topic links",async()=>{
  const request={...card,to_kind:"pai",status:"pending",progress_note:"",description:"请核对 token=QA1063CANARY 完成情况。"};
  const session={...emptySession("topic","B"),collaboration_id:"a",last_message_preview:"排队中 · 复核 [资料](file:///fixture)"};
  act(()=>root.render(<>
    <AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={request} lang="zh" api={{attachmentContent:vi.fn()}}/>
    <Handoff card={{...request,id:"b",description:"请核对 token=[redacted] 完成情况。"}} lang="zh" api={{attachmentContent:vi.fn()}}/>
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
  expect([...host.querySelectorAll(".all-session-text small")].map(el=>el.textContent)).toEqual(["发给 Mac","后续回复"]);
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
  const task={...previewSeed("en").tasks[0],id:"task",activities:[{id:"a",activity_type:"device_run" as const,status:"running",summary:"",updated_at:""}]};
  const render=(status:string)=>act(()=>root.render(<Handoff card={{...card,status}} lang="en"
    api={{attachmentContent:vi.fn()}} activity={{id:"a",tasks:[task],open:openTask}} stop={stop}/>));
  render("running");
  await toggle();
  await click("View activity details");
  expect(openTask).toHaveBeenCalledExactlyOnceWith(task,"a");
  expect(stop).not.toHaveBeenCalled();
  await click("Stop");
  expect(host.querySelector(".activity-stop:disabled")).toBeTruthy();
  await click("Stop");
  expect(stop).toHaveBeenCalledExactlyOnceWith(card.id);
  await click("View activity details");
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
    <Handoff {...props} card={{...card,id:"b",to_kind:"pai",to_bot_id:current.bot_id}} stop={vi.fn()} activity={{id:"b",tasks:previewSeed("en").tasks,open:vi.fn()}}/>
  </>));
  await toggle();
  expect(host.querySelector(".activity-actions")).toBeNull();
  await toggle("b");
  expect(host.querySelector(".activity-task")).toBeNull();
  expect(host.querySelector(".activity-stop")).toBeNull();
});

it("stops only the request, anchors the separate receipt and pages the referenced report", async()=>{
  const stop=vi.fn(async()=>true), jumpToMessage=vi.fn();
  const api={
    attachmentContent:vi.fn(),
    taskReport:vi.fn(async(_task:string,_id:string,offset:number)=>({
      text:offset?"last page":"first page",next_offset:offset+10,report_chars:20,
    })),
  };
  const receipt:HandoffCard={
    ...card,id:"b",kind:"receipt",receipt_source:"reply",reply_to_message_id:"source",created_seq:2,
    need_callback:false,outcome:"failed",description:"Build failed",from_kind:"device",to_kind:"pai",
    from_name:"Mac",to_name:"A",attachments:[{kind:"report",ref:"r",task_id:"shared",display_name:"Result"}],
  };
  const render=(status:string)=>act(()=>root.render(<>
    <Handoff card={{...card,status}} lang="en" api={api} stop={stop}/>
    <Handoff card={receipt} lang="en" api={api} stop={stop} jumpToMessage={jumpToMessage}/>
  </>));
  render("running");
  await toggle();
  await click("Stop");
  expect(stop).toHaveBeenCalledExactlyOnceWith("a");
  render("failed");
  expect(host.textContent).not.toContain("Stop");
  await toggle("b");
  const locate=host.querySelector(".activity-actions .activity-locate");
  expect(locate?.querySelector("svg")).toBeTruthy();
  expect(locate?.closest(".activity-content")?.firstElementChild?.textContent).toContain("Build failed");
  await click("Locate original message");
  expect(jumpToMessage).toHaveBeenCalledExactlyOnceWith("source");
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
  expect(host.querySelector("button")?.getAttribute("aria-label")).toBe("来自 dev");
  expect(host.querySelector(".task-status")).toBeNull();
  await toggle();
  expect(host.textContent).not.toMatch(/重新整理|已完成|未能完成|失败|受阻|[!✓]/);
  expect(host.textContent).toContain("设备输出");
});

it("keeps the returned report and dispatch notice independently readable",async()=>{
  const receipt:HandoffCard={...card,kind:"receipt",from_kind:"device",from_name:"Mac",to_kind:"pai",to_name:"A",status:"failed",receipt_source:"reply",description:"",need_callback:false};
  const notice:HandoffCard={...receipt,id:"notice",reply_to_message_id:receipt.id,receipt_source:"dispatch",title:"回执整理",description:"设备已返回结果，整理回执超时。"};
  const taskCards=vi.fn(async()=>({cards:[{...receipt,description:"原始报告"}]}));
  const api={attachmentContent:vi.fn(),taskCards};
  act(()=>root.render(<>{[receipt,notice].map(row=><Handoff key={row.id} card={row} lang="zh" api={api} jumpToMessage={vi.fn()}/>)}</>));
  expect(Array.from(host.querySelectorAll(".activity-toggle"),e=>e.getAttribute("aria-label"))).toEqual(["来自 Mac","来自 调度系统 · Mac · 回执整理"]);
  expect(host.textContent).not.toMatch(/超时|失败|已完成|原始报告|[!✓]/);
  await toggle("notice");
  expect(host.textContent).toContain(notice.description);
  expect(host.querySelector(".activity-locate")).toBeNull();
  expect(taskCards).not.toHaveBeenCalled();
  await toggle();
  expect(Array.from(host.querySelectorAll(".reference-text"),e=>e.textContent)).toEqual(["原始报告",notice.description]);
  expect(taskCards).toHaveBeenCalledOnce();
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
    description:"",need_callback:false};
  const taskCards=vi.fn(async()=>({cards:[{...receipt,description:"No access\n"+raw}]}));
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
    receipt_source:"dispatch",status:"failed",title:"桌面版预览",description:"设备离线"};
  const session={...emptySession("topic","B"),last_message_preview:"失败 · 桌面版预览",
    messages:[{role:"assistant" as const,content:"",task_card:receipt,message_id:"a",created_at:card.created_at}]};
  act(()=>root.render(<><AllSessions sessions={[session]} select={vi.fn()} mutate={vi.fn()}/>
    <Handoff card={receipt} lang="zh" api={{attachmentContent:vi.fn()}}/></>));
  const label="来自 调度系统 · dev · 桌面版预览";
  expect(host.querySelector(".activity-toggle")?.getAttribute("aria-label")).toBe(label);
  expect(host.querySelector(".all-session-text small")?.textContent).toBe(label);
});

it.each(["request","receipt"] as const)("uses opposite views of one authenticated %s without a second reply", async kind=>{
  const bots=previewSeed("zh").bots;
  const a=bots.find(b=>b.kind==="secretary")!, b=bots[0];
  const received=kind==="receipt";
  const [from,to]=received?[b,a]:[a,b];
  const handoff:HandoffCard={...card,kind,from_bot_id:from.bot_id,to_bot_id:to.bot_id,from_name:"旧名称甲",to_name:"旧名称乙",
    to_kind:"pai",receipt_source:received?"reply":undefined,elapsed_ms:received?65_344:undefined,title:"外观复核",
    attachments:[{kind:"file",ref:"alias",display_name:"draft.png",managed_copy:true},{kind:"file",ref:"file",display_name:"brief.pdf"}],
    description:"",peer:{session_id:"related",message_id:"exact"},progress_note:"排队中",status:"failed",outcome:"failed"};
  const taskCards=vi.fn(async()=>({cards:[{...handoff,description:"缺少截图，无法核对。"}]}));
  const openPeer=vi.fn();
  const render=(current:typeof a, data=handoff)=>act(()=>root.render(<Handoff card={data} current={current} bots={bots}
    openPeer={openPeer} lang="zh" api={{attachmentContent:vi.fn(),taskCards}}/>));
  render(from);
  const toggleLabel=()=>host.querySelector(".activity-toggle")?.getAttribute("aria-label");
  expect(toggleLabel()).toBe("发给 "+(received?"艾拉":"开发派派")+" · 外观复核");
  expect(host.textContent).not.toMatch(/缺少|失败|未能|排队|[!✓]|正文原文/);
  expect(taskCards).not.toHaveBeenCalled();
  await toggle();
  expect(taskCards).toHaveBeenCalledExactlyOnceWith("task",0,expect.any(AbortSignal),"a");
  expect(host.textContent).toContain("缺少截图，无法核对。");
  expect(host.textContent).toContain("draft.png");
  const files=Array.from(host.querySelectorAll("button"),b=>b.textContent);
  expect(files).not.toContain("draft.png");
  expect(files).toContain("brief.pdf");
  expect(host.querySelector(".activity-route span")?.textContent).toBe(received?"开发派派 → 艾拉":"艾拉 → 开发派派");
  expect(host.querySelector("time")?.dateTime).toBe(card.created_at);
  expect(host.textContent?.includes("1 分 5 秒")).toBe(received);
  expect(host.textContent).not.toContain("排队中");
  await click("切到"+(received?"艾拉":"开发派派"));
  expect(openPeer).toHaveBeenCalledExactlyOnceWith(to.bot_id,"related","exact");
  await toggle();
  render(to);
  expect(toggleLabel()).toBe("来自 "+(received?"开发派派":"艾拉")+" · 外观复核");
  render(to,{...handoff,peer:undefined});
  await toggle();
  expect(host.textContent).not.toContain("切到");
});

it("keeps device replies inbound even when a legacy sender ID names this Pai",()=>{
  const bots=previewSeed("zh").bots,current=bots[0];
  const device:HandoffCard={...card,kind:"receipt",receipt_source:"reply",from_bot_id:current.bot_id,from_kind:"device",
    from_name:"Mac",to_kind:"pai",to_bot_id:current.bot_id,to_name:current.name};
  act(()=>root.render(<Handoff card={device} current={current} bots={bots} lang="zh" api={{attachmentContent:vi.fn()}}/>));
  expect(host.querySelector(".activity-toggle")?.getAttribute("aria-label")).toBe("来自 Mac");
  expect(host.querySelector(".activity-peer .avatar")).toBeNull();
});
