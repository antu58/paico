// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {afterEach,expect,it,vi} from "vitest";
import {previewSeed} from "./seed";
import {emptySession} from "./sessions";
import {mainSession,useTopicDirectory} from "./topicDirectory";
import type {Message,Session,TopicSplit} from "./models";
import type {TopicClient} from "./topics";

const proposal:TopicSplit={proposal_id:"p",status:"pending",title:"Budget",context_summary:"Notes"};
const accepted:TopicSplit={...proposal,status:"accepted",session_id:"created"};
const message:Message={role:"assistant",content:"fallback",created_at:"",message_id:"p",topic_split:proposal};
const id="bot-orange";
const main:Session={...emptySession("main",id),is_main:true,messages:[message]};
const target:Session={...emptySession("created",id),is_main:false,topic_status:"active"};
const epoch={current:0};
let root:ReturnType<typeof createRoot>;
let result:ReturnType<typeof useTopicDirectory>;
async function setup(row=target){
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.useFakeTimers();
  root=createRoot(document.createElement("div"));
  const seed={...previewSeed(),sessions:[row,main]};
  let finish!:(value:{topic_split:TopicSplit;session:Session})=>void;
  const receipt=new Promise<{topic_split:TopicSplit;session:Session}>(resolve=>{finish=resolve;});
  const decide=vi.fn(()=>receipt),navigate=vi.fn();
  const client:TopicClient={decide,list:vi.fn(async()=>({items:[],main_session:main,has_more:false})),
    proposal:vi.fn(async()=>accepted),create:vi.fn(),change:vi.fn()};
  function Test({view}:{view:string}){
    result=useTopicDirectory(client,seed,epoch,view,id,view,navigate);
    return null;
  }
  const show=async(view:string)=>act(async()=>root.render(<Test view={view}/>));
  await show("main");
  const send=()=>result.actions.decide(main,"p","accept",proposal.title);
  return {show,navigate,decide,client,send,seed,finish:(session=target)=>finish({topic_split:accepted,session})};
}
afterEach(()=>{if(root)act(()=>root.unmount());vi.useRealTimers();vi.unstubAllGlobals()});
it("does not guess Main from old data, duplicate flags, connectors or titles",()=>{
  expect(mainSession([{...target,is_main:undefined}],id)).toBeUndefined();
  expect(mainSession([target,main],id)).toBe(main);
  expect(mainSession([main,{...main,session_id:"wrong"}],id)).toBeUndefined();
  expect(mainSession([{...main,connector_kind:"wechat"}],id)).toBeUndefined();
});
it("fills an empty topic summary from the split receipt without replacing a newer timeline",async()=>{
  const {show,send,seed,finish}=await setup({...target,history_pending:true});
  const pending=send();
  const context={...message,topic_split:undefined,message_id:"context"};
  await act(async()=>{finish({...target,messages:[context]});await pending});
  expect(result.actions.find("created")?.messages).toEqual([context]);
  seed.sessions=[main,{...target,messages:[{...context,message_id:"receipt"}]}];
  await show("created");
  expect(result.actions.find("created")?.messages[0].message_id).toBe("receipt");
});
it("keeps the split settled in a focused page across late snapshots",async()=>{
  const {show,seed,send,finish}=await setup();
  const pending=send();
  seed.sessions=[{...main,messages:[],historyFocus:{messages:[message]}},target];
  await show("main");
  await act(async()=>{finish();await pending});
  await show("main");
  expect(result.sessions.find(s=>s.is_main)?.historyFocus?.messages[0].topic_split).toEqual(accepted);
});
it.each(["unchanged","away","account","reconnect"])("only jumps after a current HTTP receipt, even when SSE wins (%s)",async mode=>{
  const {show,navigate,decide,send,finish}=await setup();
  const pending=send();
  await send();
  expect(decide).toHaveBeenCalledTimes(1);
  await act(async()=>result.refreshProposal("main","p"));
  expect(result.sessions.find(s=>s.is_main)?.messages[0].topic_split).toEqual(accepted);
  expect(navigate).not.toHaveBeenCalled();
  if(mode==="away"){await show("created");await show("main")}
  if(mode==="account"){epoch.current++;await show("main")}
  if(mode==="reconnect")await act(async()=>{result.recover();await vi.advanceTimersByTimeAsync(100)});
  expect(navigate).not.toHaveBeenCalled();
  await act(async()=>{finish();await pending});
  expect(navigate).toHaveBeenCalledTimes(["unchanged","reconnect"].includes(mode)?1:0);
});
it("checks the persisted decision after a timeout and never repeats an uncertain write",async()=>{
  const {client,navigate,send}=await setup();
  vi.mocked(client.decide).mockRejectedValue(new Error("timeout"));
  vi.mocked(client.proposal).mockRejectedValueOnce(new Error("offline"));
  await act(async()=>{await expect(send()).rejects.toThrow("offline")});
  await act(async()=>{await send()});
  expect(client.decide).toHaveBeenCalledTimes(1);
  expect(client.proposal).toHaveBeenCalledTimes(2);
  expect(navigate).not.toHaveBeenCalled();
});
it("does not reopen a topic archived before the acceptance response",async()=>{
  const {client,navigate,send,finish}=await setup();
  const pending=send();
  vi.mocked(client.list).mockResolvedValue({items:[{...target,topic_status:"archived"}],main_session:main,has_more:false});
  await act(async()=>{await result.actions.page(id,"archived",0)});
  await act(async()=>{finish();await pending});
  expect(navigate).not.toHaveBeenCalled();
  expect(result.actions.find(target.session_id)?.topic_status).toBe("archived");
});
it("stops resolving a stale link if pagination returns the same rows",async()=>{
  const {client,navigate}=await setup();
  vi.mocked(client.list).mockResolvedValue({items:[target],main_session:main,has_more:true});
  await expect(result.actions.open(id,"missing")).rejects.toThrow();
  expect(navigate).not.toHaveBeenCalled();
  expect(client.list).toHaveBeenCalledTimes(3);
});
it("verifies an accepted link again if a previously listed topic was revoked",async()=>{
  const {client,navigate}=await setup();
  vi.mocked(client.list).mockResolvedValueOnce({items:[target],main_session:main,has_more:false});
  await act(async()=>{await result.actions.page(id,"active",0)});
  await expect(result.actions.open(id,target.session_id,"split")).rejects.toThrow();
  expect(navigate).not.toHaveBeenCalled();
});
it("retains an explicit visit while its topic status is unconfirmed without repeating lookups on refresh",async()=>{
  const {show,client}=await setup({...target,topic_status:undefined});
  await show("created");
  expect(result.actions.find("created")?.session_id).toBe("created");
  expect(client.list).toHaveBeenCalledTimes(3); // recent, active, archived
  await act(async()=>{result.invalidate(id);await vi.advanceTimersByTimeAsync(100)});
  expect(client.list).toHaveBeenCalledTimes(4);
  await show("main");
  expect(result.actions.find("created")?.session_id).toBe("created");
});

