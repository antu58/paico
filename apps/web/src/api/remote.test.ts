import host from "../../../../packages/protocol/testdata/host-v1/http.json";
import {afterEach,describe,expect,it,vi} from "vitest";
import {previewWorkerActivity, previewSeed} from "./seed";
import {emptySession} from "./sessions";
import {replyTarget,replyText} from "./chatReply";
afterEach(()=>{vi.unstubAllGlobals();vi.resetModules()});

describe("chat reply",()=>{
  async function load(reply_kind:string|null,kind?:string,version?:unknown){
    const auth=JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
    const message={id:"original",role:"assistant",content:"Details?",reply_kind,question_card:kind?{kind,version}:null};
    const snapshot={cursor:"first",bots:[{id:"bot",kind:"member",name:"Member"}],sessions:[{id:"s",bot_id:"bot",messages:[message]}]};
    const posts:unknown[]=[],reads:string[]=[];
    vi.stubGlobal("fetch",async (url:string,init:RequestInit)=>{
      if(url==="/api/me")return Response.json({user_id:"u",subject:"s"});
      if(url==="/api/v1/bot-avatars")return Response.json([]);
      if(url==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
      if(url.startsWith("/api/v1/workspace/delta?")){reads.push(url);return Response.json(snapshot);}
      if(url==="/api/v1/bots/bot/chat"){
        posts.push(JSON.parse(String(init.body)));
        return Response.json({queued:true,message:{id:"answer",role:"user",quote:{message_id:"original"}},session:{id:"s",bot_id:"bot"}},{status:202});
      }
      throw Error(url);
    });
    const api=(await import("./remote")).createRemoteApi("");
    const source=(await api.load()).sessions[0].messages[0];
    const request={session_id:"s",content:"Details",agent_id:"",client_message_id:"stable",reply:replyTarget(source),delivery:"interrupt" as const};
    return {api,request,posts,reads,message};
  }
  it.each(["exact","legacy","loop","missing","empty"])("710 reads only the matching admission (%s)",async mode=>{
    const {api}=await load("message");
    const session=(await api.sync!()).sessions[0];
    const item={id:"saved",session_id:"s",role:"user",client_message_id:"a+b",quote:{message_id:"original"},content:"Details"};
    const paths:string[]=[];
    vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
      expect(init.method).toBe("GET");
      if(url.includes("/workspace/delta"))return Response.json({cursor:"next",sessions:[{id:"s",bot_id:"bot",messages:[]}]});
      paths.push(url);
      if(mode==="missing")return new Response(null,{status:404});
      if(mode==="empty")return Response.json({items:[],has_more:false});
      if(mode==="exact"||mode==="legacy"&&paths.length===2)return Response.json({items:[item],has_more:false});
      return Response.json({items:[{...item,client_message_id:"other"},{...item,session_id:"other"},
        {...item,role:"assistant"},{...item,quote:null}],has_more:true,next_before_cursor:"c+d"});
    });
    const result=await api.sync!({admission:{session,key:"a+b",quote:"original"},sessionIds:["s"]});
    const base="/api/v1/sessions/s/messages?";
    expect(paths).toEqual([base+"client_message_id=a%2Bb",...(["legacy","loop"].includes(mode)?[base+"message_limit=30&before_cursor=c%2Bd"]:[])]);
    expect(result.sessions[0].messages.filter(m=>m.message_id==="saved")).toHaveLength(["exact","legacy"].includes(mode)?1:0);
  });
  it("710 never replays plain chat on 401",async()=>{
    const {api,request}=await load("message");
    const calls:string[]=[];
    vi.stubGlobal("fetch",async(url:string)=>{calls.push(url);return new Response(null,{status:401});});
    await expect(api.send({...request,reply:undefined},()=>{})).rejects.toMatchObject({status:401});
    expect(calls).toEqual(["/api/v1/bots/bot/chat"]);
  });
  it("710 preserves Core codes, filters gateway errors and rejects mismatched receipts",async()=>{
    const {api,request}=await load("message");
    const onAccepted=vi.fn();
    const post=()=>api.send({...request,onAccepted},()=>{});
    for(const [status,body,code] of [
      [503,{code:"HTTP_503",error:"bad_gateway"},"HTTP_503"],
      [503,{error:"identity_unavailable"},"identity_unavailable"],
      [409,{error:"PAI_HOST_OFFLINE"},undefined],
      [409,{code:"PAI_HOST_OFFLINE",error:"secret"},"PAI_HOST_OFFLINE"],
      [502,null,undefined]
    ] as const){
      vi.stubGlobal("fetch",async()=>body?Response.json(body,{status}):new Response(null,{status}));
      await expect(post()).rejects.toMatchObject({status,code});
    }
    for(const patch of [{client_message_id:"wrong"},{role:"assistant"},{quote:{message_id:"wrong"}},{id:"other"}]){
      vi.stubGlobal("fetch",async()=>Response.json({queued:true,session:{id:"s",bot_id:"bot"},message_id:"answer",
        message:{id:"answer",role:"user",quote:{message_id:"original"},...patch}},{status:202}));
      await expect(post()).rejects.toThrow("Invalid chat receipt");
    }
    expect(onAccepted).not.toHaveBeenCalled();
  });

  it.each([
    ["question","item-decision",7],["question","worker-decision",undefined],
    ["message","item-decision",undefined],["message",undefined,undefined],
  ] as const)("sends %s with %s and only its applicable version",async (type,kind,version)=>{
    const {api,request,posts,reads}=await load(type,kind,7);
    const onAccepted=vi.fn();
    await api.send({...request,onAccepted},()=>{});
    expect(posts).toEqual([{session_id:"s",client_message_id:"stable",message:"Details",quoted_message_id:"original",
      ...(type==="question"?{delivery:"queue"}:{delivery:"interrupt"}),...(version?{expected_version:version}:{})}]);
    expect(reads).toHaveLength(1);
    expect(reads[0]).toContain("domains=tasks");
    expect(reads[0]).toContain("session_ids=s");
    expect(onAccepted.mock.calls[0][0].quote).toEqual({message_id:"original"});
  });
  it.each(["message","question"])("never dispatches or creates a session with a %s quote",async type=>{
    const {api,request,posts}=await load(type);
    for (const patch of [{dispatch:true},{session_id:undefined,new_session_id:"other",bot_id:"bot"}])
      await expect(api.send({...request,...patch},()=>{})).rejects.toMatchObject({status:409});
    expect(posts).toHaveLength(0);
  });
  it("previews only the available file name for attachment-only messages",()=>{
    const message={message_id:"file",content:"",role:"user" as const,created_at:"",reply_kind:"message" as const,
      local_files:[{device_name:"phone",name:"notes.txt",path:"/private/notes.txt",size_bytes:4,is_directory:false}]};
    const file={id:"doc",filename:"doc.txt",kind:"file" as const,mime_type:"text/plain",size_bytes:3,content_url:""};
    expect(replyText({...message,attachments:[file]})).toBe("doc.txt");
    expect(replyText({...message,attachments:[{...file,deleting:true}]})).toBe("notes.txt");
  });
  it.each([undefined,null,0,-1,"7",2.5])("rejects invalid item version %s",async version=>{
    const {api,request,posts}=await load("question","item-decision",version);
    await expect(api.send(request,()=>{})).rejects.toMatchObject({status:409});
    expect(posts).toHaveLength(0);
  });
  it("rejects stale targets, wrong sessions, attachments and empty answers",async()=>{
    const {api,request,posts,message}=await load("question","item-decision",7);
    for(const patch of [{content:" "},{attachment_ids:["file"]},{session_id:"other",bot_id:"bot"}])
      await expect(api.send({...request,...patch},()=>{})).rejects.toMatchObject({status:409});
    message.question_card!.version=8;
    await api.sync!({sessionIds:["s"]});
    await expect(api.send(request,()=>{})).rejects.toMatchObject({status:409});
    expect(posts).toHaveLength(0);
  });
});

it("reads and redeems Codex reset cards through the authenticated node-agent endpoints",async()=>{
  const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const base="/api/v1/nodes/node%20id/agents/agent%20id/reset-credits";
  const quota={scope:"user",windows:[{name:"5小时窗口",used_percent:0}]};
  const calls=vi.fn(async(path:string,init:RequestInit)=>{
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture");
    if(path===base&&init.method==="GET")return Response.json({available_count:1,credits:null});
    expect(path).toBe(base+"/consume");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({credit_id:null,idempotency_key:"same-logical-attempt"});
    return Response.json({outcome:"reset",available_count:0,credits:[],quota});
  });
  vi.stubGlobal("fetch",calls);
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  expect(await api.resetCredits("node id","agent id")).toEqual({available_count:1,credits:null});
  expect(await api.consumeResetCredit("node id","agent id",null,"same-logical-attempt")).toEqual({outcome:"reset",available_count:0,credits:[],quota});
  expect(calls).toHaveBeenCalledTimes(2);
});

it("rescans a remote server with the user bearer, caches only public probe fields and retains them on scan failure",async()=>{
  const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const node={...host.attached.body.nodes[0],host_protocol:1,capabilities:{probe_agents:true},node_id:"server-id",device_type:"server",owned:true,supports_agents:true,online:true,agents:[],agent_probes:[{engine:"codex",found:true,runnable:true,version:"old"}]};
  const response={agent_probes:[{engine:"codex",found:true,runnable:true,available:true,status:"available",version:"fresh",path:"/private/cli",reason:"hidden",models:[{id:"codex/model",private:"hidden",supported_thinking_levels:["high"]}]}]};
  let offline=false;
  const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture");
    if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({...host.zero.body,nodes:[node],cursor:"initial"});
    if(path.startsWith("/api/v1/workspace/delta?"))return Response.json({...host.zero.body,nodes:[{...node,...response}],cursor:"next"});
    expect(path).toBe("/api/v1/nodes/server-id/probe-agents");
    expect(init.method).toBe("POST");expect(init.body).toBe("{}");
    return offline?Response.json({error:"device offline"},{status:409}):Response.json(response);
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  expect((await api.load()).nodes[0].agent_probes?.[0].version).toBe("old");
  api.hosts!.connection(true);await api.load();
  const result=await api.probeNodeAgents(node.node_id);
  expect(result).toMatchObject([{engine:"codex",status:"available",version:"fresh",models:[{id:"codex/model",supported_thinking_levels:["high"]}]}]);
  expect(JSON.stringify(result)).not.toMatch(/private|hidden/);
  expect((await api.sync!({domains:["nodes"]})).nodes[0].agent_probes).toEqual(result);
  offline=true;
  await expect(api.probeNodeAgents(node.node_id)).rejects.toThrow("device offline");
  expect((await api.sync!({domains:["nodes"]})).nodes[0].agent_probes).toEqual(result);
});

it("keeps engine metadata and discards account overrides in workspace and session mutation snapshots", async () => {
  const mem = new Map([["skiff.auth.session", JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const chat={account_id:"oauth_google",model:"gemini-pro"};
  const row = {id:"locked",chat,bot_id:"bot",connector_kind:"wechat",connector_id:"a",external_chat_id:"external",closed_at:null,title:"Chat",chat_engine:"agy" as unknown,chat_model:"agy/old",chat_thinking:"low",messages:[{id:"marker",role:"system",content:"old switch",engine_switch:{from_engine:"codex",to_engine:"agy",to_model:"agy/old"}}]};
  const snapshot = {bots:[{id:"bot",chat,name:"Member",kind:"member"}],skills:[],nodes:[],tasks:[],workers:[],connectors:[],sessions:[
    row, {...row,id:"legacy",chat:null,chat_engine:undefined}, {...row,id:"blank",chat_engine:""}, {...row,id:"invalid",chat_engine:42},
  ]};
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/bots/bot/sessions") {
      expect(JSON.parse(String(init.body))).toEqual({session_id:"a".repeat(32)});
      const fresh = {...row,id:"a".repeat(32),chat_engine:null};
      return Response.json(fresh,{status:201});
    }
    if(path==="/api/v1/sessions/locked/close") {
      expect(init.method).toBe("POST");
      return Response.json(Object.assign(row, {closed_at:"2026-12-09T03:30:00Z"}));
    }
    if(path==="/api/v1/sessions/locked/read" || path==="/api/v1/sessions/locked/state") return Response.json(row);
    throw Error("Unexpected " + path);
  });
  const {createRemoteApi} = await import("./remote"), api = createRemoteApi("");
  const load = await api.load();
  expect(load.bots[0]).not.toHaveProperty("chat");
  expect(load.sessions.find(s=>s.session_id==="locked")).not.toHaveProperty("chat");
  expect(Object.fromEntries(load.sessions.map(s=>[s.session_id,s.chat_engine])))
    .toEqual({locked:"agy",legacy:null,blank:null,invalid:null});
  expect(load.sessions.find(s=>s.session_id==="locked")?.messages[0].engine_switch).toEqual({from_engine:"codex",to_engine:"agy",to_model:"agy/old"});
  const created = await api.prepareSession("bot","a".repeat(32));
  expect(created.session_id).toBe("a".repeat(32));
  expect(created.chat_engine).toBeNull();
  expect((await api.load()).sessions.some(s=>s.session_id===created.session_id)).toBe(false);
  const read = await api.mutate({type:"session.read",session_id:"locked"});
  expect(read.sessions.find(s=>s.session_id==="locked")?.chat_engine).toBe("agy");
  const closed = await api.mutate({type:"session.close",session_id:"locked"});
  expect(closed.sessions.find(s=>s.session_id==="locked")).toMatchObject({
    connector_kind:"wechat",connector_id:"a",external_chat_id:"external",closed_at:"2026-12-09T03:30:00Z",
  });
  const updated = await api.mutate({type:"session.state",session_id:"locked",patch:{title:"Renamed"}});
  expect(updated.sessions.find(s=>s.session_id==="locked")?.chat_engine).toBe("agy");
});

