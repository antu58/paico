import { Popover } from "./overlays";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Archive, ChevronLeft, CircleCheck, MailOpen, MoreHorizontal, Plus, Trash2 } from "lucide-react";
import { SessionChannel } from "./SessionChannel";
import { type Bot, type Session } from "../api/models";
import { sessionDisplayTitle, sessionStatusLabel, sidebarSessionStatus } from "../api/sessions";
import type { Mutate } from "./BotView";

import { SessionStatusRing } from "./SessionStatusRing";
import { DeleteTopicDialog } from "./Storage";
import { EditTitleAction, SessionTitleEditor } from "./SessionTitle";
import { TopicStatusAction, useTopicAction } from "./TopicStatusAction";
import { recoverRead } from "../api/recoverRead";
import { useTopics } from "../api/topics";

type SessionListProps = {
  compact?: boolean;
  sessions: Session[];
  bots?: Bot[];
  selected?: string;
  mutate: Mutate;
  lang?: "zh" | "en";
};

export function TopicPanel({botId,offline,main,onOpened, ...props}: SessionListProps & {
  botId:string;offline?:boolean;main?:{session:Session;open:()=>void};onOpened?:()=>void;
}) {
  const lang = props.lang ?? "zh", zh = lang === "zh";
  const {page,version,create,open} = useTopics();
  const [archived,setArchived] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const location = useRef({top:0,offset:0});
  const archiveButton = useRef<HTMLButtonElement>(null);
  const focusArchive = useRef(false);
  const reveal = useRef(props.selected);
  const seen = useRef(new Set<string>());
  const [offset,setOffset] = useState(0);
  const [creating,setCreating] = useState(false);
  const [rows,setRows] = useState<{items:Session[];has_more:boolean}>();
  const [failed,setFailed] = useState(false);
  const {run,feedback} = useTopicAction(lang);
  useEffect(()=>{
    setFailed(false);
    return recoverRead(()=>page(botId,archived ? "archived" : "active",offset),result=>{
      if(offset && !result.items.length) setOffset(0);
      else if (reveal.current && !archived && result.has_more && result.items.length &&
        props.sessions.some(s=>s.session_id===reveal.current && s.topic_status==="active") &&
        !result.items.some(s=>s.session_id===reveal.current || seen.current.has(s.session_id))) {
        result.items.forEach(s=>seen.current.add(s.session_id));
        setOffset(offset+30);
      } else {
        reveal.current=undefined;
        setRows(result);
      }
    },()=>setFailed(true));
  },[botId,page,version,archived,offset]);
  function show(next:boolean,start:number) {
    if(archived===next && offset===start)return;
    reveal.current=undefined;
    if (next && !archived) location.current={top:list.current?.scrollTop??0,offset};
    focusArchive.current=!!props.compact && archived!==next;
    setRows(undefined);
    setArchived(next);
    setOffset(start);
  }
  useLayoutEffect(()=>{
    if(focusArchive.current){
      archiveButton.current?.focus({preventScroll:true});
      focusArchive.current=false;
    }
    if(rows && !archived && location.current.top && list.current){
      list.current.scrollTop=location.current.top;
      location.current.top=0;
    }
  },[rows,archived]);
  const topics = rows?.items.map(row=>{
    const detail=props.sessions.find(s=>s.session_id===row.session_id && s.bot_id===botId);
    return detail?.topic_status ? detail : row;
  }).filter(row=>row.topic_status===(archived ? "archived" : "active"));
  const createButton=<button type="button" className="new-topic" disabled={offline} title={zh?"新建话题":"New topic"}
    aria-label={zh?"新建话题":"New topic"} onClick={()=>setCreating(true)}>
    <Plus size={16} aria-hidden/>{zh?"新建":"New"}
  </button>;
  const archive=<button className="archive-toggle" ref={archiveButton} onClick={()=>show(true,0)}>
    <Archive size={16} aria-hidden/>{zh?"已归档":"Archived"}
  </button>;
  return <>
    <div className="chat-topics" ref={list}>
      {archived && <button className="archive-toggle" ref={archiveButton} onClick={()=>show(false,location.current.offset)}>
        <ChevronLeft size={16} aria-hidden/>{zh?"已归档":"Archived"}
      </button>}
      {main && !archived && <AllSessions {...props} sessions={[main.session]} select={()=>{main.open();onOpened?.();}}/>}
      {feedback}
      {failed && !topics ? <div className="sessions-empty muted" role="alert">
        {zh?"话题加载失败。":"Couldn’t load topics."}
      </div> : !topics ? <p className="sessions-empty muted" role="status">{zh?"加载中…":"Loading…"}</p> :
        !topics.length ? <p className="sessions-empty muted">{archived ? (zh?"暂无已归档话题":"No archived topics") : (zh?"暂无进行中的话题":"No active topics")}</p> :
        <AllSessions {...props} sessions={topics} select={id=>run(async()=>{await open(botId,id);onOpened?.();})}/>}
      {rows && (offset>0 || rows.has_more) && <div className="topic-pages">
        {offset>0 && <button className="text-button" onClick={()=>show(archived,offset-30)}>{zh?"上一页":"Previous"}</button>}
        {rows.has_more && <button className="text-button" onClick={()=>show(archived,offset+30)}>{zh?"下一页":"Next"}</button>}
      </div>}
      {!archived && !props.compact && archive}
    </div>
    {!archived && (props.compact ? <footer className="topic-actions">{archive}{createButton}</footer> : createButton)}
    {creating && <SessionTitleEditor lang={lang} initial="" offline={offline}
      close={()=>setCreating(false)} confirm={async title=>{await create(botId,title);show(false,0);onOpened?.();}}/>}
  </>;
}

