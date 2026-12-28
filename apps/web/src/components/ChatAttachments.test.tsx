// @vitest-environment jsdom
vi.mock("../api/mode",()=>({isPreviewMode:()=>true}));
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {fixtureHosts} from "../hostFixture";
import {api as workspaceApi} from "../api";
import { DraftLocalFiles, MessageLocalFiles } from "./ChatLocalFiles";
import { TopicsContext, useTopics } from "../api/topics";
import { BotView } from "./BotView";
import { useChatDrafts, type LocalFileDraft } from "../api/chatDrafts";
import { PastedText, useAttachmentDrafts } from "../api/attachmentDrafts";
import { createPreviewApi } from "../api/preview";
import { quotaErrorMessage, quotaExceededCode } from "../api/storage";
import { previewSeed } from "../api/seed";
import type { Attachment, Workspace } from "../api/models";

let host: HTMLDivElement, root: Root;
let createUrl: ReturnType<typeof vi.fn>, revokeUrl: ReturnType<typeof vi.fn>;
beforeEach(()=>{
  (globalThis as typeof globalThis & {IS_REACT_ACT_ENVIRONMENT:boolean}).IS_REACT_ACT_ENVIRONMENT=true;
  sessionStorage.clear();
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  HTMLElement.prototype.scrollTo=()=>{};
  vi.stubGlobal("matchMedia",vi.fn(()=>({matches:false,addEventListener:()=>{},removeEventListener:()=>{}})));
  createUrl=vi.fn(()=>"blob:attachment-preview-"+Math.random());revokeUrl=vi.fn();
  URL.createObjectURL=createUrl;URL.revokeObjectURL=revokeUrl;
  host=document.createElement("div");document.body.append(host);root=createRoot(host);
});
afterEach(()=>{act(()=>root.unmount());host.remove();vi.restoreAllMocks();vi.unstubAllGlobals();expect(document.querySelector("dialog")).toBeNull();});

const scope={target_node_id:"node-mac",user_id:"user-owner",bot_id:"bot-orange",session_id:"session-architecture"};
const photo=new File(["png"],"shot.png",{type:"image/png"});
const doc=new File(["text attachment"],"notes.txt",{type:"text/plain"});
const button=(label:string)=>host.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
function paste(file:File) {
  const event=new Event("paste",{bubbles:true,cancelable:true});
  Object.defineProperty(event,"clipboardData",{value:{items:[{kind:"file",type:file.type,getAsFile:()=>file}],files:[file]}});
  host.querySelector("textarea")!.dispatchEvent(event);
}
function drop(file:File) {
  const event=new Event("drop",{bubbles:true,cancelable:true});Object.defineProperty(event,"dataTransfer",{value:{files:[file]}});
  host.querySelector(".composer")!.dispatchEvent(event);
}

