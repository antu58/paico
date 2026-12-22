import { useContext, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, KeyRound, UserRound } from "lucide-react";
import {CloudDirectory, DirectoryContext, directoryKey, fresh, type Snapshot} from "../api/cloudDirectory";
import {cloudErrorCode,cloudErrorStatus,accountName,loginSlot,modelSelection,
  type CloudAccount,type CloudAgentsApi,type CloudCatalog,type CloudModel,type CloudSelection} from "../api/cloudAgents";
import { supportedLevels, thinkingLabel } from "../api/agentModels";
import type { Lang } from "../preferences";
import { serviceMark, ServiceMark } from "./ServiceMark";
import { cloudError, cloudText } from "../api/cloudAgents";
import { Field, Modal } from "./ui";
import "./cloud-models.css";

export type CloudProjectionChange = ()=>void;
type Panel = {client:CloudAgentsApi;lang:Lang;revision:number;offline?:boolean;onProjection:CloudProjectionChange};
type Editor = {client:CloudAgentsApi;lang:Lang;close:()=>void};

function useDirectory() {
  const shared=useContext(DirectoryContext);
  const [local]=useState(()=>new CloudDirectory());
  return shared??local;
}

export function useCatalog(client:CloudAgentsApi,revision:number,offline?:boolean) {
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
    },error=>{if(request===version.current)fail(error);})
      .finally(()=>{if(request===version.current)busy(false);});
    return ()=>{version.current++;};
  },[client,revision,offline,read,cache]);
  function commit(role:"chat"|"exec",value:CloudSelection|null){
    version.current++;
    set(old=>old&&({...old,[role]:value,[role+"_inherited"]:false}));
  }
  return {catalog,cache,failure,reading,commit,offline,retry:()=>{busy(true);reload(x=>x+1);}};
}

function usable(a:CloudAccount){
  return a.status==="ready"&&(loginSlot(a)||a.id.startsWith("key_"));
}

export function providerName(account:CloudAccount){
  return loginSlot(account)?accountName(account):account.name?.trim()||"API Key";
}

export function ProviderMark({account}:{account:CloudAccount}){
  if(!loginSlot(account))return <KeyRound aria-hidden/>;
  return serviceMark(account.provider)?<ServiceMark provider={account.provider}/>:<UserRound aria-hidden/>;
}

function ModelField({label,placeholder,value,options,disabled,loading,select}:{
  label:string; placeholder:string;value?:string;options:[string,string,string?][];
  disabled:boolean; loading?:boolean; select:(value:string)=>void;
}){
  const name=options.find(([id])=>id===value)?.[1];
  return <Field label={label}>
    <select aria-label={label} title={name} value={value??""} disabled={disabled||!options.length}
      ref={el=>{if(el&&value===undefined)el.selectedIndex=-1;}} onChange={e=>select(e.target.value)}>
      <button type="button" aria-hidden>{name}</button>
      {options.map(([id,name,provider])=><option key={id} value={id} data-mark={serviceMark(provider)}>{name}</option>)}
    </select>
    {value===undefined&&<small className="cloud-placeholder">{placeholder}</small>}
    {loading?<span className="cloud-spinner"/>:<ChevronDown size={16} aria-hidden/>}
  </Field>;
}

