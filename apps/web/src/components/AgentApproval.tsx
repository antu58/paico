import { useEffect, useState, useRef } from "react";
import type { Message, Workspace } from "../api/models";
import type { Mutate } from "./BotView";

export function AgentApproval({message,sessionId,state,lang,mutate,notificationsReady}:{
  notificationsReady:boolean;
  message:Message; sessionId:string; state:Workspace; lang:"zh"|"en"; mutate:Mutate;
}) {
  const zh=lang==="zh";
  const {task_id,activity_id,approval_id,description,engine_name,operation,target,action_label,action_label_en,expires_at}=message.question_card!;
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
  const ready=useRef(notificationsReady);
  useEffect(()=>{if(notificationsReady)ready.current=true;},[notificationsReady]);
  const disabled=busy||(!ready.current&&!notificationsReady)||Boolean(state.offline||!sessionId||status||!task_id||!approval_id||activity_id!==message.message_id);
  const submit=async(decision:"allow"|"deny")=>{
    if(disabled||!notificationsReady||!task_id||!activity_id||!approval_id||Date.now()>=deadline)return;
    setBusy(true);
    try{await mutate({type:"approval.answer",session_id:sessionId,task_id,activity_id,approval_id,decision})}
    finally{setBusy(false)}
  };
  const actions:Record<string,string>=zh
    ?{command:"执行命令",file:"修改文件",permissions:"扩大访问权限",tool:"调用外部工具"}
    :{command:"Run a command",file:"Change files",permissions:"Expand access",tool:"Call a tool"};
  const targets:Record<string,string>=zh
    ?{workspace:"当前工作区",network:"网络资源",external:"外部服务",skiff:"派派协作工具"}
    :{workspace:"Current workspace",network:"Network",external:"External service",skiff:"PaiCo"};
  const action=actions[operation??""],scope=targets[target??""];
  const operationLabel=target==="skiff"&&operation==="tool"?(zh?action_label:action_label_en):undefined;
  const summary=operationLabel?[engine_name,operationLabel].filter(Boolean).join(" · "):
    action&&scope?[engine_name,action,scope].filter(Boolean).join(" · "):description;
  const title=zh?"权限申请":"Permission request";
  return <section className="question-card worker-decision-card agent-approval" aria-label={title} data-task-id={task_id} data-activity-id={activity_id}>
    <h3>{title}{task&&<code className="task-code" title={task.title}>{task.code}</code>}</h3>
    <p>{summary}</p>
    {(!status||status==="expired")&&<div className="worker-decision-actions">
      <button className="primary" disabled={disabled} onClick={()=>void submit("allow")}>{zh?"允许":"Allow"}</button>
      <button className="secondary ghost" disabled={disabled} onClick={()=>void submit("deny")}>{zh?"拒绝":"Deny"}</button>
    </div>}
    {status&&<small className="card-status" role="status">{status==="allowed"?(zh?"已允许":"Allowed"):status==="denied"?(zh?"已拒绝":"Denied"):(zh?"已超时失效，请重新发起。":"Expired. Please request again.")}</small>}
  </section>;
}
