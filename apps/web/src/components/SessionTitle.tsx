import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Eraser, MoreHorizontal, Pencil, Sparkles } from "lucide-react";
import type { Session, SkiffApi, Workspace } from "../api/models";
import { validTopicTitle } from "../api/topics";
import { TopicStatusAction } from "./TopicStatusAction";
import { sessionDisplayTitle } from "../api/sessions";
import { DialogSurface, Popover } from "./overlays";
import { clearLabel, SessionCacheDialog } from "./SessionCache";
import "./SessionTitle.css";

type Language = "zh" | "en";
type TitleApi = Pick<SkiffApi, "generateChatSessionTitle" | "updateChatSession">;
const editLabel = (lang: Language) => lang === "zh" ? "编辑话题标题" : "Edit topic title";
const actions = (lang: Language) => lang === "zh" ? "话题操作" : "Topic actions";
const TitleActions = createContext<{
  cache: SkiffApi["sessionCache"];
  canOpen: (session:Session)=>boolean;
  clear: (session:Session)=>void;
  canEdit: (session: Session) => boolean;
  open: (session: Session, anchor?: HTMLElement) => void;
  anchor?: HTMLElement;
} | null>(null);

export function SessionTitles({state, temporary, lang, api, saved, cleared, children}: {
  state: Workspace; temporary: (id:string)=>boolean; lang: Language; api: TitleApi & Pick<SkiffApi,"sessionCache">;
  cleared?:(session:Session,pending:boolean)=>void;
  saved: (original: Session, updated: Session)=>void; children: ReactNode;
}) {
  const [target,setTarget] = useState<{id:string; bot:string; owner:string; anchor?:HTMLElement;clear?:boolean}>();
  const bots = new Set(state.bots.filter(b=>!b.deleting_at && (!b.setup_status || b.setup_status==="ready")).map(b=>b.bot_id));
  const sessions = new Map(state.sessions.filter(s=>s.session_id && !s.deleting_at && bots.has(s.bot_id) &&
    (s.is_main || s.topic_status) &&
    (!s.user_id || s.user_id===state.account?.user_id) &&
    !temporary(s.session_id)).map(s=>[s.session_id,s]));
  const selected = target && target.owner===state.account?.user_id && sessions.get(target.id)?.bot_id===target.bot
    ? sessions.get(target.id) : undefined;
  const current = target?.anchor || target?.clear || selected?.topic_status==="active" ? selected : undefined;
  const close = () => setTarget(undefined);
  useLayoutEffect(()=>{ if(target && !current) close(); },[target,current]);
  const anchor = useRef<HTMLElement>(null);
  anchor.current = target?.anchor ?? null;
  const canOpen = (s:Session) => !state.offline && sessions.get(s.session_id)?.bot_id===s.bot_id;
  const canEdit = (s:Session) => s.is_main===false && s.topic_status==="active" && canOpen(s);
  function clear(s:Session) {
    if(state.account && canOpen(s))setTarget({id:s.session_id,bot:s.bot_id,owner:state.account.user_id,clear:true});
  }
  function open(s:Session, trigger?:HTMLElement) {
    if(state.account && (trigger?canOpen(s):canEdit(s)))setTarget(trigger && target?.anchor===trigger ? undefined :
      {id:s.session_id,bot:s.bot_id,owner:state.account.user_id,anchor:trigger});
  }
  return <TitleActions.Provider value={{canEdit,canOpen,cache:api.sessionCache,clear,open,anchor:target?.anchor}}>
    {children}
    {target && current && (target.clear ?
      <SessionCacheDialog key={target.id} api={api.sessionCache} session={current} zh={lang==="zh"} cleared={cleared} close={close}/> :
      target.anchor ?
      <Popover key={target.id} anchor={anchor} placement="below" close={close} label={actions(lang)} className="agent-menu">
        <EditTitleAction session={current} lang={lang} beforeEdit={()=>target.anchor?.focus({preventScroll:true})}/>
        {!current.is_main && <TopicStatusAction session={current} lang={lang} done={close}/>}
        <ClearCacheAction session={current} lang={lang} done={close}/>
      </Popover> :
      canEdit(current) && <SessionTitleEditor key={target.id} session={current} api={api} lang={lang} close={close} saved={saved} offline={state.offline}/>)}
  </TitleActions.Provider>;
}

export function useTitleMenu() {
  return useContext(TitleActions);
}

export function ClearCacheAction({session,lang,done,icon=true}:{session:Session;lang:Language;done:()=>void;icon?:boolean}){
  const menu=useTitleMenu();
  if(!menu?.cache || !menu.canOpen(session))return null;
  return <button type="button" className="edit-title-action" onClick={()=>{done();menu.clear(session);}}>
    {icon && <Eraser size={15} aria-hidden/>}{clearLabel(lang==="zh")}
  </button>;
}

