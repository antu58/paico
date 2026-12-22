import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { accountName, customKey, keyBrands, loginSlot, type CloudAccount, type CloudCatalog, type CloudAgentsApi, type CloudLoginSession, type CloudModel, type DirectoryInput, type KeyInput, type LoginMethod } from "../api/cloudAgents";
import { DefaultModels, ProviderMark, providerName, useCatalog } from "../components/CloudModels";
import { ServiceMark } from "../components/ServiceMark";
import { CloudLogin, cloudError, cloudText } from "../components/CloudLogin";
import { AgentQuotaLine } from "../components/NodeTelemetry";
import { Field, Modal } from "../components/ui";
import { currentLanguage, type Lang } from "../preferences";
import { ADMIN_PROVIDERS, type AccountClient, type PanelProps, t } from "./api";
import { Button, ConfirmDialog, PaginatedList, Refresh, ResponsiveTable, Status, Switch } from "./ui";
import "../components/cloud-models.css";

function providers(client: AccountClient) {
  const request = <T,>(path: string, method = "GET", input?: object, signal?: AbortSignal) =>
    client.request<T>(ADMIN_PROVIDERS + path, {method, body: JSON.stringify(input), signal:
      signal ? AbortSignal.any([signal,AbortSignal.timeout(35000)]) : AbortSignal.timeout(35000)});
  const session = (id:string) => "/login/"+encodeURIComponent(id);
  const item = (id:string) => "/"+encodeURIComponent(id);
  return {
    listCloudAgents: (signal?:AbortSignal) => request<CloudCatalog>("", "GET", undefined, signal),
    cloudModels: (id:string,signal?:AbortSignal,refresh=false) => request<{id:string;models:CloudModel[]}>("?account_id="+encodeURIComponent(id)+(refresh?"&refresh=1":""),"GET",undefined,signal),
    updateCloudPreferences: (input:Parameters<CloudAgentsApi["updateCloudPreferences"]>[0]) => request<void>("/defaults","PATCH",input),
    startCloudLogin: (id:string,method:LoginMethod) => request<CloudLoginSession>(item(id)+"/login/start","POST",{method}),
    getCloudLogin: (id:string,signal?:AbortSignal) => request<CloudLoginSession>(session(id),"GET",undefined,signal),
    submitCloudLogin: (id:string,callback:string,signal?:AbortSignal) => request<CloudLoginSession>(session(id)+"/callback","POST",{callback},signal),
    cancelCloudLogin: (id:string) => request<CloudLoginSession>(session(id)+"/cancel","POST"),
    discoverCloudModels: (input:DirectoryInput,signal:AbortSignal) => request<{models:CloudModel[]}>("/discover","POST",input,signal),
    createCloudAccount: (input:KeyInput) => request("", "POST", input),
    updateCloudAccount: (id:string,input:Partial<KeyInput>&{enabled?:boolean;revision?:string}) => request(item(id),"PATCH",input),
    test: (id:string) => request(item(id)+"/test","POST"),
    remove: (a:CloudAccount) => request(item(a.id)+"?confirm="+encodeURIComponent(a.revision!),"DELETE"),
  };
}
export type ProviderClient = ReturnType<typeof providers>;

type Dialog = {kind:"add"} | {kind:"key";account?:CloudAccount} | {kind:"login"|"remove"|"test"|"disable";account:CloudAccount};

