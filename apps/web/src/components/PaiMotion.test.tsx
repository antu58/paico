// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { readFileSync } from "node:fs";
import { afterEach, expect, it, vi } from "vitest";
import { emptySession } from "../api/sessions";
import type { Session, Workspace } from "../api/models";
import type { LiveChat } from "../api/chatStreams";
import { previewSeed } from "../api/seed";
import { PaiMotion } from "./PaiMotion";
import { createRenderer } from "./jelly/renderer";
import { createModel } from "./jelly/model";
import { photoView, transform } from "./jelly/matrix";

vi.mock("./jelly/renderer",()=>({createRenderer:vi.fn()}));
afterEach(()=>{delete document.documentElement.dataset.modalOpen;vi.restoreAllMocks();vi.useRealTimers();vi.unstubAllGlobals();});

async function mount(run:(h:ReturnType<typeof fixture>)=>Promise<void>) {
  const h=fixture();
  try { await run(h); } finally { await act(async()=>h.root.unmount()); }
}

function fixture(){
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const cores=vi.spyOn(navigator,"hardwareConcurrency","get").mockReturnValue(8);
  const media=new EventTarget();
  vi.stubGlobal("matchMedia",()=>media);
  vi.stubGlobal("WebGLRenderingContext",class {});
  const draws=vi.fn(),dispose=vi.fn(),renderer=vi.mocked(createRenderer);
  renderer.mockReset().mockReturnValue({draw:draws,dispose});
  const host=document.createElement("div"),root=createRoot(host);
  const seed=previewSeed();
  const bot={...seed.bots[0],kind:"secretary" as const,avatar:"mascot:ella"};
  const state={...seed,account:{...seed.account!,user_id:"owner"},workers:[],collaborations:[],schedules:[]};
  const main=emptySession("m",bot.bot_id), topic={...main,session_id:"t",active_turn_id:"turn"};
  const runtime={running:true,active_turn:false,running_workers:0,active_collaborations:0,pending_receipts:0,queued_messages:0};
  const work={...main,session_id:"w",runtime_activity:{...runtime,active_collaborations:1}};
  const streams=new Map<string,LiveChat>();
  const show=(sessions:Session[]=[main],avatar=bot.avatar,changes:Partial<Workspace>={},offline=false)=>act(async()=>root.render(
    <PaiMotion bot={{...bot,avatar}} state={{...state,...changes}} sessions={sessions} streams={streams} offline={offline}/>));
  const image=()=>host.querySelector<HTMLCanvasElement>(".pai-motion canvas");
  const clip=()=>image()?.dataset.motion;
  const advance=(ms:number)=>act(async()=>{await vi.advanceTimersByTimeAsync(ms);});
  return {root,host,bot,main,topic,work,show,image,clip,advance,cores,media,seed,streams,renderer,dispose,draws,runtime};
}