it("manages member connectors over authenticated member-scoped routes", async () => {
  const mem = new Map([["skiff.auth.session", JSON.stringify({token:"fixture-connectors",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const status = {enabled:true,configured:true,status:"configured"};
  const row = {id:"hook id",bot_id:"bot id",kind:"webhook",name:"Events",...status,config:{inbound_enabled:true}};
  const snapshot = {bots:[{id:"bot id",kind:"member",name:"Member",connectors:[row]}],skills:[],tasks:[],nodes:[],workers:[],sessions:[]};
  const credentials = {...row,inbound_secret:"fixture-once"};
  const tested = {ok:true,status:"connected",message:"OK",tested_at:"2026-12-08T00:00:00Z"};
  const calls:unknown[] = [];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-connectors");
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    calls.push([init.method,path,init.body ? JSON.parse(String(init.body)) : undefined]);
    if(path.endsWith("/test"))return Response.json(tested);
    if(path.endsWith("/status"))return Response.json(status);
    if(init.method==="GET")return Response.json([row]);
    if(init.method==="PATCH")return Response.json({...row,enabled:false});
    if(init.method==="DELETE")return new Response(null,{status:204});
    return Response.json(credentials);
  });
  const {createRemoteApi}=await import("./remote"), api=createRemoteApi("");
  const input = {kind:"webhook",name:"Events",enabled:true,config:{inbound_enabled:true,outbound_enabled:false}} as const;
  expect((await api.load()).bots[0].connectors).toEqual([row]);
  expect(await api.listBotConnectors("bot id")).toEqual([row]);
  expect(await api.createBotConnector("bot id",input)).toEqual(credentials);
  expect(await api.updateBotConnector("bot id","hook id",{enabled:false})).toMatchObject({enabled:false});
  expect(await api.rotateBotConnectorSecret("bot id","hook id","fixture-once")).toEqual(credentials);
  expect(await api.rotateBotConnectorSecret("bot id","hook id")).toEqual(credentials);
  expect(await api.testBotConnector("bot id","hook id")).toEqual(tested);
  expect(await api.getBotConnectorStatus("bot id","hook id")).toEqual(status);
  await api.deleteBotConnector("bot id","hook id");
  const path="/api/v1/bots/bot%20id/connectors", item=path+"/hook%20id";
  expect(calls).toEqual([
    ["GET",path,undefined],["POST",path,input],["PATCH",item,{enabled:false}],
    ["POST",item+"/rotate-secret",{inbound_secret:"fixture-once"}],["POST",item+"/rotate-secret",undefined],
    ["POST",item+"/test",undefined],["GET",item+"/status",undefined],["DELETE",item,undefined],
  ]);
});

it("round-trips personal skill scope and leaves it untouched on unrelated edits",async()=>{
  const session = JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>key==="skiff.auth.session"?session:null});
  const row={id:"s",name:"Review",description:"",version:1,content:"Review",scope:undefined as string|undefined};
  const writes:unknown[]=[];
  vi.stubGlobal("fetch",async (path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path.startsWith("/api/v1/workspace"))return Response.json({skills:[row]});
    if(path==="/api/v1/skills"||path==="/api/v1/skills/s"){
      const body=JSON.parse(String(init.body));
      writes.push([init.method,body.scope]);
      Object.assign(row,body);
      return Response.json({skill_id:"s"});
    }
    throw Error(path);
  });
  const api=(await import("./remote")).createRemoteApi("");
  const skill=(await api.load()).skills[0];
  expect(skill.scope).toBe("both");
  for(const [scope,wire] of [["pai","bot"],["device","worker"],["both","both"]] as const){
    const saved=await api.mutate({type:"skill.save",skill:{...skill,scope}});
    expect(writes.pop()).toEqual(["PATCH",wire]);
    expect(saved.skills[0].scope).toBe(scope);
    await api.mutate({type:"skill.save",skill:{...saved.skills[0],name:"Renamed"}});
    expect(writes.pop()).toEqual(["PATCH",undefined]);
    row.scope=scope;
    expect((await api.load()).skills[0].scope).toBe(scope);
    await api.mutate({type:"skill.save",skill:{...skill,skill_id:"new",scope}});
    expect(writes.pop()).toEqual(["POST",wire]);
  }
});

it("normalizes malformed skill metadata and bindings without dropping usable skills", async () => {
  const session = JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage", {getItem:(key:string) => key === "skiff.auth.session" ? session : null});
  vi.stubGlobal("fetch", async (path:string) => {
    if (path === "/api/me") return Response.json({user_id:"u",subject:"s"});
    if (path === "/api/v1/bot-avatars") return Response.json([]);
    if (path === "/api/v1/workspace?message_limit=30") return Response.json({
      bots:[{id:"one",kind:"member",skill_ids:{}},{id:"two",kind:"member",skill_ids:[null, "s", "unknown"]}],
      skills:[null, {}, {id:"s",name:"Review",description:{},tags:{},version:1}],
    });
    if (path === "/api/v1/recommended-skills") return Response.json([
      null, {}, {id:"rec",name:{},slug:"design",description:null,tags:[null,{}, "UI"]},
    ]);
    throw Error("Unexpected " + path);
  });
  const {createRemoteApi} = await import("./remote");
  const api = createRemoteApi("");
  const state = await api.load();
  expect(state.bots.map(bot => bot.skill_ids)).toEqual([[], ["s"]]);
  expect(state.skills).toEqual([expect.objectContaining({skill_id:"s",name:"Review",description:"",tags:[]})]);
  expect(await api.listRecommendedSkills()).toEqual([{id:"rec",name:"design",slug:"design",description:"",tags:["UI"]}]);
});

it("filters internal skills and bindings; calls the recommended catalog, detail and copy endpoints",async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture-skills",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const references=[{path:"references/layout.md",size:21,content_hash:"fixture"}];
  const rec={id:"catalog id",slug:"paico-design",name:"paico-design",description:"Design",scope:"both",tags:["UI"],recommended_roles:["design"],content_hash:"fixture",reference_count:1,installed:false};
  const personal={id:"personal",name:rec.name,recommended_skill_id:null as string|null,description:"",version:1,source_type:"manual",source_ref:"",content:"# Personal"};
  const copy={...personal,id:"copied",name:rec.name,recommended_skill_id:rec.id,content:"# Design",reference_count:1,references};
  const snapshot={bots:[{id:"member",kind:"member",name:"Member",skill_ids:["personal","hidden","not-returned"]}],skills:[personal,{...personal,id:"hidden",name:"internal-only",builtin:true}],items:[],nodes:[],workers:[],connectors:[],sessions:[]};
  const calls:string[]=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-skills");
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    calls.push(init.method+" "+path);
    if(path==="/api/v1/recommended-skills")return Response.json([rec,{...rec,id:"hidden",slug:"internal-only",builtin:true}]);
    if(path==="/api/v1/recommended-skills/catalog%20id")return Response.json({...rec,content:"# Design",references});
    if(path==="/api/v1/recommended-skills/catalog%20id/install"){
      expect(init.body).toBeUndefined();
      snapshot.skills.push(copy);
      return Response.json(copy,{status:201});
    }
    throw Error("Unexpected "+path);
  });
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  const loaded=await api.load();
  expect(loaded.skills.map(s=>s.skill_id)).toEqual(["personal"]);
  expect(loaded.skills[0].recommended_skill_id).toBeNull();
  expect(loaded.bots[0].skill_ids).toEqual(["personal"]);
  expect(await api.listRecommendedSkills()).toEqual([rec]);
  expect(await api.getRecommendedSkill(rec.id)).toMatchObject({content:"# Design",references});
  expect(await api.installRecommendedSkill(rec.id)).toMatchObject({skill_id:"copied",recommended_skill_id:rec.id,name:"paico-design",version:"1",content:"# Design",reference_count:1,references});
  expect((await api.load()).skills[1]).toMatchObject({skill_id:"copied",recommended_skill_id:rec.id,references});
  expect(calls).toEqual(["GET /api/v1/recommended-skills","GET /api/v1/recommended-skills/catalog%20id","POST /api/v1/recommended-skills/catalog%20id/install"]);
});

