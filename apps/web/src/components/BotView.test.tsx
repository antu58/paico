// @vitest-environment jsdom
import { createRoot } from "react-dom/client";
import { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import type { Plugin } from "unified";
import { ChatTopEdge, readingTop } from "./ChatTopEdge";
import { BotView } from "./BotView";
import { chatMarkdownCache, Markdown } from "./ui";
import { AgentApproval } from "./AgentApproval";
import { previewSeed } from "../api/seed";
import { createPreviewApi } from "../api/preview";
import { emptySession } from "../api/sessions";
import { mergeMessageChanges } from "../api/workspaceSync";
import type { Message } from "../api/models";

afterEach(() => vi.unstubAllGlobals());

it("preserves user message lines without changing cached paragraphs for Pai",()=>{
  const content="周一\n  校对说明\n\n\n周二\n确认交付 🧭";
  const cache=chatMarkdownCache();
  const render=(preserveLines:boolean, streaming=false)=>new DOMParser().parseFromString(renderToStaticMarkup(
    <Markdown reply {...{content,cache,preserveLines,streaming}}/>),"text/html");
  expect(render(true).querySelector("p")?.textContent).toBe(content);
  expect(render(false).querySelectorAll("p")).toHaveLength(2);
  expect(render(false,true).querySelectorAll(".stream-cursor")).toHaveLength(1);
});

it("scopes reply Markdown to Pai even when a user or a document reuses the same parse tree",()=>{
  const cache=chatMarkdownCache();
  const content="## 结果\n\n⚠️ 缺少样本\n\n|项目|数量|占比|混合|空|\n|---|---|---|---|---|\n|甲|**1,024**|98.5%|2||\n|乙|`-12`|100％|待查||\n|丙| | | ||\n\n```c++ meta\n  f();\n```";
  const render=(reply:boolean,readOnly=false)=>new DOMParser().parseFromString(
    renderToStaticMarkup(<Markdown {...{content,reply,cache,readOnly}}/>),"text/html");
  const pai=render(true);
  expect(pai.querySelector(".reply-markdown > h2:first-child")?.textContent).toBe("结果");
  expect(pai.querySelector(".reply-warning")?.textContent).toBe("⚠️ 缺少样本");
  expect(pai.querySelector(".code-head span")?.textContent).toBe("c++");
  for(const row of pai.querySelectorAll("tr"))
    expect([...row.cells].map(cell=>cell.style.textAlign)).toEqual(["","right","right","",""]);
  for(const other of [render(false),render(false,true)]) {
    expect(other.querySelector(".reply-markdown,.reply-warning,.code-head,[style*=right]")).toBeNull();
    expect(other.querySelector("pre")?.textContent).toBe("  f();\n");
  }
});

it("leaves task references inert outside an authorized chat",()=>{
  const html=renderToStaticMarkup(<Markdown content="[任务](task:T-021) [伪造](javascript:alert)"/>);
  expect(html).toContain("任务");
  expect(html).not.toMatch(/href=|<button/);
});

it("reuses completed reply Markdown before a list without splitting open blocks or links",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const parsed:string[]=[];
  const cache:Plugin=()=> (_tree,file)=>{parsed.push(String(file));};
  const host=document.createElement("div"),root=createRoot(host);
  const draw=(content:string)=>act(async()=>root.render(<Markdown reply streaming cache={cache} content={content}/>));
  try {
    const open="已结束\n\n## 检查\n\n- 甲\n\n- 乙\n\n```sh\necho a";
    await draw(open);
    parsed.length=0;
    await draw(open+"\n\necho b\n```");
    expect(parsed.join("")).not.toContain("已结束");
    expect(host.querySelectorAll("ul")).toHaveLength(1);
    expect(host.querySelector("pre")?.textContent).toBe("echo a\n\necho b\n");
    await draw("前文 [来源][doc]\n\n- 甲\n\n[doc]: https://example.org/");
    expect(host.querySelector("a")?.href).toBe("https://example.org/");
  } finally { act(()=>root.unmount()); }
});

