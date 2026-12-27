// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createRemoteApi, RemoteRequestError } from "../api/remote";
import { emptySession } from "../api/sessions";
import { SessionTitleEditor, titleError, SessionTitles, EditTitleAction } from "./SessionTitle";
import { TopicsContext, type TopicActions } from "../api/topics";
import { TopicPanel } from "./SessionList";
import { TopicCard } from "./TopicCard";
import { previewSeed } from "../api/seed";

const session = emptySession("id", "pai", "Original");
const api = {generateChatSessionTitle: vi.fn(), updateChatSession: vi.fn()};
const close = vi.fn(), saved = vi.fn();
let root: Root;
const field = () => document.querySelector("dialog input") as HTMLInputElement;
const button = (name: string) => [...document.querySelectorAll("button")].find(b => b.textContent === name)!;
const click = (name: string) => act(async () => button(name).click());
const render = (title = session.title) => act(async () => root.render(
  <SessionTitleEditor api={api} lang="en" session={{...session,title}} close={close} saved={saved}/>));
const type = (text: string) => act(async () => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(field(),text);
  field().dispatchEvent(new Event("input",{bubbles:true}));
});
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal = function(){this.open = true;};
  HTMLDialogElement.prototype.close = function(){this.open = false;};
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(async () => {
  await act(async () => root.unmount());
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  sessionStorage.clear();
});

it("only edits active topics owned by the signed-in user, aborting a removed target",async()=>{
  const state=previewSeed();
  const row={...session,bot_id:state.bots[0].bot_id,is_main:false,topic_status:"active" as const};
  const rows=[row,{...row,session_id:"temp"},{...row,session_id:"other",user_id:"other"},
    {...row,session_id:"removed",deleting_at:"now"}, {...row,session_id:"main",is_main:true},
    {...row,session_id:"legacy",topic_status:undefined}, {...row,session_id:"old",topic_status:"archived" as const}];
  const show=(sessions:typeof state.sessions)=>act(async()=>root.render(
    <SessionTitles state={{...state,sessions}} temporary={id=>id==="temp"} lang="en" api={api} saved={saved}>
      {rows.map(s=><EditTitleAction session={s} lang="en" key={s.session_id}/>)}
    </SessionTitles>));
  await show(rows);
  expect(document.querySelectorAll(".history-edit-title")).toHaveLength(1);
  await act(async()=>document.querySelector<HTMLButtonElement>(".history-edit-title")!.click());
  api.generateChatSessionTitle.mockReturnValue(new Promise(()=>{}));
  await click("Generate with AI");
  const signal=api.generateChatSessionTitle.mock.lastCall!.at(-1);
  await show(rows.slice(1));
  expect(signal.aborted).toBe(true);
  expect(field()).toBeNull();
});

const topics: TopicActions = {watch:vi.fn(),page:vi.fn(),version:0,create:vi.fn(),change:vi.fn(),decide:vi.fn(),open:vi.fn(),find:vi.fn()};

it("isolates archived pages from delayed active results and opens a duplicate title by ID", async () => {
  vi.stubGlobal("ResizeObserver",class {observe() {} disconnect() {}});
  const archived = {...session,session_id:"old",is_main:false,topic_status:"archived" as const};
  const active = {...session,is_main:false,topic_status:"active" as const};
  let finish!: (page:{items:typeof active[];has_more:boolean})=>void;
  const page = vi.mocked(topics.page)
    .mockResolvedValueOnce({items:[active],has_more:true})
    .mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}))
    .mockResolvedValueOnce({items:[archived],has_more:false});
  await act(async()=>root.render(<TopicsContext.Provider value={topics}>
    <TopicPanel botId="pai" sessions={[]} lang="en" mutate={vi.fn()}/>
  </TopicsContext.Provider>));
  await click("Next");
  expect(page).toHaveBeenLastCalledWith("pai","active",30);
  expect(button("Active").getAttribute("aria-pressed")).toBe("true");
  expect(document.querySelector('[role="status"]')?.textContent).toBe("Loading…");
  await click("Archived");
  expect(button("Archived").getAttribute("aria-pressed")).toBe("true");
  expect(button("Active").getAttribute("aria-pressed")).toBe("false");
  expect(page).toHaveBeenLastCalledWith("pai","archived",0);
  await act(async()=>finish({items:[active],has_more:true}));
  expect(document.querySelector(".topic-pages")).toBeNull();
  await act(async()=>document.querySelector<HTMLButtonElement>(".session-row")!.click());
  expect(topics.open).toHaveBeenCalledWith("pai","old");
  await act(async()=>document.querySelector<HTMLButtonElement>(".topic-more")!.click());
  expect(button("Reactivate")).toBeTruthy();
  expect(button("Delete topic")).toBeUndefined();
});