it("keeps device-only sessions still and ends pondering at the first body, including stream replacement",()=>mount(async h=>{
  const {seed,bot,topic,show,clip,streams,runtime}=h;
  const job={...seed.workers[0],bot_id:bot.bot_id,session_id:"w",status:"running" as const};
  await show([{...h.main,background_running:true,runtime_activity:{...runtime,running_workers:2}}],bot.avatar,{workers:[job]});
  expect(clip()).toBeUndefined();
  const stream={session_id:"t",bot_id:bot.bot_id,turn_id:"turn",text:"",seq:0,startedAt:"now"};
  streams.set("t",stream);
  await show([topic],bot.avatar,{workers:[job]});expect(clip()).toBe("ponder");
  streams.set("t",{...stream,text:" \n"});await show([topic]);expect(clip()).toBe("ponder");
  streams.set("t",{...stream,text:"正",showedBody:true});
  await show([topic]);expect(clip()).toBeUndefined();
  streams.set("t",{...stream,showedBody:true});
  await show([topic]);expect(clip()).toBeUndefined();
  streams.set("t",{...stream,ended:true});
  await show([topic]);expect(clip()).toBeUndefined();
  streams.set("t",{...stream,turn_id:"new",retired:["turn"]});
  await show([topic]);expect(clip()).toBe("ponder");
  streams.set("t",{...stream,turn_id:"new",retired:["turn"],ended:true});
  await show([topic]);expect(clip()).toBeUndefined();
  streams.clear();
  const step={message_id:"s",role:"assistant" as const,activity_turn_id:"turn",content:"查找中",created_at:"now"};
  await show([{...topic,messages:[step]}]);expect(clip()).toBe("work");
  const summary={...topic,turn_revision:7};
  await show([{...summary,history_pending:true}]);expect(clip()).toBe("ponder");
  await show([summary]);expect(clip()).toBe("work");
  await show([{...summary,messages:[{...step,role:"user",activity_turn_id:null,turn_id:"turn"}]}]);expect(clip()).toBe("ponder");
  const dispatch={...step,content:"",task_card:{id:"d",kind:"request" as const,from_kind:"pai",to_kind:"device",status:"running",description:"",need_callback:true,created_seq:1,created_at:"now"}};
  await show([{...topic,messages:[step,dispatch]}]);expect(clip()).toBeUndefined();
  await show([{...topic,messages:[step,dispatch]},h.work]);expect(clip()).toBe("work");
  await show([{...topic,active_turn_id:"receipt",messages:[step,dispatch]}]);expect(clip()).toBe("ponder");
  await show([topic],bot.avatar,{schedules:[{...seed.schedules[0],executor_bot_id:bot.bot_id,user_id:"owner",session_id:topic.session_id,running_at:"now"}]});
  expect(clip()).toBe("work");
}));

it("works during current tool steps and goes idle as soon as the device takes over",()=>mount(async h=>{
  const running={message_id:"steps",role:"system" as const,activity_turn_id:"turn",content:"",created_at:"now",
    tool_steps:[{id:"one",status:"running" as const,label:"查看设备",label_en:"Checking devices"}]};
  const device={...running,role:"assistant" as const,message_id:"device",tool_steps:undefined,task_card:{id:"d",
    kind:"request" as const,from_kind:"pai",to_kind:"device",status:"running",description:"",need_callback:true,created_seq:1,created_at:"now"}};
  await h.show([{...h.topic,messages:[running]}]);expect(h.clip()).toBe("work");
  await h.show([{...h.topic,messages:[running,device]}]);expect(h.clip()).toBeUndefined();
  await h.show([{...h.topic,active_turn_id:"next",messages:[running]}]);expect(h.clip()).toBe("ponder");
}));

it("prioritizes Pai collaboration, isolates accounts and does not restart on topic switch",()=>mount(async h=>{
  const {bot,main,topic,work,show,image,clip}=h;
  const order={id:"order",kind:"delegate" as const,status:"queued" as const,title:"A",from_bot_id:"other",to_bot_id:bot.bot_id,origin_session_id:"s",target_session_id:"w"};
  await show([main],bot.avatar,{collaborations:[order]});expect(clip()).toBe("work");
  await show([main],bot.avatar,{sessions:[{...work,user_id:"other"}],collaborations:[order]});expect(clip()).toBeUndefined();
  await show([main,{...work,bot_id:"other"},{...topic,user_id:"other"}]);expect(clip()).toBeUndefined();
  await show([topic,main]);expect(clip()).toBe("ponder");
  const active=image();
  await show([main,topic]);expect(image()).toBe(active);
  await show([topic,work]);expect(clip()).toBe("work");
  await act(async()=>{document.documentElement.dataset.modalOpen="true";});
  expect(image()).toBe(active);
  await act(async()=>{delete document.documentElement.dataset.modalOpen;});expect(clip()).toBe("work");
  await show([work],bot.avatar,{},true);expect(image()).toBeNull();
  await show([work],"mascot:other");expect(image()).toBeNull();
  await show([work],"jelly:1:6068DE:1:-3300:-1600:");expect(image()).toBeNull();
  h.cores.mockReturnValue(2);
  await show([work]);expect(image()).toBeNull();
  h.cores.mockReturnValue(8);
  await show([topic]);
  await act(async()=>{Object.assign(h.media,{matches:true});h.media.dispatchEvent(new Event("change"));});
  expect(image()).toBeNull();
  expect(h.host.querySelector(".avatar")).toBeTruthy();
}));

