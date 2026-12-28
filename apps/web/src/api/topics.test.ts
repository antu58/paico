import {afterEach,expect,it,vi} from "vitest";
import {emptySession} from "./sessions";
import {topicCard,validTopicTitle} from "./topics";
import type {Message} from "./models";

const split={proposal_id:"p",title:"Plan",context_summary:"Context",status:"pending" as const};
const main={id:"m",bot_id:"b",user_id:"u",is_main:true,title:"Main",topic_status:null};
const topic={...main,id:"t",is_main:false,topic_status:"active",title:"Plan"};
const accepted={...split,status:"accepted",session_id:"t"};
const message={id:"p",role:"assistant",content:"fallback",topic_split:split};

afterEach(()=>{vi.unstubAllGlobals();vi.resetModules()});
it("counts trimmed Unicode code points and fails closed on malformed cards",()=>{
  expect([" ","𠮷"," 🪴 ".trim().repeat(60),"🪴".repeat(61)].map(validTopicTitle)).toEqual([false,true,true,false]);
  const session={...emptySession("m","b"),is_main:true};
  const row:Message={...message,message_id:"p",role:"assistant",created_at:""};
  expect(topicCard(row,session)).toBe("split");
  expect(topicCard({...row,topic_split:{...split,status:"expired"}},session)).toBe("split");
  for(const patch of [{proposal_id:"x"},{status:"accepted"},{session_id:"t"},{context_summary:42},{title:[]}])
    expect(topicCard({...row,topic_split:{...split,...patch}} as Message,session)).toBeUndefined();
  expect(topicCard(row,{...session,is_main:undefined})).toBeUndefined();
  expect(topicCard({...row,role:"user"},session)).toBeUndefined();
  expect(topicCard({...row,secret_export_card:true},session)).toBeUndefined();
  expect(topicCard({...row,status:"streaming"},session)).toBeUndefined();
  const other={...row,topic_split:null,topic_message:{source_session_id:"s",source_bot_id:"b",ask:false,conclusion:"OK"}};
  expect(topicCard(other,session)).toBe("message");
  expect(topicCard({...other,topic_message:{...other.topic_message,ask:"no"} as never},session)).toBeUndefined();
  const context={...row,topic_split:null,topic_context:{source_session_id:"m",proposal_id:"p",context_summary:"Context"}};
  expect(topicCard(context,{...emptySession("t","b"),is_main:false})).toBe("context");
});
async function setup(){
  const auth=JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
  vi.stubGlobal("fetch",async(url:string)=>{
    if(url==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(url==="/api/v1/bot-avatars")return Response.json([]);
    if(url.startsWith("/api/v1/workspace?"))return Response.json({cursor:"1",bots:[{id:"b",kind:"member",name:"Pai"}],sessions:[{...main,messages:[message]}]});
    throw Error(url);
  });
  const api=(await import("./remote")).createRemoteApi("");
  const source=(await api.load()).sessions[0];
  return {client:api.topics!,source};
}
it("reads only confirmed owned topics, uses exact status codes and never retries writes",async()=>{
  const {client,source}=await setup();
  expect(source.is_main).toBe(true);
  expect(source.messages[0].topic_split).toEqual(split);
  const page={main_session:main,items:[topic],has_more:true};
  const calls:string[]=[];
  const respond=(data:unknown,status=200)=>vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
    calls.push([init.method,url,init.body].join(" ").trim());
    return Response.json(data,{status});
  });
  respond({...page,items:null,has_more:false});
  expect((await client.list("b","active",4,0)).items).toEqual([]);
  respond(page);
  expect((await client.list("b","active",4,0)).items.map(s=>s.session_id)).toEqual(["t"]);
  expect(calls[0]).toBe("GET /api/v1/bots/b/topics?status=active&limit=4&offset=0");
  for(const patch of [{is_main:true},{topic_status:"archived"},{user_id:"foreign"},{bot_id:"other"},{connector_kind:"feishu"}]){
    respond({...page,items:[{...topic,...patch}]});
    await expect(client.list("b","active",4,0)).rejects.toThrow();
  }
  respond(topic,201);
  expect((await client.create("b"," Plan ")).session_id).toBe("t");
  expect(calls.at(-1)).toBe('POST /api/v1/bots/b/topics {"title":"Plan"}');
  respond({...topic,topic_status:"archived",status:"running"});
  const changed=await client.change({...emptySession("t","b"),is_main:false,topic_status:"active"},"archived");
  expect(changed.status).toBe("running");
  expect(calls.at(-1)).toBe('PATCH /api/v1/sessions/t/topic {"status":"archived"}');
  const result={topic_split:accepted,session_id:"t",session:topic};
  const accept=()=>client.decide(source,"p","accept","Plan");
  for(const patch of [{session_id:"wrong"},{topic_split:split},{topic_split:{...accepted,proposal_id:"x"}},
    ...[{id:"x"},{is_main:true},{bot_id:"x"},{user_id:"x"}].map(p=>({session:{...topic,...p}}))]){
    respond({...result,...patch});
    await expect(accept()).rejects.toThrow();
  }
  for(const status of [201,202,401,409,503]){
    respond(result,status);
    const before=calls.length;
    await expect(accept()).rejects.toThrow();
    expect(calls.length).toBe(before+1);
  }
  respond(result);
  expect((await accept()).session?.session_id).toBe("t");
  respond({topic_split:{...split,status:"declined"}});
  await client.decide(source,"p","decline");
  expect(calls.at(-1)).toBe('POST /api/v1/sessions/m/topic-split {"proposal_id":"p","decision":"decline"}');
});