export function AllSessions({
  sessions,
  compact,
  bots = [],
  selected,
  select,
  mutate,
  lang = "zh",
}: SessionListProps & {select:(id:string)=>void}) {
  const zh = lang === "zh";
  const [menuId, setMenuId] = useState<string>();
  const anchor = useRef<HTMLButtonElement>(null);
  const current = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => { current.current?.scrollIntoView?.({block: "nearest"}); }, [selected]);
  const menu = sessions.find(s=>s.session_id===menuId);
  const actions = zh ? "话题操作" : "Topic actions";
  const readLabel = zh ? "标为已读" : "Mark as read";
  const resolvedLabel = zh ? "标为已处理" : "Mark as resolved";
  const deleteLabel = zh ? "删除话题" : "Delete topic";
  const [pendingId, setPendingId] = useState<string>();
  const pending=sessions.find(s=>s.session_id===pendingId && s.topic_status==="active");
  const [busy, setBusy] = useState(false);
  function showMenu(button:HTMLButtonElement,id:string) {
    if (busy) return;
    anchor.current=button;
    setMenuId(id);
  }
  function closeMenu() {
    anchor.current?.focus({preventScroll:true});
    setMenuId(undefined);
  }
  function recovery(s:Session) {
    if(s.topic_status==="archived" || (!s.unread_count && !s.needs_you))return null;
    const buttons=<>
      {s.unread_count>0 && <button className="text-button" aria-label={readLabel} onClick={()=>{
        if(compact)closeMenu();
        void mutate({type:"session.read",session_id:s.session_id,through_revision:s.revision});
      }}><MailOpen size={16} aria-hidden/><span>{readLabel}</span></button>}
      {s.needs_you && !s.collaboration_needs_you && !s.messages.some(m=>m.question_card||m.execution_route) &&
        <button className="text-button" aria-label={resolvedLabel} onClick={()=>{
          if(compact)closeMenu();
          void mutate({type:"session.state",session_id:s.session_id,patch:{needs_you:false}});
        }}><CircleCheck size={16} aria-hidden/><span>{resolvedLabel}</span></button>}
    </>;
    return compact ? buttons : <div className="session-recovery-actions">{buttons}</div>;
  }
  return (
    <>
      <div className="all-sessions">
        {sessions.map((s) => {
          const title = sessionDisplayTitle(s,lang);
          const status = sidebarSessionStatus(s);
          return <div className="all-session-entry" key={s.session_id}>
            <div className={"all-session-row" + (s.session_id === selected ? " selected" : "")}>
              <button
                type="button"
                className="session-row"
                aria-description={sessionStatusLabel(status, lang)}
                aria-keyshortcuts={s.is_main ? undefined : "Shift+F10"}
                onContextMenu={event=>{
                  if (s.is_main) return;
                  event.preventDefault();
                  showMenu(event.currentTarget,s.session_id);
                }}
                onKeyDown={event=>{
                  if (s.is_main || (event.key!=="ContextMenu" && !(event.shiftKey && event.key==="F10"))) return;
                  event.preventDefault();
                  showMenu(event.currentTarget,s.session_id);
                }}
                onClick={() => { if(!menu)select(s.session_id); }}
                ref={s.session_id === selected ? current : undefined}
                aria-current={s.session_id === selected || undefined}
                aria-label={s.is_main ? title : `${zh ? "打开话题" : "Open topic"} ${title}`}
              >
                <SessionStatusRing status={status} />
                <span className="all-session-text">
                  <span className="history-title">
                    <strong title={title}>{title}</strong>
                    <SessionChannel session={s} lang={lang}/>
                  </span>
                </span>
              </button>
              {!compact && recovery(s)}
              {!s.is_main && <button
                type="button"
                className="icon-button topic-more"
                aria-label={`${actions} ${title}`}
                aria-expanded={menuId === s.session_id}
                title={actions}
                disabled={busy}
                onClick={event => {
                  event.stopPropagation();
                  if(menuId === s.session_id) closeMenu();
                  else showMenu(event.currentTarget,s.session_id);
                }}
              >
                <MoreHorizontal size={18} aria-hidden/>
              </button>}
            </div>
          </div>;
        })}
      </div>
      {menu && <Popover anchor={anchor} label={actions} close={()=>setMenuId(undefined)} className="agent-menu" placement="below">
        <EditTitleAction session={menu} lang={lang} beforeEdit={closeMenu}/>
        {compact && recovery(menu)}
        <TopicStatusAction key={menu.session_id} session={menu} lang={lang} done={closeMenu}/>
        {menu.topic_status === "active" && <button className="danger" disabled={busy} onClick={event=>{
          event.stopPropagation();
          closeMenu();
          setPendingId(menu.session_id);
        }}><Trash2 size={15} aria-hidden/>{deleteLabel}</button>}
      </Popover>}
      {pending && <DeleteTopicDialog key={pending.session_id} session={pending} bots={bots} lang={lang}
        close={()=>setPendingId(undefined)} remove={async()=>{
          setBusy(true);
          try {
            if(await mutate({ type:"session.delete", session_id:pending.session_id }))setPendingId(undefined);
          } finally { setBusy(false); }
        }}/>}
    </>
  );
}