it("reads authorized current skill reference bytes as text, distinguishes binary files, and forwards cancellation", async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture-reference",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const controller=new AbortController();
  const fetcher=vi.fn(async(url:string,init:RequestInit)=>{
    expect(init.method).toBe("GET");
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-reference");
    expect(url).toContain("/api/v1/skills/skill%20id/references?");
    const path=new URL(url,"https://example.test").searchParams.get("path");
    if (path==="references/设计 #1.md") {
      expect(init.signal).toBe(controller.signal);
      return Response.json({path,size:14,content:"# 设计说明",binary:false});
    }
    if (path==="scripts/a.bin") return Response.json({path,size:3,content:"",binary:true});
    if (path==="scripts/b.bin") return new Response(new Uint8Array([255,254]));
    return new Response(null,{status:404});
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  expect(await api.skillReferenceContent!("skill id","references/设计 #1.md",controller.signal)).toBe("# 设计说明");
  expect(await api.skillReferenceContent!("skill id","scripts/a.bin")).toBeNull();
  expect(await api.skillReferenceContent!("skill id","scripts/b.bin")).toBeNull();
  await expect(api.skillReferenceContent!("skill id","missing.md")).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledTimes(4);
});

it("posts worker decisions with only the agreed fields, and reloads the handled card", async () => {
  const mem = new Map([["skiff.auth.session", JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const seed = previewSeed().sessions.find(s=>s.session_id==="session-preview-decision")!;
  const ref={task_id:"task",activity_id:"card"};
  const question = {...seed.messages[1].question_card!,...ref};
  const message = {id:"card",role:"assistant",content:"",question_card:question,card_status:null as string|null};
  const snapshot = {bots:[{id:"bot",kind:"member",name:"Member"},{id:"router",kind:"router",name:"Internal route"}],skills:[],nodes:[],tasks:[],workers:[{id:"worker",bot_id:"bot",session_id:"session",status:"waiting_user"},{id:"foreign",user_id:"other",bot_id:"bot",session_id:"session",status:"running"}],connectors:[],
    sessions:[{id:"session",bot_id:"bot",messages:[message],needs_you:true},{id:"router-session",bot_id:"router",messages:[],needs_you:false}]};
  const writes: unknown[] = [];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    expect(path).toBe("/api/v1/sessions/session/worker-decision");
    writes.push([init.method,JSON.parse(String(init.body))]);
    message.card_status="confirmed";
    return new Response(null,{status:204});
  });
  const {createRemoteApi}=await import("./remote");const api=createRemoteApi("");
  const loaded = await api.load();
  expect(loaded.bots.map(b=>b.bot_id)).toEqual(["bot"]);
  expect(loaded.sessions.map(s=>s.session_id)).toEqual(["session"]);
  expect(loaded.sessions[0].messages[0].question_card).toEqual(question);
  expect(loaded.workers).toHaveLength(1);
  expect(loaded.workers[0]).toMatchObject({session_id:"session",status:"waiting_user"});
  const action = {...ref,type:"worker.decision" as const,session_id:"session",worker_id:"worker",question_id:"question",option_id:"merge"};
  await expect(api.mutate({...action,activity_id:""})).rejects.toMatchObject({status:409});
  await expect(api.mutate({...action,task_id:" "})).rejects.toMatchObject({status:409});
  expect(writes).toHaveLength(0);
  const handled = await api.mutate(action);
  expect(handled.sessions[0].messages[0].card_status).toBe("confirmed");
  expect(handled.sessions[0].needs_you).toBe(true); // The snapshot, not the card receipt, owns attention.
  await api.mutate({...action,custom_input:"Keep dates"});
  await api.mutate({...action,option_id:"cancel"});
  expect(writes).toEqual([
    ["POST",{...ref,worker_id:"worker",question_id:"question",option_id:"merge"}],
    ["POST",{...ref,worker_id:"worker",question_id:"question",option_id:"merge",custom_input:"Keep dates"}],
    ["POST",{...ref,worker_id:"worker",question_id:"question",option_id:"cancel"}],
  ]);
});

it("loads scheduled tasks and limits in the workspace snapshot and uses the three schedule endpoints",async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture-schedules",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const seed=previewSeed();
  const snapshot={bots:[],skills:[],nodes:[],tasks:[],workers:[],connectors:[],sessions:[],schedules:seed.schedules,schedule_limits:{max_active:25,min_interval_hours:24}};
  const writes: unknown[]=[];
  let conflict: string | undefined;
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-schedules");
    if(path==="/api/me")return Response.json({user_id:"user-owner",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(conflict)return Response.json({code:conflict,error:"Conflict"},{status:409});
    writes.push([path,init.method,init.body ? JSON.parse(String(init.body)) : undefined]);
    if(path==="/api/v1/schedules/schedule-daily"&&init.method==="PATCH"){
      snapshot.schedules[0]={...snapshot.schedules[0],status:"paused",enabled:false,next_run_at:null};
      return Response.json(snapshot.schedules[0]);
    }
    if(path==="/api/v1/schedules/schedule-daily/run")return Response.json({status:"accepted",schedule_id:"schedule-daily"},{status:202});
    if(path==="/api/v1/schedules/schedule-daily"&&init.method==="DELETE"){
      snapshot.schedules=snapshot.schedules.filter(s=>s.id!=="schedule-daily");
      return new Response(null,{status:204});
    }
    throw Error("Unexpected request "+path);
  });
  const {createRemoteApi}=await import("./remote");const api=createRemoteApi("");
  const loaded=await api.load();
  expect(loaded.schedules).toEqual(seed.schedules);
  expect(loaded.schedule_limits).toEqual(snapshot.schedule_limits);
  expect((await api.mutate({type:"schedule.toggle",schedule_id:"schedule-daily",enabled:false})).schedules[0]).toMatchObject({enabled:false,status:"paused"});
  await api.mutate({type:"schedule.run",schedule_id:"schedule-daily"});
  expect((await api.mutate({type:"schedule.delete",schedule_id:"schedule-daily"})).schedules).toHaveLength(2);
  expect(writes).toEqual([
    ["/api/v1/schedules/schedule-daily","PATCH",{enabled:false}],
    ["/api/v1/schedules/schedule-daily/run","POST",undefined],
    ["/api/v1/schedules/schedule-daily","DELETE",undefined],
  ]);
  conflict="SCHEDULE_LIMIT_REACHED";
  await expect(api.mutate({type:"schedule.toggle",schedule_id:"schedule-research",enabled:true})).rejects.toMatchObject({status:409,code:conflict});
  conflict="SCHEDULE_ALREADY_RUNNING";
  await expect(api.mutate({type:"schedule.run",schedule_id:"schedule-research"})).rejects.toMatchObject({status:409,code:conflict});
});

describe("CLI model and Worker settings wire contract",()=>{
  it("686 ignores legacy storage and forbids physical management before sending",async()=>{
    const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture-login",email:"user@example.test",expiresAt:Date.now()+60000})]]);
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
    let used=10;
    const node={node_id:"cloud",name:"Cloud Computer",device_type:"cloud",online:true,owned:true,agents:[{id:"record",engine:"agy",enabled:true}],free_bytes:0};
    const snapshot={cursor:"one",nodes:[node],schedules:[{timezone:"Europe/Paris"},{}],profile:{user_id:"user",preferred_timezone:null}};
    const writes:unknown[]=[];
    vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
      if(path==="/api/me")return Response.json({user_id:"user",subject:"subject",cloud_storage:{used_bytes:used,quota_bytes:100,free_bytes:100-used,bot_used_bytes:used,worker_used_bytes:0}});
      if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
      if(path.startsWith("/api/v1/workspace/delta?"))return Response.json({cursor:"two",nodes:[node]});
      if(path==="/api/v1/bot-avatars")return Response.json([]);
      if(path==="/api/v1/me/profile"){
        writes.push([path,init.method,JSON.parse(String(init.body))]);
        return Response.json({user_id:"user",preferred_timezone:"Asia/Shanghai"});
      }
      writes.push(path);
      throw Error("Unexpected request "+path);
    });
    const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
    const workspace=await api.load(),loaded=workspace.nodes[0];
    expect(workspace.schedules.map(s=>s.timezone)).toEqual(["Europe/Paris",Intl.DateTimeFormat().resolvedOptions().timeZone]);
    expect(loaded).not.toHaveProperty("cloud_storage");
    used=30;
    expect((await api.sync!({domains:["nodes"]})).nodes[0]).not.toHaveProperty("cloud_storage");
    await expect(api.mutate({type:"node.agent.save",node_id:"cloud",agent:loaded.agents[0]})).rejects.toThrow();
    await expect(api.mutate({type:"node.default-worker",node_id:"cloud",engine:"agy"})).rejects.toThrow();
    await expect(api.mutate({type:"node.agent.enable",node_id:"cloud",engine:"agy",enabled:true})).rejects.toThrow();
    await expect(api.mutate({type:"node.agent.delete",node_id:"cloud",agent_id:loaded.agents[0].agent_id})).rejects.toThrow();
    await expect(api.triggerNodeUpdate("cloud")).rejects.toThrow();
    await expect(api.probeNodeAgents("cloud")).rejects.toThrow();
    await expect(api.manageNodeCLI("cloud","codex","install")).rejects.toThrow();
    await expect(api.resetCredits("cloud","id")).rejects.toThrow();
    await expect(api.consumeResetCredit("cloud","id","credit","key")).rejects.toThrow();
    await api.updateRegion!({preferred_timezone:"Asia/Shanghai"});
    memory.set("skiff.auth.session",JSON.stringify({token:"second-login",email:"other@example.test",expiresAt:Date.now()+60000}));
    await expect(api.updateRegion!({preferred_timezone:"Asia/Tokyo"})).rejects.toMatchObject({name:"AbortError"});
    expect(writes).toEqual([["/api/v1/me/profile","PATCH",{preferred_timezone:"Asia/Shanghai"}]]);
  });
  it("uses the user bearer, strips non-public catalog fields and sends only allowed built-in edits",async()=>{
    const memory=new Map<string,string>([["skiff.auth.session",JSON.stringify({token:"fixture-login",email:"user@example.test",expiresAt:Date.now()+60000})]]);
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
    const node={...host.attached.body.nodes[0],owned:true,host_protocol:1,capabilities:{configure_agents:true},node_id:"desktop",name:"Desktop",online:true,device_type:"desktop",os_version:" macOS 15.4 ",allowed_repos:["/test/repos"],default_worker_engine:null as string|null,supports_agents:true,agent_probes:[{engine:"codex",found:true,runnable:true,available:true,status:"available",default_model:"codex/model",default_thinking:"medium",path:"/private/cli",models:[{id:"codex/model",supported_thinking_levels:["medium","high"],default_thinking:"medium",private:"hidden"}]}],agents:[] as Array<{id:string;name:string;engine:string;enabled:boolean;ready:boolean;model:string;thinking:string}>};
    const snapshot={...host.zero.body,bots:[],skills:[],nodes:[node],tasks:[],workers:[],connectors:[],sessions:[]};
    const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
      expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-login");
      if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
      if(path==="/api/v1/workspace?message_limit=30"||path.startsWith("/api/v1/workspace/delta?"))return Response.json(snapshot);
      if(path==="/api/v1/bot-avatars")return Response.json([]);
      if(path==="/api/v1/nodes/desktop/agents"&&init.method==="POST"){
        expect(JSON.parse(String(init.body))).toEqual({engine:"codex",enabled:true});
        node.agents.push({id:"dddddddddddddddddddddddddddddddd",name:"Codex",engine:"codex",enabled:true,ready:true,model:"",thinking:""});
        return Response.json(node.agents.at(-1),{status:201});
      }
      if(path==="/api/v1/nodes/desktop/agents/dddddddddddddddddddddddddddddddd"&&init.method==="PATCH"){
        const body=JSON.parse(String(init.body));
        expect(body).toEqual(body.enabled===false?{enabled:false}:{model:"codex/model",thinking:"medium"});
        Object.assign(node.agents[0],body);return Response.json(node.agents[0]);
      }
      if(path==="/api/v1/nodes/desktop"&&init.method==="PATCH"){
        const body=JSON.parse(String(init.body));
        expect(body).toEqual({default_worker_engine:"codex"});
        node.default_worker_engine="codex";
        return Response.json(node);
      }
      throw Error("Unexpected request "+path);
    });
    vi.stubGlobal("fetch",fetcher);
    const {createRemoteApi}=await import("./remote");
    const api=createRemoteApi("");
    const loaded=await api.load();
    expect(loaded.nodes[0].os_version).toBe("macOS 15.4");
    expect(loaded.nodes[0]).not.toHaveProperty("allowed_repos");
    expect(loaded.nodes[0].agent_probes?.[0]).toMatchObject({engine:"codex",status:"available",default_model:"codex/model",models:[{id:"codex/model",supported_thinking_levels:["medium","high"],default_thinking:"medium"}]});
    expect(JSON.stringify(loaded.nodes[0].agent_probes)).not.toContain("/private");
    api.hosts!.connection(true);await api.load();
    const enabled=await api.mutate({type:"node.agent.enable",node_id:"desktop",engine:"codex",enabled:true});
    const remoteAgent=enabled.nodes[0].agents[0];
    expect((await api.mutate({type:"node.agent.save",node_id:"desktop",agent:{...remoteAgent,model:"codex/model",thinking:"medium"}})).nodes[0].agents[0]).toMatchObject({model:"codex/model",thinking:"medium"});
    expect((await api.mutate({type:"node.agent.enable",node_id:"desktop",engine:"codex",enabled:false})).nodes[0].agents[0].enabled).toBe(false);
    const assigned=await api.mutate({type:"node.default-worker",node_id:"desktop",engine:"codex"});
    expect(assigned.nodes[0].default_worker_engine).toBe("codex");
  });
});

