import {useContext, useEffect, useLayoutEffect, useRef, useState} from "react";
import {Box, Check, ChevronDown, ChevronRight, KeyRound, Search} from "lucide-react";
import {CloudDirectory, DirectoryContext, directoryKey, fresh, type Snapshot} from "../api/cloudDirectory";
import {checkExecution, cloudError, cloudErrorStatus, cloudText, type AgentChange, type ExecutionAgent,
  type CloudSelection, type CloudExecutionApi, type EffectiveModel,
  type CloudModel, type CloudThinking, type CloudAccount} from "../api/cloudAgents";
import {isThinkingLevel, thinkingLabel} from "../api/agentModels";
import type {Lang} from "../preferences";
import {ServiceMark} from "./ServiceMark";
import {CloudAgentList} from "./CloudAgentList";
import {Modal} from "./ui";
import {Popover} from "./overlays";
import "./cloud-models.css";

type Props={client:CloudExecutionApi;lang:Lang;revision:number;offline?:boolean};
type Chat=Props&{botId:string;phone?:boolean;save:(selection:CloudSelection)=>Promise<boolean>};
type Execution=Props&{onProjection:()=>void};

function Mark({kind}:{kind?:string}){
  const provider=kind==="oauth_google"?"google":kind==="oauth_openai"?"openai-codex":kind==="oauth_github_copilot"?"github":undefined;
  return provider?<ServiceMark provider={provider}/>:kind==="api_key"?<KeyRound size={19}/>:<Box size={19}/>;
}

function levelOf(thinking?:CloudThinking){
  return thinking?.state==="auto"||thinking?.state==="explicit"?thinking.value:undefined;
}

export function ChatOverride(props:Chat){return <Choice key={props.botId} {...props}/>;}
export function CloudModelSettings({client,lang,revision,offline,onProjection}:Execution){
  const t=cloudText(lang);
  const [cache]=useState(()=>new CloudDirectory());
  const [agents,setAgents]=useState<ExecutionAgent[]>();
  const [editing,edit]=useState<string>();
  const [attempt,retry]=useState(0);
  const [read,finish]=useState<{revision:number;attempt:number;failed:boolean}>();
  const [saving,setSaving]=useState(false);
  const [error,report]=useState("");
  const live=useRef(false);
  const writing=useRef(false);
  useEffect(()=>{
    live.current=true;
    return ()=>{live.current=false;cache.reset();};
  },[cache]);
  const reload=()=>retry(n=>n+1);
  const reading=!read||read.revision!==revision||read.attempt!==attempt;
  const failed=!!offline||!!read?.failed;
  useEffect(()=>{
    if(offline){finish(undefined);return;}
    const controller=new AbortController();
    const {signal}=controller;
    client.executionAgents(signal).then(checkExecution).then(rows=>{
      if(signal.aborted)return;
      setAgents(rows);
      finish({revision,attempt,failed:false});
    },()=>{
      if(!signal.aborted)finish({revision,attempt,failed:true});
    });
    return ()=>controller.abort();
  },[client,revision,attempt,offline]);
  async function write(change:AgentChange){
    if(writing.current||failed||reading)return false;
    writing.current=true;setSaving(true);report("");
    try{
      await client.updateExecutionAgent(change);
      if(live.current){reload();onProjection();}
      return true;
    }finally{
      writing.current=false;
      if(live.current)setSaving(false);
    }
  }
  const primary=agents?.find(a=>a.is_default)?.id;
  function apply(enabled:string[],next?:string){
    const changed=agents?.find(a=>a.enabled!==enabled.includes(a.id));
    if(!changed&&!next)return;
    const action:AgentChange=changed?{account_id:changed.id,enabled:!changed.enabled,
      ...(changed.is_default&&(next?{next_default_id:next}:{confirm_disable_all:true}))}:{account_id:next!,is_default:true};
    void write(action).catch(e=>{
      if(!live.current)return;
      report(cloudErrorStatus(e)===409?t("智能体已更改，请重新确认。","Agents changed. Review and try again."):cloudError(e,lang));
      reload();
    });
  }
  const rows=agents?.map(a=>{
    const level=levelOf(a.thinking);
    const effort=a.status==="invalid"?t("模型已失效","Model unavailable"):a.status==="unverified"?t("暂时无法核实","Could not verify"):
      level&&isThinkingLevel(level)?thinkingLabel(level,lang):a.thinking.state==="unsupported"?t("不可调节","Not adjustable"):
      a.thinking.state==="provider_default"?t("请选择","Choose a level"):t("暂时未知","Unknown");
    return {id:a.id,name:a.display_name,enabled:a.enabled,model:a.model||t("暂无模型","No model"),effort,mark:<Mark kind={a.kind}/>};
  });
  const agent=agents?.find(a=>a.id===editing);
  return <>
    <CloudAgentList lang={lang} rows={rows} defaultId={primary} failed={failed} busy={saving||reading&&!offline}
      retry={reload} edit={edit} apply={apply}/>
    {error&&<div role="alert" className="cloud-error">{error}</div>}
    {editing&&<AgentModelPicker fixedSource={editing} client={client} lang={lang} cache={cache}
      title={agent?.display_name??t("执行模型","Execution model")}
      target={agent&&{...agent,account_id:agent.id,source_kind:agent.kind,source_display_name:agent.display_name,inherited:false}}
      accounts={agent?[{id:agent.id,provider:agent.kind,kind:agent.kind,display_name:agent.display_name,status:"ready"}]:[]}
      version={revision+"-"+attempt} reading={reading&&!offline} failed={failed} offline={offline}
      reload={reload} close={()=>edit(undefined)} save={write} saved={()=>edit(undefined)}/>}
  </>;
}

