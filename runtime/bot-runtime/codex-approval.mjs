// Codex 0.177.4 app-server v2, stdio. RPC IDs are local to one child.
// Never forward raw commands, arguments, filesystem paths or elicitation text.
import { createHash } from "node:crypto";
import { approvalCall, approvalResult } from "./skiff-mcp.mjs";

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
        // 0.177.4 does not require itemId on elicitation. With no explicit
        // association accept only one live candidate; never parse free text.
        const candidates=[...items.values()].filter(item=>!item.requested&&!item.spent);
        const action=local?(p.itemId!=null?items.get(p.itemId):candidates.length===1?candidates[0]:undefined):undefined;
        if(local&&(!action||action.requested||action.spent))return;
        if(local)action.requested=true;
        return ["tool",local?"skiff":"external",allow=>({action:allow?"accept":"decline",content:allow?{}:null,_meta:null}),action];
      }
  }
}

export function codexSession({mode,seconds,model,thinking,prompt,cwd,token,callback,correlationID,grant,bindApproval,expireApproval,developer},result,child,stop){
  const controller=new AbortController(),pending=new Set(),items=new Map();
  const auto=mode==="full_auto",seen=new Set();
  const live=entry=>!controller.signal.aborted&&items.get(entry.id)===entry;
  if(!auto)bindApproval?.(async digest=>{
    // The trusted app-server event and HTTP request travel on different
    // pipes. Never take an item ID or an approval token from MCP arguments.
    let matches;
    for(let i=0;i<20&&!controller.signal.aborted;i++){
      matches=[...items.values()].filter(e=>!e.spent&&e.args_digest===digest);
      if(matches.length)break;
      await new Promise(resolve=>setTimeout(resolve,10));
    }
    if(matches?.length!==1)return;
    const entry=matches[0];
    entry.spent=true;
    const proof=await review("tool","skiff",entry);
    if(proof.status==="expired"){expire();return proof}
    if(!live(entry))return;
    if(entry.internal&&proof.status==="allowed")return {internal:true};
    if(proof.status==="allowed"&&proof.approval_id)
      return {approval_id:proof.approval_id,item_digest:entry.item_digest};
  });
  const write=message=>{
    if(!controller.signal.aborted&&child.stdin.writable)child.stdin.write(JSON.stringify(message)+"\n");
  };
  const fail=()=>{result.failed=true;stop()};
  const expire=()=>{result.expiredApproval=true;expireApproval?.();fail()};
  child.stdin.on("error",()=>{if(!result.terminal)fail()});
  let turn,thread,step=1,item;
  const log=(event,fields)=>console.error(JSON.stringify({event,correlation_id:correlationID,...fields}));
  function review(operation,target,entry){
    if(auto||entry?.internal)return {status:"allowed"};
    if(entry?.review)return entry.review;
    const task=(async()=>{
      log("approval_requested",{operation});
      try{
        const binding=entry?{action:entry.action,args_digest:entry.args_digest,item_digest:entry.item_digest,connector_id:entry.connector_id,session_id:entry.session_id}:{};
        const response=await fetch(callback+"/internal/v1/approvals",{
          method:"POST",redirect:"error",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},
          body:JSON.stringify({operation,target,...binding,timeout_seconds:seconds}),
          signal:AbortSignal.any([controller.signal,AbortSignal.timeout(seconds*1000+1500)])
        });
        return await approvalResult(response);
      }catch(error){
        if(error.name==="TimeoutError")return {status:"expired"};
      }
      return {status:"failed"};
    })();
    if(entry)entry.review=task;
    return task;
  }
  async function decide(id,[operation,target,reply,entry]){
    const started=Date.now();
    const {status}=await review(operation,target,entry);
    pending.delete(id);
    log("approval_result",{operation,status,elapsed_ms:Date.now()-started});
    if(controller.signal.aborted)return;
    if(status==="expired")return expire();
    if(status==="failed")return fail();
    write({id,result:reply(status==="allowed"&&(!entry||live(entry)))});
  }
  const onMessage=({method,id,result:response,error,params:p={}})=>{
    if(result.terminal||controller.signal.aborted)return;
    if(id!=null&&!method){
      if(error||id!==step||!response)return fail();
      if(step===1){
        write({method:"initialized",params:{}});
        const ref=result.ref;
        write({id:++step,method:ref?"thread/resume":"thread/start",params:{...(ref?{threadId:ref}:{}),cwd,
          model:model||undefined,developerInstructions:developer,approvalPolicy:auto?"never":"on-request",approvalsReviewer:"user",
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
      const action=turn&&p.threadId===thread&&p.turnId===turn&&!pending.has(id)&&pending.size<8&&request(method,p,items);
      if(!action||
          (auto&&action[0]==="tool"&&!action[3])){
        write({id,error:{code:-32602,message:"Unsupported approval request"}});return;
      }
      pending.add(id);void decide(id,action).catch(fail);return;
    }
    if(!turn||p.threadId!==thread||(p.turnId??p.turn?.id)!==turn)return;
    if(method==="item/started"&&p.item?.type==="mcpToolCall"&&p.item.server==="skiff"&&p.item.id){
      const {tool,arguments:args}=p.item;
      const key=p.item.id;
      if(seen.has(key)){items.delete(key);return}
      seen.add(key);
      const call=approvalCall(grant??{},tool,args);
      if(call)items.set(key,{...call,id:key,item_digest:createHash("sha256").update(JSON.stringify([thread,turn,key])).digest("hex")});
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
  return {onMessage,awaitingApproval:()=>pending.size>0,close:()=>controller.abort()};
}
