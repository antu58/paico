import { useEffect, useRef, useState } from "react";
import { ChevronRight, KeyRound, Plus, Trash2 } from "lucide-react";
import type { SecretClient, SecretMetadata } from "../api/secrets";
import type { Bot } from "../api/models";
import { Modal } from "./overlays";
import { useToast } from "./Toast";
import "./secrets.css";

type Props = {client: SecretClient; lang:"zh"|"en"; bots:Pick<Bot,"bot_id"|"name"|"deleting_at">[]; close:()=>void};
const stamp = (date:string,lang:Props["lang"]) => new Date(date).toLocaleString(lang==="zh"?"zh-CN":"en", {dateStyle:"medium",timeStyle:"short"});

export function SecretsDialog({client,lang,bots,close}:Props) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [rows,setRows]=useState<SecretMetadata[]>();
  const [error,setError]=useState(false);
  const [editing,edit]=useState<SecretMetadata | null>();
  const revision=useRef(0);
  const load=async()=>{
    const n=++revision.current;
    setError(false);
    try {const list=await client.list();if(n===revision.current)setRows(list);}
    catch {if(n===revision.current)setError(true);}
  };
  useEffect(()=>{
    void load();
    const refresh=()=>void load();
    window.addEventListener("focus",refresh);
    return ()=>{revision.current++;window.removeEventListener("focus",refresh);};
  },[client]);
  const create=t("新建密钥","New secret");
  if(editing!==undefined) return <SecretEditor client={client} lang={lang} bots={bots} row={editing}
    close={()=>{edit(undefined);void load();}}/>;
  return <Modal className="vault-dialog" title={t("密钥管理","Secrets")} close={close} closeLabel={t("关闭","Close")}
    footer={<button className="primary" onClick={()=>edit(null)}><Plus size={16}/>{create}</button>}>
    {error && <div className="vault-empty" role="alert">{t("无法加载密钥","Unable to load secrets")}
      <button className="secondary" onClick={()=>void load()}>{t("重试","Retry")}</button></div>}
    {!error && !rows?.length && <div className="vault-empty" role="status"><KeyRound size={24}/>
      {rows?t("暂无密钥","No secrets yet"):t("加载中…","Loading…")}</div>}
    {rows?.map(row=><button key={row.id} className="vault-row" onClick={()=>edit(row)}>
      <span>
        <strong>{row.name}</strong>
        <small><code>{row.handle}</code> · {row.kind==="file"?t("文件","File"):t("环境变量","Environment variable")}</small>
        {row.description && <span>{row.description}</span>}
        <small>{t(`已授权 ${row.authorized_bot_ids.length} 个派派`,row.authorized_bot_ids.length===1?"1 authorized Pai":`${row.authorized_bot_ids.length} authorized Pais`)} · {row.last_used_at?t("最近使用 ","Last used ")+stamp(row.last_used_at,lang):t("未使用","Never used")}</small>
      </span>
      <small className={row.enabled?"vault-enabled":""}>{row.enabled?t("已启用","Enabled"):t("已停用","Disabled")}</small>
      <ChevronRight size={16}/>
    </button>)}
  </Modal>;
}

