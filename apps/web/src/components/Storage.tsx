import {createContext,useContext,useEffect,useLayoutEffect,useRef,useState} from "react";
import {ChevronLeft,ChevronRight,Hash,Layers3,MessageCircle,Monitor,Trash2} from "lucide-react";
import {desktop} from "../desktop";
import type {Bot,Session,SkiffApi,Workspace} from "../api/models";
import type {Lang} from "../preferences";
import {mediaCache,useMediaValue} from "../api/mediaCache";
import {memberDisplayName} from "../api/memberNames";
import {sessionAttentionLabels,sessionDisplayTitle} from "../api/sessions";
import {formatStorage} from "../api/storage";
import {Avatar} from "./ui";
import {Modal} from "./overlays";
import {useToast} from "./Toast";
import "./Storage.css";

export type StorageActions={
  state:Workspace;lang:Lang;topics?:SkiffApi["topics"];history?:SkiffApi["sessionHistory"];temporary:(id:string)=>boolean;
  cleared?:(session:Session,pending:boolean,through:number)=>void;
  filesCleared?:(session:Session)=>void;
  deletePai?:(bot:Bot)=>void;
  deleteTopic?:(session:Session)=>Promise<boolean>;
};
export const StorageContext=createContext<StorageActions|null>(null);
type Size={size_bytes:number;version?:string;error?:string};
const format=(n:number)=>formatStorage(n).replace(/\.0 /," ");

// Workspace owns the transcripts. Only the topic directory can tell whether
// an older, unvisited row belongs to the owner rather than a connector.
function useRows({state,temporary,topics}:StorageActions,bot?:string){
  const bots=state.bots.filter(b=>(!bot || b.bot_id===bot) && !b.deleting_at && (!b.setup_status||b.setup_status==="ready"));
  const sessions=state.sessions.filter(s=>bots.some(b=>s.bot_id===b.bot_id)&&!s.deleting_at&&
    !s.connector_id&&!s.connector_kind&&!s.external_chat_id&&(!s.user_id||s.user_id===state.account?.user_id)&&!temporary(s.session_id));
  const [directory,setDirectory]=useState<{key:string;rows:Session[];failed:boolean}>();
  const unknown=bots.filter(b=>!sessions.some(s=>s.bot_id===b.bot_id && s.is_main) ||
    sessions.some(s=>s.bot_id===b.bot_id && !s.is_main && !s.topic_status));
  const key=JSON.stringify([state.account?.user_id,unknown.map(b=>b.bot_id),sessions.map(s=>[s.session_id,s.closed_at])]);
  const needed=!!topics && !!unknown.length;
  useEffect(()=>{
    if(!needed || state.offline)return;
    let stopped=false;
    const rows=new Map<string,Session>();
    async function read(){
      for(const b of unknown)for(const status of ["active","archived"] as const){
        for(let offset=0;!stopped;){
          const page=await topics!.list(b.bot_id,status,100,offset);
          rows.set(page.main_session.session_id,page.main_session);
          const count=rows.size;
          for(const item of page.items)rows.set(item.session_id,item);
          if(!page.has_more)break;
          if(rows.size===count)throw Error("Repeated topic page");
          offset+=page.items.length;
        }
      }
    }
    const done=(failed:boolean)=>{if(!stopped)setDirectory({key,rows:[...rows.values()],failed});};
    void read().then(()=>done(false),()=>done(true));
    return ()=>{stopped=true;};
  },[key,needed,state.offline,topics]);
  const found=new Map(sessions.filter(s=>s.is_main||s.topic_status).map(s=>[s.session_id,s]));
  if(needed && key===directory?.key)for(const row of directory.rows){
    const live=sessions.find(s=>s.session_id===row.session_id && s.bot_id===row.bot_id);
    found.set(row.session_id,live?{...live,topic_status:row.topic_status}:row);
  }
  return {bots,rows:[...found.values()],pending:needed && directory?.key!==key,failed:needed && directory?.failed};
}