export function SkiffCloudAgentsPanel({client,notify,onError}:PanelProps) {
  const api=useMemo(()=>providers(client),[client]);
  const lang=currentLanguage();
  const [dialog,open]=useState<Dialog>();
  const [writing,setBusy]=useState(false);
  const [revision,reload]=useState(0);
  const close=()=>open(undefined);
  const refresh=useCallback(()=>{open(undefined);reload(v=>v+1);},[]);
  const source=useCatalog(api,revision);
  const accounts=source.catalog?.accounts;
  const busy=writing||source.reading;
  const active=accounts?.filter(a=>!loginSlot(a)||a.added)??[];
  const available=accounts?.filter(a=>loginSlot(a)&&!a.added)??[];
  const headers=[t("提供商","Provider"),t("状态","Status"),t("剩余额度","Quota remaining"),t("开放","Enabled"),t("操作","Actions")];
  async function act(action:()=>Promise<unknown>,success:string) {
    setBusy(true);
    try { await action(); notify(success); refresh(); }
    catch(e){onError(cloudError(e,lang));}
    finally {setBusy(false);}
  }
  const toggle=(a:CloudAccount,enabled:boolean)=>act(()=>api.updateCloudAccount(a.id,{enabled,revision:a.revision}),enabled?t("已启用","Enabled"):t("已停用","Disabled"));
  return <>
    <h1>{t("服务提供商","Service providers")}</h1>
    <div className="ops-provider-defaults">
      <DefaultModels client={api} lang={lang} source={source} onProjection={()=>notify(t("已保存","Saved"))}/>
    </div>
    <PaginatedList items={active} label={t("接入账号","Connected accounts")} loading={busy} emptyText={t("暂无服务提供商","No service providers")}
      header={<header className="ops-heading" aria-busy={busy}>
        <h2>{t("接入账号","Connected accounts")}</h2>
        <div className="ops-actions">
          <Refresh disabled={busy} onClick={refresh}/>
          <Button disabled={busy||!available.length} onClick={()=>open({kind:"add"})} icon={<Plus/>}>{t("登录账号","Sign in")}</Button>
          <Button disabled={busy} appearance="primary" onClick={()=>open({kind:"key"})} icon={<Plus/>}>{t("添加 API Key","Add API key")}</Button>
        </div>
      </header>}>
      {rows=><ResponsiveTable headers={headers}>{rows.map(a=>{
        const name=providerName(a),oauth=loginSlot(a),ready=a.status==="ready";
        return <tr key={a.id}>
          <td data-label={headers[0]}><div className="ops-provider">
            <ProviderMark account={a}/>
            <div><bdi title={name}>{name}</bdi><small>{oauth?"OAuth":"API Key"}</small></div>
          </div></td>
          <td data-label={headers[1]}><Status active={ready}>{ready?t("已连接","Connected"):a.status==="disabled"?t("已停用","Disabled"):a.status==="reauth"?t("需重新登录","Sign in again"):t("暂不可用","Unavailable")}</Status></td>
          <td data-label={headers[2]}>{a.quota?<AgentQuotaLine agent={{enabled:true,quota:a.quota}} lang={lang}/>:"—"}</td>
          <td data-label={headers[3]}><Switch aria-label={headers[3]+" "+name} disabled={busy} checked={a.status!=="disabled"} onChange={enabled=>enabled?void toggle(a,true):open({kind:"disable",account:a})}/></td>
          <td data-label={headers[4]}><div className="ops-actions">
            <Button disabled={busy||!ready} onClick={()=>open({kind:"test",account:a})}>{t("测试","Test")}</Button>
            <Button disabled={busy} onClick={()=>open({kind:oauth?"login":"key",account:a})}>{oauth?t("重新登录","Reconnect"):t("编辑","Edit")}</Button>
            <Button appearance="quiet" icon={<Trash2/>} aria-label={t("删除 ","Delete ")+name} disabled={busy} onClick={()=>open({kind:"remove",account:a})}/>
          </div></td>
        </tr>;
      })}</ResponsiveTable>}
    </PaginatedList>
    {dialog?.kind==="add"&&<Modal className="cloud-modal" title={t("登录账号","Sign in")} close={close} closeLabel={t("关闭","Close")}>
      {available.map(a=><button className="cloud-choice" key={a.id} onClick={()=>open({kind:"login",account:a})}><ServiceMark provider={a.provider}/>{accountName(a)}</button>)}
    </Modal>}
    {dialog?.kind==="login"&&<CloudLogin client={api} lang={lang} account={dialog.account} close={close} onComplete={refresh}/>}
    {dialog?.kind==="key"&&<KeyEditor account={dialog.account} client={api} lang={lang} close={close} done={refresh}/>}
    {dialog?.kind==="test"&&<Modal className="cloud-modal" title={providerName(dialog.account)} close={close} dismissible={!busy} closeLabel={t("关闭","Close")}
      footer={<Button disabled={busy} appearance="primary" onClick={()=>act(()=>api.test(dialog.account.id),t("连接正常","Connection successful"))}>{busy?t("测试中…","Testing…"):t("测试连接","Test connection")}</Button>}>
      {dialog.account.provider==="google"&&loginSlot(dialog.account)?t("验证登录并刷新模型目录。","Verify sign-in and refresh available models."):t("发送一条测试请求，可能产生少量费用。","Send one test request. A small charge may apply.")}
    </Modal>}
    {(dialog?.kind==="remove"||dialog?.kind==="disable")&&<ConfirmDialog open title={providerName(dialog.account)} busy={busy} onCancel={close}
      detail={t("所有用户将无法再使用此账号，相关的云电脑任务会停止。","This account will be unavailable to all users and its cloud tasks will stop.")}
      confirmLabel={dialog.kind==="remove"?t("删除","Delete"):t("停用","Disable")}
      onConfirm={()=>dialog.kind==="remove"?act(()=>api.remove(dialog.account),t("已删除","Deleted")):toggle(dialog.account,false)}/>}
  </>;
}

