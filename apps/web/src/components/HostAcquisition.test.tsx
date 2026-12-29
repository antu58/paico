// @vitest-environment jsdom
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import vectors from "../../../../packages/protocol/testdata/host-v1/http.json";
import {api} from "../api";
import * as registry from "../api/hostMode";
import {HostSync} from "../api/hostSync";
import {decodeHosts,type HostSnapshot} from "../api/hostSnapshot";
import {previewSeed} from "../api/seed";
import {HostRoute} from "./HostRoute";
import {HostExtension} from "./HostExtensions";

const bridge=vi.hoisted(()=>({desktop:undefined as {claimSetupHint:ReturnType<typeof vi.fn>}|undefined}));
vi.mock("../desktop",()=>({get desktop(){return bridge.desktop;}}));
const desk=decodeHosts(vectors.complete.body).nodes[0];
const other={...desk,node_id:"other",name:"Other"};
const openDevice=vi.fn(),requestDevices=vi.fn(),create=vi.fn(),chat=vi.fn();
let sync:HostSync,root:Root,view:HTMLDivElement,navigation:object;
let callback:(id:string)=>void;
function publish(value:HostSnapshot){
  act(()=>sync.begin().publish(value));
}
function complete() {
  const base=decodeHosts(vectors.complete.body);
  base.nodes.push(other);
  base.onboarding.extensions["node.list.banner"]=true;
  base.onboarding.ready_host_node_ids.push(other.node_id);
  base.onboarding.configured_host_node_ids.push(other.node_id);
  return base;
}
function draw(first=false,flag?:boolean,connected=true) {
  const state=previewSeed();
  state.bots=first ? [] : [{...state.bots[0],bot_id:vectors.bot.body.id}];
  state.sessions=[];
  state.nodes=[desk,other].map(n=>({...state.nodes[0],node_id:n.node_id,device_type:"desktop",type:"device",owned:true,local:n===desk}));
  act(()=>root.render(<HostRoute state={{...state,show_onboarding_guide:flag}} lang="en" mutate={vi.fn()} refresh={vi.fn()}
    created={chat} connected={connected} canPresent openDevice={openDevice} navigation={navigation} requestDevices={requestDevices}>
    <HostExtension slot="node.list.banner" extensions={registry.hostExtensions(sync)} lang="en"/>
  </HostRoute>));
}
beforeEach(()=>{
  vi.useFakeTimers();
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  view=document.body.appendChild(document.createElement("div"));
  root=createRoot(view);
  navigation={};
  sync=new HostSync();
  sync.connection(true);
  vi.spyOn(api,"hosts","get").mockImplementation(()=>sync);
  vi.spyOn(api.hostCommands!,"dismissGuide").mockResolvedValue(undefined);
  vi.spyOn(api.hostCommands!,"create").mockImplementation(create);
  const Entry=({onHostAcquired}:{onHostAcquired:(id:string)=>void})=>{
    callback=onHostAcquired;
    return <span>Test option</span>;
  };
  vi.spyOn(registry,"hostExtensions").mockImplementation(sync=>({sync,registered:{
    "host.acquire":Entry,"node.list.banner":Entry,
  }}));
});
afterEach(()=>{
  act(()=>root.unmount());
  bridge.desktop=undefined;
  view.remove();
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it.each([true,false])("keeps local setup independent of Web dismissal, other devices and existing Pais (empty=%s)",async empty=>{
  const claimSetupHint=vi.fn().mockResolvedValue(true);
  bridge.desktop={claimSetupHint};
  const state=complete();
  state.nodes[0]={...desk,host_ready:false,agents:[],agent_probes:[]};
  publish(state);
  await act(async()=>draw(empty,false));
  const dialog=document.querySelector("dialog")!;
  expect(dialog?.textContent).toContain("Run Pai on this computer");
  expect(claimSetupHint.mock.calls).toEqual([[previewSeed().account!.user_id,"check"]]);
  draw(empty,true);
  if(!empty)draw(empty,false);
  expect(document.querySelector("dialog")).toBe(dialog);
  await act(async()=>dialog.querySelector<HTMLButtonElement>(".ghost")!.click());
  expect(claimSetupHint).toHaveBeenCalledTimes(2);
  expect(claimSetupHint).toHaveBeenLastCalledWith(previewSeed().account!.user_id);
  expect(api.hostCommands!.dismissGuide).not.toHaveBeenCalled();
  expect(document.querySelector("dialog")).toBeNull();
});

it("records automatic local setup without interrupting an account that already has Pais",async()=>{
  const claimSetupHint=vi.fn().mockResolvedValue(true);
  bridge.desktop={claimSetupHint};
  publish(complete());
  await act(async()=>draw(false,false));
  expect(document.querySelector("dialog")).toBeNull();
  expect(claimSetupHint).toHaveBeenLastCalledWith(previewSeed().account!.user_id);
  expect(api.hostCommands!.dismissGuide).not.toHaveBeenCalled();
});

it("completes local setup with a ready agent and dismisses only the shared Pai invitation remotely",async()=>{
  const claimSetupHint=vi.fn().mockResolvedValue(true);
  bridge.desktop={claimSetupHint};
  const state=complete();
  state.nodes=[{...desk,host_ready:false}];
  publish(state);
  await act(async()=>draw(true,true));
  expect(document.body.textContent).toContain("Run Pai on this computer");
  const agent={...desk.agents[0],engine:"claude"};
  publish({...state,nodes:[{...desk,agents:[agent],agent_probes:[{...desk.agent_probes[0],engine:"claude"}]}]});
  expect(document.body.textContent).toContain("Create your first Pai?");
  expect(claimSetupHint).toHaveBeenLastCalledWith(previewSeed().account!.user_id);
  expect(api.hostCommands!.dismissGuide).not.toHaveBeenCalled();
  act(()=>document.querySelector<HTMLButtonElement>("dialog .ghost")!.click());
  expect(api.hostCommands!.dismissGuide).toHaveBeenCalledOnce();
});

it("does not re-open skipped local setup on a new login before any device is ready",async()=>{
  bridge.desktop={claimSetupHint:vi.fn().mockResolvedValue(false)};
  publish(decodeHosts(vectors.zero.body));
  await act(async()=>draw(true,true));
  expect(document.querySelector("dialog")).toBeNull();
  publish(complete());
  expect(document.body.textContent).toContain("Create your first Pai?");
});

it("returns to the empty workspace with a single dismissible invitation after acquisition",()=>{
  const zero=decodeHosts(vectors.zero.body);
  zero.onboarding.extensions.host_acquisition=true;
  publish(zero);
  draw(true,true);
  const fromGuide=callback;
  act(()=>fromGuide("other"));
  const first=complete();
  first.bots=[];
  first.onboarding={...first.onboarding,stage:"first_pai_required",first_bot_id:null,first_session_id:null,can_create_first:true};
  publish(first);
  expect(view.querySelector("input")).toBeNull();
  expect(document.querySelector("dialog")!.textContent).toContain("Create your first Pai?");
  act(()=>document.querySelector<HTMLButtonElement>("dialog .ghost")!.click());
  act(()=>sync.connection(false));
  act(()=>sync.connection(true));
  publish({...first});
  expect(document.querySelector("dialog")).toBeNull();
  expect(requestDevices).toHaveBeenCalledOnce();
  expect(create).not.toHaveBeenCalled();
  expect(openDevice).not.toHaveBeenCalled();
  expect(chat).not.toHaveBeenCalled();
});

it("waits for the exact target on later SSE and allows only read-only retry",()=>{
  publish(complete());draw();
  const done=callback;
  act(()=>{done("");done("browser-1");done(" /other");done("other/");});
  expect(requestDevices).not.toHaveBeenCalled();
  act(()=>{done("other");done("other");});
  publish({...sync.confirmed!,cursor:"unrelated"});
  expect(openDevice).not.toHaveBeenCalled();
  publish(decodeHosts(vectors.complete.body));
  expect(openDevice).not.toHaveBeenCalled();
  expect(requestDevices).toHaveBeenCalledOnce();
  expect(view.querySelector(".acquired-refresh")).toBeNull();
  publish(complete());publish(complete());
  expect(openDevice.mock.calls).toEqual([["other"]]);
  expect(create).not.toHaveBeenCalled();
});

it("discards a callback when the originating route is gone before the response",()=>{
  publish(complete());draw();
  const late=callback;
  navigation={};draw();
  act(()=>late("other"));
  publish(complete());
  expect(requestDevices).not.toHaveBeenCalled();
  expect(openDevice).not.toHaveBeenCalled();
});

it.each(["user navigation","new login","revoked ownership","detached","deadline","expired callback"])("does not redirect after %s",reason=>{
  publish(complete());draw();
  const done=callback;
  if(reason!=="expired callback")act(()=>done("other"));
  if(reason==="user navigation"){navigation={};draw();}
  if(reason==="new login"){sync=new HostSync();sync.connection(true);draw();}
  if(reason==="deadline")act(()=>vi.advanceTimersByTime(30_001));
  if(reason==="expired callback"){
    publish(decodeHosts(vectors.complete.body));
    act(()=>{vi.advanceTimersByTime(30_001);done("other");});
    expect(requestDevices).not.toHaveBeenCalled();
  }
  if(reason==="revoked ownership" || reason==="detached"){
    const closed=complete();
    closed.nodes[1]={...other,owned:reason!=="revoked ownership",host_attached:reason!=="detached"};
    publish(closed);
  }
  publish(complete());
  act(()=>done("other"));
  publish(complete());
  expect(openDevice).not.toHaveBeenCalled();
  expect(create).not.toHaveBeenCalled();
  expect(requestDevices.mock.calls.length).toBe(reason==="expired callback"?0:1);
});

it.each([false,undefined,"true" as unknown as boolean])("never opens for an empty workspace without explicit true (%s)",flag=>{
  publish(decodeHosts(vectors.zero.body));
  draw(true,flag);
  expect(document.querySelector("dialog")).toBeNull();
  if(flag===false)draw(true,true);
  expect(document.querySelector("dialog")).toBeNull();
});

it("ignores late acquisition callbacks and stale true after an explicit dismissal",()=>{
  const zero=decodeHosts(vectors.zero.body);
  zero.onboarding.extensions.host_acquisition=true;
  publish(zero);draw(true,true);
  const late=callback;
  act(()=>document.querySelector<HTMLButtonElement>("dialog .ghost")!.click());
  act(()=>late("other"));
  draw(true,true);
  expect(requestDevices).not.toHaveBeenCalled();
  expect(api.hostCommands!.dismissGuide).toHaveBeenCalledOnce();
  expect(document.querySelector("dialog")).toBeNull();
});

it("keeps the tutorial on gaps, follows a confirmed device, and closes an untouched form on remote dismissal",()=>{
  publish(decodeHosts(vectors.zero.body));draw(true,true);
  const dialog=document.querySelector("dialog");
  act(()=>sync.connection(false));
  draw(true);
  expect(document.querySelector("dialog")).toBe(dialog);
  act(()=>sync.connection(true));
  publish(decodeHosts({...vectors.first.body,nodes:[{...vectors.node.body,host_bot_ids:[]}]}));
  expect(document.querySelector("dialog .primary")?.textContent).toBe("New Pai");
  expect(document.querySelector("input")).toBeNull();
  act(()=>document.querySelector<HTMLButtonElement>("dialog .primary")!.click());
  expect(document.querySelector(".pai-create input")).not.toBeNull();
  act(()=>document.querySelector<HTMLButtonElement>(".member-avatar-button")!.click());
  const frame=document.querySelector<HTMLIFrameElement>(".pai-avatar-modal iframe")!;
  const post=vi.spyOn(frame.contentWindow!,"postMessage");
  act(()=>frame.dispatchEvent(new Event("load")));
  expect(post).toHaveBeenCalledWith(expect.objectContaining({ella:false,avatar:expect.not.stringMatching(/mascot:ella/)}),"*");
  draw(true,false);draw(true,true);
  expect(document.querySelector("dialog")).toBeNull();
  expect(api.hostCommands!.dismissGuide).not.toHaveBeenCalled();
  expect(chat).not.toHaveBeenCalled();
});

it("reconciles a failed dismissal on the next connection, never on ordinary host events",async()=>{
  publish(decodeHosts(vectors.zero.body));draw(true,true);
  const save=vi.mocked(api.hostCommands!.dismissGuide).mockRejectedValueOnce(Error("offline"));
  await act(async()=>document.querySelector<HTMLButtonElement>("dialog .ghost")!.click());
  publish(decodeHosts(vectors.zero.body));draw(true,true);
  expect(save).toHaveBeenCalledOnce();
  draw(true,true,false);draw(true,true);
  expect(save).toHaveBeenCalledTimes(2);
  draw(true,true,false);draw(true,true);
  expect(save).toHaveBeenCalledTimes(2);
  expect(document.querySelector("dialog")).toBeNull();
});