describe("chat attachment wire contract",()=>{
  it("sends multipart files and attachment IDs with bearer authentication, and never embeds credentials into content URLs",async()=>{
    vi.stubGlobal("navigator", { language: "zh-CN" });
    const memory=new Map<string,string>([["skiff.auth.session",JSON.stringify({token:"fixture-login",email:"user@example.test",expiresAt:Date.now()+60000})]]);
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
    const attachment={id:"attachment-id",filename:"photo.png",mime_type:"image/png",size_bytes:8,kind:"image",content_url:"/api/v1/attachments/attachment-id/content"};
    const localFile={node_id:"desktop-local-node",device_name:"Desk",name:"archive.bin",path:"/work/archive.bin",size_bytes:1_000_000_000_000,is_directory:false};
    const session={id:"session",bot_id:"bot",title:"新会话",status:"idle",last_message_at:new Date().toISOString(),messages:[] as any[]};
    const snapshot={bots:[{id:session.bot_id,kind:"member"}],skills:[],nodes:[],tasks:[],workers:[],connectors:[],sessions:[session]};
    const bytes=new Uint8Array([137,80,78,71,13,10,26,10]);
    const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
      expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-login");
      expect(path).not.toContain("access_token");expect(path).not.toContain("fixture-login");
      if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
      if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
      if(path==="/api/v1/bot-avatars")return Response.json([]);
      if(path==="/api/v1/attachments"&&init.method==="POST"){
        expect(init.body).toBeInstanceOf(FormData);
        const form=init.body as FormData;expect(form.get("bot_id")).toBe("bot");expect(form.get("session_id")).toBe("session");expect(form.get("target_node_id")).toBe("host");
        expect((form.get("file") as File).name).toBe("photo.png");
        expect((init.headers as Record<string,string>)["Content-Type"]).toBeUndefined();
        return form.get("file") instanceof File&&(form.get("file") as File).size===8?Response.json(attachment):Response.json({code:"CLOUD_STORAGE_QUOTA_EXCEEDED"},{status:413});
      }
      if(path==="/api/v1/attachments/attachment-id/content"){
        expect(init.redirect).toBe("error");
        return new Response(bytes,{headers:{"Content-Type":"image/png"}});
      }
      if(path==="/api/v1/bots/bot/chat") {
        const body=JSON.parse(String(init.body));
        if(body.local_files){
          expect(body).toEqual({message:"",client_message_id:expect.stringMatching(/^[0-9a-f]{32}$/),session_id:"session",execute:false,local_files:[localFile]});
          const message={id:"local",content:"",role:"user",local_files:[localFile],attachments:[]};
          session.messages.push(message);
          return Response.json({queued:true,session,message},{status:202});
        }
        expect(body).toEqual({message:"",client_message_id:expect.stringMatching(/^[0-9a-f]{32}$/),session_id:"session",execute:false,attachment_ids:[attachment.id]});
        session.messages=[{id:"message",content:"",role:"user",attachments:[attachment]}];return Response.json({text:"ok"});
      }
      if(path==="/api/v1/attachments/attachment-id"&&init.method==="DELETE")return new Response(null,{status:204});
      throw Error("Unexpected request "+path);
    });
    vi.stubGlobal("fetch",fetcher);
    const {createRemoteApi}=await import("./remote");const api=createRemoteApi("");
    await api.load();const image=await api.uploadAttachment(new File([bytes],"photo.png",{type:"image/png"}),{bot_id:"bot",session_id:"session",target_node_id:"host"});
    expect(image).toEqual(attachment);
    expect(new Uint8Array(await (await api.attachmentContent(image.id)).arrayBuffer())).toEqual(bytes);
    const span={start:2,end:6,size:8};
    fetcher.mockImplementationOnce(async(_,init)=>{
      expect(new Headers(init.headers).get("Range")).toBe("bytes=2-6");
      return new Response(bytes.slice(2,7),{status:206,headers:{
        "Accept-Ranges":"bytes","Content-Range":"bytes 2-6/8","Content-Length":"5"}});
    });
    expect(new Uint8Array(await (await api.attachmentContent(image.id,undefined,span)).arrayBuffer())).toEqual(bytes.slice(2,7));
    const invalid:Record<string,string>[]=[{"Content-Range":"bytes 2-6/8"},{"Content-Range":"bytes 2-6/9","Accept-Ranges":"bytes"}];
    for(const headers of invalid){
      fetcher.mockResolvedValueOnce(new Response(bytes.slice(2,7),{status:206,headers:{...headers,"Content-Length":"5"}}));
      await expect(api.attachmentContent(image.id,undefined,span)).rejects.toThrow();
    }
    fetcher.mockResolvedValueOnce(new Response(bytes.slice(2,7),{status:206}));
    await expect(api.attachmentContent(image.id)).rejects.toThrow();
    const large=new Response(bytes,{headers:{"Content-Length":"3145728","Content-Type":"image/png"}});
    const wrong=new Response(bytes,{headers:{"Content-Length":"9","Content-Type":"application/pdf"}});
    for(const response of [large,wrong]){
      const cancel=vi.spyOn(response.body!,"cancel");
      fetcher.mockResolvedValueOnce(response);
      const result=api.attachmentContent(image.id,undefined,"inline");
      if(response===large)await expect(result).rejects.toMatchObject({message:"TOO_LARGE",size:3145728});
      else await expect(result).rejects.toThrow();
      expect(cancel).toHaveBeenCalledOnce();
    }
    fetcher.mockResolvedValueOnce(Response.json({code:"NODE_OFFLINE"},{status:409}));
    await expect(api.attachmentContent(image.id)).rejects.toThrow("NODE_OFFLINE");
    await expect(api.uploadAttachment(new File(["large"],"photo.png"),{bot_id:"bot",session_id:"session",target_node_id:"host"})).rejects.toThrow("存储空间不足");
    const state=await api.send({session_id:"session",content:"",agent_id:"",attachment_ids:[image.id]},()=>{});
    expect(state.sessions[0].messages[0].attachments).toEqual([image]);
    const onAccepted=vi.fn();
    const withLocal=await api.send({session_id:"session",content:"",agent_id:"",local_files:[localFile],onAccepted},()=>{});
    expect(onAccepted.mock.calls[0][0]).toMatchObject({content:"",local_files:[localFile]});
    expect(withLocal.sessions[0].messages.find(m=>m.message_id==="local")?.local_files).toEqual([localFile]);
    await api.deleteAttachment(image.id);
  });
});

it("ignores legacy items, answers the bound task and distinguishes approval expiry from a model outage",async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const items=[{id:"old",title:"Legacy",status:"needs-you"}];
  const writes:unknown[]=[];
  let chatStatus=409;
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({items});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/bots/bot/chat")return Response.json({code:"APPROVAL_EXPIRED",session_id:"s",message_id:"turn"},{status:chatStatus});
    writes.push([path,init.method,JSON.parse(String(init.body))]);
    return new Response(null,{status:204});
  });
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi(""),state=await api.load();
  expect(state).not.toHaveProperty("items");
  expect(writes).toEqual([]);
  const ref={task_id:"owner-task",activity_id:"original",expected_version:4};
  await api.mutate({type:"task.answer",...ref,cancel:false,decision:"Proceed"});
  expect(writes).toEqual([["/api/v1/tasks/owner-task","PATCH",{...ref,status:"done",decision:"Proceed"}]]);
  for(chatStatus of [409,503]){
    vi.stubGlobal("navigator", { language: chatStatus === 409 ? "zh-CN" : "en-US" });
    await expect(api.send({bot_id:"bot",session_id:"s",content:"test",agent_id:""},()=>{}))
      .rejects.toMatchObject({code:"APPROVAL_EXPIRED",message:chatStatus === 409 ? "审批已超时，请重新发起。" : "Approval timed out. Please request again.",message_id:"turn"});
  }
});

it("normalizes Worker cards, failed turns and server drafts before retry and cancel",async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"local-fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const workers=[{id:"job",status:"failed",summary:"任务结束",error:"失败原因"}];
  const draft={id:"draft",kind:"file",filename:"test.txt",size_bytes:12};
  const snapshot={bots:[{id:"bot",kind:"member"}],skills:[],nodes:[],tasks:[],workers:workers.map(w=>({...w,session_id:"session"})),sessions:[{id:"session",bot_id:"bot",status:"idle",needs_you:true,draft_attachments:[draft],messages:[{id:"turn",role:"user",content:"原消息",status:"failed",error:"云模型不可用"},{id:"card",role:"assistant",content:"确认",card_status:"canceled"}]}]};
  const writes:unknown[]=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    writes.push([path,init.method,JSON.parse(String(init.body))]);return new Response(null,{status:204});
  });
  const {createRemoteApi}=await import("./remote");const api=createRemoteApi("");
  const loaded=await api.load();expect(loaded.sessions[0].draft_attachments).toEqual([draft]);expect(loaded.sessions[0].messages[0]).toMatchObject({status:"failed",error:"云模型不可用"});expect(loaded.sessions[0].messages[1]).toMatchObject({card_status:"canceled"});
  expect(loaded.workers[0]).toMatchObject({worker_id:"job",session_id:"session",status:"failed"});
  await api.mutate({type:"session.retry",session_id:"session",message_id:"turn"});await api.mutate({type:"execution.confirm",task_id:"t",activity_id:"a",session_id:"session",confirm:false});
  await api.mutate({type:"approval.answer",task_id:"t2",activity_id:"a2",session_id:"session",approval_id:"grant",decision:"deny"});
  expect(writes).toEqual([["/api/v1/sessions/session/retry","POST",{message_id:"turn"}],["/api/v1/sessions/session/execution","POST",{task_id:"t",activity_id:"a",confirm:false}],["/api/v1/sessions/session/approvals/grant","POST",{task_id:"t2",activity_id:"a2",decision:"deny"}]]);
});

