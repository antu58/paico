// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";
import { emptySession } from "../api/sessions";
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

it("interrupts one nap, prioritizes work across topics and isolates identity",async()=>{
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const cores=vi.spyOn(navigator,"hardwareConcurrency","get").mockReturnValue(2);
  const media=new EventTarget();
  vi.stubGlobal("matchMedia",()=>media);
  const host=document.createElement("div"), root=createRoot(host);
  const seed=previewSeed();
  const bot={...seed.bots[0],kind:"secretary" as const,avatar:"mascot:ella"};
  const state={...seed,account:{...seed.account!,user_id:"owner"},workers:[],collaborations:[]};
  const main=emptySession("m",bot.bot_id), topic={...main,session_id:"t",active_turn_id:"turn"};
  const work={...main,session_id:"w",background_running:true};
  const show=(sessions=[main],avatar=bot.avatar,offline=false,workspace:typeof seed=state)=>act(async()=>root.render(
    <PaiMotion bot={{...bot,avatar}} state={workspace} sessions={sessions} offline={offline}/>));
  const image=()=>host.querySelector<HTMLImageElement>(".pai-motion img[data-motion]");
  const advance=(ms:number)=>act(async()=>{await vi.advanceTimersByTimeAsync(ms);});
  try{
    await show([work]);expect(image()).toBeNull();
    cores.mockReturnValue(8);
    const job={...seed.workers[0],bot_id:bot.bot_id,session_id:"w",status:"running" as const};
    const dispatch={...state,workers:[job]};
    await show([topic],bot.avatar,false,dispatch);expect(image()?.dataset.motion).toBe("work");
    await show([main],bot.avatar,false,{...dispatch,sessions:[{...work,user_id:"other"}]});expect(image()).toBeNull();
    await show([main],bot.avatar,false,{...dispatch,workers:[{...job,status:"waiting_user"}]});expect(image()).toBeNull();
    const order={id:"order",kind:"delegate" as const,status:"queued" as const,title:"A",from_bot_id:"other",to_bot_id:bot.bot_id,origin_session_id:"s",target_session_id:"w"};
    await show([main],bot.avatar,false,{...state,collaborations:[order]});expect(image()?.dataset.motion).toBe("work");
    await show([main,{...work,bot_id:"other"},{...topic,user_id:"other"}]);
    await advance(59999);expect(image()).toBeNull();
    await advance(1);expect(image()?.dataset.motion).toBe("nap");
    await advance(1800);
    await act(async()=>{image()!.dispatchEvent(new Event("load"));});
    await advance(7999);expect(image()?.dataset.motion).toBe("nap");
    await advance(1);expect(image()).toBeNull();
    await advance(60000);expect(image()?.dataset.motion).toBe("nap");
    await show([topic,main]);expect(image()?.dataset.motion).toBe("ponder");
    const original=image();
    await show([main,topic]);expect(image()).toBe(original);
    await show([topic,work]);expect(image()?.dataset.motion).toBe("work");
    await act(async()=>{image()!.dispatchEvent(new Event("error"));});
    expect(host.querySelector(".avatar")).toBeTruthy();
    await act(async()=>{document.documentElement.dataset.modalOpen="true";});
    expect(image()).toBeNull();
    await act(async()=>{delete document.documentElement.dataset.modalOpen;});
    expect(image()?.dataset.motion).toBe("work");
    const custom = JSON.parse(readFileSync("../../server/assets/default-photos.json","utf8"))["mascot:panda"];
    const canvas = () => host.querySelector(".pai-motion canvas[data-motion=work]");
    for (const preset of ["mascot:product","mascot:design","mascot:D1"]) {
      await show([work],preset);
      expect(canvas()?.getAttribute("width")).toBe("288");
      expect(canvas()?.getAttribute("height")).toBe("192");
      await show([main],preset);
      expect(canvas()).toBeNull();
    }
    const old = {...job,worker_id:"old",status:"canceled" as const};
    const running = {...dispatch,workers:[old,job,old]};
    await show([topic,main],custom,false,running);
    const active = canvas();
    expect(active).toBeTruthy();
    await show([main,topic],custom,false,running);
    expect(canvas()).toBe(active);
    await show([work],custom,true);
    expect(canvas()).toBeNull();
    await show([main],custom,false,{...running,sessions:[{...work,user_id:"foreign"}]});
    expect(canvas()).toBeNull();
    await show([main],custom,false,{...running,workers:[{...job,bot_id:"other"}]});
    expect(canvas()).toBeNull();
    const row = {...main,session_id:"w",runtime_activity:{active_turn:false,running:true,running_workers:1,active_collaborations:0,pending_receipts:0,queued_messages:0}};
    const waiting = {...dispatch,workers:[{...job,status:"waiting_user" as const}]};
    await show([row],custom,false,waiting);
    expect(canvas()).toBeNull();
    await show([{...row,runtime_activity:{...row.runtime_activity,running_workers:2}}],custom,false,waiting);
    expect(canvas()).toBeTruthy();
    await show([work],"mascot:other");expect(image()).toBeNull();
    await show([work],"jelly:1:6068DE:1:-3300:-1600:");expect(image()).toBeNull();
    await show([work],bot.avatar,true);expect(image()).toBeNull();
    await show([topic]);
    await act(async()=>{Object.assign(media,{matches:true});media.dispatchEvent(new Event("change"));});
    expect(image()).toBeNull();
  }finally{await act(async()=>root.unmount());delete document.documentElement.dataset.modalOpen;cores.mockRestore();vi.useRealTimers();vi.unstubAllGlobals();}
});
