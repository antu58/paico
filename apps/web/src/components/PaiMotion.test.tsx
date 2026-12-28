// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { readFileSync, readdirSync } from "node:fs";
import { createHash } from "node:crypto";
import { PaiFrames } from "./paiFrames";
import { afterEach, expect, it, vi } from "vitest";
import { emptySession } from "../api/sessions";
import type { Session, Workspace } from "../api/models";
import type { LiveChat } from "../api/chatStreams";
import { previewSeed } from "../api/seed";
import { PaiMotion } from "./PaiMotion";

const directory = "../../packages/jelly-avatar/motion/";
const data = (name: string) => new Uint8Array(readFileSync(directory+name+".pma")).buffer;

it("shares three clips and eight accessory banks, with original cycle lengths and transparent bleed",()=>{
  const names = ["ponder","work","nap",...Array.from({length:8},(_,i)=>"ornament-"+(i+1))];
  expect(readdirSync(directory).sort()).toEqual(names.map(n=>n+".pma").sort());
  expect(names.reduce((total,n)=>total+data(n).byteLength,0)).toBeLessThan(6_000_000);
  for (const [name,duration] of [["nap",8000],["ponder",7000],["work",4000]] as const) {
    const body=data(name), frames=new PaiFrames(body,"000000","0");
    const output=new Uint8ClampedArray(4*frames.width*frames.height);
    let total=0;
    for (let i=0;i<frames.count;i++) {
      const delay=frames.frame(i,output);
      if (name==="nap" && i===0) expect(delay).toBe(1633);
      total+=delay;
    }
    expect(total).toBe(duration);
    const results = new Set<string>();
    for (let j=1;j<=8;j++) {
      const motion=new PaiFrames(body,"000000",String(j),data("ornament-"+j));
      motion.frame(0,output);
      results.add(createHash("sha256").update(output).digest("hex"));
      motion.frame(frames.count-1,output);
    }
    expect(results.size).toBe(8);
  }
});

it("preserves HDR eyes, black tentacles, the top of the sail and the panel over the opaque rim",()=>{
  function frame(name:string,i:number,id="0",color="000000") {
    const frames=new PaiFrames(data(name),color,id,id==="0"?undefined:data("ornament-"+id));
    const output=new Uint8ClampedArray(4*frames.width*frames.height);
    const index=Array.from({length:frames.count},(_,j)=>j).find(j=>frames.view.getUint16(frames.offset(j)+2,true)===i)!;
    frames.frame(index,output);
    return (x:number,y:number)=>output.slice(4*(y*frames.width+x),4*(y*frames.width+x+1));
  }
  const eye=frame("ponder",14)(96,73);
  expect(Math.min(...eye.slice(0,3))).toBeGreaterThan(210);
  const ink=frame("work",4,"7"), orange=frame("work",4,"7","F3892E");
  expect(ink(118,81)).toEqual(orange(118,81));
  expect(ink(118,81)[2]).toBeGreaterThan(200);
  for(const [x,y] of [[58,57],[40,119],[92,112]]){
    const [r,g,b,a]=ink(x,y);
    expect(a).toBe(255);
    expect([r,g]).toEqual([b,b]);
    expect(orange(x,y)[0]).toBeGreaterThan(r);
  }
  const sail=frame("nap",137,"8");
  expect(sail(83,2)[3]).toBeGreaterThan(180);
  expect(sail(83,0)[3]).toBeLessThan(60);
  expect(()=>new PaiFrames(data("work").slice(0,100),"000000","0")).toThrow();
  expect(()=>new PaiFrames(data("work"),"000000","1")).toThrow();
});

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
  const draws=vi.fn();
  vi.spyOn(HTMLCanvasElement.prototype,"getContext").mockReturnValue({
    createImageData:(w:number,h:number)=>({data:new Uint8ClampedArray(w*h*4)}),putImageData:draws,
  } as unknown as CanvasRenderingContext2D);
  const requests:string[]=[];
  const fetch=vi.fn(async (url: URL)=>{
    const name=url.pathname.split("/").pop()!.split(".")[0];
    requests.push(name);
    return {ok:true,arrayBuffer:async()=>data(name)};
  });
  vi.stubGlobal("fetch",fetch);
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
  const image=()=>host.querySelector<HTMLElement>(".pai-motion [data-motion]");
  const clip=()=>image()?.dataset.motion;
  const advance=(ms:number)=>act(async()=>{await vi.advanceTimersByTimeAsync(ms);});
  return {root,host,bot,main,topic,work,show,image,clip,advance,cores,media,seed,streams,requests,fetch,draws,runtime};
}