it.each(["table","list"])("bounds parsing as a long %s grows and restores all Markdown on close",async kind=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("ResizeObserver",class {observe(){} disconnect(){}});
  const host=document.createElement("div"),root=createRoot(host),parsed:number[]=[];
  const cache:Plugin=()=> (_tree,file)=>{parsed.push(String(file).length);};
  const draw=(content:string,streaming=true)=>act(async()=>root.render(<Markdown reply {...{content,streaming,cache}}/>));
  const row=(i:number)=>kind==="table" ? "| **Review** <5% | Q"+i+" |" : "1. **Review** Q"+i;
  const content="- [Source](https://example.org/)\n\n## Checks\n"+(kind==="table"?"| Task | ID |\n| --- | --- |\n":"")+
    Array.from({length:240},(_,i)=>row(i)).join("\n");
  try {
    await draw(content);
    parsed.length=0;
    const tail=content+"\n"+row(240);
    await draw(tail.slice(0,-2));
    await draw(tail);
    expect(parsed.reduce((a,b)=>a+b,0)).toBeLessThan(content.length/2);
    expect(host.textContent).toContain("Q240");
    expect(host.querySelectorAll(".stream-cursor")).toHaveLength(1);
    expect(host.querySelector("a")?.href).toBe("https://example.org/");
    if(kind==="list") {
      const last=host.querySelectorAll("ol");
      expect(last[last.length-1].start+last[last.length-1].children.length-1).toBe(241);
    }
    expect(host.querySelector(".table-tools")).toBeNull();
    await draw(tail,false);
    if(kind==="table") await act(async()=>host.querySelector<HTMLButtonElement>(".table-expand")!.click());
    expect(host.querySelectorAll(kind==="table"?"tbody tr":"ol li")).toHaveLength(241);
    expect(host.querySelectorAll("strong")).toHaveLength(241);
    expect(host.querySelector(".stream-cursor")).toBeNull();
  } finally { act(()=>root.unmount()); }
});

it("keeps reply Markdown code and cursor in place while copying only the literal source",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const writeText=vi.fn(async()=>{});
  vi.stubGlobal("navigator",{clipboard:{writeText}});
  const host=document.createElement("div"),root=createRoot(host);
  const draw=(code:string)=>act(async()=>root.render(<Markdown reply streaming content={"```bash\n"+code}/>));
  try {
    await draw("  echo");
    const pre=host.querySelector("pre");
    await draw("  echo a\n  echo b");
    expect(host.querySelector("pre")).toBe(pre);
    expect(host.querySelectorAll("pre code .stream-cursor")).toHaveLength(1);
    await act(async()=>host.querySelector<HTMLButtonElement>('.code-head button')!.click());
    expect(writeText).toHaveBeenCalledWith("  echo a\n  echo b\n");
  } finally { act(()=>root.unmount()); }
});

it("folds only long tables and copies every row even while folded",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const writeText=vi.fn(async()=>{});
  vi.stubGlobal("navigator",{clipboard:{writeText}});
  vi.stubGlobal("ResizeObserver",class {observe(){} disconnect(){}});
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  const host=document.createElement("div");
  document.body.append(host);
  const root=createRoot(host);
  const draw=(n:number)=>act(async()=>root.render(<Markdown reply content={["|编号|判定|","|---|---|",
    ...Array.from({length:n},(_,i)=>"|"+(i+1)+"|**通过**|")].join("\n")}/>));
  const click=(selector:string)=>act(async()=>document.querySelector<HTMLButtonElement>(selector)!.click());
  try {
    await draw(10);
    expect(host.querySelector("[aria-expanded]")).toBeNull();
    await draw(12);
    expect(host.querySelector("tbody")?.rows.length).toBe(10);
    expect(host.textContent).toContain("展开全部 12 行");
    await click('[aria-label="复制表格"]');
    expect(writeText).toHaveBeenCalledWith(["编号\t判定",...Array.from({length:12},(_,i)=>(i+1)+"\t通过")].join("\n"));
    await click('[aria-label="全屏查看表格"]');
    expect(document.querySelector("dialog tbody")?.querySelectorAll("tr")).toHaveLength(12);
    expect(document.querySelector<HTMLTableCellElement>("dialog th")?.style.textAlign).toBe("right");
    await click('dialog [aria-label="关闭"]');
    expect(host.querySelector("tbody")?.rows.length).toBe(10);
    await click('[aria-expanded=false]');
    expect(host.querySelector("tbody")?.rows.length).toBe(12);
    await click('[aria-expanded=true]');
    expect(host.querySelector("tbody")?.rows.length).toBe(10);
  } finally {
    act(()=>root.unmount());host.remove();
  }
});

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

