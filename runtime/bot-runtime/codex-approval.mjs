// Codex 0.177.4 app-server v2, stdio. RPC IDs are local to one child.
// Never forward raw commands, arguments, filesystem paths or elicitation text.
import { approvalAction } from "./skiff-mcp.mjs";

export function approvalConfig(env=process.env){
  const mode=env.CLOUD_CLI_APPROVAL_MODE||"prompt";
  const seconds=Number(env.CLOUD_CLI_APPROVAL_SECONDS||150);
  if(!["prompt","full_auto"].includes(mode)||!Number.isInteger(seconds)||seconds<1||seconds>180)
    throw new Error("Invalid cloud CLI approval configuration");
  return {mode,seconds};
}

function request(method,p,items){
  switch(method){
    case "item/commandExecution/requestApproval":
      return ["command",p.networkApprovalContext?"network":"workspace",allow=>({decision:allow?"accept":"decline"})];
    case "item/fileChange/requestApproval":
      return ["file","workspace",allow=>({decision:allow?"accept":"decline"})];
    case "item/permissions/requestApproval":
      return ["permissions",p.permissions?.network?"network":"workspace",allow=>({permissions:allow?p.permissions:{},scope:"turn"})];
    case "mcpServer/elicitation/request":
      // Only empty confirmation forms can be answered by a binary decision.
      if(p.mode!=="form"||p.requestedSchema?.type!=="object"||Object.keys(p.requestedSchema.properties??{}).length||p.requestedSchema.required?.length)return;
      {
        const local=p.serverName==="skiff";
        const action=local?items.get(p.itemId):undefined;
        // Never infer the operation from an untrusted free-text form.
        if(local&&!action)return;
        if(local)items.delete(p.itemId);
        return ["tool",local?"skiff":"external",allow=>({action:allow?"accept":"decline",content:allow?{}:null,_meta:null}),action];
      }
  }
}

export function codexSession({mode,seconds,model,thinking,prompt,cwd,token,callback,correlationID,grant},result,child,stop){
  const controller=new AbortController(),pending=new Set(),items=new Map();
  const auto=mode==="full_auto";
  const write=message=>{
    if(!controller.signal.aborted&&child.stdin.writable)child.stdin.write(JSON.stringify(message)+"\n");
  };
  const fail=()=>{result.failed=true;stop()};
  child.stdin.on("error",()=>{if(!result.terminal)fail()});
  let turn,thread,step=1,item;
  const log=(event,fields)=>console.error(JSON.stringify({event,correlation_id:correlationID,...fields}));
  async function decide(id,[operation,target,reply,action]){
    const started=Date.now();
    let status=auto?"allowed":"failed";
    if(!auto){
      log("approval_requested",{operation});
      try{
        const response=await fetch(callback+"/internal/v1/approvals",{
          method:"POST",redirect:"error",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},
          body:JSON.stringify({operation,target,action,timeout_seconds:seconds}),
          signal:AbortSignal.any([controller.signal,AbortSignal.timeout(seconds*1000+1500)])
        });
        const data=await response.json();
        if(response.ok&&["allowed","denied","expired"].includes(data.status))status=data.status;
      }catch(error){
        if(error.name==="TimeoutError")status="expired";
      }
    }
    pending.delete(id);
    log("approval_result",{operation,status,elapsed_ms:Date.now()-started});
    if(controller.signal.aborted)return;
    if(status==="expired")result.expiredApproval=true;
    if(status==="expired"||status==="failed"){fail();return}
    write({id,result:reply(status==="allowed")});
  }
  const onMessage=({method,id,result:response,error,params:p={}})=>{
    if(result.terminal||controller.signal.aborted)return;
    if(id!=null&&!method){
      if(error||id!==step||!response)return fail();
      if(step===1){
        write({method:"initialized",params:{}});
        const ref=result.ref;
        write({id:++step,method:ref?"thread/resume":"thread/start",params:{...(ref?{threadId:ref}:{}),cwd,
          model:model||undefined,approvalPolicy:auto?"never":"on-request",approvalsReviewer:"user",
          sandbox:auto?"danger-full-access":"workspace-write"}});
      }else if(step===2){
        thread=response.thread?.id;result.reference(thread);
        if(!thread||result.failed)return fail();
        const effort=({off:"none",max:"xhigh"})[thinking]||thinking||undefined;
        write({id:++step,method:"turn/start",params:{threadId:thread,effort,input:[{type:"text",text:prompt,text_elements:[]}]}});
      }else if(step===3){
        turn=response.turn?.id;
        if(!turn)return fail();
        step++;
      }
      return;
    }
    if(id!=null){
      const action=request(method,p,items);
      if(!action||!turn||p.threadId!==thread||p.turnId!==turn||pending.has(id)||pending.size>=8||
          (auto&&action[0]==="tool"&&!action[3])){
        write({id,error:{code:-32602,message:"Unsupported approval request"}});return;
      }
      pending.add(id);void decide(id,action).catch(fail);return;
    }
    if(!turn||p.threadId!==thread||(p.turnId??p.turn?.id)!==turn)return;
    if(method==="item/started"&&p.item?.type==="mcpToolCall"&&p.item.server==="skiff"&&p.item.id){
      const {tool,arguments:args}=p.item;
      items.delete(p.item.id);
      const action=approvalAction(grant??{},tool,args);
      if(action)items.set(p.item.id,action);
    }
    if(method==="item/completed")items.delete(p.item?.id);
    if(method==="item/agentMessage/delta"&&typeof p.delta==="string"){
      result.answer((item===p.itemId?result.text:"")+p.delta);item=p.itemId;
    }
    if(method==="item/completed"&&p.item?.type==="agentMessage")result.answer(p.item.text);
    if(method==="turn/completed"){
      if(p.turn.status!=="completed"||pending.size)return fail();
      result.terminal=true;child.stdin.end();
    }
  };
  write({method:"initialize",id:1,params:{clientInfo:{name:"paico",version:"1.0.0"}}});
  return {onMessage,close:()=>controller.abort()};
}
