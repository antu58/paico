const count=n=>Number.isSafeInteger(n)&&n>=0;

// One CLI launch can make many model calls. Each report replaces the
// previous snapshot, so concurrent deliveries never need to be serialized.
export function usageReporter({engine,model=""},send){
  model=typeof model==="string"?model.trim():"";
  let input_tokens=0,output_tokens=0,seq=0;
  return (u,provider,final)=>{
    if(!u)return;
    let input,output;
    if(engine==="pi"){
      const {cacheRead=0,cacheWrite=0}=u;
      if(![u.input,u.output,cacheRead,cacheWrite].every(count))return;
      input=u.input+cacheRead+cacheWrite;
      output=u.output;
    }else{
      input=u.input_tokens??u.inputTokens??u.promptTokenCount;
      output=u.output_tokens??u.outputTokens??u.candidatesTokenCount;
      const total=u.total_tokens??u.totalTokens??u.totalTokenCount;
      if(count(total)&&count(input))output=total-input;
    }
    if(!count(input)||!count(output)||!count(input+output)||input+output===0)return;
    input_tokens+=input;
    output_tokens+=output;
    const usage={model,input_tokens,output_tokens,seq:++seq,final};
    void Promise.resolve().then(()=>send(usage,provider)).catch(()=>{});
  };
}

export function piUsageEvent(e,report,provider){
  if(e.type==="message_end"&&e.message?.role==="assistant")
    report(e.message.usage,provider,e.message.stopReason==="stop");
  else if(e.type==="compaction_end"||e.type==="auto_compaction_end")
    report(e.result?.usage,provider,false);
}
