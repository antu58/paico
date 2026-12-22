import { Check, GitBranch } from "lucide-react";
import { DecisionOption } from "./WorkerDecisionQuestion";
import { useState } from "react";
import {
  type ProjectInput,
  type GroupInput,
  type QuestionCard as Card,
  type QuestionField,
  type Message,
  type Workspace,
} from "../api/models";
import { DialogActions } from "./overlays";
import { Field, Modal } from "./ui";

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
export function BootstrapDialog({lang="zh",close,submit}: {lang?:"zh"|"en";close:()=>void;submit:(data:ProjectInput)=>Promise<boolean>}) {
 const zh=lang==="zh",[name,setName]=useState(""),[description,setDescription]=useState(""),[busy,setBusy]=useState(false);
 return <Modal title={zh?"新建项目":"New project"} close={close} dismissible={!busy} onSubmit={async e=>{e.preventDefault();setBusy(true);try{await submit({name:name.trim(),description});}finally{setBusy(false);}}}>
 <Field label={zh?"名称":"Name"}><input autoFocus required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></Field>
 <Field label={zh?"描述（可选）":"Description (optional)"}><textarea rows={3} value={description} onChange={e=>setDescription(e.target.value)}/></Field>
 <DialogActions><button type="button" className="secondary ghost" onClick={close}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||!name.trim()}>{zh?"创建":"Create"}</button></DialogActions></Modal>;
}
export function GroupDialog({lang="zh",state,close,submit}: {lang?:"zh"|"en";state:Workspace;close:()=>void;submit:(data:GroupInput)=>Promise<boolean>}) {
 const zh=lang==="zh",[mode,setMode]=useState<"merge"|"empty">("merge"),[name,setName]=useState(""),[description,setDescription]=useState(""),[query,setQuery]=useState(""),[ids,setIds]=useState<string[]>([]),[busy,setBusy]=useState(false);
 const available=state.projects.filter(p=>!p.group_id&&(p.name+" "+p.code+" "+p.description).toLowerCase().includes(query.toLowerCase()));
 return <Modal title={zh?"新建项目组":"New group"} close={close} dismissible={!busy} onSubmit={async e=>{e.preventDefault();setBusy(true);try{await submit({name:name.trim(),description,project_ids:mode==="merge"?ids:[]});}finally{setBusy(false);}}}>
 <div className="group-modes"><button type="button" className={mode==="merge"?"active":""} onClick={()=>setMode("merge")}>{zh?"合并已有项目":"Merge existing projects"}</button><button type="button" className={mode==="empty"?"active":""} onClick={()=>setMode("empty")}>{zh?"从零新建项目组":"Create from scratch"}</button></div>
 {mode==="merge"&&<><input placeholder={zh?"搜索项目":"Search projects"} aria-label={zh?"搜索项目":"Search projects"} value={query} onChange={e=>setQuery(e.target.value)}/><div className="group-project-picker">{available.map(p=><label key={p.project_id} className="question-option"><input type="checkbox" checked={ids.includes(p.project_id)} onChange={e=>setIds(old=>e.target.checked?[...old,p.project_id]:old.filter(id=>id!==p.project_id))}/><span><code>{p.code}</code> {p.name}</span></label>)}{!available.length&&<p className="section-empty">{zh?"暂无匹配项目":"No matching projects"}</p>}</div></>}
 <Field label={mode==="merge"?(zh?"名称（可选）":"Name (optional)"):(zh?"名称":"Name")}><input required={mode==="empty"} maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></Field>
 <Field label={zh?"描述（可选）":"Description (optional)"}><textarea rows={3} value={description} onChange={e=>setDescription(e.target.value)}/></Field>
 <DialogActions><button type="button" className="secondary ghost" onClick={close}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||(mode==="merge"?!ids.length:!name.trim())}>{zh?"创建":"Create"}</button></DialogActions></Modal>;
}
export function TaskQuestion({card, status, source, lang, submit}: {
  card:Card; status:Message["card_status"]; source:string; lang:"zh"|"en";
  submit:(decision:string, cancel:boolean, version:number)=>Promise<boolean>;
}) {
  const zh = lang==="zh", active = !status && !!card.version, done = status==="confirmed";
  const fields: QuestionField[] = card.fields?.length ? card.fields : [{id:"confirm",label:"",mode:"single",options:[{id:"yes",label:zh?"确认":"Confirm"}]}];
  const [answers,setAnswers] = useState<Record<string,string[]>>(
    () => Object.fromEntries(fields.map(f=>[f.id,f.default ?? []])));
  const [note,setNote] = useState("");
  const [busy,setBusy] = useState(false);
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