it("conversation order attributes pure worker cards to the current Pai, renders mixed historical messages and keeps cancellation only in the activity bar", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  const state = previewSeed();
  const bot = state.bots[0];
  const worker = {...state.workers[0], status: "running" as const};
  const created_at = new Date().toISOString();
  const standalone = {...worker,session_id:"worker-card-test",worker_id:"standalone",task_id:null,updated_at:created_at};
  const old = {...standalone,worker_id:"old",status:"canceled" as const};
  state.workers = [standalone, old, {...old,worker_id:"orphan"}];
  const device = (id:string): NonNullable<Message["task_card"]> => ({id,kind:"request",from_kind:"pai",to_kind:"device",
    status:"running",description:"Run",created_seq:1,created_at,need_callback:true});
  const message = (message_id: string, content: string, fields: Partial<Message> = {}): Message =>
    ({message_id, role: "assistant", content, created_at, ...fields});
  const attachments: Message["attachments"] = [{id: "notes", filename: "notes.txt", size_bytes: 42,
    mime_type: "text/plain", kind: "file", content_url: "/notes"}];
  const session = {...emptySession("worker-card-test", bot.bot_id, "Tasks"),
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
      message("pure", "", {task_card:device("first")}),
      message("whitespace", " \\n ", {task_card:device("second")}),
      message("reply", "I will follow up."),
      message("partial", "In progress", {status: "streaming"}),
      message("stopped", "Partial", {interrupted: true}),
      message("sending", "Sending", {role: "user", status: "sending"}),
      message("legacy", "**Historical explanation**"),
      message("thinking", "", {thinking: "Checking requirements"}),
    ]};
  const api = createPreviewApi({getItem: () => null, setItem: () => {}}, 0);
  const noop = () => {};
  const ok = async () => true;
  const renderHistory = () => renderToStaticMarkup(<BotView
    state={state} bot={bot} session={session} sessions={[session]}
    selectSession={noop} mutate={ok}
    cancelWorker={ok} cancelCollaboration={ok} send={ok} outbox={[]} retryLocal={ok} chatOperation={ok}
    attachmentApi={api} attachmentDrafts={[]} uploadFiles={async()=>{}} removeAttachment={noop}
    attachmentError={noop} openList={noop} openNode={noop}
    panel={false} panelLayout="inline" requestDeleteMember={noop} setPanel={noop}
  />);
  session.next_before_cursor = "older";
  const partial = new DOMParser().parseFromString(renderHistory(), "text/html");
  expect(partial.querySelector("#message-standalone")).toBeNull();
  expect(partial.querySelector("#message-old, #message-orphan")).toBeNull();
  session.next_before_cursor = "";
  session.messages.unshift(message("original", "", {task_card:{...device("old"),status:"canceled"}}));
  const doc = new DOMParser().parseFromString(renderHistory(), "text/html");
  expect(doc.querySelectorAll('[data-message-id="original"] .handoff-card')).toHaveLength(1);
  expect(doc.querySelector("#message-old, #message-orphan")).toBeNull();
  const decision = (id:string) => message(id, "", {card_status:"confirmed", question_card:{kind:"worker-decision",
    worker_decision:{worker_id:"orphan",question_id:id,kind:"decision",title:"Choose",summary:"",options:[]}}});
  session.messages.unshift(decision("earlier"), decision("later"));
  state.workers.push({...old,worker_id:"orphan"});
  const replay = new DOMParser().parseFromString(renderHistory(), "text/html");
  expect(replay.querySelector("#message-orphan")).toBeNull();
  expect(replay.querySelectorAll(".worker-decision-card")).toHaveLength(3);
  const row = (id: string) => doc.querySelector(`[data-message-id="${id}"]`)!;
  for (const id of ["pure", "whitespace"]) {
    const element = row(id);
    expect(element.querySelector(".markdown")).toBeNull();
    expect(element.getAttribute("aria-label")).toBe(bot.name);
    expect(element.querySelector(".message-author, :scope > .avatar")).toBeNull();
    expect(element.querySelector(".handoff-card")).not.toBeNull();
    expect(element.querySelector(".worker-card .worker-cancel")).toBeNull();
    expect(element.querySelector("time")).toBeNull();
  }
  expect(doc.querySelector(".message-author time, .worker-only-time, .date-rule time")).toBeNull();
  for (const id of ["missing", "invalid"]) expect(row(id).querySelector("time")).toBeNull();
  expect(row("file").querySelector(".user-bubble .message-attachments")).not.toBeNull();
  expect(row("attached").querySelector(".message-attachments + .message-time > time")).not.toBeNull();
  expect(row("question").querySelector(".question-card + .message-time > time")).not.toBeNull();
  expect(row("collaboration").querySelector("time")).toBeNull();
  expect(doc.querySelectorAll(".assistant-message:not([data-message-id]) > .message-content .worker-card + .message-time > time")).toHaveLength(0);
  for (const id of ["user", "failed", "file", "attached", "question", "reply", "legacy", "thinking"]) {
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
  expect(row("thinking").querySelector(".thinking")).not.toBeNull();
  expect(row("thinking").querySelector(".message-content > .markdown")).toBeNull();
});

