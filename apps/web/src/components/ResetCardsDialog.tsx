import {useEffect,useRef,useState} from "react";
import {api} from "../api";
import type {AgentQuota,ResetCredits,ResetCreditOutcome} from "../api/models";
import {Modal} from "./overlays";

type Lang="zh"|"en";
const messages:Record<ResetCreditOutcome,[string,string]>={
  reset:["已使用重置卡，Codex 额度已重置","Reset card used. Codex quota has been reset."],
  nothingToReset:["当前额度暂无需重置","Current quota does not need resetting."],
  noCredit:["暂无可用重置卡","No reset cards available"],
  alreadyRedeemed:["该重置卡已使用","This reset card has already been used."],
};
function resetError(error:unknown,lang:Lang) {
  const code=error&&typeof error==="object"&&"code" in error?error.code:error instanceof Error?error.message:"";
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  switch(code) {
    case "CODEX_RESET_OFFLINE":return t("设备已离线，请连接后重试。","The device is offline. Reconnect and try again.");
    case "CODEX_RESET_BUSY":return t("正在处理其他重置卡请求，请稍后重试。","Another reset card request is in progress. Try again shortly.");
    case "CODEX_RESET_TIMEOUT":return t("Codex 响应超时，请重试。","Codex did not respond in time. Try again.");
    default:return t("暂时无法获取 Codex 重置卡，请检查登录状态后重试。","Could not access Codex reset cards. Check sign-in and try again.");
  }
}
export function ResetCardsDialog({nodeId,agentId,lang,close,onQuota}:{nodeId:string;agentId:string;lang:Lang;close:()=>void;onQuota:(quota:AgentQuota)=>void}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [data,setData]=useState<ResetCredits>(),[loading,setLoading]=useState(true),[error,setError]=useState(""),[notice,setNotice]=useState(""),[using,setUsing]=useState<string|null>(null),[revision,setRevision]=useState(0);
  const attempts=useRef(new Map<string,string>()),busy=useRef(false),quotaRef=useRef(onQuota);
  quotaRef.current=onQuota;
  useEffect(()=>{
    const control=new AbortController();
    setLoading(true);setError("");
    void api.resetCredits(nodeId,agentId,control.signal).then(value=>{
      if(control.signal.aborted)return;
      setData(value);if(value.quota)quotaRef.current(value.quota);
    }).catch(error=>{if(!control.signal.aborted)setError(resetError(error,lang));}).finally(()=>{if(!control.signal.aborted)setLoading(false);});
    return()=>control.abort();
  },[nodeId,agentId,revision,lang]);
  const consume=async(creditId:string|null)=>{
    if(busy.current)return;
    const key=creditId??"";
    const attempt=attempts.current.get(key)||crypto.randomUUID();
    attempts.current.set(key,attempt);busy.current=true;setUsing(key);setError("");setNotice("");
    try {
      const result=await api.consumeResetCredit(nodeId,agentId,creditId,attempt);
      attempts.current.delete(key);
      setNotice(messages[result.outcome][lang==="zh"?0:1]);
      if(result.quota)quotaRef.current(result.quota);
      if(result.available_count!==undefined)setData({available_count:result.available_count,credits:result.credits??null,quota:result.quota});
      else {setData(undefined);setRevision(value=>value+1);}
    } catch(error){setError(resetError(error,lang));}
    finally{busy.current=false;setUsing(null);}
  };
  const cards=data?.credits?.filter(card=>card.status==="available"&&(card.expires_at==null||card.expires_at>Date.now()/1000))??[];
  const empty=!loading&&data?.available_count===0&&cards.length===0;
  const date=(value:number)=>new Date(value*1000).toLocaleDateString(lang==="zh"?"zh-CN":"en-US");
  return <Modal title={t("重置卡","Reset cards")} className="reset-cards-modal" close={close} closeLabel={t("关闭","Close")} dismissible={using===null}>
    {notice&&!(empty&&notice===messages.noCredit[lang==="zh"?0:1])&&<p role="status" className="reset-cards-message">{notice}</p>}
    {error&&<div role="alert" className="reset-cards-message">{error} <button type="button" className="secondary" disabled={using!==null} onClick={()=>setRevision(value=>value+1)}>{t("重试","Retry")}</button></div>}
    {loading?<div className="reset-cards-empty" role="status">{t("正在加载…","Loading…")}</div>:data&&<>
      {empty?<div className="reset-cards-empty" role="status">{t("暂无可用重置卡","No reset cards available")}</div>:<>
        <small className="muted">{t(`${data.available_count} 张可用`,`${data.available_count} available`)}</small>
        {cards.map(card=><div className="reset-card-row" key={card.id}><div>
          <strong>{card.title||t("Codex 额度重置卡","Codex quota reset card")}</strong>
          {card.description&&<small>{card.description}</small>}
          {card.granted_at>0&&<small>{t("发放","Granted")} · {date(card.granted_at)}</small>}
          {card.expires_at!=null&&<small>{t("过期","Expires")} · {date(card.expires_at)}</small>}
        </div><button className="primary" type="button" disabled={using!==null} onClick={()=>void consume(card.id)}>{using===card.id?t("使用中…","Using…"):t("使用","Use")}</button></div>)}
        {cards.length===0&&data.available_count>0&&<button type="button" className="primary" disabled={using!==null} onClick={()=>void consume(null)}>{using===""?t("使用中…","Using…"):t("使用重置卡","Use reset card")}</button>}
      </>}
    </>}
  </Modal>;
}
