import { useEffect, useState } from "react";
import type { HandoffCard, SkiffApi } from "../api/models";
import { ChevronRight } from "lucide-react";
import { Modal } from "./overlays";
import { TaskStatus } from "./CollaborationCard";

type CardApi = Pick<SkiffApi,"attachmentContent"|"taskReport"|"taskCards">;
type Props = {lang:"zh"|"en";api:CardApi};

function ReferenceDetail({card,api,lang,close}:Props & {card:HandoffCard;close:()=>void}) {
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
        const body=activity?.kind==="request" ? activity.result_summary || activity.description : activity?.description;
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
  return <Modal title={[card.task_code,zh?"任务报告":"Task report"].filter(Boolean).join(" · ")}
    close={close} closeLabel={zh?"关闭":"Close"} className="reference-detail">
    {error ? <button onClick={()=>retry(attempt+1)}>{zh?"读取失败，重试":"Failed to load. Retry"}</button>
      : <div key={offset} className="reference-text">{text || (zh?"加载中…":"Loading…")}</div>}
    {next!==undefined && <button onClick={()=>setOffset(next)}>{zh?"下一页":"Next page"}</button>}
    <CardFiles api={api} lang={lang} card={card}/>
  </Modal>;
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
      <button key={ref.ref} disabled={busy} onClick={()=>void open(ref)}>{ref.display_name}</button>)}
    {error && <small role="alert">{zh?"附件无法读取":"Cannot read attachment"}</small>}
    {report && <><div className="handoff-result">{report.text}</div>
      {report.next<report.total && <button disabled={busy} onClick={()=>void open(card.attachments!.find(a=>a.ref===report.id)!,report.next)}>{zh?"下一页":"Next page"}</button>}
      <button onClick={()=>setReport(undefined)}>{zh?"收起":"Close"}</button></>}
  </>;
}

export function Handoff({card,lang,api,stop,history=false}:Props & {card:HandoffCard;history?:boolean;stop?:(id:string)=>Promise<boolean>}) {
  const zh = lang==="zh", receipt = card.kind==="receipt";
  const terminalRequest = card.kind==="request" && card.from_kind==="pai" && ["device","pai"].includes(card.to_kind)
    && (card.status==="canceled" || (!card.need_callback && ["done","failed"].includes(card.status)));
  const reference = !history && (terminalRequest || (receipt && ["device","pai"].includes(card.from_kind)));
  const [busy,setBusy] = useState(false), [detail,setDetail] = useState(false);
  const status = receipt ? card.outcome || card.status : card.phase || card.status;
  const active = !receipt && ["pending","running"].includes(card.status);
  const pai = zh?"派派":"Pai", device = zh?"设备":"Device";
  const sender = card.from_name || (card.from_kind==="device" ? device : card.from_kind==="pai" ? pai :
    card.from_kind==="schedule" ? (zh?"定时":"Schedule") : (zh?"主人":"Owner"));
  const recipient = card.to_name || (card.to_kind==="device" ? device : pai);
  const reason=card.reason || (receipt ? card.description : card.result_summary || "").split("\n",1)[0].trim();
  const hint = ["failed","canceled","cancelled"].includes(status)
    ? (/^[\p{L}\p{N}][\p{L}\p{N} ，。！？：、,.!?:;-]{0,71}$/u.test(reason) && !/^(failed|cancell?ed)$/i.test(reason)
      ? reason : status==="failed" ? (zh?"未能完成任务":"Work could not be completed") : (zh?"执行已停止":"Work stopped"))
    : terminalRequest ? (zh?"结果已返回":"Results available") : (zh?"资料已交给派派整理":"Results sent to Pai for review");
  return <div className={"collaboration-card handoff-card"+(reference?" reference-card":"")} data-card-id={card.id}>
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
    {reference ? <>
      <button className="reference-open" onClick={()=>setDetail(true)}>
        <span>{hint}</span><strong>{zh?"查看报告":"View report"}<ChevronRight size={14}/></strong>
      </button>
      {detail && <ReferenceDetail {...{card,api,lang}} close={()=>setDetail(false)}/>}
    </> : <>
      <span>{card.description}</span>
      {active && card.progress_note && <small>{card.progress_note}</small>}
      {!receipt && card.result_summary && <span>{card.result_summary}</span>}
      {(receipt || !card.need_callback || active) && <CardFiles {...{card,api,lang}}/>}
    </>}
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