it("anchors reading separately from the measured signal fade across safe area changes", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  let resize!: () => void;
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: () => void) { resize = callback; }
    observe() {}
    disconnect() {}
  });
  const pane = document.createElement("div"), root = createRoot(pane);
  const render = (busy: boolean) => act(async () => root.render(<>
    <header>{busy && <button className="chat-signal"><span/></button>}</header><ChatTopEdge/><div className="chat-scroll"/>
  </>));
  await render(false);
  const view = pane.querySelector<HTMLElement>(".chat-scroll")!;
  view.scrollTop = 280;
  Object.defineProperty(pane, "clientHeight", {value: 700});
  pane.getBoundingClientRect = () => new DOMRect(0, 12, 390, 700);
  let height = 78;
  const marker = view.previousElementSibling!;
  marker.getBoundingClientRect = () => new DOMRect(0, 12 + height, 390, 0);
  resize();
  expect(pane.style.getPropertyValue("--chat-top")).toBe("78px");
  height += 44;
  await render(true);
  pane.querySelector(".chat-signal span")!.getBoundingClientRect=()=>new DOMRect(0,82,80,28);
  resize();
  expect(pane.style.getPropertyValue("--chat-top")).toBe("122px");
  expect(pane.style.getPropertyValue("--chat-fade")).toBe("90px");
  expect(readingTop(view)).toBe(134);
  expect(view.scrollTop).toBe(280);
  await act(async () => root.unmount());
});

