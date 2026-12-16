import { Check, GitBranch } from "lucide-react";
import { DecisionOption } from "./WorkerDecisionQuestion";
import { memberDisplayName } from "../api/memberNames";
import { useState } from "react";
import {
  type ProjectInput,
  type RelationChoice,
  type GroupInput,
  type QuestionCard as Card,
  type QuestionField,
  type Workspace,
} from "../api/models";
import { DialogActions } from "./overlays";
import { Avatar, Field, Modal } from "./ui";

export function QuestionOptions({field,selected,setSelected,custom,setCustom,lang="zh",disabled=false}:{field:QuestionField;selected:string[];setSelected:(value:string[])=>void;custom:string;setCustom:(value:string)=>void;lang?:"zh"|"en";disabled?:boolean}) {
  return <fieldset className="question-field" disabled={disabled}>
    <legend>{field.label}</legend>
    <div className="question-options">{field.options.map(o=><label className="question-option" key={o.id}>
      <input type={field.mode==="multiple"?"checkbox":"radio"} name={field.id} checked={selected.includes(o.id)} disabled={o.online===false} onChange={e=>setSelected(field.mode==="single"?[o.id]:e.target.checked?[...new Set([...selected,o.id])]:selected.filter(id=>id!==o.id))}/>
      <span>{o.label}{o.online===false&&<small className="question-option-detail">{lang==="zh"?"离线":"Offline"}</small>}{o.reason&&<small className="question-option-detail">{o.reason}</small>}</span>
      {o.recommended&&<small className="recommended-label">{lang==="en"?"Recommended":"推荐"}</small>}
    </label>)}</div>
    {field.custom_input&&<textarea aria-label={field.label+(lang==="zh"?" 补充说明":" Additional notes")} rows={2} value={custom} onChange={e=>setCustom(e.target.value)} placeholder={lang==="zh"?"补充说明（选填）":"Additional notes (optional)"}/>}
  </fieldset>;
}
export function BootstrapDialog({lang="zh",state,close,submit}: {lang?:"zh"|"en";state:Workspace;close:()=>void;submit:(data:ProjectInput)=>Promise<boolean>}) {
 const zh=lang==="zh",[name,setName]=useState(""),[description,setDescription]=useState(""),[ids,setIds]=useState<string[]>([]),[relations,setRelations]=useState<Record<string,string>>({}),[busy,setBusy]=useState(false);
 return <Modal title={zh?"新建项目":"New project"} close={close} dismissible={!busy} onSubmit={async e=>{e.preventDefault();setBusy(true);try{await submit({name:name.trim(),description,member_relations:ids.map(bot_id=>({bot_id,relation_description:relations[bot_id]||""}))});}finally{setBusy(false);}}}>
 <Field label={zh?"名称":"Name"}><input autoFocus required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></Field>
 <Field label={zh?"描述（可选）":"Description (optional)"}><textarea rows={3} value={description} onChange={e=>setDescription(e.target.value)}/></Field>
 <fieldset className="question-field"><legend>{zh?"关联已有派派（可选）":"Link existing Pais (optional)"}</legend><div className="group-project-picker">{state.bots.map(b=><div key={b.bot_id} className="member-relation-option"><label className="question-option"><input type="checkbox" checked={ids.includes(b.bot_id)} onChange={e=>setIds(old=>e.target.checked?[...old,b.bot_id]:old.filter(id=>id!==b.bot_id))}/><Avatar bot={b} size={24}/><span>{memberDisplayName(b,lang)}<small className="question-option-detail">{b.summary}</small></span></label>{ids.includes(b.bot_id)&&<textarea rows={2} maxLength={1000} aria-label={(zh?"关系描述：":"Relationship: ")+memberDisplayName(b,lang)} placeholder={zh?"关系描述（可选）":"Relationship (optional)"} value={relations[b.bot_id]||""} onChange={e=>setRelations(r=>({...r,[b.bot_id]:e.target.value}))}/>}</div>)}</div></fieldset>
 <DialogActions><button type="button" className="secondary ghost" onClick={close}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||!name.trim()}>{zh?"创建":"Create"}</button></DialogActions></Modal>;
}
export function GroupQuestion({
  lang = "zh",
  card,
  state,
  disabled = false,
  submit,
  cancel,
}: {
  card: Card;
  state: Workspace;
  disabled?: boolean;
  cancel:()=>Promise<boolean>;
  submit: (data: GroupInput) => Promise<boolean>;
  lang?: "zh" | "en";
}) {
  const [ids, setIds] = useState<string[]>(
      card.fields?.find((f) => f.id === "project_ids")?.default || [],
    ),
    [goal, setGoal] = useState(card.description || ""),
    [mode, setMode] = useState<"merge" | "empty">("merge"),
    [query, setQuery] = useState(""),
    [busy, setBusy] = useState(false);
  const available = state.projects.filter((p) => !p.group_id),
    visible = available.filter((p) =>
      (p.name + " " + p.description)
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
    );
  return (
    <div className="question-card group-question">
      <div className="group-modes">
        <button
          type="button"
          className={mode === "merge" ? "active" : ""}
          disabled={disabled || busy}
          onClick={() => setMode("merge")}
        >
          {lang === "en" ? "Merge existing projects" : "合并已有项目"}
        </button>
        <button
          type="button"
          className={mode === "empty" ? "active" : ""}
          disabled={disabled || busy}
          onClick={() => setMode("empty")}
        >
          {lang === "en" ? "Create from scratch" : "从零新建项目组"}
        </button>
      </div>
      {mode === "merge" ? (
        <>
          <input
            aria-label={lang === "en" ? "Search projects" : "搜索项目"}
            placeholder={lang === "en" ? "Search projects" : "搜索项目"}
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="group-project-picker">
            {visible.map((p) => (
              <label key={p.project_id} className="question-option">
                <input
                  type="checkbox"
                  checked={ids.includes(p.project_id)}
                  disabled={disabled || busy}
                  onChange={(e) =>
                    setIds((old) =>
                      e.target.checked
                        ? [...old, p.project_id]
                        : old.filter((id) => id !== p.project_id),
                    )
                  }
                />
                <span>
                  {p.name}
                  <small className="question-option-detail">
                    {p.description}
                  </small>
                </span>
              </label>
            ))}
            {!visible.length && <p className="section-empty">{lang === "en" ? "No matching projects" : "暂无匹配项目"}</p>}
          </div>
        </>
      ) : (
        <Field
          label={lang === "en" ? "Group goal or name" : "项目组目标或名称"}
        >
          <textarea
            rows={3}
            value={goal}
            disabled={disabled || busy}
            onChange={(e) => setGoal(e.target.value)}
            placeholder={lang==="zh"?"例如：改善客户体验":"For example, improve customer experience"}
          />
        </Field>
      )}
      <DialogActions>
        {!disabled&&<button className="secondary ghost" disabled={busy} onClick={async()=>{setBusy(true);try{await cancel();}finally{setBusy(false);}}}>{lang==="en"?"Cancel":"取消"}</button>}
        <button
          className="primary"
          disabled={
            disabled || busy || (mode === "merge" ? !ids.length : !goal.trim())
          }
          onClick={async () => {
            setBusy(true);
            try {
              await submit(
                mode === "merge"
                  ? { name: "", description: "", project_ids: ids }
                  : {
                      name: goal.trim().length <= 32 ? goal.trim() : "",
                      description: goal.trim(),
                      project_ids: [],
                    },
              );
            } finally {
              setBusy(false);
            }
          }}
        >
          {lang === "en"
            ? disabled
              ? "Confirmed"
              : busy
                ? "Creating…"
                : "Confirm"
            : disabled
              ? "已确认"
              : busy
                ? "创建中…"
                : "确认"}
        </button>
      </DialogActions>
    </div>
  );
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
export function ItemQuestion({title, description, fields, status, resolution, source, lang, submit}: {
  title:string; description:string; fields:QuestionField[]; status:string; resolution?:string;
  source?:string; lang:"zh"|"en"; submit:(decision:string, cancel:boolean)=>Promise<boolean>;
}) {
  const [answers,setAnswers] = useState<Record<string,string[]>>(
    () => Object.fromEntries(fields.map(f=>[f.id,f.default ?? []])));
  const [note,setNote] = useState("");
  const [busy,setBusy] = useState(false);
  const zh = lang==="zh", active = status==="needs-you", done = status==="completed";
  const text = fields.flatMap(f=>{
    const labels = answers[f.id]?.map(id=>f.options.find(o=>o.id===id)?.label).filter(Boolean);
    return labels?.length ? [(f.label ? f.label+(zh?"：":": ") : "")+labels.join(zh?"、":", ")] : [];
  }).concat(note.trim()).filter(Boolean).join("\n");
  async function send(cancel:boolean) {
    if (busy || !active) return;
    setBusy(true);
    try { await submit(cancel?"":text,cancel); } finally { setBusy(false); }
  }
  const placeholder=zh?"补充说明，或直接输入你的决定（可选）…":"Add a note or enter your own decision…";
  return <div className="question-card worker-decision-card">
    <header className="worker-decision-header">
      <span className={"worker-decision-badge"+(done?" completed":"")}>
        {done?<Check size={15}/>:<GitBranch size={15}/>}
        {done?(zh?"已完成决策":"Decision submitted"):active?(zh?"需要决策":"Decision needed"):(zh?"已取消":"Canceled")}
      </span>
      <span className="worker-decision-node">{source}</span>
    </header>
    <div className="worker-decision-body"><h3>{title}</h3><p>{active?description:resolution}</p></div>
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

export function ProjectRelationQuestion({card,disabled,lang="zh",submit}:{card:Card;disabled:boolean;lang?:"zh"|"en";submit:(id:string,choice:RelationChoice)=>Promise<boolean>}) {
 const proposal=card.relation,zh=lang==="zh",[busy,setBusy]=useState(false);
 if(!proposal)return null;
 const choices:RelationChoice[]=proposal.action==="unlink"?["unlink","skip"]:proposal.action==="link_existing"?["link_existing","create_and_link","skip"]:["create_and_link","skip"];
 const label = (choice: RelationChoice) => {
   switch (choice) {
     case "link_existing":
       return zh ? `关联已有项目 [${proposal.code}] ${proposal.existing_name}` : `Link [${proposal.code}] ${proposal.existing_name}`;
     case "create_and_link":
       return zh ? `新建并关联${proposal.name ? `「${proposal.name}」` : ""}` : `Create and link ${proposal.name || "new project"}`;
     case "unlink":
       return zh ? `确认解除关联 [${proposal.code}] ${proposal.existing_name}` : `Unlink [${proposal.code}] ${proposal.existing_name}`;
     case "skip":
       return zh ? (proposal.action === "unlink" ? "取消" : "暂不关联") : "Skip";
   }
 };
 return <section className="question-card project-relation-card">
   <h3>{zh ? "项目关联" : "Project link"}</h3>
   {proposal.relation_description && <p>{proposal.relation_description}</p>}
   {disabled && proposal.action === "create_and_link" && <p>{proposal.name}</p>}
   {disabled ? <small className="muted">{zh ? "已处理" : "Handled"}</small> :
     <div className="relation-choices">
       {choices.map((choice, i) => (
         <button key={choice} className={i === 0 ? "primary" : choice === "skip" ? "secondary ghost" : "secondary"} disabled={busy} onClick={async () => {
           setBusy(true);
           try { await submit(proposal.proposal_id, choice); }
           finally { setBusy(false); }
         }}>{label(choice)}</button>
       ))}
     </div>}
 </section>;
}
