// @vitest-environment jsdom
import { PaiStatus } from "./PaiPresence";
import { act, useEffect } from "react";
import { HostIssue, HostProfile } from "./HostProfile";
import { HostExtension } from "./HostExtensions";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import { HostSync } from "../api/hostSync";
import { api } from "../api";
import { AddDevice, EmptyDevices, deviceAvailability } from "./HostDevices";
import { NodeView } from "./NodeView";
import type { Node } from "../api/models";
import { previewSeed } from "../api/seed";
import type { DesktopBridge } from "../desktop";

const bridge = vi.hoisted(()=>({desktop:undefined as DesktopBridge | undefined}));
vi.mock("../desktop",()=>({get desktop(){return bridge.desktop;}}));
vi.mock("../api/mode", () => ({isPreviewMode:()=>false}));
vi.mock("./NodeActions",async original=>({
  ...await original<typeof import("./NodeActions")>(),
  TerminalSession:()=> <output data-login/>,
}));
vi.mock("../api/hostMode", () => ({
  hostExtensions: (sync: HostSync) => ({sync,registered:{
    "node.detail": ({nodeId,deviceType}:{nodeId:string;deviceType:string}) => deviceType==="cloud" && nodeId==="host-3" ? <span>Test details</span> : null,
  }}),
}));

let root: Root, sync: HostSync;
function publish(raw: unknown) {
  const batch = sync.begin();
  act(() => batch.publish(batch.decode(raw,false)));
}
const button = (text: string) => [...document.querySelectorAll("button")].find(b=>b.textContent?.includes(text));
const click = async (text: string) => act(async()=>button(text)!.click());

beforeEach(()=>{
  bridge.desktop = undefined;
  vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal = function(){this.open=true;};
  HTMLDialogElement.prototype.close = function(){this.open=false;};
  sync = new HostSync();
  sync.connection(true);
  vi.spyOn(api,"hosts","get").mockReturnValue(sync);
  root = createRoot(document.body.appendChild(document.createElement("div")));
});

const desk = http.complete.body.nodes[0];

it("keeps the origin and account read mounted without retaining live access",()=>{
  const read = vi.fn();
  function Account() {
    useEffect(()=>{ read(); },[]);
    return <output>Usage</output>;
  }
  const registered = {"account.extensions":Account,"node.list.banner":()=> <select/>};
  const id = "b".repeat(32);
  const page = (online:boolean, grant=true)=>publish({
    host_schema_version:1,cursor:"same",
    nodes:[{...desk,owned:true,online,host_ready:online,capabilities:{memory_read:true}}],
    bots:[{id,host_node_id:desk.node_id,host_epoch:1,host_online:online,online,chat:null,
      availability:online?"ready":"host_offline",effective_chat:null}],
    onboarding:{...http.complete.body.onboarding,first_bot_id:id,ready_host_node_ids:online?[desk.node_id]:[],
      extensions:{account_extensions:grant,"node.list.banner":true}},
  });
  page(false);
  act(()=>root.render(<>
    <PaiStatus info bot={{bot_id:id,host_node_id:desk.node_id}} lang="en"/>
    <HostProfile id={id} lang="en"/>
    <HostExtension slot="account.extensions" extensions={{sync,registered}} lang="en"/>
    <HostExtension slot="node.list.banner" extensions={{sync,registered}} lang="en"/>
  </>));
  const badge=()=>document.querySelector(".pai-offline"), account=document.querySelector("output");
  const computer=document.querySelector(".host-origin");
  expect(computer).not.toBeNull();
  expect(badge()?.textContent).toBe("Offline");
  expect(account).not.toBeNull();
  const stale=(online:boolean)=>{
    expect(sync.confirmed?.nodes.find(n=>n.node_id===desk.node_id)).toBeUndefined();
    expect(sync.lease(desk.node_id)).toBeUndefined();
    expect(document.querySelector("select")).not.toBeNull();
    expect(badge()?.textContent).toBe(online ? undefined : "Offline");
    expect(document.querySelector(".host-origin")).toBe(computer);
    expect(document.querySelector(".host-memory")).toBeNull();
    expect(document.querySelector("output")).toBe(account);
  };
  for(const online of [false,true]){
    page(online);
    for(const type of [null,null,null,"node.updated","profile.updated"]){
      if(type) act(()=>sync.event({type,resource_id:desk.node_id}));
      else {
        act(()=>sync.connection(false));
        stale(online);
        act(()=>sync.connection(true));
      }
      stale(online);
      page(online);
      const batch=sync.begin();
      act(()=>batch.publish(batch.decode({host_schema_version:1,cursor:"delta"},true)));
      expect(document.querySelector("select")).not.toBeNull();
      expect(sync.confirmed?.bots[0].host_online).toBe(online);
      expect(badge()?.textContent).toBe(online ? undefined : "Offline");
      expect(document.querySelector("output")).toBe(account);
      expect(read).toHaveBeenCalledTimes(1);
    }
  }
  page(true,false);
  expect(document.querySelector("output")).toBeNull();
  page(true);
  act(()=>sync.event({type:"node.deleted",resource_id:desk.node_id}));
  expect(document.querySelector(".host-origin")).toBeNull();
  expect(document.querySelector("output")).not.toBeNull();
  expect(badge()).toBeNull();
  page(true);
  act(()=>sync.reset());
  expect(sync.snapshot).toBeUndefined();
  expect(document.querySelector(".host-origin,output")).toBeNull();
  expect(badge()).toBeNull();
});
it.each(["zh","en"] as const)("keeps a missing model in details and the picker, not the chat header (%s)",async lang=>{
  const sample=http.complete.body;
  const bot={...sample.bots[0],online:false,chat_model:{engine:"codex",provider:"one",model:"retired"},effective_chat:null};
  const update=(availability:string)=>publish({...sample,nodes:[{...desk,model_catalog:[]}],bots:[{...bot,availability}]});
  update("model_unavailable");
  act(()=>root.render(<>
    <HostIssue id={bot.id} lang={lang}/>
    <PaiStatus bot={{bot_id:bot.id,host_node_id:desk.node_id}} lang={lang}/>
    <HostProfile id={bot.id} lang={lang}/>
  </>));
  expect(document.querySelector(".host-issue")).toBeNull();
  expect(document.querySelector(".sr-only")?.textContent).toBe(lang==="zh"?"暂不可用":"Unavailable");
  const unavailable=lang==="zh"?"不可用":"Unavailable";
  expect(button("retired")?.textContent).toContain(unavailable);
  await click("retired");
  expect(document.querySelector("dialog [role=status]")?.textContent).toContain(unavailable);
  expect(document.querySelector<HTMLButtonElement>("dialog .primary")?.disabled).toBe(true);
  update("agent_unavailable");
  expect(document.querySelector(".host-issue")?.textContent).toBe(lang==="zh"?"智能体不可用":"Agent unavailable");
});