function KeyEditor({account,client,lang,close,done}:{account?:CloudAccount;client:ProviderClient;lang:Lang;close:()=>void;done:()=>void}){
  const t=cloudText(lang);
  const [provider,choose]=useState(account?.provider??"openai-completions");
  const [name,alias]=useState(account?.name??"");
  const [model,select]=useState(account?.model??"");
  const [url,address]=useState(account?.base_url??"");
  const key=useRef<HTMLInputElement>(null);
  const [hasKey,filled]=useState(false);
  const [busy,pending]=useState(false);
  const [error,report]=useState("");
  const [models,received]=useState<string[]>();
  const [loading,reading]=useState(false);
  const request=useRef<AbortController>(undefined);
  const base_url=customKey(provider)?url.trim():"";
  const needKey=!account||provider!==account.provider||base_url!==(account.base_url??"");
  const compatible=provider==="openai-completions";
  const unchanged=!!account&&!needKey&&!hasKey;
  const target=URL.canParse(base_url)?new URL(base_url):undefined;
  const host=target&&base_url.startsWith("https://")&&!target.username&&!target.password&&!/[?#\\\s]/.test(base_url)?target.host:"";
  const disabled=account?.status==="disabled";
  const canRead=!disabled&&host&&(hasKey||!needKey)&&!loading&&!busy;
  const renamed=account&&name.trim()!==account.name;
  const canSave=!busy&&!loading&&name.trim()&&(disabled?renamed:(!needKey||hasKey)&&
    (compatible?models?.length||unchanged&&renamed:model.trim()));
  function reset(clearKey=false){
    request.current?.abort();
    if(clearKey&&key.current)key.current.value="";
    filled(!!key.current?.value);
    received(undefined);report("");reading(false);
  }
  useEffect(()=>{
    const clear=()=>reset(true);
    window.addEventListener("pagehide",clear);
    return ()=>{window.removeEventListener("pagehide",clear);request.current?.abort();};
  },[]);
  function failed(e:unknown){
    report(cloudError(e,lang));
  }
  async function discover(){
    if(!canRead)return;
    const control=new AbortController();
    request.current=control;
    reading(true);report("");received(undefined);
    try{
      const api_key=key.current!.value;
      const result=await client.discoverCloudModels({provider:"openai-completions",base_url,...(api_key&&{api_key}),
        ...(account&&{account_id:account.id,revision:account.revision})},control.signal);
      if(!control.signal.aborted)received(result.models.map(m=>m.id));
    }catch(e){
      if(!control.signal.aborted)failed(e);
    }finally{if(!control.signal.aborted)reading(false);}
  }
  async function save(){
    if(!canSave)return;
    const api_key=key.current?.value??"";
    const fields={provider,name:name.trim(),model:compatible?"":model.trim(),base_url};
    reset(true);
    pending(true);
    try{
      if(disabled)await client.updateCloudAccount(account.id,{name:fields.name,revision:account.revision});
      else if(account){
        const patch:Partial<KeyInput>&{revision?:string}={};
        if(renamed)patch.name=fields.name;
        if(needKey){patch.provider=provider;patch.base_url=base_url;}
        if(compatible){
          if(!unchanged||account.model&&models?.length){patch.model="";patch.revision=account.revision;}
        }else if(fields.model!==account.model)patch.model=fields.model;
        if(api_key)patch.api_key=api_key;
        if(Object.keys(patch).length)await client.updateCloudAccount(account.id,{...patch,revision:account.revision});
      }else await client.createCloudAccount({...fields,base_url:base_url||undefined,api_key});
      done();
    }catch(e){failed(e);}
    finally{pending(false);}
  }
  return <Modal className="cloud-modal" title={account?t("编辑 API Key","Edit API key"):t("添加 API Key","Add API key")} close={close} dismissible={!busy}
    onSubmit={e=>{e.preventDefault();void save();}} footer={<>
      <button type="button" className="secondary" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      <button type="submit" className="primary" disabled={!canSave}>{busy?t("保存中…","Saving…"):t("保存","Save")}</button>
    </>}>
    <fieldset className="cloud-fields cloud-key-fields" disabled={busy}>
      {!disabled&&<Field label={t("厂商或协议","Provider or protocol")}><select value={provider} onChange={e=>{choose(e.target.value);address("");select("");reset(true);}}>
        {Object.entries(keyBrands).map(([k,v])=><option value={k} key={k}>{k==="openai-completions"?t("自定义 · OpenAI 兼容","Custom · OpenAI compatible"):(customKey(k)?t("自定义 · ","Custom · "):"")+v}</option>)}
      </select></Field>}
      <Field label={t("公开名称","Public name")}><input required autoComplete="off" value={name} onChange={e=>alias(e.target.value)}/></Field>
      {disabled?<small className="cloud-hint">{t("此连接已停用。请先启用，再更改连接设置。","Enable this connection before changing its settings.")}</small>:<>
        {customKey(provider)&&<Field label={t("接口地址","Base URL")}><input required type="url" pattern="https://.+" placeholder="https://…" autoComplete="off" value={url} onChange={e=>{address(e.target.value);reset(true);}}/></Field>}
        {!compatible&&<Field label={t("模型 ID","Model ID")}><input required autoComplete="off" spellCheck={false} value={model} onChange={e=>select(e.target.value)}/></Field>}
        <Field label="API Key"><input type="password" autoComplete="new-password" required={needKey} ref={key} onChange={()=>reset()} placeholder={needKey?"":t("留空保留原密钥","Leave blank to keep existing key")}/></Field>
        {compatible&&<>
          {unchanged&&account.model&&!models&&<small className="cloud-hint">{t("当前模型","Current model")} · {account.model}</small>}
          {canRead&&!models?.length&&<small className="cloud-hint">{t("将密钥发送至 ","Send the key to ")}<bdi>{host}</bdi></small>}
          {!models?.length&&<button type="button" className="secondary" disabled={!canRead} onClick={discover}>
            {loading?<><span className="cloud-spinner"/>{t("正在获取模型…","Fetching models…")}</>:error||models?t("重新获取","Retry"):t("连接并获取模型","Connect and fetch models")}
          </button>}
          {models&&<div role="status" className="cloud-hint">{models.length?t("已获取 "+models.length+" 个可用模型","Available models · "+models.length):t("此连接未返回可用模型。","This connection returned no models.")}
            {!!models.length&&<ul className="cloud-directory">{models.map(id=><li key={id}>{id}</li>)}</ul>}
          </div>}
        </>}
      </>}
      {error&&<div role="alert" className="cloud-error">{error}</div>}
    </fieldset>
  </Modal>;
}
