// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import { NodeActions } from "./NodeActions";
import { p2pFailure, CanceledTransferError, type Transfer } from "../api/nodeCapabilities";
import type { Node } from "../api/models";
const send=vi.hoisted(()=>vi.fn());
vi.mock("../api",()=>({api:{mode:"preview"},nodeApi:{send,activeFor:()=>[]}}));
let host:HTMLDivElement,root:Root,update:(r:Transfer,n?:number)=>void,finish:(r:Transfer)=>void,fail:(error:Error)=>void;
const node:Node={node_id:"target",name:"MacBook Pro",type:"device",device_type:"desktop",agents:[],online:true,supports_file_transfer:true};
const record:Transfer={id:"file",source_node_id:null,target_node_id:node.node_id,file_name:"small.txt",file_size:4,sha256:"test",status:"connecting",saved_path:"",error_message:"",created_at:"2026-12-07T00:00:00Z"};
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
  host=document.createElement("div");document.body.appendChild(host);root=createRoot(host);
  send.mockImplementation((_file,_node,_source,signal:AbortSignal,callback)=>{update=callback;return new Promise<Transfer>((resolve,reject)=>{finish=resolve;fail=reject;signal.addEventListener("abort",()=>reject(new CanceledTransferError()),{once:true});});});
});
afterEach(()=>{act(()=>root.unmount());host.remove();vi.unstubAllGlobals();vi.restoreAllMocks();});
async function choose(){await act(async()=>{const input=host.querySelector<HTMLInputElement>('input[type="file"]')!;Object.defineProperty(input,"files",{value:[new File(["abcd"],"small.txt")],configurable:true});input.dispatchEvent(new Event("change",{bubbles:true}));});}
const card=()=>host.querySelector<HTMLElement>(".transfer-card");
it.each(["zh","en"] as const)("keeps %s progress and completion visible, emits a single structured result and persists a failure until dismissed",async lang=>{
  const listener=vi.fn();window.addEventListener("skiff:transfer-result",listener);
  try{
    await act(async()=>root.render(<NodeActions node={node} lang={lang}/>));
    expect(card()).toBeNull();expect(host.querySelector(".section")).toBeNull();
    const input=host.querySelector<HTMLInputElement>('input[type="file"]')!;
    const pick=vi.spyOn(input,"click");
    await act(async()=>host.querySelector<HTMLButtonElement>(".node-more")!.click());
    await act(async()=>document.querySelector<HTMLButtonElement>(".node-menu > button")!.click());
    expect(pick).toHaveBeenCalledOnce();expect(document.querySelector(".node-menu")).toBeNull();
    await choose();
    expect(card()?.textContent).toContain(lang==="zh"?"正在校验文件…":"Validating file…");
    await act(async()=>update(record,0));expect(card()?.textContent).toContain(lang==="zh"?"正在建立直连…":"Connecting directly…");
    await act(async()=>update({...record,status:"transferring"},2));expect(card()?.textContent).toContain("50%");expect(card()?.querySelector("progress")?.value).toBe(2);
    await act(async()=>update({...record,status:"transferring"},4));expect(card()?.textContent).toContain("100%");
    await act(async()=>finish({...record,status:"completed",saved_path:"/tmp/small.txt"}));expect(card()?.classList.contains("completed")).toBe(true);expect(listener).toHaveBeenCalledOnce();
    expect(listener.mock.calls[0][0].detail.record.target_name).toBe("MacBook Pro");
    await choose();expect(card()?.classList.contains("validating")).toBe(true);
    await act(async()=>fail(Error(p2pFailure)));expect(card()?.getAttribute("role")).toBe("alert");expect(card()?.textContent).toContain(lang==="zh"?p2pFailure:"Direct connection failed");expect(listener).toHaveBeenCalledOnce();
    await act(async()=>card()?.querySelector("button")?.click());expect(card()).toBeNull();
    await choose();await act(async()=>card()?.querySelector("button")?.click());expect(card()).toBeNull();expect(listener).toHaveBeenCalledOnce();
  }finally{window.removeEventListener("skiff:transfer-result",listener);}
});

it("only exposes online supported actions and owned device removal in a compact menu",async()=>{
  const remove=vi.fn(),rename=vi.fn();
  const rich={...node,supports_terminal:true,supports_remote_desktop:true};
  const draw=(n:Node)=>act(async()=>root.render(<NodeActions key={n.node_id+String(n.online)+n.type+String(n.owned)} node={n} lang="en" onDelete={remove} onRename={rename}/>));
  const open=()=>act(async()=>host.querySelector<HTMLButtonElement>(".node-more")!.click());
  const items=()=>[...document.querySelectorAll(".node-menu > button")].map(b=>b.textContent);
  await draw(rich);await open();expect(items()).toEqual(["Send file","Open terminal","Remote desktop","Rename device","Delete device"]);
  expect(document.querySelector(".node-menu-divider")).not.toBeNull();
  expect(document.querySelector(".node-menu > button.danger")?.textContent).toBe("Delete device");
  await act(async()=>document.querySelector<HTMLButtonElement>(".node-menu > button.danger")!.click());
  expect(remove).toHaveBeenCalledOnce();expect(document.querySelector(".node-menu")).toBeNull();
  await draw({...rich,online:false});await open();expect(items()).toEqual(["Rename device","Delete device"]);expect(document.querySelector(".node-menu-divider")).not.toBeNull();
  await draw({...rich,owned:false});expect(host.querySelector(".node-more")).toBeNull();
  await draw({...rich,device_type:"browser",ephemeral:true,supports_file_transfer:false,supports_terminal:false,supports_remote_desktop:false});expect(host.querySelector(".node-more")).toBeNull();
  await draw({...rich,type:"cloud"});expect(host.querySelector(".node-more")).toBeNull();
  await draw({...rich,online:false});await open();
  await act(async()=>document.querySelector<HTMLButtonElement>(".node-menu > button")!.click());
  expect(rename).toHaveBeenCalledOnce();
});
