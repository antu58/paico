// @vitest-environment jsdom
import {act} from "react";
import {createRoot, type Root} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import {Markdown} from "./ui";
import {MessageResource} from "./MessageResource";
import {ToastProvider} from "./Toast";
import {createResourceClient} from "../api/resourceRequests";
import type {ResourceCard,ResourceFile} from "../api/messageResources";

const file:ResourceFile={name:"plan.md",id:"f",node_id:"n",device_name:"Mac",size_bytes:13,mime_type:"text/plain",preview_kind:"markdown"};
const client=createResourceClient("",()=>true);
const preview=vi.spyOn(client,"preview"), bytes=vi.spyOn(client,"bytes"), files=vi.spyOn(client,"files");
const reveal=vi.fn();
let host:HTMLDivElement,root:Root;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){ this.open=true; };
  HTMLDialogElement.prototype.close=function(){ this.open=false; };
  host=document.createElement("div");
  document.body.append(host);
  root=createRoot(host);
  preview.mockResolvedValue({text:"# Heading\n![x](https://example.invalid/) [open](file:///x) <script>bad()</script>",truncated:true});
});
afterEach(()=>{
  act(()=>root.unmount());
  host.remove();
  delete window.skiffDesktop;
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});
function render(item=file,localNodeId?:string,zh=false,key="owner/session",offline=false){
  const card:ResourceCard={schema:1,id:"c",title:"",rev:1,kind:"files",items:[item]};
  return act(async()=>root.render(<ToastProvider lang={zh?"zh":"en"}>
    <MessageResource key={key} card={card} client={client} update={()=>{}} nodes={[]} zh={zh} localNodeId={localNodeId} offline={offline}/>
  </ToastProvider>));
}
const button=(label:string)=>document.querySelector<HTMLElement>(`[aria-label^="${label}"]`);
const click=(label:string)=>act(async()=>button(label)!.click());