it("pauses the same canvas without replaying entry or jumping across a background interval",()=>mount(async h=>{
  let intersect:(shown:boolean)=>void;
  vi.stubGlobal("IntersectionObserver",class {
    constructor(receive:(entries:{isIntersecting:boolean}[])=>void) {
      intersect=shown=>receive([{isIntersecting:shown}]);
    }
    observe(){intersect(true);}
    disconnect(){}
  });
  const hidden=vi.spyOn(document,"hidden","get").mockReturnValue(false);
  const visibility=async (value:boolean)=>act(async()=>{
    hidden.mockReturnValue(value);
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await h.show([h.work]);expect(h.clip()).toBe("work");
  await h.advance(1200);
  const active=h.image(), frames=h.draws.mock.calls.length;
  expect(frames).toBeGreaterThan(10);
  const before=h.draws.mock.calls.at(-1)![0];
  await act(async()=>intersect(false));
  await h.advance(2000);
  await visibility(true);
  await act(async()=>intersect(true));
  await h.advance(5000);
  expect(h.draws.mock.calls).toHaveLength(frames);
  await visibility(false);
  await h.advance(40);
  expect(h.image()).toBe(active);
  expect(h.draws.mock.calls[frames][0].t-before.t).toBeLessThan(.05);
  expect(h.draws.mock.calls[frames][0].swim).toBe(0);
  expect(h.renderer).toHaveBeenCalledTimes(1);
  await act(async()=>{document.documentElement.dataset.modalOpen="true";});
  const covered=h.draws.mock.calls.length;
  await h.advance(1000);
  expect(h.draws.mock.calls).toHaveLength(covered);
}));

it("waits for native exposure and resumes the current pose once, independently of focus",()=>mount(async h=>{
  let expose!:(shown:boolean)=>void;
  const detach=vi.fn();
  vi.stubGlobal("skiffDesktop",{isDesktop:true,onPortraitVisibility:(fn:typeof expose)=>{expose=fn;return detach;}});
  await h.show([h.work]);
  await h.advance(1000);
  expect(h.renderer).not.toHaveBeenCalled();
  expect(vi.getTimerCount()).toBe(0);
  await act(async()=>expose(false));
  await h.show([h.topic]);
  await act(async()=>{expose(true);expose(true);});
  await h.advance(900);
  expect(h.draws.mock.calls[0][0]).toMatchObject({work:0,ponder:1});
  const count=h.draws.mock.calls.length;
  window.dispatchEvent(new Event("blur"));
  await h.advance(48);
  expect(h.draws).toHaveBeenCalledTimes(count+3);
  expose(false);
  document.dispatchEvent(new Event("visibilitychange"));
  await h.show([h.work]);
  await h.advance(70000);
  expect(h.draws).toHaveBeenCalledTimes(count+3);
  expect(vi.getTimerCount()).toBe(0);
  await act(async()=>{document.documentElement.dataset.modalOpen="true";});
  expose(true);
  await h.advance(80);
  expect(h.draws).toHaveBeenCalledTimes(count+3);
  await act(async()=>{delete document.documentElement.dataset.modalOpen;});
  expose(true);
  await h.advance(16);
  expect(h.draws).toHaveBeenCalledTimes(count+4);
  expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({work:1,ponder:0,swim:0});
  expect(h.renderer).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(1);
  // A task can change just *before* hide, with no frame between the two.
  await h.show([h.topic]);
  expose(false);
  await h.advance(5000);
  expose(true);
  await h.advance(16);
  expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({work:0,ponder:1,swim:0});
  await h.show([h.work],h.bot.avatar,{},true);
  expect(detach).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(0);
}));

it("defers outfit changes and GPU recovery until the native window returns",()=>mount(async h=>{
  let shown=true;
  const listeners=new Set<(visible:boolean)=>void>();
  vi.stubGlobal("skiffDesktop",{isDesktop:true,onPortraitVisibility:(fn:(visible:boolean)=>void)=>{
    listeners.add(fn);fn(shown);
    return ()=>listeners.delete(fn);
  }});
  const expose=(next:boolean)=>act(async()=>{shown=next;for(const fn of listeners)fn(next);});
  await h.show([h.main]);
  await h.advance(1000);
  await expose(false);
  const frames=h.draws.mock.calls.length;
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  await h.show([h.work],photo);
  expect(listeners.size).toBe(1);
  expect(h.dispose).toHaveBeenCalledOnce();
  expect(h.renderer).toHaveBeenCalledOnce();
  await h.advance(70000);
  expect(h.draws).toHaveBeenCalledTimes(frames);
  expect(vi.getTimerCount()).toBe(0);
  await expose(true);
  await h.advance(900);
  expect(h.renderer.mock.calls.at(-1)?.slice(1)).toEqual(["388DE4",1]);
  expect(h.draws.mock.calls[frames][0]).toMatchObject({work:1});
  await expose(false);
  const current=h.draws.mock.calls.length;
  const canvas=h.image()!;
  await act(async()=>canvas.dispatchEvent(new Event("webglcontextlost",{cancelable:true})));
  await act(async()=>canvas.dispatchEvent(new Event("webglcontextrestored")));
  await h.show([{...h.main,runtime_activity:{...h.runtime,running_workers:1}}],photo.replace(":-3300:",":0:"));
  expect(h.renderer).toHaveBeenCalledTimes(2);
  expect(vi.getTimerCount()).toBe(0);
  await expose(true);
  await expose(true);
  await h.advance(70000);
  expect(h.draws).toHaveBeenCalledTimes(current+1);
  expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({work:0,rest:1,swim:0,camera:{yaw:0,tilt:-16}});
  expect(h.renderer).toHaveBeenCalledTimes(3);
  expect(vi.getTimerCount()).toBe(0);
}));

it("uses the photo on an older shell without native visibility, not a blind animation loop",()=>mount(async h=>{
  vi.stubGlobal("skiffDesktop",{isDesktop:true});
  await h.show([h.work]);
  expect(h.image()).toBeNull();
  expect(h.host.querySelector(".avatar")).toBeTruthy();
  expect(vi.getTimerCount()).toBe(0);
}));

it("does not suspend a visible web page on blur, or resume a hidden one on pageshow",()=>mount(async h=>{
  const hidden=vi.spyOn(document,"hidden","get").mockReturnValue(false);
  await h.show([h.work]);
  await h.advance(900);
  window.dispatchEvent(new Event("blur"));
  const count=h.draws.mock.calls.length;
  await h.advance(48);
  expect(h.draws).toHaveBeenCalledTimes(count+3);
  window.dispatchEvent(new Event("pagehide"));
  hidden.mockReturnValue(true);
  window.dispatchEvent(new Event("pageshow"));
  await h.advance(1000);
  expect(h.draws).toHaveBeenCalledTimes(count+3);
  expect(vi.getTimerCount()).toBe(0);
}));

it("rests on the original 3D portrait with no RAF or nap alarm while only devices run",()=>mount(async h=>{
  const {show,advance,bot,main,work,topic,draws}=h;
  const job={...h.seed.workers[0],bot_id:bot.bot_id,session_id:main.session_id,status:"running" as const};
  const only={...main,runtime_activity:{...h.runtime,running_workers:1}};
  await show([only]);
  const canvas=h.image();
  expect(canvas).not.toBeNull();
  async function settled(){
    await advance(900);
    const count=draws.mock.calls.length;
    expect(count).toBeGreaterThan(0);
    expect(vi.getTimerCount()).toBe(0);
    const pose=draws.mock.calls.at(-1)![0];
    expect(pose).toMatchObject({rest:1,doze:0,work:0,ponder:0,swim:0,blink:0});
    expect(Math.abs(pose.look)).toBe(0);
    await show([main],bot.avatar,{workers:[job]});
    await advance(70000);
    expect(h.image()).toBe(canvas);
    expect(draws).toHaveBeenCalledTimes(count);
  }
  await settled();
  for(const session of [topic,work]){
    await show([main,session],bot.avatar,{workers:[job]});
    await advance(1100);
    expect(h.clip()).toBe(session===topic?"ponder":"work");
    expect(draws.mock.calls.at(-1)![0][session===topic?"ponder":"work"]).toBe(1);
    await show([main],bot.avatar,{workers:[job]});
    await settled();
  }
  await show([main],bot.avatar,{workers:[{...job,status:"completed"}]});
  await advance(64000);
  expect(draws.mock.calls.at(-1)![0].doze).toBe(1);
  expect(vi.getTimerCount()).toBe(1);
  // A worker arriving in deep sleep cancels the alarm and wakes to the photo.
  await show([only]);
  await settled();
  expect(h.renderer).toHaveBeenCalledOnce();
}));

it("applies a new saved angle including zero to a settled portrait without replaying entry",()=>mount(async h=>{
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  for(const yaw of [37,0]){
    await h.show([{...h.main,runtime_activity:{...h.runtime,running_workers:1}}],photo.replace(":-3300:-1600:",":"+yaw*100+":0:"));
    await h.advance(900);
    expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({camera:{yaw,tilt:0},rest:1,swim:0});
    expect(vi.getTimerCount()).toBe(0);
    h.draws.mockClear();
  }
  expect(h.renderer).toHaveBeenCalledOnce();
}));

it("renders the idle mesh directly, sleeps once and stops scheduling until genuine activity",()=>mount(async h=>{
  await h.show();
  expect(h.host.querySelector(".avatar")).toBeNull();
  await h.advance(1000);
  expect(h.draws.mock.calls[0][0].swim).toBeGreaterThan(1);
  const frames=h.draws.mock.calls.length;
  await h.advance(1000);
  expect(h.draws.mock.calls.length-frames).toBeLessThanOrEqual(23);
  expect(h.draws.mock.calls.length-frames).toBeGreaterThanOrEqual(16);
  await h.advance(62000);
  expect(h.draws.mock.calls.at(-1)![0].doze).toBeCloseTo(1);
  const asleep=h.draws.mock.calls.length;
  expect(vi.getTimerCount()).toBe(1); // the single wake-up alarm, no frame loop
  await h.advance(900);
  expect(h.draws.mock.calls).toHaveLength(asleep);
  await h.advance(4100);
  const stopped=h.draws.mock.calls.length;
  expect(vi.getTimerCount()).toBe(0);
  expect(stopped).toBeGreaterThan(asleep);
  await h.show([h.main]);
  await h.advance(70000);
  expect(h.draws.mock.calls).toHaveLength(stopped);
  await h.show([h.topic]);
  await h.advance(250);
  const pose=h.draws.mock.calls.at(-1)![0];
  expect(pose.ponder).toBeGreaterThan(0);
  expect(pose.ponder).toBeLessThan(1);
  expect(pose.swim).toBe(0);
}));

it("keeps the editor photo at the live portrait scale, including expanded headphone framing",()=>mount(async h=>{
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  const width=()=>54*Number(h.host.querySelector("img")!.style.scale || 1);
  const pxPerUnit=92/4.2, span=2.4729169819062413;
  await h.show();
  await act(async()=>h.image()!.dispatchEvent(new Event("webglcontextlost",{cancelable:true})));
  expect(width()).toBeCloseTo(pxPerUnit*span,1);
  await act(async()=>{Object.assign(h.media,{matches:true});h.media.dispatchEvent(new Event("change"));});
  const model=createModel("388DE4",1);
  for(const [yaw,tilt] of [[-33,-16],[37,-16],[7,-16],[-8,0],[90,81]]){
    await h.show([h.work],photo.replace(":-3300:-1600:",`:${yaw*100}:${tilt*100}:`));
    // Reproduce the editor's framing from all projected vertices, not the DOM box.
    const m=photoView({yaw,tilt},1);
    let radius=0;
    for(const {vertices:v} of model)for(let i=0;i<v.length;i+=11){
      const [x,y]=transform(m,[v[i],v[i+1],v[i+2]]);
      radius=Math.max(radius,Math.abs(x),Math.abs(y-.084));
    }
    expect(Math.abs(width()-pxPerUnit*Math.max(span,2*radius+.018))).toBeLessThan(.1);
  }
}));

it("reuses the renderer across live changes, reloads custom looks and handles context loss",()=>mount(async h=>{
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  const changed=photo.replace("388DE4:1:","117799:8:");
  await h.show([h.main],changed);
  await h.advance(900);
  const canvas=h.image();
  await h.show([h.topic],changed);
  await h.show([h.work],changed);
  await h.advance(700);
  expect(h.draws.mock.calls.at(-1)![0].work).toBe(1);
  expect(h.image()).toBe(canvas);
  expect(h.renderer.mock.calls.map(([,color,id])=>[color,id])).toEqual([["117799",8]]);
  await h.show([h.work],photo);
  await h.advance(40);
  expect(h.renderer.mock.calls.at(-1)?.slice(1)).toEqual(["388DE4",1]);
  expect(h.dispose).toHaveBeenCalledOnce();
  const active=h.image()!;
  const lose=async()=>{
    const event=new Event("webglcontextlost",{cancelable:true});
    await act(async()=>active.dispatchEvent(event));
    expect(event.defaultPrevented).toBe(true);
    expect(h.image()).toBe(active);
    expect(h.host.querySelector(".avatar")?.getAttribute("data-avatar-mode")).toBe("photo");
    expect(vi.getTimerCount()).toBe(0);
  };
  const restore=()=>act(async()=>active.dispatchEvent(new Event("webglcontextrestored")));
  await lose();
  const calls=h.draws.mock.calls.length;
  await h.advance(500);
  expect(h.draws.mock.calls).toHaveLength(calls);
  await act(async()=>{document.documentElement.dataset.modalOpen="true";});
  await h.show([{...h.main,runtime_activity:{...h.runtime,running_workers:1}}],photo.replace(":-3300:",":3700:"));
  await restore();
  await restore();
  await h.advance(500);
  expect(h.draws).toHaveBeenCalledTimes(calls);
  expect(h.renderer).toHaveBeenCalledTimes(3);
  await act(async()=>{delete document.documentElement.dataset.modalOpen;});
  await h.advance(100);
  expect(h.draws).toHaveBeenCalledTimes(calls+1);
  expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({work:0,rest:1,swim:0,camera:{yaw:37,tilt:-16}});
  expect(h.host.querySelector(".avatar")).toBeNull();
  await lose();
  await h.show([h.topic],photo);
  await restore();
  await h.advance(100);
  expect(h.draws.mock.calls.at(-1)![0]).toMatchObject({ponder:1,swim:0});
  await lose();
  await h.show([h.work],changed);
  await restore(); // the old canvas cannot take over the new look
  await h.advance(100);
  expect(h.image()).not.toBe(active);
  expect(h.renderer).toHaveBeenCalledTimes(5);
  expect(h.renderer.mock.calls.at(-1)?.slice(1)).toEqual(["117799",8]);
  expect(h.draws.mock.calls.at(-1)![0].work).toBe(1);
}));

it("leaves the original photo usable if rebuilding a restored context fails",()=>mount(async h=>{
  await h.show([h.work]);
  await h.advance(1200);
  const canvas=h.image()!;
  await act(async()=>canvas.dispatchEvent(new Event("webglcontextlost",{cancelable:true})));
  h.renderer.mockImplementationOnce(()=>{throw Error("no buffers");});
  await act(async()=>canvas.dispatchEvent(new Event("webglcontextrestored")));
  await h.show([h.topic]);
  await h.advance(70000);
  expect(h.host.querySelector(".avatar")).toBeTruthy();
  expect(h.renderer).toHaveBeenCalledTimes(2);
  expect(vi.getTimerCount()).toBe(0);
}));

it("falls back without retry loops if drawing fails",()=>mount(async h=>{
  h.draws.mockImplementationOnce(()=>{throw Error("unavailable");});
  await h.show([h.topic]);
  await h.advance(1000);
  expect(h.draws).toHaveBeenCalledOnce();
  expect(h.image()).toBeNull();
  expect(h.host.querySelector(".avatar")).toBeTruthy();
  expect(h.dispose).toHaveBeenCalledOnce();
}));
