import { randomBytes } from "node:crypto";

const count=n=>Number.isSafeInteger(n)&&n>=0;

// One CLI launch can make many model calls. Each report replaces the
// previous snapshot, so concurrent deliveries never need to be serialized.
export function usageReporter({user_id,bot_id,engine,model=""},send=postUsage){
  const run_id=randomBytes(16).toString("hex");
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
    void Promise.resolve().then(()=>send({user_id,bot_id,engine,provider,run_id,usage})).catch(()=>{});
  };
}

async function postUsage(data){
  const res=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/v1/token-usage",{
    method:"POST",redirect:"error",signal:AbortSignal.timeout(3000),
    headers:{Authorization:"Bearer "+process.env.BOT_RUNTIME_SECRET,"Content-Type":"application/json"},
    body:JSON.stringify(data)
  });
  await res.body?.cancel();
}