it("only offers an explicitly supported preview, refreshes a missing kind once",async()=>{
  for(const preview_kind of ["none","other","toString"] as const){
    await render({...file,preview_kind} as ResourceFile);
    await click("Preview");
    expect(document.querySelector("dialog")?.textContent).toContain("Download to view this file");
    expect(button("More")).toBeTruthy();
    await click("Back to chat");
  }
  expect(files).not.toHaveBeenCalled();
  files.mockResolvedValue({schema:1,id:"c",title:"",rev:1,kind:"files",items:[file]});
  await render({...file,preview_kind:undefined});
  await render({...file,preview_kind:undefined});
  expect(files).toHaveBeenCalledTimes(1);
  await click("Preview");
  expect(document.querySelector("h1")?.textContent).toBe("Heading");
  expect(document.querySelector("dialog :is(img,script,a,iframe)")).toBeNull();
  expect(document.body.textContent).toContain("1 MiB");
});
it("opens historical HTML in a scriptless modal and keeps it open while reading source",async()=>{
  preview.mockResolvedValueOnce({text:"<h1>Preview</h1><script>bad()</script>",truncated:false});
  await render({...file,name:"plan.html",mime_type:"text/html",preview_kind:"text"});
  expect(document.querySelector("iframe,dialog")).toBeNull();
  await click("Preview");
  expect(document.querySelector("iframe")?.getAttribute("sandbox")).toBe("");
  const dialog=document.querySelector("dialog")!;
  await act(async()=>Array.from(dialog.querySelectorAll("button")).find(b=>b.textContent==="Source"||b.textContent==="Preview")!.click());
  expect(dialog.open).toBe(true);
  expect(dialog.querySelector("pre")?.textContent).toContain("<script>");
  await act(async()=>Array.from(dialog.querySelectorAll("button")).find(b=>b.textContent==="Source"||b.textContent==="Preview")!.click());
  expect(dialog.querySelector("iframe")).toBeTruthy();
});
it.each(["html","svg","xml"])("forces %s to inert source despite mismatched metadata",async ext=>{
  await render({...file,name:"sample."+ext,mime_type:"image/png"});
  await click("Preview");
  expect(document.querySelector("pre")?.textContent).toContain("<script>");
  expect(document.querySelector("dialog :is(h1,img,script,a)")).toBeNull();
});
it("reveals only by exact local IDs, preserves preview and points to the original",async()=>{
  await render(file,"n");
  expect(button("More")).toBeNull();
  Object.defineProperty(window,"skiffDesktop",{configurable:true,value:{isDesktop:true,revealResourceFile:reveal}});
  for(const id of [undefined,"","N"," n","other"]){
    await render(file,id);
    await click("Preview");
    expect(button("More")).toBeTruthy();
    expect(button("Show in folder")).toBeNull();
    await click("Back to chat");
  }
  await render(file,"n");
  await click("Preview");
  expect(button("More")).toBeTruthy();
  await click("Show in folder");
  expect(reveal).toHaveBeenCalledWith("c","f","n");
  expect(document.body.textContent).toContain("original");
});
it.each([
  ["NOT_LOCAL","不在本机","not on this device"],["NOT_FOUND","移动或删除","moved or deleted"],
  ["FILE_CHANGED","文件已改动","File changed"],["ACCESS_REVOKED","访问权限已撤销","Access revoked"],
  ["NODE_OFFLINE","设备离线","Device offline"],["INTERRUPTED","中断","interrupted"]
])("localizes %s without a download fallback",async(code,cn,en)=>{
  Object.defineProperty(window,"skiffDesktop",{configurable:true,value:{isDesktop:true,revealResourceFile:reveal}});
  for(const zh of [true,false]){
    reveal.mockRejectedValueOnce(Error(code));
    await render(file,"n",zh);
    await click(zh?"预览":"Preview");
    await click(zh?"在文件夹中打开":"Show in folder");
    await click(zh?"返回对话":"Back to chat");
    expect(document.body.textContent).toContain(zh?cn:en);
  }
  expect(bytes).not.toHaveBeenCalled();
});
it("disposes visible or pending content on close, offline, account and conversation changes",async()=>{
  await render();
  await click("Preview");
  await click("Back to chat");
  expect(document.querySelector("h1")).toBeNull();
  for(const [key,offline] of [["owner/other",false],["other/other",false],["other/other",true]] as const){
    let finish!:()=>void;
    preview.mockImplementationOnce(()=>new Promise(resolve=>{finish=()=>resolve({text:"late",truncated:false});}));
    await click("Preview");
    const signal=preview.mock.lastCall![2];
    await render(file,undefined,false,key,offline);
    expect(signal.aborted).toBe(true);
    await act(async()=>finish());
    expect(document.body.textContent).not.toContain("late");
  }
});

it("clears stale content on workspace access revocation and reauthorizes after recovery",async()=>{
  const node={node_id:"n",name:"Mac",type:"device" as const,agents:[],online:true,owned:true};
  const show=(owned:boolean)=>act(async()=>root.render(
    <MessageResource card={{schema:1,id:"c",title:"",rev:1,kind:"files",items:[file]}}
      client={client} update={()=>{}} nodes={[{...node,owned}]} zh={false}/>));
  await show(true);
  await click("Preview");
  expect(document.querySelector("h1")).toBeTruthy();
  await show(false);
  expect(document.querySelector(".resource-preview")).toBeNull();
  await show(true);
  preview.mockRejectedValueOnce(Error("ACCESS_REVOKED"));
  await click("Preview");
  expect(document.querySelector("[role=alert]")?.textContent).toBe("Access revoked");
  expect(preview).toHaveBeenCalledTimes(2);
});