function Choice(props:Chat){
  const {client,lang,revision,offline,botId:bot}=props;
  const t=cloudText(lang);
  const title=t("对话模型","Chat model");
  const shared=useContext(DirectoryContext);
  const [local]=useState(()=>new CloudDirectory());
  const cache=shared??local;
  const [open,show]=useState(false);
  const [attempt,refresh]=useState(0);
  const [read,setRead]=useState<{failed:boolean;revision:number;attempt:number}>();
  const summary=cache.summary(bot);
  const catalog=summary?.catalog;
  const target=catalog?.effective_bot_chat;
  const pending=read?.revision!==revision||read.attempt!==attempt;
  const failed=offline||(!pending&&read.failed);
  useEffect(()=>{
    if(offline)return;
    let active=true;
    const done=(failed:boolean)=>{if(active)setRead({failed,revision,attempt});};
    cache.effective(client,bot).then(()=>done(false),()=>done(true));
    return ()=>{active=false;};
  },[cache,client,bot,revision,offline,attempt]);
  useEffect(()=>{
    if(!summary)return;
    // Expire the presentation without polling in the background.
    const timer=setTimeout(()=>setRead(old=>old&&{...old,failed:true}),Math.max(1,300_001-performance.now()+summary.at));
    return ()=>clearTimeout(timer);
  },[summary]);
  function reload(){
    cache.expire(bot);
    refresh(n=>n+1);
  }
  const wait=t("加载中…","Loading…");
  const empty=t("暂无可用模型","No models available");
  const unavailable=t("原选择已不可用，请重新选择","Selection unavailable. Choose again.");
  const retry=t("读取失败，重试","Could not load. Retry");
  const value=levelOf(target?.thinking);
  const strength=value&&isThinkingLevel(value)?thinkingLabel(value,lang)
    :target?.thinking.state==="unsupported"?t("不可调节","Not adjustable")
    :target?.thinking.state==="provider_default"?t("请选择","Choose a level"):t("暂时未知","Unknown");
  const caption=target?.source_display_name&&target.model?target.source_display_name+" · "+target.model:
    failed?retry:!target?wait:target.status==="invalid"?unavailable:empty;
  const detail=target?.status==="ready"?t("思考强度","Thinking effort")+"　"+strength:
    target?.status==="invalid"&&target.model?unavailable:"";
  return <>
    <button className="cloud-choice effective-model" aria-label={title} aria-description={[caption,detail].join(" ")} onClick={()=>{
      if(!fresh(summary)||failed)refresh(n=>n+1);
      show(true);
    }}>
      <Mark kind={target?.source_kind}/>
      <span className="effective-detail">
        {"phone" in props&&props.phone&&<strong>{title}</strong>}
        <bdi>{caption}</bdi>
        {detail&&<small>{detail}</small>}
        {target&&failed&&<small>{offline?t("已离线","Offline"):t("暂时无法核实","Could not verify")}</small>}
      </span>
      <ChevronRight size={15}/>
    </button>
    {open&&<Picker client={client} bot={bot} lang={lang} title={title} cache={cache}
      target={target} accounts={catalog?.accounts??[]} version={catalog?.catalog_revision}
      reading={pending&&!offline} failed={!!failed} offline={offline} reload={reload}
      close={()=>show(false)} save={async selection=>{
        if(!await props.save(selection))return false;
        reload();
        return true;
      }} saved={()=>show(false)}/>}
  </>;
}

