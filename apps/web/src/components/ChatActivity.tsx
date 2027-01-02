import { useEffect, useId, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode, type RefObject } from "react";
import { Monitor, Users, X } from "lucide-react";
import type { Bot, Session } from "../api/models";
import { DialogSurface, Modal } from "./overlays";
import { ChatTasks } from "./Tasks";
import { PaiMotion } from "./PaiMotion";
import type { Motion } from "./jelly/motion";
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
  author:string; portrait:ComponentProps<typeof PaiMotion>; items:Activity[]; disabled:boolean;
  scroll:RefObject<HTMLDivElement|null>;
  topics:(close:()=>void)=>ReactNode;
  desktopSessions?:Session[];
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

// The overlay is a sibling of the transcript. Forward vertical gestures
// starting on a control; outside the controls the browser scrolls natively.
function usePortraitGesture(scroll:Props["scroll"],session?:string){
  const motion=useRef<Motion|null>(null);
  const touch=useRef<{id:number;x:number;y:number;top:number;outside:boolean;axis?:"x"|"y"}>(undefined);
  const skipClick=useRef<number|null>(null);
  const pending=useRef<number>(undefined);
  const cancel=()=>clearTimeout(pending.current);
  useLayoutEffect(()=>cancel,[session]);
  function release(event:React.PointerEvent<HTMLButtonElement>){
    const start=touch.current;
    if(start?.id!==event.pointerId)return;
    if(start.axis==="x")motion.current?.drag(0,0);
    skipClick.current=event.type==="pointerup" && (start.outside || start.axis)?start.id:null;
    touch.current=undefined;
  }
  const handlers={
    onWheel(event:React.WheelEvent){
      if(!event.ctrlKey && !event.shiftKey && scroll.current)
        scroll.current.scrollTop+=event.deltaY*(event.deltaMode===1?16:event.deltaMode===2?scroll.current.clientHeight:1);
    },
    onPointerDown(event:React.PointerEvent<HTMLButtonElement>){
      if(!event.isPrimary || event.button!==0)return;
      cancel();
      const {pointerId:id,clientX:x,clientY:y,currentTarget:button}=event;
      // Chrome can snap a nearby touch to the button and move the click inside it.
      // Hit-test the original point; a snapped gesture can still scroll the transcript.
      const outside=event.pointerType==="touch" && !button.contains(document.elementFromPoint(x,y));
      skipClick.current=null;
      touch.current={id,x,y,outside,top:scroll.current?.scrollTop??0};
      if(!outside)button.setPointerCapture(id);
    },
    onPointerMove(event:React.PointerEvent<HTMLButtonElement>){
      const start=touch.current;
      if(!start || start.id!==event.pointerId)return;
      const dx=event.clientX-start.x,dy=event.clientY-start.y;
      if(!start.axis && Math.hypot(dx,dy)>4)start.axis=!start.outside && Math.abs(dx)>Math.abs(dy)?"x":"y";
      if(start.axis==="y" && scroll.current)scroll.current.scrollTop=start.top-dy;
      if(start.axis==="x" && event.currentTarget.classList.contains("chat-avatar-entry"))
        motion.current?.drag(dx,dy);
    },
    onPointerUp:release,onPointerCancel:release,onLostPointerCapture:release,
  };
  return {handlers,motion,skipClick,pending,cancel};
}

export function ChatActivity({author,portrait,scroll,items,topics,disabled,desktopSessions,...tasks}:Props) {
  const zh=tasks.lang==="zh";
  const labels=zh?["会话","进行中","任务"]:["Chats","In progress","Tasks"];
  const [tab,select]=useState<number|null>(null);
  const avatar=useRef<HTMLButtonElement>(null);
  const opener=useRef<HTMLButtonElement>(null);
  const id=useId();
  const active=items.length>0;
  const {handlers,motion,skipClick,pending,cancel}=usePortraitGesture(scroll,tasks.session?.session_id);
  const busy=useRef(active);
  busy.current=active;
  const launch=(event:React.MouseEvent<HTMLButtonElement>)=>{
    const skip=skipClick.current;
    skipClick.current=null;
    if(event.detail && skip!==null && (!("pointerId" in event.nativeEvent) || event.nativeEvent.pointerId===skip))return;
    cancel();
    const button=event.currentTarget;
    const open=()=>{
      if(!button.isConnected || document.hidden)return;
      opener.current=button;
      button.focus({preventScroll:true});
      select(busy.current?1:0);
    };
    if(event.detail && button===avatar.current && motion.current){
      motion.current.poke();
      pending.current=window.setTimeout(open,145);
    }else open();
  };
  const close=()=>select(null);
  useLayoutEffect(()=>select(null),[tasks.session?.session_id]);
  useLayoutEffect(()=>{
    if(tab===null && opener.current && !opener.current.isConnected)avatar.current?.focus({preventScroll:true});
    if(tab===null)opener.current=null;
  },[tab]);
  const title=zh?"活动":"Activity";
  // Keep the same content viewport when changing tabs, even on an empty page.
  const panelHeight=tab!==null && desktopSessions ? Math.min(327,Math.max(
    141, 20+58*items.length, 20+55+44*desktopSessions.filter(s=>s.topic_status==="active").length,
  )) : undefined;
  return <>
    <button type="button" className="chat-avatar-entry" ref={avatar} {...handlers} aria-haspopup="dialog" aria-expanded={tab!==null}
      aria-label={author+" · "+labels[active?1:0]} onClick={launch}><PaiMotion {...portrait} control={motion}/><strong className="sr-only">{author}</strong></button>
    {active && <button type="button" className="chat-signal" {...handlers} aria-haspopup="dialog" aria-expanded={tab!==null}
      onClick={launch}><span>{labels[1]}<i aria-hidden/></span></button>}
    {tab!==null && <DialogSurface className={panelHeight ? "chat-hub compact-hub" : "chat-hub"} label={title} close={close}>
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
      <div key={tab} style={{height:panelHeight}} role="tabpanel" id={id} aria-labelledby={id+tab} tabIndex={0}>
        {tab===0 ? topics(close) : tab===2 ? <ChatTasks {...tasks}
          openTask={tasks.openTask && (task=>{close();tasks.openTask?.(task);})}/> :
          !active ? <p className="sessions-empty muted">{zh?"暂无进行中的活动":"No work in progress"}</p> :
          items.map(item=><ActivityRow key={item.kind+item.id} {...{item,zh,disabled,close}}/>)}
      </div>
    </DialogSurface>}
  </>;
}