it("cancels a pending read on file switch and ignores its late response",async()=>{
  await act(async()=>root.render(<MessageResource card={{schema:1,id:"c",title:"",rev:1,kind:"files",
    items:[file,{...file,id:"other",name:"other.txt",preview_kind:"text"}]}}
    client={client} update={()=>{}} nodes={[]} zh={false}/>));
  let finish!:()=>void;
  preview.mockImplementationOnce(()=>new Promise(resolve=>{finish=()=>resolve({text:"late",truncated:false});}))
    .mockResolvedValueOnce({text:"active",truncated:false});
  expect(document.querySelector(".resource-summary,.file-resource")).toBeNull();
  await click("Preview plan");
  const signal=preview.mock.lastCall![2];
  await click("Preview other");
  expect(signal.aborted).toBe(true);
  await act(async()=>finish());
  expect(document.body.textContent).not.toContain("late");
  expect(document.querySelector("pre")?.textContent).toBe("active");
});

it("dismisses the previous message's reader when a different card opens",async()=>{
  await act(async()=>root.render(<>{["a","b"].map(id=>
    <MessageResource key={id} card={{schema:1,id,title:"",rev:1,kind:"files",items:[{...file,name:id+".md"}]}}
      client={client} update={()=>{}} nodes={[]} zh={false}/>)}</>));
  await click("Preview a");
  const signal=preview.mock.lastCall![2];
  await click("Preview b");
  expect(signal.aborted).toBe(true);
  expect(document.querySelectorAll(".resource-preview")).toHaveLength(1);
  expect(button("Preview a")?.getAttribute("aria-expanded")).toBe("false");
});

it("keeps the same image viewer while loading and releases failed images",async()=>{
  const revoke=vi.fn();
  vi.stubGlobal("URL",{createObjectURL:()=>"blob:preview",revokeObjectURL:revoke});
  let finish!:()=>void;
  preview.mockImplementationOnce(()=>new Promise(resolve=>{finish=()=>resolve({image:new Blob(),truncated:false});}));
  await render({...file,name:"photo.heic",preview_kind:"image"});
  await click("Preview");
  const panel=document.querySelector("dialog");
  expect(panel?.querySelector("[role=status]")).toBeTruthy();
  await act(async()=>finish());
  expect(document.querySelector("dialog")===panel).toBe(true);
  await act(async()=>{document.querySelector("dialog img")!.dispatchEvent(new Event("error"));});
  expect(document.querySelector("[role=alert]")?.textContent).toBe("Preview unavailable");
  expect(revoke).toHaveBeenCalledWith("blob:preview");
});

it("binds only this answer's Markdown destinations, loads visible bitmaps once and releases them on unmount",async()=>{
 let visible!:()=>void;
 const revoke=vi.fn();
 vi.stubGlobal("IntersectionObserver",class {constructor(cb:IntersectionObserverCallback){visible=()=>cb([{isIntersecting:true} as IntersectionObserverEntry],this as unknown as IntersectionObserver)}observe(){} disconnect(){}});
 vi.stubGlobal("URL",{createObjectURL:()=>"blob:image",revokeObjectURL:revoke});
 preview.mockResolvedValueOnce({image:new Blob(["image"],{type:"image/png"}),truncated:false});
 const cards:ResourceCard[]=[{schema:1,id:"r",rev:1,kind:"files",title:"plan",items:[file,{...file,id:"p",name:"photo.png",mime_type:"image/png",preview_kind:"image"}]}];
 const content="这里是[计划](/api/v1/message-resources/r/files/f)。\n\n![图](/api/v1/message-resources/r/files/p)\n\n[不存在](/api/v1/message-resources/z/files/f) ![伪造](/api/v1/message-resources/z/files/p) [站外](https://example.test/)";
 await act(async()=>root.render(<MessageResource links={cards} client={client} update={()=>{}} nodes={[]} zh={false}>
    <Markdown reply content={content}/></MessageResource>));
 expect(document.querySelector(".message-resource,.file-resource,.artifact-resource")).toBeNull();
 expect(document.querySelector("a[href^='https://example.test/']")).toBeTruthy();
 expect(document.querySelector("[href*='/z/'],[src*='/z/']")).toBeNull();
 expect(preview).not.toHaveBeenCalled();
 await act(async()=>visible());
 expect(preview).toHaveBeenCalledOnce();
 expect(document.querySelector(".markdown img")?.getAttribute("src")).toBe("blob:image");
 await click("Preview photo");
 expect(document.querySelector("dialog img")?.getAttribute("src")).toBe("blob:image");
 expect(button("More")).toBeTruthy();
 expect(preview).toHaveBeenCalledOnce();
 await click("Back to chat");
 await click("Preview plan");
 expect(document.querySelector("dialog h1")?.textContent).toBe("Heading");
 expect(document.querySelector("dialog")?.textContent).toContain("Mac");
 await act(async()=>root.render(null));
 expect(revoke).toHaveBeenCalledWith("blob:image");
});