export function SessionMore({session,lang}:{session:Session;lang:Language}) {
  const titles=useContext(TitleActions);
  const trigger=useRef<HTMLButtonElement>(null);
  if(!titles?.canOpen(session) || (!titles.canEdit(session) && !titles.cache))return null;
  return <button ref={trigger} type="button" className="icon-button session-more" title={actions(lang)}
    aria-label={actions(lang)+" "+sessionDisplayTitle(session,lang)}
    aria-expanded={titles.anchor===trigger.current}
    onClick={event=>titles.open(session,event.currentTarget)}><MoreHorizontal size={17}/></button>;
}

export function EditTitleAction({session,lang,beforeEdit}:{session:Session;lang:Language;beforeEdit?:()=>void}) {
  const titles=useContext(TitleActions);
  if(!titles?.canEdit(session))return null;
  return <button type="button" className={beforeEdit ? "edit-title-action" : "icon-button history-edit-title"}
    title={editLabel(lang)} aria-label={beforeEdit ? editLabel(lang) : editLabel(lang)+" "+sessionDisplayTitle(session,lang)}
    onClick={()=>{beforeEdit?.();titles.open(session);}}>
    <Pencil size={15} aria-hidden/>{beforeEdit && editLabel(lang)}
  </button>;
}

export function titleError(error:unknown, zh:boolean, saving:boolean) {
  const {code,status}=(error ?? {}) as {code?:string;status?:number};
  if(status===401)return zh?"登录已过期，请重新登录。":"Your session expired. Sign in again.";
  if(status===402 || status===429)return zh?"暂时无法完成操作，请稍后重试。":"Try again later.";
  if(status===403 || code==="SESSION_ACCESS_DENIED")return zh?"你无权编辑此话题。":"You don’t have permission to edit this topic.";
  switch(code) {
    case "INVALID_SESSION_TITLE": return zh?"请输入有效的话题标题。":"Enter a valid topic title.";
    case "INSUFFICIENT_CONTEXT": return zh?"对话内容还不够，可以先手动命名。":"Not enough conversation yet. Enter a title instead.";
    case "PAI_HOST_OFFLINE": return zh?"派派已离线，可以先手动命名。":"Pai is offline. Enter a title instead.";
    case "HOST_MODEL_UNAVAILABLE":
    case "HOST_AGENT_UNAVAILABLE": return zh?"派派暂时无法生成标题，可以先手动命名。":"Pai is unavailable. Enter a title instead.";
    case "HOST_TIMEOUT": return zh?"生成超时，请重试或手动输入。":"Generation timed out. Try again or type a title.";
  }
  return saving ? (zh?"保存失败，请重试。":"Couldn’t save. Try again.") :
    (zh?"暂时无法生成，稍后再试或手动输入。":"Couldn’t generate a title. Try again or type one.");
}

