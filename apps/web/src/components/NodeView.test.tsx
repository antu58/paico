import { WorkingFoldersPanel } from "./WorkingFoldersPanel";
import { ToastProvider } from "./Toast";
// @vitest-environment jsdom
vi.mock("../api/mode",()=>({isPreviewMode:()=>true}));
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {AgentConfigDialog, ProbeAgentsDialog} from "./NodeView";
import {ResetCardsDialog} from "./ResetCardsDialog";
import {ExecutionQuestion} from "./BotView";
import {previewAgentProbes, thinkingLabel} from "../api/agentModels";
import type {Agent,AgentCapability} from "../api/models";
import type {DesktopBridge} from "../desktop";
import {api} from "../api";
import {fixtureHosts} from "../hostFixture";
import {NodeView as HostNodeView} from "./NodeView";
function NodeView(props:React.ComponentProps<typeof HostNodeView>) {
  Object.assign(api,{hosts:fixtureHosts({nodes:[props.node],bots:[]})});
  return <HostNodeView {...props}/>;
}

const bridge=vi.hoisted(()=>({desktop:undefined as DesktopBridge|undefined}));
vi.mock("../desktop",()=>({get desktop(){return bridge.desktop;}}));

let host:HTMLDivElement, root:Root;
beforeEach(()=>{
  bridge.desktop=undefined;
  vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
  (globalThis as typeof globalThis & {IS_REACT_ACT_ENVIRONMENT:boolean}).IS_REACT_ACT_ENVIRONMENT=true;
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  host=document.createElement("div");
  document.body.append(host);
  root=createRoot(host);
});
afterEach(()=>{
  act(()=>root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  expect(document.querySelector("dialog")).toBeNull();
});

const change=(select:HTMLSelectElement,value:string)=>act(()=>{
  select.value=value;
  select.dispatchEvent(new Event("change",{bubbles:true}));
});

describe("Agent model and thinking configuration",()=>{
  it("uses the remote probe catalog for external agents ",async()=>{
    const save=vi.fn(async()=>true);
    const external:Agent={agent_id:"external",name:"Codex",kind:"codex",enabled:true,model:"external/model",thinking:"medium"};
    await act(async()=>root.render(<AgentConfigDialog agent={external} lang="en" probe={{engine:"codex",found:true,runnable:true,default_model:"external/model",models:[{id:"external/model",supported_thinking_levels:["medium","xhigh"],default_thinking:"medium"},{id:"external/fast",supported_thinking_levels:["off"],default_thinking:"off"}]}} save={save} close={()=>{}}/>));
    const dialog=document.querySelector("dialog")!;
    const [model,thinking]=dialog.querySelectorAll("select");
    expect(model.value).toBe("external/model");
    expect([...thinking.options].map(o=>o.textContent)).toEqual(["Medium","Extra High"]);
    expect(dialog.querySelector("input")).toBeNull();
    change(model,"external/fast");
    expect(thinking.disabled).toBe(true);
    expect(thinking.value).toBe("off");
    await act(async()=>dialog.querySelector("form")!.dispatchEvent(new Event("submit",{bubbles:true,cancelable:true})));
    expect(save).toHaveBeenCalledWith({...external,model:"external/fast",thinking:"off"});
  });
  it("rechecks the selected node after its configuration changes",async()=>{
    const submit=vi.fn(async()=>true);
    await act(async()=>root.render(<ExecutionQuestion route={{status:"agent_unavailable",node_id:"desktop",node_name:"Desktop",engine:"claude",message:"Unavailable",candidates:[{engine:"codex",name:"Codex"}]}} disabled={false} openNode={()=>{}} submit={submit} cancel={async()=>true}/>));
    const confirm=host.querySelector<HTMLButtonElement>("button.primary")!;
    expect(host.querySelector("select")).toBeNull();
    expect(confirm.disabled).toBe(false);
    expect(confirm.textContent).toContain("重新检查并提交");
    await act(async()=>confirm.click());
    expect(submit).toHaveBeenCalledWith("desktop",undefined);
  });
});

it("managed CLI advances from install to sign-in to toggle, reports progress and confirms uninstall",async()=>{
 const {previewSeed}=await import("../api/seed");
 const state=previewSeed(),node=state.nodes.find(n=>n.node_id==="node-mac")!;
 const manage=vi.spyOn(api,"manageNodeCLI").mockResolvedValue(undefined);
 const mutate=vi.fn(async()=>true);
 bridge.desktop={isDesktop:true,runnerStatus:async()=>({node_id:"node-mac",running:true})} as DesktopBridge;
 const draw=(probe:Partial<AgentCapability>)=>act(async()=>root.render(<ToastProvider lang="en">
  <NodeView node={{...node,local:true,agent_probes:[{engine:"codex",managed:true,found:true,runnable:false,...probe}]}} state={state} lang="en" mutate={mutate} openList={()=>{}}/>
 </ToastProvider>));
 const row=()=>host.querySelector(".managed-cli")!;
 const more=()=>act(async()=>row().querySelector<HTMLButtonElement>(".agent-more")!.click());
 const click=async(label:string)=>act(async()=>[...document.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent===label)!.click());
 try {
   await draw({found:false,status:"not_installed"});
   await act(async()=>host.querySelector<HTMLButtonElement>(".node-add-agent")!.click());
   expect(document.querySelector("dialog [role=switch]")).toBeNull();
   await click("Enable");expect(manage).toHaveBeenCalledWith("node-mac","codex","install");
   await draw({found:false,progress:{action:"install",bytes:32,total:100}});
   expect(row().textContent).toContain("Enabling 32%");await click("Cancel");expect(manage).toHaveBeenLastCalledWith("node-mac","codex","cancel");
   await draw({status:"needs_login"});
   expect(row().textContent).toContain("Sign in");expect(row().querySelector('[role="switch"]')).toBeNull();
   await draw({status:"unavailable",reason:"self_test_timeout"});
   expect(row().textContent).toContain("Version check timed out");
   await draw({status:"unavailable",progress:{action:"install",error:"self_test_mismatch"}});
   expect(row().textContent).toContain("Tool version doesn’t match the package");
   await draw({status:"unavailable",reason:"self_test"});await more();
   expect(document.querySelector(".agent-menu")?.textContent).toContain("Reinstall");await more();
   await draw({status:"update_required",version:"0.1.2",latest_version:"0.179.0"});
   expect(row().querySelector('[role="switch"]')).toBeNull();expect(row().textContent).not.toContain("0.179.0");
   await more();expect(document.querySelector(".agent-menu")?.textContent).toContain("0.179.0");await more();
   await draw({status:"update_available",runnable:true,available:true,version:"4.1.0",latest_version:"4.2.0"});
   expect(row().querySelector(".update-dot")).not.toBeNull();
   await more();await click("Update CodexAvailable version 4.2.0");expect(manage).toHaveBeenLastCalledWith("node-mac","codex","update");
   expect(row().querySelector('[role="switch"]')).toBeNull();
   await more();await click("Disable");
   expect(mutate).toHaveBeenCalledWith({type:"node.agent.enable",node_id:node.node_id,engine:"codex",enabled:false});
   await act(async()=>row().querySelector<HTMLButtonElement>(".agent-more")!.click());
   await click("Uninstall");expect(manage).toHaveBeenCalledTimes(3);
   await click("Uninstall");expect(manage).toHaveBeenLastCalledWith("node-mac","codex","uninstall");
 }finally{manage.mockRestore();}
});

it("working folders: native-only edits, embedded summary and account isolation",async()=>{
 const list=vi.fn(async()=>["/demo/one"]),add=vi.fn(async()=>["/demo/one","/demo/two"]),remove=vi.fn(async()=>["/demo/two"]);
 bridge.desktop={isDesktop:true,workingFoldersList:list,workingFoldersAdd:add,workingFoldersRemove:remove} as unknown as DesktopBridge;
 const notify=vi.fn();
 const draw=(local:boolean,userId:string)=>act(async()=>root.render(<WorkingFoldersPanel lang="zh" userId={userId} local={local} embedded onStateChange={notify} folders={["/demo/remote"]}/>));
 await draw(false,"a");
 expect(list).not.toHaveBeenCalled();expect(host.querySelector("button:not(.agent-help)")).toBeNull();expect(host.textContent).toContain("请在这台电脑上选择文件夹");
 await draw(true,"a");
 expect(host.textContent).not.toContain("/demo/remote");expect(notify).toHaveBeenLastCalledWith({count:1,loading:false});
 await act(async()=>host.querySelector<HTMLButtonElement>(".working-folders .secondary")!.click());
 expect(add).toHaveBeenCalledWith("a");expect(notify).toHaveBeenLastCalledWith({count:2,loading:false});
 await act(async()=>host.querySelector<HTMLButtonElement>(".working-folder button")!.click());
 expect(remove).toHaveBeenCalledWith("a","/demo/one");expect(notify).toHaveBeenLastCalledWith({count:1,loading:false});
 list.mockRejectedValueOnce(Error("sensitive"));
 await draw(true,"b");
 expect(host.textContent).not.toContain("/demo/two");expect(host.textContent).not.toContain("sensitive");expect(host.querySelector('[role="alert"]')).not.toBeNull();
 expect(list).toHaveBeenLastCalledWith("b");
});

it("working folders: coalesces snapshots during edits and drops stale reads after a switch", async()=>{
 let finish!:(paths:string[])=>void;
 const deferred=()=>new Promise<string[]>(resolve=>{finish=resolve;});
 const list=vi.fn(async()=>["/live"]).mockImplementationOnce(deferred);
 const add=vi.fn(deferred);
 bridge.desktop={isDesktop:true,workingFoldersList:list,workingFoldersAdd:add,workingFoldersRemove:vi.fn()} as unknown as DesktopBridge;
 const draw=(folders?:string[],userId="owner",node="a")=>act(async()=>root.render(
   <WorkingFoldersPanel key={node} lang="en" userId={userId} local folders={folders}/>));
 await draw();await draw([]);await draw(["/one"]);await draw(["/two"]);await draw(["/two"]);
 expect(list).toHaveBeenCalledTimes(1);
 await act(async()=>finish(["/stale"]));
 expect(list).toHaveBeenCalledTimes(2);
 expect(host.textContent).toContain("/live");
 await draw(["/two"]);
 await act(async()=>host.querySelector<HTMLButtonElement>(".working-folders .secondary")!.click());
 await draw(["/three"]);await draw();
 expect(list).toHaveBeenCalledTimes(2);
 list.mockResolvedValueOnce([]);
 await act(async()=>finish(["/edited"]));
 expect(list).toHaveBeenCalledTimes(3);
 expect(host.querySelector(".working-folder")).toBeNull();
 list.mockImplementationOnce(deferred);
 await draw(["/new"]);
 await draw(undefined,"other","b");
 await act(async()=>finish(["/stale"]));
 expect(host.textContent).not.toContain("/stale");
 expect(list).toHaveBeenLastCalledWith("other");
});

it("692 only lists on the local Mac and never infers child folder access",async()=>{
 const {previewSeed}=await import("../api/seed");const seed=previewSeed();
 const mac=seed.nodes.find(n=>n.device_type==="desktop")!;
 const list=vi.fn(async()=>({supported:true,entries:[{id:"documents",kind:"documents",name:"Documents",status:"denied"}]}));
 const check=vi.fn();
 bridge.desktop={isDesktop:true,windowChrome:{platform:"darwin"},runnerStatus:async()=>({node_id:mac.node_id,running:true}),
   workingFoldersList:async()=>["/Demo/Documents/Design"],workingFoldersAdd:vi.fn(),workingFoldersRemove:vi.fn(),
   folderPermissionsList:list,folderPermissionCheck:check} as unknown as DesktopBridge;
 const draw=(node:typeof mac)=>act(async()=>root.render(<NodeView node={node} state={seed} lang="zh" mutate={async()=>true} openList={()=>{}}/>));
 await draw({...mac,node_id:"remote",working_folders:["/Demo/Remote"]});
 expect([...host.querySelectorAll(".working-folders button")].map(b=>b.getAttribute("aria-label"))).toEqual(["工作文件夹使用说明"]);
 await draw(seed.nodes.find(n=>n.type==="cloud")!);
 expect([...host.querySelectorAll(".agent-help")].map(b=>b.getAttribute("aria-label"))).toEqual([]);
 expect(list).not.toHaveBeenCalled();
 await draw({...mac,local:true});
 expect([...host.querySelectorAll(".agent-help")].map(b=>b.getAttribute("aria-label"))).toEqual(["工作文件夹使用说明","智能体使用说明","第三方工具使用说明"]);
 expect(list).toHaveBeenCalledOnce();
 expect(host.querySelector(".working-folders + .folder-permissions-setting")?.textContent).toContain("未授权");
 expect(host.querySelector(".working-folder")?.textContent).toContain("/Demo/Documents/Design");
 expect(host.querySelector(".working-folder")?.textContent).not.toMatch(/授权/);
 expect(check).not.toHaveBeenCalled();
});

describe("remote update",()=>{
 beforeEach(()=>vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}}));
 afterEach(()=>{vi.restoreAllMocks();vi.unstubAllGlobals();});
 const click=(label:string)=>act(async()=>[...document.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent===label)!.click());
 const panel=()=>document.querySelector<HTMLDialogElement>("dialog")!;
 const action=()=>panel().querySelector<HTMLButtonElement>(".primary")!;
 async function fixture(){
   const {previewSeed}=await import("../api/seed");
   const seed=previewSeed(),node=seed.nodes.find(n=>n.node_id==="node-mac")!;
   const mutate=vi.fn(async()=>true);
   const update=vi.spyOn(api,"triggerNodeUpdate").mockResolvedValue({node_id:node.node_id,status:"checking"});
   const render=(changes:Partial<typeof node>)=>root.render(<NodeView node={{...node,...changes}}
     state={seed} lang="zh" mutate={mutate} openList={()=>{}} onUpdateAccepted={()=>render({update_status:"checking"})}/>);
   const draw=(changes:Partial<typeof node>={})=>act(async()=>render(changes));
   await draw();
   expect(host.querySelector(".node-more .update-dot")).not.toBeNull();
   expect(host.textContent).not.toContain("自动更新");
   await act(async()=>host.querySelector<HTMLButtonElement>(".node-more")!.click());
   await click("客户端更新");
   return {draw,mutate,update,node};
 }
 it("only updates on click and shows acknowledgement, real stages and reconnect results",async()=>{
   const {draw,mutate,update,node}=await fixture();
   expect(panel().querySelector('[role="switch"]')).toBeNull();
   expect(update).not.toHaveBeenCalled();
   await act(async()=>{action().click();action().click();});
   expect(update).toHaveBeenCalledExactlyOnceWith(node.node_id);
   expect(mutate).not.toHaveBeenCalled();
   expect(action().textContent).toContain("检查更新");
   expect(action().disabled).toBe(true);
   for(const [status,label] of Object.entries({checking:"检查",downloading:"下载",verifying:"校验",draining:"引擎待当前任务完成后自动切换",installing:"安装",current:"最新",failed:"失败"})){
     await draw({update_status:status});
     expect(panel().textContent).toContain(label);
     expect(action().disabled).toBe(!["current","failed"].includes(status));
     expect(panel().textContent).not.toContain("%");
   }
   await draw({online:false,update_status:"installing"});
   expect(panel().textContent).toContain("离线");
   expect(action().disabled).toBe(true);
   await draw({node_update:{...node.node_update!,result:"rolled_back"}});
   expect(panel().textContent).toContain("已恢复原版本");
   await draw({node_update:{...node.node_update!,client_version:"5.7.9",result:"updated"}});
   expect(panel().textContent).toContain("客户端已更新");
   expect(panel().textContent).toContain("5.7.9");
   expect(host.querySelector(".node-more .update-dot")).toBeNull();
 });
 it("handles rejection reasons and does not infer supported or newer releases",async()=>{
   const {draw,update}=await fixture();
   for(const [reason,expected] of [["device already updating","正在更新"],["device disconnected","连接已断开"],["UNSUPPORTED: unknown","手动更新"],["owner required","无权更新"]]){
     update.mockRejectedValueOnce(Error(reason));
     await click("检查并更新");
     expect(panel().textContent).toContain(expected);
   }
   await draw({node_update:{compatibility:"update_required",self_update:true}});
   expect(panel().textContent).toContain("版本过低");
   expect(host.querySelector(".update-dot")).toBeNull();
   for(const changes of [{node_update:undefined},{device_type:"server" as const}]){
     await draw(changes);
     expect(action().disabled).toBe(true);
     expect(panel().querySelector('[role="switch"]')).toBeNull();
     expect(panel().textContent).toContain("手动更新");
   }
   await draw({owned:false});
   expect(panel()).toBeNull();
 });
});