// Only the authenticated local runner can measure a managed directory. A Web
// session owns no host directory, even if the browser is on the same computer.
function useSizes(context:StorageActions,bot?:string){
  const {rows,bots,pending,failed}=useRows(context,bot);
  const {state,lang}=context,owner=state.account?.user_id;
  const [sizes,setSizes]=useState(new Map<string,Size>());
  const [attempt,retry]=useState(0);
  const key=mediaCache && JSON.stringify(rows.map(s=>[s.session_id,s.revision,s.created_at]));
  useEffect(()=>{
    if(!owner || !mediaCache)return;
    let stopped=false,index=0;
    const run=async()=>{
      while(!stopped && index<rows.length){
        const id=rows[index++].session_id;
        let result:Size|undefined;
        try {if(!state.offline)result=await desktop?.sessionFiles?.(owner,id);} catch { /* keep the last reading */ }
        if(stopped)return;
        setSizes(before=>{
          const value=result && !result.error?result:{size_bytes:before.get(id)?.size_bytes??-1,error:"UNAVAILABLE"};
          return new Map(before).set(id,value);
        });
      }
    };
    void run();void run();
    return ()=>{stopped=true;};
  },[owner,key,state.offline,attempt]);
  const info=(s:Session)=>sizes.get(s.session_id);
  function total(list:Session[],extra=0){
    if(pending||failed)return failed||state.offline?(lang==="zh"?"暂时无法统计占用":"Size unavailable"):(lang==="zh"?"正在统计…":"Calculating…");
    let n=extra;
    for(const s of list){
      const value=info(s);
      if(!value)return lang==="zh"?"正在统计…":"Calculating…";
      if(value.size_bytes<0)return lang==="zh"?"暂时无法统计占用":"Size unavailable";
      n+=value.size_bytes;
    }
    return format(n);
  }
  return {total,info,rows,bots,pending,refresh:()=>retry(n=>n+1)};
}

export function StorageEntry({open}:{open:()=>void}){
  const context=useContext(StorageContext);
  if(!context?.history)return null;
  if(!mediaCache)return <button className="storage-entry" onClick={open}><MessageCircle size={17}/>
    <span>{context.lang==="zh"?"管理聊天记录":"Manage chat history"}</span><ChevronRight size={16}/></button>;
  return <Entry context={context} open={open}/>;
}
function Entry({context,open}:{context:StorageActions;open:()=>void}){
  const {rows,total}=useSizes(context),zh=context.lang==="zh",size=useMediaValue("bytes");
  return <button className="storage-entry" onClick={open}><Layers3 size={17}/>
    <span>{zh?"存储与缓存":"Storage & Cache"}</span>
    <small>{total(rows,size)}</small><ChevronRight size={16}/></button>;
}

