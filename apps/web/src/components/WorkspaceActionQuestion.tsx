import { useToast } from "./Toast";
import { grantBlockLabel, validWorkspaceAction } from "../api/workspaceAction";
import { useEffect, useRef, useState } from "react";
import { LoaderCircle } from "lucide-react";
import type { Message, QuestionCard, Workspace } from "../api/models";
import { workspaceActionLabel } from "../api/attention";
import { nodeDisplayName } from "../api/nodeNames";

export function WorkspaceActionQuestion({card, status, blocked, state, lang, disabled, submit}:{
  card:QuestionCard; status:Message["card_status"]; blocked?:Message["grant_blocked"]; state:Workspace; lang:"zh"|"en"; disabled?:boolean;
  submit:(choice:"confirm"|"cancel", onError:(message:string)=>void)=>Promise<boolean>;
}) {
  const action=card.workspace_action!;
  const zh=lang==="zh";
  const [pending,setPending]=useState<"confirm"|"cancel"|null>(null);
  const inFlight=useRef(false);
  const {show} = useToast();
  const grant=action?.action==="grant_working_folders";
  const expires=grant && typeof card.expires_at==="string" ? Date.parse(card.expires_at) : 0;
  const [,refresh]=useState(0);
  useEffect(()=>{
    if (!expires || status || expires<=Date.now()) return;
    const timer=setTimeout(()=>refresh(Date.now()),expires-Date.now());
    return ()=>clearTimeout(timer);
  },[expires,status]);
  if (!validWorkspaceAction(card)) return <section className="question-card workspace-action-card">
    {zh?"无法核对这项申请，请重新申请或更新客户端。":"Cannot verify this request. Ask again or update the app."}
  </section>;
  if (grant && status!=null && typeof status!=="string") status="canceled";
  if (grant && !status && Date.now()>=expires) status="expired";
  const answer=async(choice:"confirm"|"cancel")=>{
    if(inFlight.current||status||blocked||disabled||(grant && Date.now()>=expires))return;
    inFlight.current=true;
    setPending(choice);
    try{await submit(choice, message => show(message, {tone:"error"}));}finally{inFlight.current=false;setPending(null);}
  };
  const verb = workspaceActionLabel(action.action, lang);
  if (grant) {
    const paths=action.paths!;
    const result=status==="confirmed" ? (zh?"已同意，写入结果请查看设备回执。":"Approved. Check the device receipt for the result.")
      : status==="denied" ? (zh?"已拒绝":"Declined") : status==="expired" ? (zh?"已过期":"Expired") : (zh?"已失效":"No longer active");
    return <section className="question-card worker-decision-card workspace-action-card folder-grant" aria-label={verb}>
      <header className="worker-decision-header"><h3>{verb}</h3></header>
      <div>{zh?"后续任务仍可访问这些文件夹，可在「设备」中撤销。不会额外授予 macOS 系统权限。"
        :"Future tasks can access these folders until you revoke access in Devices. This grants no additional macOS permissions."}</div>
      <dl>
        <dt>{zh?"设备":"Device"}</dt><dd><bdi>{action.node_name}</bdi></dd>
        <dt>ID</dt><dd><bdi>{action.target_id}</bdi></dd>
        <dt>{zh?"用途":"Purpose"}</dt><dd><bdi>{action.reason}</bdi></dd>
      </dl>
      <div><strong>{zh?`工作文件夹（${paths.length}）`:`Working folders (${paths.length})`}</strong>
        <ol>{paths.map(path=><li key={path}><bdi dir="ltr">{path}</bdi></li>)}</ol>
      </div>
      {status ? <div role="status">{result}</div> : blocked ? <div role="status">
        {grantBlockLabel(blocked,zh)}
      </div> : <div className="worker-decision-actions">
        <button type="button" className="secondary ghost" disabled={disabled||!!pending} onClick={()=>void answer("cancel")}>
          {pending==="cancel"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"拒绝全部":"Decline all"}</button>
        <button type="button" className="primary" disabled={disabled||!!pending} onClick={()=>void answer("confirm")}>
          {pending==="confirm"&&<LoaderCircle size={14} className="worker-decision-spinner"/>}{zh?"同意全部":"Allow all"}</button>
      </div>}
    </section>;
  }
  const node=state.nodes.find(n=>n.agents.some(a=>a.record_id===action.target_id||a.agent_id===action.target_id));
  const agent=node?.agents.find(a=>a.record_id===action.target_id||a.agent_id===action.target_id);
  const skill=state.skills.find(s=>s.skill_id===action.target_id);
  const quoted=[...(card.description||"").matchAll(/「([^」]+)」/g)].map(m=>m[1]);
  const target=action.action==="trigger_update" ? "" : action.action==="disable_device_agent"
    ? [node?nodeDisplayName(node,lang):quoted[0],agent?.name||agent?.kind||quoted[1]].filter(Boolean).join(" · ")
    : skill?.name||quoted[0];
  const names=action.affected_members||[];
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