it.each(["account","revoked"])("clears the cached directory and reading positions after %s changes",async mode=>{
  const {show,seed}=await setup();
  await show("created");
  result.positions.set("created",{top:135});
  result.rows.set("created",target);
  expect(result.actions.find("created")?.session_id).toBe("created");
  if(mode==="account")epoch.current++;
  else seed.bots=seed.bots.filter(b=>b.bot_id!==id);
  await show("main");
  expect(result.rows.has("created")).toBe(false);
  expect(result.positions.size).toBe(0);
});

it("does not steal selection or discard reading position when the first recent page arrives late",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  root=createRoot(document.createElement("div"));
  const state={...previewSeed(),sessions:[target,main]};
  let finish!:()=>void;
  const list=vi.fn(()=>new Promise<Awaited<ReturnType<TopicClient["list"]>>>(resolve=>{
    finish=()=>resolve({main_session:main,items:[target],has_more:false});
  }));
  const client={list,decide:vi.fn(),proposal:vi.fn(),create:vi.fn(),change:vi.fn()};
  const navigate=vi.fn();
  function Test({selected}:{selected:string}){
    result=useTopicDirectory(client,state,epoch,selected,id,selected,navigate);
    return null;
  }
  await act(async()=>root.render(<Test selected="created"/>));
  expect(result.actions.find("created")?.session_id).toBe("created");
  result.positions.set("created",{top:103});
  await act(async()=>root.render(<Test selected="main"/>));
  await act(async()=>finish());
  expect(result.recent.get(id)).toEqual(["created"]);
  expect(navigate).not.toHaveBeenCalled();
  expect(result.positions.get("created")?.top).toBe(103);
  expect(list).toHaveBeenCalledTimes(1);
});