it("renders only real device capabilities and independent agent cards in the required order",async()=>{
 const {previewSeed}=await import("../api/seed");const seed=previewSeed();
 const online=seed.nodes.find(n=>n.device_type==="desktop")!;
 await act(async()=>root.render(<NodeView node={online} state={seed} lang="zh" mutate={async()=>true} openList={()=>{}}/>));
 expect(host.textContent).toContain("设备信息");expect(host.textContent).toContain("CPU 18%");expect(host.textContent).toContain("内存");expect(host.textContent).toContain("GPU 42%");expect(host.textContent).toContain("硬盘");
 expect(host.textContent).toContain("macOS 15.4");
 expect([...host.querySelectorAll(".section-heading h3")].map(h=>h.textContent)).toEqual(["设备信息","存储空间","工作文件夹","智能体","第三方工具"]);
 expect(host.querySelector(".node-title-row .node-more")).not.toBeNull();
 expect(host.querySelector(".device-delete")).toBeNull();
 expect(host.querySelector(".node-title-row .toggle")).toBeNull();
 expect(host.querySelector(".section-heading .node-add-agent")?.getAttribute("aria-label")).toBe("管理智能体");
 const cards=[...host.querySelectorAll(".agent-compact-row")];
 expect(cards).toHaveLength(online.agents.length);
 expect(cards.every(card=>!card.querySelector(".agent-icon svg")&&card.querySelector(".agent-card-header > .agent-more"))).toBe(true);
 expect(cards[0].querySelector(".agent-name-line .agent-default-pill")?.textContent).toBe("默认执行");
 expect(cards[0].querySelector(".agent-model-line")?.textContent).toBe("gpt-6.2-sol · 极高");
 expect([...cards[0].querySelectorAll(".quota-window-label")].map(x=>x.textContent)).toEqual(["5h","7d"]);
 expect([...cards[0].querySelectorAll(".quota-percent")].map(x=>x.textContent)).toEqual(["78%","46%"]);
 expect(cards[0].querySelector(".quota-track + .quota-percent + .quota-reset")?.textContent).toContain("后重置");
 expect(cards[0].querySelector(".quota-group-title")).toBeNull();
 expect([...cards[1].querySelectorAll(".quota-group-title")].map(x=>x.textContent)).toEqual(["Gemini Models","Claude and GPT models"]);
 expect([...cards[1].querySelectorAll(".quota-window-label")].map(x=>x.textContent)).toEqual(["7d","5h","7d","5h"]);
 expect([...cards[1].querySelectorAll(".quota-percent")].map(x=>x.textContent)).toEqual(["89%","96%","100%","100%"]);
 expect(cards[1].querySelectorAll(".quota-reset")).toHaveLength(3);
 expect(host.textContent).not.toContain("默认 Worker Agent");expect(host.textContent).not.toContain("文件传输记录");expect(host.textContent).not.toContain("即将支持");expect(host.querySelectorAll(".agent-more")).toHaveLength(online.agents.length);
 await act(async()=>root.render(<NodeView node={seed.nodes.find(n=>n.device_type==="browser")!} state={seed} lang="zh" mutate={async()=>true} openList={()=>{}}/>));
 expect(host.textContent).not.toContain("第三方工具");expect(host.textContent).toContain("在线");expect(host.textContent).not.toContain("设备能力");expect(host.textContent).not.toContain("删除设备");
 expect(host.querySelector(".node-title-row .node-more,.node-add-agent,.node-title-row .toggle")).toBeNull();
});