const origin="/api/v1/message-resources/";
const page=origin+"w/versions/2";
const photos:ResourceCard={schema:1,kind:"files",id:"pics",rev:1,title:"",items:["first","last","tall"].map(id=>
  ({...file,id,name:id+".png",mime_type:"image/png",preview_kind:"image"}))};
const timeline={initial:510,unit:"kW",points:[
  {minute:480,value:2,image:"first",label:"Start"},{minute:540,value:6,image:"last",label:"End"}]};
const work={version:2,mime_type:"text/html",name:"power.html",size_bytes:1024,timeline,
  canvas:{schema:1,kind:"html",mode:"standalone",assets:[],complete:true}};
const report=`## Output

![Roof](${origin}pics/files/first) ![Garden](${origin}pics/files/last)

Keep this image separate.

![Full capture](${origin}pics/files/tall)

![Power](${page}#cover)

[Now](${page}#time) [Earlier](${page}#at=480)

![Reading](${page}#chart)

[Records](${page}#table) [Current photo](${page}#gallery) [Web page](${page})`;
function article(version=work,streaming=false) {
  const links:ResourceCard[]=[photos,{schema:1,kind:"artifact",id:"w",title:"",rev:2,versions:[version]}];
  const message={role:"assistant",status:"sent",message_id:"turn",content:report,resource_links:links} as import("../api/models").Message;
  return act(async()=>root.render(<MessageResource links={links} canvas={{owner:"u",session:"s",message}}
    client={client} update={()=>{}} nodes={[]} zh={false}><Markdown reply streaming={streaming} content={report}/></MessageResource>));
}
it("groups only adjacent pictures, captions them, and browses the current image without changing the reply",async()=>{
  const revokes=vi.fn();
  vi.stubGlobal("URL",{createObjectURL:()=>"blob:"+preview.mock.calls.length,revokeObjectURL:revokes});
  preview.mockResolvedValue({image:new Blob(),truncated:false});
  await article(work,true);
  await article();
  expect(host.querySelectorAll(".reply-pair")).toHaveLength(1);
  expect(host.querySelectorAll(".reply-pair .inline-result-image")).toHaveLength(2);
  expect(host.querySelector(".reply-pair")?.textContent).toContain("Garden");
  expect(host.querySelector(".reply-pair")?.textContent).not.toContain("Full capture");
  expect(preview).not.toHaveBeenCalled();
  await click("Preview last.png");
  expect(document.querySelector("dialog")?.getAttribute("aria-label")).toBe("last.png");
  expect(button("More")).toBeTruthy();
  await click("Previous image");
  expect(document.querySelector("dialog")?.getAttribute("aria-label")).toBe("first.png");
  expect(button("More")).toBeTruthy();
  await click("Next image");
  expect(document.querySelector("dialog")?.getAttribute("aria-label")).toBe("last.png");
  expect(button("More")).toBeTruthy();
  expect(preview).toHaveBeenCalledTimes(2);
  await click("Back to chat");
  expect(document.querySelector("dialog")).toBeNull();
  await act(async()=>root.render(null));
  expect(revokes).toHaveBeenCalledTimes(2);
});
it("links the chart, readout, table, time jumps and playback without opening a web page",async()=>{
  await article();
  const range=host.querySelector<HTMLInputElement>("input[type=range]")!;
  expect(range?.value).toBe("510");
  expect(host.querySelector(".media-reading")?.textContent).toContain("4");
  expect(host.querySelector(".media-chart")?.textContent).toContain("08:30");
  await act(async()=>Array.from(host.querySelectorAll("button")).find(e=>e.textContent==="Earlier")!.click());
  expect(range.value).toBe("480");
  expect(host.querySelector(".media-reading")?.textContent).toContain("2");
  await act(async()=>Array.from(host.querySelectorAll("button")).find(e=>e.textContent==="Records")!.click());
  expect(host.querySelector(".media-data")?.textContent).toContain("End");
  await act(async()=>host.querySelectorAll<HTMLButtonElement>(".media-data button")[1].click());
  expect(range.value).toBe("540");
  expect(host.querySelector(".media-chart")?.textContent).toContain("09:00");
  await click("Play");
  await click("Pause");
  expect(+range.value).toBeLessThan(540);
  expect(document.querySelector("iframe,dialog,script")).toBeNull();
  expect(preview).not.toHaveBeenCalled();
  expect(bytes).not.toHaveBeenCalled();
  await act(async()=>Array.from(host.querySelectorAll("button")).find(e=>e.textContent==="Current photo")!.click());
  expect(document.querySelector("dialog")?.getAttribute("aria-label")).toBe("first.png");
  expect(button("More")).toBeTruthy();
});
it("labels the scriptless fallback when the work is readable but its interactive host is unavailable",async()=>{
  vi.stubGlobal("ResizeObserver",class {observe(){} disconnect(){}});
  bytes.mockResolvedValueOnce(new TextEncoder().encode("<p>Report</p><script>throw 1</script>"));
  await article();
  await act(async()=>Array.from(host.querySelectorAll("button")).find(e=>e.textContent==="Web page")!.click());
  const page=document.querySelector<HTMLIFrameElement>("dialog iframe")!;
  expect(page.getAttribute("sandbox")).toBe("");
  expect(page.srcdoc).not.toContain("<script");
  expect(document.querySelector("dialog [role=status]")?.textContent).toContain("Static preview");
  await click("More");
  expect(document.querySelector(".agent-menu button")?.textContent).toBe("Download");
  await click("Back to chat");
  expect(document.querySelector("dialog")).toBeNull();
});
it("falls back to a real link when timed metadata or referenced images are unavailable",async()=>{
  for(const points of [[],timeline.points.slice().reverse(),[{...timeline.points[0],image:"forged"},timeline.points[1]]]){
    await article({...work,timeline:{...timeline,points}});
    expect(host.querySelector("input[type=range],.media-chart,iframe,script")).toBeNull();
    expect(button("Preview power.html")).toBeTruthy();
    expect(preview).not.toHaveBeenCalled();
  }
});

