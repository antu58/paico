import { useEffect, useState } from "react";
import { api } from "../api";
import type { TokenUsage, TokenUsageGroup } from "../api/models";
import "./token-usage.css";

export function TokenUsagePanel({lang,revision}:{lang:"zh"|"en";revision:number}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [days,select]=useState(1);
  const [retry,refresh]=useState(0);
  const [data,setData]=useState<TokenUsage>();
  const [failed,fail]=useState(false);
  useEffect(()=>{
    const controller=new AbortController();
    const {signal}=controller;
    fail(false);
    api.tokenUsage(days,signal).then(result=>{if(!signal.aborted)setData(result);},
      ()=>{if(!signal.aborted)fail(true);});
    return ()=>controller.abort();
  },[days,revision,retry]);

  function section(title:string,groups:TokenUsageGroup[]) {
    if (!groups.length) return null;
    return <section>
      <h3 className="profile-label">{title}</h3>
      <div className="profile-card">{groups.map(group=><div className="usage-group" key={group.id}>
        <strong><span>{group.name}</span>{group.total_tokens.toLocaleString(lang)}</strong>
        {group.models.map(row=><div key={row.series+":"+row.model}>
          <span>{row.model||row.series}</span>{row.total_tokens.toLocaleString(lang)}
        </div>)}
      </div>)}</div>
    </section>;
  }
  return <div className="usage-panel">
    <div className="usage-period">{[1,7,30].map(n=><button type="button" key={n} aria-pressed={n===days}
      onClick={()=>{if(days!==n){setData(undefined);select(n);}}}>
      {n===1?t("今日","Today"):t(n+" 日",n+" days")}
    </button>)}</div>
    {failed?<p role="alert">{t("加载失败","Could not load usage")} <button onClick={()=>refresh(n=>n+1)}>{t("重试","Retry")}</button></p>:
      !data?<p role="status">{t("加载中…","Loading…")}</p>:
      data.total_tokens==null?<p>{t("暂无 Token 用量记录","No token usage reported")}</p>:<>
        <div className="usage-total">{t("总消耗","Total tokens")}<strong>{data.total_tokens.toLocaleString(lang)}</strong></div>
        {section(t("派派","Pais"),data.bots)}
        {section(t("工作节点设备","Execution devices"),data.nodes)}
      </>}
  </div>;
}