it.each(["archive","delete"])("falls back to Main after remote %s without treating a network error as removal",async mode=>{
  const {client,show,navigate}=await setup();
  await show(target.session_id);
  const refresh=async()=>act(async()=>{
    result.invalidate(id,target.session_id);
    await vi.advanceTimersByTimeAsync(100);
  });
  vi.mocked(client.list).mockRejectedValueOnce(Error("offline"));
  await refresh();
  expect(navigate).not.toHaveBeenCalled();
  vi.mocked(client.list).mockImplementation(async(_,status)=>({
    main_session:main,has_more:false,items:status==="archived" && mode==="archive"?[{...target,topic_status:"archived"}]:[]
  }));
  await refresh();
  expect(navigate).toHaveBeenCalledWith(main.session_id,id);
  expect(result.recent.get(id)).toEqual([]);
});

it.each(["archive","delete","reconnect"])("reconciles background reading positions after %s despite stale workspace rows",async mode=>{
  const {client,show,navigate}=await setup();
  const kept={...target,session_id:"kept"};
  const first=Array.from({length:4},(_,i)=>({...target,session_id:"other"+i}));
  result.rows.set(kept.session_id,kept);
  result.positions.set("kept",{top:70});
  result.positions.set("created",{top:80});
  await show("kept");
  await show("created");
  await show("main");
  vi.mocked(client.list).mockImplementation(async(_,status,limit)=>({
    main_session:main,has_more:status==="active" && limit===4,
    items:status==="active" ? limit===4 ? first : [...first,kept] : mode==="delete" ? [] : [{...target,topic_status:"archived"}]
  }));
  await act(async()=>{
    if(mode==="reconnect")result.recover();
    else {result.invalidate(id,"kept");result.invalidate(id,"created");}
    await vi.advanceTimersByTimeAsync(100);
  });
  expect(result.actions.find("kept")?.topic_status).toBe("active");
  expect(result.positions.get("kept")?.top).toBe(70);
  expect(result.actions.find("created")?.topic_status).toBe(mode==="delete"?undefined:"archived");
  expect(result.positions.has("created")).toBe(mode!=="delete");
  expect(navigate).not.toHaveBeenCalled();
  vi.mocked(client.change).mockResolvedValue(target);
  await act(async()=>{await result.actions.change(target,"active")});
  expect(result.actions.find("created")?.topic_status).toBe("active");
  expect(navigate).not.toHaveBeenCalled();
});

it("keeps a failed change open and retires only successful deletes before a late page",async()=>{
  const {show,client,navigate}=await setup();
  await show("created");
  vi.mocked(client.change).mockRejectedValueOnce(Error("busy"));
  await act(async()=>{await expect(result.actions.change(target,"archived")).rejects.toThrow("busy")});
  expect(result.actions.find("created")?.session_id).toBe("created");
  let finish!:(page:Awaited<ReturnType<TopicClient["list"]>>)=>void;
  vi.mocked(client.list).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}));
  const late=result.actions.page(id,"active",0);
  act(()=>result.deleted("created"));
  expect(result.actions.find("created")).toBeUndefined();
  expect(navigate).toHaveBeenCalledWith("main",id);
  finish({main_session:main,items:[target],has_more:false});
  await expect(late).rejects.toThrow("Stale topic");
  await show("main");
  expect(result.actions.find("created")).toBeUndefined();
  expect(result.actions.find("main")).toBeDefined();
});

it("retains reading position and falls back even when the archive panel refreshes first",async()=>{
  const {show,client,navigate}=await setup();
  await show("created");
  result.positions.set("created",{top:80});
  vi.mocked(client.list).mockImplementation(async(_,status)=>({
    main_session:main,has_more:false,items:status==="archived"?[{...target,topic_status:"archived"}]:[]
  }));
  await act(async()=>{
    result.invalidate(id,"created");
    await result.actions.page(id,"archived",0);
    await vi.advanceTimersByTimeAsync(100);
  });
  expect(navigate).toHaveBeenCalledWith("main",id);
  expect(result.positions.get("created")).toEqual({top:80});
});