it("ignores device-only sessions and ends pondering at the first body, including stream replacement",()=>mount(async h=>{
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
  await act(async()=>{document.documentElement.dataset.modalOpen="true";});expect(image()).toBeNull();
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
}));

it("stops drawing offscreen and in a hidden tab and waits a full minute after returning",()=>mount(async h=>{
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
  await act(async()=>intersect(false));
  const frames=h.draws.mock.calls.length;
  await h.advance(2000);
  expect(h.clip()).toBeUndefined();
  expect(h.draws.mock.calls).toHaveLength(frames);
  await act(async()=>intersect(true));expect(h.clip()).toBe("work");
  await visibility(true);expect(h.clip()).toBeUndefined();
  await h.show();await h.advance(60000);expect(h.clip()).toBeUndefined();
  await visibility(false);await h.advance(59999);expect(h.clip()).toBeUndefined();
  await h.advance(1);expect(h.clip()).toBe("nap");
}));

it("waits for a decoded nap, stops after one cycle and interrupts the next for a reply",()=>mount(async h=>{
  let loaded!: () => void;
  const cold=new Promise<void>(resolve=>{loaded=resolve;});
  h.fetch.mockImplementationOnce(async()=>{await cold;return {ok:true,arrayBuffer:async()=>data("nap")};});
  await h.show();
  await h.advance(60000);expect(h.clip()).toBe("nap");
  await h.advance(1800);expect(h.draws).not.toHaveBeenCalled();
  await act(async()=>{loaded();});
  await h.advance(7999);expect(h.clip()).toBe("nap");
  await h.advance(1);expect(h.image()).toBeNull();
  await h.advance(60000);expect(h.clip()).toBe("nap");
  h.fetch.mockRejectedValueOnce(new Error("gone"));
  await h.show([h.topic]);expect(h.clip()).toBe("ponder");
  expect(h.host.querySelector(".avatar")).toBeTruthy();
}));

it("plays all clips with a custom colour and returns to the photo immediately on dispatch",()=>mount(async h=>{
  const {main,topic,work,show,clip,advance,requests,draws,image,runtime}=h;
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  const changed=photo.replace("388DE4:1:","117799:8:");
  await show([main],changed);
  await advance(60001);expect(clip()).toBe("nap");
  await show([topic],changed);expect(clip()).toBe("ponder");
  expect(image()?.hidden).toBe(false);
  await show([work],changed);expect(clip()).toBe("work");
  expect(draws).toHaveBeenCalled();
  expect(requests.slice(-2)).toEqual(["work","ornament-8"]);
  await show([work],photo);expect(requests.slice(-2)).toEqual(["work","ornament-1"]);
  const active=image();
  await show([topic,work],photo);expect(image()).toBe(active);
  await show([work,topic],photo);expect(image()).toBe(active);
  await show([{...main,background_running:true,runtime_activity:{...runtime,running_workers:1}}],photo);
  expect(image()).toBeNull();
  expect(h.host.querySelector(".avatar")?.getAttribute("data-avatar-mode")).toBe("photo");
  for(const preset of ["mascot:product","mascot:design","mascot:D1"]){
    await show([work],preset);expect(image()?.getAttribute("width")).toBe("208");
    await show([main],preset);expect(image()).toBeNull();
  }
}));
