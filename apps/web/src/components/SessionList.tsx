import { DialogActions, Popover } from "./overlays";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import type { DraftText, DraftPreviews } from "../api/chatDrafts";
import { MoreHorizontal, Plus, Trash2 } from "lucide-react";
import { SessionChannel } from "./SessionChannel";
import { SessionSource } from "./CollaborationCard";
import { type Bot, type Session } from "../api/models";
import { needsDeleteConfirmation, sessionAttentionLabels, sessionDisplayTitle } from "../api/sessions";
import { CompactTime, Modal } from "./ui";
import type { Mutate } from "./BotView";

import { SessionStatusRing } from "./SessionStatusRing";
import { EditTitleAction, SessionTitleEditor } from "./SessionTitle";
import { TopicStatusAction, useTopicAction } from "./TopicStatusAction";
import { useTopics } from "../api/topics";

export function DraftPreview({text, lang}: {text: DraftText; lang: "zh" | "en"}) {
  const preview = useSyncExternalStore(text.subscribe, text.read).trim().replace(/\s+/g, " ");
  return <span className="draft-preview"><span className="draft-prefix">{lang === "zh" ? "[草稿]" : "[Draft]"}</span> {preview}</span>;
}

type SessionListProps = {
  draftPreviews?: DraftPreviews;
  sessions: Session[];
  bots?: Bot[];
  selected?: string;
  mutate: Mutate;
  draftSessionIds?: string[];
  lang?: "zh" | "en";
};

export function TopicPanel({botId,offline, ...props}: SessionListProps & {botId:string;offline?:boolean}) {
  const lang = props.lang ?? "zh", zh = lang === "zh";
  const {page,version,create,open} = useTopics();
  const [archived,setArchived] = useState(false);
  const [offset,setOffset] = useState(0);
  const [creating,setCreating] = useState(false);
  const [retry,setRetry] = useState(0);
  const [rows,setRows] = useState<{items:Session[];has_more:boolean}>();
  const [failed,setFailed] = useState(false);
  const {run,feedback} = useTopicAction(lang);
  useEffect(()=>{
    let current=true;
    setFailed(false);
    page(botId,archived ? "archived" : "active",offset).then(result=>{
      if(!current)return;
      if(offset && !result.items.length) setOffset(0);
      else setRows(result);
    }).catch(()=>{if(current)setFailed(true);});
    return ()=>{current=false;};
  },[botId,page,version,archived,offset,retry]);
  function show(next:boolean,start:number) {
    if(archived===next && offset===start)return;
    setRows(undefined);
    setArchived(next);
    setOffset(start);
  }
  const topics = rows?.items.map(row=>{
    const detail=props.sessions.find(s=>s.session_id===row.session_id && s.bot_id===botId);
    return detail?.topic_status ? detail : row;
  }).filter(row=>row.topic_status===(archived ? "archived" : "active"));
  return <>
    <div className="topic-filters">
      <button aria-pressed={!archived} onClick={()=>show(false,0)}>{zh?"进行中":"Active"}</button>
      <button aria-pressed={archived} onClick={()=>show(true,0)}>{zh?"已归档":"Archived"}</button>
      <button type="button" className="icon-button new-topic" disabled={offline} title={zh?"新建话题":"New topic"} aria-label={zh?"新建话题":"New topic"} onClick={()=>setCreating(true)}>
        <Plus size={17}/>
      </button>
    </div>
    {feedback}
    {failed ? <div className="sessions-empty muted" role="alert">
      {zh?"话题加载失败。":"Couldn’t load topics."} <button className="text-button" onClick={()=>setRetry(n=>n+1)}>{zh?"重试":"Retry"}</button>
    </div> : !topics ? <p className="sessions-empty muted" role="status">{zh?"加载中…":"Loading…"}</p> :
      !topics.length ? <p className="sessions-empty muted">{archived ? (zh?"暂无已归档话题":"No archived topics") : (zh?"暂无进行中的话题":"No active topics")}</p> :
      <AllSessions {...props} sessions={topics} select={id=>run(()=>open(botId,id))}/>}
    {!failed && rows && (offset>0 || rows.has_more) && <div className="topic-pages">
      {offset>0 && <button className="text-button" onClick={()=>show(archived,offset-30)}>{zh?"上一页":"Previous"}</button>}
      {rows.has_more && <button className="text-button" onClick={()=>show(archived,offset+30)}>{zh?"下一页":"Next"}</button>}
    </div>}
    {creating && <SessionTitleEditor lang={lang} initial="" offline={offline}
      close={()=>setCreating(false)} confirm={async title=>{await create(botId,title);show(false,0);}}/>}
  </>;
}

