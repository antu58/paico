import { useContext, useEffect, useRef, useState } from "react";
import { ChevronRight, Trash2 } from "lucide-react";
import {CloudDirectory, DirectoryContext, directoryKey, fresh, type Snapshot} from "../api/cloudDirectory";
import {cloudErrorCode,cloudErrorStatus,accountName,customKey,isCloudConflict,keyBrands,loginSlot,modelSelection,
  type CloudAccount,type CloudAgentsApi,type CloudCatalog,type CloudSelection,type CloudSetup,type KeyInput} from "../api/cloudAgents";
import { thinkingLabel } from "../api/agentModels";
import { desktop } from "../desktop";
import type { Lang, ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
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

type Picker = Editor & {title:string;value?:CloudSelection|null;role?:"chat"|"exec";save:(chat:CloudSelection|null)=>Promise<boolean>};
function ModelPicker({client,lang,title,value,role,save,close,source}:Picker & {source:ReturnType<typeof useCatalog>}) {
  const t=cloudText(lang);
  const {catalog,cache,offline,failure,reading}=source;
  const [draft,set]=useState<CloudSelection|null>();
  const choice=draft===undefined?value:draft;
  const drafts=useRef(new Map<string,CloudSelection>());
  const [attempt,retry]=useState(0);
  const [saving,pending]=useState(false);
  const [saveError,report]=useState("");
  const options=catalog?.accounts.filter(a=>a.status==="ready"&&(role!=="exec"||a.id==="oauth_google"))??[];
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
  const reconnect=cloudErrorCode(err)==="CLI_AUTH_REQUIRED"||cloudErrorCode(err)==="CLOUD_ACCOUNT_NOT_FOUND";
  const problem=offline?t("已离线，连接后重试","Offline. Reconnect to retry.")
    :cloudErrorStatus(err)===401?t("请重新登录派派协作","Sign in to PaiCo again")
    :failure?t("账号加载失败","Failed to load accounts")
    :reading?""
    :(choice&&!account)||reconnect?t("请重新连接该账号或选择其他账号","Reconnect this account or choose another")
    :!options.length?t("暂无已连接账号","No accounts connected")
    :!account||loading?""
    :outdated?t("模型目录已过期，请刷新","Model list expired. Refresh to continue.")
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
      if(key&&(cloudErrorStatus(e)===401||["CLOUD_ACCOUNT_NOT_FOUND","CLI_AUTH_REQUIRED","CLOUD_MODE_PLATFORM_MANAGED"].includes(cloudErrorCode(e)??""))){
        receive({key,attempt,error:e});
      }else report(cloudError(e,lang));
    }
    finally{if(live.current)pending(false);}
  }
  const wait=t("加载中…","Loading…");
  const saved=catalog?.accounts.find(a=>a.id===choice?.account_id);
  const empty=!!account&&!loading&&!err&&!rows.length;
  return <Modal className="cloud-modal" title={title} close={close} dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
    <button className="secondary" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
    <button className="primary" disabled={!valid} onClick={submit}>{saving?<span className="cloud-spinner" aria-label={t("保存中","Saving")}/>:t("保存","Save")}</button>
  </>}>
    <div className="cloud-fields cloud-picker">
      <Field label={t("账号","Account")}><select aria-label={t("账号","Account")} value={account?.id??""} disabled={locked||!options.length} onChange={e=>{
        const next=options.find(a=>a.id===e.target.value);
        if(!next||next===account)return;
        if(key&&choice)drafts.current.set(key,choice);
        receive(undefined);retry(0);edit(drafts.current.get(directoryKey(next))??{account_id:next.id,model:""});
      }}>
        {!account&&<option value="" disabled hidden>{saved?accountName(saved):reading?wait:t("选择账号","Choose account")}</option>}
        {options.map(a=><option key={a.id} value={a.id}>{accountName(a)}</option>)}
      </select>{reading&&!offline&&<span className="cloud-spinner"/>}</Field>
      <Field label={t("模型","Model")}><select aria-label={t("模型","Model")} value={model?.id??""} disabled={!ready||!rows.length} onChange={e=>{
        const next=rows.find(m=>m.id===e.target.value);
        if(next&&account&&next!==model)edit(modelSelection(account.id,next));
      }}>
        {!model&&<option value="" disabled hidden>{choice?.model||(loading?wait:t("选择模型","Choose model"))}</option>}
        {rows.map(m=><option key={m.id}>{m.id}</option>)}
      </select>{loading&&<span className="cloud-spinner"/>}</Field>
      <Field label={t("思考深度","Thinking")}><select aria-label={t("思考深度","Thinking")} value={choice?.thinking??""}
        disabled={!ready||!levels.length} onChange={e=>{if(account&&model)edit(modelSelection(account.id,model,e.target.value));}}>
        {choice?.thinking&&!levels.includes(choice.thinking)&&<option hidden disabled value={choice.thinking}>{thinkingLabel(choice.thinking,lang)}</option>}
        <option value="">{model&&!levels.length?t("不支持","Not supported"):choice?.model?t("默认","Default"):loading?wait:"—"}</option>
        {levels.map(v=><option key={v} value={v}>{thinkingLabel(v,lang)}</option>)}
      </select>{loading&&<span className="cloud-spinner"/>}</Field>
      {problem&&<div role="alert" className="cloud-error">{problem}
        {!offline&&(needAccount||response?.error||empty)?<button className="secondary" disabled={saving} onClick={needAccount?source.retry:()=>retry(x=>x+1)}>{empty?t("刷新","Refresh"):t("重试","Retry")}</button>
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
  const [provider,choose]=useState(account?.provider??"deepseek");
  const [name,alias]=useState(account?.name??"");
  const [model,select]=useState(account?.model??"");
  const [url,address]=useState(account?.base_url??"");
  const key=useRef<HTMLInputElement>(null);
  const [busy,pending]=useState(false);
  const [error,report]=useState("");
  useEffect(()=>{
    const clear=()=>{if(key.current)key.current.value="";};
    window.addEventListener("pagehide",clear);
    const unlisten=desktop?.onWindowHidden?.(clear);
    return ()=>{window.removeEventListener("pagehide",clear);unlisten?.();};
  },[]);
  const base_url=customKey(provider)?url.trim():"";
  const needKey=!account||provider!==account.provider||base_url!==(account.base_url??"");
  async function save(){
    const api_key=key.current!.value;
    key.current!.value="";
    const fields={provider,name:name.trim(),model:model.trim(),base_url};
    pending(true);
    try{
      if(account){
        const patch:Partial<KeyInput>={};
        for(const field of Object.keys(fields) as (keyof typeof fields)[])if(fields[field]!== (account[field]??""))patch[field]=fields[field];
        if(api_key)patch.api_key=api_key;
        if(Object.keys(patch).length)await client.updateCloudAccount(account.id,patch);
      }else await client.createCloudAccount({...fields,base_url:base_url||undefined,api_key});
      done();
    }catch(e){
      if(isCloudConflict(e,"CLOUD_MODE_PLATFORM_MANAGED")){close();onModeChange();}
      else report(cloudError(e,lang));
    }finally{pending(false);}
  }
  return <Modal className="cloud-modal" title={account?t("编辑 API Key","Edit API key"):t("添加 API Key","Add API key")} close={close} dismissible={!busy}
    onSubmit={e=>{e.preventDefault();void save();}} footer={<>
      <button type="button" className="secondary" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      <button type="submit" className="primary" disabled={busy||!name.trim()||!model.trim()}>{t("保存","Save")}</button>
    </>}>
    <div className="cloud-fields">
      <Field label={t("厂商","Provider")}><select value={provider} onChange={e=>{choose(e.target.value);address("");select("");key.current!.value="";}}>
        {Object.entries(keyBrands).map(([k,v])=><option value={k} key={k}>{customKey(k)?t("自定义 · ","Custom · "):""}{v}</option>)}
      </select></Field>
      <Field label={t("别名","Alias")}><input required value={name} onChange={e=>alias(e.target.value)}/></Field>
      {customKey(provider)&&<Field label="Base URL"><input required type="url" pattern="https://.+" placeholder="https://…" autoComplete="off" value={url} onChange={e=>{address(e.target.value);key.current!.value="";}}/></Field>}
      <Field label={t("模型 ID","Model ID")}><input required autoComplete="off" spellCheck={false} value={model} onChange={e=>select(e.target.value)}/></Field>
      <Field label="API Key"><input type="password" autoComplete="new-password" required={needKey} ref={key} placeholder={needKey?"":t("留空保留原密钥","Leave blank to keep existing key")}/></Field>
      {error&&<div className="cloud-error" role="alert">{error}</div>}
    </div>
  </Modal>;
}

type Dialog = {kind:"login"|"remove"|"test";account:CloudAccount}|{kind:"key";account?:CloudAccount}|{kind:"chat"|"exec"};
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
  async function act(work:()=>Promise<unknown>,remove?:CloudAccount){
    pending(true);
    try{await work();return true;}
    catch(e){
      if(remove&&isCloudConflict(e,"LAST_CLOUD_AGENT_CONFIRM_REQUIRED"))open({kind:"remove",account:remove});
      else if(isCloudConflict(e,"CLOUD_MODE_PLATFORM_MANAGED"))onModeChange();
      else show(cloudError(e,lang),{tone:"error"});
      return false;
    }finally{pending(false);}
  }
  async function drop(account:CloudAccount,confirm=false){
    if(await act(()=>client.deleteCloudAgent(account.id,confirm?account.revision??"":undefined),confirm?undefined:account))changed("removed");
  }
  const trash=(a:CloudAccount)=><button className="cloud-trash" disabled={locked} aria-label={t("移除 ","Remove ")+accountName(a)} onClick={()=>drop(a)}><Trash2 size={15}/></button>;
  if(!catalog&&(offline||failure))return <button className="secondary" disabled={offline} onClick={retry}>{offline?t("离线","Offline"):t("重试","Retry")}</button>;
  if(!catalog)return <span className="cloud-spinner"/>;
  const login=catalog.accounts.filter(loginSlot);
  const keys=catalog.accounts.filter(a=>a.id.startsWith("key_"));
  const title=(role:"chat"|"exec")=>role==="chat"?t("默认对话","Default chat"):t("云电脑执行","Cloud execution");
  const choice=(role:"chat"|"exec")=>{
    const value=catalog[role],a=catalog.accounts.find(a=>a.id===value?.account_id);
    return <button className="cloud-choice" disabled={locked} onClick={()=>open({kind:role})}>
      <span>{title(role)}</span><small>{!value?setup.user_managed_models?t("选择模型","Choose model"):t("暂不可用","Unavailable"):a?.status==="ready"?accountName(a)+" · "+value.model:t("需重新选择","Choose again")}</small>
      {setup.user_managed_models&&<ChevronRight size={15}/>}
    </button>;
  };
  return <div className="cloud-accounts">
    {!dialog&&!!failure&&<button className="secondary" onClick={retry}>{t("重试","Retry")}</button>}
    <Section title={setup.user_managed_models?t("对话模型","Chat model"):t("平台统一配置","Managed by the platform")}>
      {choice("chat")}
      {!onboarding&&(catalog.exec||login.some(a=>a.provider==="google"&&a.status==="ready"&&setup.user_managed_models))&&choice("exec")}
    </Section>
    {setup.user_managed_models&&<>
      <Section title={t("账号登录","Account sign-in")}>
        {login.map(a=>{
          const name=accountName(a);
          return <div key={a.id} className="cloud-account-row">
            <button className="cloud-choice" disabled={locked||!a.methods?.length} onClick={()=>open({kind:"login",account:a})}>
              <span>{t("登录 "+name+" 账号","Sign in to "+name)}</span>
              <small>{a.status==="ready"?t("已连接","Connected"):a.status==="reauth"?t("重新登录","Sign in again"):a.status==="unavailable"?t("暂不可用","Unavailable"):""}</small><ChevronRight size={15}/>
            </button>
            {a.status!=="disconnected"&&trash(a)}
          </div>;
        })}
      </Section>
      <Section title="API Key" action={<button className="secondary" disabled={locked} onClick={()=>open({kind:"key"})}>{t("添加 API Key","Add API key")}</button>}>
        {keys.map(a=><div className="cloud-account-row cloud-key" key={a.id}>
          <button className="cloud-key-edit" disabled={locked} onClick={()=>open({kind:"key",account:a})}>{accountName(a)}<small>{a.model}</small></button>
          {a.status==="ready"&&<button className="secondary" disabled={locked} onClick={()=>open({kind:"test",account:a})}>{t("测试","Test")}</button>}
          <button className="secondary" disabled={locked} onClick={async()=>{
            if(await act(()=>client.updateCloudAccount(a.id,{enabled:a.status==="disabled"})))changed("preferences");
          }}>{a.status==="disabled"?t("启用","Enable"):t("停用","Disable")}</button>{trash(a)}
        </div>)}
      </Section>
      {dialog?.kind==="login"&&<CloudLogin client={client} account={dialog.account} lang={lang} close={close} onComplete={()=>changed("login")} onModeChange={onModeChange}/>}
      {dialog?.kind==="key"&&<KeyEditor client={client} lang={lang} onModeChange={onModeChange} account={dialog.account} close={close} done={()=>changed("preferences")}/>}
      {setup.user_managed_models&&(dialog?.kind==="chat"||dialog?.kind==="exec")&&<ModelPicker client={client} lang={lang} title={title(dialog.kind)} source={source} value={catalog[dialog.kind]} role={dialog.kind}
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
        {dialog.kind==="remove"?<button className="danger" disabled={busy} onClick={()=>drop(dialog.account,true)}>{t("确认移除","Remove")}</button>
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
