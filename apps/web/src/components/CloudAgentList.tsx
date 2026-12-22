import {useState, type ReactNode} from "react";
import {Check, ChevronRight, CircleHelp} from "lucide-react";
import {cloudText} from "../api/cloudAgents";
import type {Lang} from "../preferences";
import {Modal, Section, Toggle} from "./ui";
import "./cloud-agent-list.css";

export type CloudAgentRow = {id:string; name:string; mark:ReactNode; model:string; effort?:string; enabled:boolean};
type Props = {
  lang:Lang;
  rows?:CloudAgentRow[];
  defaultId?:string;
  failed:boolean;
  busy:boolean;
  retry:()=>void;
  edit:(id:string)=>void;
  apply:(enabled:string[], defaultId?:string)=>void;
};

export function CloudAgentList({lang,rows,defaultId,failed,busy,retry,edit,apply}:Props){
  const t=cloudText(lang);
  const [help,showHelp]=useState(false);
  const [confirmation,confirm]=useState<{base:string; replacement?:string}>();
  const enabled=rows?.filter(row=>row.enabled)??[];
  const ids=enabled.map(row=>row.id);
  const current=enabled.find(row=>row.id===defaultId);
  const others=enabled.filter(row=>row!==current);
  const base=JSON.stringify([failed,defaultId,rows?.map(({id,name,enabled})=>[id,name,enabled])]);
  if(confirmation&&confirmation.base!==base)confirm(undefined);
  const locked=busy||failed;
  const close=t("关闭","Close");
  const last=!others.length;
  const replacement=others.length===1?others[0]:others.find(row=>row.id===confirmation?.replacement);
  function toggle(row:CloudAgentRow){
    if(!row.enabled)apply([...ids,row.id],ids.length?defaultId:row.id);
    else if(row===current)confirm({base});
    else apply(ids.filter(id=>id!==row.id),defaultId);
  }
  return <Section title={t("智能体","Agents")} action={
    <button className="icon-button agent-help" aria-label={t("了解云电脑智能体","About cloud agents")} onClick={()=>showHelp(true)}>
      <CircleHelp size={16}/>
    </button>
  }>
    {help&&<Modal title={t("云电脑智能体","Cloud computer agents")} closeLabel={close} close={()=>showHelp(false)}>
      <p>{t("这里列出系统提供的全部智能体。你可以启用或停用它们，也可以点名称调整各自的执行模型。",
        "All agents provided by the system are listed here. Turn them on or off, or select a name to change its execution model.")}</p>
      <p>{t("没有指定智能体时，新任务使用默认项。此处设置只影响云电脑执行，不改变派派的对话模型。",
        "New tasks use the default agent unless you specify another. These settings only affect cloud computer tasks. Pai’s chat model stays the same.")}</p>
    </Modal>}
    {failed?<button className="secondary" disabled={busy} onClick={retry}>{t("加载失败，重试","Could not load agents. Retry")}</button>:
      <div role="status" className="muted">{!rows?t("加载中…","Loading…"):busy?t("更新中…","Updating…"):
        !rows.length?t("暂无可用智能体","No agents available"):!ids.length?t("启用一个智能体后，派派就能在云电脑上执行任务。","Enable an agent to run tasks on the cloud computer."):""}</div>}
    <div className="cloud-agents">
      {rows?.map(row=><div key={row.id} className="cloud-agent">
        <button className="cloud-agent-edit" disabled={locked} onClick={()=>edit(row.id)}>
          {row.mark}
          <span>
            <strong><bdi>{row.name}</bdi>{current===row&&<small>{t("默认","Default")}</small>}</strong>
            <span title={row.model}><bdi>{row.model}</bdi>{row.effort&&<span>· {row.effort}</span>}<ChevronRight size={14}/></span>
          </span>
        </button>
        {row.enabled&&row!==current&&<button className="cloud-agent-default" disabled={locked}
          aria-label={t("设为默认","Set as default")+" "+row.name} onClick={()=>apply(ids,row.id)}>{t("设为默认","Set as default")}</button>}
        <Toggle label={row.name} checked={row.enabled} disabled={locked} onChange={()=>toggle(row)}/>
      </div>)}
    </div>
    {confirmation&&confirmation.base===base&&current&&<Modal closeLabel={close} close={()=>confirm(undefined)}
      title={last?t("停用最后一个智能体？","Disable the last agent?"):t("停用 "+current.name+"？","Disable "+current.name+"?")}
      className="cloud-agent-confirm" footer={<>
        <button className="secondary ghost" onClick={()=>confirm(undefined)}>{t("取消","Cancel")}</button>
        <button className="primary" disabled={locked||!last&&!replacement} onClick={()=>{
          confirm(undefined);
          apply(others.map(row=>row.id),replacement?.id);
        }}>{last?t("停用","Disable"):t("切换并停用","Switch and disable")}</button>
      </>}>
      {last?t("停用后，云电脑将无法执行新任务。你可以随时重新启用智能体。","Your cloud computer won’t be able to run new tasks. You can enable an agent at any time."):
        others.length===1?t("将由 "+others[0].name+" 作为默认智能体，执行新的云电脑任务。",others[0].name+" will be the default for new cloud computer tasks."):
        <>{t("请选择新的默认智能体。","Choose a new default agent.")}
          {others.map(row=><button key={row.id} disabled={locked} aria-pressed={replacement===row} onClick={()=>confirm({base,replacement:row.id})}>
            {row.mark}<bdi>{row.name}</bdi>{replacement===row&&<Check size={17}/>}
          </button>)}
        </>}
    </Modal>}
  </Section>;
}
