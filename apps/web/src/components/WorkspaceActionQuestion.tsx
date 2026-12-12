import { useState } from "react";
import { Settings2, LoaderCircle } from "lucide-react";
import type { Message, QuestionCard, Workspace } from "../api/models";
import { nodeDisplayName } from "../api/nodeNames";

export function WorkspaceActionQuestion({card, status, state, lang, disabled, submit}:{
  card:QuestionCard; status:Message["card_status"]; state:Workspace; lang:"zh"|"en"; disabled?:boolean;
  submit:(choice:"confirm"|"cancel", onError:(message:string)=>void)=>Promise<boolean>;
}) {
  const action=card.workspace_action!;
  const zh=lang==="zh";
  const [pending,setPending]=useState<"confirm"|"cancel"|null>(null),[error,setError]=useState("");
  const node=state.nodes.find(n=>n.agents.some(a=>a.record_id===action.target_id||a.agent_id===action.target_id));
  const agent=node?.agents.find(a=>a.record_id===action.target_id||a.agent_id===action.target_id);
  const skill=state.skills.find(s=>s.skill_id===action.target_id);
  const quoted=[...(card.worker_decision?.summary||card.description||"").matchAll(/「([^」]+)」/g)].map(m=>m[1]);
  const target=action.action==="disable_device_agent"
    ? [node?nodeDisplayName(node,lang):quoted[0],agent?.name||agent?.kind||quoted[1]].filter(Boolean).join(" · ")
    : skill?.name||quoted[0];
  const verb=action.action==="update_skill"?(zh?"修改技能":"Update skill"):action.action==="delete_skill"?(zh?"删除技能":"Delete skill"):(zh?"关停设备智能体":"Disable device agent");
  const names=action.affected_members||[];
  const answer=async(choice:"confirm"|"cancel")=>{
    if(pending||status||disabled)return;
    setPending(choice);setError("");
    try{await submit(choice,setError);}finally{setPending(null);}
  };
  return <section className="question-card worker-decision-card workspace-action-card" aria-label={zh?"工作台配置确认":"Workspace configuration confirmation"}>
    <header className="worker-decision-header"><span className="worker-decision-badge"><Settings2 size={15}/>{zh?"工作台配置确认":"Workspace configuration confirmation"}</span>
      {status&&<small className="card-status">{status==="confirmed"?zh?"已确认":"Confirmed":status==="canceled"?zh?"已取消":"Canceled":zh?"已失效":"Expired"}</small>}
    </header>
    <div className="worker-decision-body">
      <strong>{verb}{target&&` · ${target}`}</strong>
      {names.length>0&&<p>{zh?"同时挂载于：":"Also mounted by: "}{names.join(zh?"、":", ")}</p>}
      {!status&&action.action==="disable_device_agent"&&<p>{zh?"其他派派或定时任务可能无法再使用此智能体。":"Other Pais or scheduled tasks may lose access to this agent."}</p>}
      {!status&&action.action==="delete_skill"&&<p>{zh?"将从所有派派移除，已开始的任务保留原版本。":"Removed from all Pais. Running tasks keep their version."}</p>}
    </div>
    {!status&&<><div className="worker-decision-actions">
      <button className="primary" disabled={disabled||!!pending} onClick={()=>void answer("confirm")}>{pending==="confirm"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"确认":"Confirm"}</button>
      <button className="secondary" disabled={disabled||!!pending} onClick={()=>void answer("cancel")}>{pending==="cancel"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"取消":"Cancel"}</button>
    </div>{error&&<p role="alert" className="workspace-action-error">{error}</p>}</>}
  </section>;
}