const singleLine = (text:string) => text.replace(/\r\n|[\r\n\u0085\u2028\u2029]/g," ");
export function SessionTitleEditor(props: {lang: Language; close: ()=>void; offline?:boolean} & ({
  api: TitleApi; session: Session; saved: (original:Session, updated:Session)=>void;
} | {
  initial: string; confirm: (title:string)=>Promise<void> | void;
})) {
  const {lang,close,offline}=props;
  const zh=lang==="zh";
  const current="session" in props ? props.session.title : props.initial;
  const creating="initial" in props && !current;
  const label=creating ? (zh?"新建话题":"New topic") : editLabel(lang);
  const original=useRef(current);
  const input=useRef<HTMLInputElement>(null);
  const pending=useRef<AbortController | null>(null);
  const [draft,setDraft]=useState(()=>singleLine(current));
  const [undo,setUndo]=useState<string>();
  const [busy,setBusy]=useState<"generate"|"save">();
  const [error,setError]=useState<{message:string; denied:boolean; attemptedTitle?:string}>();
  const saving=busy==="save", generating=busy==="generate";
  const title=draft.trim(), length=Array.from(title).length;
  const problem=!length && !creating ? (zh?"请输入标题":"Enter a title") : length>60 ?
    (zh?"标题不能超过 60 个字符":"Use 60 characters or fewer") : "";
  const conflict=current!==original.current;
  const feedback=problem || (error?.attemptedTitle && error.attemptedTitle!==current ? "" : error?.message);
  const blocked=offline || error?.denied;
  const disabled=!!busy || blocked || !!problem || !length || title===current.trim();
  useLayoutEffect(()=>{
    input.current?.focus({preventScroll:true});
    input.current?.select();
    const dialog=input.current!.closest("dialog")!;
    const viewport=window.visualViewport;
    function fit() {
      if(!viewport)return;
      const keyboard=viewport.scale===1 && innerHeight-viewport.height>80;
      dialog.style.top=keyboard ? viewport.offsetTop+"px" : "";
      dialog.style.bottom=keyboard ? innerHeight-viewport.offsetTop-viewport.height+"px" : "";
      dialog.style.maxHeight=keyboard ? viewport.height-16+"px" : "";
    }
    fit();
    viewport?.addEventListener("resize",fit);
    viewport?.addEventListener("scroll",fit);
    return ()=>{
      pending.current?.abort();
      viewport?.removeEventListener("resize",fit);
      viewport?.removeEventListener("scroll",fit);
    };
  },[]);
  function stop() {
    pending.current?.abort();
    pending.current=null;
    setBusy(undefined);
  }
  function edit(value:string) {
    if(saving)return;
    if(generating)stop();
    setDraft(singleLine(value));
    if(!error?.denied)setError(undefined);
  }
  async function submit(action:"generate"|"save") {
    if(pending.current || blocked || (action==="save" && disabled))return;
    const controller=new AbortController();
    pending.current=controller;
    setBusy(action);
    setError(undefined);
    try {
      if(action==="generate" && "session" in props){
        const suggestion=(await props.api.generateChatSessionTitle(props.session,controller.signal)).trim();
        if(controller.signal.aborted)return;
        if(!validTopicTitle(suggestion) || singleLine(suggestion)!==suggestion)throw Error("Invalid title");
        setUndo(draft);
        setDraft(suggestion);
      } else {
        if("session" in props){
          const result=await props.api.updateChatSession(props.session,title,controller.signal);
          if(controller.signal.aborted)return;
          props.saved(props.session,result);
        } else await props.confirm(title);
        if(!controller.signal.aborted)close();
      }
    } catch(e) {
      const denied=(e as {status?:number})?.status===403;
      if(!controller.signal.aborted)setError({message:titleError(e,zh,action==="save"),denied,
        attemptedTitle:action==="save" && !denied ? current : undefined});
    } finally {
      if(!controller.signal.aborted){
        pending.current=null;
        setBusy(undefined);
      }
    }
  }
  return <DialogSurface className="modal session-title-editor" label={label} close={close}
    dismissible={!saving} cancel={()=>{if(generating)stop();else if(!saving)close();}}>
    <h2>{label}</h2>
    <div className="title-field">
      <input ref={input} aria-label={label} aria-invalid={!!problem} aria-describedby="title-feedback"
        value={draft} readOnly={saving} autoComplete="off" placeholder={zh?"输入话题标题":"Enter a topic title"}
        onChange={e=>edit(e.target.value)} onCompositionStart={()=>{if(generating)stop();}}
        onPaste={event=>{
          const pasted=event.clipboardData.getData("text/plain");
          if(saving || singleLine(pasted)===pasted)return;
          event.preventDefault();
          event.currentTarget.setRangeText(singleLine(pasted),event.currentTarget.selectionStart!,event.currentTarget.selectionEnd!,"end");
          edit(event.currentTarget.value);
        }}
        onKeyDown={event=>{
          if(event.key!=="Enter" || event.nativeEvent.isComposing || event.keyCode===229 || event.repeat || conflict)return;
          event.preventDefault();
          void submit("save");
        }}/>
      <output>{length}/60</output>
    </div>
    {"session" in props && <div className="title-helper" aria-live="polite">
      {generating ? <>
        <span><i aria-hidden/>{zh?"正在生成…":"Generating…"}</span>
        <button onClick={stop}>{zh?"取消生成":"Stop"}</button>
      </> : <>
        <button className="title-generate" disabled={saving || blocked} onMouseDown={e=>e.preventDefault()} onClick={()=>submit("generate")}>
          <Sparkles size={16} aria-hidden/>{undo===undefined ? (zh?"AI 生成标题":"Generate with AI") : (zh?"重新生成":"Regenerate")}
        </button>
        {undo!==undefined && <button disabled={saving} onClick={()=>{edit(undo);setUndo(undefined);input.current?.focus();}}>{zh?"撤销生成":"Undo"}</button>}
      </>}
    </div>}
    <div role="status" id="title-feedback">
      {feedback && <div className="title-error">{feedback}</div>}
      {conflict && (!saving || title!==current) && <div>{zh?"标题已在其他设备更改":"The title changed on another device"}<br/><strong>{current}</strong></div>}
    </div>
    <div className="actions justify-end">
      <button className="secondary ghost" disabled={saving} onClick={close}>{zh?"取消":"Cancel"}</button>
      <button className="primary" disabled={disabled} onClick={()=>submit("save")}>
        {saving ? (zh?"保存中…":"Saving…") : conflict ? (zh?"覆盖":"Overwrite") : creating ? (zh?"新建":"Create") : "initial" in props ? (zh?"完成":"Done") : (zh?"保存":"Save")}
      </button>
    </div>
  </DialogSurface>;
}
