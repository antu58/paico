import { useEffect, useRef, useState } from "react";
import { ChevronRight, Trash2 } from "lucide-react";
import {accountName,customKey,isCloudConflict,keyBrands,loginSlot,modelSelection,
  type CloudAccount,type CloudAgentsApi,type CloudCatalog,type CloudModel,type CloudSelection,type CloudSetup,type KeyInput} from "../api/cloudAgents";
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

function useCatalog(client:CloudAgentsApi,revision:number,offline?:boolean) {
  const [catalog,set]=useState<CloudCatalog>();
  const [failed,fail]=useState(false);
  const [read,reload]=useState(0);
  useEffect(()=>{
    if(offline)return;
    const abort=new AbortController();
    fail(false);
    client.listCloudAgents(abort.signal).then(c=>{if(!abort.signal.aborted)set(c);},()=>{if(!abort.signal.aborted)fail(true);});
    return ()=>abort.abort();
  },[client,revision,offline,read]);
  return {catalog,failed,retry:()=>reload(x=>x+1)};
}

type Picker = Editor & {title:string;value?:CloudSelection|null;catalog?:CloudCatalog;role?:"chat"|"exec";save:(chat:CloudSelection|null)=>Promise<boolean>};
function ModelPicker({client,lang,title,value,catalog,role,save,close}:Picker) {
  const t=cloudText(lang);
  const [choice,set]=useState(value);
  const [models,receive]=useState<CloudModel[]>();
  const [error,report]=useState("");
  const [attempt,retry]=useState(0);
  const [saving,pending]=useState(false);
  const options=catalog?.accounts.filter(a=>a.status==="ready"&&(role!=="exec"||a.id==="oauth_google"))??[];
  const id=options.find(a=>a.id===choice?.account_id)?.id;
  useEffect(()=>{
    if(!id)return;
    const request=new AbortController();
    report("");receive(undefined);
    client.cloudModels(id,request.signal).then(d=>{
      if(request.signal.aborted)return;
      if(id!==d.id||!d.models.length)report(t("模型暂不可用","No models available"));
      else receive(d.models);
    },()=>{if(!request.signal.aborted)report(t("无法读取模型","Failed to load models"));});
    return ()=>request.abort();
  },[client,id,catalog,attempt]);
  const model=id&&models?.find(m=>m.id===choice?.model)||undefined;
  const valid=model&&(!choice?.thinking||model.thinking?.includes(choice.thinking));
  const invalid=choice?.account_id&&(!id||models&&choice.model&&!valid);
  async function submit(){
    pending(true);
    try{if(await save(choice??null))close();}
    catch(e){report(cloudError(e,lang));}
    finally{pending(false);}
  }
  return <Modal className="cloud-modal" title={title} close={close} dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
    <button className="secondary" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
    <button className="primary" disabled={saving||(!valid&&(role==="chat"||!!choice))} onClick={submit}>{t("保存","Save")}</button>
  </>}>
    <div className="cloud-fields">
      {!options.length&&<span className="cloud-status">{t("暂无已连接账号","No accounts connected")}</span>}
      <Field label={t("账号","Account")}><select aria-label={t("账号","Account")} value={id??""} disabled={saving} onChange={e=>{
        receive(undefined);report("");set(e.target.value?{account_id:e.target.value,model:""}:null);
      }}>
        <option value="" disabled={role==="chat"}>{role==="chat"?t("选择账号","Choose account"):role==="exec"?t("未设置","Not set"):t("继承","Inherit")}</option>
        {options.map(a=><option key={a.id} value={a.id}>{accountName(a)}</option>)}
      </select></Field>
      {id&&<Field label={t("模型","Model")}><select aria-label={t("模型","Model")} value={model?.id??""} disabled={saving||!models} onChange={e=>set(modelSelection(id,models!.find(m=>m.id===e.target.value)!))}>
        <option value="" disabled>{models||error?t("选择模型","Choose model"):t("加载中…","Loading…")}</option>
        {models?.map(m=><option key={m.id}>{m.id}</option>)}
      </select></Field>}
      {!!model?.thinking?.length&&<Field label={t("思考深度","Thinking")}><select aria-label={t("思考深度","Thinking")} value={choice?.thinking??""} disabled={saving} onChange={e=>set(modelSelection(id!,model,e.target.value))}>
        <option value="">{t("默认","Default")}</option>{model.thinking.map(v=><option key={v} value={v}>{thinkingLabel(v,lang)}</option>)}
      </select></Field>}
      {invalid&&<div className="cloud-error">{t("原选择已不可用","Previous selection unavailable")}
        {!id&&role!=="chat"&&<button className="secondary" onClick={()=>set(null)}>{role==="exec"?t("清除","Clear"):t("恢复继承","Inherit")}</button>}</div>}
      {error&&<div role="alert" className="cloud-error">{error} <button className="secondary" onClick={()=>retry(x=>x+1)}>{t("重试","Retry")}</button></div>}
    </div>
  </Modal>;
}

export function ChatOverride({client,lang,title,value,save,disabled,revision}:Omit<Picker,"close"|"catalog"|"role">&{disabled?:boolean;revision:number}){
  const [open,show]=useState(false);
  const t=cloudText(lang);
  return <>
    <button className="cloud-choice" disabled={disabled} onClick={()=>show(true)}><span>{title}</span><small>{value?.model||t("继承","Inherit")}</small><ChevronRight size={15}/></button>
    {open&&!disabled&&<OverrideDialog client={client} lang={lang} title={title} value={value} save={save} revision={revision} close={()=>show(false)}/>}
  </>;
}
function OverrideDialog(props:Picker&{revision:number}){
  const {catalog,failed,retry}=useCatalog(props.client,props.revision);
  return catalog&&!failed?<ModelPicker {...props} catalog={catalog}/>:<Modal title={props.title} close={props.close}>
    {failed?<button onClick={retry}>{cloudText(props.lang)("重试","Retry")}</button>:<span className="cloud-spinner"/>}
  </Modal>;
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
  const {catalog,failed,retry}=useCatalog(client,props.revision,offline);
  const [dialog,open]=useState<Dialog>();
  const [busy,pending]=useState(false);
  const close=()=>open(undefined);
  const locked=busy||offline||!setup.user_managed_models;
  function changed(reason:Parameters<CloudProjectionChange>[0]){
    close();retry();onProjection(reason);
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
  if(offline||failed)return <button className="secondary" disabled={offline} onClick={retry}>{offline?t("离线","Offline"):t("重试","Retry")}</button>;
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
      {(dialog?.kind==="chat"||dialog?.kind==="exec")&&<ModelPicker client={client} lang={lang} title={title(dialog.kind)} catalog={catalog} value={catalog[dialog.kind]} role={dialog.kind}
        close={close} save={async value=>{
          if(!await act(()=>client.updateCloudPreferences(dialog.kind==="chat"?{chat:value!}:{exec:value})))return false;
          changed(onboarding?"onboarding":"preferences");return true;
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