it("opens a multi-file picker, pastes and drops files, cancels drafts, sends only an image, previews in the portal and frees storage on session deletion",async()=>{
  const data=new Map<string,string>(),api=createPreviewApi({getItem:k=>data.get(k)||null,setItem:(k,v)=>{data.set(k,v);}},0);
  const sendSpy=vi.fn(),notify=vi.fn(),seed=previewSeed();
  Object.assign(workspaceApi,{hosts:fixtureHosts(seed)});
  vi.stubGlobal("ResizeObserver",class {observe(){} disconnect(){}});
  function Harness() {
    const [state,setState]=useState<Workspace>(seed);
    const session=state.sessions.find(s=>s.session_id===scope.session_id);
    const drafts=useAttachmentDrafts(api,state,()=>{void api.load().then(setState);},notify);
    async function send(content:string,_agent:string,_dispatch?:boolean,attachments:Attachment[]=[]){
      sendSpy(content,attachments,_dispatch);setState(await api.send({session_id:scope.session_id,content,agent_id:"",attachment_ids:attachments.map(a=>a.id)},()=>{}));drafts.consume(attachments);return true;
    }
    const topics={...useTopics(),page:async()=>({items:session?[{...session,is_main:false,topic_status:"active" as const}]:[],has_more:false})};
    return <TopicsContext.Provider value={topics}><BotView state={state} bot={seed.bots[0]} session={session} composerDraft={useChatDrafts(scope.user_id).composer(scope.session_id)} sessions={state.sessions.filter(s=>s.bot_id===scope.bot_id)} selectSession={()=>{}} cancelWorker={async()=>true} cancelCollaboration={async()=>true} mutate={async action=>{setState(await api.mutate(action));return true;}} send={send} outbox={[]} retryLocal={()=>{}} chatOperation={async action=>{setState(await api.mutate(action));return true;}} attachmentApi={api} attachmentDrafts={drafts.forScope(scope)} draftSessionIds={drafts.drafts.map(d=>d.session_id)} uploadFiles={files=>drafts.add(files,scope)} removeAttachment={draft=>void drafts.remove(draft)} attachmentError={notify} openList={()=>{}} openNode={()=>{}} panel panelLayout="inline" requestDeleteMember={()=>{}} setPanel={()=>{}}/></TopicsContext.Provider>;
  }
  await act(async()=>root.render(<Harness/>));
  const input=host.querySelector("textarea")!;
  for(const count of [1999,2000,2001,2002]){
    const text="😀".repeat(count-4)+"中\r\n ";
    const event=new Event("paste",{bubbles:true,cancelable:true});
    Object.defineProperty(event,"clipboardData",{value:{files:[],getData:()=>text}});
    await act(async()=>{input.dispatchEvent(event);});
    expect(event.defaultPrevented).toBe(count>2000);
    expect(input.value).toBe("");
    if(count>2000){
      const attachments=(await api.load()).sessions.find(s=>s.session_id===scope.session_id)!.draft_attachments!;
      expect(attachments).toHaveLength(count-2000);
      expect(host.querySelector(".draft-attachment .resource-name")?.lastChild?.textContent).toBe(".txt");
      const file=await api.attachmentContent(attachments.at(-1)!.id);
      expect(file.size).toBe(new TextEncoder().encode(text).length);
      expect(await new Promise(resolve=>{const reader=new FileReader();reader.onload=()=>resolve(reader.result);reader.readAsText(file);})).toBe(text);
    }
  }
  for(const remove of host.querySelectorAll<HTMLButtonElement>(".draft-attachment-remove"))await act(async()=>remove.click());
  const fileInput=host.querySelector<HTMLInputElement>('input[type="file"]')!;
  expect(fileInput.multiple).toBe(true);
  const picker=vi.spyOn(fileInput,"click");act(()=>button("添加附件").click());expect(picker).toHaveBeenCalledOnce();
  Object.defineProperty(fileInput,"files",{value:[doc]});
  await act(async()=>fileInput.dispatchEvent(new Event("change",{bubbles:true})));
  expect(host.querySelector(".draft-attachments")?.textContent).toContain("notes.txt");
  const uploaded=(await api.load()).sessions.find(s=>s.session_id===scope.session_id)!.draft_attachments![0];
  expect(await api.attachmentContent(uploaded.id)).toBe(doc);
  await act(async()=>button("移除附件 notes.txt").click());
  expect(host.querySelector(".draft-attachments")).toBeNull();
  await expect(api.attachmentContent(uploaded.id)).rejects.toThrow();
  await act(async()=>paste(photo));
  expect(host.querySelector(".draft-attachment img")?.getAttribute("src")).toMatch(/^blob:/);
  await act(async()=>drop(doc));
  expect(host.querySelectorAll(".draft-attachment")).toHaveLength(2);
  await act(async()=>button("移除附件 notes.txt").click());
  expect(button("发送消息").disabled).toBe(false);
  await act(async()=>button("发送消息").click());
  expect(sendSpy).toHaveBeenCalledWith("",[expect.objectContaining({filename:"shot.png",kind:"image"})],false);
  expect(host.querySelector(".draft-attachments")).toBeNull();
  const image=host.querySelector<HTMLButtonElement>('.user-message button[aria-label="预览图片 shot.png"]')!;
  expect(image.querySelector("img")?.getAttribute("src")).toMatch(/^blob:/);
  act(()=>image.click());
  const dialog=document.querySelector("dialog")!;
  expect(dialog.classList.contains("attachment-preview-modal")).toBe(true);
  expect(dialog.parentElement).toBe(document.body);
  expect(dialog.querySelector("img")?.getAttribute("src")).toBe(image.querySelector("img")?.getAttribute("src"));
  expect(dialog.querySelector("[style]")).toBeNull();
  act(()=>dialog.dispatchEvent(new Event("cancel",{cancelable:true})));
  expect(document.querySelector("dialog")).toBeNull();
  await act(async()=>[...host.querySelectorAll<HTMLButtonElement>(".bot-panel .tabs button")].find(b=>b.textContent==="话题")!.click());
  await act(async()=>button("话题操作 架构与技术选型").click());
  await act(async()=>document.querySelector<HTMLButtonElement>(".agent-menu .danger")!.click());
  const confirm=document.querySelector("dialog")!;
  expect(confirm.textContent).toContain("上传的附件和生成的临时文件会一并清理");
  expect(confirm.textContent).toContain("不影响项目代码和另存到其他位置的文件");
  await act(async()=>Array.from(confirm.querySelectorAll("button")).find(b=>b.textContent==="确认删除")!.click());
  await expect(api.attachmentContent(sendSpy.mock.calls[0][1][0].id)).rejects.toThrow();
  expect(host.querySelector(".user-message img")).toBeNull();
  expect(revokeUrl).toHaveBeenCalled();
  expect(notify).not.toHaveBeenCalled();
});