export function AllSessions({
  draftPreviews,
  sessions,
  bots = [],
  selected,
  select,
  mutate,
  draftSessionIds = [],
  lang = "zh",
}: SessionListProps & {select:(id:string)=>void}) {
  const zh = lang === "zh";
  const [menuId, setMenuId] = useState<string>();
  const anchor = useRef<HTMLButtonElement>(null);
  const current = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => { current.current?.scrollIntoView?.({block: "nearest"}); }, [selected]);
  const menu = sessions.find(s=>s.session_id===menuId);
  const actions = zh ? "话题操作" : "Topic actions";
  const deleteLabel = zh ? "删除话题" : "Delete topic";
  const [pendingId, setPendingId] = useState<string>();
  const pending=sessions.find(s=>s.session_id===pendingId && s.topic_status==="active");
  const labels = pending ? sessionAttentionLabels(pending, lang) : [];
  const [busy, setBusy] = useState(false);
  function closeMenu() {
    anchor.current?.focus({preventScroll:true});
    setMenuId(undefined);
  }
  const hasAttachments = (session: Session) => Boolean(session.draft_attachments?.length) || session.messages.some(m => m.attachments?.length);
  function preview(session: Session) {
    const text = draftPreviews?.get(session.session_id);
    if (text) return <small><DraftPreview text={text} lang={lang}/></small>;
    if (session.source_bot_id) return <SessionSource sourceId={session.source_bot_id} bots={bots} lang={lang}/>;
    const summary = session.last_message_preview?.trim();
    return summary && summary !== sessionDisplayTitle(session,lang).trim() ? <small>{summary}</small> : null;
  }
  async function remove(session: Session, confirmed = false) {
    const hasLocalDraft = draftPreviews?.has(session.session_id) || draftSessionIds.includes(session.session_id);
    if (!confirmed && needsDeleteConfirmation(session, hasLocalDraft)) {
      setPendingId(session.session_id);
      return;
    }
    setBusy(true);
    try {
      if (
        await mutate({ type: "session.delete", session_id: session.session_id })
      )
        setPendingId(undefined);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <div className="all-sessions">
        {sessions.map((s) => (
          <div className="all-session-entry" key={s.session_id}>
            <div className={"all-session-row" + (s.session_id === selected ? " selected" : "")}>
              <button
                type="button"
                className={
                  "session-row " + (s.unread_count > 0 ? "unread" : "")
                }
                onClick={() => select(s.session_id)}
                ref={s.session_id === selected ? current : undefined}
                aria-current={s.session_id === selected || undefined}
                aria-label={`${lang === "zh" ? "打开话题" : "Open topic"} ${sessionDisplayTitle(s,lang)}`}
              >
                <SessionStatusRing session={s} lang={lang} />
                <span className="all-session-text">
                  <span className="history-title">
                    <strong>{sessionDisplayTitle(s,lang)}</strong>
                    <SessionChannel session={s} lang={lang}/>
                    <CompactTime value={s.last_message_at} lang={lang}/>
                  </span>
                  {preview(s)}
                </span>
              </button>
              <button
                type="button"
                className="icon-button topic-more"
                aria-label={`${actions} ${sessionDisplayTitle(s,lang)}`}
                aria-expanded={menuId === s.session_id}
                title={actions}
                disabled={busy}
                onClick={event => {
                  event.stopPropagation();
                  anchor.current = event.currentTarget;
                  setMenuId(menuId === s.session_id ? undefined : s.session_id);
                }}
              >
                <MoreHorizontal size={18} aria-hidden/>
              </button>
            </div>
            {s.topic_status !== "archived" && (s.unread_count > 0 || s.needs_you) && (
              <div className="session-recovery-actions">
                {s.unread_count > 0 && (
                  <button
                    className="text-button"
                    onClick={() =>
                      void mutate({
                        type: "session.read",
                        session_id: s.session_id,
                      })
                    }
                  >
                    {zh ? "标为已读" : "Mark as read"}
                  </button>
                )}
                {s.needs_you && !s.collaboration_needs_you && !s.messages.some(m=>m.question_card||m.execution_route) && (
                  <button
                    className="text-button"
                    onClick={() =>
                      void mutate({
                        type: "session.state",
                        session_id: s.session_id,
                        patch: { needs_you: false },
                      })
                    }
                  >
                    {zh ? "标为已处理" : "Mark as resolved"}
                  </button>
                )}

              </div>
            )}
          </div>
        ))}
      </div>
      {menu && <Popover anchor={anchor} label={actions} close={()=>setMenuId(undefined)} className="agent-menu" placement="below">
        <EditTitleAction session={menu} lang={lang} beforeEdit={closeMenu}/>
        <TopicStatusAction key={menu.session_id} session={menu} lang={lang} done={closeMenu}/>
        {menu.topic_status === "active" && <button className="danger" disabled={busy} onClick={event=>{
          event.stopPropagation();
          closeMenu();
          void remove(menu);
        }}><Trash2 size={15} aria-hidden/>{deleteLabel}</button>}
      </Popover>}
      {pending && (
        <Modal
          title={zh ? "确认删除话题" : "Delete topic?"}
          closeLabel={zh ? "关闭" : "Close"}
          dismissible={!busy}
          close={() => {
            if (!busy) setPendingId(undefined);
          }}
        >
          <p>
            {zh
              ? `删除「${sessionDisplayTitle(pending, lang)}」后，对话记录无法恢复。`
              : `After you delete “${sessionDisplayTitle(pending, lang)}”, its messages can’t be recovered.`}
            {hasAttachments(pending) && (zh ? "会话附件也将一并删除。" : " Attachments will also be deleted.")}
          </p>
          {labels.length > 0 && <p className="muted">{labels.join(zh ? "、" : ", ")}</p>}
          <DialogActions>
            <button
              className="secondary ghost"
              disabled={busy}
              onClick={() => setPendingId(undefined)}
            >
              {zh ? "取消" : "Cancel"}
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() => void remove(pending, true)}
            >
              {zh ? "确认删除" : "Delete"}
            </button>
          </DialogActions>
        </Modal>
      )}
    </>
  );
}
