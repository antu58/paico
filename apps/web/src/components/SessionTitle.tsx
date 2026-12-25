import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { MoreHorizontal, Pencil, Sparkles } from "lucide-react";
import type { Session, SkiffApi, Workspace } from "../api/models";
import { sessionDisplayTitle } from "../api/sessions";
import { DialogSurface, Popover } from "./overlays";
import "./SessionTitle.css";

type Language = "zh" | "en";
type TitleApi = Pick<SkiffApi, "generateChatSessionTitle" | "updateChatSession">;
const editLabel = (lang: Language) => lang === "zh" ? "编辑会话标题" : "Edit chat title";
const actions = (lang: Language) => lang === "zh" ? "会话操作" : "Chat actions";
const TitleActions = createContext<{
  canEdit: (session: Session) => boolean;
  open: (session: Session, anchor?: HTMLElement) => void;
  anchor?: HTMLElement;
} | null>(null);

export function SessionTitles({state, temporary, lang, api, saved, children}: {
  state: Workspace; temporary: (id:string)=>boolean; lang: Language; api: TitleApi;
  saved: (original: Session, updated: Session)=>void; children: ReactNode;
}) {
  const [target,setTarget] = useState<{id:string; bot:string; owner:string; anchor?:HTMLElement}>();
  const bots = new Set(state.bots.filter(b=>!b.deleting_at && (!b.setup_status || b.setup_status==="ready")).map(b=>b.bot_id));
  const sessions = new Map(state.sessions.filter(s=>s.session_id && !s.deleting_at && bots.has(s.bot_id) &&
    (!s.user_id || s.user_id===state.account?.user_id) &&
    !temporary(s.session_id)).map(s=>[s.session_id,s]));
  const current = target && target.owner===state.account?.user_id && sessions.get(target.id)?.bot_id===target.bot
    ? sessions.get(target.id) : undefined;
  const close = () => setTarget(undefined);
  useLayoutEffect(()=>{ if(target && !current) close(); },[target,current]);
  const anchor = useRef<HTMLElement>(null);
  anchor.current = target?.anchor ?? null;
  const canEdit = (s:Session) => !state.offline && sessions.get(s.session_id)?.bot_id===s.bot_id;
  function open(s:Session, trigger?:HTMLElement) {
    if(state.account && canEdit(s))setTarget(trigger && target?.anchor===trigger ? undefined :
      {id:s.session_id,bot:s.bot_id,owner:state.account.user_id,anchor:trigger});
  }
  return <TitleActions.Provider value={{canEdit,open,anchor:target?.anchor}}>
    {children}
    {target && current && (target.anchor ?
      <Popover key={target.id} anchor={anchor} placement="below" close={close} label={actions(lang)} className="agent-menu">
        <EditTitleAction session={current} lang={lang} beforeEdit={()=>target.anchor?.focus({preventScroll:true})}/>
      </Popover> :
      <SessionTitleEditor key={target.id} session={current} api={api} lang={lang} close={close} saved={saved} offline={state.offline}/>)}
  </TitleActions.Provider>;
}

export function useTitleMenu() {
  const titles=useContext(TitleActions);
  return (session:Session, event:React.MouseEvent<HTMLElement>)=>{
    if(!titles?.canEdit(session))return;
    event.preventDefault();
    titles.open(session,event.currentTarget);
  };
}

