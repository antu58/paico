import { useEffect, useState } from "react";
import type { HandoffCard, SkiffApi } from "../api/models";
import { TaskStatus } from "./CollaborationCard";

type CardApi = Pick<SkiffApi,"attachmentContent"|"taskReport"|"taskCards">;
type Props = {lang:"zh"|"en";api:CardApi};

export function Handoff({card,lang,api,stop}:Props & {card:HandoffCard;stop?:(id:string)=>Promise<boolean>}) {
  const zh = lang==="zh", receipt = card.kind==="receipt";
  const [busy,setBusy] = useState(false), [error,setError] = useState(false);
  const [report,setReport] = useState<{id:string;text:string;next:number;total:number}>();
  const status = receipt ? card.outcome || card.status : card.phase || card.status;
  const active = !receipt && ["pending","running"].includes(card.status);
  const sender = card.from_name || (card.from_kind==="schedule" ? (zh?"定时":"Schedule") : (zh?"主人":"Owner"));
  const recipient = card.to_name || (zh?"派派":"Pai");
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
  return <div className="collaboration-card handoff-card" data-card-id={card.id}>
    <header>
      {receipt && card.reply_to_message_id ?
        <button onClick={()=>{
          const target=document.getElementById("message-"+card.reply_to_message_id);
          target?.focus({preventScroll:true});target?.scrollIntoView({block:"center"});
        }}>{zh?"回应":"Reply to"} {card.task_code}</button> : <strong>{card.task_code}</strong>}
      <span>{sender} → {recipient}</span>
      <TaskStatus lang={lang} status={status==="done"?"completed":status==="pending"?"queued":status} device={card.to_kind==="device"}/>
      {active && stop && <button disabled={busy} onClick={async()=>{
        setBusy(true);try{await stop(card.id)}finally{setBusy(false)}
      }}>{zh?"停止":"Stop"}</button>}
    </header>
    <span>{card.description}</span>
    {active && card.progress_note && <small>{card.progress_note}</small>}
    {!receipt && card.result_summary && <span>{card.result_summary}</span>}
    {(receipt || !card.need_callback || active) && card.attachments?.map(ref=>
      <button key={ref.ref} disabled={busy} onClick={()=>void open(ref)}>{ref.display_name}</button>)}
    {error && <small role="alert">{zh?"附件无法读取":"Cannot read attachment"}</small>}
    {report && <><div className="handoff-result">{report.text}</div>
      {report.next<report.total && <button disabled={busy} onClick={()=>void open(card.attachments!.find(a=>a.ref===report.id)!,report.next)}>{zh?"下一页":"Next page"}</button>}
      <button onClick={()=>setReport(undefined)}>{zh?"收起":"Close"}</button></>}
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
        <div>{cards.map(card=><Handoff key={card.id} {...{api,lang,card}}/>)}</div></details>)}
      {more && rows.length>0 && <button onClick={()=>setCursor(rows.at(-1)!.created_seq)}>{zh?"更早":"Earlier"}</button>}
    </>)}
  </section>;
}
