import { memberDisplayName } from "../api/memberNames";
import { thinkingLabel } from "../api/agentModels";
import { useEffect, useState } from "react";
import type { Bot, HandoffCard, SkiffApi } from "../api/models";
import { markdownSummary } from "./markdownSummary";
import { ActivityDisclosure, durationLabel, handoffPeer } from "./CollaborationCard";

type CardApi = Pick<SkiffApi,"attachmentContent"|"taskReport"|"taskCards">;
type Props = {lang:"zh"|"en";api:CardApi};

function ReferenceDetail({card,api,lang}:Props & {card:HandoffCard}) {
  const zh = lang==="zh";
  const [attempt,retry] = useState(0);
  const cached = card.kind==="receipt" ? card.description : card.result_summary;
  const [text,setText] = useState(cached);
  const [error,setError] = useState(false);
  const [offset,setOffset] = useState(0);
  const [next,setNext] = useState<number>();
  useEffect(()=>{
    const controller=new AbortController();
    async function load() {
      const task=card.task_id;
      if (!task) throw Error();
      if (card.output_report_id) {
        const page=await api.taskReport?.(task,card.output_report_id,offset);
        if (!page?.text) throw Error();
        if (!controller.signal.aborted) {
          setText(page.text);
          setNext(page.next_offset<page.report_chars?page.next_offset:undefined);
        }
      } else {
        const result=await api.taskCards?.(task,0,controller.signal,card.id);
        const activity=result?.cards.find(c=>c.id===card.id && c.task_id===task);
        const body=activity?.kind==="request" && card.description ? activity.result_summary : activity?.description;
        if (!body) throw Error();
        if (!controller.signal.aborted) setText(body);
      }
    }
    // Cached messages from earlier servers still carry the original body.
    if (!cached || card.output_report_id) {
      setText("");setError(false);setNext(undefined);
      load().catch(()=>{if (!controller.signal.aborted) setError(true)});
    }
    return ()=>controller.abort();
  },[api,card.id,card.task_id,cached,card.output_report_id,offset,attempt]);
  return <div className="reference-detail">
    {error ? <button onClick={()=>retry(attempt+1)}>{zh?"读取失败，重试":"Failed to load. Retry"}</button>
      : <div key={offset} className="reference-text">{markdownSummary(text) || (zh?"加载中…":"Loading…")}</div>}
    {next!==undefined && <button onClick={()=>setOffset(next)}>{zh?"下一页":"Next page"}</button>}
    <CardFiles api={api} lang={lang} card={card}/>
  </div>;
}

function CardFiles({card,lang,api}:Props & {card:HandoffCard}) {
  const zh = lang==="zh";
  const [busy,setBusy] = useState(false), [error,setError] = useState(false);
  const [report,setReport] = useState<{id:string;text:string;next:number;total:number}>();
  async function open(ref:NonNullable<HandoffCard["attachments"]>[number], offset=0) {
    setBusy(true);setError(false);
    try {
      if(ref.kind==="file"){
        const url=URL.createObjectURL(await api.attachmentContent(ref.ref));
        const a=document.createElement("a");
        a.href=url;a.download=ref.display_name;a.click();
        setTimeout(()=>URL.revokeObjectURL(url),30000);
      } else {
        const task=ref.task_id || card.task_id;
        if (!task || !api.taskReport) throw Error();
        const page=await api.taskReport(task,ref.ref,offset);
        if(!page?.text)throw Error();
        setReport({id:ref.ref,text:page.text,next:page.next_offset,total:page.report_chars});
      }
    }catch{setError(true)}finally{setBusy(false)}
  }
  return <>
    {card.attachments?.filter(ref=>ref.ref!==card.output_report_id).map(ref=>
      ref.managed_copy ? <span key={ref.ref}>{ref.display_name}</span> : <button key={ref.ref} disabled={busy} onClick={()=>void open(ref)}>{ref.display_name}</button>)}
    {error && <small role="alert">{zh?"附件无法读取":"Cannot read attachment"}</small>}
    {report && <><div className="handoff-result">{report.text}</div>
      {report.next<report.total && <button disabled={busy} onClick={()=>void open(card.attachments!.find(a=>a.ref===report.id)!,report.next)}>{zh?"下一页":"Next page"}</button>}
      <button onClick={()=>setReport(undefined)}>{zh?"收起":"Close"}</button></>}
  </>;
}

