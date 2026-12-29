import {useState} from "react";
import type {Bot,Message,SkiffApi} from "../api/models";
import {decisionRef} from "../api/sessions";
import type {Mutate} from "./BotView";

export function PaiProposal({message,session,zh,disabled,preview,mutate,bot,open}:{
  message:Message; session:string; zh:boolean; disabled?:boolean; preview?:SkiffApi["paiPreview"];
  mutate:Mutate; bot?:Bot; open?:(bot:Bot)=>void;
}) {
  const card=message.question_card!,ref=decisionRef(message),deleting=card.kind==="pai-delete";
  const [persona,setPersona]=useState(""),[busy,setBusy]=useState(false),[failed,setFailed]=useState(false);
  const status=message.card_status || (!(Date.parse(card.expires_at??"")>Date.now())?"expired":null);
  const blocked=disabled || busy || (deleting ? !card.target_id : !preview || card.kind!=="pai-create") || !ref || !session || card.revision!==1 || !card.device || !card.title || !card.description;
  async function submit(decision:"preview"|"confirm"|"cancel") {
    if(blocked || status || !ref || decision==="confirm"&&!deleting&&!persona)return;
    setBusy(true);
    setFailed(false);
    try {
      if(decision==="preview"){
        if(!deleting && preview)setPersona(await preview(session,ref,1));
      } else await mutate({type:"pai.decide",...(deleting?{kind:"pai-delete" as const}:{}),session_id:session,...ref,expected_revision:1,decision});
    } catch {setFailed(true)}
    finally {setBusy(false)}
  }
  return <section className={deleting?"question-card":"question-card worker-decision-card"} aria-busy={busy}>
    <h3>{deleting?(zh?"删除派派":"Delete Pai"):(zh?"创建派派":"Create Pai")} · {card.title}</h3>
    <p>{card.description}</p>
    <p>{zh?"所属设备":"Device"} · {card.device}</p>
    {deleting && status==="confirmed" ? <small className="card-status">{zh?"已删除":"Deleted"}</small>
      : status==="missing" ? <small className="card-status">{zh?"该派派已不存在":"This Pai no longer exists"}</small>
      : status==="confirmed" ? <div className="worker-decision-actions">
      <span>{zh?"已创建":"Created"}</span>
      {bot&&open ? <button className="secondary ghost" onClick={()=>open(bot)}>{zh?"打开对话":"Open chat"}</button> : <span>{zh?"暂不可用":"Unavailable"}</span>}
    </div> : status ? <small className="card-status">{status==="canceled"?(zh?"已取消":"Canceled"):(zh?"已失效":"Expired")}</small> : <>
      {deleting ? <p className="danger-text">{zh?"将清理该派派及相关会话、任务数据，不可撤销。":"This removes the Pai and related chat and task data. This cannot be undone."}</p> :
      <button className="secondary ghost" disabled={blocked} aria-expanded={!!persona}
        onClick={()=>persona?setPersona(""):void submit("preview")}>{persona?(zh?"收起人设":"Hide profile"):(zh?"查看完整人设":"View full profile")}</button>}
      {persona&&<p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{persona}</p>}
      {failed&&<p role="alert">{zh?"未能加载，请重试。":"Could not load. Try again."}</p>}
      <div className="worker-decision-actions">
        <button className={deleting?"danger":"primary"} disabled={blocked||!deleting&&!persona} onClick={()=>void submit("confirm")}>
          {deleting?(zh?"确认删除":"Confirm deletion"):(zh?"确认创建":"Confirm creation")}
        </button>
        <button className="secondary ghost" disabled={blocked} onClick={()=>void submit("cancel")}>{zh?"取消":"Cancel"}</button>
      </div>
    </>}
  </section>;
}
