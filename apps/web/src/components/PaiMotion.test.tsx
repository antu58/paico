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

it("interrupts one nap, prioritizes work across topics and isolates identity",async()=>{
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const cores=vi.spyOn(navigator,"hardwareConcurrency","get").mockReturnValue(2);
  const media=new EventTarget();
  vi.stubGlobal("matchMedia",()=>media);
  const host=document.createElement("div"), root=createRoot(host);
  const bot={...previewSeed().bots[0],kind:"secretary" as const,avatar:"mascot:ella"};
  const main=emptySession("m",bot.bot_id), topic={...main,session_id:"t",active_turn_id:"turn"};
  const work={...main,session_id:"w",background_running:true};
  const show=(sessions=[main],avatar=bot.avatar,offline=false)=>act(async()=>root.render(
    <PaiMotion bot={{...bot,avatar}} owner="owner" sessions={sessions} offline={offline}/>));
  const image=()=>host.querySelector<HTMLImageElement>(".pai-motion img[data-motion]");
  const advance=(ms:number)=>act(async()=>{await vi.advanceTimersByTimeAsync(ms);});
  try{
    await show([work]);expect(image()).toBeNull();
    cores.mockReturnValue(8);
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
    await show([work],"mascot:other");expect(image()).toBeNull();
    await show([work],"jelly:1:6068DE:1:-3300:-1600:");expect(image()).toBeNull();
    await show([work],bot.avatar,true);expect(image()).toBeNull();
    await show([topic]);
    await act(async()=>{Object.assign(media,{matches:true});media.dispatchEvent(new Event("change"));});
    expect(image()).toBeNull();
  }finally{await act(async()=>root.unmount());delete document.documentElement.dataset.modalOpen;cores.mockRestore();vi.useRealTimers();vi.unstubAllGlobals();}
});