it("preserves an adjusted split title through failure and ignores duplicate decisions", async () => {
  const main = {...session,is_main:true};
  const split = {proposal_id:"request",status:"pending" as const,title:"Draft",context_summary:"Context"};
  const message = {message_id:"request",role:"assistant" as const,content:"fallback",created_at:"",topic_split:split};
  let fail!: ()=>void;
  vi.mocked(topics.decide).mockImplementationOnce(()=>new Promise((_,reject)=>{fail=()=>reject(new Error("private"));}));
  await act(async()=>root.render(<TopicsContext.Provider value={topics}>
    <TopicCard session={main} message={message} bots={[]} lang="en"/>
  </TopicsContext.Provider>));
  await act(async()=>document.querySelector<HTMLButtonElement>(".topic-edit")!.click());
  await type("😀".repeat(61));
  expect(button("Done").disabled).toBe(true);
  const adjusted = "😀".repeat(60);
  await type("  "+adjusted+"  ");
  await click("Done");
  expect(topics.decide).not.toHaveBeenCalled();
  await act(async()=>{button("Create topic").click();button("Keep in Main").click();});
  expect(topics.decide).toHaveBeenCalledTimes(1);
  expect(topics.decide).toHaveBeenCalledWith(main,"request","accept",adjusted);
  expect(button("Keep in Main").disabled).toBe(true);
  await act(async()=>fail());
  expect(document.querySelector(".topic-error")?.textContent).toContain("Try again");
  expect(document.querySelector(".topic-suggestion strong")?.textContent).toBe(adjusted);
  await click("Keep in Main");
  expect(topics.decide).toHaveBeenLastCalledWith(main,"request","decline");
  expect(topics.open).not.toHaveBeenCalled();
});

it("selects the title and validates trimmed code points without truncating or submitting IME", async () => {
  await render();
  expect([field().selectionStart,field().selectionEnd]).toEqual([0,8]);
  for (const value of ["  ", " Original ", "😀".repeat(58)+"👩‍💻"]) {
    await type(value);
    expect(button("Save").disabled).toBe(true);
    expect(field().value).toBe(value);
  }
  await type("  "+"😀".repeat(57)+"👩‍💻 ");
  expect(button("Save").disabled).toBe(false);
  expect(document.querySelector("output")?.textContent).toBe("60/60");
  field().dispatchEvent(new KeyboardEvent("keydown",{bubbles:true,key:"Enter",isComposing:true}));
  expect(api.updateChatSession).not.toHaveBeenCalled();
  const paste = new Event("paste",{bubbles:true,cancelable:true});
  Object.assign(paste,{clipboardData:{getData:()=>"one\r\ntwo"}});
  field().select();
  await act(async()=>{field().dispatchEvent(paste);});
  expect(field().value).toBe("one two");
  expect(api.generateChatSessionTitle).not.toHaveBeenCalled();
});

it("regenerates and undoes to the most recent hand edit, ignoring a late result",async()=>{
  await render();
  api.generateChatSessionTitle.mockResolvedValueOnce("First").mockResolvedValueOnce("Second");
  await click("Generate with AI");
  expect(field().value).toBe("First");
  await type("Adjusted");
  await click("Regenerate");
  expect(field().value).toBe("Second");
  await click("Undo");
  expect(field().value).toBe("Adjusted");
  let finish!: (title:string)=>void;
  api.generateChatSessionTitle.mockReturnValue(new Promise(resolve=>{finish=resolve;}));
  await click("Generate with AI");
  const signal = api.generateChatSessionTitle.mock.lastCall!.at(-1);
  await type("Manual");
  expect(signal.aborted).toBe(true);
  await act(async()=>finish("Late"));
  expect(field().value).toBe("Manual");
  expect(api.updateChatSession).not.toHaveBeenCalled();
  api.generateChatSessionTitle.mockReturnValueOnce(new Promise(()=>{}));
  await click("Generate with AI");
  const next = api.generateChatSessionTitle.mock.lastCall!.at(-1);
  await act(async()=>root.render(null));
  expect(next.aborted).toBe(true);
});

it("keeps the draft through a conflict and failed overwrite, never submits conflicts on Enter",async()=>{
  await render();
  await type("Draft");
  await render("Other device");
  expect(document.body.textContent).toContain("Other device");
  field().dispatchEvent(new KeyboardEvent("keydown",{bubbles:true,key:"Enter"}));
  expect(api.updateChatSession).not.toHaveBeenCalled();
  api.updateChatSession.mockRejectedValueOnce(new RemoteRequestError("private",403,undefined,"SESSION_ACCESS_DENIED"));
  await click("Overwrite");
  expect(field().value).toBe("Draft");
  expect(document.body.textContent).not.toContain("private");
  expect(button("Overwrite").disabled).toBe(true);
  expect(button("Generate with AI").disabled).toBe(true);
  expect(saved).not.toHaveBeenCalled();
  expect(close).not.toHaveBeenCalled();
});

