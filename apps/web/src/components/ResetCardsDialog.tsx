import {Ticket} from "lucide-react";
import {useEffect,useRef,useState} from "react";
import {api} from "../api";
import {authIdentity} from "../api/auth";
import type {AgentQuota,ResetCredit,ResetCredits,ResetCreditOutcome} from "../api/models";
import {AgentQuotaLine} from "./NodeTelemetry";
import {DialogActions,Modal} from "./overlays";
import {useToast} from "./Toast";

type Lang="zh"|"en";
const messages:Record<ResetCreditOutcome,[string,string]>={
  reset:["Codex 额度已重置","Codex quota reset"],
  nothingToReset:["当前额度无需重置","Your quota does not need resetting."],
  noCredit:["暂无可用重置卡","No reset cards available"],
  alreadyRedeemed:["该重置卡已使用","This reset card has already been used."],
};
function usable(card:ResetCredit){
  return !!card.id&&card.status==="available"&&card.reset_type==="codexRateLimits"&&
    (card.expires_at==null||card.expires_at*1000>Date.now());
}
function identity(){return api.mode==="remote"?authIdentity():"";}

export function ResetCardsDialog({nodeId,agentId,device,lang,quota,close,onQuota,pending}:{
  pending?:boolean;
  nodeId:string;agentId:string;device:string;lang:Lang;quota?:AgentQuota;close:()=>void;onQuota:(quota:AgentQuota)=>void;
}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const {show}=useToast();
  const [owner]=useState(identity);
  const [data,setData]=useState<ResetCredits>();
  const [selected,select]=useState<string|null>(null);
  const [confirm,setConfirm]=useState(false);
  const [using,setUsing]=useState(false);
  const [message,setMessage]=useState("");
  const [revision,reload]=useState(0);
  const [now,tick]=useState(Date.now);
  const attempts=useRef(new Map<string|null,string>());
  const busy=useRef(false),live=useRef(false),quotaRef=useRef(onQuota);
  quotaRef.current=onQuota;
  const current=()=>live.current&&owner===identity();
  const retry=()=>{setMessage("");setData(undefined);reload(n=>n+1);};
  function failure(error:unknown,submitting=false) {
    const code=error instanceof Error&&"code" in error&&error.code||String(error);
    if(String(code).includes("CODEX_RESET_BUSY"))return t("正在处理其他重置卡请求，请稍后再查看。","Another reset is in progress. Check again shortly.");
    if(submitting&&error instanceof Error&&"status" in error&&[400,401,403,404].includes(Number(error.status)))
      return t("未能使用重置卡，请检查设备和登录状态。","Could not use the card. Check the device and sign-in.");
    if(submitting)return t("暂时无法确认使用结果。请先刷新查看，不要重复使用。","Result unknown. Check again before using another card.");
    return String(code).includes("CODEX_RESET_OFFLINE")?t("设备已离线，请连接后重试。","The device is offline. Reconnect and try again."):
      t("暂时无法读取重置卡，请检查电脑连接和登录状态。","Could not read reset cards. Check the connection and sign-in.");
  }
  useEffect(()=>{
    const control=new AbortController();
    live.current=true;
    if(owner===identity())void api.resetCredits(nodeId,agentId,control.signal).then(value=>{
      if(control.signal.aborted||!current())return;
      setData(value);
      select(value.credits?.find(usable)?.id??null);
      if(value.quota)quotaRef.current(value.quota);
    }).catch(error=>{if(!control.signal.aborted&&current())setMessage(failure(error));});
    return()=>{live.current=false;control.abort();};
  },[nodeId,agentId,revision]);
  const cards=data?.credits??[];
  const chosen=cards.find(c=>c.id===selected);
  const allowed=!pending&&!!data&&data.available_count>0&&(data.credits===null||!!chosen&&usable(chosen));
  useEffect(()=>{
    const next=Math.min(...cards.map(c=>(c.expires_at??0)*1000).filter(expires=>expires>now));
    if(!Number.isFinite(next))return;
    const timer=setTimeout(()=>tick(Date.now()),Math.min(2147483647,Math.max(1,next-Date.now())));
    return()=>clearTimeout(timer);
  },[data,now]);
  async function consume(){
    if(!confirm||!current()||busy.current||!allowed||chosen&&!usable(chosen))return;
    const key=attempts.current.get(selected)??crypto.randomUUID();
    attempts.current.set(selected,key);
    busy.current=true;setConfirm(false);setUsing(true);
    try {
      const result=await api.consumeResetCredit(nodeId,agentId,selected,key);
      if(!current())return;
      attempts.current.delete(selected);
      if(result.quota)quotaRef.current(result.quota);
      const text=messages[result.outcome][lang==="zh"?0:1];
      if(result.outcome==="reset"){
        close();
        show(text,{tone:"success"});
        // The runner normally includes a fresh snapshot. A missing reread
        // cannot invalidate a successful redemption.
        if(!result.quota)void api.resetCredits(nodeId,agentId).then(value=>{
          if(owner===identity()&&value.quota)quotaRef.current(value.quota);
        }).catch(()=>{});
      }else{
        setMessage(text);setData(undefined);
      }
    }catch(error){
      if(current()){setMessage(failure(error,true));setData(undefined);}
    }finally{busy.current=false;setUsing(false);}
  }
  const date=(value:number,dateStyle:"medium"|"long"="long")=>new Date(value*1000).toLocaleDateString(lang==="zh"?"zh-CN":"en-US",{dateStyle});
  const closeLabel=t("关闭","Close");
  return <>
    <Modal title={t("Codex 重置卡","Codex reset cards")} className="maintenance-modal reset-cards-modal" close={close} closeLabel={closeLabel} dismissible={!using}
      footer={message?<button className="secondary" onClick={retry}>{t("重新查看","Check again")}</button>:
        <button className="primary" disabled={!allowed||using} onClick={()=>setConfirm(true)}>{using?t("正在使用…","Using…"):t("使用重置卡","Use reset card")}</button>}>
      <div className="maintenance-card">
        <div className="maintenance-summary">
          <Ticket/>
          <div><strong>{t("可用重置卡","Available cards")}</strong><small>{device} · {t("当前 Codex 账号","Current Codex account")}</small></div>
          <strong>{data?data.available_count+t(" 张",""):"—"}</strong>
        </div>
        <AgentQuotaLine agent={{enabled:true,quota:data?.quota??quota}} lang={lang}/>
        {cards.length>0&&<div role="radiogroup" aria-label={t("选择重置卡","Select a reset card")}>
          {cards.map(card=><label className="reset-card-row" key={card.id}>
            <input type="radio" name="reset-card" checked={selected===card.id} disabled={!usable(card)||!data?.available_count||using} onChange={()=>select(card.id)}/>
            <span>{card.title||t("额度重置卡","Quota reset card")}{card.description&&<small>{card.description}</small>}</span>
            <small>{card.status==="redeemed"?t("已使用","Used"):
              card.expires_at!=null&&card.expires_at*1000<=Date.now()?t("已过期","Expired"):
              !usable(card)?t("不可用","Unavailable"):
              card.expires_at!=null?t(date(card.expires_at)+"到期","Expires "+date(card.expires_at,"medium")):""}</small>
          </label>)}
        </div>}
      </div>
      <div className="maintenance-note" role={message?"alert":"status"}>{message||
        (!data?t("正在加载…","Loading…"):using?t("正在确认使用结果。","Checking the result…"):
        !allowed?t("暂无可用重置卡","No reset cards available"):
        t("仅查看不扣卡，确认使用后才会重置额度。","Viewing is free. Your quota resets only after confirmation."))}</div>
    </Modal>
    {confirm&&<Modal title={t("使用 1 张重置卡？","Use 1 reset card?")} close={()=>setConfirm(false)} closeLabel={closeLabel}>
      <p>{t(`将重置 ${device} 上当前登录账号的 Codex 额度。`,`This will reset the Codex quota of the account signed in on ${device}.`)}
        {chosen?.expires_at!=null&&t(`本次使用 ${date(chosen.expires_at)} 到期的卡。`,` This card expires on ${date(chosen.expires_at)}.`)}</p>
      {!allowed&&<p role="alert">{t("该重置卡已不可用。","This card is no longer available.")}</p>}
      <DialogActions>
        <button className="secondary ghost" onClick={()=>setConfirm(false)}>{t("取消","Cancel")}</button>
        <button className="primary" disabled={!allowed} onClick={()=>void consume()}>{t("确认使用","Confirm")}</button>
      </DialogActions>
    </Modal>}
  </>;
}
