import { useEffect, useState } from "react";
import type { Message, Workspace } from "../api/models";
import type { Mutate } from "./BotView";

export function AgentApproval({message,sessionId,state,lang,mutate}:{
  message:Message; sessionId:string; state:Workspace; lang:"zh"|"en"; mutate:Mutate;
}) {
  const zh=lang==="zh";
  const {task_id,activity_id,approval_id,description,operation,target,expires_at}=message.question_card!;
  const [busy,setBusy]=useState(false);
  const deadline=Date.parse(expires_at??"");
  const [expired,setExpired]=useState(()=>!(deadline>Date.now()));
  useEffect(()=>{
    if(message.card_status||expired)return;
    const id=setTimeout(()=>setExpired(true),Math.max(0,deadline-Date.now()));
    return ()=>clearTimeout(id);
  },[deadline,expired,message.card_status]);
  const task=state.tasks?.find(t=>t.id===task_id);
  const status=message.card_status||(expired?"expired":null);
  const disabled=busy||Boolean(state.offline||status||!task_id||!approval_id||activity_id!==message.message_id);
  const submit=async(decision:"allow"|"deny")=>{
    if(disabled||!task_id||!activity_id||!approval_id||Date.now()>=deadline)return;
    setBusy(true);
    try{await mutate({type:"approval.answer",session_id:sessionId,task_id,activity_id,approval_id,decision})}
    finally{setBusy(false)}
  };
  const actions:Record<string,string>={command:"Run a command",file:"Change files",permissions:"Expand access",tool:"Call a tool"};
  const targets:Record<string,string>={workspace:"Current workspace",network:"Network",external:"External service",skiff:"PaiCo"};
  const summary=zh?description:[actions[operation??""]||description,targets[target??""]].filter(Boolean).join(" · ");
  const title=zh?"权限申请":"Permission request";
  return <section className="question-card worker-decision-card agent-approval" aria-label={title} data-task-id={task_id} data-activity-id={activity_id}>
    <h3>{title}{task&&<code className="task-code" title={task.title}>{task.code}</code>}</h3>
    <p>{summary}</p>
    {(!status||status==="expired")&&<div className="worker-decision-actions">
      <button className="primary" disabled={disabled} onClick={()=>void submit("allow")}>{zh?"允许":"Allow"}</button>
      <button className="secondary" disabled={disabled} onClick={()=>void submit("deny")}>{zh?"拒绝":"Deny"}</button>
    </div>}
    {status&&<small className="card-status" role="status">{status==="allowed"?(zh?"已允许":"Allowed"):status==="denied"?(zh?"已拒绝":"Denied"):(zh?"已超时失效，请重新发起。":"Expired. Please request again.")}</small>}
  </section>;
}
