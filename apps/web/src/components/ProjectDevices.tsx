import { useState } from "react";
import { Monitor, Pencil, Plus } from "lucide-react";
import type { Project, Workspace } from "../api/models";
import { nodeDisplayName, nodeNameForId } from "../api/nodeNames";
import { Modal, Field } from "./ui";
import { DialogActions } from "./overlays";
import type { Mutate } from "./BotView";

export function ProjectDevices({project,state,lang,mutate}:{project:Project;state:Workspace;lang:"zh"|"en";mutate:Mutate}){
  const zh=lang==="zh",relations=project.node_relations||[];
  const available=state.nodes.filter(n=>(n.owned===true||(n.type==="device"&&n.owned===undefined))&&!n.ephemeral&&!relations.some(r=>r.node_id===n.node_id));
  const [editing,setEditing]=useState(false),[nodeId,setNodeId]=useState(""),[value,setValue]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
  const start=(id:string,description:string)=>{setNodeId(id);setValue(description);setError("");setEditing(true);};
  const existing=relations.some(r=>r.node_id===nodeId);
  const valid=[...value].length<=200&&!/[\p{Cc}\p{Zl}\p{Zp}]/u.test(value);
  const submit=async()=>{
    if(busy||!nodeId||!valid)return;setBusy(true);setError("");
    try{if(await mutate({type:"project.node.relation",project_id:project.project_id,node_id:nodeId,relation_description:value.trim()},setError))setEditing(false);}finally{setBusy(false);}
  };
  return <section className="project-section"><header><h3>{zh?"设备":"Devices"}</h3>{available.length>0&&<button className="secondary" onClick={()=>start(available[0].node_id,"")}><Plus size={14}/>{zh?"添加用途":"Add purpose"}</button>}</header>
    {relations.map(r=><div className="project-device-row" key={r.node_id}><span className="project-device-icon"><Monitor size={19}/></span><div><strong>{nodeNameForId(state.nodes,r.node_id,r.node_name,lang)}</strong>{r.relation_description&&<small className="member-relation-description">{r.relation_description}</small>}</div>
      <button className="icon-button" aria-label={(zh?"编辑用途":"Edit purpose")+" · "+nodeNameForId(state.nodes,r.node_id,r.node_name,lang)} onClick={()=>start(r.node_id,r.relation_description)}><Pencil size={15}/></button></div>)}
    {!relations.length&&<span className="section-empty">{zh?"暂无设备用途备注":"No device purposes"}</span>}
    {editing&&<Modal title={existing?zh?"编辑设备用途":"Edit device purpose":zh?"添加设备用途":"Add device purpose"} closeLabel={zh?"关闭":"Close"} close={()=>setEditing(false)} dismissible={!busy} onSubmit={e=>{e.preventDefault();void submit();}}>
      <Field label={zh?"设备":"Device"}>{existing?<strong>{nodeNameForId(state.nodes,nodeId,relations.find(r=>r.node_id===nodeId)?.node_name||"",lang)}</strong>:<select value={nodeId} onChange={e=>setNodeId(e.target.value)}>{available.map(n=><option key={n.node_id} value={n.node_id}>{nodeDisplayName(n,lang)}</option>)}</select>}</Field>
      <Field label={zh?"用途备注":"Purpose"}><input value={value} onChange={e=>setValue(e.target.value)} placeholder={zh?"一句话描述用途":"Describe its purpose"} aria-label={zh?"用途备注":"Purpose"}/></Field>
      {!valid&&<small className="task-inline-error" role="alert">{zh?"用途备注限 200 字，且只能填写一行。":"Use one line, up to 200 characters."}</small>}
      {error&&<small className="task-inline-error" role="alert">{error}</small>}
      <DialogActions><button type="button" className="secondary" disabled={busy} onClick={()=>setEditing(false)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||!nodeId||!valid}>{zh?"保存":"Save"}</button></DialogActions>
    </Modal>}
  </section>;
}