it("discards a late local file selection after switching accounts with the same session ID",()=>{
  let slot!:LocalFileDraft;
  function Harness({account}:{account:string}) {
    slot=useChatDrafts(account).localFiles(scope.session_id);
    return <span>{slot.files.length}</span>;
  }
  act(()=>root.render(<Harness account="first"/>));
  const add=slot.add;
  act(()=>root.render(<Harness account="second"/>));
  expect(add([{device_name:"Desktop",path:"/notes.txt",name:"notes.txt",size_bytes:5,is_directory:false}])).toBeUndefined();
  expect(host.textContent).toBe("0");
});

it("marks and reveals only files on this computer and keeps historical references read-only",()=>{
  const revealLocalFile=vi.fn();
  vi.stubGlobal("skiffDesktop",{isDesktop:true,revealLocalFile});
  const files=["local","remote","cloud"].map(node_id=>({node_id,device_name:node_id,name:"notes.txt",path:"/desk/notes.txt",size_bytes:5,is_directory:false}));
  const draft={files,beginUpload:vi.fn(),add:vi.fn(),remove:vi.fn(),take:vi.fn()};
  act(()=>root.render(<>
    <DraftLocalFiles draft={draft} lang="en" disabled={false} localNodeId="local"/>
    <MessageLocalFiles files={files} lang="en" localNodeId="local" onError={vi.fn()}/>
  </>));
  expect(host.querySelectorAll(".local-file-badge")).toHaveLength(1);
  expect(host.querySelectorAll(".local-file-card")).toHaveLength(3);
  expect(host.querySelectorAll("button.local-file-card")).toHaveLength(1);
  expect(host.querySelector(".local-file-card:last-child .local-file-path")).toBeNull();
  host.querySelector<HTMLButtonElement>("button.local-file-card")!.click();
  expect(revealLocalFile).toHaveBeenCalledExactlyOnceWith(files[0].path,"local");
});