type PickerProps=Omit<Props,"revision">&{
  bot:string;title:string;cache:CloudDirectory;target?:EffectiveModel;accounts:CloudAccount[];version?:string;
  fixedSource?:string;
  reading:boolean;failed:boolean;reload:()=>void;close:()=>void;
  save:(selection:CloudSelection)=>Promise<boolean>;saved:()=>void;
};

export function AgentModelPicker(props:Omit<PickerProps,"bot"|"fixedSource">&{fixedSource:string}){
  return <Picker key={props.fixedSource} {...props} bot="" target={props.target?.account_id===props.fixedSource?props.target:undefined}/>;
}

function Picker({client,lang,title,cache,bot,target,accounts,version,reading,failed,offline,reload,close,save,saved,fixedSource}:PickerProps){
  const t=cloudText(lang);
  const anchor=useRef<HTMLButtonElement>(null);
  const [menu,expand]=useState(false);
  const [search,filter]=useState("");
  const [saving,pending]=useState(false);
  const [error,report]=useState("");
  const [attempt,retry]=useState(0);
  const force=useRef(false);
  const reconciled=useRef(false);
  const [draft,set]=useState<{choice:CloudSelection;base:string}>();
  const drafts=useRef(new Map<string,CloudSelection>());
  const live=useRef(true);
  useEffect(()=>{live.current=true;return ()=>{live.current=false;};},[]);
  const base=JSON.stringify([target?.status,target?.inherited,target?.account_id,target?.model,target?.thinking.state,target?.thinking.value]);
  const conflict=draft&&draft.base!==base;
  const options=accounts.filter(a=>a.status==="ready"&&a.kind&&a.display_name&&(fixedSource===undefined||a.id===fixedSource));
  const choice=draft?.choice??{account_id:fixedSource??target?.account_id??"",model:target?.model??"",thinking:target?.status==="ready"?levelOf(target.thinking):undefined};
  const account=options.find(a=>a.id===choice.account_id);
  const purpose=bot?"chat":"exec";
  const key=account&&directoryKey({...account,revision:version,purpose});
  const [result,receive]=useState<{key:string;attempt:number;snapshot?:Snapshot;error?:boolean}>();
  const locked=reading||failed||saving;
  useEffect(()=>{
    if(!account||!key||reading||failed)return;
    let active=true;
    const request=cache.models(client,{...account,revision:version,purpose},force.current);
    force.current=false;
    request.then(snapshot=>{
      if(!active)return;
      reconciled.current=false;
      receive({key,attempt,snapshot});
    },error=>{
      if(!active)return;
      receive({key,attempt,error:true});
      if(fixedSource&&!reconciled.current&&[404,409].includes(cloudErrorStatus(error)??0)){
        reconciled.current=true;
        reload();
      }
    });
    return ()=>{active=false;};
  },[cache,client,account,key,version,purpose,reading,failed,attempt]);
  const current=result?.key===key&&result?.attempt===attempt?result:undefined;
  const snapshot=current?.snapshot??(key?cache.snapshot(key):undefined);
  const [expired,expire]=useState<Snapshot>();
  useEffect(()=>{
    if(!snapshot)return;
    const timer=setTimeout(()=>expire(snapshot),Math.max(1,300_001-performance.now()+snapshot.at));
    return ()=>clearTimeout(timer);
  },[snapshot]);
  const rows=snapshot&&snapshot!==expired?snapshot.rows:[];
  const model=rows.find(m=>m.id===choice.model);
  const activeRow=useRef<HTMLButtonElement>(null);
  useLayoutEffect(()=>{
    const item=activeRow.current;
    const list=item?.parentElement;
    if(!list||!item)return;
    if(item.offsetTop<list.scrollTop||item.offsetTop+item.offsetHeight>list.scrollTop+list.clientHeight)
      list.scrollTop=item.offsetTop-(list.clientHeight-item.offsetHeight)/2;
  },[key,model?.id,search]);
  const levels=model?.thinking?.filter(isThinkingLevel)??[];
  const capability=bot?model?.chat_thinking:model?.exec_thinking;
  const fixed=!model?.thinking?.length&&(capability?.state==="unsupported"||capability?.state==="auto"&&capability.value==="off");
  const unknown=model&&!fixed&&(!levels.length||!capability||!["auto","explicit","provider_default"].includes(capability.state));
  const thinking=levels.find(level=>level===choice.thinking);
  const loading=!!key&&!current;
  const blocked=locked||loading||current?.error||!snapshot||expired===snapshot;
  const valid=!blocked&&!!model&&!unknown&&(fixed||!!thinking)&&!conflict&&
    (!!draft||target?.thinking.state==="auto"&&!!thinking);
  const problem=offline?t("已离线，连接后重试","Offline. Reconnect to retry.")
    :failed||current?.error||snapshot&&expired===snapshot?t("模型加载失败","Failed to load models")
    :reading||loading?""
    :!options.length||account&&!rows.length?t("暂无可用模型","No models available")
    :choice.model&&!model?t("原模型已不可用，请重新选择","Model unavailable. Choose another.")
    :unknown?t("暂时无法确认思考强度","Could not verify thinking effort")
    :model&&!fixed&&!thinking?t("请选择思考强度","Choose a thinking level")
    :conflict?t("设置已更改，请确认你的选择","Settings changed. Confirm your choice."):"";
  const canRetry=!offline&&(failed||current?.error||unknown||!options.length||account&&!rows.length||snapshot&&expired===snapshot);
  function edit(next:CloudSelection){
    if(choice.model)drafts.current.set(JSON.stringify([choice.account_id,choice.model]),choice);
    set({choice:next,base});report("");
  }
  function select(row:CloudModel){
    if(row===model){edit(choice);return;}
    const stored=drafts.current.get(JSON.stringify([choice.account_id,row.id]));
    const level=target?.account_id===choice.account_id&&target.model===row.id
      ? target.status==="ready"?levelOf(target.thinking):undefined
      : levelOf(bot?row.chat_thinking:row.exec_thinking);
    edit(stored??{account_id:choice.account_id,model:row.id,thinking:row.thinking?.find(l=>l===level&&isThinkingLevel(l))});
  }
  function refresh(){reconciled.current=false;force.current=true;retry(n=>n+1);reload();}
  async function submit(){
    if(!valid||!model)return;
    const latest=cache.summary(bot);
    if((!fixedSource&&!fresh(latest))||!fresh(snapshot)){
      report(t("正在重新核实，请确认后保存。","Checking again. Review before saving."));
      reload();
      return;
    }
    pending(true);report("");
    try{
      const ok=await save({account_id:choice.account_id,model:model.id,...(!fixed&&{thinking})});
      if(!live.current)return;
      if(ok)saved();
      else{report(t("无法保存，请重试。","Could not save. Try again."));refresh();}
    }catch(e){
      if(live.current){report(cloudError(e,lang));refresh();}
    }finally{if(live.current)pending(false);}
  }
  const source=t("来源","Source");
  const filtered=rows.filter(row=>row.id.toLowerCase().includes(search.trim().toLowerCase()));
  return <Modal title={title} className="cloud-modal user-model" close={menu?()=>expand(false):close}
    dismissible={!saving} closeLabel={t("关闭","Close")} footer={<>
      <button disabled={saving} className="secondary ghost" onClick={close}>{t("取消","Cancel")}</button>
      <button disabled={!valid} className="primary" onClick={submit}>{saving?t("保存中…","Saving…"):t("保存","Save")}</button>
    </>}>
    <div className="cloud-picker">
      {fixedSource===undefined&&<>
      <h3>{source}</h3>
      <button ref={anchor} className="user-source" aria-haspopup="menu" aria-expanded={menu}
        disabled={locked||!options.length} onClick={()=>expand(!menu)}>
        {account&&<Mark kind={account.kind}/>}<bdi>{account?.display_name??t("请选择来源","Choose a source")}</bdi><ChevronDown size={16}/>
      </button>
      {menu&&<div className="source-dismiss" aria-hidden="true"/>}
      {menu&&<Popover className="user-sources" anchor={anchor} placement="below-start" label={source} close={()=>expand(false)}>
        <div role="menu" aria-label={source} onKeyDown={e=>{
          if(e.key!=="ArrowUp"&&e.key!=="ArrowDown")return;
          e.preventDefault();
          const items=[...e.currentTarget.querySelectorAll<HTMLButtonElement>("button:enabled")];
          const index=items.indexOf(e.target as HTMLButtonElement);
          items[(index+items.length+(e.key==="ArrowUp"?-1:1))%items.length]?.focus();
        }}>{options.map(a=><button key={a.id} role="menuitemradio" disabled={locked} aria-checked={account===a}
          onClick={()=>{
            expand(false);anchor.current?.focus();
            if(account===a)return;
            filter("");force.current=false;retry(0);edit({account_id:a.id,model:""});
          }}><Mark kind={a.kind}/><bdi>{a.display_name}</bdi>{account===a&&<Check size={17}/>}</button>)}</div>
      </Popover>}
      </>}
      <h3>{t("模型","Model")}</h3>
      {rows.length>4&&<label className="user-search"><Search size={16}/><input type="search" value={search} disabled={saving}
        aria-label={t("搜索模型","Search models")} placeholder={t("搜索模型","Search models")} onChange={e=>filter(e.target.value)}/></label>}
      <div className="user-model-list">
        {filtered.map(row=><button key={row.id} ref={row===model?activeRow:null} aria-pressed={row===model} disabled={!!blocked} onClick={()=>select(row)}>
          <bdi>{row.id}</bdi>{row===model&&<Check size={17}/>}</button>)}
        {rows.length>0&&!filtered.length&&<span>{t("没有匹配的模型","No matching models")}</span>}
      </div>
      {(reading||loading&&!failed)&&<div className="cloud-status" role="status"><span className="cloud-spinner"/>{t("加载中…","Loading…")}</div>}
      <h3>{t("思考强度","Thinking effort")}</h3>
      <div className="user-model-levels">
        {levels.length&&!unknown?levels.map(level=><button key={level} aria-pressed={thinking===level} disabled={!!blocked}
          onClick={()=>edit({...choice,thinking:level})}>{thinkingLabel(level,lang)}</button>):
          <span>{fixed?t("不可调节","Not adjustable"):model?t("暂时未知","Unknown"):t("请先选择模型","Choose a model first")}</span>}
      </div>
      {problem&&<div className="cloud-error" role="alert">{problem}
        {canRetry?<button className="secondary" disabled={saving} onClick={refresh}>{t("重试","Retry")}</button>:
         conflict&&model&&<button className="secondary" disabled={!!blocked} onClick={()=>edit(choice)}>{t("保留选择","Keep choice")}</button>}
      </div>}
      {error&&!problem&&<div className="cloud-error" role="alert">{error}</div>}
    </div>
  </Modal>;
}