function SecretEditor({client,lang,bots,close,row}: Props & {row:SecretMetadata|null}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const {show}=useToast();
  const [name,setName]=useState(row?.name??"");
  const [description,setDescription]=useState(row?.description??"");
  const [kind,setKind]=useState(row?.kind??"env");
  const [handle,setHandle]=useState(row?.handle??"");
  const [env,setEnv]=useState(row?.env_var_name??"");
  const [file,setFile]=useState(row?.file_name??"");
  const [enabled,setEnabled]=useState(row?.enabled??true);
  const [grants,setGrants]=useState(row?.authorized_bot_ids??[]);
  const [confirm,setConfirm]=useState<"disable"|"delete">();
  const [busy,setBusy]=useState(false);
  const password=useRef<HTMLInputElement>(null);
  const multiline=useRef("");
  const [error,setError]=useState("");
  const save=async(remove=false)=>{
    if(busy)return;
    const value=multiline.current||password.current?.value||"";
    if(!remove && (!row||value) && (new TextEncoder().encode(value.trim()).length<6 || new TextEncoder().encode(value).length>32768)){
      setError(t("密钥值应为 6 至 32768 字节。","Enter a value of 6 to 32,768 bytes."));return;
    }
    if(!remove && row?.enabled && !enabled && !confirm){setConfirm("disable");return;}
    const fields={name:name.trim(),description:description.trim(),enabled,authorized_bot_ids:grants};
    setBusy(true);setConfirm(undefined);setError("");
    try {
      if(row && remove) await client.remove(row.id);
      else if(row) await client.update(row.id,{...fields,if_updated_at:row.updated_at,...(value?{value}:{})});
      else await client.create({...fields,handle,kind,env_var_name:env,file_name:kind==="file"?file:"",value});
      show(remove?t("密钥已删除","Secret deleted"):t("密钥已保存","Secret saved"),{tone:"success"});
      close();
    } catch(e) {
      const conflict=(e as {status?:number}).status===409;
      setError(conflict?(row?t("密钥已变更，请重新打开。","This secret changed. Reopen it."):t("代号已被使用","Handle already in use")):
        t("操作失败，请检查输入后重试。","Check the fields and try again."));
    } finally {setBusy(false);}
  };
  const cancel=t("取消","Cancel");
  const remove=confirm==="delete";
  const envLabel=kind==="env"?t("环境变量名","Environment variable"):t("文件路径变量","File path variable");
  return <>
    <Modal title={row?t("编辑密钥","Edit secret"):t("新建密钥","New secret")} className="vault-dialog"
      close={close} closeLabel={t("关闭","Close")} dismissible={!busy}
      onSubmit={event=>{event.preventDefault();void save();}} footer={<>
        {row && <button type="button" className="vault-delete" disabled={busy} onClick={()=>setConfirm("delete")}><Trash2 size={15}/>{t("删除","Delete")}</button>}
        <button type="button" className="secondary ghost" disabled={busy} onClick={close}>{cancel}</button>
        <button className="primary" type="submit" disabled={busy||!name.trim()}>{busy?t("保存中…","Saving…"):t("保存","Save")}</button>
      </>}>
      <fieldset className="vault-form" disabled={busy}>
        <label className="field"><span>{t("名称","Name")}</span><input required maxLength={100} value={name} onChange={e=>setName(e.target.value)}/></label>
        <label className="field"><span>{t("代号","Handle")}</span><input required disabled={!!row} maxLength={64} value={handle} pattern="[A-Za-z0-9][A-Za-z0-9_.\-]*" placeholder="release-key" onChange={e=>setHandle(e.target.value)}/></label>
        <label className="field"><span>{t("类型","Type")}</span><select disabled={!!row} value={kind} onChange={e=>setKind(e.target.value==="file"?"file":"env")}>
          <option value="env">{t("环境变量","Environment variable")}</option><option value="file">{t("文件","File")}</option></select></label>
        {kind==="file" && <label className="field"><span>{t("文件名","File name")}</span><input disabled={!!row} required maxLength={127} value={file} placeholder="release.pem" onChange={e=>setFile(e.target.value)}/></label>}
        <label className={kind==="file"?"field vault-wide":"field"}><span>{envLabel}</span><input required maxLength={96} pattern="[A-Za-z_][A-Za-z0-9_]*" disabled={!!row} value={env} placeholder={kind==="file"?"RELEASE_FILE":"RELEASE_KEY"} onChange={e=>setEnv(e.target.value)}/></label>
        <label className="field vault-wide"><span>{row?t("轮换密钥","Rotate secret"):t("密钥值","Secret value")}</span>
          <input type="password" ref={password} autoComplete="new-password" required={!row} onInput={()=>{multiline.current="";}}
            placeholder={row?t("留空不更改","Leave blank to keep current value"):""}
            onPaste={e=>{
              const raw=e.clipboardData.getData("text");
              if(/[\n\r]/.test(raw)){e.preventDefault();multiline.current=raw;e.currentTarget.value="••••••••";}
            }}/></label>
        <label className="field vault-wide"><span>{t("用途","Purpose")}</span><input maxLength={500} value={description} onChange={e=>setDescription(e.target.value)}/></label>
        <label className="vault-option vault-wide">{t("启用","Enabled")}<input type="checkbox" checked={enabled} onChange={e=>setEnabled(e.target.checked)}/></label>
        <strong className="vault-wide">{t("授权派派","Authorized Pais")}</strong>
        {bots.filter(b=>!b.deleting_at).map(b=><label className="vault-option" key={b.bot_id}>{b.name}
          <input type="checkbox" checked={grants.includes(b.bot_id)} onChange={e=>setGrants(e.target.checked?[...grants,b.bot_id]:grants.filter(id=>id!==b.bot_id))}/></label>)}
        {error && <div className="vault-wide" role="alert">{error}</div>}
      </fieldset>
    </Modal>
    {confirm && <Modal title={remove?t("删除密钥？","Delete secret?"):t("停用密钥？","Disable secret?")}
      close={()=>setConfirm(undefined)} closeLabel={t("关闭","Close")} footer={<>
        <button className="secondary ghost" onClick={()=>setConfirm(undefined)}>{cancel}</button>
        <button className="danger" onClick={()=>void save(remove)}>{remove?t("确认删除","Delete secret"):t("确认停用","Disable secret")}</button></>}>
      <p>{remove?t(`“${row?.name}”及其授权将永久删除。`,`“${row?.name}” and its grants will be permanently deleted.`):
        t(`新任务将无法使用“${row?.name}”。`,`New tasks will no longer use “${row?.name}”.`)}</p>
    </Modal>}
  </>;
}
