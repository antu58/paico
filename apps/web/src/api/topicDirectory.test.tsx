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
async function setup(){
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.useFakeTimers();
  root=createRoot(document.createElement("div"));
  const seed={...previewSeed(),sessions:[target,main]};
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
  return {show,navigate,decide,client,send,finish:()=>finish({topic_split:accepted,session:target})};
}
afterEach(()=>{if(root)act(()=>root.unmount());vi.useRealTimers();vi.unstubAllGlobals()});
it("does not guess Main from old data, duplicate flags, connectors or titles",()=>{
  expect(mainSession([{...target,is_main:undefined}],id)).toBeUndefined();
  expect(mainSession([target,main],id)).toBe(main);
  expect(mainSession([main,{...main,session_id:"wrong"}],id)).toBeUndefined();
  expect(mainSession([{...main,connector_kind:"wechat"}],id)).toBeUndefined();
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