it("keeps legacy chat settings editable when only effective model metadata arrives",async()=>{
  const bot={...http.complete.body.bots[0],effective_chat_model:{provider:"Studio",model:"Helper",inherited:true,inherited_from:"device"}};
  publish({...http.complete.body,bots:[bot]});
  act(()=>root.render(<HostProfile id={bot.id} lang="en"/>));
  expect(button("Chat agent")?.title).toBe("Helper");
  await click("Chat agent");
  expect(document.querySelector("select")).not.toBeNull();
});

function renderDevice(node: Partial<Node>, mutate = vi.fn(async()=>true), offline = false, userId?:string) {
  const state = previewSeed();
  if (userId) state.account!.user_id=userId;
  const view: Node = {node_id:desk.node_id,device_type:"desktop",type:"device",name:desk.name,owned:true,
    online:true,supports_agents:true,supports_terminal:false,agents:[{kind:"codex",name:"Codex",agent_id:"a",enabled:true}],
    agent_probes:[{engine:"codex",managed:true,status:"ready",runnable:true,available:true,found:true}],...node};
  return act(async()=>root.render(<NodeView node={view} state={{...state,offline,nodes:[view]}} lang="en" mutate={mutate} openList={()=>{}}/>));
}
const byLabel = (label:string) => document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
const openMenu = () => act(async()=>byLabel("More device actions")!.click());

