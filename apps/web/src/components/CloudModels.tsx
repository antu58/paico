import { useContext, useEffect, useRef, useState } from "react";
import { ChevronRight, Ellipsis, KeyRound, Plus, Trash2 } from "lucide-react";
import {CloudDirectory, DirectoryContext, directoryKey, fresh, type Snapshot} from "../api/cloudDirectory";
import { AgentQuotaLine } from "./NodeTelemetry";
import {cloudErrorCode,cloudErrorStatus,accountName,customKey,isCloudConflict,keyBrands,linkedAccount,loginSlot,modelSelection,
  type CloudAccount,type CloudAgentsApi,type CloudCatalog,type CloudSelection,type CloudSetup,type KeyInput} from "../api/cloudAgents";
import { thinkingLabel } from "../api/agentModels";
import { desktop } from "../desktop";
import type { Lang, ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
import { serviceMark, ServiceMark } from "./ServiceMark";
import { CloudLogin, cloudError, cloudText } from "./CloudLogin";
import { useToast } from "./Toast";
import { Field, Modal, Section } from "./ui";
import "./cloud-models.css";
import "./cloud-onboarding.css";

export type CloudProjectionChange = (reason:"preferences"|"onboarding"|"login"|"removed")=>void;
type Panel = {client:CloudAgentsApi;lang:Lang;revision:number;setup:CloudSetup;offline?:boolean;onProjection:CloudProjectionChange;onModeChange:()=>void};
type Editor = {client:CloudAgentsApi;lang:Lang;close:()=>void};

function useDirectory() {
  const shared=useContext(DirectoryContext);
  const [local]=useState(()=>new CloudDirectory());
  return shared??local;
}

function useCatalog(client:CloudAgentsApi,revision:number,offline?:boolean,warm=false) {
  const cache=useDirectory();
  const [catalog,set]=useState<CloudCatalog>();
  const [failure,fail]=useState<unknown>();
  const [reading,busy]=useState(true);
  const [read,reload]=useState(0);
  const version=useRef(0);
  useEffect(()=>{
    if(offline)return;
    const request=++version.current;
    fail(undefined);busy(true);
    cache.catalog(client,revision).then(data=>{
      if(request!==version.current)return;
      set(data);
      if(warm)for(const a of data.accounts){
        if(a.status==="ready"&&(data.chat?.account_id===a.id||data.exec?.account_id===a.id))
          void cache.models(client,a).catch(()=>{ /* The editor reports failures. */ });
      }
    },error=>{if(request===version.current)fail(error);})
      .finally(()=>{if(request===version.current)busy(false);});
    return ()=>{version.current++;};
  },[client,revision,offline,read,cache,warm]);
  function commit(role:"chat"|"exec",value:CloudSelection|null){
    version.current++;
    set(old=>old&&({...old,[role]:value??(role==="chat"?null:undefined)}));
  }
  return {catalog,cache,failure,reading,commit,offline,retry:()=>reload(x=>x+1)};
}

function usable(a:CloudAccount){
  return a.status==="ready"&&(loginSlot(a)||a.id.startsWith("key_"));
}

function displayName(account:CloudAccount){
  return account.name?.trim()||accountName(account);
}

function ModelField({label,placeholder,value,options,disabled,loading,select}:{
  label:string; placeholder:string;value?:string;options:[string,string,string?][];
  disabled:boolean; loading?:boolean; select:(value:string)=>void;
}){
  return <Field label={label}>
    <ServiceMark provider={options.find(([id])=>id===value)?.[2]}/>
    <select aria-label={label} value={value??""} disabled={disabled||!options.length}
      ref={el=>{if(el&&value===undefined)el.selectedIndex=-1;}} onChange={e=>select(e.target.value)}>
      {options.map(([id,name,provider])=><option key={id} value={id} data-mark={serviceMark(provider)}>{name}</option>)}
    </select>
    {value===undefined&&<small className="cloud-placeholder">{placeholder}</small>}
    {loading&&<span className="cloud-spinner"/>}
  </Field>;
}

type Picker = Editor & {title:string;value?:CloudSelection|null;role?:"chat"|"exec";save:(chat:CloudSelection|null)=>Promise<boolean>};
function ModelPicker({client,lang,title,value,role,save,close,source,connect}:Picker & {
  source:ReturnType<typeof useCatalog>;connect?:(account?:CloudAccount)=>void;
}) {
  const t=cloudText(lang);
  const {catalog,cache,offline,failure,reading}=source;
  const [draft,set]=useState<CloudSelection|null>();

  const drafts=useRef(new Map<string,CloudSelection>());
  const [attempt,retry]=useState(0);
  const [saving,pending]=useState(false);
  const [saveError,report]=useState("");
  const options=catalog?.accounts.filter(usable)??[];
  const current=draft===undefined?value:draft;
  const choice=!current&&draft!==null&&options.length===1?{account_id:options[0].id,model:""}:current;
  const account=options.find(a=>a.id===choice?.account_id);
  const key=account&&directoryKey(account);
  const [result,receive]=useState<{key:string;attempt:number;snapshot?:Snapshot;error?:unknown}>();
  const live=useRef(false);
  useEffect(()=>{live.current=true;return ()=>{live.current=false;};},[cache]);
  useEffect(()=>{
    if(!key||!account||offline)return;
    let active=true;
    cache.models(client,account,attempt>0).then(snapshot=>{
      if(active)receive({key,attempt,snapshot});
    },error=>{
      if(active)receive({key,attempt,error,snapshot:cache.snapshot(key)});
    });
    return ()=>{active=false;};
  },[client,cache,key,attempt,offline]);
  const response=key&&result?.key===key&&result.attempt===attempt?result:undefined;
  const snapshot=response?.snapshot??(key?cache.snapshot(key):undefined);
  const [expired,expire]=useState<Snapshot>();
  useEffect(()=>{
    if(!snapshot||!snapshot.rows.length)return;
    const timer=setTimeout(()=>expire(snapshot),Math.max(0,300_000-(performance.now()-snapshot.at)));
    return ()=>clearTimeout(timer);
  },[snapshot]);
  const outdated=!!snapshot&&snapshot===expired;
  const rows=outdated?[]:snapshot?.rows??[];
  const model=rows.find(m=>m.id===choice?.model);
  const levels=model?.thinking??[];
  const loading=!!key&&!offline&&!response&&(attempt>0||!fresh(snapshot));
  const locked=saving||offline||reading||!!failure;
  const ready=!!account&&!locked&&!loading&&!response?.error;
  const valid=draft===null ? role!=="chat"&&!saving&&!offline : ready&&model&&(!choice?.thinking||levels.includes(choice.thinking));
  const err=failure||response?.error;
  const needAccount=!!failure||!account;
  const code=cloudErrorCode(err);
  const reconnect=code==="CLI_AUTH_REQUIRED"||code==="CLOUD_ACCOUNT_NOT_FOUND";
  const problem=offline?t("已离线，连接后重试","Offline. Reconnect to retry.")
    :cloudErrorStatus(err)===401?t("请重新登录派派协作","Sign in to PaiCo again")
    :failure?t("账号加载失败","Failed to load accounts")
    :reading?""
    :(choice&&!account)||reconnect?t("请重新连接该账号或选择其他账号","Reconnect this account or choose another")
    :!options.length?t("请先添加账号或 API Key。","Add an account or API key first.")
    :!account||loading?""
    :outdated?t("模型目录已过期，请刷新","Model list expired. Refresh to continue.")
    :code?.startsWith("CLOUD_DIRECTORY_")||code==="CLOUD_STORE_UNAVAILABLE"?cloudError(err,lang)
    :response?.error?snapshot?t("模型未能刷新，显示上次结果","Could not refresh. Showing previous models."):t("模型加载失败","Failed to load models")
    :!rows.length?t("暂无可用模型","No models available")
    :choice?.model&&!model?t(`原模型 ${choice.model} 已不可用，请重新选择`,`Model ${choice.model} is unavailable. Choose another.`)
    :choice?.thinking&&!levels.includes(choice.thinking)?t(`原思考深度 ${choice.thinking} 已不可用，请重新选择`,`Thinking level ${choice.thinking} is unavailable. Choose again.`):"";
  function edit(next:CloudSelection|null){set(next);report("");}
  async function submit(){
    if(!valid)return;
    pending(true);report("");
    try{if(await save(choice??null)&&live.current)close();}
    catch(e){
      if(!live.current)return;
      cache.invalidate(e,key);
      if(key&&cloudErrorCode(e)==="INVALID_CLOUD_SELECTION"){
        retry(x=>x+1);
      }else if(key&&(cloudErrorStatus(e)===401||["CLOUD_ACCOUNT_NOT_FOUND","CLI_AUTH_REQUIRED","CLOUD_MODE_PLATFORM_MANAGED"].includes(cloudErrorCode(e)??""))){
        receive({key,attempt,error:e});
      }else report(cloudError(e,lang));
    }
    finally{if(live.current)pending(false);}
  }
  const wait=t("加载中…","Loading…");
  const reconnectAccount=catalog?.accounts.find(a=>linkedAccount(a)&&(a.status==="reauth"||reconnect&&a===account)&&a.methods?.length&&
    (!choice||a.id===choice.account_id));
  const canAdd=catalog?.accounts.some(a=>loginSlot(a)&&!linkedAccount(a)&&a.methods?.length);
  const notSelected=t("未选择","Not selected");
  const empty=!!account&&!loading&&!err&&!rows.length;
  return <Modal className="cloud-modal" title={title} close={close} dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
    <button className="secondary" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
    <button className="primary" disabled={!valid} onClick={submit}>{saving?<span className="cloud-spinner" aria-label={t("保存中","Saving")}/>:t("保存","Save")}</button>
  </>}>
    <div className="cloud-fields cloud-picker">
      {role&&<p className="cloud-hint">{role==="chat"?t("派派默认使用这个模型回复你的消息。","Pai uses this model to reply to your messages by default."):
        t("派派默认使用这个模型在云电脑上执行任务。","Pai uses this model for cloud tasks by default.")}</p>}
      <ModelField label={t("账号","Account")} value={account?.id} loading={reading&&!offline}
        placeholder={reading?wait:options.length?notSelected:t("无可用账号","No accounts available")}
        options={options.map(a=>[a.id,displayName(a),loginSlot(a)?a.provider:undefined])} disabled={!!locked||(options.length===1&&!!account)} select={id=>{
          const next=options.find(a=>a.id===id);
          if(!next||next===account)return;
          if(key&&choice)drafts.current.set(key,choice);
          receive(undefined);retry(0);edit(drafts.current.get(directoryKey(next))??{account_id:id,model:""});
        }}/>
      <ModelField label={t("模型","Model")} value={model?.id} loading={loading} disabled={!ready}
        placeholder={loading?choice?.model||wait:rows.length?notSelected:"—"} options={rows.map(m=>[m.id,m.id])} select={id=>{
          const next=rows.find(m=>m.id===id);
          if(next&&account&&next!==model)edit(modelSelection(account.id,next));
        }}/>
      <ModelField label={t("思考深度","Thinking")} disabled={!ready||!levels.length}
        placeholder={loading?wait:model?levels.length?notSelected:t("不支持","Not supported"):"—"}
        value={levels.length&&(!choice?.thinking||levels.includes(choice.thinking))?choice?.thinking??"":undefined}
        options={levels.length?[["",t("默认","Default")],...levels.map((v):[string,string]=>[v,thinkingLabel(v,lang)])]:[]}
        select={level=>{if(account&&model)edit(modelSelection(account.id,model,level));}}/>
      {problem&&<div role="alert" className="cloud-error">{problem}
        {!offline&&!failure&&connect&&(reconnectAccount||!account&&canAdd)?
          <button className="secondary" disabled={saving} onClick={()=>connect(reconnectAccount)}>{reconnectAccount?t("重新登录","Sign in again"):t("添加账号","Add account")}</button>
          :!offline&&(needAccount||response?.error||empty)?<button className="secondary" disabled={saving} onClick={needAccount?source.retry:()=>retry(x=>x+1)}>{empty?t("刷新","Refresh"):t("重试","Retry")}</button>
          :ready&&model&&!levels.length&&choice?.thinking&&<button className="secondary" onClick={()=>edit(modelSelection(account!.id,model))}>{t("恢复默认","Use default")}</button>}
      </div>}
      {saveError&&<div role="alert" className="cloud-error">{saveError}</div>}
      {role!=="chat"&&choice&&<button className="secondary" disabled={saving} onClick={()=>edit(null)}>{role==="exec"?t("清除","Clear"):t("恢复继承","Inherit")}</button>}
    </div>
  </Modal>;
}

