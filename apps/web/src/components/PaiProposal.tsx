import {useState} from "react";
import type {Bot,Message,SkiffApi} from "../api/models";
import {decisionRef} from "../api/sessions";
import type {Mutate} from "./BotView";

export function PaiProposal({message,session,zh,disabled,preview,mutate,bot,open}:{
  message:Message; session:string; zh:boolean; disabled?:boolean; preview?:SkiffApi["paiPreview"];
  mutate:Mutate; bot?:Bot; open?:(bot:Bot)=>void;
}) {
  const card=message.question_card!,ref=decisionRef(message);
  const [persona,setPersona]=useState(""),[busy,setBusy]=useState(false),[failed,setFailed]=useState(false);
  const status=message.card_status || (!(Date.parse(card.expires_at??"")>Date.now())?"expired":null);
  const blocked=disabled || busy || !preview || !ref || !session || card.revision!==1 || !card.device || !card.title || !card.description;
  async function submit(decision:"preview"|"confirm"|"cancel") {
    if(blocked || status || !ref || !preview || decision==="confirm"&&!persona)return;
    setBusy(true);
    setFailed(false);
    try {
      if(decision==="preview")setPersona(await preview(session,ref,1));
      else await mutate({type:"pai.decide",session_id:session,...ref,expected_revision:1,decision});
    } catch {setFailed(true)}
    finally {setBusy(false)}
  }
  return <section className="question-card worker-decision-card" aria-busy={busy}>
    <h3>{zh?"创建派派":"Create Pai"} · {card.title}</h3>
    <p>{card.description}</p>
    <p>{zh?"所属设备":"Device"} · {card.device}</p>
    {status==="confirmed" ? <div className="worker-decision-actions">
      <span>{zh?"已创建":"Created"}</span>
      {bot&&open ? <button className="secondary ghost" onClick={()=>open(bot)}>{zh?"打开对话":"Open chat"}</button> : <span>{zh?"暂不可用":"Unavailable"}</span>}
    </div> : status ? <small className="card-status">{status==="canceled"?(zh?"已取消":"Canceled"):(zh?"已失效":"Expired")}</small> : <>
      <button className="secondary ghost" disabled={blocked} aria-expanded={!!persona}
        onClick={()=>persona?setPersona(""):void submit("preview")}>{persona?(zh?"收起人设":"Hide profile"):(zh?"查看完整人设":"View full profile")}</button>
      {persona&&<p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{persona}</p>}
      {failed&&<p role="alert">{zh?"未能加载，请重试。":"Could not load. Try again."}</p>}
      <div className="worker-decision-actions">
        <button className="primary" disabled={blocked||!persona} onClick={()=>void submit("confirm")}>{zh?"确认创建":"Confirm creation"}</button>
        <button className="secondary ghost" disabled={blocked} onClick={()=>void submit("cancel")}>{zh?"取消":"Cancel"}</button>
      </div>
    </>}
  </section>;
}