it("mounts only a read-only managed node, with no old storage, catalog, CLI or write controls",async()=>{
  const fetcher = vi.fn();
  vi.stubGlobal("fetch",fetcher);
  const tools = vi.spyOn(api,"listDeviceTools");
  const sample = http.managed.body;
  const node = sample.nodes[0];
  publish({...sample,nodes:[{...node,owned:true,capabilities:{manage_cli:true,configure_agents:true}}],
    onboarding:{...sample.onboarding,extensions:{node_detail:true}}});
  await renderDevice({node_id:node.node_id,device_type:"cloud",type:"cloud",name:"",alias:"Studio",tools:[]});
  const text = () => document.body.textContent;
  expect(text()).toContain("Studio");
  expect(text()).not.toContain(node.agents[0].name);
  expect(text()?.match(/Test details/g)).toHaveLength(1);
  expect(document.querySelector(".storage-more,.folder-permissions-setting,.node-title-actions")).toBeNull();
  publish({...sample,nodes:[{...node,owned:true}]});
  expect(document.querySelectorAll(".agent-compact-row")).toHaveLength(node.agents.length);
  expect(text()).toContain(node.agents[0].name);
  expect(text()).not.toContain("Test details");
  publish({...sample,onboarding:{...sample.onboarding,extensions:{node_detail:true}}});
  expect(text()).toContain(node.agents[0].name);
  expect(text()).not.toContain("Test details");
  const other={...node,owned:true,node_id:"other"};
  publish({...sample,nodes:[other],onboarding:{...sample.onboarding,setup_host_node_id:"other",
    configured_host_node_ids:["other"],ready_host_node_ids:["other"],extensions:{node_detail:true}}});
  await renderDevice({node_id:"other",device_type:"cloud",type:"cloud"});
  expect(text()).toContain(node.agents[0].name);
  expect(text()).not.toContain("Test details");
  expect(text()).not.toMatch(/Codex|Personal Cloud Space|Default|Sign in/);
  expect(document.querySelector("button,select")).toBeNull();
  expect(fetcher).not.toHaveBeenCalled();
  expect(tools).not.toHaveBeenCalled();
  act(()=>sync.connection(false));
  expect(text()).not.toContain("Checking…");
  expect(text()).not.toContain("Test details");
  expect(text()).toContain(node.agents[0].name);
});

it("allows only confirmed physical capabilities and immediately closes the menu on revocation",async()=>{
  publish({...http.complete.body,onboarding:{...http.complete.body.onboarding,extensions:{node_detail:true}}});
  await renderDevice({supports_terminal:true,node_update:{self_update:true,compatibility:"compatible"},
    metrics:{disks:[{id:"first",name:"External",total_bytes:1000,used_bytes:100,free_bytes:900}]}});
  const meter=document.querySelector(".storage-meter");
  expect(meter?.textContent).toContain("External");
  await openMenu();
  expect(button("Open terminal")).toBeUndefined();
  expect(button("Send file")).toBeDefined();
  expect(button("Delete device")!.disabled).toBe(true);
  await click("Client update");
  expect(button("Check and update")!.disabled).toBe(false);
  act(()=>sync.event({type:"node.updated",resource_id:desk.node_id}));
  expect(document.querySelector(".storage-meter")).toBe(meter);
  expect(button("Check and update")!.disabled).toBe(false);
  for (const label of ["Manage agents","More device actions"]) {
    const trigger=byLabel(label)!;
    expect(trigger.disabled).toBe(false);
    await act(async()=>trigger.click());
    expect(document.querySelector(".manage-agents-modal, .node-menu")).toBeNull();
    expect(trigger.getAttribute("aria-expanded")).not.toBe("true");
  }
  publish({...http.complete.body,nodes:[{...desk,owned:undefined}]});
  expect(byLabel("More device actions")).toBeNull();
  expect(document.querySelector(".storage-meter")).toBeNull();
  expect(document.querySelector(".working-folders")).toBeNull();
  expect(document.querySelector('[role="switch"]')).toBeNull();
});

it("does not open a remote credential terminal or grant remote folders on a Server",async()=>{
  publish({...http.complete.body,nodes:[{...desk,device_type:"server",supports_terminal:true}]});
  await renderDevice({device_type:"server",supports_terminal:true,
    agent_probes:[{engine:"codex",managed:true,status:"needs_login",found:true,runnable:false}]});
  expect(document.body.textContent).toContain("Sign in on the device");
  expect(document.querySelector(".storage-more,.folder-permissions-setting,.node-title-actions [role=switch]")).toBeNull();
  expect(button("Add folders")).toBeUndefined();
  expect(document.querySelector(".managed-cli button")).toBeNull();
  await openMenu();
  await click("Client update");
  expect(button("Check and update")!.disabled).toBe(true);
  expect(document.body.textContent).toContain("Update manually");
});