export function ChatOverride({client,lang,title,value,save,disabled,revision}:Omit<Picker,"close"|"role">&{disabled?:boolean;revision:number}){
  const [open,show]=useState(false);
  const t=cloudText(lang);
  return <>
    <button className="cloud-choice" disabled={disabled} onClick={()=>show(true)}><span>{title}</span><small>{value?.model||t("继承","Inherit")}</small><ChevronRight size={15}/></button>
    {open&&<OverrideDialog offline={disabled} client={client} lang={lang} title={title} value={value} save={save} revision={revision} close={()=>show(false)}/>}
  </>;
}
function OverrideDialog(props:Picker&{revision:number;offline?:boolean}){
  const source=useCatalog(props.client,props.revision,props.offline);
  return <ModelPicker {...props} source={source}/>;
}

function KeyEditor({account,client,lang,close,done,onModeChange}:Editor&{account?:CloudAccount;done:()=>void;onModeChange:()=>void}){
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
    const unlisten=desktop?.onWindowHidden?.(clear);
    return ()=>{window.removeEventListener("pagehide",clear);unlisten?.();request.current?.abort();};
  },[]);
  function failed(e:unknown){
    if(isCloudConflict(e,"CLOUD_MODE_PLATFORM_MANAGED")){close();onModeChange();}
    else report(cloudError(e,lang));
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
      if(disabled)await client.updateCloudAccount(account.id,{name:fields.name});
      else if(account){
        const patch:Partial<KeyInput>&{revision?:string}={};
        if(renamed)patch.name=fields.name;
        if(needKey){patch.provider=provider;patch.base_url=base_url;}
        if(compatible){
          if(!unchanged||account.model&&models?.length){patch.model="";patch.revision=account.revision;}
        }else if(fields.model!==account.model)patch.model=fields.model;
        if(api_key)patch.api_key=api_key;
        if(Object.keys(patch).length)await client.updateCloudAccount(account.id,patch);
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
      <Field label={t("名称","Name")}><input required autoComplete="off" value={name} onChange={e=>alias(e.target.value)}/></Field>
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

type Role = "chat"|"exec";
type Dialog = {kind:"login";account:CloudAccount;back?:Role}|{kind:"add";back?:Role}|{kind:"remove"|"test"|"manage";account:CloudAccount}|{kind:"key";account?:CloudAccount}|{kind:"chat"|"exec"};
export function CloudModelSettings(props:Panel&{onboarding?:boolean}){
  const {client,lang,offline,onProjection,onModeChange,setup,onboarding}=props;
  const t=cloudText(lang);
  const {show}=useToast();
  const source=useCatalog(client,props.revision,offline,setup.user_managed_models);
  const {catalog,failure,retry}=source;
  const [dialog,open]=useState<Dialog>();
  const [busy,pending]=useState(false);
  const close=()=>open(undefined);
  useEffect(()=>{
    if(isCloudConflict(failure,"CLOUD_MODE_PLATFORM_MANAGED"))onModeChange();
  },[failure]);
  useEffect(()=>{if(!setup.user_managed_models)open(undefined);},[setup.user_managed_models]);
  const locked=busy||offline||!!failure||!setup.user_managed_models;
  function changed(reason:Parameters<CloudProjectionChange>[0],preferencesOnly=false){
    close();
    if(preferencesOnly)source.cache.resetListing();
    else source.cache.reset();
    retry();onProjection(reason);
  }
  async function act(work:()=>Promise<unknown>){
    pending(true);
    try{await work();return true;}
    catch(e){
      if(isCloudConflict(e,"CLOUD_MODE_PLATFORM_MANAGED"))onModeChange();
      else show(cloudError(e,lang),{tone:"error"});
      return false;
    }finally{pending(false);}
  }
  async function drop(account:CloudAccount){
    if(await act(()=>client.deleteCloudAgent(account.id,account.revision)))changed("removed");
  }
  const trash=(a:CloudAccount)=><button className="cloud-trash" disabled={locked} aria-label={t("移除 ","Remove ")+accountName(a)} onClick={()=>open({kind:"remove",account:a})}><Trash2 size={15}/></button>;
  if(!catalog&&(offline||failure))return <button className="secondary" disabled={offline} onClick={retry}>{offline?t("离线","Offline"):t("重试","Retry")}</button>;
  if(!catalog)return <span className="cloud-spinner"/>;
  const login=catalog.accounts.filter(linkedAccount);
  const available=catalog.accounts.filter(a=>loginSlot(a)&&!linkedAccount(a)&&a.methods?.length);
  const addLabel=t("添加账号","Add account");
  const add=<button className={login.length?"cloud-add":"cloud-add cloud-add-empty"} aria-label={addLabel} disabled={locked||!available.length} onClick={()=>open({kind:"add"})}>
    <Plus size={16}/>{login.length?t("添加","Add"):addLabel}
  </button>;
  const keys=catalog.accounts.filter(a=>a.id.startsWith("key_"));
  const title=(role:"chat"|"exec")=>role==="chat"?t("默认对话模型","Default chat model"):t("默认执行模型","Default execution model");
  const choice=(role:"chat"|"exec")=>{
    const value=catalog[role],a=catalog.accounts.find(a=>a.id===value?.account_id);
    if(!onboarding){
      const account=a&&usable(a)?a:undefined;
      const missing=value?t("需重新选择","Choose again"):setup.user_managed_models?t("未设置","Not set"):t("暂不可用","Unavailable");
      const name=account?displayName(account):missing;
      const heading=role==="chat"?t("默认对话","Default chat"):t("默认执行","Default execution");
      return <Section title={heading}>
        <button className="cloud-default cloud-choice" disabled={locked} aria-label={title(role)}
          aria-describedby={`default-${role}`} onClick={()=>open({kind:role})}>
          <span id={`default-${role}`}>
            <span>{t("账号","Account")}<bdi title={name}>{name}</bdi></span>
            <span>{t("模型","Model")}<bdi title={value?.model}>{value?.model||t("未设置","Not set")}</bdi></span>
          </span>
          {setup.user_managed_models&&<ChevronRight size={16}/>}
        </button>
      </Section>;
    }
    return <button className="cloud-choice" disabled={locked} onClick={()=>open({kind:role})}>
      <span>{title(role)}</span><small>{!value?setup.user_managed_models?t("未设置","Not set"):t("暂不可用","Unavailable"):a&&usable(a)?accountName(a)+" · "+value.model:t("需重新选择","Choose again")}</small>
      {setup.user_managed_models&&<ChevronRight size={15}/>}
    </button>;
  };
  return <div className="cloud-accounts">
    {!dialog&&!!failure&&<button className="secondary" onClick={retry}>{t("重试","Retry")}</button>}
    {!setup.user_managed_models&&<div className="section-heading"><h3>{t("平台统一配置","Managed by the platform")}</h3></div>}
    {onboarding?<section className="section">{choice("chat")}</section>:choice("chat")}
    {!onboarding&&(catalog.exec||setup.user_managed_models)&&choice("exec")}
    {setup.user_managed_models&&<>
      <Section title={t("账号","Accounts")} action={login.length>0&&add}>
        <div className="cloud-list">
          {!login.length&&add}
          {login.map(a=><div key={a.id} className="cloud-account-row">
            <button className="cloud-choice" disabled={locked} onClick={()=>open({kind:"manage",account:a})}>
              <ServiceMark provider={a.provider}/><span>{accountName(a)}</span>
              <small className={"cloud-connection "+a.status}>{a.status==="ready"?t("已连接","Connected"):a.status==="reauth"?t("需要重新登录","Sign in again"):t("暂不可用","Unavailable")}</small>
              <Ellipsis size={19} aria-hidden/>
            </button>
            {a.status==="ready"&&a.quota&&<AgentQuotaLine agent={{enabled:true,quota:a.quota}} lang={lang}/>}
          </div>)}
        </div>
      </Section>
      <Section title="API Key" action={<button className="cloud-add" aria-label={t("添加 API Key","Add API key")} disabled={locked} onClick={()=>open({kind:"key"})}><Plus size={16}/>{t("添加","Add")}</button>}>
        <div className="cloud-list">
          {!keys.length&&<p className="cloud-empty">{t("暂无 API Key","No API keys")}</p>}
          {keys.map(a=><div className="cloud-account-row cloud-key" key={a.id}>
            {!onboarding&&<KeyRound size={19} aria-hidden/>}
            <button className="cloud-key-edit" disabled={locked} onClick={()=>open({kind:"key",account:a})}>{displayName(a)}<small>{a.status==="disabled"?t("已停用","Disabled"):a.status==="unavailable"?t("暂不可用","Unavailable"):a.model||t("已连接","Connected")}</small></button>
            {a.status==="ready"&&a.model&&<button className="secondary" disabled={locked} onClick={()=>open({kind:"test",account:a})}>{t("测试","Test")}</button>}
            <button className="secondary" disabled={locked} onClick={async()=>{
              if(await act(()=>client.updateCloudAccount(a.id,{enabled:a.status==="disabled"})))changed("preferences");
            }}>{a.status==="disabled"?t("启用","Enable"):t("停用","Disable")}</button>{trash(a)}
          </div>)}
        </div>
      </Section>
      {dialog?.kind==="add"&&<Modal className="cloud-modal" title={addLabel} close={close} closeLabel={t("关闭","Close")}>
        <div className="cloud-services">
          {available.map(account=>
            <button key={account.id} className="cloud-choice" disabled={locked} onClick={()=>open({kind:"login",account,back:dialog.back})}>
              <ServiceMark provider={account.provider}/><span>{accountName(account)}</span><ChevronRight size={16}/>
            </button>)}
        </div>
      </Modal>}
      {dialog?.kind==="manage"&&<Modal className="cloud-modal" title={<><ServiceMark provider={dialog.account.provider}/>{accountName(dialog.account)}</>} close={close} closeLabel={t("关闭","Close")}>
        {dialog.account.status!=="ready"&&!!dialog.account.methods?.length&&<button className="cloud-choice" disabled={locked} onClick={()=>open({kind:"login",account:dialog.account})}>
          {t("重新登录","Sign in again")}<ChevronRight size={15}/>
        </button>}
        <button className="cloud-choice cloud-remove" disabled={locked} onClick={()=>open({kind:"remove",account:dialog.account})}>
          {t("移除账号","Remove account")}<Trash2 size={16}/>
        </button>
      </Modal>}
      {dialog?.kind==="login"&&<CloudLogin client={client} account={dialog.account} lang={lang} close={close} onComplete={()=>{
        changed("login");
        if(dialog.back)open({kind:dialog.back});
        show(t(accountName(dialog.account)+" 已连接",accountName(dialog.account)+" connected"),{tone:"success"});
      }} onModeChange={onModeChange}/>}
      {dialog?.kind==="key"&&<KeyEditor client={client} lang={lang} onModeChange={onModeChange} account={dialog.account} close={close} done={()=>changed("preferences")}/>}
      {setup.user_managed_models&&(dialog?.kind==="chat"||dialog?.kind==="exec")&&<ModelPicker client={client} lang={lang} title={title(dialog.kind)} source={source} value={catalog[dialog.kind]} role={dialog.kind}
        connect={account=>open(account?{kind:"login",account,back:dialog.kind}:{kind:"add",back:dialog.kind})}
        close={close} save={async value=>{
          try { await client.updateCloudPreferences(dialog.kind==="chat"?{chat:value!}:{exec:value}); }
          catch(error){
            if(isCloudConflict(error,"CLOUD_MODE_PLATFORM_MANAGED"))onModeChange();
            throw error;
          }
          source.commit(dialog.kind,value);
          changed(onboarding?"onboarding":"preferences",true);return true;
        }}/>}
      {(dialog?.kind==="remove"||dialog?.kind==="test")&&<Modal className="cloud-modal" title={accountName(dialog.account)} close={close} dismissible={!busy}
        footer={<><button className="secondary" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
        {dialog.kind==="remove"?<button className="danger" disabled={busy} onClick={()=>drop(dialog.account)}>{t("确认移除","Remove")}</button>
        :<button className="primary" disabled={busy} onClick={async()=>{
          if(await act(()=>client.testCloudAccount(dialog.account.id))){close();show(t("连接成功","Connected"),{tone:"success"});}
        }}>{busy?t("测试中…","Testing…"):t("测试连接","Test connection")}</button>}</>}>
        {dialog.kind==="remove"?t("移除后，使用此账号的对话或任务需要重新配置。","Chats or tasks using this account will need to be reconfigured."):t("将请求一次模型，可能产生费用。","A model request may incur charges.")}
      </Modal>}
    </>}
  </div>;
}

export function CloudOnboarding(props:Panel&{theme:ResolvedTheme;chrome?:React.ReactNode;onDefer?:()=>void;onSignOut:()=>void}){
  const t=cloudText(props.lang);
  return <div className="cloud-onboarding" data-appearance={props.theme} data-auth-state="signed-in">
    {props.chrome}
    <main className="cloud-wizard"><AppIcon theme={props.theme}/><h1>{t("云端模型账号","Cloud model accounts")}</h1>
      <CloudModelSettings {...props} onboarding/>
      <div className="cloud-wizard-footer">
        <button className="secondary" onClick={props.onSignOut}>{t("退出登录","Sign out")}</button>
        {props.onDefer&&<button className="secondary" onClick={props.onDefer}>{t("进入工作台","Go to workspace")}</button>}
      </div>
    </main>
  </div>;
}
