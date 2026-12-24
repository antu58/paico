import { DeviceSectionHelp } from "./AgentHelp";
import { Plus } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api } from "../api";
import type { Node } from "../api/models";
import { SecretError, variableName, type NodeSecrets, type SecretInfo } from "../api/nodeSecrets";
import type { Lang } from "../preferences";
import { hostDeviceName, useHostValue } from "./HostDevices";
import { DialogActions, Modal } from "./overlays";
import { Field } from "./ui";
import { useToast } from "./Toast";
import "./device-secrets.css";

type Props = {node:Node; lang:Lang; offline?:boolean; userId?:string};
type View = SecretInfo[] | "loading" | SecretError["reason"];
type Action = {kind:"add"; conflict?:string} | {kind:"update"|"delete"; row:SecretInfo};
const failure = (error:unknown) => error instanceof SecretError ? error.reason : "failed";

export function DeviceSecretsSection({node,lang,offline,userId}:Props) {
  const id = node.node_id;
  const baseline = useHostValue((_,s)=>s?.nodes.find(n=>n.node_id===id));
  const confirmed = useHostValue(s=>s?.nodes.find(n=>n.node_id===id));
  const client = api.nodeSecrets;
  if (!client || !baseline) return null;
  const available = !!userId && !!node.owned && !node.ephemeral && baseline.owned && !baseline.ephemeral &&
    baseline.device_type===node.device_type;
  if (available && (!baseline.online || !node.online)) return null;
  const status = available ? "loading" : "denied";
  return <Secrets key={JSON.stringify([userId,api.hosts?.session,id,node.created_at,status])}
    client={client} initial={status} node={node} lang={lang} offline={offline} live={!offline && confirmed===baseline && available}/>;
}

function Secrets({node,lang,initial,client,live,offline}:Props & {initial:View; client:NodeSecrets; live:boolean}) {
  const t = (zh:string,en:string)=>lang==="zh" ? zh : en;
  const id = node.node_id;
  const [view,setView] = useState<View>(initial);
  const [action,setAction] = useState<Action>();
  const [submission,setSubmission] = useState<"busy"|"uncertain">();
  const busy = submission==="busy";
  const active = useRef<AbortController | null>(null);
  const {show} = useToast();
  const rows = Array.isArray(view) ? view : undefined;
  const enabled = live && !!rows && !busy;
  // A progress refresh blocks new actions without flashing the idle toolbar.
  const disabled = busy || (!live && (!!action || !api.hosts?.live));

  function close() {
    setAction(undefined);
    if (active.current) {
      active.current.abort();
      active.current=null;
      setSubmission(previous=>previous==="busy" ? "uncertain" : previous);
    }
  }
  useLayoutEffect(()=>{
    if (!offline) return;
    close();
    setView(previous=>Array.isArray(previous) ? "loading" : previous);
  },[offline]);
  useLayoutEffect(()=>{
    const sync = api.hosts;
    // Invalidate synchronously, including while the transport is awaiting authentication.
    const stop = sync?.observe(()=>{
      const host = sync.confirmed?.nodes.find(n=>n.node_id===id);
      if (!host && !sync.deviceIssue && sync.snapshot?.nodes.some(n=>n.node_id===id) && !active.current) return;
      if (!host?.owned || !host.online || host.ephemeral ||
          host.device_type==="cloud" && !sync.confirmed?.onboarding.extensions.node_detail) close();
    });
    return ()=>{
      stop?.();
      active.current?.abort();
    };
  },[id]);

  useEffect(()=>{
    if (!live || view!=="loading") return;
    const control = new AbortController();
    active.current=control;
    const finish = (next:View)=>{
      if (control.signal.aborted) return;
      active.current=null;
      setView(next);
    };
    void client.list(id,control.signal).then(finish,error=>finish(failure(error)));
    return ()=>control.abort();
  },[client,id,live,view]);

  async function submit(name:string,description:string,input:HTMLInputElement|null) {
    if (!enabled || !action || !rows || active.current) return;
    const control = active.current = new AbortController();
    const {signal} = control;
    setSubmission("busy");
    let uncertain = false, duplicate = false;
    try {
      let next = rows;
      if (action.kind==="delete") {
        await client.remove(id,name,signal);
        next=rows.filter(row=>row.name!==name);
      } else {
        if (!input?.value.trim()) return;
        const request=client.put(id,name,input.value,description,signal,action.kind==="add");
        if (action.kind==="update") input.value="";
        const saved=await request;
        next=action.kind==="add" ? [...next,saved] : rows.map(row=>row.name===name ? saved : row);
      }
      if (signal.aborted) return;
      setView(next);
      show(action.kind==="delete" ? t("环境变量已删除","Environment variable deleted") : t("环境变量已保存","Environment variable saved"),{tone:"success"});
    } catch (error) {
      if (signal.aborted) return;
      const reason = failure(error);
      if (reason==="duplicate") duplicate=true;
      else if (reason!=="failed") setView(reason);
      else uncertain=true;
    } finally {
      if (!signal.aborted) {
        active.current=null;
        setAction(duplicate ? {kind:"add",conflict:name} : undefined);
        setSubmission(uncertain ? "uncertain" : undefined);
      }
    }
  }

  if (!live && (view==="loading" || rows && offline)) return null;
  return <section className="section device-secrets" inert={!live && !!rows && !action}
    hidden={rows?.length===0 && !!api.hosts?.deviceIssue}>
    <div className="section-heading">
      <h3>{t("环境变量","Environment Variables")}</h3>
      <DeviceSectionHelp lang={lang} label={t("环境变量使用说明","About environment variables")}
        title={t("环境变量如何保护？","How are environment variables protected?")}>
        <p>{node.device_type==="cloud"
          ? t("可添加 API Key、令牌等。值在这台设备上加密保存，执行任务时安全注入。", "Add API keys or tokens. Values are encrypted on this device and injected securely when tasks run.")
          : t("可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。", "Add API keys or tokens. Values are encrypted on this device, injected securely when tasks run, and never stored in the cloud.")}</p>
      </DeviceSectionHelp>
      {rows && <button type="button" className="icon-button node-add-agent" aria-label={t("添加环境变量","Add environment variable")}
        disabled={disabled} onClick={()=>live && setAction({kind:"add"})}><Plus size={15}/></button>}
    </div>
    {!rows?.length && <p className="section-empty" role="status">
      {view==="offline" ? t("设备离线，暂无法查看或修改本机环境变量","Device offline. You can’t view or change environment variables on this device right now.")
       : view==="denied" ? t("无权管理这台电脑的环境变量","You don’t have permission to manage environment variables on this device.")
       : view==="failed" ? t("无法加载环境变量，请重新打开设备详情。","Couldn’t load environment variables. Reopen device details to try again.")
       : view==="loading" ? t("正在加载环境变量…","Loading environment variables…") : t("暂无环境变量","No environment variables yet")}
    </p>}
    {rows?.map(row=><div key={row.name} className="device-secret-row" role="group" aria-label={row.name}>
      <div>
        <strong>{row.name}</strong>
        {row.description && <span>{row.description}</span>}
        <time dateTime={row.updated_at}>{t("更新于 ","Updated ")}{new Date(row.updated_at).toLocaleString(lang==="zh"?"zh-CN":"en",{dateStyle:"medium",timeStyle:"short"})}</time>
      </div>
      <button disabled={disabled} onClick={()=>live && setAction({kind:"update",row})}>{t("更新","Update")}</button>
      <button disabled={disabled} className="danger-text" onClick={()=>live && setAction({kind:"delete",row})}>{t("删除","Delete")}</button>
    </div>)}
    {submission==="uncertain" && rows && <p role="alert">
      {t("操作未确认，请重新打开设备详情核对。","Change unconfirmed. Reopen device details to check.")}
    </p>}
    {action && rows && <Editor action={action} computer={hostDeviceName(node,lang)} rows={rows}
      t={t} close={close} submit={submit} busy={busy} enabled={enabled}/>}
  </section>;
}

