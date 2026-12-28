import { useLayoutEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import type { Bot, Session } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { sessionDisplayTitle } from "../api/sessions";
import { Popover } from "./overlays";
import { TopicStatusAction } from "./TopicStatusAction";
import { ClearCacheAction, EditTitleAction, useTitleMenu } from "./SessionTitle";

export function SessionTabs({lang, bot, tabs, activeId, select, close}: {
  lang: "zh" | "en";
  bot: Bot;
  tabs: Session[];
  activeId?: string;
  select: (id:string)=>void;
  close: (id:string)=>void;
}) {
  const zh = lang === "zh";
  const titleMenu = useTitleMenu();
  const [menuId,setMenuId] = useState<string>();
  const menu=tabs.find(s=>s.session_id===menuId);
  const anchor=useRef<HTMLButtonElement>(null);
  const press=useRef<number>(undefined);
  const cancelPress=()=>clearTimeout(press.current);
  const hide=()=>setMenuId(undefined);
  function show(button:HTMLButtonElement,id:string) {
    cancelPress();
    anchor.current=button;
    setMenuId(id);
  }
  const strip = useRef<HTMLDivElement>(null);
  const restoreFocus = useRef(false);
  const tabIds = JSON.stringify(tabs.map(s=>s.session_id));
  useLayoutEffect(() => {
    const rail = strip.current!;
    const active = rail.parentElement!.querySelector<HTMLButtonElement>('[aria-selected="true"]');
    if (restoreFocus.current) {
      restoreFocus.current = false;
      active?.focus({preventScroll:true});
    }
    const reveal = () => rail.querySelector(".active")?.scrollIntoView?.({block:"nearest",inline:"nearest"});
    reveal();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(reveal);
    observer.observe(rail);
    return () => observer.disconnect();
  }, [activeId, tabIds]);
  useLayoutEffect(() => {
    hide();
    const rail = strip.current!;
    const wheel = (e:WheelEvent) => {
      if (e.ctrlKey || e.shiftKey || Math.abs(e.deltaX)>=Math.abs(e.deltaY) || rail.scrollWidth<=rail.clientWidth) return;
      e.preventDefault();
      rail.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? rail.clientWidth : 1);
    };
    rail.addEventListener("wheel",wheel,{passive:false});
    return () => {
      cancelPress();
      rail.removeEventListener("wheel",wheel);
    };
  }, [tabIds]);
  function tab(session:Session, index:number) {
    const id=session.session_id, active=id===activeId;
    const hasMenu=!session.is_main || (titleMenu?.cache && titleMenu.canOpen(session));
    const title=sessionDisplayTitle(session,lang);
    const label=memberDisplayName(bot,lang)+" · "+title;
    return <div key={id} className={"session-tab"+(active?" active":"")} title={label}>
      <button type="button" role="tab" aria-selected={active} tabIndex={active?0:-1} aria-label={label}
        aria-keyshortcuts={session.is_main ? hasMenu?"Shift+F10":undefined : "Shift+F10 Delete"}
        className="session-tab-select" onClick={()=>{if(!menu)select(id);}}
        onContextMenu={e=>{if(hasMenu){e.preventDefault();show(e.currentTarget,id);}}}
        onPointerDown={e=>{
          if(!hasMenu || e.pointerType==="mouse")return;
          const target=e.currentTarget;
          press.current=window.setTimeout(()=>show(target,id),500);
        }}
        onPointerUp={cancelPress} onPointerCancel={cancelPress} onPointerLeave={cancelPress}
        onKeyDown={event=>{
          if(event.altKey || event.metaKey || event.ctrlKey)return;
          if(hasMenu && (event.key==="ContextMenu" || (event.shiftKey && event.key==="F10"))){
            event.preventDefault();show(event.currentTarget,id);return;
          }
          if(event.key==="Delete" && !session.is_main){event.preventDefault();dismiss(id);return;}
          const next=event.key==="Home"?0:event.key==="End"?tabs.length-1:
            event.key==="ArrowLeft"?(index+tabs.length-1)%tabs.length:event.key==="ArrowRight"?(index+1)%tabs.length:-1;
          if(next<0)return;
          event.preventDefault();
          if(next!==index){restoreFocus.current=true;select(tabs[next].session_id);}
        }}>
        <span className="session-tab-title">{title}</span>
      </button>
      {hasMenu && <button type="button" className="sr-only" tabIndex={-1}
        aria-label={(zh?"话题操作 ":"Topic actions ")+title}
        onClick={e=>show(e.currentTarget.previousElementSibling as HTMLButtonElement,id)}/>}
    </div>;
  }
  function dismiss(id:string) {
    hide();
    restoreFocus.current=true;
    if(tabs.length===2 && tabs[0].is_main)strip.current?.closest(".chat-area")?.querySelector<HTMLElement>(".chat-heading")?.focus({preventScroll:true});
    close(id);
  }
  const start=tabs[0]?.is_main ? 1 : 0;
  return <><div className="session-tabs" role="tablist" aria-label={zh?"已打开会话":"Open chats"}>
    {start===1 && tab(tabs[0],0)}
    <div className="topic-tabs" ref={strip}>{tabs.map((s,i)=>i>=start && tab(s,i))}</div>
  </div>
  {menu && <Popover key={menu.session_id} anchor={anchor} placement="below" close={hide} label={zh?"话题操作":"Topic actions"} className="agent-menu">
    {titleMenu?.canEdit(menu) && <>
      <EditTitleAction session={menu} lang={lang} beforeEdit={hide}/>
      <TopicStatusAction session={menu} lang={lang} done={hide}/>
    </>}
    <ClearCacheAction session={menu} lang={lang} done={hide}/>
    {!menu.is_main && <button type="button" className="edit-title-action session-tab-close" onClick={()=>dismiss(menu.session_id)}>
      <X size={15} aria-hidden/>{zh?"关闭标签":"Close tab"}
    </button>}
  </Popover>}</>;
}