it("keeps Codex's click menu stable after selecting it as default, including touch-sized layouts",async()=>{
 const {previewSeed}=await import("../api/seed"),{reduceWorkspace}=await import("../api/preview");
 let state=previewSeed();
 const nodeId=state.nodes.find(n=>n.device_type==="desktop")!.node_id;
 state.nodes.find(n=>n.node_id===nodeId)!.default_worker_engine="agy";
 const draw=()=>root.render(<NodeView node={state.nodes.find(n=>n.node_id===nodeId)!} state={state} lang="en" mobile mutate={mutate} openList={()=>{}}/>);
 const mutate=vi.fn<import("./BotView").Mutate>(async action=>{state=reduceWorkspace(state,action);draw();return true;});
 vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
 try{
  await act(async()=>draw());
  const more=host.querySelector<HTMLButtonElement>('button[aria-label="Codex · More"]')!;
  const buttons=()=>[...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")];
  act(()=>more.dispatchEvent(new MouseEvent("mouseover",{bubbles:true})));
  expect(more.getAttribute("aria-expanded")).toBe("false");
  act(()=>more.click());
  expect(buttons().map(b=>b.textContent)).toEqual(["Model","View reset cards","Set as default","Delete"]);
  await act(async()=>buttons().find(b=>b.textContent==="Set as default")!.click());
  expect(more.parentElement?.querySelector(".agent-default-pill")?.textContent).toBe("Default");
  expect(more.getAttribute("aria-expanded")).toBe("false");
  for(let i=0;i<2;i++){
   act(()=>more.click());
   expect(buttons().map(b=>b.textContent)).toEqual(["Model","View reset cards","Delete"]);
   act(()=>more.click());expect(buttons()).toHaveLength(0);
  }
 }finally{vi.unstubAllGlobals();}
});

describe("Codex reset cards",()=>{
 const card={id:"card-1",title:null,description:"Fixture card",status:"available" as const,reset_type:"codexRateLimits" as const,granted_at:1700000000,expires_at:null};
 const quota={updated_at:"2026-12-09T12:00:00Z",windows:[{name:"5小时窗口",used_percent:0}]};
 const button=(label:string)=>[...document.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent===label)!;
 const click=(label:string)=>act(async()=>button(label).click());
 const close=vi.fn(),onQuota=vi.fn();
 const draw=()=>act(async()=>root.render(<ToastProvider lang="zh"><ResetCardsDialog device="Orbit" nodeId="desktop" agentId="codex" lang="zh" close={close} onQuota={onQuota}/></ToastProvider>));
 afterEach(()=>{vi.restoreAllMocks();vi.clearAllMocks();vi.unstubAllGlobals();});
 it("reads on open and retry, and never converts expired or unavailable details to a null redemption",async()=>{
   let resolve!:(value:import("../api/models").ResetCredits)=>void;
   const read=vi.spyOn(api,"resetCredits").mockReturnValueOnce(new Promise(r=>{resolve=r;})).mockRejectedValueOnce(Error("CODEX_RESET_OFFLINE")).mockResolvedValue({available_count:0,credits:[]});
   const consume=vi.spyOn(api,"consumeResetCredit");
   await draw();
   expect(document.body.textContent).toContain("正在加载");
   await act(async()=>resolve({available_count:1,credits:[{...card,expires_at:1},{...card,id:"used",status:"redeemed"},{...card,id:"other",reset_type:"unknown"}]}));
   expect(document.querySelectorAll("input:disabled")).toHaveLength(3);
   expect(button("使用重置卡").disabled).toBe(true);
   await act(async()=>root.render(null));
   await draw();
   expect(document.body.textContent).toContain("离线");
   await click("重新查看");
   expect(read).toHaveBeenCalledTimes(3);
   expect(document.body.textContent).toContain("暂无可用重置卡");
   expect(consume).not.toHaveBeenCalled();
 });
 for(const [outcome,message] of [
  ["reset","Codex 额度已重置"],["nothingToReset","当前额度无需重置"],["noCredit","暂无可用重置卡"],["alreadyRedeemed","该重置卡已使用"],
 ] as const)it("maps "+outcome+" after selection, cancel and exactly one confirmation",async()=>{
   vi.spyOn(api,"resetCredits").mockResolvedValue({available_count:2,credits:[card,{...card,id:"card-2"}],quota});
   const consume=vi.spyOn(api,"consumeResetCredit").mockResolvedValue({outcome,available_count:0,credits:[],quota});
   await draw();
   expect(document.body.textContent).toContain("Fixture card");
   await act(async()=>document.querySelectorAll("input")[1].click());
   await click("使用重置卡");
   expect(document.body.textContent).toContain("Orbit 上当前登录账号");
   await click("取消");
   expect(consume).not.toHaveBeenCalled();
   await click("使用重置卡");
   const confirm=button("确认使用");
   await act(async()=>{confirm.click();confirm.click();});
   expect(consume).toHaveBeenCalledExactlyOnceWith("desktop","codex","card-2",expect.stringMatching(/^[a-f0-9-]{36}$/));
   expect(document.body.textContent).toContain(message);
   expect(onQuota).toHaveBeenCalledWith(quota);
   expect(close).toHaveBeenCalledTimes(outcome==="reset"?1:0);
 });
 it("requires reread after timeout and keeps reset success when the follow-up read fails",async()=>{
   const read=vi.spyOn(api,"resetCredits").mockResolvedValue({available_count:1,credits:null});
   const consume=vi.spyOn(api,"consumeResetCredit").mockRejectedValueOnce(Error("CODEX_RESET_TIMEOUT")).mockResolvedValue({outcome:"reset"});
   await draw();
   expect(document.querySelector("input")).toBeNull();
   await click("使用重置卡");await click("确认使用");
   expect(document.body.textContent).toContain("无法确认使用结果");
   expect(button("使用重置卡")).toBeUndefined();
   await click("重新查看");
   expect(consume).toHaveBeenCalledTimes(1);
   read.mockRejectedValueOnce(Error("read failed"));
   await click("使用重置卡");await click("确认使用");
   expect(consume.mock.calls[0]).toEqual(consume.mock.calls[1]);
   expect(consume.mock.calls[0][2]).toBeNull();
   expect(read).toHaveBeenCalledTimes(3);
   expect(close).toHaveBeenCalledOnce();
   expect(document.querySelector(".toast [role=status]")?.textContent).toBe("Codex 额度已重置");
 });
 it("rechecks the selected card if it expires while confirmation is open",async()=>{
   vi.useFakeTimers();
   try {
     vi.spyOn(api,"resetCredits").mockResolvedValue({available_count:1,credits:[{...card,expires_at:Math.floor(Date.now()/1000)+2}]});
     const consume=vi.spyOn(api,"consumeResetCredit");
     await draw();await click("使用重置卡");
     await act(async()=>vi.advanceTimersByTimeAsync(2100));
     expect(button("确认使用").disabled).toBe(true);
     await click("确认使用");
     expect(consume).not.toHaveBeenCalled();
   }finally{vi.useRealTimers();}
 });
 it("does not submit null for empty details, or claim success on a rejected request",async()=>{
   const read=vi.spyOn(api,"resetCredits").mockResolvedValueOnce({available_count:1,credits:[]})
     .mockResolvedValue({available_count:1,credits:[card]});
   const consume=vi.spyOn(api,"consumeResetCredit").mockRejectedValue(Object.assign(Error("fixture"),{status:403}));
   await draw();
   expect(button("使用重置卡").disabled).toBe(true);
   await act(async()=>root.render(null));await draw();
   await click("使用重置卡");await click("确认使用");
   expect(read).toHaveBeenCalledTimes(2);
   expect(consume).toHaveBeenCalledOnce();
   expect(close).not.toHaveBeenCalled();
   expect(document.body.textContent).toContain("未能使用重置卡");
 });
 it("discards pending confirmations on device, registration or account change",async()=>{
   vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
   const {previewSeed}=await import("../api/seed");
   const seed=previewSeed(),node=seed.nodes.find(n=>n.node_id==="node-mac")!;
   const render=(id:string,user:string,record:string,created_at="first")=>act(async()=>root.render(<NodeView node={{...node,node_id:id,created_at,agents:[{...node.agents[0],record_id:record}]}} state={{...seed,account:{...seed.account!,user_id:user}}} lang="zh" mutate={vi.fn()} openList={()=>{}}/>));
   vi.spyOn(api,"resetCredits").mockResolvedValue({available_count:1,credits:[card]});
   const consume=vi.spyOn(api,"consumeResetCredit");
   for(const [id,user,record,created] of [["other","user","one"],["mac","other","one"],["mac","user","two"],["mac","user","one","rebound"]]){
     await render("mac","user","one");
     await act(async()=>host.querySelector<HTMLButtonElement>(".agent-more")!.click());
     await click("查看重置卡");await click("使用重置卡");
     const confirm=button("确认使用");
     await render(id,user,record,created);
     expect(document.querySelector("dialog")).toBeNull();
     confirm.click();expect(consume).not.toHaveBeenCalled();
   }
 });
});

it("shows a single grouped quota tooltip on hover or tap and retains the ungrouped list in both languages",async()=>{
 const {previewSeed}=await import("../api/seed");
 const seed=previewSeed(),node=seed.nodes.find(n=>n.device_type==="desktop")!;
 // Mix legacy and structured windows to exercise the same grouping in the card and tooltip.
 const agy=node.agents.find(a=>a.kind==="agy")!;
 const first=agy.quota!.windows![0];first.name=first.group+" · "+first.name;delete first.group;
 vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
 const hover=(target:Element)=>act(()=>{
  const event=new MouseEvent("pointerover",{bubbles:true});
  Object.defineProperty(event,"pointerType",{value:"mouse"});target.dispatchEvent(event);
 });
 const tooltip=()=>document.querySelector('[role="tooltip"]');
 try{
  for(const lang of ["zh","en"] as const){
   await act(async()=>root.render(<NodeView node={node} state={seed} lang={lang} mutate={async()=>true} openList={()=>{}}/>));
   const cards=host.querySelectorAll(".agent-compact-row");
   hover(cards[1].querySelector(".quota-group-title")!);
   const grouped=tooltip()!;
   expect(grouped.parentElement).toBe(document.body);
   expect([...grouped.querySelectorAll(".quota-tooltip-title")].map(el=>el.textContent)).toEqual(["Gemini Models","Claude and GPT models"]);
   const rows=(index:number)=>[...grouped.querySelectorAll(".quota-tooltip-group")[index].children].slice(1).map(el=>el.textContent);
   expect(rows(0)).toEqual(lang==="zh"?[expect.stringMatching(/^7天剩余 89% · .*后重置$/),expect.stringMatching(/^5小时剩余 96% · .*后重置$/)]:[expect.stringMatching(/^7-day window: 89% remaining · Resets in /),expect.stringMatching(/^5-hour window: 96% remaining · Resets in /)]);
   expect(rows(1)[1]).toBe(lang==="zh"?"5小时剩余 100%":"5-hour window: 100% remaining");
   act(()=>document.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true})));
   expect(tooltip()).toBeNull();
   act(()=>cards[0].querySelector<HTMLButtonElement>(".quota-window")!.click());
   expect(tooltip()!.querySelectorAll(".quota-tooltip-title")).toHaveLength(0);
   expect(tooltip()!.querySelector(".quota-tooltip-group")!.children).toHaveLength(2);
   expect(tooltip()!.textContent).toContain(lang==="zh"?"7天剩余 46%":"7-day window: 46% remaining");
   act(()=>document.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true})));
   expect(tooltip()).toBeNull();
  }
 }finally{vi.unstubAllGlobals();}
});

