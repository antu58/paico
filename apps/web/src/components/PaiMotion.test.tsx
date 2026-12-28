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

it("ships three bounded transparent animations with the correct cycle lengths",()=>{
  for(const [file,duration] of [["nap",8000],["ponder",7000],["work",4000]] as const){
    const data=readFileSync("../../packages/jelly-avatar/motion/"+file+".webp");
    expect(data.length).toBeLessThan(1.5*1024*1024);
    expect(data.toString("ascii",8,16)).toBe("WEBPVP8X");
    expect(data.readUIntLE(24,3)+1).toBeGreaterThanOrEqual(279);
    expect(data.readUIntLE(27,3)+1).toBeGreaterThanOrEqual(186);
    expect(data[20]&0x12).toBe(0x12);
    let total=0;
    for(let i=12;i<data.length;){
      if(data.toString("ascii",i,i+4)==="ANMF")total+=data.readUIntLE(i+20,3);
      const size=data.readUInt32LE(i+4);
      i+=8+size+(size%2);
    }
    expect(total).toBe(duration);
  }
});

it("provides native 3x working frames for every accessory without lossy tint channels",()=>{
  for(let i=0;i<=8;i++){
    const data=readFileSync("../../packages/jelly-avatar/motion/work-"+i+".webp");
    expect(data.toString("ascii",8,16)).toBe("WEBPVP8L");
    const bits=data.readUInt32LE(21);
    expect((bits & 0x3fff)+1).toBe(288*8);
    expect(((bits>>>14)&0x3fff)+1).toBe(192*6);
    expect(bits & (1<<28)).toBeTruthy();
    expect(data.length).toBeLessThan(1024*1024);
  }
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
  const draws=vi.fn(), pixels=new Uint8ClampedArray([0,128,0,255,255,255,255,255]);
  vi.spyOn(HTMLCanvasElement.prototype,"getContext").mockReturnValue({
    drawImage:draws,clearRect(){},getImageData:()=>({data:pixels}),putImageData(){},
  } as unknown as CanvasRenderingContext2D);
  const requests:string[]=[];
  vi.stubGlobal("Image",class {
    get naturalWidth(){return 288*8;}
    get naturalHeight(){return 192*6;}
    onload?:()=>void;
    set src(value:string){requests.push(value);this.onload?.();}
  });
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
  return {root,host,bot,main,topic,work,show,image,clip,advance,cores,media,seed,streams,requests,pixels,draws,runtime};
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
  await h.show();
  await h.advance(60000);expect(h.clip()).toBe("nap");
  await h.advance(1800);
  await act(async()=>{h.image()!.dispatchEvent(new Event("load"));});
  await h.advance(7999);expect(h.clip()).toBe("nap");
  await h.advance(1);expect(h.image()).toBeNull();
  await h.advance(60000);expect(h.clip()).toBe("nap");
  await h.show([h.topic]);expect(h.clip()).toBe("ponder");
  await act(async()=>{h.image()!.dispatchEvent(new Event("error"));});
  expect(h.host.querySelector(".avatar")).toBeTruthy();
}));

it("keeps the original photo while thinking or waiting for a device and tints only its own work sheet",()=>mount(async h=>{
  const {main,topic,work,show,clip,advance,requests,pixels,image,runtime}=h;
  const photo=JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
  const changed=photo.replace("388DE4:1:","117799:8:");
  await show([main],changed);
  await advance(60001);expect(clip()).toBeUndefined();
  await show([topic],changed);expect(clip()).toBeUndefined();
  expect(h.host.querySelector(".avatar")?.getAttribute("data-avatar-mode")).toBe("photo");
  await show([work],changed);expect(clip()).toBe("work");
  expect([...pixels]).toEqual([17,119,153,255,255,255,255,255]);
  expect(requests.at(-1)).toContain("/work-8.webp");
  await show([work],photo);expect(requests.at(-1)).toContain("/work-1.webp");
  const active=image();
  await show([topic,work],photo);expect(image()).toBe(active);
  await show([work,topic],photo);expect(image()).toBe(active);
  await show([{...main,background_running:true,runtime_activity:{...runtime,running_workers:1}}],photo);
  expect(image()).toBeNull();
  for(const preset of ["mascot:product","mascot:design","mascot:D1"]){
    await show([work],preset);expect(image()?.getAttribute("width")).toBe("288");
    await show([main],preset);expect(image()).toBeNull();
  }
}));
