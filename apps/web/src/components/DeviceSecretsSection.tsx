import { Plus } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api } from "../api";
import type { Node } from "../api/models";
import { SecretError, variableName, type NodeSecrets, type SecretInfo } from "../api/nodeSecrets";
import type { Lang } from "../preferences";
import { hostDeviceName, useHostBaseline, useHostDevices } from "./HostDevices";
import { DialogActions, Modal } from "./overlays";
import { Field } from "./ui";
import { useToast } from "./Toast";
import "./device-secrets.css";

type Props = {node:Node; lang:Lang; offline?:boolean; userId?:string};
type View = SecretInfo[] | "loading" | SecretError["reason"];
type Action = {kind:"add"} | {kind:"update"|"delete"; row:SecretInfo};
const failure = (error:unknown) => error instanceof SecretError ? error.reason : "failed";

export function DeviceSecretsSection({node,lang,offline,userId}:Props) {
  const id = node.node_id;
  const baseline = useHostBaseline()?.nodes.find(n=>n.node_id===id);
  const confirmed = useHostDevices()?.nodes.find(n=>n.node_id===id);
  const client = api.nodeSecrets;
  if (!client) return null;
  const available = userId && node.owned && !node.ephemeral && baseline?.owned && !baseline.ephemeral &&
    baseline.device_type===node.device_type;
  const status = offline ? "offline" : !available ? "denied" : !baseline.online || !node.online ? "offline" : "loading";
  return <Secrets key={JSON.stringify([userId,api.hosts?.session,id,node.created_at,status])}
    client={client} initial={status} node={node} lang={lang} live={!!confirmed && confirmed===baseline && status==="loading"}/>;
}

function Secrets({node,lang,initial,client,live}:Props & {initial:View; client:NodeSecrets; live:boolean}) {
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

  function close() {
    setAction(undefined);
    if (active.current) {
      active.current.abort();
      active.current=null;
      setSubmission(previous=>previous==="busy" ? "uncertain" : previous);
    }
  }
  useLayoutEffect(()=>{
    const sync = api.hosts;
    // Invalidate synchronously, including while the transport is awaiting authentication.
    const stop = sync?.observe(()=>{
      if (!sync.confirmed && sync.snapshot && !active.current) return;
      const host = sync.confirmed?.nodes.find(n=>n.node_id===id);
      if (!host?.owned || !host.online || host.ephemeral) close();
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
    let uncertain = false;
    try {
      let next = rows;
      if (action.kind==="delete") {
        await client.remove(id,name,signal);
        next=rows.filter(row=>row.name!==name);
      } else {
        if (!input?.value.trim()) return;
        if (action.kind==="add") {
          next=await client.list(id,signal);
          if (signal.aborted) return;
          if (next.some(row=>row.name===name)) {
            setView(next);
            show(t("变量已存在，请选择更新。","Variable already exists. Choose Update."),{tone:"error"});
            return;
          }
        }
        const request=client.put(id,name,input.value,description,signal);
        input.value="";
        const saved=await request;
        next=action.kind==="add" ? [...next,saved] : rows.map(row=>row.name===name ? saved : row);
      }
      if (signal.aborted) return;
      setView(next);
      show(action.kind==="delete" ? t("密钥已删除","Secret deleted") : t("密钥已保存","Secret saved"),{tone:"success"});
    } catch (error) {
      if (signal.aborted) return;
      const reason = failure(error);
      if (reason!=="failed") setView(reason);
      else uncertain=true;
    } finally {
      if (!signal.aborted) {
        active.current=null;
        setAction(undefined);
        setSubmission(uncertain ? "uncertain" : undefined);
      }
    }
  }

  return <section className="section device-secrets">
    <div className="section-heading">
      <h3>{t("密钥（环境变量）","Secrets (environment variables)")}</h3>
      {rows && <button type="button" className="icon-button" aria-label={t("添加密钥","Add secret")}
        disabled={!enabled} onClick={()=>setAction({kind:"add"})}><Plus size={17}/></button>}
    </div>
    {!rows?.length && <p className="section-empty" role="status">
      {view==="offline" ? t("设备离线，暂无法查看或修改本机密钥","Device offline. You can’t view or change secrets on this device right now.")
       : view==="denied" ? t("无权管理这台电脑的密钥","You don’t have permission to manage secrets on this device.")
       : view==="failed" ? t("无法加载密钥，请重新打开设备详情。","Couldn’t load secrets. Reopen device details to try again.")
       : view==="loading" ? t("正在加载密钥…","Loading secrets…") : t("暂无密钥","No secrets yet")}
    </p>}
    {rows?.map(row=><div key={row.name} className="device-secret-row" role="group" aria-label={row.name}>
      <div>
        <strong>{row.name}</strong>
        {row.description && <span>{row.description}</span>}
        <time dateTime={row.updated_at}>{t("更新于 ","Updated ")}{new Date(row.updated_at).toLocaleString(lang==="zh"?"zh-CN":"en",{dateStyle:"medium",timeStyle:"short"})}</time>
      </div>
      <button disabled={!enabled} onClick={()=>setAction({kind:"update",row})}>{t("更新","Update")}</button>
      <button disabled={!enabled} className="danger-text" onClick={()=>setAction({kind:"delete",row})}>{t("删除","Delete")}</button>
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
  const duplicate = add && rows.some(row=>row.name===name);
  const valid = variableName.test(name) && !duplicate && (remove || filled);
  return <Modal className="device-secret-dialog" close={close} closeLabel={t("关闭","Close")}
    title={add ? t("添加密钥","Add secret") : remove ? t("删除密钥","Delete secret") : t("更新密钥","Update secret")}>
    <p>{remove ? t(`确认从「${computer}」删除 ${name}？此操作无法撤销。`,`Delete ${name} from “${computer}”? This can’t be undone.`)
      : <>{t("电脑","Computer")} · <strong>{computer}</strong></>}</p>
    {!remove && <>
      {add ? <Field label={t("变量名","Variable name")}>
        <input placeholder="MY_API_KEY" autoComplete="off" spellCheck={false} autoCapitalize="characters"
          disabled={!enabled} value={name} onChange={e=>setName(e.currentTarget.value)}/>
        {duplicate ? <small role="alert">{t("变量已存在，请选择更新。","Variable already exists. Choose Update.")}</small>
          : <small>{t("仅限大写字母、数字和下划线，不能以数字开头。","Use uppercase letters, numbers and underscores. Don’t start with a number.")}</small>}
      </Field> : <p>{t("变量名","Variable name")} · <strong>{name}</strong></p>}
      <Field label={add ? t("密钥值","Value") : t("新密钥值","New value")}>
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