it("665 never exposes cached cloud subscription percentages or device actions",async()=>{
 const {previewSeed}=await import("../api/seed");
 const state=previewSeed(),cloud=state.nodes.find(n=>n.type==="cloud")!;
 cloud.agents=[{agent_id:"cached",kind:"codex",enabled:true,quota:{scope:"shared",windows:[{name:"7d",used_percent:10}]}}];
 await act(async()=>root.render(<NodeView node={cloud} state={state} lang="en" mutate={vi.fn()} openList={()=>{}}/>));
 expect(host.querySelector(".quota-percent,.quota-track,.agent-more,.node-add-agent")).toBeNull();
 expect(host.textContent).not.toContain("Shared quota");
 expect(host.querySelector(".agent-compact-row [role=switch]")).toBeNull();
});

it("shows local drain and clears it on handoff without waiting for a workspace change",async()=>{
 const {previewSeed}=await import("../api/seed");
 const seed=previewSeed(),node={...seed.nodes.find(n=>n.node_id==="node-mac")!,local:true};
 let draining=true,changed!:()=>void;
 bridge.desktop={isDesktop:true,runnerStatus:async()=>({node_id:node.node_id,running:true,draining}),
  onRunnerChange:(fn:()=>void)=>{changed=fn;return ()=>{};}} as unknown as DesktopBridge;
 await act(async()=>root.render(<NodeView node={node} state={seed} lang="en" mutate={async()=>true} openList={()=>{}}/>));
 expect(host.textContent).toContain("The engine will switch automatically");
 draining=false;
 await act(async()=>changed());
 expect(host.textContent).not.toContain("The engine will switch automatically");
});