it("initializes notifications and deletion markers from workspace and sends notification commands without an extra snapshot", async () => {
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const failure={id:"n",user_id:"u",status:"pending",kind:"bot.delete",title:"删除失败",attempts:1};
  let snapshots=0;
  const fetcher=vi.fn(async (url:string,init:RequestInit) => {
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture");
    if(url==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(url==="/api/v1/workspace?message_limit=30"){snapshots++;return Response.json({bots:[{id:"b",kind:"member",name:"B",deleting_at:"now"}],notifications:[failure,{...failure,id:"resolved",status:"resolved"}],skills:[],nodes:[],tasks:[],workers:[],connectors:[],sessions:[]});}
    if(url==="/api/v1/bot-avatars")return Response.json([]);
    if(url==="/api/v1/notifications/n/retry" && init.method==="POST")return Response.json({status:"accepted",notification_id:"n"},{status:202});
    if(url==="/api/v1/notifications/n/dismiss" && init.method==="POST")return Response.json({...failure,status:"dismissed"});
    throw Error("Unexpected request "+url);
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote"); const api=createRemoteApi("");
  const state=await api.load();
  expect(state.notifications).toEqual([failure]);
  expect(state.bots[0].deleting_at).toBe("now");
  expect(await api.retryNotification!("n")).toMatchObject({status:"accepted"});
  expect(await api.dismissNotification!("n")).toMatchObject({status:"dismissed"});
  expect(snapshots).toBe(1);
});

it("registers the desktop OS version without legacy allowed_repos and ignores invalid wire versions",async()=>{
  vi.resetModules();
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const runner={running:true,configured:true,node_id:"desktop",name:"Local",os_version:"macOS 15.4",allowed_repos:["/local/private/path"]};
  vi.stubGlobal("window",{skiffDesktop:{isDesktop:true,hostname:"Local",runnerStatus:async()=>runner,configureRunner:async()=>runner,startRunner:async()=>runner}});
  const nodes=[{node_id:"desktop",name:"Local",device_type:"desktop",online:true,os_version:" macOS 15.4 ",allowed_repos:["/wire/private/path"]},{node_id:"empty",name:"Empty",os_version:"  "},{node_id:"invalid",name:"Invalid",os_version:15}];
  const register=vi.fn();
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
    if(path==="/api/v1/nodes/register-device"){register(JSON.parse(String(init.body)));return Response.json({});}
    if(path==="/api/v1/nodes/desktop/agents"||path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({bots:[],skills:[],nodes,tasks:[],workers:[],connectors:[],sessions:[]});
    throw Error("Unexpected request "+path);
  });
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  const loaded=await api.load();
  await vi.waitFor(()=>expect(register).toHaveBeenCalledWith(expect.objectContaining({node_id:"desktop",os_version:"macOS 15.4"})));
  expect(register.mock.calls[0][0]).not.toHaveProperty("allowed_repos");
  expect(loaded.nodes[0]).not.toHaveProperty("allowed_repos");
  expect(loaded.nodes.map(n=>n.os_version)).toEqual(["macOS 15.4",undefined,undefined]);
});

describe("desktop runner boot",()=>{
  async function fixture(){
    vi.resetModules();
    const session={token:"fixture",email:"fixture@test",expiresAt:Date.now()+900000,loginId:"desktop-login"};
    const runner={running:false,configured:true,node_id:"desktop",name:"Local"};
    let authSession:(value:typeof session|null)=>void=()=>{};
    const bridge={
      isDesktop:true,hostname:"Local",
      serverSettings:async()=>({baseUrl:"https://gateway.example.test",clientId:"desktop"}),
      authSession:async()=>session,
      onAuthSession:(listener:typeof authSession)=>{authSession=listener;return()=>{};},
      runnerStatus:vi.fn(async()=>runner),
      configureRunner:vi.fn(async()=>runner),
      startRunner:vi.fn(async()=>{runner.running=true;return {...runner};}),
      stopRunner:vi.fn(async()=>runner),
    };
    const events=Object.assign(new EventTarget(),{skiffDesktop:bridge});
    vi.stubGlobal("window",events);
    const notices:unknown[]=[];
    const mem=new Map<string,string>();
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
    const snapshot={bots:[{id:"bot",kind:"member",name:"Fixture"}],skills:[],nodes:[{node_id:"desktop",name:"Local",device_type:"desktop",owned:true,online:false}],tasks:[],workers:[],connectors:[],sessions:[]};
    const fetcher=vi.fn(async(path:string,_init:RequestInit)=>{
      if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
      if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
      if(path==="/api/v1/bot-avatars")return Response.json([{id:"mascot:cloudlet",file_id:"avatar-file",filename:"cloudlet-"+"a".repeat(64)+".png",protected:true}]);
      if(path==="/api/v1/nodes/register-device")return Response.json({});
      if(path==="/api/v1/nodes/desktop/agents")return Response.json([]);
      throw Error("Unexpected request "+path);
    });
    vi.stubGlobal("fetch",fetcher);
    const {initializeDesktopAuth}=await import("./auth");
    await initializeDesktopAuth();
    const {createRemoteApi}=await import("./remote");
    const api=createRemoteApi("");
    api.observeLocalRunner!(()=>notices.push(api.localRunnerStatus!()));
    return {api,bridge,notices,fetcher,authSession:(value:typeof session|null)=>authSession(value),session,runner};
  }
  it("tracks explicit guide decisions through partial reads and isolates a later login",async()=>{
    const {api,fetcher,authSession,session}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    let field:unknown;
    let sequence=0;
    fetcher.mockImplementation(async(path,init)=>path.startsWith("/api/v1/workspace") ?
      Response.json({cursor:String(++sequence),show_onboarding_guide:field,
        ...(field===false && {bots:[],sessions:[{id:"stale",bot_id:"deleted",messages:[]}]})}) : normal(path,init));
    expect((await api.load()).show_onboarding_guide).toBeUndefined();
    field="true";
    expect((await api.sync!()).show_onboarding_guide).toBeUndefined();
    field=true;
    expect((await api.sync!()).show_onboarding_guide).toBe(true);
    field=undefined;
    expect((await api.sync!()).show_onboarding_guide).toBe(true);
    field=false;
    expect(await api.sync!()).toMatchObject({show_onboarding_guide:false,bots:[],sessions:[]});
    field=true;
    expect((await api.load()).show_onboarding_guide).toBe(false);
    authSession({...session,loginId:"other-login",email:"other@example.test"});
    expect((await api.load()).show_onboarding_guide).toBe(true);
  });

  it("returns the workspace while startup is pending, deduplicates loads and sanitizes a rejected IPC",async()=>{
    const {api,bridge,notices,fetcher,runner}=await fixture();
    let reject!:(error:Error)=>void;
    bridge.startRunner.mockImplementation(()=>new Promise((_,fail)=>{reject=fail;}));
    const loaded=await api.load();
    expect(loaded.account).toMatchObject({user_id:"user",email:"fixture@test"});
    expect(loaded.bots).toHaveLength(1);
    expect(loaded.avatar_pool).toEqual([{id:"mascot:cloudlet",file_id:"avatar-file",filename:"cloudlet-"+"a".repeat(64)+".png",protected:true}]);
    expect(loaded.nodes[0]).toMatchObject({local:false,node_id:"desktop"});
    await vi.waitFor(()=>expect(bridge.startRunner).toHaveBeenCalledOnce());
    await api.load();
    expect(fetcher.mock.calls.filter(([path])=>path==="/api/v1/nodes/register-device")).toHaveLength(1);
    expect(bridge.startRunner).toHaveBeenCalledOnce();
    reject(Error("Error invoking remote method 'skiff:runner-start': Error: 无法扫描本机 Agent"));
    await vi.waitFor(()=>expect(notices.slice(-2)).toEqual(["pending","failed"]));
    await api.load();
    expect(bridge.startRunner).toHaveBeenCalledOnce();
    bridge.startRunner.mockResolvedValue({...runner,running:true});
    expect(await api.retryLocalRunner!()).toBe(true);
    expect(bridge.startRunner).toHaveBeenCalledTimes(2);
    expect(notices.slice(-2)).toEqual(["pending","ready"]);
  });
  it("isolates unavailable runner status from a complete workspace",async()=>{
    const {api,bridge,notices}=await fixture();
    bridge.runnerStatus.mockRejectedValue(Error("Error invoking remote method 'skiff:runner-status': Error: unavailable"));
    const loaded=await api.load();
    expect(loaded.account?.user_id).toBe("user");
    expect(loaded.nodes[0].local).toBe(false);
    await vi.waitFor(()=>expect(notices.slice(-2)).toEqual(["pending","failed"]));
    expect(bridge.configureRunner).not.toHaveBeenCalled();
  });
  it.each(["runnerStatus","configureRunner","startRunner"] as const)("bounds %s and joins retries without replaying a late IPC",async method=>{
    const {api,bridge,runner,fetcher}=await fixture();
    let finish!:(value:typeof runner)=>void;
    bridge[method].mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    vi.useFakeTimers();
    try {
      await api.load();
      await vi.advanceTimersByTimeAsync(0);
      expect(api.localRunnerStatus!()).toBe("pending");
      const joined=api.retryLocalRunner!();
      await vi.advanceTimersByTimeAsync(8001);
      expect(await joined).toBe(false);
      expect(api.localRunnerStatus!()).toBe("failed");
      expect(await Promise.all([api.retryLocalRunner!(),api.retryLocalRunner!()])).toEqual([true,true]);
      finish({...runner,running:true});
      await vi.advanceTimersByTimeAsync(0);
      expect(api.localRunnerStatus!()).toBe("ready");
      expect(bridge.startRunner).toHaveBeenCalledTimes(method==="startRunner"?2:1);
      expect(fetcher.mock.calls.filter(([url])=>url.endsWith("register-device"))).toHaveLength(method==="runnerStatus"?1:2);
    }finally{vi.useRealTimers();}
  });
  it("syncs a local agent toggle to the runner without explicitly starting or stopping it, unlike remote toggles",async()=>{
    const {api,bridge,fetcher}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    let localEnabled=false;
    fetcher.mockImplementation(async(path,init)=>{
      if(path.startsWith("/api/v1/workspace"))return Response.json({...host.zero.body,
        nodes:["desktop","other"].map(node_id=>({...host.attached.body.nodes[0],node_id,
          owned:true,host_protocol:1,capabilities:{configure_agents:true}}))});
      if(path==="/api/v1/nodes/desktop/agents"){
        if(init.method==="POST")localEnabled=true;
        return Response.json(localEnabled?[{id:"codex-record",engine:"codex",enabled:true}]:[]);
      }
      if(path==="/api/v1/nodes/other/agents"&&init.method==="POST")return Response.json({id:"other-record",engine:"codex",enabled:true});
      return normal(path,init);
    });
    await api.load();await vi.waitFor(()=>expect(bridge.startRunner).toHaveBeenCalledOnce());
    api.hosts!.connection(true);
    expect((await api.load()).nodes.map(n=>n.local)).toEqual([true,false]);
    bridge.configureRunner.mockClear();bridge.startRunner.mockClear();
    await api.mutate({type:"node.agent.enable",node_id:"desktop",engine:"codex",enabled:true});
    expect(bridge.configureRunner).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({user_id:"user",agents:[{kind:"codex",enabled:true}]}));
    bridge.configureRunner.mockClear();
    await api.mutate({type:"node.agent.enable",node_id:"other",engine:"codex",enabled:true});
    expect(bridge.configureRunner).not.toHaveBeenCalled();
    expect(bridge.startRunner).not.toHaveBeenCalled();expect(bridge.stopRunner).not.toHaveBeenCalled();
  });
  it("keeps the local shell usable on a failed cloud snapshot without starting or registering the runner",async()=>{
    const {api,bridge,fetcher}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    fetcher.mockImplementation(async(path,init)=>path==="/api/v1/workspace?message_limit=30"?Response.json({},{status:503}):normal(path,init));
    const offline=await api.load();
    expect(offline.offline).toBe(true);
    expect(offline.account?.email).toBe("fixture@test");
    expect(offline.nodes[0]).toMatchObject({local:true,node_id:"desktop"});
    expect(offline.bots).toEqual([]);
    expect(bridge.startRunner).not.toHaveBeenCalled();
    expect(fetcher.mock.calls.some(([path])=>path==="/api/v1/nodes/register-device")).toBe(false);
    fetcher.mockImplementation(normal);
    const online=await api.load();
    expect(online.offline).toBeUndefined();
    expect(online.bots[0].name).toBe("Fixture");
    await vi.waitFor(()=>expect(bridge.startRunner).toHaveBeenCalledOnce());
  });
  it("does not replay a pending registration across an outage",async()=>{
    const {api,bridge,fetcher,notices}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    let reject!:(error:Error)=>void;
    fetcher.mockImplementation((path,init)=>path==="/api/v1/nodes/register-device"
      ?new Promise((_,fail)=>{reject=fail;}):normal(path,init));
    await api.load();
    await vi.waitFor(()=>expect(reject).toBeTypeOf("function"));
    fetcher.mockImplementation(async(path,init)=>path==="/api/v1/workspace?message_limit=30"?Response.json({},{status:503}):normal(path,init));
    expect((await api.load()).offline).toBe(true);
    fetcher.mockImplementation(normal);
    expect((await api.load()).offline).toBeUndefined();
    reject(new TypeError("Failed to fetch"));
    await vi.waitFor(()=>expect(api.localRunnerStatus!()).toBe("failed"));
    expect(bridge.startRunner).not.toHaveBeenCalled();
    expect(fetcher.mock.calls.filter(([path])=>path==="/api/v1/nodes/register-device")).toHaveLength(1);
    expect(notices.filter(Boolean)).toEqual(["pending","failed"]);
  });
  it("offers manual recovery if the process exits before it connects",async()=>{
    const {api,bridge,runner}=await fixture();
    await api.load();
    await vi.waitFor(()=>expect(api.localRunnerStatus!()).toBe("ready"));
    bridge.runnerStatus.mockResolvedValueOnce({...runner,running:false});
    await api.load();
    expect(api.localRunnerStatus!()).toBe("failed");
    expect(bridge.startRunner).toHaveBeenCalledOnce();
    expect(await api.retryLocalRunner!()).toBe(true);
    expect(bridge.startRunner).toHaveBeenCalledTimes(2);
  });
  it("stops the registered local runner when a node-only delta removes it, even with slow runner IPC",async()=>{
    const {api,bridge,fetcher}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    fetcher.mockImplementation(async(path,init)=>{
      if(path==="/api/v1/workspace?message_limit=30")return Response.json({...await (await normal(path,init)).json(),cursor:"0"});
      if(path.startsWith("/api/v1/workspace/delta"))return Response.json({cursor:"1",nodes:[]});
      return normal(path,init);
    });
    const loaded=await api.load();expect(loaded.nodes[0].local).toBe(false);
    await vi.waitFor(()=>expect(bridge.startRunner).toHaveBeenCalledOnce());
    let finish!:(value:Awaited<ReturnType<typeof bridge.runnerStatus>>)=>void;
    bridge.runnerStatus.mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
    expect((await api.sync!({domains:["nodes"]})).nodes).toEqual([]);
    await vi.waitFor(()=>expect(bridge.stopRunner).toHaveBeenCalledOnce());
    finish({running:false,configured:true,node_id:"desktop",name:"Local"});
    expect(fetcher.mock.calls.filter(([path])=>path==="/api/v1/workspace?message_limit=30")).toHaveLength(1);
  });
  it("never reuses another user's in-memory workspace after sign-out",async()=>{
    const {api,authSession,session,fetcher}=await fixture();
    expect((await api.load()).bots).toHaveLength(1);
    authSession(null);
    expect((await api.load()).account).toBeNull();
    authSession({...session,loginId:"other-login",email:"other@example.test"});
    fetcher.mockRejectedValue(new TypeError("Failed to fetch"));
    const offline=await api.load();
    expect(offline.account?.email).toBe("other@example.test");
    expect(offline.bots).toEqual([]);
    expect(offline.sessions).toEqual([]);
  });
  it("ignores an old registration or startup result after sign-out",async()=>{
    const {api,bridge,notices,authSession}=await fixture();
    let reject!:(error:Error)=>void;
    bridge.startRunner.mockImplementation(()=>new Promise((_,fail)=>{reject=fail;}));
    await api.load();
    await vi.waitFor(()=>expect(bridge.startRunner).toHaveBeenCalledOnce());
    authSession(null);
    expect((await api.load()).account).toBeNull();
    reject(Error("Error invoking remote method 'skiff:runner-start': Error: unavailable"));
    await vi.waitFor(()=>expect(bridge.stopRunner).toHaveBeenCalledOnce());
    expect(notices.filter(Boolean)).toEqual(["pending"]);
    expect(api.localRunnerStatus!()).toBeUndefined();
  });
});

it("cancels an active Worker by encoded ID with an authenticated bodyless POST", async () => {
  const mem = new Map([["skiff.auth.session", JSON.stringify({token:"fixture-cancel",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const fetcher = vi.fn(async (url:string, init:RequestInit) => {
    expect(url).toBe("https://skiff.test/api/v1/sessions/room%20%2F%201/workers/cancel");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({activities:["a","b"]});
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer fixture-cancel");
    return Response.json({canceled_workers:2});
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("https://skiff.test/");
  await expect(api.cancelWorkers("room / 1",["a","b"])).resolves.toBe(2);
  expect(fetcher).toHaveBeenCalledOnce();
  fetcher.mockResolvedValueOnce(Response.json({error:"Already ended"},{status:409}));
  await expect(api.cancelWorkers("room / 1",["a","b"])).rejects.toMatchObject({status:409});
});


it("A-1 drops late workspace, search, task history and attachment responses after a login switch",async()=>{
  const mem=new Map<string,string>();
  const login=(id:string)=>mem.set("skiff.auth.session",JSON.stringify({token:id,email:id+"@test",loginId:id,expiresAt:Date.now()+900_000}));
  const store={getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)};
  vi.stubGlobal("sessionStorage",store);vi.stubGlobal("localStorage",store);
  const pending:Array<()=>void>=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    const owner=new Headers(init.headers).get("Authorization")?.slice(7);
    if(path==="/api/me")return Response.json({user_id:owner,subject:owner});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(owner==="first")await new Promise<void>(resolve=>pending.push(resolve));
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({cursor:owner,sessions:[]});
    if(path==="/api/v1/tasks?status=all&task_id=fixture")return Response.json({tasks:[{id:"fixture",title:owner}]});
    if(path==="/api/v1/search?q=fixture")return Response.json({query:owner});
    if(path==="/api/v1/attachments/file/content")return new Response(owner);
    throw Error("Unexpected route");
  });
  login("first");
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  const late=Promise.allSettled([api.load(),api.search({q:"fixture"}),api.listWorkspaceTasks(undefined,"fixture"),api.attachmentContent("file")]);
  await vi.waitFor(()=>expect(pending).toHaveLength(4));
  login("second");
  const second=api.load(); // Workspace reads serialize; unblock the old requests first.
  pending.forEach(release=>release());
  expect((await second).account?.user_id).toBe("second");
  for(const result of await late)expect(result).toMatchObject({status:"rejected",reason:{name:"AbortError"}});
  expect((await api.search({q:"fixture"})).query).toBe("second");
  expect(await (await api.attachmentContent("file")).text()).toBe("second");
});

it("uses an account-scoped cursor for session merge/deletion and node-only refresh, falling back once on expiry",async()=>{
  const mem=new Map([["skiff.auth.session",JSON.stringify({token:"delta-fixture",email:"first@test",loginId:"first",expiresAt:Date.now()+900_000})]]);
  const store={getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)};
  vi.stubGlobal("sessionStorage",store);vi.stubGlobal("localStorage",store);
  const bot={id:"b",kind:"member",name:"Member",skill_ids:[]},row=(id:string,content:string,engine:string|null=null)=>({id,chat_engine:engine,bot_id:"b",title:id,status:"idle",active_turn_id:null,last_message_at:"2026-12-08T00:00:00Z",messages:[{id:id+"-message",role:"assistant",content}]});
  const initial={cursor:"first:0",bots:[bot],skills:[],nodes:[{node_id:"n",name:"Device",online:true}],tasks:[{id:"old",status:"planned"}],workers:[],connectors:[],sessions:[row("one","old"),row("two","unchanged","codex")]};
  let full={...initial},fullReads=0,meReads=0;
  const replies=[{cursor:"first:1",session_ids:["one"],sessions:[row("one","new","agy")]},{cursor:"first:2",nodes:[{node_id:"n",name:"Device",online:false}]},{cursor:"first:3",session_ids:["one"],sessions:[]},{resync_required:true}];
  const deltas:URLSearchParams[]=[];
  vi.stubGlobal("fetch",async(p:string)=>{
    const {pathname,searchParams}=new URL(p,"http://fixture");
    if(pathname==="/api/me"){meReads++;return Response.json({user_id:mem.get("skiff.auth.session")?.includes('"second"')?"second":"first",subject:"subject"});}
    if(pathname==="/api/v1/bot-avatars")return Response.json([]);
    if(pathname==="/api/v1/workspace"){
      if(fullReads===1)expect(searchParams.get("history_id")).toBe("two");
      fullReads++;return Response.json(full);
    }
    if(pathname==="/api/v1/workspace/delta"){deltas.push(searchParams);return Response.json(replies.shift());}
    if(pathname==="/api/v1/workspace/streams")return Response.json({streams:[{session_id:"two",bot_id:"b",turn_id:"turn",seq:4,text:"half"}]});
    throw Error("Unexpected "+p);
  });
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  const first=await api.load(),untouched=first.sessions.find(s=>s.session_id==="two");
  const one=await api.sync!({sessionIds:["one","one"]});
  expect(one.sessions.find(s=>s.session_id==="one")?.messages[0].content).toBe("new");
  expect(one.sessions.find(s=>s.session_id==="one")?.chat_engine).toBe("agy");
  expect(one.sessions.find(s=>s.session_id==="two")?.chat_engine).toBe("codex");
  expect(one.sessions.find(s=>s.session_id==="two")).toBe(untouched);
  expect(one.nodes).toBe(first.nodes);
  expect(deltas[0].get("since")).toBe("first:0");expect(deltas[0].get("session_ids")).toBe("one");
  const two=await api.sync!({domains:["nodes"]});
  expect(two.nodes[0].online).toBe(false);expect(two.sessions).toBe(one.sessions);
  expect(deltas[1].get("since")).toBe("first:1");expect(deltas[1].get("domains")).toBe("nodes");
  const three=await api.sync!();
  expect(three.sessions.map(s=>s.session_id)).toEqual(["two"]);expect(three.sessions[0]).toBe(untouched);
  expect(fullReads).toBe(1);expect(meReads).toBe(1);
  expect(await api.activeStreams!()).toMatchObject([{turn_id:"turn",seq:4,text:"half"}]);
  full={...initial,cursor:"first:4",tasks:[{id:"fresh",status:"todo"}],sessions:[row("two","after fallback")]};
  expect(three.tasks).toEqual(initial.tasks);
  const fallback=await api.sync!({domains:["tasks"],historyId:"two"});
  expect(deltas[3].get("history_id")).toBe("two");
  expect(fallback.tasks).toEqual(full.tasks);
  expect(fallback.sessions[0].messages[0].content).toBe("after fallback");expect(fullReads).toBe(2);expect(meReads).toBe(2);
  mem.set("skiff.auth.session",JSON.stringify({token:"second-token",email:"second@test",loginId:"second",expiresAt:Date.now()+900_000}));
  full={...initial,cursor:"second:0",tasks:[],sessions:[]};
  const second=await api.sync!();
  expect(second.tasks).toEqual([]);
  expect(second.account?.user_id).toBe("second");expect(second.sessions).toEqual([]);expect(fullReads).toBe(3);expect(deltas).toHaveLength(4);
});

it("uses the authoritative 202 queue receipt and precise stop/interrupt/cancel wire contract",async()=>{
  const mem = new Map([["skiff.auth.session", JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
  const stamp=new Date().toISOString();
  const session={id:"session",bot_id:"bot",status:"running",active_turn_id:"turn",updated_at:stamp,last_message_at:stamp,messages:[] as any[]};
  const snapshot={bots:[{id:"bot",kind:"member",name:"Member"}],skills:[],nodes:[],tasks:[],workers:[],sessions:[session]};
  const calls:unknown[]=[];
  vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/workspace?message_limit=30")return Response.json(snapshot);
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    const body=init.body===undefined?undefined:JSON.parse(String(init.body));calls.push([path,init.method,body]);
    if(path==="/api/v1/bots/bot/chat"){
      const queued=body.delivery!=="interrupt";
      const message={id:queued?"server-id":"interrupt-id",role:"user",content:body.message,status:queued?"queued":"sending",turn_id:queued?null:"new-turn"};
      session.messages.push(message);
      if(!queued)session.active_turn_id="new-turn";
      const {messages,...summary}=session;
      expect(messages).toContain(message);
      return Response.json({session_id:"session",message_id:message.id,queued,session:summary,message},{status:202});
    }
    if(path.endsWith("/stop")){
      session.active_turn_id="";
      if(body.scope==="all") {
        const runtime_activity={running:false,active_turn:false,running_workers:0,active_collaborations:0,pending_receipts:0,queued_messages:0};
        Object.assign(session,{runtime_activity});
        return Response.json({session,stopped_turn_id:"",canceled_workers:1,canceled_queued:0});
      }
      session.messages.push({id:"partial",role:"assistant",turn_id:"new-turn",reply_to_message_id:"interrupt-id",interrupted:true,content:"Partial"});
      return Response.json({session,stopped_turn_id:body.turn_id,interrupted_message_id:"partial",canceled_queued:0});
    }
    if(path.endsWith("/interrupt"))return Response.json({queued:false},{status:202});
    if(init.method==="DELETE")return new Response(null,{status:204});
    throw Error("Unexpected "+path);
  });
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  await api.load();
  const received=vi.fn(),delta=vi.fn();
  const req={session_id:"session",agent_id:"",content:"Queue",onAccepted:received};
  const queued=await api.send(req,delta);
  expect(received).toHaveBeenCalledWith(expect.objectContaining({message_id:"server-id",status:"queued"}),expect.objectContaining({active_turn_id:"turn"}));
  expect(queued.sessions[0].messages.map(m=>m.message_id)).toEqual(["server-id"]);
  expect(delta).not.toHaveBeenCalled();
  await api.send({...req,content:"Interrupt",delivery:"interrupt",turn_id:"observed"},delta);
  const stopped=await api.mutate({type:"session.stop",session_id:"session",turn_id:"new-turn"});
  expect(stopped.sessions[0].messages.find(m=>m.message_id==="partial")).toMatchObject({interrupted:true,reply_to_message_id:"interrupt-id"});
  const all=await api.mutate({type:"session.stop",session_id:"session",scope:"all"});
  expect(all.sessions[0].runtime_activity).toMatchObject({running:false,running_workers:0});
  await api.mutate({type:"session.queue.interrupt",session_id:"session",message_id:"server-id",turn_id:"next"});
  const confirmed=vi.fn();
  await api.mutate({type:"session.queue.cancel",session_id:"session",message_id:"server-id"},confirmed);
  expect(confirmed).toHaveBeenCalledOnce();
  expect(calls).toEqual([
    ["/api/v1/bots/bot/chat","POST",{message:"Queue",client_message_id:expect.any(String),session_id:"session",execute:false}],
    ["/api/v1/bots/bot/chat","POST",{message:"Interrupt",client_message_id:expect.any(String),session_id:"session",execute:false,delivery:"interrupt",turn_id:"observed"}],
    ["/api/v1/sessions/session/stop","POST",{turn_id:"new-turn"}],
    ["/api/v1/sessions/session/stop","POST",{scope:"all"}],
    ["/api/v1/sessions/session/queue/server-id/interrupt","POST",{turn_id:"next"}],
    ["/api/v1/sessions/session/queue/server-id","DELETE",undefined],
  ]);
});

it("retains task and source projections across unrelated deltas and reads task history by ID", async () => {
  const memory = new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const fixture = previewWorkerActivity("en","dual");
  const task = {...(await import("./preview")).previewStage2("en").tasks[0],id:"task/one"};
  const chat = fixture.sessions[0];
  const session = {...chat, id:chat.session_id, messages:chat.messages.map(m=>({...m, id:m.message_id}))};
  const delta = [{cursor:"2", workers:[]}, {cursor:"3", tasks:[], workers:[{id:"new",status:"running"}]}];
  vi.stubGlobal("fetch", async (path:string) => {
    if(path==="/api/me") return Response.json({user_id:"u", subject:"s"});
    if(path==="/api/v1/bot-avatars") return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30") return Response.json({cursor:"one:1",tasks:[task],sessions:[session]});
    if(path.startsWith("/api/v1/workspace/delta?")) return Response.json(delta.shift());
    if(path==="/api/v1/tasks?status=all&task_id=task%2Fone") return Response.json({tasks:[{...task,status:"done"}]});
    throw Error("Unexpected " + path);
  });
  const {createRemoteApi} = await import("./remote"), api = createRemoteApi("");
  const initial = await api.load();
  expect(initial.tasks).toEqual([task]);
  expect(initial.sessions[0].messages.map(m=>m.source)).toEqual(chat.messages.map(m=>m.source));
  expect((await api.listWorkspaceTasks(undefined,task.id)).tasks[0].status).toBe("done");
  expect((await api.sync!()).tasks).toBe(initial.tasks);
  expect(initial.tasks[0].status).toBe("doing");
  const next = await api.sync!({domains:["tasks"]});
  expect(next.tasks).toEqual([]);
  expect(next.workers[0].worker_id).toBe("new");
});

it("uses dedicated workspace configuration, and durable task endpoints and preserves delta projections", async()=>{
  const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const {previewStage2}=await import("./preview"),fixture=previewStage2("en");
  const chat=fixture.sessions.find(s=>s.session_id==="session-workspace-stage2")!;
  const row={...chat,id:chat.session_id,messages:chat.messages.map(m=>({...m,id:m.message_id}))};
  const writes:unknown[]=[];
  let conflict:"expired"|"active"|undefined;
  let cursor=1;
  let task=fixture.tasks![0];
  const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({cursor:"1",tasks:fixture.tasks,sessions:[row],items:[{id:"legacy-closed",title:"Closed",status:"canceled"}]});
    if(path.startsWith("/api/v1/workspace/delta?"))return Response.json({cursor:String(++cursor),tasks:fixture.tasks,sessions:[row]});
    if(path==="/api/v1/tasks?status=all")return Response.json({tasks:[...fixture.tasks,...fixture.task_history??[]]});
    writes.push([init.method,path,JSON.parse(String(init.body))]);
    if(path.endsWith("/workspace-action")){
      if(conflict==="expired"){row.messages[1].card_status="expired";return Response.json({status:"expired",text:"changed"},{status:409});}
      if(conflict==="active")return Response.json({error:"ACTIVE_WORKERS_EXIST"},{status:409});
      const status=JSON.parse(String(init.body)).choice==="cancel"?"canceled":"confirmed";row.messages[1].card_status=status;return Response.json({status});
    }
    if(path.endsWith("/tasks/task-preview-plan/start")){
      const plan=fixture.tasks!.find(t=>t.id==="task-preview-plan")!;
      plan.status="doing"; return Response.json(plan);
    }
    if(path==="/api/v1/tasks")return Response.json({code:"T-012",status:"todo"},{status:201});
    const {status}=JSON.parse(String(init.body));
    if(init.method==="PATCH" && ["done","canceled"].includes(status)){
      fixture.tasks=fixture.tasks!.filter(t=>t.id!==path.split("/").at(-1));
      return Response.json({...task,has_active_workers:status==="canceled"});
    }
    if(path.endsWith("/tasks/"+task.id)){
      task={...task,...JSON.parse(String(init.body))};fixture.tasks![0]=task;return Response.json(task);
    }
    throw Error("Unexpected "+path);
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  const initial=await api.load();
  expect((await api.listWorkspaceTasks()).tasks.some(t=>t.status==="done")).toBe(true);
  expect(initial.tasks).toEqual(fixture.tasks);
  expect(initial).not.toHaveProperty("activities");
  expect(initial.tasks?.find(t=>t.code==="T-006")?.status).toBe("planned");
  expect(initial).not.toHaveProperty("items");
  const answer={type:"workspace.action.answer" as const,task_id:"task-preview-config",activity_id:"workspace-stage2-update",session_id:chat.session_id,proposal_id:"workspace-stage2-update",choice:"confirm" as const};
  conflict="active";await expect(api.mutate(answer)).rejects.toMatchObject({status:409,message:"ACTIVE_WORKERS_EXIST"});
  conflict="expired";await expect(api.mutate(answer)).rejects.toMatchObject({status:409,responseStatus:"expired"});
  expect((await api.sync!({sessionIds:[chat.session_id]})).sessions[0].messages[1].card_status).toBe("expired");
  await expect(api.mutate({...answer,choice:"cancel"})).rejects.toMatchObject({status:409});
  expect(writes).toHaveLength(2);
  conflict=undefined;row.messages[1].card_status=undefined;
  await api.sync!({sessionIds:[chat.session_id]});
  expect((await api.mutate({...answer,choice:"cancel"})).sessions[0].messages[1].card_status).toBe("canceled");
  expect(writes.slice(0,3).map(w=>(w as unknown[])[1])).toEqual(Array(3).fill("/api/v1/sessions/"+chat.session_id+"/workspace-action"));
  expect(writes[2]).toEqual(["POST","/api/v1/sessions/"+chat.session_id+"/workspace-action",{task_id:answer.task_id,activity_id:answer.activity_id,proposal_id:answer.proposal_id,choice:"cancel"}]);
  const updated=await api.mutate({type:"task.edit",task_id:task.id,expected_version:7,patch:{title:"Edited",summary:"New summary"}});
  expect(writes.at(-1)).toEqual(["PATCH","/api/v1/tasks/"+task.id,{title:"Edited",summary:"New summary",expected_version:7}]);
  expect(updated.tasks![0]).toMatchObject({title:"Edited",summary:"New summary",status:"doing"});
  expect((await api.mutate({type:"task.cancel",task_id:task.id})).has_active_workers).toBe(true);
  expect((await api.mutate({type:"task.complete",task_id:"task-preview-docs"})).has_active_workers).toBe(false);
  expect(writes.slice(-2)).toEqual([
    ["PATCH","/api/v1/tasks/"+task.id,{status:"canceled"}],
    ["PATCH","/api/v1/tasks/task-preview-docs",{status:"done"}],
  ]);
  const started=await api.mutate({type:"task.start",task_id:"task-preview-plan"});
  expect(started.tasks?.find(t=>t.code==="T-006")?.status).toBe("doing");
  expect(writes.at(-1)).toEqual(["POST","/api/v1/tasks/task-preview-plan/start",{}]);
  await api.mutate({type:"task.create",title:"Later",description:"Details"});
  expect(writes.at(-1)).toEqual(["POST","/api/v1/tasks",{title:"Later",description:"Details",status:"planned",client_request_id:expect.any(String)}]);
  await api.mutate({type:"task.create",title:"Check",description:"",status:"todo"});
  expect(writes.at(-1)).toEqual(["POST","/api/v1/tasks",{title:"Check",description:"",status:"todo",client_request_id:expect.any(String)}]);
  expect(writes.map(w=>(w as unknown[])[1])).not.toContain("/api/v1/workers/worker-stage2/cancel");
  expect(fetcher.mock.calls.some(([url])=>url.includes("domains=tasks"))).toBe(true);
});

it("posts an encoded task reopen with optional summary and applies the returned task before delta reconciliation",async()=>{
  const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const {previewStage2}=await import("./preview"),fixture=previewStage2("en");
  const done={...fixture.task_history![0],id:"past/done"};
  const canceled={...fixture.tasks![0],id:"past/canceled",status:"canceled" as const,closed_at:"2026-12-06T09:00:00Z"};
  fixture.tasks=fixture.tasks!.slice(1);
  const past=[done,canceled];
  const writes:unknown[]=[];
  let cursor=1,failPost=false,failDelta=false;
  const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
    if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({cursor:"1",tasks:fixture.tasks});
    if(path.startsWith("/api/v1/workspace/delta?")){
      if(failDelta)return Response.json({error:"network unavailable"},{status:503});
      // The task event may not be reflected in the delta yet.
      return Response.json({cursor:String(++cursor)});
    }
    if(path==="/api/v1/tasks?status=all")return Response.json({tasks:[...fixture.tasks,...past]});
    const task=past.find(t=>path==="/api/v1/tasks/"+encodeURIComponent(t.id)+"/reopen");
    if(task){
      const body=JSON.parse(String(init.body));
      writes.push([init.method,path,body]);
      if(failPost)return Response.json({error:"task not found"},{status:404});
      const reopened={...task,...body,status:"doing" as const,closed_at:null,updated_at:"2026-12-10T01:00:00Z"};
      fixture.tasks=[reopened,...fixture.tasks!.filter(t=>t.id!==task.id)];
      past.splice(past.indexOf(task),1);
      return Response.json({...reopened,has_active_workers:task.id===canceled.id});
    }
    throw Error("Unexpected "+path);
  });
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  const initial=await api.load();
  failPost=true;
  await expect(api.mutate({type:"task.reopen",task_id:canceled.id})).rejects.toMatchObject({status:404});
  expect((await api.sync!()).tasks).toEqual(initial.tasks);
  expect((await api.listWorkspaceTasks()).tasks.find(t=>t.id===canceled.id)?.status).toBe("canceled");
  failPost=false;
  const reopened=await api.mutate({type:"task.reopen",task_id:done.id});
  expect(reopened.tasks![0]).toMatchObject({...done,status:"doing",closed_at:null,updated_at:"2026-12-10T01:00:00Z"});
  expect(reopened.has_active_workers).toBe(false);
  failDelta=true;
  const next=await api.mutate({type:"task.reopen",task_id:canceled.id,summary:"Resume work"});
  expect(next.tasks![0]).toMatchObject({...canceled,summary:"Resume work",status:"doing",closed_at:null,updated_at:"2026-12-10T01:00:00Z"});
  expect(next.has_active_workers).toBe(true);
  expect((await api.listWorkspaceTasks()).tasks.filter(t=>t.id===canceled.id)).toEqual([next.tasks![0]]);
  expect(writes).toEqual([
    ["POST","/api/v1/tasks/past%2Fcanceled/reopen",{}],
    ["POST","/api/v1/tasks/past%2Fdone/reopen",{}],
    ["POST","/api/v1/tasks/past%2Fcanceled/reopen",{summary:"Resume work"}]
  ]);
  expect(fetcher.mock.calls.some(([url])=>url.includes("domains=tasks"))).toBe(true);
});

it("posts a hidden upload shell and an idempotent lazy first message, then uses the real session ID", async()=>{
 const mem=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
 vi.stubGlobal("sessionStorage",{getItem:(k:string)=>mem.get(k)||null,setItem:(k:string,v:string)=>mem.set(k,v),removeItem:(k:string)=>mem.delete(k)});
 const id="a".repeat(32),key="b".repeat(32),uploadId="c".repeat(32),now=new Date().toISOString();
 const {session_id:_,...base}=emptySession(id,"bot");
 const shell={...base,id,messages:undefined},uploadShell={...shell,id:uploadId};
 const row={...shell,title:"Hello",last_message_preview:"Hello"};
 const first={id:"first",role:"user",content:"Hello",status:"queued",created_at:now};
 const second={...first,id:"second",content:"Next"};
 let sessions:unknown[]=[];let delta=0,creates=0;
 const bodies:unknown[]=[];
 vi.stubGlobal("fetch",async(path:string,init:RequestInit)=>{
  if(path==="/api/me")return Response.json({user_id:"u",subject:"s"});
  if(path==="/api/v1/bot-avatars")return Response.json([]);
  if(path==="/api/v1/workspace?message_limit=30")return Response.json({cursor:"0",bots:[{id:"bot",kind:"member",name:"Bot"}],tasks:[],skills:[],nodes:[],workers:[],sessions});
  if(path.startsWith("/api/v1/workspace/delta")){
    return Response.json({cursor:String(++delta),session_ids:[id],sessions});
  }
  if(path==="/api/v1/bots/bot/sessions"){
    expect(JSON.parse(String(init.body))).toEqual({session_id:uploadId});
    return Response.json(uploadShell,{status:creates++===0?201:200});
  }
  if(path==="/api/v1/bots/bot/chat"){
   const body=JSON.parse(String(init.body));bodies.push(body);
   const message=body.new_session_id?first:second;
   sessions=[{...row,messages:body.new_session_id?[first]:[first,second]}];
   return Response.json({queued:true,session_id:id,message_id:message.id,session:row,message},{status:202});
  }
  throw Error(path);
 });
 const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
 await api.load();
 expect((await api.prepareSession("bot",uploadId)).session_id).toBe(uploadId);
 expect((await api.prepareSession("bot",uploadId)).session_id).toBe(uploadId);
 const accepted=vi.fn();
 const request={new_session_id:id,client_message_id:key,bot_id:"bot",content:"Hello",agent_id:"",onAccepted:accepted};
 const promoted=await api.send(request,()=>{});
 expect(promoted.sessions[0].session_id).toBe(id);
 expect(accepted).toHaveBeenCalledWith(expect.objectContaining({message_id:"first",content:"Hello"}),expect.objectContaining({session_id:id}));
 await api.send(request,()=>{});
 const next=await api.send({session_id:id,content:"Next",agent_id:"",delivery:"interrupt"},()=>{});
 expect(next.sessions[0].messages.map(m=>m.message_id)).toEqual(["first","second"]);
 expect(bodies).toEqual([
   {message:"Hello",new_session_id:id,client_message_id:key},
   {message:"Hello",new_session_id:id,client_message_id:key},
   {message:"Next",client_message_id:expect.not.stringMatching(new RegExp('^'+key+'$')),session_id:id,execute:false,delivery:"interrupt"},
 ]);
 sessions=[];expect((await api.sync!({sessionIds:[id]})).sessions).toEqual([]);
});

it("posts one empty object for a manual node update and preserves 409 reasons",async()=>{
  const memory=new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>memory.set(k,v),removeItem:(k:string)=>memory.delete(k)});
  const checking={node_id:"test id",status:"checking"};
  const calls=vi.fn().mockResolvedValueOnce(Response.json(checking,{status:202}))
    .mockResolvedValueOnce(Response.json({error:"device already updating"},{status:409}))
    .mockResolvedValueOnce(Response.json(checking))
    .mockResolvedValueOnce(Response.json({...checking,node_id:"other"},{status:202}))
    .mockResolvedValueOnce(Response.json({},{status:401}));
  vi.stubGlobal("fetch",calls);
  const {createRemoteApi}=await import("./remote"),api=createRemoteApi("");
  expect(await api.triggerNodeUpdate("test id")).toEqual(checking);
  expect(calls).toHaveBeenCalledExactlyOnceWith("/api/v1/nodes/test%20id/update",expect.objectContaining({method:"POST",body:"{}"}));
  await expect(api.triggerNodeUpdate("test id")).rejects.toMatchObject({status:409,message:"device already updating"});
  await expect(api.triggerNodeUpdate("test id")).rejects.toThrow("Invalid update response");
  await expect(api.triggerNodeUpdate("test id")).rejects.toThrow("Invalid update response");
  await expect(api.consumeResetCredit("test id","agent",null,"one")).rejects.toMatchObject({status:401});
  expect(calls).toHaveBeenCalledTimes(5);
});

function authenticate() {
  const memory = new Map([["skiff.auth.session",JSON.stringify({token:"fixture",email:"fixture@example.test",expiresAt:Date.now()+900_000})]]);
  vi.stubGlobal("sessionStorage",{getItem:(key:string)=>memory.get(key)??null,setItem:(key:string,value:string)=>memory.set(key,value),removeItem:(key:string)=>memory.delete(key)});
}

it("blocks account-based chat overrides and creation without a host before any write",async()=>{
  authenticate();
  const fetcher=vi.fn();
  vi.stubGlobal("fetch",fetcher);
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  for(const chat of [{account_id:"fixture",model:"other"},null]) {
    const patch={name:"Name",title:"Title",chat};
    await expect(api.mutate({type:"bot.profile",bot_id:"demo",patch})).rejects.toThrow();
    await expect(api.mutate({type:"session.state",session_id:"demo",patch})).rejects.toThrow();
  }
  await expect(api.mutate({type:"bot.create",description:"test"})).rejects.toThrow();
  expect(fetcher).not.toHaveBeenCalled();
});

it("ignores legacy cloud projections on full and incremental reads",async()=>{
  authenticate();
  const setup={setup_required:true};
  const deltas=[{}, {cloud_setup:setup}, {cloud_setup:null}];
  vi.stubGlobal("fetch",vi.fn(async(path:string)=>{
    if(path==="/api/me")return Response.json({user_id:"fixture",subject:"fixture"});
    if(path==="/api/v1/bot-avatars")return Response.json([]);
    if(path==="/api/v1/workspace?message_limit=30")return Response.json({cursor:"first",cloud_setup:setup});
    expect(path).not.toMatch(/cloud|token-usage|chat-resources/);
    return Response.json({cursor:"next",...deltas.shift()});
  }));
  const {createRemoteApi}=await import("./remote");
  const api=createRemoteApi("");
  expect(await api.load()).not.toHaveProperty("cloud_setup");
  for(let i=0;i<3;i++)expect(await api.sync!({domains:["nodes"]})).not.toHaveProperty("cloud_setup");
  expect(api.hosts?.confirmed).toBeUndefined();
});

describe("Pai profile and skill edits",()=>{
  async function setup(){
    let account="owner";
    vi.stubGlobal("sessionStorage",{getItem:(key:string)=>key==="skiff.auth.session"
      ? JSON.stringify({loginId:account,token:"fixture",email:"fixture@example.invalid",expiresAt:Date.now()+900_000}) : null});
    const bot={id:"pai/a",kind:"member",name:"Pai",summary:"Original",avatar:"first",skill_ids:["a","d"]};
    const skills=["a","b","c","d","e"].map(id=>({id,name:id}));
    const writes:unknown[]=[];
    let failure="", switchAccount=false;
    vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
      if(url==="/api/me")return Response.json({user_id:account,subject:account});
      if(url==="/api/v1/bot-avatars")return Response.json([]);
      if(url.startsWith("/api/v1/workspace"))return Response.json({cursor:"now",bots:[bot],skills});
      const body=init.body&&JSON.parse(String(init.body));
      writes.push([init.method,url,body]);
      if(switchAccount)account="other";
      if(failure && body?.skill_id===failure)return new Response(null,{status:500});
      if(init.method==="PATCH"){Object.assign(bot,body);return Response.json({id:"other-pai"});}
      if(init.method==="POST")bot.skill_ids.push(body.skill_id);
      if(init.method==="DELETE")bot.skill_ids=bot.skill_ids.filter(id=>!url.endsWith("/"+id));
      return new Response(null,{status:204});
    });
    const api=(await import("./remote")).createRemoteApi("");
    await api.load();
    const edit=(add:string[],remove:string[])=>api.mutate({type:"bot.save",bot_id:bot.id,patch:{add,remove}});
    return {api,bot,edit,writes,fail:(id:string)=>failure=id,switchAccount:()=>switchAccount=true};
  }
  it("merges only the intended edits with remote additions, removals and profile changes",async()=>{
    const {api,bot,edit,writes}=await setup();
    Object.assign(bot,{name:"Renamed",summary:"Updated",avatar:"second",skill_ids:["b","d"]});
    await api.sync!();
    await edit(["b"],["a"]);
    expect(writes).toEqual([]);
    const result=await edit(["c"],["d"]);
    expect(writes).toEqual([["POST","/api/v1/bots/pai%2Fa/skills",{skill_id:"c"}],["DELETE","/api/v1/bots/pai%2Fa/skills/d",undefined]]);
    expect(result.bots[0]).toMatchObject({name:"Renamed",summary:"Updated",avatar:"second",skill_ids:["b","c"]});
  });
  it("patches only a changed profile field and never writes skills for avatar edits",async()=>{
    const {api,bot,writes}=await setup();
    const bot_id=bot.id;
    await api.mutate({type:"bot.profile",bot_id,patch:{name:bot.name}});
    await api.mutate({type:"bot.profile",bot_id,patch:{summary:bot.summary}});
    await api.mutate({type:"bot.save",bot_id,patch:{avatar:bot.avatar}});
    expect(writes).toEqual([]);
    await api.mutate({type:"bot.save",bot_id,patch:{avatar:"next"}});
    await api.mutate({type:"bot.profile",bot_id,patch:{summary:""}});
    expect(writes).toEqual([["PATCH","/api/v1/bots/pai%2Fa",{avatar:"next"}],["PATCH","/api/v1/bots/pai%2Fa",{summary:""}]]);
  });
  it.each(["web","desktop","changed login","read error","desktop offline","other abort","stale twice","different avatar"])("730 avatar PATCH and bot.updated: %s",async mode=>{
    const session=JSON.stringify({loginId:"owner",token:"fixture",email:"fixture@test",expiresAt:Date.now()+900_000});
    vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?session:null,removeItem:()=>{}});
    if(mode.startsWith("desktop"))vi.stubGlobal("window",Object.assign(new EventTarget(),{skiffDesktop:{runnerStatus:async()=>null}}));
    const api=(await import("./remote")).createRemoteApi("");
    const {clearAuth}=await import("./auth");
    const bot={...host.complete.body.bots[0],avatar:"first"};
    let patches=0,reads=0;
    vi.stubGlobal("fetch",async(url:string,init:RequestInit)=>{
      if(url==="/api/me")return Response.json({user_id:"owner",subject:"owner"});
      if(url==="/api/v1/bot-avatars")return Response.json([]);
      if(url==="/api/v1/bots/"+bot.id && init.method==="PATCH"){
        patches++;
        bot.avatar=JSON.parse(String(init.body)).avatar;
        return Response.json(bot);
      }
      if(url.startsWith("/api/v1/workspace/delta?")){
        reads++;
        if(mode==="read error")return new Response(null,{status:500});
        if(mode==="desktop offline")throw new TypeError("Failed to fetch");
        if(mode==="other abort")throw new DOMException("Canceled","AbortError");
        if(reads===1 || mode==="stale twice")api.hosts!.event({type:"bot.updated",resource_id:bot.id});
        if(mode==="changed login")clearAuth();
        if(mode==="different avatar")bot.avatar="other";
      }
      if(url.startsWith("/api/v1/workspace"))return Response.json({...host.complete.body,bots:[bot]});
      throw Error(url);
    });
    await api.load();
    const save=api.mutate({type:"bot.save",bot_id:bot.id,patch:{avatar:"next"}});
    if(mode==="web" || mode==="desktop")expect((await save).bots[0].avatar).toBe("next");
    else await expect(save).rejects.toThrow();
    expect(patches).toBe(1);
    expect(reads).toBe(["web","desktop","stale twice","different avatar"].includes(mode)?2:1);
  });
  it("retries only outstanding changes after a partial failure and readback",async()=>{
    const {api,edit,fail,writes}=await setup();
    fail("c");
    await expect(edit(["b","c"],["a"])).rejects.toMatchObject({status:500});
    expect((await api.sync!({domains:["bots","skills"]})).bots[0].skill_ids).toEqual(["a","d","b"]);
    fail("");
    expect((await edit(["b","c"],["a"])).bots[0].skill_ids).toEqual(["d","b","c"]);
    expect(writes).toEqual([
      ...["b","c","c"].map(skill_id=>["POST","/api/v1/bots/pai%2Fa/skills",{skill_id}]),
      ["DELETE","/api/v1/bots/pai%2Fa/skills/a",undefined],
    ]);
  });
  it("stops a batch when the account changes and rejects unknown targets",async()=>{
    const {api,edit,switchAccount,writes}=await setup();
    await expect(api.mutate({type:"bot.save",bot_id:"gone",patch:{add:["b"],remove:[]}})).rejects.toThrow();
    await expect(edit(["hidden"],[])).rejects.toThrow();
    switchAccount();
    await expect(edit(["b","c"],["d"])).rejects.toMatchObject({name:"AbortError"});
    expect(writes).toEqual([["POST","/api/v1/bots/pai%2Fa/skills",{skill_id:"b"}]]);
  });
});