function Editor({action,computer,rows,t,close,submit,busy,enabled}:{
  action:Action; computer:string; rows:SecretInfo[]; t:(zh:string,en:string)=>string; close:()=>void;
  submit:(name:string,description:string,input:HTMLInputElement|null)=>void; busy:boolean; enabled:boolean;
}) {
  const add=action.kind==="add", remove=action.kind==="delete";
  const [name,setName] = useState(add ? "" : action.row.name);
  const [description,setDescription] = useState(add ? "" : action.row.description);
  const [filled,setFilled] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  useLayoutEffect(()=>{
    const field=input.current;
    const hide = ()=>{if(document.hidden) close();};
    window.addEventListener("pagehide",close);
    document.addEventListener("visibilitychange",hide);
    return ()=>{
      window.removeEventListener("pagehide",close);
      document.removeEventListener("visibilitychange",hide);
      if(field) field.value="";
    };
  },[]);
  const duplicate = add && (action.conflict===name || rows.some(row=>row.name===name));
  const valid = variableName.test(name) && !duplicate && (remove || filled);
  return <Modal className="device-secret-dialog" close={close} closeLabel={t("关闭","Close")}
    title={add ? t("添加环境变量","Add environment variable") : remove ? t("删除环境变量","Delete environment variable") : t("更新环境变量","Update environment variable")}>
    <p>{remove ? t(`确认从「${computer}」删除 ${name}？此操作无法撤销。`,`Delete ${name} from “${computer}”? This can’t be undone.`)
      : <>{t("电脑","Computer")} · <strong>{computer}</strong></>}</p>
    {!remove && <>
      {add ? <Field label={t("变量名","Variable name")}>
        <input placeholder="MY_API_KEY" autoComplete="off" spellCheck={false} autoCapitalize="characters"
          disabled={!enabled} value={name} onChange={e=>setName(e.currentTarget.value)}/>
        {duplicate ? <small role="alert">{t("该变量名已存在","This variable name already exists.")}</small>
          : <small>{t("仅限大写字母、数字和下划线，不能以数字开头。","Use uppercase letters, numbers and underscores. Don’t start with a number.")}</small>}
      </Field> : <p>{t("变量名","Variable name")} · <strong>{name}</strong></p>}
      <Field label={add ? t("变量值","Value") : t("新变量值","New value")}>
        <input ref={input} type="password" autoComplete="off" spellCheck={false} autoCapitalize="none" autoCorrect="off"
          disabled={!enabled} onChange={e=>setFilled(!!e.currentTarget.value.trim())}/>
      </Field>
      <Field label={t("说明（可选）","Description (optional)")}>
        <input disabled={!enabled} autoComplete="off" value={description} onChange={e=>setDescription(e.currentTarget.value)}/>
      </Field>
    </>}
    <DialogActions>
      <button className="secondary ghost" onClick={close}>{t("取消","Cancel")}</button>
      <button className={remove ? "danger" : "primary"} disabled={!enabled || !valid}
        onClick={()=>submit(name,description,input.current)}>{busy ? t("提交中…","Submitting…")
        : add ? t("确认添加","Confirm addition") : remove ? t("确认删除","Confirm deletion") : t("确认更新","Confirm update")}</button>
    </DialogActions>
  </Modal>;
}
