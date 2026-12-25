import { Check, GitBranch } from "lucide-react";
import { DecisionOption } from "./WorkerDecisionQuestion";
import { useState } from "react";
import {
  type QuestionCard as Card,
  type QuestionField,
  type Message,
} from "../api/models";

export function QuestionOptions({field,selected,setSelected,custom,setCustom,lang="zh",disabled=false}:{field:QuestionField;selected:string[];setSelected:(value:string[])=>void;custom:string;setCustom:(value:string)=>void;lang?:"zh"|"en";disabled?:boolean}) {
  return <fieldset className="question-field" disabled={disabled}>
    <legend>{field.label}</legend>
    <div className="question-options">{field.options?.map(o=><label className="question-option" key={o.id}>
      <input type={field.mode==="multiple"?"checkbox":"radio"} name={field.id} checked={selected.includes(o.id)} disabled={o.online===false} onChange={e=>setSelected(field.mode==="single"?[o.id]:e.target.checked?[...new Set([...selected,o.id])]:selected.filter(id=>id!==o.id))}/>
      <span>{o.label}{o.online===false&&<small className="question-option-detail">{lang==="zh"?"离线":"Offline"}</small>}{o.reason&&<small className="question-option-detail">{o.reason}</small>}</span>
      {o.recommended&&<small className="recommended-label">{lang==="en"?"Recommended":"推荐"}</small>}
    </label>)}</div>
    {field.custom_input&&<textarea aria-label={field.label+(lang==="zh"?" 补充说明":" Additional notes")} rows={2} value={custom} onChange={e=>setCustom(e.target.value)} placeholder={lang==="zh"?"补充说明（选填）":"Additional notes (optional)"}/>}
  </fieldset>;
}
export function TaskQuestion({card, status, source, lang, submit, disabled=false}: {
  disabled?:boolean;
  card:Card; status:Message["card_status"]; source:string; lang:"zh"|"en";
  submit:(decision:string, cancel:boolean, version:number)=>Promise<boolean>;
}) {
  const zh = lang==="zh", active = !status && !!card.version, done = status==="confirmed";
  const fields: QuestionField[] = card.fields?.length ? card.fields : [{id:"confirm",label:"",mode:"single",options:[{id:"yes",label:zh?"确认":"Confirm"}]}];
  const [answers,setAnswers] = useState<Record<string,string[]>>(
    () => Object.fromEntries(fields.map(f=>[f.id,f.default ?? []])));
  const [note,setNote] = useState("");
  const [submitting,setBusy] = useState(false);
  const busy=disabled || submitting;
  const text = fields.flatMap(f=>{
    const labels = answers[f.id]?.map(id=>f.options?.find(o=>o.id===id)?.label).filter(Boolean);
    return labels?.length ? [(f.label ? f.label+(zh?"：":": ") : "")+labels.join(zh?"、":", ")] : [];
  }).concat(note.trim()).filter(Boolean).join("\n");
  async function send(cancel:boolean) {
    if (busy || !active || !card.version) return;
    setBusy(true);
    try { await submit(cancel?"":text,cancel,card.version); } finally { setBusy(false); }
  }
  const placeholder=zh?"补充说明，或直接输入你的决定（可选）…":"Add a note or enter your own decision…";
  return <div className="question-card worker-decision-card">
    <header className="worker-decision-header">
      <span className={"worker-decision-badge"+(done?" completed":"")}>
        {done?<Check size={15}/>:<GitBranch size={15}/>}
        {done?(zh?"已完成决策":"Decision submitted"):active?(zh?"需要决策":"Decision needed"):status==="canceled"?(zh?"已取消":"Canceled"):(zh?"已失效":"Expired")}
      </span>
      <span className="worker-decision-node">{source}</span>
    </header>
    <div className="worker-decision-body"><h3>{card.title}</h3><p>{active?card.description:card.decision}</p></div>
    {active && <>
      {fields.map(f=><div className="decision-field" key={f.id}>
        {f.label && <strong>{f.label}</strong>}
        {f.options.map((o,index)=>{
          const selected=answers[f.id]?.includes(o.id) ?? false;
          return <DecisionOption key={o.id} index={index} label={o.label} zh={zh}
            description={o.reason} recommended={o.recommended} selected={selected} disabled={busy || o.online===false}
            toggle={()=>setAnswers(old=>({...old,[f.id]:selected?old[f.id].filter(id=>id!==o.id):
              f.mode==="multiple"?[...(old[f.id]??[]),o.id]:[o.id]}))}/>;
        })}
      </div>)}
      <input className="worker-decision-note" aria-label={placeholder} placeholder={placeholder} value={note}
        disabled={busy} onChange={event=>setNote(event.target.value)}/>
      <div className="worker-decision-actions">
        <button type="button" className="worker-decision-cancel" disabled={busy} onClick={()=>void send(true)}>{zh?"取消任务":"Cancel task"}</button>
        <button type="button" className="primary" disabled={!text || busy} onClick={()=>void send(false)}>{zh?"确认提交":"Confirm"}</button>
      </div>
    </>}
  </div>;
}