export function SessionMore({session,lang}:{session?:Session;lang:Language}) {
  const titles=useContext(TitleActions);
  const trigger=useRef<HTMLButtonElement>(null);
  if(!session || !titles?.canEdit(session))return null;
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
  if(status===403 || code==="SESSION_ACCESS_DENIED")return zh?"你无权编辑此会话。":"You don’t have permission to edit this chat.";
  switch(code) {
    case "INVALID_SESSION_TITLE": return zh?"请输入有效的会话标题。":"Enter a valid chat title.";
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
export function SessionTitleEditor({api,session,lang,close,saved,offline}: {
  api: TitleApi; session: Session; lang: Language; close: ()=>void; offline?:boolean;
  saved: (original:Session, updated:Session)=>void;
}) {
  const zh=lang==="zh";
  const original=useRef(session.title);
  const input=useRef<HTMLInputElement>(null);
  const pending=useRef<AbortController | null>(null);
  const [draft,setDraft]=useState(()=>singleLine(session.title));
  const [undo,setUndo]=useState<string>();
  const [busy,setBusy]=useState<"generate"|"save">();
  const [error,setError]=useState<{message:string; denied:boolean; attemptedTitle?:string}>();
  const saving=busy==="save", generating=busy==="generate";
  const title=draft.trim(), length=Array.from(title).length;
  const problem=!length ? (zh?"请输入标题":"Enter a title") : length>60 ?
    (zh?"标题不能超过 60 个字符":"Use 60 characters or fewer") : "";
  const conflict=session.title!==original.current;
  const feedback=problem || (error?.attemptedTitle && error.attemptedTitle!==session.title ? "" : error?.message);
  const blocked=offline || error?.denied;
  const disabled=!!busy || blocked || !!problem || title===session.title.trim();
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
      if(action==="generate"){
        const suggestion=(await api.generateChatSessionTitle(session,controller.signal)).trim();
        if(controller.signal.aborted)return;
        if(!suggestion || Array.from(suggestion).length>60 || singleLine(suggestion)!==suggestion)throw Error("Invalid title");
        setUndo(draft);
        setDraft(suggestion);
      } else {
        const result=await api.updateChatSession(session,title,controller.signal);
        if(controller.signal.aborted)return;
        saved(session,result);
        close();
      }
    } catch(e) {
      const denied=(e as {status?:number})?.status===403;
      if(!controller.signal.aborted)setError({message:titleError(e,zh,action==="save"),denied,
        attemptedTitle:action==="save" && !denied ? session.title : undefined});
    } finally {
      if(!controller.signal.aborted){
        pending.current=null;
        setBusy(undefined);
      }
    }
  }
  return <DialogSurface className="modal session-title-editor" label={editLabel(lang)} close={close}
    dismissible={!saving} cancel={()=>{if(generating)stop();else if(!saving)close();}}>
    <h2>{editLabel(lang)}</h2>
    <div className="title-field">
      <input ref={input} aria-label={editLabel(lang)} aria-invalid={!!problem} aria-describedby="title-feedback"
        value={draft} readOnly={saving} autoComplete="off" placeholder={zh?"输入会话标题":"Enter a chat title"}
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
    <div className="title-helper" aria-live="polite">
      {generating ? <>
        <span><i aria-hidden/>{zh?"正在生成…":"Generating…"}</span>
        <button onClick={stop}>{zh?"取消生成":"Stop"}</button>
      </> : <>
        <button className="title-generate" disabled={saving || blocked} onMouseDown={e=>e.preventDefault()} onClick={()=>submit("generate")}>
          <Sparkles size={16} aria-hidden/>{undo===undefined ? (zh?"AI 生成标题":"Generate with AI") : (zh?"重新生成":"Regenerate")}
        </button>
        {undo!==undefined && <button disabled={saving} onClick={()=>{edit(undo);setUndo(undefined);input.current?.focus();}}>{zh?"撤销生成":"Undo"}</button>}
      </>}
    </div>
    <div role="status" id="title-feedback">
      {feedback && <div className="title-error">{feedback}</div>}
      {conflict && (!saving || title!==session.title) && <div>{zh?"标题已在其他设备更改":"The title changed on another device"}<br/><strong>{session.title}</strong></div>}
    </div>
    <div className="actions justify-end">
      <button className="secondary ghost" disabled={saving} onClick={close}>{zh?"取消":"Cancel"}</button>
      <button className="primary" disabled={disabled} onClick={()=>submit("save")}>
        {saving ? (zh?"保存中…":"Saving…") : conflict ? (zh?"覆盖":"Overwrite") : (zh?"保存":"Save")}
      </button>
    </div>
  </DialogSurface>;
}