it("conversation order jumps to an exact visible ID with one bounded read and returns to the independent tail",async()=>{
 const auth=JSON.stringify({token:"fixture",name:"Pai",expiresAt:Date.now()+900_000});
 vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
 const row=(id:string,position:number)=>({id,session_id:"s",role:"assistant",content:id,position,thinking_ms:3210});
 let snapshots=0;
 const calls:URLSearchParams[]=[],marks:string[]=[];
 const sessions=[{id:"s",bot_id:"b",revision:5001,turn_revision:4999,next_before_cursor:"p4753",messages:[row("latest",4800)]}];
 vi.stubGlobal("fetch",async(raw:string)=>{
   const {pathname,searchParams}=new URL(raw,"https://example.test");
   if(pathname==="/api/me")return Response.json({user_id:"u",subject:"s",name:"Pai"});
   if(pathname==="/api/v1/bot-avatars")return Response.json([]);
   if(pathname.startsWith("/api/v1/workspace")){snapshots++;return Response.json({cursor:"first",bots:[{id:"b",kind:"member"}],sessions});}
   if(pathname.endsWith("/s/read")){marks.push(raw);return Response.json({...sessions[0],revision:5002,messages:[],unread_count:0});}
   if(!pathname.endsWith("/s/messages"))throw Error(raw);
   calls.push(searchParams);
   const wanted=searchParams.get("message_id");
   if(wanted==="missing")return Response.json({items:[{...row("missing",7),session_id:"other"}]});
   if(wanted)return Response.json({items:[row("a+b",31)],next_before_cursor:"p31",next_after_cursor:"p31"});
   if(searchParams.has("after_cursor"))return Response.json({items:[row("later",35)],next_after_cursor:"p35"});
   return Response.json({items:[row("earlier",21)],next_before_cursor:"p21"});
 });
 const api=(await import("./remote")).createRemoteApi("");
 const first=(await api.load()).sessions[0];
 expect(first).toMatchObject({revision:5001,turn_revision:4999,messages:[{position:4800,thinking_ms:3210}]});
 const sync=async(options:Record<string,unknown>)=>(await api.sync!({history:{id:"s",...options}})).sessions[0];
 const focused=await sync({through:"a+b"});
 expect(calls.map(p=>Object.fromEntries(p))).toEqual([{message_limit:"48",message_id:"a+b"}]);
 expect(focused.messages).toEqual(first.messages);
 expect(focused.historyFocus).toMatchObject({messages:[{message_id:"a+b"}],before:"p31",after:"p31"});
 await sync({before:"p31"});
 const later=await sync({after:"p31"});
 expect(later.historyFocus?.messages.map(m=>m.message_id)).toEqual(["earlier","a+b","later"]);
 expect(later.historyFocus).toMatchObject({before:"p21",after:"p35"});
 const back=await sync({latest:true});
 expect(back.historyFocus).toBeUndefined();
 expect(back.messages).toEqual(first.messages);
 expect(calls).toHaveLength(3);
 await expect(sync({through:"missing"})).rejects.toMatchObject({status:404});
 const read=await api.mutate({type:"session.read",session_id:"s",through_revision:5001});
 expect(read.sessions[0].messages).toEqual(first.messages);
 expect(snapshots).toBe(1);
 expect(marks).toEqual(["/api/v1/sessions/s/read?through_revision=5001"]);
});