export function Handoff({card,lang,api,stop,history=false,current,bots=[],openTask,openPeer}:Props & {
  card:HandoffCard;history?:boolean;current?:Bot;bots?:Bot[];openTask?:()=>void;stop?:(id:string)=>Promise<boolean>;
  openPeer?:(bot:string,session:string,message:string)=>void;
}) {
  const zh = lang==="zh", receipt = card.kind==="receipt";
  const terminalRequest = card.kind==="request" && card.from_kind==="pai" && ["device","pai"].includes(card.to_kind)
    && (card.status==="canceled" || (!card.need_callback && ["done","failed"].includes(card.status)));
  const reference = receipt || terminalRequest || !card.description && card.to_kind==="pai";
  const [busy,setBusy] = useState(false);
  const active = !receipt && ["pending","running"].includes(card.status);
  const pai = zh?"派派":"Pai", device = zh?"设备":"Device";
  const sender = card.from_name || (card.from_kind==="device" ? device : card.from_kind==="pai" ? pai :
    card.from_kind==="schedule" ? (zh?"定时":"Schedule") : (zh?"主人":"Owner"));
  const recipient = card.to_name || (card.to_kind==="device" ? device : pai);
  const stopButton = active && stop && <button type="button" className="activity-stop" disabled={busy} onClick={async()=>{
    setBusy(true);try{await stop(card.id)}finally{setBusy(false)}
  }}>{zh?"停止":"Stop"}</button>;
  if (!history && ["device","pai"].includes(card.from_kind)) {
    const peer=handoffPeer(card,lang,bots,current?.bot_id);
    const target=card.peer, other=peer.bot?.bot_id;
    const me=current && memberDisplayName(current,lang);
    const date=new Date(card.created_at);
    return <ActivityDisclosure id={card.id} className="handoff-card" peer={peer}
      openPeer={openPeer && target && other && !peer.system ? ()=>openPeer(other,target.session_id,target.message_id) : undefined}
      stopButton={!peer.incoming && stopButton} lang={lang} openTask={openTask}>
      <div className="activity-route">
        <span>{peer.incoming?peer.who:me||sender} → {peer.incoming?me||recipient:peer.who}</span>
        {Number.isFinite(date.getTime()) && <time dateTime={card.created_at}>{date.toLocaleString(zh?"zh-CN":"en-US",
          {month:"short",day:"numeric",hour:"2-digit",minute:"2-digit",second:"2-digit",hour12:false})}</time>}
        {card.elapsed_ms!=null && <span>{zh?"用时 ":"Took "}{durationLabel(Math.max(1,Math.round(card.elapsed_ms/1000)),zh)}</span>}
        {card.model && <span>{card.model}{card.thinking && " · "+thinkingLabel(card.thinking,lang)}</span>}
      </div>
      {!receipt && card.description && <span>{markdownSummary(card.description)}</span>}
      {reference ? <ReferenceDetail {...{card,api,lang}}/> : <CardFiles {...{card,api,lang}}/>}
      {receipt && peer.incoming && card.reply_to_message_id && <button onClick={()=>{
        const target=document.getElementById("message-"+card.reply_to_message_id);
        target?.focus({preventScroll:true});target?.scrollIntoView({block:"center"});
      }}>{zh?"回应":"Reply to"} {card.task_code}</button>}
    </ActivityDisclosure>;
  }
  return <div className="collaboration-card handoff-card" data-card-id={card.id}>
    <header>
      <strong>{card.task_code}</strong>
      <span>{sender} → {recipient}</span>
      {stopButton}
    </header>
    <span>{card.description}</span>
    {active && card.progress_note && <small>{card.progress_note}</small>}
    {!receipt && card.result_summary && <span>{card.result_summary}</span>}
    {(receipt || !card.need_callback || active) && <CardFiles {...{card,api,lang}}/>}
  </div>;
}

export function CardHistory({task,lang,api,revision}:Props & {task:string;revision?:string}) {
  const [open,setOpen]=useState(false), [cursor,setCursor]=useState(0);
  const [rows,setRows]=useState<HandoffCard[]>([]);
  const [more,setMore]=useState(false), [error,setError]=useState(false);
  useEffect(()=>{setCursor(0);setRows([]);setMore(false)},[task,revision]);
  useEffect(()=>{
    if (!open || !api.taskCards) return;
    const controller=new AbortController();
    setError(false);
    api.taskCards(task,cursor,controller.signal).then(({cards})=>{
      if(controller.signal.aborted)return;
      setRows(prev=>cursor?[...prev.filter(c=>c.created_seq>=cursor),...cards]:cards);
      setMore(cards.length===50);
    }).catch(()=>{if(!controller.signal.aborted)setError(true)});
    return ()=>controller.abort();
  },[open,task,cursor,api,revision]);
  const groups=new Map<string,HandoffCard[]>();
  for(const card of rows){
    const date=new Date(card.created_at).toLocaleDateString(lang);
    if(!groups.has(date))groups.set(date,[]);
    groups.get(date)!.push(card);
  }
  const zh=lang==="zh";
  return <section className="card-history">
    <button aria-expanded={open} onClick={()=>setOpen(!open)}>{zh?"运行记录":"Run history"}</button>
    {open && (error ? <small role="alert">{zh?"读取失败":"Failed to load"}</small> : <>
      {[...groups].map(([date,cards])=><details key={date}><summary>{date} · {cards.length}</summary>
        <div>{cards.map(card=><Handoff history key={card.id} {...{api,lang,card}}/>)}</div></details>)}
      {more && rows.length>0 && <button onClick={()=>setCursor(rows.at(-1)!.created_seq)}>{zh?"更早":"Earlier"}</button>}
    </>)}
  </section>;
}
