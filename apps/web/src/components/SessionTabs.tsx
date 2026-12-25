import { useLayoutEffect, useRef } from "react";
import { X } from "lucide-react";
import type { Bot, Session } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { sessionDisplayTitle } from "../api/sessions";
import { useTitleMenu } from "./SessionTitle";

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
    const rail = strip.current!;
    const wheel = (e:WheelEvent) => {
      if (e.ctrlKey || e.shiftKey || Math.abs(e.deltaX)>=Math.abs(e.deltaY) || rail.scrollWidth<=rail.clientWidth) return;
      e.preventDefault();
      rail.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? rail.clientWidth : 1);
    };
    rail.addEventListener("wheel",wheel,{passive:false});
    // A clipped tab must not leave a detached close button beside Main.
    const observer = typeof IntersectionObserver === "undefined" ? null : new IntersectionObserver(entries=>{
      for (const entry of entries) {
        entry.target.parentElement?.toggleAttribute("data-clipped", !entry.isIntersecting);
      }
    }, {root:rail, rootMargin:"0px 0px 0px -12px"});
    rail.querySelectorAll(".session-tab-select").forEach(button=>observer?.observe(button));
    return () => {
      rail.removeEventListener("wheel",wheel);
      observer?.disconnect();
    };
  }, [tabIds]);
  function tab(session:Session, index:number) {
    const id=session.session_id, active=id===activeId;
    const title=sessionDisplayTitle(session,lang);
    const label=memberDisplayName(bot,lang)+" · "+title;
    const dismiss = () => {
      restoreFocus.current=true;
      close(id);
    };
    return <div key={id} className={"session-tab"+(active?" active":"")} title={label}
      onContextMenu={event=>titleMenu(session,event)}>
      <button type="button" role="tab" aria-selected={active} tabIndex={active?0:-1} aria-label={label}
        className="session-tab-select" onClick={()=>select(id)} onKeyDown={event=>{
          if(event.altKey || event.metaKey || event.ctrlKey)return;
          if(event.key==="Delete" && !session.is_main){event.preventDefault();dismiss();return;}
          const next=event.key==="Home"?0:event.key==="End"?tabs.length-1:
            event.key==="ArrowLeft"?(index+tabs.length-1)%tabs.length:event.key==="ArrowRight"?(index+1)%tabs.length:-1;
          if(next<0)return;
          event.preventDefault();
          if(next!==index){restoreFocus.current=true;select(tabs[next].session_id);}
        }}>
        <span className="session-tab-title">{title}</span>
      </button>
      {!session.is_main && <button type="button" className="session-tab-close" aria-label={(zh?"关闭标签 ":"Close tab ")+title}
        title={zh?"关闭标签":"Close tab"} onFocus={event=>{
          if(event.currentTarget.matches(":focus-visible"))
            event.currentTarget.parentElement?.scrollIntoView?.({block:"nearest",inline:"nearest"});
        }} onClick={dismiss}><X size={14}/></button>}
    </div>;
  }
  const start=tabs[0]?.is_main ? 1 : 0;
  return <div className="session-tabs" role="tablist" aria-label={zh?"已打开会话":"Open chats"}>
    {start===1 && tab(tabs[0],0)}
    <div className="topic-tabs" ref={strip}>{tabs.map((s,i)=>i>=start && tab(s,i))}</div>
  </div>;
}