it("uses the local authenticated toolbox to complete setup without enabling agents automatically",async()=>{
  const row = {engine:"codex",managed:true,status:"not_installed",found:false,runnable:false} as const;
  const toolboxStatus = vi.fn(async()=>[row]);
  const install = vi.spyOn(api,"manageNodeCLI").mockResolvedValue(undefined);
  const mutate = vi.fn(async()=>true);
  bridge.desktop={isDesktop:true,runnerStatus:async()=>({node_id:desk.node_id,running:true}),
    toolboxStatus} as unknown as DesktopBridge;
  const sample = http.attached.body;
  publish({...sample,nodes:[{...desk,...sample.nodes[0],agents:[],host_bot_ids:[],agent_probes:[row]}]});
  await renderDevice({local:true,agents:[],agent_probes:[row]},mutate);
  expect(toolboxStatus).toHaveBeenCalledWith(expect.any(String),desk.node_id);
  await act(async()=>byLabel("Enable agent")!.click());
  await click("Enable");
  expect(install).toHaveBeenCalledWith(desk.node_id,"codex","install");
  expect(mutate).not.toHaveBeenCalled();
  act(()=>sync.connection(false));
  expect(sync.confirmed).toBeUndefined();
});

it("updates ten download frames in place, even when every host revision changes",async()=>{
  vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([secret]);
  const login={engine:"codex",managed:true,status:"needs_login",found:true,runnable:false} as const;
  bridge.desktop={isDesktop:true,runnerStatus:async()=>({node_id:desk.node_id,running:true})} as DesktopBridge;
  const step=async(bytes:number)=>{
    const row={engine:"claude",managed:true,status:"not_installed",found:false,runnable:false,
      progress:{action:"install",bytes,total:20}} as const;
    const props={supports_terminal:true,agent_probes:[row,login]};
    publish({...http.complete.body,nodes:[{...desk,...props,host_revision:String(bytes)}]});
    await renderDevice({...props,local:true});
  };
  await step(0);
  await click("Sign in");
  const dialog=document.querySelector("dialog")!;
  const nodes=[".node-title-row",".managed-cli",".device-secret-row","dialog[open] [data-login]"].map(s=>document.querySelector(s)!);
  expect(nodes.every(Boolean)).toBe(true);
  for(let i=1;i<=10;i++){
    const before=sync.deviceDisplay;
    act(()=>sync.event({type:"node.updated",resource_id:desk.node_id}));
    expect(sync.deviceDisplay).toBe(before);
    expect(sync.confirmed?.nodes).toEqual([]);
    expect(document.querySelector(".node-detail-main[aria-busy=true]")).not.toBeNull();
    expect(button("Cancel")!.disabled).toBe(false);
    expect(byLabel("Add environment variable")!.disabled).toBe(false);
    expect(deviceAvailability(sync.deviceDisplay?.nodes[0],"zh")).not.toContain("确认中");
    expect(nodes.every(n=>n.isConnected)).toBe(true);
    await step(i);
    expect(document.querySelector(".node-detail-main[aria-busy=true]")).toBeNull();
    expect(nodes.every(n=>n.isConnected)).toBe(true);
    expect(dialog.open).toBe(true);
    expect(nodes[1].textContent).toContain(i*5+"%");
  }
  act(()=>sync.connection(false));
  expect(sync.deviceDisplay).toBe(sync.snapshot);
  expect(dialog.isConnected).toBe(true);
  expect(nodes.every(n=>n.isConnected)).toBe(true);
  expect(button("Cancel")!.disabled).toBe(false);
  act(()=>sync.connection(true));
  expect(sync.deviceDisplay).toBe(sync.snapshot);
  await step(11);
  expect(nodes.every(n=>n.isConnected)).toBe(true);
  publish({...http.complete.body,nodes:[{...desk,supports_terminal:false,agent_probes:[login]}]});
  expect(dialog.isConnected).toBe(false);
  act(()=>sync.event({type:"node.deleted",resource_id:desk.node_id}));
  expect(nodes.some(n=>n.isConnected)).toBe(false);
});

