import { writeFileSync } from "node:fs";
import { join } from "node:path";

// Explicitly loaded only for Codex OAuth. Never put provider headers or
// provider stream data on RPC stdout, in messages, or in session history.
export default function codexQuota(pi) {
  let seenEvent=false;
  function publish(limits,event){
    try {
      const now=Date.now(),windows=[];
      for(const key of ["primary","secondary"]){
        const w=limits?.[key];
        if(!w)continue;
        const {used_percent,window_minutes,reset_at}=w;
        if(!Number.isFinite(used_percent)||used_percent<0||used_percent>100||
          !Number.isSafeInteger(window_minutes)||window_minutes<=0||window_minutes>525600)continue;
        if(reset_at!=null&&(!Number.isSafeInteger(reset_at)||reset_at*1000<=now||reset_at*1000>now+366*86400000))continue;
        const name=window_minutes%1440===0?window_minutes/1440+"天窗口":window_minutes%60===0?window_minutes/60+"小时窗口":window_minutes+"分钟窗口";
        windows.push({name,used_percent,...(reset_at!=null?{resets_at:new Date(reset_at*1000).toISOString()}:{})});
      }
      if(!windows.length)return;
      writeFileSync(join(process.env.HOME,".codex-quota"),JSON.stringify({windows,updated_at:new Date(now).toISOString()}),{mode:0o600});
      seenEvent=event;
    }catch{} // Missing telemetry must never alter the model request.
  }
  pi.on("provider_stream_event",({provider,data})=>{
    if(provider==="openai-codex"&&data?.type==="codex.rate_limits"&&(!data.metered_limit_name||data.metered_limit_name==="codex"))publish(data.rate_limits,true);
  });
  pi.on("after_provider_response",({headers})=>{
    if(seenEvent)return;
    const limits={};
    for(const key of ["primary","secondary"]){
      const number=name=>{
        const value=headers?.[`x-codex-${key}-${name}`];
        return value==null?undefined:typeof value==="string"&&/^\d{1,12}(?:\.\d+)?$/.test(value)?Number(value):NaN;
      };
      limits[key]={used_percent:number("used-percent"),window_minutes:number("window-minutes"),reset_at:number("reset-at")};
    }
    publish(limits,false);
  });
}