it("reconfigures an actual remote-mode local runner after a stop cleared its native configuration",async()=>{
 const {previewSeed}=await import("../api/seed");
 const seed=previewSeed(),node={...seed.nodes.find(n=>n.device_type==="desktop")!,local:true,online:false};
 let running=false,configured=false;
 const status=()=>({running,configured,node_id:node.node_id});
 const calls:string[]=[];
 const startRunner=vi.fn(async()=>{calls.push("start");if(configured)running=true;return status();});
 bridge.desktop={isDesktop:true,runnerStatus:async()=>status(),startRunner} as unknown as DesktopBridge;
 const mutate=vi.fn(async()=>{calls.push("configure");configured=true;return true;});
 const mode=api.mode;api.mode="remote";
 try{
  await act(async()=>root.render(<ToastProvider lang="en"><NodeView node={node} state={seed} lang="en" mutate={mutate} openList={()=>{}}/></ToastProvider>));
  const toggle=host.querySelector<HTMLButtonElement>('.node-title-row [role="switch"]')!;
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  await act(async()=>toggle.click());
  expect(calls).toEqual(["configure","start"]);
  expect(mutate).toHaveBeenCalledWith({type:"node.save",node},expect.any(Function));
  expect(toggle.getAttribute("aria-checked")).toBe("true");
  expect(document.querySelector(".toast [role=status]")?.textContent).toBe("Local device started");
 }finally{api.mode=mode;}
});

it("does not expose historical allowed directories on desktop or server nodes",async()=>{
 const {previewSeed}=await import("../api/seed");const seed=previewSeed();
 const local=seed.nodes.find(n=>n.device_type==="desktop")!,remote={...seed.nodes.find(n=>n.device_type==="server")!,allowed_repos:["/srv/repos"]};
 const render=(node:typeof local)=>act(async()=>root.render(<NodeView node={node} state={seed} lang="en" mutate={async()=>true} openList={()=>{}}/>));
 for(const node of [local,remote]){
  await render(node);expect(host.querySelector(".work-directory-list")).toBeNull();
  expect(host.textContent).not.toContain("Working directories");expect(host.textContent).not.toContain("Manage in Settings");
  expect(host.textContent).not.toContain("/srv/repos");expect(host.textContent).not.toContain("/Users/demo/Desktop");
 }
});