type AdminModel = CloudModel & Partial<Record<"chat_thinking"|"exec_thinking",{state:string;value?:string}>>;
type Picker = Editor & {title:string;value?:CloudSelection|null;role:"chat"|"exec";save:(chat:CloudSelection|null)=>Promise<boolean>};
function ModelPicker({client,lang,title,value,role,save,close,source}:Picker & {
  source:ReturnType<typeof useCatalog>;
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
  const model:AdminModel|undefined=rows.find(m=>m.id===choice?.model);
  const loading=!!key&&!offline&&!response&&(attempt>0||!fresh(snapshot));
  const err=failure||response?.error;
  const ready=!!account&&!offline&&!reading&&!loading&&!err;
  const levels=ready&&Array.isArray(model?.thinking)?intensity(model):[];
  const resolution=model?.[`${role}_thinking`];
  // An unknown omitted-level resolution does not invalidate a verified list of explicit levels.
  const unknown=!!err||outdated||!!model&&!levels.length&&(resolution?.state==="unknown"||!!model.thinking?.length);
  const level=[choice?.thinking,resolution?.state==="auto"?resolution.value:undefined,"medium"].find(v=>v&&levels.includes(v))??levels[0];
  const selection=ready&&model&&!unknown?modelSelection(account.id,model,level):undefined;
  const valid=!saving&&!offline&&(draft===null||!!selection);
  const needAccount=!!failure||!account;
  const code=cloudErrorCode(err);
  const reconnect=code==="CLI_AUTH_REQUIRED"||code==="CLOUD_ACCOUNT_NOT_FOUND";
  const problem=offline?t("已离线，连接后重试","Offline. Reconnect to retry.")
    :cloudErrorStatus(err)===401?t("请重新登录派派协作","Sign in to PaiCo again")
    :failure?t("账号加载失败","Failed to load accounts")
    :reading?""
    :(choice&&!account)||reconnect?t("该账号已不可用，请重新选择","Account unavailable. Choose another.")
    :!options.length?t("暂无可用模型，请联系管理员。","No models available. Contact your administrator.")
    :!account||loading?""
    :outdated?t("模型目录已过期，请刷新","Model list expired. Refresh to continue.")
    :response?.error?snapshot?t("模型未能刷新，显示上次结果","Could not refresh. Showing previous models."):t("模型加载失败","Failed to load models")
    :!rows.length?t("暂无可用模型","No models available")
    :choice?.model&&!model?t(`原模型 ${choice.model} 已不可用，请重新选择`,`Model ${choice.model} is unavailable. Choose another.`)
    :unknown?t("无法核实思考强度","Could not verify thinking effort"):"";
  function edit(next:CloudSelection|null){set(next);report("");}
  async function submit(){
    if(!valid)return;
    pending(true);report("");
    try{if(await save(selection??null)&&live.current)close();}
    catch(e){
      if(!live.current)return;
      cache.invalidate(e,key);
      if(key&&cloudErrorCode(e)==="INVALID_CLOUD_SELECTION"){
        retry(x=>x+1);
      }else if(key&&([401,503].includes(cloudErrorStatus(e)??0)||["CLOUD_ACCOUNT_NOT_FOUND","CLI_AUTH_REQUIRED","CLOUD_DIRECTORY_DENIED"].includes(cloudErrorCode(e)??""))){
        receive({key,attempt,error:e});
      }else report(cloudError(e,lang));
    }
    finally{if(live.current)pending(false);}
  }
  const wait=t("加载中…","Loading…");
  const notSelected=t("未选择","Not selected");
  const empty=!!account&&!loading&&!err&&!rows.length;
  return <Modal className="cloud-modal ops-default-dialog" title={title} close={close} dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
    {choice&&value&&<button className="secondary ghost ops-clear" disabled={saving} onClick={()=>edit(null)}>{t("清除模型","Clear model")}</button>}
    <button className="secondary ghost" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
    <button className="primary" disabled={!valid} onClick={submit}>{saving?<span className="cloud-spinner" aria-label={t("保存中","Saving")}/>:t("保存","Save")}</button>
  </>}>
    <div className="cloud-fields cloud-picker">
      <ModelField label={t("账号","Account")} value={account?.id} loading={reading&&!offline}
        placeholder={reading?wait:options.length?notSelected:t("无可用账号","No accounts available")}
        options={options.map(a=>[a.id,providerName(a),loginSlot(a)?a.provider:undefined])} disabled={saving||offline||reading||!!failure||(options.length===1&&!!account)} select={id=>{
          const next=options.find(a=>a.id===id);
          if(!next||next===account)return;
          if(key&&choice)drafts.current.set(key,choice);
          receive(undefined);retry(0);edit(drafts.current.get(directoryKey(next))??{account_id:id,model:""});
        }}/>
      <ModelField label={t("模型","Model")} value={model?.id} loading={loading} disabled={saving||!ready}
        placeholder={loading?choice?.model||wait:rows.length?notSelected:"—"} options={rows.map(m=>[m.id,m.id])} select={id=>{
          const next=rows.find(m=>m.id===id);
          if(next&&account&&next!==model)edit(modelSelection(account.id,next));
        }}/>
      <fieldset className="ops-effort" disabled={saving||!levels.length}>
        <legend>{t("思考强度","Thinking effort")}</legend>
        <div>{levels.length?levels.map(v=><label key={v}>
          <input type="radio" name="thinking" required value={v} checked={level===v}
            onChange={()=>{if(account&&model)edit(modelSelection(account.id,model,v));}}/>
          {thinkingLabel(v,lang)}
        </label>):<span>{loading?wait:unknown?t("暂时未知","Temporarily unknown"):model?t("不可调节","Not adjustable"):"—"}</span>}</div>
      </fieldset>
      {problem&&<div role="alert" className="cloud-error">{problem}
        {!offline&&(needAccount||unknown||empty)&&<button className="secondary" disabled={saving} onClick={needAccount?source.retry:()=>retry(x=>x+1)}>{empty?t("刷新","Refresh"):t("重试","Retry")}</button>}
      </div>}
      {saveError&&<div role="alert" className="cloud-error">{saveError}</div>}
    </div>
  </Modal>;
}

