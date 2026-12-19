import { useToast } from "./Toast";
import { useState } from "react";
import { LoaderCircle } from "lucide-react";
import type { Message, QuestionCard, Workspace } from "../api/models";
import { workspaceActionLabel } from "../api/attention";
import { nodeDisplayName } from "../api/nodeNames";

export function WorkspaceActionQuestion({card, status, state, lang, disabled, submit}:{
  card:QuestionCard; status:Message["card_status"]; state:Workspace; lang:"zh"|"en"; disabled?:boolean;
  submit:(choice:"confirm"|"cancel", onError:(message:string)=>void)=>Promise<boolean>;
}) {
  const action=card.workspace_action!;
  const zh=lang==="zh";
  const [pending,setPending]=useState<"confirm"|"cancel"|null>(null);
  const {show} = useToast();
  const node=state.nodes.find(n=>n.agents.some(a=>a.record_id===action.target_id||a.agent_id===action.target_id));
  const agent=node?.agents.find(a=>a.record_id===action.target_id||a.agent_id===action.target_id);
  const skill=state.skills.find(s=>s.skill_id===action.target_id);
  const quoted=[...(card.description||"").matchAll(/「([^」]+)」/g)].map(m=>m[1]);
  const target=action.action==="trigger_update" ? "" : action.action==="disable_device_agent"
    ? [node?nodeDisplayName(node,lang):quoted[0],agent?.name||agent?.kind||quoted[1]].filter(Boolean).join(" · ")
    : skill?.name||quoted[0];
  const verb = workspaceActionLabel(action.action, lang);
  const names=action.affected_members||[];
  const answer=async(choice:"confirm"|"cancel")=>{
    if(pending||status||disabled)return;
    setPending(choice);
    try{await submit(choice, message => show(message, {tone:"error"}));}finally{setPending(null);}
  };
  return <section className="question-card worker-decision-card workspace-action-card" aria-label={verb}>
    <header className="worker-decision-header">
      <h3>{verb}{target&&` · ${target}`}</h3>
      {status&&<small className="card-status">{status==="confirmed"?zh?"已确认":"Confirmed":status==="canceled"?zh?"已取消":"Canceled":zh?"已失效":"Expired"}</small>}
    </header>
    <div className="worker-decision-body">
      {!status&&action.action==="trigger_update"&&<p>{card.description}</p>}
      {names.length>0&&<p>{zh?"涉及的派派：":"Affected Pais: "}{names.join(zh?"、":", ")}</p>}
      {!status&&action.action==="disable_device_agent"&&<p>{zh?"其他派派或定时任务可能无法再使用此智能体。":"Other Pais or scheduled tasks may lose access to this agent."}</p>}
      {!status&&action.action==="delete_skill"&&<p>{zh?"删除后，所有派派都无法再用这项技能。已开始的任务继续使用原版本。":"All Pais will lose this skill. Running tasks will keep their current version."}</p>}
    </div>
    {!status&&<><div className="worker-decision-actions">
      <button className="primary" disabled={disabled||!!pending} onClick={()=>void answer("confirm")}>{pending==="confirm"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"确认":"Confirm"}</button>
      <button className="secondary ghost" disabled={disabled||!!pending} onClick={()=>void answer("cancel")}>{pending==="cancel"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"取消":"Cancel"}</button>
    </div></>}
  </section>;
}