it("keeps a large inline image in the full-screen preview only",async()=>{
  const revoke=vi.fn(),observe=vi.fn();
  vi.stubGlobal("IntersectionObserver",class {observe=observe;disconnect(){}});
  vi.stubGlobal("URL",{createObjectURL:()=>"blob:large",revokeObjectURL:revoke});
  preview.mockResolvedValueOnce({image:new Blob(["x"],{type:"image/png"}),truncated:false});
  const item={...file,name:"large.png",preview_kind:"image" as const,mime_type:"image/png",size_bytes:3*1024**2};
  const card:ResourceCard={schema:1,id:"r",rev:1,kind:"files",title:"plan",items:[item]};
  await act(async()=>root.render(<MessageResource links={[card]} client={client} update={()=>{}} nodes={[]} zh={false}>
     <Markdown reply content={"![图](/api/v1/message-resources/r/files/f)"}/></MessageResource>));
  expect(observe).not.toHaveBeenCalled();
  expect(preview).not.toHaveBeenCalled();
  await click("Preview large");
  expect(document.querySelector("dialog img")?.getAttribute("src")).toBe("blob:large");
  await click("Back to chat");
  expect(revoke).toHaveBeenCalledWith("blob:large");
  expect(host.querySelector("img")).toBeNull();
});
