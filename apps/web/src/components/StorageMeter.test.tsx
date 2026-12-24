// @vitest-environment jsdom
import {flushSync} from "react-dom";
import {createRoot} from "react-dom/client";
import {renderToStaticMarkup} from "react-dom/server";
import {describe,expect,it} from "vitest";
import {DeviceDisks,StorageMeter} from "./StorageMeter";
import type {Node,NodeMetrics} from "../api/models";

const disk = {id:"a",name:"Media",total_bytes:1000,used_bytes:400,free_bytes:600};
const other = {...disk,id:"b",used_bytes:999,free_bytes:1};
const node:Node = {node_id:"desk",type:"device",device_type:"desktop",owned:true,name:"Desk",online:true,agents:[]};
const legacy = {disk_total_bytes:800,disk_used_bytes:100};
const render = (metrics:NodeMetrics,online=true,pending=false)=>renderToStaticMarkup(
  <DeviceDisks lang="en" node={{...node,online,metrics}} pending={pending}/>);

describe("device storage",()=>{
  it("keeps independent disks on attach and detach, with one legend and distinct names",()=>{
    const host=document.createElement("div"), root=createRoot(host);
    const draw=(disks:NodeMetrics["disks"])=>flushSync(()=>root.render(
      <DeviceDisks node={{...node,metrics:{...legacy,disks}}} lang="en" pending={false}/>));
    draw([disk]);
    const first=host.querySelector(".storage-meter");
    draw([disk,other]);
    expect(host.querySelectorAll(".storage-meter")).toHaveLength(2);
    expect(host.querySelectorAll(".storage-legend")).toHaveLength(1);
    expect(host.textContent).toContain("Media 1");
    expect(host.textContent).toContain("Media 2");
    expect(host.textContent).toContain("Free 1 B");
    expect(host.textContent).not.toContain("800 B");
    expect(host.querySelector(".storage-meter")).toBe(first);
    draw([other]);
    expect(host.querySelectorAll(".storage-meter")).toHaveLength(1);
    expect(host.textContent).not.toContain("400 B");
    root.unmount();
  });

  it("admits an old sample only if the inventory field is absent, online and confirmed",()=>{
    expect(render(legacy)).toContain("Used 100 B / 800 B");
    for (const html of [render({...legacy,disks:[]}),render({...legacy,disks:null}),
      render(legacy,false),render(legacy,true,true)]) {
      expect(html).not.toContain("800 B");
      expect(html).not.toContain("storage-bar");
    }
  });

  it("isolates incomplete, inconsistent and zero-capacity records",()=>{
    for(const invalid of [{free_bytes:0},{used_bytes:-1},{used_bytes:NaN},{total_bytes:0},{used_bytes:1.5}]) {
      const html=render({disks:[{...disk,...invalid},other]});
      expect(html).toContain("Unavailable");
      expect(html.match(/storage-bar/g)).toHaveLength(1);
    }
  });
});

describe("storage breakdown",()=>{
  const view=(usedBytes?:number,paiBytes?:number,extra={})=>renderToStaticMarkup(
    <StorageMeter lang="zh" title="配额" totalBytes={100000} usedBytes={usedBytes} paiBytes={paiBytes} showsBreakdown {...extra}/>);
  it("never turns unreported bytes into zero or other usage",()=>{
    expect(view(123)).toContain("其他 —");
    expect(view(123)).toContain("剩余 97.54 KiB");
    for (const html of [view(),view(123),view(20,21),view(40,2,{totalBytes:0}),view(40,2,{online:false}),view(40,2,{calculating:true})])
      expect(html).not.toContain("storage-bar");
    expect(view(40,2,{online:false})).not.toContain("40 B");
    expect(view(40,2,{calculating:true})).toContain("计算中");
  });
  it("preserves tiny proportions and zeroes and shows true excess",()=>{
    expect(view(3,1)).toContain("width:0.001%");
    expect(view(3,1)).toContain("其他 2 B");
    expect(view(0,0)).toContain("剩余 97.66 KiB");
    expect(view(100010,90000)).toContain("超出 10 B");
    expect(view(100010,90000)).toContain("剩余 0 B");
  });
});