it.each([true,false])("renders topic cards with safe fallback and locks archives (phone %s)",async phone=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("matchMedia", () => ({matches:phone,addEventListener:()=>{},removeEventListener:()=>{}}));
  HTMLElement.prototype.scrollTo=()=>{};
  const host=document.createElement("div"), root=createRoot(host);
  const state=previewSeed(), bot=state.bots[0], noop=()=>{}, ok=async()=>true;
  const message=(message_id:string,fields:Partial<Message>):Message=>({
    role:"assistant", message_id, created_at:new Date().toISOString(), content:"compat "+message_id, ...fields,
  });
  const proposal={proposal_id:"offer",status:"pending" as const,title:"Overview",context_summary:"Carry this"};
  const main={...emptySession("main",bot.bot_id),is_main:true,messages:[
    message("offer",{topic_split:proposal}),
    message("stale",{topic_split:{...proposal,proposal_id:"stale",status:"declined"}}),
    message("expired",{topic_split:{...proposal,proposal_id:"expired",status:"expired"}}),
    message("done",{topic_split:{...proposal,proposal_id:"done",session_id:"archive",status:"accepted"}}),
    message("broken",{topic_split:{...proposal,proposal_id:"unrelated"}}),
  ]};
  const archive={...emptySession("archive",bot.bot_id,"Updated"),is_main:false,topic_status:"archived" as const,messages:[
    message("context",{topic_context:{source_session_id:"main",proposal_id:"done",context_summary:"Carry this"}}),
    message("note",{topic_message:{source_session_id:"from",source_bot_id:state.bots[1].bot_id,ask:false,conclusion:"Done"}}),
  ]};
  const render=(session:import("../api/models").Session)=>act(async()=>root.render(<BotView
    state={state} bot={bot} session={session} sessions={[main,archive]} selectSession={noop} mutate={ok}
    composerDraft={{read:()=>"keep",setText:noop,subscribe:()=>noop}}
    cancelWorker={ok} cancelCollaboration={ok} send={ok} outbox={[]} retryLocal={ok} chatOperation={ok}
    attachmentApi={createPreviewApi({getItem:()=>null,setItem:noop},0)} attachmentDrafts={[]}
    uploadFiles={async()=>{}} removeAttachment={noop} attachmentError={noop} openList={noop} openNode={noop}
    panel={false} panelLayout="inline" requestDeleteMember={noop} setPanel={noop}/>));
  const answered=message("answered",{reply_kind:"question",card_status:"confirmed",question_card:{kind:"worker-decision"}});
  const open={...main,messages:[answered]};
  await render(open);
  const original=()=>host.querySelector('[data-message-id="answered"]')!;
  expect(original().textContent).not.toContain("答复后续处理已中断");
  const failed={...answered,question_card:{...answered.question_card!,receipt_failed:true}};
  await render(mergeMessageChanges(open,{...open,messages:[failed]},["answered"]));
  expect(original().querySelector(".reply-status")?.textContent).toBe("已回复");
  expect(original().textContent).toContain("答复后续处理已中断");
  await render(main);
  expect(host.querySelector(".session-select, [aria-label=新建会话]")).toBeNull();
  expect(host.querySelector(".topic-split")?.textContent).toContain("拆为话题");
  expect(host.querySelector(".topic-kept")?.textContent).toContain("已留在主会话");
  expect(host.querySelector("#message-expired")?.textContent).toContain("已失效");
  expect(host.querySelector("#message-expired button")).toBeNull();
  expect(host.querySelector(".topic-created")?.textContent).toContain("已拆分为话题");
  expect([...host.querySelectorAll(".markdown")].map(row=>row.textContent)).toEqual(["compat broken"]);
  const scroll=host.querySelector<HTMLElement>(".chat-scroll")!;
  Object.defineProperties(scroll,{scrollHeight:{value:2000},clientHeight:{value:500},scrollTop:{value:300,writable:true}});
  await act(async()=>scroll.dispatchEvent(new Event("scroll")));
  await render(archive);
  expect(host.querySelector(".composer")).toBeNull();
  expect(host.querySelector(".topic-archived")?.textContent).toContain("重新激活");
  expect(host.textContent).toContain("回看原对话");
  expect(host.textContent).toContain("Done");
  expect(host.textContent).not.toContain("compat");
  expect(host.querySelector(".chat-heading strong")?.textContent).toBe(bot.name);
  scroll.scrollTop=40;
  await act(async()=>scroll.dispatchEvent(new Event("scroll")));
  await render(main);
  expect(scroll.scrollTop).toBe(300);
  await render({...archive,topic_status:undefined});
  expect(host.querySelector(".composer, .topic-archived")).toBeNull();
  await act(async()=>root.unmount());
});