it("rejects invalid suggestions, keeps the draft, and saves just once on rapid Enter",async()=>{
  await render();
  await type("  手动标题 ");
  for (const candidate of [" ", "one\ntwo", "🇨🇳".repeat(31)]) {
    api.generateChatSessionTitle.mockResolvedValueOnce(candidate);
    await click("Generate with AI");
    expect(field().value).toBe("  手动标题 ");
    expect(document.body.textContent).toContain("Couldn’t generate");
  }
  api.updateChatSession.mockResolvedValueOnce({...session,title:"手动标题"});
  await act(async()=>{
    for(let i=0;i<3;i++)field().dispatchEvent(new KeyboardEvent("keydown",{bubbles:true,key:"Enter"}));
  });
  expect(api.updateChatSession).toHaveBeenCalledExactlyOnceWith(session,"手动标题",expect.anything());
  expect(saved).toHaveBeenCalledOnce();
  expect(close).toHaveBeenCalledOnce();
});

it.each(["INVALID_SESSION_TITLE","SESSION_ACCESS_DENIED","INSUFFICIENT_CONTEXT","PAI_HOST_OFFLINE",
  "HOST_MODEL_UNAVAILABLE","HOST_AGENT_UNAVAILABLE","HOST_TIMEOUT","TITLE_GENERATION_FAILED","unknown"])(
  "localizes %s without echoing raw provider errors",code=>{
    const error = new RemoteRequestError("private",400,undefined,code);
    const en=titleError(error,false,false), zh=titleError(error,true,false);
    expect(zh).toMatch(/\p{Script=Han}/u);
    expect(en).toMatch(/[a-z]/);
    expect(en+zh).not.toContain("private");
  });

it("uses the gateway base, refuses bad receipts and keeps newer SSE titles and messages",async()=>{
  sessionStorage.setItem("skiff.auth.session",JSON.stringify({token:"fixture",email:"u@test",expiresAt:Date.now()+900_000}));
  const row={id:"id",bot_id:"pai",title:"Original",updated_at:session.updated_at,messages:[{id:"m",role:"user",content:"Keep"}]};
  const requests: unknown[]=[];
  let response = {id:"id",bot_id:"pai",title:"New",updated_at:session.updated_at};
  let remoteTitle = "Original";
  let pending: Promise<Response> | undefined;
  vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
    if(url==="/prefix/api/me")return Response.json({user_id:"u",subject:"s"});
    if(url==="/prefix/api/v1/bot-avatars")return Response.json([]);
    if(url.startsWith("/prefix/api/v1/workspace"))return Response.json({cursor:"c",bots:[{id:"pai",kind:"member",name:"Pai"}],
      sessions:[{...row,title:remoteTitle}]});
    requests.push([init.method,url,JSON.parse(String(init.body))]);
    if(pending)return pending;
    return Response.json(url.endsWith("/generate")?{title:"New"}:response);
  });
  const client=createRemoteApi("/prefix/");
  const initial=(await client.load()).sessions[0];
  const signal=new AbortController().signal;
  expect(await client.generateChatSessionTitle(initial,signal)).toBe("New");
  const updated=await client.updateChatSession(initial,"New",signal);
  expect(updated.messages[0].content).toBe("Keep");
  expect(requests).toEqual([["POST","/prefix/api/v1/sessions/id/title/generate",{}],["PATCH","/prefix/api/v1/sessions/id/state",{title:"New"}]]);
  response={...response,id:"other"};
  await expect(client.updateChatSession(updated,"New",signal)).rejects.toThrow();
  let deliver!: (response:Response)=>void;
  pending = new Promise(r=>{deliver=r;});
  const saving=client.updateChatSession(updated,"Stale",signal);
  remoteTitle="Other device";
  await client.sync!({sessionIds:["id"]});
  deliver(Response.json({...row,title:"Stale"}));
  await expect(saving).rejects.toThrow();
  await expect(client.updateChatSession(updated,"Stale",signal)).rejects.toThrow();
  expect(requests).toHaveLength(4);
  pending = new Promise(r=>{deliver=r;});
  const generation=client.generateChatSessionTitle(updated,signal);
  await vi.waitFor(()=>expect(requests).toHaveLength(5));
  sessionStorage.setItem("skiff.auth.session",JSON.stringify({token:"other",email:"other@test",expiresAt:Date.now()+900_000}));
  deliver(Response.json({title:"Late"}));
  await expect(generation).rejects.toThrow();
  await expect(client.updateChatSession(updated,"Stale",signal)).rejects.toThrow();
  expect(requests).toHaveLength(5);
});