it("does not leave a draft after quota rejection and shows the concise error",async()=>{
  vi.spyOn(navigator, "language", "get").mockReturnValue("zh-CN");
  const seeded=previewSeed();
  const storage=new Map([["skiff.preview.v2",JSON.stringify(seeded)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  vi.spyOn(api,"uploadAttachment").mockRejectedValueOnce(Error(quotaErrorMessage(quotaExceededCode)));
  function Harness(){
    const [notice,setNotice]=useState("");const drafts=useAttachmentDrafts(api,seeded,()=>{},setNotice);
    return <><button onClick={()=>void drafts.add([doc],scope)}>upload</button><span>{notice}</span><span>{drafts.drafts.length}</span></>;
  }
  act(()=>root.render(<Harness/>));await act(async()=>host.querySelector("button")!.click());
  expect(host.textContent).toContain("存储空间不足");expect(host.textContent).toMatch(/0$/);
});

it("cancels an in-flight upload by deleting the object once the server returns its ID",async()=>{
  const data=new Map<string,string>(),api=createPreviewApi({getItem:k=>data.get(k)||null,setItem:(k,v)=>{data.set(k,v);}},0);
  const original=api.uploadAttachment;
  let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;});
  api.uploadAttachment=async(...args)=>{await gate;return original(...args);};
  const deleted=vi.spyOn(api,"deleteAttachment");let pending:Promise<void>|undefined;
  function Harness(){
    const [state,setState]=useState<Workspace>(previewSeed());
    const drafts=useAttachmentDrafts(api,state,()=>{void api.load().then(setState);},()=>{});
    return <><button onClick={()=>{pending=drafts.add([photo],scope);}}>start</button>{drafts.drafts.map(d=><button key={d.key} disabled={d.removing} onClick={()=>void drafts.remove(d)}>{d.removing?"canceling":"cancel"}</button>)}</>;
  }
  act(()=>root.render(<Harness/>));act(()=>host.querySelector("button")!.click());
  expect(host.textContent).toContain("cancel");act(()=>host.querySelectorAll("button")[1].click());
  expect(host.textContent).toContain("canceling");
  await act(async()=>{release();await pending;});
  expect(deleted).toHaveBeenCalledOnce();
  await expect(api.attachmentContent(deleted.mock.calls[0][0])).rejects.toThrow();
  expect(host.querySelectorAll("button")).toHaveLength(1);
});

it("restores server drafts in a fresh composer without a manual execution mode",async()=>{
 const data=new Map<string,string>(),api=createPreviewApi({getItem:k=>data.get(k)||null,setItem:(k,v)=>{data.set(k,v);}},0);
 const attachment=await api.uploadAttachment(doc,scope);expect((await api.load()).sessions.find(s=>s.session_id===scope.session_id)?.draft_attachments).toEqual([attachment]);
 const seed=await api.load();
 function Harness(){const [state,setState]=useState<Workspace>(seed);const drafts=useAttachmentDrafts(api,state,()=>{void api.load().then(setState);},()=>{}),session=state.sessions.find(s=>s.session_id===scope.session_id);
 return <BotView state={state} bot={seed.bots[0]} session={session} composerDraft={useChatDrafts(scope.user_id).composer(scope.session_id)} sessions={state.sessions} selectSession={()=>{}} cancelWorker={async()=>true} cancelCollaboration={async()=>true} mutate={async()=>true} send={async()=>true} outbox={[]} retryLocal={()=>{}} chatOperation={async()=>true} attachmentApi={api} attachmentDrafts={drafts.forScope(scope)} draftSessionIds={drafts.drafts.map(d=>d.session_id)} uploadFiles={files=>drafts.add(files,scope)} removeAttachment={draft=>void drafts.remove(draft)} attachmentError={()=>{}} openList={()=>{}} openNode={()=>{}} panel panelLayout="inline" requestDeleteMember={()=>{}} setPanel={()=>{}}/>;}
 await act(async()=>root.render(<Harness/>));expect(host.querySelector('.draft-attachments')?.textContent).toContain(doc.name);expect(host.querySelector('.composer button[aria-pressed]')).toBeNull();
 await act(async()=>button("移除附件 notes.txt").click());expect(host.querySelector('.draft-attachments')).toBeNull();expect(host.querySelector('.composer button[aria-pressed]')).toBeNull();
});

it("validates files and reserves pending attachment slots before preparing an invisible session",async()=>{
 const state=previewSeed(),data=new Map([["skiff.preview.v2",JSON.stringify(state)]]);
 const api=createPreviewApi({getItem:k=>data.get(k)||null,setItem:(k,v)=>{data.set(k,v);}},0);
 const draftScope={...scope,session_id:"a".repeat(32)},notify=vi.fn();
 let release!:()=>void;
 const gate=new Promise<void>(resolve=>{release=resolve;});
 const prepare=vi.fn(()=>gate.then(()=>api.prepareSession(draftScope.bot_id,draftScope.session_id)));
 const upload=vi.spyOn(api,"uploadAttachment");
 let add!:(files:File[])=>Promise<void>;
 function Harness(){
  const [workspace,setState]=useState<Workspace>(state);
  const drafts=useAttachmentDrafts(api,workspace,()=>void api.load().then(setState),notify);
  add=files=>drafts.add(files,draftScope,prepare);
  return <span>{drafts.forScope(draftScope).length}</span>;
 }
 await act(async()=>root.render(<Harness/>));
 const large=new File(["a"],"large.txt");Object.defineProperty(large,"size",{value:21*1024**2});
 await act(async()=>add([new File([],"empty"),large]));
 expect(prepare).not.toHaveBeenCalled();expect(upload).not.toHaveBeenCalled();
 let pending!:Promise<void>;
 await act(async()=>{pending=add([doc]);});
 expect(host.textContent).toBe("1");expect(upload).not.toHaveBeenCalled();
 expect((await api.load()).sessions.some(s=>s.session_id===draftScope.session_id)).toBe(false);
 await act(async()=>{release();await pending;});
 expect(upload).toHaveBeenCalledOnce();expect(host.textContent).toBe("1");
 expect((await api.load()).sessions.find(s=>s.session_id===draftScope.session_id)?.draft_attachments).toHaveLength(1);
});

it("retains failed pasted text and retries with the same upload identity",async()=>{
  const api=createPreviewApi({getItem:()=>null,setItem:()=>{}},0);
  const upload=vi.spyOn(api,"uploadAttachment").mockRejectedValueOnce(Error("offline"));
  const seed=previewSeed();
  seed.bots.find(b=>b.bot_id===scope.bot_id)!.host_node_id=scope.target_node_id;
  const file=new PastedText("界".repeat(2001));
  let drafts!:ReturnType<typeof useAttachmentDrafts>;
  function Harness(){drafts=useAttachmentDrafts(api,seed,()=>{},()=>{});return null;}
  await act(async()=>root.render(<Harness/>));
  await act(async()=>drafts.add([file],scope));
  expect(drafts.drafts[0]?.file).toBe(file);
  await act(async()=>drafts.drafts[0].retry!());
  expect(upload).toHaveBeenCalledTimes(2);
  expect(upload.mock.calls[0][1]?.client_upload_id).toBe(upload.mock.calls[1][1]?.client_upload_id);
});

it("clears only the confirmed preview uploads, retaining message names and rejecting stale sizes",async()=>{
  const data=new Map<string,string>(),api=createPreviewApi({getItem:k=>data.get(k)||null,setItem:(k,v)=>{data.set(k,v);}},0);
  const session=(await api.load()).sessions.find(s=>s.bot_id===scope.bot_id && s.is_main)!;
  const target={...scope,session_id:session.session_id};
  const cache=api.sessionCache!;
  const image=await api.uploadAttachment(photo,target);
  await api.send({session_id:session.session_id,content:"正文",agent_id:"",attachment_ids:[image.id]},()=>{});
  const old=await cache.get(session);
  const draft=await api.uploadAttachment(doc,target);
  await expect(cache.clear(session,old.version)).rejects.toMatchObject({code:"SESSION_CACHE_CHANGED"});
  const info=await cache.get(session);
  expect(info.size_bytes).toBe(photo.size+doc.size);
  await cache.clear(session,info.version);
  for(const file of [image,draft])await expect(api.attachmentContent(file.id)).rejects.toThrow();
  const row=(await api.load()).sessions.find(s=>s.session_id===session.session_id)!;
  expect(row.draft_attachments).toEqual([]);
  expect(row.messages.find(m=>m.content==="正文")?.attachments?.[0]).toMatchObject({filename:"shot.png",cleared:true});
  expect((await cache.get(session)).size_bytes).toBe(0);
});
