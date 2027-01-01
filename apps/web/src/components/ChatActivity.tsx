import { useEffect, useId, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { Monitor, Users, X } from "lucide-react";
import type { Bot } from "../api/models";
import { DialogSurface, Modal } from "./overlays";
import { ChatTasks } from "./Tasks";
import { Avatar } from "./ui";

export type Activity = {
  id: string;
  stop: () => Promise<unknown>;
  kind: "device" | "collaboration";
  name: string;
  status: string;
  peer?: Bot;
  title?: string;
  started?: number;
  open?: () => void;
};

function DeviceTime({item,zh}:{item: Activity;zh:boolean}) {
  const [now,tick]=useState(Date.now);
  useEffect(()=>{
    if (!item.started) return;
    const timer=window.setTimeout(()=>tick(Date.now()),1000);
    return ()=>clearTimeout(timer);
  },[now,item.started]);
  if (!item.started) return <time>{item.status==="queued"?zh?"排队中":"Queued":"—"}</time>;
  const seconds=Math.max(0,Math.floor((now-item.started)/1000));
  const hours=Math.floor(seconds/3600);
  return <time>{[...(hours?[hours]:[]),Math.floor(seconds/60)%60,seconds%60].map(n=>String(n).padStart(2,"0")).join(":")}</time>;
}

type Props = ComponentProps<typeof ChatTasks> & {
  author:string; children:ReactNode; items:Activity[]; disabled:boolean;
  topics:(close:()=>void)=>ReactNode;
};

function ActivityRow({item,zh,disabled,close}: {item:Activity;zh:boolean;disabled:boolean;close:()=>void}) {
  const [confirm,setConfirm]=useState(false);
  const [pending,setPending]=useState(false);
  const device=item.kind==="device";
  const label=device ? (zh?"停止 "+item.name+" 执行":"Stop "+item.name+" execution")
    : (zh?"停止与"+item.name+"的协作":"Stop collaboration with "+item.name);
  const content=<><strong title={item.name}>{item.name}</strong>{item.title && <small title={item.title}>{item.title}</small>}</>;
  const dismiss=()=>setConfirm(false);
  return <div className="chat-hub-row" data-kind={item.kind}>
    {device ? <Monitor size={20} aria-hidden/> : item.peer ? <Avatar bot={item.peer} size={28}/> : <Users size={20} aria-hidden/>}
    {item.open ? <button className="runtime-title" onClick={()=>{close();item.open?.();}}>{content}</button> : <span>{content}</span>}
    {device ? <DeviceTime item={item} zh={zh}/> : <small>{item.status==="queued" ? (zh?"排队中":"Queued") : (zh?"协作中":"Collaborating")}</small>}
    <button className="runtime-stop" title={label} aria-label={label} disabled={disabled || pending} onClick={()=>setConfirm(true)}>
      <span aria-hidden/>
    </button>
    {confirm && <Modal className="chat-stop" title={label} close={dismiss} closeLabel={zh?"关闭":"Close"} dismissible={!pending}
      footer={<div className="actions justify-end">
        <button className="secondary" disabled={pending} onClick={dismiss}>{zh?"取消":"Cancel"}</button>
        <button className="danger" disabled={disabled || pending} onClick={async()=>{
          setPending(true);
          try { await item.stop(); } finally { setPending(false);dismiss(); }
        }}>{zh?"确认停止":"Confirm stop"}</button>
      </div>}>
      {device ? (zh?"将停止当前会话在这台设备上运行和排队的工作。":"Stop running and queued work on this device in this chat.")
        : item.title || (zh?"停止本次协作？":"Stop this collaboration?")}
    </Modal>}
  </div>;
}

export function ChatActivity({author,children,items,topics,disabled,...tasks}:Props) {
  const zh=tasks.lang==="zh";
  const labels=zh?["会话","进行中","任务"]:["Chats","In progress","Tasks"];
  const [tab,select]=useState<number|null>(null);
  const avatar=useRef<HTMLButtonElement>(null);
  const opener=useRef<HTMLButtonElement>(null);
  const id=useId();
  const active=items.length>0;
  const launch=(event:React.MouseEvent<HTMLButtonElement>)=>{
    opener.current=event.currentTarget;
    opener.current.focus({preventScroll:true});
    select(active?1:0);
  };
  const close=()=>select(null);
  useLayoutEffect(()=>select(null),[tasks.session?.session_id]);
  useLayoutEffect(()=>{
    if(tab===null && opener.current && !opener.current.isConnected)avatar.current?.focus({preventScroll:true});
    if(tab===null)opener.current=null;
  },[tab]);
  const title=zh?"活动":"Activity";
  return <>
    <button type="button" className="chat-avatar-entry" ref={avatar} aria-haspopup="dialog" aria-expanded={tab!==null}
      aria-label={author+" · "+labels[active?1:0]} onClick={launch}>{children}<strong className="sr-only">{author}</strong></button>
    {active && <button type="button" className="chat-signal" aria-haspopup="dialog" aria-expanded={tab!==null}
      onClick={launch}><span>{labels[1]}<i aria-hidden/></span></button>}
    {tab!==null && <DialogSurface className="chat-hub" label={title} close={close}>
      <header>
        <h2>{title}</h2>
        <button className="icon-button" aria-label={zh?"关闭":"Close"} onClick={close}><X size={18}/></button>
      </header>
      <div role="tablist" aria-label={author}>
          {labels.map((label,index)=><button key={index} role="tab" id={id+index} aria-controls={id}
            aria-selected={tab===index} tabIndex={tab===index?0:-1} onClick={()=>select(index)}
            onKeyDown={event=>{
              const next=event.key==="ArrowRight"?(index+1)%3:event.key==="ArrowLeft"?(index+2)%3:
                event.key==="Home"?0:event.key==="End"?2:null;
              if(next===null)return;
              event.preventDefault();
              document.getElementById(id+next)?.focus();
              select(next);
            }}>{label}</button>)}
      </div>
      <div key={tab} role="tabpanel" id={id} aria-labelledby={id+tab} tabIndex={0}>
        {tab===0 ? topics(close) : tab===2 ? <ChatTasks {...tasks}
          openTask={tasks.openTask && (task=>{close();tasks.openTask?.(task);})}/> :
          !active ? <p className="sessions-empty muted">{zh?"暂无进行中的活动":"No work in progress"}</p> :
          items.map(item=><ActivityRow key={item.kind+item.id} {...{item,zh,disabled,close}}/>)}
      </div>
    </DialogSurface>}
  </>;
}