it("rejects an old scan after revocation and keeps partial capability grants independent",async()=>{
  publish(http.complete.body);
  let resolve!: (value: Node["agent_probes"])=>void;
  vi.spyOn(api,"probeNodeAgents").mockImplementation(()=>new Promise(done=>{resolve=value=>done(value??[]);}));
  await renderDevice({});
  await act(async()=>byLabel("Manage agents")!.click());
  await click("Rescan");
  act(()=>sync.event({type:"node.agent.updated",resource_id:"agent",payload:{node_id:desk.node_id}}));
  expect(button("Scanning…")!.disabled).toBe(true);
  publish({...http.complete.body,nodes:[{...desk,host_revision:"revoked",capabilities:{configure_agents:true}}]});
  await act(async()=>resolve([{engine:"claude",managed:true,status:"not_installed",found:false,runnable:false}]));
  expect(byLabel("Manage agents")).toBeNull();
  expect(document.querySelector(".working-folders")).toBeNull();
  expect(document.querySelector(".managed-cli")).toBeNull();
  expect(button("Enable")).toBeUndefined();
  expect(document.body.textContent).not.toContain("Claude");
  await act(async()=>byLabel("Codex · More")!.click());
  expect(document.querySelector(".agent-menu")?.textContent).toBe("Disable");
  await click("Disable");
  const mutate=vi.fn(async()=>true);
  await renderDevice({agents:[{kind:"codex",agent_id:"a",enabled:false}]},mutate);
  await act(async()=>byLabel("Codex · More")!.click());
  expect(document.querySelector(".agent-menu")?.textContent).toBe("Enable");
  await click("Enable");
  expect(mutate).toHaveBeenCalledWith({type:"node.agent.enable",node_id:desk.node_id,engine:"codex",enabled:true});
});
afterEach(()=>{
  act(()=>root.unmount());
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("keeps authoritative offline, disabled, attached and unavailable states distinct from disconnection",()=>{
  for(const [sample,label] of [[http.offline,"Offline"],[http.disabled,"All agents disabled"],
    [http.attached,"Set up an agent"],[http.zero_agents,"Agent not ready"],[http.managed,"Online"]] as const){
    publish(sample.body);
    expect(deviceAvailability(sync.confirmed?.nodes[0],"en")).toBe(label);
  }
  sync.connection(false);
  expect(deviceAvailability(sync.confirmed?.nodes[0],"en")).toBe("Checking…");
});

it("distinguishes unknown devices from a confirmed empty projection",()=>{
  const add=vi.fn();
  act(()=>root.render(<AddDevice.Provider value={add}><EmptyDevices lang="en"/></AddDevice.Provider>));
  const scene=()=>document.querySelector('[data-scene="crossing"]');
  expect(scene()?.textContent).toContain("Devices unavailable");
  expect(scene()?.textContent).not.toContain("No devices yet");
  publish(http.zero.body);
  expect(scene()?.textContent).toContain("Add device");
  scene()!.querySelector("button")!.click();
  expect(add).toHaveBeenCalledOnce();
  publish({...http.zero.body,nodes:[{node_id:"browser-test",device_type:"browser",online:true,owned:true,ephemeral:true}]});
  expect(scene()).not.toBeNull();
  publish({...http.complete.body,nodes:[{...desk,ephemeral:true}]});
  expect(scene()).not.toBeNull();
  publish({...http.complete.body,nodes:[{...desk,owned:false}]});
  expect(scene()).not.toBeNull();
  publish(http.complete.body);
  expect(scene()).toBeNull();
  publish(http.offline.body);
  expect(scene()).toBeNull();
  publish(http.attached.body);
  expect(scene()).toBeNull();
});

const secret = {name:"MY_API_KEY",description:"Sample",updated_at:"2026-01-01T10:00:00Z"};
const editorValue = () => document.querySelector<HTMLInputElement>("dialog input[type=password]")!;
async function enter(field:HTMLInputElement,value:string) {
  await act(async()=>{
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(field,value);
    field.dispatchEvent(new Event("input",{bubbles:true}));
  });
}

it("distinguishes an offline shell, initial check, revoked access and one offline computer",async()=>{
  const list=vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([]);
  await renderDevice({},undefined,true);
  expect(document.querySelector(".device-notice")?.textContent).toContain("Connection lost");
  expect(document.querySelector(".section, .device-secrets")).toBeNull();
  await renderDevice({});
  expect(document.body.textContent).toContain("Checking…");
  expect(document.body.textContent).not.toMatch(/permission|offline/i);
  const server={...http.offline.body.nodes[0],owned:true};
  publish({...http.offline.body,nodes:[server]});
  await renderDevice({node_id:server.node_id,device_type:"server",online:false});
  expect(document.body.textContent?.match(/offline/gi)).toHaveLength(1);
  expect(document.querySelector(".device-secrets,.device-disks")).toBeNull();
  act(()=>sync.revoke());
  expect(document.body.textContent).toContain("don’t have access");
  expect(document.body.textContent).not.toMatch(/Checking|offline|Reconnecting/);
  expect(list).not.toHaveBeenCalled();
});

it("keeps the same computer readable through a stream interruption and drops stale permissions",async()=>{
  const list=vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([secret]);
  const computer={metrics:{disks:[{id:"a",name:"Media",total_bytes:100,used_bytes:50,free_bytes:50}]}};
  publish(http.complete.body);
  await renderDevice(computer);
  const meter=document.querySelector(".storage-meter");
  await click("Update");
  const input=editorValue();
  await enter(input,"invalid-"+crypto.randomUUID());
  act(()=>sync.connection(false,true));
  expect(editorValue()).toBe(input);
  expect(document.querySelector(".node-detail-main[inert],.device-notice")).toBeNull();
  expect(document.querySelector(".storage-meter")).toBe(meter);
  expect(button("Update")?.disabled).toBe(false);
  const write=vi.spyOn(api.nodeSecrets!,"put");
  await click("Confirm update");
  expect(write).not.toHaveBeenCalled();
  act(()=>sync.connection(true));
  publish(http.complete.body);
  expect(document.querySelector(".device-notice")).toBeNull();
  expect(document.querySelector(".storage-meter")).toBe(meter);
  expect(button("Update")?.disabled).toBe(false);
  const online=vi.spyOn(navigator,"onLine","get").mockReturnValue(false);
  act(()=>{window.dispatchEvent(new Event("offline"));});
  expect(document.querySelector(".device-notice")?.textContent).toContain("Network offline");
  expect(document.querySelector("button,.device-secrets")).toBeNull();
  online.mockRestore();
  await renderDevice(computer,undefined,true);
  expect(document.body.textContent).toContain("Media");
  expect(document.body.textContent).not.toMatch(/Checking|Device online|MY_API_KEY/);
  expect(document.querySelector("button,.device-secrets")).toBeNull();
  act(()=>sync.reset());
  expect(document.body.textContent).not.toContain("Media");
  expect(list).toHaveBeenCalledOnce();
});

it("does not cover a local permission error during stream recovery",async()=>{
  const {SecretError}=await import("../api/nodeSecrets");
  vi.spyOn(api.nodeSecrets!,"list").mockRejectedValue(new SecretError("denied"));
  publish(http.complete.body);
  await renderDevice({});
  act(()=>sync.connection(false,true));
  expect(document.body.textContent).toContain("permission");
  expect(document.body.textContent).not.toContain("Connection lost");
  await renderDevice({},undefined,true);
  expect(document.body.textContent).toContain("permission");
});

it("drops the add action and draft when another account opens the same device",async()=>{
  const {SecretError}=await import("../api/nodeSecrets");
  vi.spyOn(api.nodeSecrets!,"list").mockResolvedValueOnce([]).mockRejectedValueOnce(new SecretError("denied"));
  publish(http.complete.body);
  await renderDevice({});
  const add=byLabel("Add environment variable")!;
  expect(add.textContent).toBe("");
  expect(add.querySelector("svg")).not.toBeNull();
  await act(async()=>add.click());
  const input=editorValue();
  await enter(input,"invalid-"+crypto.randomUUID());
  await renderDevice({},undefined,false,"other-owner");
  expect(!input.value && !editorValue()).toBe(true);
  expect(byLabel("Add environment variable")).toBeNull();
  expect(document.querySelector(".device-secrets [role=status]")?.textContent).toContain("permission");
});

it("uses a labeled plus in a confirmed empty managed space",async()=>{
  const page=http.managed.body;
  const node={...page.nodes[0],owned:true,managed_models:true};
  const send=(node_detail=true)=>publish({...page,nodes:[node],onboarding:{...page.onboarding,extensions:{node_detail}}});
  const add=()=>byLabel("Add environment variable");
  let finish!:(rows:[])=>void;
  vi.spyOn(api.nodeSecrets!,"list").mockImplementationOnce(()=>new Promise(done=>{finish=done;}))
    .mockRejectedValueOnce(new Error());
  send();
  const cloud={node_id:node.node_id,device_type:"cloud",type:"cloud"} as const;
  await renderDevice(cloud);
  expect(document.querySelector(".device-secrets [role=status]")?.textContent).toMatch(/Loading/);
  expect(add()).toBeNull();
  await act(async()=>finish([]));
  expect(add()?.textContent).toBe("");
  expect(document.querySelector(".device-secrets .section-empty")).toBeNull();
  act(()=>sync.event({type:"node.updated",resource_id:node.node_id}));
  expect(add()?.textContent).toBe("");
  act(()=>add()?.click());
  expect(editorValue()).toBeNull();
  send();
  expect(add()?.textContent).toBe("");
  act(()=>sync.connection(false,true));
  expect(add()?.disabled).toBe(false);
  expect(add()?.textContent).toBe("");
  act(()=>add()?.click());
  expect(editorValue()).toBeNull();
  act(()=>sync.connection(true));
  send();
  send(false);
  expect(add()).toBeNull();
  send();
  await renderDevice(cloud);
  expect(document.querySelector(".device-secrets [role=status]")?.textContent).toMatch(/Couldn’t load/);
  expect(add()).toBeNull();
});

it("keeps an initial metadata read alive on pagehide but clears an open editor",async()=>{
  let release!:(rows:(typeof secret)[])=>void;
  const list=vi.spyOn(api.nodeSecrets!,"list").mockImplementationOnce(()=>new Promise(done=>{release=done;}));
  publish(http.complete.body);
  await renderDevice({});
  act(()=>{ window.dispatchEvent(new Event("pagehide")); });
  await act(async()=>release([secret]));
  expect(list).toHaveBeenCalledOnce();
  expect(document.querySelector(".device-secret-row")?.textContent).toContain(secret.name);
  await click("Update");
  const input=editorValue();
  await enter(input,"invalid-"+crypto.randomUUID());
  act(()=>{ window.dispatchEvent(new Event("pagehide")); });
  expect(!input.value && !editorValue()).toBe(true);
});

it("keeps device secrets stable over lease gaps and retires the editor on actual revocation",async()=>{
  const list=vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([secret]);
  const snapshot=http.complete.body;
  publish(snapshot);
  await renderDevice({});
  const row=document.querySelector(".device-secret-row");
  expect(row?.textContent).toContain(secret.name);
  for(let i=0;i<3;i++){
    act(()=>sync.connection(false));
    expect(button("Update")!.disabled).toBe(false);
    await click("Update");
    expect(document.querySelector("dialog")).toBeNull();
    act(()=>sync.connection(true));
    expect(button("Update")!.disabled).toBe(false);
    publish(snapshot);
    expect(document.querySelector(".device-secret-row")).toBe(row);
    expect(button("Update")!.disabled).toBe(false);
  }
  expect(list).toHaveBeenCalledOnce();
  await click("Update");
  const input=editorValue();
  await enter(input,"invalid-"+crypto.randomUUID());
  act(()=>sync.event({type:"node.updated",resource_id:desk.node_id}));
  expect(button("Update")!.disabled).toBe(false);
  expect(editorValue()===input && !input.disabled).toBe(true);
  expect(button("Confirm update")!.disabled).toBe(false);
  publish({...snapshot,nodes:[{...desk,owned:false}]});
  expect(!input.value && !editorValue()).toBe(true);
  expect(document.querySelector(".device-secrets")?.textContent).toContain("permission");
  expect(document.querySelector(".device-secret-row")).toBeNull();
  expect(list).toHaveBeenCalledOnce();
});

it("keeps physical model rows and an open editor during sibling refresh but drops them on deletion",async()=>{
  const page={...http.complete.body,nodes:[{...desk,owned:true,model_catalog:[]}]};
  publish(page);
  await renderDevice({});
  const row=button("Default chat")!;
  await click("Default chat");
  const editor=document.querySelector("dialog")!;
  act(()=>sync.event({type:"node.updated",resource_id:"sibling"}));
  expect(sync.confirmed?.nodes[0]).toBe(sync.snapshot?.nodes[0]);
  expect(editor.isConnected && row.isConnected).toBe(true);
  publish(page);
  expect(editor.isConnected && row.isConnected).toBe(true);
  act(()=>sync.event({type:"node.deleted",resource_id:desk.node_id}));
  expect(editor.isConnected || row.isConnected).toBe(false);
});

it("keeps managed secrets mounted across grant gaps but drops them on node.detail revocation",async()=>{
  const list=vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([secret]);
  const page=http.managed.body;
  const node={...page.nodes[0],owned:true,managed_models:true};
  const send=(node_detail:boolean)=>publish({...page,nodes:[node],onboarding:{...page.onboarding,extensions:{node_detail}}});
  send(true);
  await renderDevice({node_id:node.node_id,device_type:"cloud",type:"cloud"});
  const row=document.querySelector(".device-secret-row");
  expect(row?.textContent).toContain(secret.name);
  expect(document.querySelector(".device-secrets")?.textContent).not.toContain("never stored in the cloud");
  const details = [...document.querySelectorAll("span")].find(s=>s.textContent==="Test details")!;
  act(()=>sync.event({type:"node.updated",resource_id:"sibling"}));
  expect(document.body.textContent).not.toContain("Checking…");
  expect(details.isConnected).toBe(true);
  send(true);
  expect(details.isConnected).toBe(true);
  act(()=>sync.connection(false));
  expect(document.querySelector(".device-secret-row")).toBe(row);
  expect(byLabel("Add environment variable")?.disabled).toBe(false);
  act(()=>sync.connection(true));
  send(true);
  expect(list).toHaveBeenCalledOnce();
  expect(byLabel("Add environment variable")?.disabled).toBe(false);
  send(false);
  expect(document.querySelector(".device-secrets")).toBeNull();
});

it("prevents silent overwrite after another client adds the variable during editing",async()=>{
  vi.spyOn(api.nodeSecrets!,"list").mockResolvedValue([]);
  const {SecretError}=await import("../api/nodeSecrets");
  const client=api.nodeSecrets!;
  const original=client.put;
  let conditional=false;
  client.put=async (...args)=>{conditional=args[5]===true;throw new SecretError("duplicate");};
  publish(http.complete.body);
  await renderDevice({});
  await act(async()=>byLabel("Add environment variable")!.click());
  await enter(document.querySelector<HTMLInputElement>('[placeholder="MY_API_KEY"]')!,secret.name);
  await enter(editorValue(),"invalid-"+crypto.randomUUID());
  try { await click("Confirm addition"); } finally { client.put=original; }
  expect(conditional).toBe(true);
  expect(document.querySelector(".device-secret-dialog [role=alert]")?.textContent).toContain("variable name already exists");
  expect(!!editorValue()?.value).toBe(true);
});

it("cancels a late device secrets read across a same-user login and node deletion",async()=>{
  let release!:(rows:(typeof secret)[])=>void;
  const list=vi.spyOn(api.nodeSecrets!,"list").mockImplementationOnce(()=>new Promise(done=>{release=done;}))
    .mockResolvedValue([{...secret,name:"NEW"}]);
  publish(http.complete.body);
  await renderDevice({});
  const first=list.mock.calls[0][1];
  act(()=>sync.reset());
  expect(first.aborted).toBe(true);
  sync=new HostSync();
  sync.connection(true);
  vi.spyOn(api,"hosts","get").mockReturnValue(sync);
  publish(http.complete.body);
  await renderDevice({});
  await act(async()=>release([secret]));
  expect(document.querySelector(".device-secret-row strong")?.textContent).toBe("NEW");
  act(()=>sync.event({type:"node.deleted",resource_id:desk.node_id}));
  expect(document.querySelector(".device-secret-row")).toBeNull();
});

it("keeps the last list without replaying an interrupted write or rereading on reconnect",async()=>{
  const previous=api.nodeSecrets!;
  let release!:(row:typeof secret)=>void;
  let reads=0, writes=0;
  api.nodeSecrets={
    ...previous,
    list:async ()=>{ reads++; return [secret]; },
    put:async ()=>{ writes++; return new Promise(done=>{release=done;}); },
  };
  try {
    publish(http.complete.body);
    await renderDevice({});
    const row=document.querySelector(".device-secret-row");
    await click("Update");
    await enter(editorValue(),"invalid-"+crypto.randomUUID());
    await click("Confirm update");
    act(()=>sync.connection(false));
    expect(document.querySelector(".device-secret-row")).toBe(row);
    expect(button("Update")!.disabled).toBe(false);
    act(()=>sync.connection(true));
    publish(http.complete.body);
    await act(async()=>release({...secret,description:"late"}));
    expect(row?.textContent).toContain(secret.description);
    expect(document.querySelector(".device-secrets")?.textContent).toContain("unconfirmed");
    expect([reads,writes]).toEqual([1,1]);
  } finally { api.nodeSecrets=previous; }
});

it("drops a late write when the selected computer changes",async()=>{
  const previous=api.nodeSecrets!;
  let release!:(row:typeof secret)=>void;
  let signal:AbortSignal|undefined;
  api.nodeSecrets={
    ...previous,
    list:async id=>id===desk.node_id ? [secret] : [],
    put:async (_id,_name,_value,_description,cancel)=>{
      signal=cancel;
      return new Promise(done=>{release=done;});
    },
  };
  try {
    const second={...desk,node_id:"other",host_configured:false,host_ready:false,host_bot_ids:[]};
    publish({...http.complete.body,nodes:[desk,second]});
    await renderDevice({});
    await click("Update");
    const input=editorValue();
    await enter(input,"invalid-"+crypto.randomUUID());
    await click("Confirm update");
    expect(!input.value).toBe(true);
    await renderDevice({node_id:second.node_id});
    expect(signal?.aborted).toBe(true);
    await act(async()=>release(secret));
    expect(document.querySelector(".device-secret-row, .device-secret-dialog")).toBeNull();
    expect(byLabel("Add environment variable")?.textContent).toBe("");
  } finally { api.nodeSecrets=previous; }
});