type Screen={close:()=>void;origin:string;botId?:string};
export function StorageView(props:Screen){
  const context=useContext(StorageContext);
  return context?.history && context.state.account ?
    <StoragePage key={context.state.account.user_id} {...props} context={context}/> : null;
}
function StoragePage({context,close,origin,botId}:Screen & {context:StorageActions}){
  const {lang,state,history,cleared,filesCleared}=context;
  const zh=lang==="zh",t=(cn:string,en:string)=>zh?cn:en;
  const [pai,select]=useState(botId);
  const [id,detail]=useState<string>();
  const [confirm,ask]=useState<"files"|"history"|"delete">();
  const [busy,setBusy]=useState(false);
  const {show}=useToast();
  const {rows,bots,total,info,refresh,pending}=useSizes(context,botId);
  const bot=bots.find(b=>b.bot_id===pai);
  const name=bot?memberDisplayName(bot,lang):"";
  const list=rows.filter(s=>s.bot_id===pai).sort((a,b)=>Number(!!b.is_main)-Number(!!a.is_main));
  const session=list.find(s=>s.session_id===id);
  const size=useMediaValue("bytes"),file=session&&info(session),amount=session?file?.size_bytes:size;
  const heading=mediaCache?t("存储与缓存","Storage & Cache"):t("管理聊天记录","Manage chat history");
  const source=t("本机","Local");
  const title=session?sessionDisplayTitle(session,lang):"";
  const back=session?name:bot&&!botId?heading:origin;
  const historyPresent=session && (session.messages.length || session.last_message_preview || session.next_before_cursor ||
    session.history_pending && (!session.history_cleared_through || session.revision!==session.history_cleared_through));
  const page=useRef<HTMLDivElement>(null);
  const restore=useRef(new Map<string,{top:number;id:string}>());
  const level=session?"detail":bot?"bot":"home";
  function remember(key:string){
    restore.current.set(level,{top:page.current!.scrollTop,id:key});
  }
  useLayoutEffect(()=>{
    const old=restore.current.get(level);
    if(page.current){
      page.current.scrollTop=old?.top??0;
      const target=Array.from(page.current.querySelectorAll<HTMLButtonElement>("[data-key]")).find(b=>b.dataset.key===old?.id);
      (target??page.current).focus({preventScroll:true});
    }
    restore.current.delete(level);
    ask(undefined);
  },[level,id,pai]);
  useEffect(()=>{if(botId && !bot)close();},[bot,botId]);
  useEffect(()=>ask(undefined),[session?.revision,session?.created_at,session?.topic_status,state.offline]);
  async function clean(){
    if(!mediaCache || busy || !size)return;
    setBusy(true);
    try{
      const freed=await mediaCache.clear(state.sessions);
      show(t("已释放 ","Freed ")+format(freed),{tone:"success",scope:"storage"});
    } finally {setBusy(false);}
  }
  async function execute(version:string){
    if(!session)return;
    if(confirm==="history"){
      const receipt=await history!.clear(session,version);
      cleared?.(session,receipt.pending,receipt.history_cleared_through);
    } else if(confirm==="delete"){
      if(!await context.deleteTopic?.(session))return;
      detail(undefined);
    } else if(confirm==="files"){
      const result=await desktop?.sessionFiles?.(state.account!.user_id,session.session_id,version);
      if(!result || result.error){refresh();throw Error(result?.error);}
      filesCleared?.(session);
      show(t("已释放 "+format(amount!)+"，聊天文字已保留","Freed "+format(amount!)+". Messages kept."),{tone:"success",scope:"storage"});
    }
    ask(undefined);
    refresh();
  }
  const hero=mediaCache && <>
    <div className="storage-hero">
      {!session && <Layers3 aria-hidden size={52} strokeWidth={1.5}/>}
      <div><small>{source}{session?t("文件缓存"," file cache"):t("临时缓存"," temporary cache")}</small>
        <strong>{amount===undefined||amount<0?<small>{total(session?[session]:rows)}</small>:<>
          {format(amount).split(" ")[0]} <span>{format(amount).split(" ")[1]}</span></>}</strong></div>
      <button className="primary" disabled={busy||!amount||amount<0||!!session&&(!file?.version||state.offline)}
        onClick={()=>session?ask("files"):void clean()}>
        {amount===0?t("暂无缓存","No cache"):session?t("清理"+source+"文件缓存","Clear local files"):t("清理临时缓存","Clear cache")}</button>
    </div>
    <p>{session?t("保留聊天文字，不影响其他设备。","Messages and other devices are unaffected."):
      t("小图、轻量 HTML 等浏览副本。清理不影响正常使用和其他设备。","Small images and light HTML previews. Clearing them won’t affect normal use or other devices.")}</p>
  </>;
  return <div className="storage-view" tabIndex={-1} ref={page}>
    <button className="storage-back" onClick={()=>session?detail(undefined):bot&&!botId?select(undefined):close()}>
      <ChevronLeft size={17}/>{back}</button>
    {!bot?<><div className="storage-heading"><h1>{heading}</h1>{mediaCache && <small><Monitor size={16}/>{source}</small>}</div>
      {hero}
      {mediaCache && <div className="storage-heading"><h2>{t("聊天记录与文件","Chats & files")}</h2><small>{source}{t("文件 "," files ")}{total(rows)}</small></div>}
      {bots.length===0?<p>{t("暂无派派","No Pais")}</p>:bots.map(b=>{
        const items=rows.filter(s=>s.bot_id===b.bot_id);
        return <button className="storage-row" key={b.bot_id} data-key={b.bot_id} onClick={()=>{remember(b.bot_id);select(b.bot_id);}}>
          <Avatar bot={b}/><span>{memberDisplayName(b,lang)}<small>{pending?t("正在统计…","Calculating…"):items.length+t(" 个话题"," topics")}</small></span>
          {mediaCache && <small>{total(items)}</small>}<ChevronRight size={17}/></button>;
      })}</>:!session?<><div className="storage-pai"><Avatar bot={bot} size={54} variant="circle"/>
        <div><h1>{name}</h1>{mediaCache && <small>{source}{t("文件 "," files ")}{total(list)}</small>}</div></div>
        {list.map(s=><button className="storage-row storage-topic" key={s.session_id} data-key={s.session_id}
          onClick={()=>{remember(s.session_id);detail(s.session_id);}}>
          {s.is_main?<MessageCircle size={17}/>:<Hash size={17}/>}<span>{sessionDisplayTitle(s,lang)}</span>
          {mediaCache && <small>{total([s])}</small>}<ChevronRight size={17}/></button>)}
        {!mediaCache && context.deletePai && <div className="storage-all">
          <button className="storage-danger" disabled={state.offline} onClick={()=>context.deletePai?.(bot)}>
            <Trash2 size={17}/>{t("删除派派","Delete Pai")}</button></div>}</>:<>
        <div className="storage-pai"><Avatar bot={bot} size={28}/>{name}</div><h1>{title}</h1>
        {hero}
        <div className="storage-all"><button className="storage-danger" disabled={!historyPresent||state.offline} onClick={()=>ask("history")}>
          <Trash2 size={17}/><span>{historyPresent?t("清空聊天记录","Clear chat history"):t("暂无聊天记录","No chat history")}</span><small>{t("所有设备","All devices")}</small></button>
          {!mediaCache && context.deleteTopic && !session.is_main && session.topic_status==="active" &&
            <button className="storage-danger" disabled={state.offline} onClick={()=>ask("delete")}>
              <Trash2 size={17}/>{t("删除话题","Delete topic")}</button>}</div>
        {confirm && <Confirm key={confirm} lang={lang} kind={confirm} name={name} session={session}
          get={confirm==="history"?history!.get:undefined} file={file} run={execute} close={()=>ask(undefined)}/>}
      </>}
  </div>;
}

