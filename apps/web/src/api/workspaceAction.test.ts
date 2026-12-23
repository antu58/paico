import { afterEach, expect, it, vi } from "vitest";
import { replyTarget } from "./chatReply";
import type { QuestionCard } from "./models";
import { validWorkspaceAction } from "./workspaceAction";

const action={action:"grant_working_folders" as const,proposal_id:"p",target_id:"desk",node_name:"Studio",
  paths:["/Case  Sensitive", "D:\\My Projects"],reason:"[draft](file:///tmp)"};
const card={kind:"workspace-action",target_kind:"working-folder-grant",target_id:"desk",revision:7,version:90,
  task_id:"t",activity_id:"m",decision_id:"m",expires_at:"2099-01-01T00:00:00Z",workspace_action:action};
const answer={type:"workspace.action.answer" as const,session_id:"s",task_id:"t",activity_id:"m",
  proposal_id:"p",expected_version:7,choice:"confirm" as const};
afterEach(()=>{vi.unstubAllGlobals();vi.resetModules();});

it("validates all paths and the displayed grant without falling back to chat or an older action",()=>{
  const paths=Array.from({length:20},(_,i)=>"/"+String(i).padStart(2,"0")+"a".repeat(2045));
  expect(validWorkspaceAction({...card,workspace_action:{...action,paths,reason:"测".repeat(300)}})).toBe(true);
  for(const invalid of [
    {kind:"item-decision"},{target_kind:"node"},{target_id:"other"},{revision:0},{revision:undefined},
    {revision:1.2},{decision_id:"different"},{task_id:""},{expires_at:"tomorrow"},{workspace_action:undefined},
    ...[{reason:" "},{reason:"测".repeat(301)},{action:"trigger_update"},{action:"future"},{node_name:""},
      {proposal_id:""},{paths:[]},{paths:[...paths,"/extra"]},{paths:["/ok",null]},{paths:["/one","/one"]},
      ...["/","../src","/a/../b","/a\u202Eb","/a\nb","//remote","/a"+"测".repeat(683)].map(p=>({paths:["/safe",p]}))
    ].map(change=>({workspace_action:{...action,...change}}))
  ]) expect(validWorkspaceAction({...card,...invalid} as QuestionCard)).toBe(false);
  expect(replyTarget({message_id:"m",reply_kind:"question",question_card:card,role:"assistant",content:"",created_at:""})).toBeUndefined();
});

it.each(["confirm","cancel","failed","lost","read failure"] as const)("folder grant %s uses the exact five fields once",async mode=>{
  const auth=JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
  const msg={id:"m",role:"assistant",content:"",question_card:{...card},card_status:""};
  const sibling={...msg,id:"other-card",question_card:{...card,activity_id:"other-card",decision_id:"other-card"}};
  const snapshot={cursor:"1",sessions:[{id:"s",bot_id:"b",needs_you:true,messages:[msg,sibling]}]};
  const writes:unknown[]=[];
  vi.stubGlobal("fetch",async (url:string,init:RequestInit)=>{
    if(url==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(url==="/api/v1/bot-avatars")return Response.json([]);
    if(url.startsWith("/api/v1/workspace")){
      if(mode==="read failure" && writes.length)throw Error("offline");
      return Response.json(snapshot);
    }
    writes.push([url,init.method,JSON.parse(String(init.body)),init.redirect]);
    if(mode==="lost")throw Error("lost");
    const status=mode==="cancel"?"denied":mode==="failed"?"failed":"confirmed";
    return Response.json({session_id:"s",proposal_id:"p",status,text:"receipt"},{status:status==="failed"?409:200});
  });
  const api=(await import("./remote")).createRemoteApi("");
  await api.load();
  for(const overrides of [{session_id:"other"},{expected_version:undefined},{expected_version:90},{proposal_id:"other"},{activity_id:"other"}])
    await expect(api.mutate({...answer,...overrides})).rejects.toMatchObject({status:409});
  for(const change of [{revision:8},{target_id:"other"},{expires_at:"2020-01-01T00:00:00Z"}]){
    msg.question_card={...card,...change};await api.sync!();
    await expect(api.mutate(answer)).rejects.toMatchObject({status:409});
  }
  expect(writes).toEqual([]);
  msg.question_card=card;await api.sync!();
  const choice=mode==="cancel"?"cancel":"confirm";
  const request={...answer,...action,choice} as const;
  if(mode==="lost")await expect(api.mutate(request)).rejects.toThrow("lost");
  else {
    const result=mode==="failed"?await api.mutate(request).catch(async e=>{
      expect(e).toMatchObject({status:409,responseStatus:"failed",message:"receipt"});
      return api.sync!();
    }):await api.mutate(request);
    expect(result.sessions[0].messages[0].card_status).toBe(mode==="cancel"?"denied":"confirmed");
    expect(result.sessions[0].messages[1].card_status).toBeFalsy();
    await expect(api.mutate(request)).rejects.toMatchObject({status:409});
  }
  expect(writes).toEqual([["/api/v1/sessions/s/workspace-action","POST",
    {task_id:"t",activity_id:"m",proposal_id:"p",choice,expected_version:7},"error"]]);
});
