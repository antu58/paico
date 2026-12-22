import { useContext, useEffect, useRef, useState } from "react";
import { Check, ChevronRight } from "lucide-react";
import {CloudDirectory, DirectoryContext, directoryKey, fresh, type Snapshot} from "../api/cloudDirectory";
import {cloudErrorCode,cloudErrorStatus,accountName,loginSlot,modelSelection,
  type CloudAccount,type CloudAgentsApi,type CloudCatalog,type CloudExecutionApi,type CloudModel,type CloudSelection} from "../api/cloudAgents";
import { supportedLevels, thinkingLabel } from "../api/agentModels";
import type { Lang } from "../preferences";
import { serviceMark, ServiceMark } from "./ServiceMark";
import { cloudError, cloudText } from "../api/cloudAgents";
import { Field, Modal, Section } from "./ui";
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
  const model=rows.find(m=>m.id===choice?.model);
  const levels=model?.thinking??[];
  const loading=!!key&&!offline&&!response&&(attempt>0||!fresh(snapshot));
  const locked=saving||offline||reading||!!failure;
  const ready=!!account&&!locked&&!loading&&!response?.error;
  const valid=draft===null ? !saving&&!offline : ready&&model&&(!choice?.thinking||levels.includes(choice.thinking));
  const err=failure||response?.error;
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
      }else if(key&&(cloudErrorStatus(e)===401||["CLOUD_ACCOUNT_NOT_FOUND","CLI_AUTH_REQUIRED"].includes(cloudErrorCode(e)??""))){
        receive({key,attempt,error:e});
      }else report(cloudError(e,lang));
    }
    finally{if(live.current)pending(false);}
  }
  const wait=t("加载中…","Loading…");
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
        {!offline&&(needAccount||response?.error||empty)?<button className="secondary" disabled={saving} onClick={needAccount?source.retry:()=>retry(x=>x+1)}>{empty?t("刷新","Refresh"):t("重试","Retry")}</button>
          :ready&&model&&!levels.length&&choice?.thinking&&<button className="secondary" onClick={()=>edit(modelSelection(account!.id,model))}>{t("恢复默认","Use default")}</button>}
      </div>}
      {saveError&&<div role="alert" className="cloud-error">{saveError}</div>}
      {choice&&value&&(!role||!catalog?.[`${role}_inherited`])&&<button className="secondary" disabled={saving} onClick={()=>edit(null)}>{role&&catalog?.chat_inherited===undefined?t("清除","Clear"):t("跟随默认","Follow default")}</button>}
    </div>
  </Modal>;
}

type ModelList = Partial<Record<string,CloudModel[]|null>>;
type Source = ReturnType<typeof useCatalog>;

// Only read the active selection on the detail page. The open picker resolves
// each available model with its own account, including equal IDs across providers.
function useUserModels(client:CloudExecutionApi,{catalog,offline,reading,failure}:Source,all:boolean){
  const [attempt,refresh]=useState(0);
  const [result,set]=useState<{catalog:CloudCatalog;rows:ModelList}>();
  const active=catalog?.exec_inherited?undefined:catalog?.exec?.account_id;
  const accounts=catalog?.accounts.filter(a=>a.status==="ready"&&(all||a.id===active))??[];
  useEffect(()=>{
    if(offline||!catalog||reading||failure)return;
    const abort=new AbortController();
    set({catalog,rows:{}});
    for(const account of accounts){
      const receive=(rows:CloudModel[]|null)=>{
        if(!abort.signal.aborted)set(previous=>({catalog,rows:{...previous?.rows,[account.id]:rows}}));
      };
      client.cloudModels(account.id,abort.signal,all&&attempt>0).then(data=>{
        receive(data.id===account.id&&Array.isArray(data.models)?data.models:null);
      },()=>receive(null));
    }
    return ()=>abort.abort();
  },[client,catalog,offline,reading,failure,all,active,attempt]);
  const rows=!reading&&!failure&&catalog&&result?.catalog===catalog?result.rows:{};
  return {accounts,rows,refresh:()=>refresh(n=>n+1)};
}