const intensity=(model?:CloudModel)=>supportedLevels({id:model?.id??"",supported_thinking_levels:model?.thinking});

export { ChatOverride, CloudModelSettings } from "./UserModels";

export function DefaultModels({client,lang,source,onProjection}:Pick<Panel,"client"|"lang"|"onProjection">&{source:ReturnType<typeof useCatalog>}){
  const t=cloudText(lang);
  const {catalog,failure,retry,offline}=source;
  const [dialog,open]=useState<"chat"|"exec">();
  const title=(role:"chat"|"exec")=>role==="chat"?t("系统默认对话","System default chat"):t("系统默认执行","System default execution");
  if(!catalog&&!failure&&!offline)return <span className="cloud-spinner"/>;
  return <div className="cloud-accounts">
    {!!failure&&<button className="secondary" disabled={offline} onClick={retry}>{t("重试","Retry")}</button>}
    {(["chat","exec"] as const).map(role=>{
      const value=catalog?.[role];
      const account=catalog?.accounts.find(a=>a.id===value?.account_id&&usable(a));
      const name=account?providerName(account):t("需重新选择","Choose again");
      return <button key={role} className="cloud-default" disabled={offline||!!failure} aria-label={title(role)}
        aria-describedby={`default-${role}`} onClick={()=>open(role)}>
        <span>{title(role)}<ChevronRight aria-hidden/></span>
        <span id={`default-${role}`}>
          {account&&<ProviderMark account={account}/>}
          <span>
            <strong title={value?.model}>{value?.model||t("未设置","Not set")}</strong>
            {value&&<small><bdi title={name}>{name}</bdi>
              {account&&value.thinking&&<span>{t("思考强度：","Thinking effort: ")}{thinkingLabel(value.thinking,lang)}</span>}
            </small>}
          </span>
        </span>
      </button>;
    })}
    {dialog&&<ModelPicker client={client} lang={lang} title={title(dialog)} source={source} value={catalog?.[dialog]} role={dialog}
      close={()=>open(undefined)} save={async value=>{
        await client.updateCloudPreferences(dialog==="chat"?{chat:value}:{exec:value});
        source.commit(dialog,value);
        source.cache.resetListing();
        source.retry();
        onProjection();
        return true;
      }}/>}
  </div>;
}