export function DeleteTopicDialog({session,bots,lang,remove,close}:{session:Session;bots:Bot[];lang:Lang;remove:()=>Promise<void>;close:()=>void}){
  const bot=bots.find(b=>b.bot_id===session.bot_id);
  return <Confirm kind="delete" name={bot?memberDisplayName(bot,lang):lang==="zh"?"派派":"Pai"} session={session} lang={lang} run={remove} close={close}/>;
}

function Confirm({kind,name,session,lang,file,get,run,close}:{
  kind:"delete"|"history"|"files";name:string;session:Session;lang:Lang;file?:Size;
  get?:(row:Session)=>Promise<string>;run:(version:string)=>Promise<void>;close:()=>void;
}){
  const zh=lang==="zh",t=(cn:string,en:string)=>zh?cn:en;
  const [version,setVersion]=useState(kind==="files"?file?.version:undefined);
  const [busy,setBusy]=useState(false),[error,fail]=useState("");
  const [attempt,retry]=useState(0);
  const cancel=useRef<HTMLButtonElement>(null),accept=useRef<HTMLButtonElement>(null);
  const files=kind==="files",remove=kind==="delete";
  const unavailable=t("未完成清理，请稍后再试。","Couldn’t finish. Try again later.");
  useLayoutEffect(()=>{
    const first=cancel.current!,dialog=first.closest("dialog")!;
    (busy?dialog:first).focus();
    function cycle(event:KeyboardEvent){
      if(event.key!=="Tab")return;
      event.preventDefault();
      if(busy)return;
      const last=accept.current!;
      (document.activeElement===first && !last.disabled?last:first).focus();
    }
    dialog.addEventListener("keydown",cycle);
    return ()=>dialog.removeEventListener("keydown",cycle);
  },[busy,error]);
  useEffect(()=>{
    if(!get)return;
    let live=true;
    void get(session).then(value=>{if(live)setVersion(value);},()=>{if(live)fail(unavailable);});
    return ()=>{live=false;};
  },[attempt]);
  async function submit(){
    if(busy)return;
    setBusy(true);fail("");
    try{await run(version??"");}
    catch(e){
      const code=(e as {code?:string}).code??(e as Error).message;
      if(code==="SESSION_HISTORY_CHANGED" || code==="SESSION_FILES_CHANGED"){
        setVersion(undefined);
        if(get)retry(n=>n+1);
        fail(t("内容已变化，请重新确认。","Content changed. Confirm again."));
      } else fail(["SESSION_CACHE_BUSY","BUSY","TOPIC_BUSY"].includes(code)
        ?t("会话正在执行，请等回复、传输和设备任务完成后再试。","Wait for replies, transfers and device tasks to finish."):unavailable);
    } finally {setBusy(false);}
  }
  const attention=remove?sessionAttentionLabels(session,lang):[];
  const title=files?t("清理本机文件缓存？","Clear local file cache?"):remove?t("删除话题？","Delete topic?"):t("清空聊天记录？","Clear chat history?");
  const action=files?t("清理 ","Clear ")+format(file!.size_bytes):remove?t("删除话题","Delete topic"):t("清空记录","Clear history");
  return <Modal className="storage-confirm" title={title} dismissible={!busy} close={close} closeLabel={t("关闭","Close")}
    footer={<><button ref={cancel} autoFocus className="secondary ghost" disabled={busy} onClick={e=>{e.stopPropagation();close();}}>{t("取消","Cancel")}</button>
      <button ref={accept} className={files?"secondary":"danger"} disabled={busy||!remove&&!version} onClick={e=>{e.stopPropagation();void submit();}}>
        {busy?t("处理中…","Working…"):action}</button></>}>
    <strong>{name} · {zh?"「"+sessionDisplayTitle(session,lang)+"」":sessionDisplayTitle(session,lang)}</strong>
    <p>{files?t("仅删除本机上这个话题临时工作区内的上传文件副本、聊天截图和派派生成的临时 HTML。保留聊天文字，不影响其他设备、项目或文档原件。部分文件可能无法重新获取。",
      "Only temporary uploads, screenshots and HTML created by your Pai in this topic on this device will be removed. Text, other devices and original files are unaffected. Some files may not be recoverable."):
      remove?t("将删除该话题，同步清空所有设备上该话题的聊天记录和相应缓存，无法恢复。离线设备下次上线时补清。保留其他话题和"+name+"的长期记忆。",
      "This permanently removes the topic, chats and caches on all devices. Offline devices clear them on reconnect. Other topics and long-term memory stay."):
      t("所有设备上这个话题的聊天记录和相应缓存都会清空，无法恢复。离线设备下次上线时补清。保留该话题和"+name+"的长期记忆。",
      "This permanently clears the chat and its caches on every device. Offline devices clear them on reconnect. The topic and long-term memory stay.")}</p>
    {!!attention.length && <small>{attention.join(zh?"、":", ")}</small>}
    {error && <p role="alert">{error}</p>}
  </Modal>;
}