const intensity=(model?:CloudModel)=>supportedLevels({id:model?.id??"",supported_thinking_levels:model?.thinking});
function modelSource(account:CloudAccount,accounts:CloudAccount[]){
  const name=displayName(account)||account.provider;
  const same=accounts.filter(a=>a.status==="ready"&&(displayName(a)||a.provider)===name);
  return same.length>1?name+" "+(same.indexOf(account)+1):name;
}
const follow=(lang:Lang)=>lang==="zh"?"跟随平台推荐":"Follow platform recommendation";
type UserPickerProps = {
  lang:Lang; title:string; source:Source; models:ReturnType<typeof useUserModels>;
  value:CloudSelection|null|undefined; close:()=>void;save:(next:CloudSelection|null)=>Promise<boolean>;
};
function UserModelPicker({lang,title,source,models,value,close,save}:UserPickerProps){
  const t=cloudText(lang);
  const {reading,offline,failure}=source;
  const {accounts,rows,refresh}=models;
  const [draft,set]=useState<CloudSelection|null>();
  const [saving,pending]=useState(false);
  const [error,report]=useState("");
  const drafts=useRef(new Map<string,CloudSelection>());
  const choice=draft===undefined?value:draft;
  const selected=choice?rows[choice.account_id]?.find(m=>m.id===choice.model):undefined;
  const levels=intensity(selected);
  const loading=reading||accounts.some(a=>rows[a.id]===undefined);
  const partial=accounts.some(a=>rows[a.id]===null);
  const locked=!!(offline||failure||reading||saving);
  const unavailable=choice===undefined||!!choice&&!selected;
  const invalid=!!choice?.thinking&&!levels.includes(choice.thinking);
  const valid=!locked&&(choice===null?value!==null:!!selected&&!invalid);
  const all=accounts.flatMap(a=>(rows[a.id]??[]).map(m=>({account:a,model:m})));
  const counts=new Map<string,number>();
  for(const {model} of all)counts.set(model.id,(counts.get(model.id)??0)+1);
  const problem=offline?t("已离线，连接后重试","Offline. Reconnect to retry.")
    :failure?t("模型加载失败","Failed to load models")
    :reading?""
    :partial?all.length?t("部分模型未能加载","Some models could not be loaded"):t("模型加载失败","Failed to load models")
    :loading?""
    :!all.length?t("暂无可用模型","No models available")
    :unavailable?t("原模型已不可用，请重新选择","Model unavailable. Choose another.")
    :invalid?t("原思考强度已不可用，请重新选择","Thinking level unavailable. Choose again."):"";
  function edit(next:CloudSelection|null){
    if(choice)drafts.current.set(JSON.stringify([choice.account_id,choice.model]),choice);
    set(next);report("");
  }
  async function submit(){
    if(!valid)return;
    pending(true);report("");
    try {
      if(await save(selected&&choice?modelSelection(choice.account_id,selected,choice.thinking):null))close();
    } catch(e) {
      const invalid=cloudErrorCode(e)==="INVALID_CLOUD_SELECTION";
      report(invalid?t("可用模型已变化，请重新选择。","Available models changed. Choose again."):cloudError(e,lang));
      if(invalid)refresh();
      else if(["CLOUD_ACCOUNT_CHANGED","CLOUD_ACCOUNT_NOT_FOUND","CLI_AUTH_REQUIRED"].includes(cloudErrorCode(e)??""))source.retry();
    } finally { pending(false); }
  }
  return <Modal className="cloud-modal user-model" title={title} close={close} dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
    <button className="secondary ghost" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
    <button className="primary" disabled={!valid} onClick={submit}>{saving?t("保存中…","Saving…"):t("保存","Save")}</button>
  </>}>
    <div className="cloud-picker">
      <div className="user-model-list">
        <button disabled={locked} aria-pressed={choice===null} onClick={()=>edit(null)}>
          {follow(lang)}{choice===null&&<Check size={17}/>}
        </button>
        {all.map(({account,model})=>{
          const key=JSON.stringify([account.id,model.id]);
          const checked=choice?.account_id===account.id&&choice.model===model.id;
          return <button key={key} disabled={locked} aria-pressed={checked}
            onClick={()=>{
              if(!checked)edit(drafts.current.get(key)??modelSelection(account.id,model));
              else if(invalid)edit(modelSelection(account.id,model));
            }}>
            <bdi>{model.id}</bdi>
            {(counts.get(model.id)??0)>1&&<small>{modelSource(account,accounts)}</small>}
            {checked&&<Check size={17}/>}
          </button>;
        })}
      </div>
      {loading&&!offline&&<div className="cloud-status" role="status"><span className="cloud-spinner"/>{t("加载中…","Loading…")}</div>}
      {problem&&<div className="cloud-error" role="alert">{problem}
        {!offline&&(!!failure||partial||!all.length||unavailable)&&<button className="secondary" disabled={saving} onClick={failure||!accounts.length?source.retry:refresh}>{t("重试","Retry")}</button>}
        {invalid&&selected&&choice&&!levels.length&&<button className="secondary" disabled={locked} onClick={()=>edit(modelSelection(choice.account_id,selected))}>{t("恢复默认","Use default")}</button>}
      </div>}
      <h3>{t("思考强度","Thinking effort")}</h3>
      <div className="user-model-levels">
        {choice&&selected&&levels.length?["",...levels].map(level=>
          <button key={level} disabled={locked} aria-pressed={(choice.thinking??"")===level}
            onClick={()=>edit(modelSelection(choice.account_id,selected,level))}>{level?thinkingLabel(level,lang):t("默认","Default")}</button>
        ):<span>{choice===null?follow(lang):selected?t("不支持","Not supported"):"—"}</span>}
      </div>
      {error&&!problem&&<div role="alert" className="cloud-error">{error}</div>}
    </div>
  </Modal>;
}

