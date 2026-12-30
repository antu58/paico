// @vitest-environment jsdom
import {act} from "react";
import {createRoot, type Root} from "react-dom/client";
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {emptySession} from "../api/sessions";
import {previewSeed} from "../api/seed";
import {canvasSpec} from "../api/canvasHost";
import type {ResourceClient} from "../api/resourceRequests";
import type {Message} from "../api/models";
import {MessageAttachments} from "./ChatAttachments";
import {MessageLocalFiles} from "./ChatLocalFiles";
import {MessageResource} from "./MessageResource";
import {SessionTitles} from "./SessionTitle";
import {BotPanel} from "./BotView";
import {AllSessions} from "./SessionList";

let root: Root;
const click = (label:string) => act(async()=>[...document.querySelectorAll("button")].find(b=>b.textContent===label)!.click());
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("ResizeObserver",class {observe(){} disconnect(){}});
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(()=>{
  act(()=>root.unmount());
  document.body.replaceChildren();
  delete window.skiffDesktop;
  vi.unstubAllGlobals();
});

it("keeps names but never fetches, downloads, reveals or starts a canvas for cleared files",async()=>{
  const api={attachmentContent:vi.fn(async()=>new Blob())};
  const client={current:vi.fn(()=>true),files:vi.fn(async()=>({items:[]}))} as unknown as ResourceClient;
  const reveal=vi.fn(), onError=vi.fn();
  window.skiffDesktop={isDesktop:true,revealLocalFile:reveal} as unknown as typeof window.skiffDesktop;
  const file={name:"预算.py",size_bytes:82,mime_type:"text/plain",node_id:"pc",device_name:"Desk"};
  const attachment={filename:"照片.png",id:"a",mime_type:"image/png",size_bytes:123,kind:"image" as const,cleared:true};
  const card={schema:1 as const,id:"r",rev:2,title:"临时网页",kind:"artifact" as const,status:"cleared" as const,
    versions:[{version:1,name:"预览.html",size_bytes:120,mime_type:"text/html",canvas:{schema:1,kind:"html",mode:"standalone",complete:true,assets:[]}}]};
  const message:Message={message_id:"r",role:"assistant",status:"sent",created_at:"",content:card.title,resource_card:card};
  const props={zh:true,client,update:vi.fn(),nodes:[]};
  await act(async()=>root.render(<>
    <MessageAttachments api={api} onError={onError} attachments={[attachment,{...attachment,id:"b",filename:"笔记.txt",kind:"file"}]}/>
    <MessageLocalFiles lang="zh" onError={onError} localNodeId="pc" files={[{...file,path:"",is_directory:false,cleared:true}]}/>
    <MessageResource {...props} card={card}/>
    <MessageResource {...props} card={{...card,kind:"files",items:[{...file,name:"摘要.pdf",id:"d",status:"cleared"}]}}/>
  </>));
  for(const name of ["照片.png","笔记.txt","预算.py","预览.html","摘要.pdf"])expect(document.body.textContent).toContain(name);
  expect(document.body.textContent?.match(/文件已清理/g)).toHaveLength(5);
  expect(document.querySelector("button,img,a,iframe")).toBeNull();
  expect(canvasSpec(message)).toBeUndefined();
  for(const action of [api.attachmentContent,client.current,client.files,reveal,onError])expect(action).not.toHaveBeenCalled();
});

it("opens the topic list from Pai info and never deletes Main",async()=>{
  const state=previewSeed(), bot=state.bots[0].bot_id;
  const main={...emptySession("main",bot,"主会话"),is_main:true,last_message_preview:"hi"};
  const topic={...emptySession("topic",bot,"设计"),is_main:false,topic_status:"active" as const,last_message_preview:"原文"};
  const sessionHistory={get:vi.fn(async()=>"one"),clear:vi.fn().mockRejectedValueOnce({code:"TOPIC_BUSY"}).mockResolvedValue({pending:true,history_cleared_through:3})};
  const api={sessionHistory,generateChatSessionTitle:vi.fn(),updateChatSession:vi.fn()},cleared=vi.fn(),mutate=vi.fn();
  await act(async()=>root.render(<SessionTitles api={api} state={{...state,sessions:[topic,main]}} lang="zh" temporary={()=>false} saved={vi.fn()} cleared={cleared}>
    <BotPanel state={state} bot={state.bots[0]} sessions={[topic,main]} selectedSession={topic.session_id}
      mutate={mutate} close={vi.fn()} requestDeleteMember={vi.fn()}/>
    <AllSessions sessions={[topic]} select={vi.fn()} mutate={mutate}/>
  </SessionTitles>));
  await act(async()=>document.querySelector<HTMLButtonElement>('[aria-label="派派更多操作"]')!.click());
  await click("管理聊天记录与文件");
  expect(sessionHistory.get).not.toHaveBeenCalled();
  const first=document.querySelector<HTMLButtonElement>(".storage-topic")!;
  expect(first.textContent).toContain("主会话");
  await act(async()=>first.click());
  expect(document.querySelector(".storage-view")?.textContent).not.toContain("删除话题");
  expect(document.querySelector(".storage-view")?.textContent).toContain("暂无缓存");
  await act(async()=>document.querySelector<HTMLButtonElement>(".storage-danger")!.click());
  expect(sessionHistory.get).toHaveBeenCalledWith(main);
  expect(document.querySelector("dialog")?.textContent).toContain("离线设备");
  expect(document.activeElement?.textContent).toBe("取消");
  await click("清空记录");
  expect(document.querySelector("dialog")?.textContent).toContain("完成后再试");
  expect(cleared).not.toHaveBeenCalled();
  await click("清空记录");
  expect(sessionHistory.clear).toHaveBeenCalledWith(main,"one");
  expect(cleared).toHaveBeenCalledWith(main,true,3);
  expect(document.querySelector("dialog")).toBeNull();
  await act(async()=>document.querySelector<HTMLButtonElement>(".topic-more")!.click());
  await click("删除话题");
  const dialog=document.querySelector("dialog")?.textContent;
  expect(dialog).toContain("长期记忆");
  expect(dialog).toContain("无法恢复");
  await click("取消");
  expect(mutate).not.toHaveBeenCalled();
});