it.each([false,true])("keeps absent and explicitly disabled managed agents in + only (local=%s)",async local=>{
 const {previewSeed}=await import("../api/seed");
 const state=previewSeed(),node=state.nodes.find(n=>n.device_type==="desktop")!;
 if(local)bridge.desktop={isDesktop:true,runnerStatus:async()=>({node_id:node.node_id,running:true})} as DesktopBridge;
 const mutate=vi.fn(async()=>true);
 const probes:AgentCapability[]=["codex","claude","agy","gemini","kimi","pi-agent","opencode","qwen"].map((engine,i)=>({
   engine:engine as AgentCapability["engine"],managed:true,found:!i,runnable:!i,available:!i,status:i?"not_installed":"ready"
 }));
 const draw=(enabled:boolean)=>act(async()=>root.render(<ToastProvider lang="en"><NodeView
   node={{...node,local,agents:[{kind:"codex",agent_id:"a",enabled}],agent_probes:probes}}
   state={state} lang="en" mutate={mutate} openList={()=>{}}/></ToastProvider>));
 await draw(true);
 expect(host.querySelectorAll(".managed-cli")).toHaveLength(1);
 await draw(false);
 expect(host.querySelector(".managed-cli")).toBeNull();
 expect(host.textContent).toContain("No agents. Select +");
 await act(async()=>host.querySelector<HTMLButtonElement>(".node-add-agent")!.click());
 expect(document.querySelectorAll("dialog .managed-cli")).toHaveLength(8);
 expect(document.querySelector("dialog .managed-cli [role=switch]")).toBeNull();
 await act(async()=>document.querySelector<HTMLButtonElement>('dialog [aria-label="Codex · More"]')!.click());
 const actions=[...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")];
 expect(actions.map(button=>button.textContent)).toEqual(["Enable","Sign out","Uninstall"]);
 await act(async()=>actions[0].click());
 expect(mutate).toHaveBeenCalledWith({type:"node.agent.enable",node_id:node.node_id,engine:"codex",enabled:true});
});

it("managed activation closes the menu, blocks duplicate writes and retains the last confirmed state on failure",async()=>{
 const {previewSeed}=await import("../api/seed");
 const state=previewSeed(),node=state.nodes.find(n=>n.device_type==="desktop")!;
 let finish!:(success:boolean)=>void;
 const mutate=vi.fn(()=>new Promise<boolean>(resolve=>{finish=resolve;}));
 await act(async()=>root.render(<ToastProvider lang="zh"><NodeView state={state} lang="zh" openList={()=>{}} mutate={mutate}
   node={{...node,agents:[{kind:"codex",agent_id:"a",enabled:true}],agent_probes:[{engine:"codex",managed:true,found:true,runnable:true,available:true,status:"ready"}]}}/>
 </ToastProvider>));
 const more=()=>act(async()=>host.querySelector<HTMLButtonElement>(".managed-cli .agent-more")!.click());
 const disable=()=>[...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")].find(b=>b.textContent==="禁用")!;
 await more();
 expect(document.querySelector(".agent-menu")?.textContent).not.toContain("启用");
 await act(async()=>disable().click());
 expect(document.querySelector(".agent-menu")).toBeNull();
 await more();
 expect(disable().disabled).toBe(true);
 await act(async()=>disable().click());
 expect(mutate).toHaveBeenCalledTimes(1);
 await act(async()=>finish(false));
 expect(disable().disabled).toBe(false);
});

it("hides a disabled external agent in details but retains its management switch",async()=>{
 const {previewSeed}=await import("../api/seed");
 const {reduceWorkspace}=await import("../api/preview");
 let state=previewSeed();
 const device=state.nodes.find(n=>n.device_type==="desktop")!;
 const nodeId=device.node_id;
 const draw=()=>root.render(<NodeView node={state.nodes.find(n=>n.node_id===nodeId)!} state={state} lang="en" mutate={mutate} openList={()=>{}}/>);
 const mutate:import("./BotView").Mutate=async action=>{state=reduceWorkspace(state,action);draw();return true;};
 await act(async()=>draw());
 const names=()=>[...host.querySelectorAll(".agent-compact-row .agent-name")].map(n=>n.textContent);
 expect(names()).toContain("Codex");
 await act(async()=>host.querySelector<HTMLButtonElement>('.section-heading button[aria-label="Manage agents"]')!.click());
 const switchForCodex=()=>document.querySelector<HTMLButtonElement>('[role=switch][aria-label=Codex]')!;
 expect(switchForCodex().getAttribute("aria-checked")).toBe("true");
 await act(async()=>switchForCodex().click());
 expect(names()).not.toContain("Codex");
 expect(names()).toContain("Agy");
 expect(switchForCodex().getAttribute("aria-checked")).toBe("false");
 await act(async()=>switchForCodex().click());
 expect(names()).toContain("Codex");
 expect(switchForCodex().getAttribute("aria-checked")).toBe("true");
});

it("offers ready alternative devices directly on an offline card and supports cancellation without an engine override",async()=>{
  const submit=vi.fn(async()=>true),cancel=vi.fn(async()=>true);
  const {previewSeed}=await import("../api/seed");
  const renamed={...previewSeed().nodes.find(n=>n.type==="cloud")!,node_id:"cloud",alias:"构建机"};
  await act(async()=>root.render(<ExecutionQuestion nodes={[renamed]} route={{status:"node_offline",node_id:"offline",node_name:"Offline",message:"离线",options:[{id:"cloud",name:"派派引擎",online:true,engines:["codex"]}]}} disabled={false} openNode={()=>{}} submit={submit} cancel={cancel}/>));
  expect(host.textContent).not.toContain("构建机");
  expect(host.textContent).toContain("云电脑");
  act(()=>host.querySelector<HTMLInputElement>('input[type="radio"]')!.click());
  await act(async()=>host.querySelector<HTMLButtonElement>("button.primary")!.click());expect(submit).toHaveBeenCalledWith("cloud",undefined);
  await act(async()=>Array.from(host.querySelectorAll("button")).find(b=>b.textContent==="取消")!.click());expect(cancel).toHaveBeenCalledOnce();
});

it("manages supported external agents as switches with no paths and opposite footer actions",async()=>{
  const {previewSeed}=await import("../api/seed");
  const node=previewSeed().nodes.find(n=>n.device_type==="desktop")!;
  const save=vi.fn(async()=>true);
  await act(async()=>root.render(<ProbeAgentsDialog node={{...node,agent_probes:previewAgentProbes}} lang="zh" close={()=>{}} scan={async()=>previewAgentProbes.map(p=>({...p,path:"/private/bin/secret"}))} save={save}/>));
  const dialog=document.querySelector("dialog")!;
  expect(dialog.querySelectorAll(".manage-agent-row")).toHaveLength(11);
  for(const label of ["GitHub Copilot CLI","Cursor CLI","Kimi Code CLI","Pi Agent","OpenCode","Qwen Code"])expect(dialog.textContent).toContain(label);
  expect(dialog.textContent).not.toContain("/private");
  expect(dialog.textContent).toContain("可用");expect(dialog.textContent).toContain("需登录");expect(dialog.textContent).toContain("未检测到");
  const codex=dialog.querySelector<HTMLButtonElement>('[role=switch][aria-label=Codex]')!;
  expect(codex.getAttribute("aria-checked")).toBe("true");
  await act(async()=>codex.click());expect(save).toHaveBeenCalledWith("codex",false);
  await act(async()=>codex.click());expect(save).toHaveBeenCalledWith("codex",true);
  expect(dialog.querySelector<HTMLButtonElement>('[role=switch][aria-label="Claude Code"]')?.disabled).toBe(true);
  expect([...dialog.querySelectorAll(".modal-footer button")].map(b=>b.textContent)).toEqual(["重新扫描","完成"]);
});
it.each(["desktop","server"] as const)("manages an online %s device from a browser without native IPC",async deviceType=>{
  const {previewSeed}=await import("../api/seed");
  const state=previewSeed();
  const node={...state.nodes.find(n=>n.device_type===deviceType)!,online:true,owned:true,agents:[],agent_probes:previewAgentProbes.map(p=>({...p,version:p.available?"last-reported":p.version}))};
  const scan=vi.spyOn(api,"probeNodeAgents").mockResolvedValue(previewAgentProbes.map(p=>({...p,version:p.available?"fresh-scan":p.version})));
  const mutate=vi.fn(async()=>true),mode=api.mode;api.mode="remote";
  try{
    await act(async()=>root.render(<NodeView node={node} state={state} lang="en" mobile={deviceType==="server"} mutate={mutate} openList={()=>{}}/>));
    await act(async()=>host.querySelector<HTMLButtonElement>('.node-add-agent[aria-label="Manage agents"]')!.click());
    const dialog=document.querySelector("dialog")!;
    expect(dialog.querySelectorAll(".manage-agent-row")).toHaveLength(11);
    expect(dialog.textContent).toContain("last-reported");expect(dialog.textContent).toContain("Available");expect(dialog.textContent).toContain("Sign in required");expect(dialog.textContent).toContain("Not detected");
    expect(scan).not.toHaveBeenCalled();
    const rescan=[...dialog.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent==="Rescan")!;
    await act(async()=>rescan.click());
    expect(scan).toHaveBeenCalledExactlyOnceWith(node.node_id);
    expect(dialog.textContent).toContain("fresh-scan");expect(dialog.textContent).not.toContain("last-reported");
    const toggle=dialog.querySelector<HTMLButtonElement>('[role="switch"][aria-label="Codex"]')!;
    expect(toggle.disabled).toBe(false);expect(toggle.getAttribute("aria-checked")).toBe("false");
    await act(async()=>toggle.click());expect(mutate).toHaveBeenCalledWith({type:"node.agent.enable",node_id:node.node_id,engine:"codex",enabled:true});
    expect(toggle.getAttribute("aria-checked")).toBe("true");
  }finally{api.mode=mode;scan.mockRestore();}
});
it("keeps the offline device read-only and blocks scans and writes",async()=>{
  const {previewSeed}=await import("../api/seed");
  const state=previewSeed(),node=state.nodes.find(n=>n.device_type==="server")!;
  const scan=vi.spyOn(api,"probeNodeAgents"),mutate=vi.fn();
  try {
    await act(async()=>root.render(<NodeView node={node} state={state} lang="zh" mutate={mutate} openList={()=>{}}/>));
    expect(host.textContent).toContain("离线");
    expect(host.querySelector(".node-add-agent,.managed-cli,[role=switch]")).toBeNull();
    expect(scan).not.toHaveBeenCalled();expect(mutate).not.toHaveBeenCalled();
  } finally {scan.mockRestore();}
});
it("does not manage cloud, ephemeral, unowned or unsupported devices",async()=>{
  const {previewSeed}=await import("../api/seed");
  const state=previewSeed(),node=state.nodes.find(n=>n.device_type==="desktop")!;
  for(const target of [state.nodes.find(n=>n.type==="cloud")!,{...node,owned:false},{...node,ephemeral:true},{...node,supports_agents:false}]){
    await act(async()=>root.render(<NodeView key={target.node_id} node={target} state={state} lang="en" mutate={async()=>true} openList={()=>{}}/>));
    expect(host.querySelector(".node-add-agent")).toBeNull();
  }
});
it("localizes each supported thinking level in both languages",()=>{
  const levels=["off","minimal","low","medium","high","xhigh","max"];
  expect(levels.map(v=>thinkingLabel(v,"zh"))).toEqual(["关闭","极低","低","中","高","极高","最大"]);
  expect(levels.map(v=>thinkingLabel(v,"en"))).toEqual(["Off","Minimal","Low","Medium","High","Extra High","Max"]);
});

it("667 requires current local capabilities and an accessible work folder before completion",async()=>{
 const {LocalSetup}=await import("./LocalSetup"), {previewSeed}=await import("../api/seed");
 const state=previewSeed(), node=state.nodes.find(n=>n.node_id==="node-mac")!;
 Object.assign(node,{local:true,owned:true,online:true,device_type:"desktop",supports_agents:true});
 node.agents=[{kind:"codex",agent_id:"agent",enabled:false,ready:true,runnable:true}];
 const mutate=vi.fn(async()=>true);
 const list=vi.fn(async(_user:string)=>[] as string[]);
 const add=vi.fn(async()=>["/fixture/one"]);
 let finish!:(paths:string[])=>void;
 const remove=vi.fn(()=>new Promise<string[]>(resolve=>{finish=resolve;}));
 bridge.desktop={isDesktop:true,workingFoldersList:list,workingFoldersAdd:add,workingFoldersRemove:remove} as unknown as DesktopBridge;
 const draw=async(probe:Partial<AgentCapability>)=>{
   node.agent_probes=[{engine:"codex",managed:true,found:true,runnable:true,available:true,status:"ready",...probe}];
   await act(async()=>root.render(<ToastProvider lang="en"><LocalSetup state={state} lang="en" mutate={mutate}
     close={()=>{}}/></ToastProvider>));
 };
 const dialog=()=>document.querySelector("dialog")!;
 const done=()=>dialog().textContent!.includes("Done");
 await draw({progress:{action:"install",bytes:31,total:100}});
 await act(async()=>host.querySelector<HTMLButtonElement>(".setup-hint .primary")!.click());
 expect(dialog().textContent).toContain("Enabling 31%");
 expect(done()).toBe(false);
 await draw({progress:{action:"install",error:"network"}});
 expect(dialog().textContent).toContain("Download failed");
 await draw({status:"needs_login"});
 expect(dialog().textContent).toContain("Sign in");
 expect(mutate).not.toHaveBeenCalled();
 await draw({});
 await act(async()=>dialog().querySelector<HTMLButtonElement>('[role="switch"]')!.click());
 expect(mutate).toHaveBeenCalledWith({type:"node.agent.enable",engine:"codex",node_id:node.node_id,enabled:true});
 expect(done()).toBe(false);
 node.agents[0].enabled=true;
 await draw({});expect(done()).toBe(false);
 expect(list).toHaveBeenCalledWith(state.account!.user_id);
 const addFolder=()=>act(async()=>dialog().querySelector<HTMLButtonElement>(".working-folders .secondary")!.click());
 await addFolder();expect(done()).toBe(true);
 await act(async()=>dialog().querySelector<HTMLButtonElement>(".working-folder button")!.click());
 expect(done()).toBe(false);
 await act(async()=>finish([]));expect(done()).toBe(false);
 await addFolder();expect(done()).toBe(true);
 list.mockResolvedValueOnce(["/fixture/one"]);
 node.online=false;await draw({});expect(done()).toBe(false);
 node.online=true;await draw({status:undefined});expect(done()).toBe(false);
 await draw({managed:false});expect(done()).toBe(false);
 node.agents[0].ready=undefined;await draw({});expect(done()).toBe(false);
 node.agents[0].ready=true;await draw({status:"update_available",version:"4.1.0",latest_version:"4.2.0"});expect(done()).toBe(true);
 expect(dialog().textContent).not.toContain("Update");
 expect(dialog().querySelector(".agent-more .update-dot")).not.toBeNull();
 state.account={...state.account!,user_id:"next"};
 await draw({});expect(done()).toBe(false);
 expect(list).toHaveBeenLastCalledWith("next");
 expect(dialog().textContent).not.toContain("/fixture/one");
 node.local=false;await draw({});expect(done()).toBe(false);
 expect(dialog().querySelector(".working-folders")).toBeNull();
});

describe("697 desktop agent installs",()=>{
  afterEach(()=>vi.restoreAllMocks());
  const missing:AgentCapability={engine:"claude",managed:true,found:false,runnable:false,status:"not_installed"};
  const active:AgentCapability={...missing,progress:{action:"install",bytes:12,total:100}};
  const main=()=>host.querySelector(".node-detail-main")!;
  const add=()=>act(async()=>main().querySelector<HTMLButtonElement>(".node-add-agent")!.click());
  async function fixture(toolboxStatus?:DesktopBridge["toolboxStatus"]){
    const {previewSeed}=await import("../api/seed");
    const state=previewSeed(),node=state.nodes.find(n=>n.device_type==="desktop")!;
    bridge.desktop={isDesktop:true,toolboxStatus,runnerStatus:async()=>({node_id:"node-mac",running:true})} as DesktopBridge;
    return (row:AgentCapability|AgentCapability[],user="a",id="node-mac",online=true)=>act(async()=>root.render(
      <ToastProvider lang="en"><NodeView node={{...node,node_id:id,local:id==="node-mac",owned:true,online,agents:[],agent_probes:Array.isArray(row)?row:[row]}}
        state={{...state,account:{user_id:user,email:"",name:user}}} lang="en" mutate={async()=>true} openList={()=>{}}/></ToastProvider>
    ));
  }
  it("uses only the target catalog and never scans on entry, add or foreground",async()=>{
    const scan=vi.spyOn(api,"probeNodeAgents");
    const read=vi.fn().mockResolvedValueOnce([missing]).mockResolvedValue([{...missing,found:true,status:"needs_login"}]);
    const draw=await fixture(read);
    const time=vi.spyOn(performance,"now").mockReturnValue(100);
    await draw([missing,{...missing,engine:"cursor",managed:false,found:true}]);
    expect(main().textContent).not.toContain("Cursor");
    await add();
    const dialog=()=>document.querySelector("dialog")!;
    expect(dialog().textContent).toContain("Claude Code");
    expect(dialog().textContent).not.toMatch(/Cursor|Rescan|Not scanned|Not found/);
    expect(read).toHaveBeenCalledOnce();
    time.mockReturnValue(500);
    await act(async()=>{window.dispatchEvent(new Event("focus"));window.dispatchEvent(new Event("pageshow"));});
    expect(read).toHaveBeenCalledTimes(2);
    expect(main().textContent).toContain("Sign in");
    await draw([{...missing,engine:"agy"},{...missing,reason:"unsupported"}],"a","remote");
    await add();
    expect(dialog().textContent).toContain("Agy");
    expect(dialog().textContent).toContain("Rescan");
    expect(dialog().textContent).toContain("Unsupported");
    await draw([missing],"a","remote",false);
    expect(document.querySelector("dialog,.node-add-agent")).toBeNull();
    expect(read).toHaveBeenCalledTimes(2);
    expect(scan).not.toHaveBeenCalled();
  });
  it("does not overwrite newer progress with a late status or guess installation on failure",async()=>{
    let finish!:(rows:AgentCapability[])=>void;
    const read=vi.fn().mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;})).mockRejectedValue(Error("unavailable"));
    const draw=await fixture(read);
    await draw(missing);
    await draw(active);
    await act(async()=>finish([missing]));
    expect(main().textContent).toContain("12%");
    await draw(missing,"other");
    await add();
    expect(document.querySelector("dialog")?.textContent).toContain("unavailable");
    expect(document.querySelector("dialog .managed-cli")).toBeNull();
    await draw({...missing,status:"unavailable",reason:"checking"},"a","other");
    await add();
    expect(document.querySelector("dialog .managed-cli button")).toBeNull();
  });
  it("preserves live progress through temporary status failures and clears it only on confirmation",async()=>{
    const read=vi.fn().mockResolvedValueOnce([active]).mockRejectedValueOnce(Error("busy")).mockResolvedValue([missing]);
    const time=vi.spyOn(performance,"now").mockReturnValue(0);
    const draw=await fixture(read);
    await draw(missing);
    expect(main().textContent).toContain("12%");
    time.mockReturnValue(400);
    await act(async()=>window.dispatchEvent(new Event("focus")));
    expect(main().textContent).toContain("12%");
    time.mockReturnValue(800);
    await act(async()=>window.dispatchEvent(new Event("focus")));
    expect(main().querySelector(".managed-cli")).toBeNull();
  });
  it("closes immediately, accepts only one click, drops old callbacks on account and device changes",async()=>{
    const draw=await fixture();
    let reject!:(err:Error)=>void;
    const manage=vi.spyOn(api,"manageNodeCLI").mockImplementation(()=>new Promise((_,fail)=>{reject=fail;}));
    await draw(missing);
    expect(main().querySelector(".managed-cli")).toBeNull();
    expect(main().querySelector(".agent-help")).not.toBeNull();
    await add();
    const button=document.querySelector<HTMLButtonElement>("dialog .managed-cli button")!;
    await act(async()=>{button.click();button.click();});
    expect(manage).toHaveBeenCalledExactlyOnceWith("node-mac","claude","install");
    expect(document.querySelector("dialog")).toBeNull();
    expect(main().textContent).toContain("Requesting activation");
    expect(main().querySelector(".managed-cli")?.textContent).not.toContain("%");
    await draw(missing,"b");
    expect(main().querySelector(".managed-cli")).toBeNull();
    await act(async()=>reject(Error("old")));
    expect(document.querySelector(".toast")).toBeNull();
    await add();
    await act(async()=>document.querySelector<HTMLButtonElement>("dialog .managed-cli button")!.click());
    await draw(active,"b");
    expect(main().textContent).toContain("12%");
    await draw(missing,"b","other");
    expect(main().textContent).not.toContain("12%");
  });
  it("rechecks a coalesced retry once and waits for installation after all bytes arrive",async()=>{
    vi.useFakeTimers();
    const failed:AgentCapability={...missing,progress:{action:"install",error:"network"}};
    vi.spyOn(api,"manageNodeCLI").mockResolvedValue(undefined);
    const read=vi.fn().mockResolvedValueOnce([failed]).mockResolvedValue([active]);
    const draw=await fixture(read);
    try {
      await draw(failed);
      await add();
      expect(document.querySelector("dialog .managed-cli")?.textContent).not.toContain("Download failed");
      await act(async()=>document.querySelector<HTMLButtonElement>("dialog .managed-cli button")!.click());
      await draw({...failed});
      expect(main().querySelector(".managed-cli")?.textContent).toContain("Requesting");
      await act(async()=>vi.advanceTimersByTimeAsync(5000));
      expect(read).toHaveBeenCalledTimes(2);
      expect(main().querySelector(".managed-cli")?.textContent).toContain("12%");
      for(const total of [undefined,100]){
        await draw({...missing,progress:{action:"install",bytes:100,total}});
        expect(main().querySelector(".managed-cli")?.textContent).toContain("Enabling…");
        expect(main().querySelector(".managed-cli")?.textContent).not.toContain("%");
      }
      await draw({...missing,found:true,status:"needs_login"});
      expect(main().querySelector(".managed-cli")?.textContent).toContain("Sign in");
    }finally{vi.useRealTimers();}
  });
  it("checks a cached install on return, ignores dead progress, keeps installed offline and disabled agents",async()=>{
    const read=vi.fn().mockResolvedValueOnce([missing]).mockResolvedValue([active]);
    const draw=await fixture(read);
    await draw(active);
    expect(read).toHaveBeenCalledExactlyOnceWith("a","node-mac");
    expect(main().querySelector(".managed-cli")).toBeNull();
    await add();
    expect(document.querySelector("dialog .managed-cli button")?.textContent).toBe("Enable");
    await draw(active,"b");
    expect(main().textContent).toContain("12%");
    await add();
    expect(document.querySelector("dialog .managed-cli")).toBeNull();
    await draw(missing,"b");
    expect(main().querySelector(".managed-cli")).toBeNull();
    await draw({...missing,found:true,status:"needs_login"},"b","other",false);
    expect(main().querySelector(".managed-cli,.node-add-agent")).toBeNull();
    await draw({...missing,found:true,status:"ready",available:true,runnable:true},"b","other",false);
    expect(main().querySelector('.managed-cli [role="switch"]')).toBeNull();
  });
});