type UserChat = Pick<UserPickerProps,"lang"|"title"|"save">&{client:CloudExecutionApi;value?:CloudSelection|null;disabled?:boolean;revision:number};
export function ChatOverride(props:UserChat){
  const {lang,title,value,disabled}=props;
  const [open,show]=useState(false);
  return <>
    <button className="cloud-choice" disabled={disabled} onClick={()=>show(true)}><span>{title}</span><small>{value?value.model+(value.thinking?" · "+thinkingLabel(value.thinking,lang):""):follow(lang)}</small><ChevronRight size={15}/></button>
    {open&&<OverrideDialog {...props} close={()=>show(false)}/>}
  </>;
}
function OverrideDialog({client,revision,disabled,value,lang,save,close}:UserChat&{close:()=>void}){
  const source=useCatalog(client,revision,disabled);
  const models=useUserModels(client,source,true);
  return <UserModelPicker {...{source,models,lang,save,close}} title={cloudText(lang)("对话模型","Chat model")} value={value??null}/>;
}

export function CloudModelSettings({client,lang,offline,onProjection,revision}:Omit<Panel,"client">&{client:CloudExecutionApi}){
  const source=useCatalog(client,revision,offline);
  const {catalog,reading,failure,retry}=source;
  const [open,show]=useState(false);
  const models=useUserModels(client,source,open);
  const t=cloudText(lang);
  const title=t("执行模型","Execution model");
  const value=catalog?.exec_inherited?null:catalog?.exec??undefined;
  const account=models.accounts.find(a=>a.id===value?.account_id);
  const selected=value?models.rows[value.account_id]?.find(m=>m.id===value.model):undefined;
  const levels=intensity(selected);
  const loading=t("加载中…","Loading…");
  const unavailable=t("需重新选择","Choose again");
  const rows=value&&models.rows[value.account_id];
  const name=offline||failure?"—":reading?loading:
    value===null?catalog?.exec?follow(lang):t("暂无平台推荐","No platform recommendation"):
    !value||!account||rows&&!selected?unavailable:value.model+" · "+modelSource(account,catalog?.accounts??[]);
  const strength=offline||failure?"—":reading?loading:!catalog?.exec?"—":
    value===null?t("默认","Default"):account&&rows===undefined?loading:
    !selected?"—":!levels.length?t("不支持","Not supported"):!value?.thinking?t("默认","Default"):
    levels.includes(value.thinking)?thinkingLabel(value.thinking,lang):unavailable;
  const locked=!!(offline||failure||reading);
  const live=useRef(false);
  useEffect(()=>{live.current=true;return ()=>{live.current=false;};},[]);
  function edit(){retry();show(true);}
  return <Section title={t("执行设置","Execution settings")}>
    <div className="cloud-execution">
      <button className="cloud-choice" disabled={locked} aria-label={title} onClick={edit}><span>{title}</span><small title={name}>{name}</small><ChevronRight size={15}/></button>
      <button className="cloud-choice" disabled={locked||!levels.length} onClick={edit}><span>{t("思考强度","Thinking effort")}</span><small>{strength}</small>{!!levels.length&&<ChevronRight size={15}/>}</button>
      {!open&&!offline&&(!!failure||!!value&&rows===null)&&<div className="cloud-error" role="alert">{t("模型加载失败","Failed to load models")} <button className="secondary" onClick={retry}>{t("重试","Retry")}</button></div>}
    </div>
    {open&&<UserModelPicker {...{lang,title,source,models,value}} close={()=>show(false)} save={async exec=>{
      await client.updateCloudPreferences({exec});
      if(!live.current)return false;
      source.cache.resetListing();
      retry();
      onProjection();
      return true;
    }}/>}
  </Section>;
}
export function DefaultModels({client,lang,source,onProjection,system=false}:Pick<Panel,"client"|"lang"|"onProjection">&{source:ReturnType<typeof useCatalog>;system?:boolean}){
  const t=cloudText(lang);
  const {catalog,failure,retry,offline}=source;
  const [dialog,open]=useState<"chat"|"exec">();
  const title=(role:"chat"|"exec")=>role==="chat"?t("默认对话模型","Default chat model"):t("默认执行模型","Default execution model");
  if(!catalog&&!failure&&!offline)return <span className="cloud-spinner"/>;
  return <div className="cloud-accounts">
    {!!failure&&<button className="secondary" disabled={offline} onClick={retry}>{t("重试","Retry")}</button>}
    {(["chat","exec"] as const).map(role=>{
      const value=catalog?.[role];
      const account=catalog?.accounts.find(a=>a.id===value?.account_id&&usable(a));
      const name=account?displayName(account):value?t("需重新选择","Choose again"):t("未设置","Not set");
      const heading=system
        ?role==="chat"?t("系统默认对话","System default chat"):t("系统默认执行","System default execution")
        :role==="chat"?t("默认对话","Default chat"):t("默认执行","Default execution");
      return <Section key={role} title={heading+(value&&catalog?.[`${role}_inherited`]?t(" · 跟随默认"," · Following default"):"")}>
        <button className="cloud-default cloud-choice" disabled={offline||!!failure} aria-label={title(role)}
          aria-describedby={`default-${role}`} onClick={()=>open(role)}>
          <span id={`default-${role}`}>
            <span>{t("账号","Account")}<bdi title={name}>{name}</bdi></span>
            <span>{t("模型","Model")}<bdi title={value?.model}>{value?.model||t("未设置","Not set")}</bdi></span>
          </span>
          <ChevronRight size={16}/>
        </button>
      </Section>;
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
