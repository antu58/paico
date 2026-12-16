import { describe, expect, it, vi } from "vitest";
import { createPreviewApi, reduceWorkspace } from "./preview";
import { previewProjectTasks, previewSeed, previewRecommendedSkills } from "./seed";
import { matchesSkillQuery, parseSkillTags } from "./skillSearch";
import { onlineAgents } from "./models";
import { previewRoute } from "./bootstrap";
import { resolveItem } from "../components/BotView";
import { publicWorkspace } from "./publicWorkspace";
import { decisionRef, emptySession } from "./sessions";
import { paiCreationMessage } from "./paiCreation";
import { previewAgentProbes } from "./agentModels";

it.each([["zh","开发派派","我专注"],["en","Dev Pai","I work"]] as const)("keeps the developer's %s preview name consistent", (lang,name,voice) => {
  const workspace=previewSeed(lang);
  const developer=workspace.bots.find(b=>b.bot_id==="bot-orange")!;
  expect(developer.name).toBe(name);
  expect(developer.soul).toContain(voice);
  const review=workspace.schedules!.find(s=>s.id==="schedule-review")!;
  expect([review.creator_bot_name,review.executor_bot_name]).toEqual([name,name]);
});

it("simulates a fresh scan of online desktop and server devices, but rejects offline and cloud scans",async()=>{
  const seed=previewSeed(),desktop=seed.nodes.find(n=>n.device_type==="desktop")!,server=seed.nodes.find(n=>n.device_type==="server")!;
  desktop.agent_probes=[];server.agent_probes=[];
  const storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  expect(await api.probeNodeAgents(desktop.node_id)).toEqual(previewAgentProbes);
  expect((await api.load()).nodes.find(n=>n.node_id===desktop.node_id)?.agent_probes).toEqual(previewAgentProbes);
  await expect(api.probeNodeAgents(server.node_id)).rejects.toThrow(/offline|离线/i);
  expect((await api.load()).nodes.find(n=>n.node_id===server.node_id)?.agent_probes).toEqual([]);
  await api.mutate({type:"node.save",node:{...server,online:true}});
  expect(await api.probeNodeAgents(server.node_id)).toEqual(previewAgentProbes);
  await expect(api.probeNodeAgents("cloud")).rejects.toThrow();
});

it.each([
  ["zh","名字叫「小鹿」，负责研究和项目组资料整理。","小鹿","资料调研与分析"],
  ["en","A design assistant named Nova for our project group.","Nova","design"],
] as const)("creates and reports a new Pai from Ella’s %s delegated request",async(lang,brief,name,focus)=>{
  const seed=previewSeed(lang),storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  const description=brief+"\n"+(lang==="zh"?"请保持耐心，简明扼要，逐条解释行动和结果。":"Be patient, concise and explain each action and outcome. ").repeat(10)+"\nEND";
  const content=paiCreationMessage(description,lang),id="a".repeat(32),key="b".repeat(32);
  const onAccepted=vi.fn(),request={bot_id:"bot-secretary",new_session_id:id,client_message_id:key,content,agent_id:"",onAccepted};
  await api.send(request,()=>{});
  const next=await api.load(),created=next.bots.find(b=>b.name===name)!;
  expect(next.bots).toHaveLength(seed.bots.length+1);
  expect(created).toMatchObject({kind:"project",project_id:null,role_kind:"member",summary:expect.stringContaining(focus)});
  expect(created.soul).toContain(description);
  expect(created.summary).toMatch(/[。.]$/);
  expect(created.summary!.length).toBeLessThanOrEqual(120);
  const chat=next.sessions.find(s=>s.session_id===id)!;
  expect(chat.bot_id).toBe("bot-secretary");
  expect(chat.messages[0].content).toBe(content);
  expect(chat.messages[1].content).toContain(created.summary);
  expect(chat.messages[1].question_card).toBeUndefined();
  expect(onAccepted).toHaveBeenCalledOnce();
  await api.send(request,()=>{});
  expect((await api.load()).bots).toHaveLength(seed.bots.length+1);
  await api.send({...request,new_session_id:"c".repeat(32),bot_id:"bot-orange"},()=>{});
  expect((await api.load()).bots).toHaveLength(seed.bots.length+1);
});

it("keeps preview reset credits idempotent and refreshes the Codex quota",async()=>{
  const seed=previewSeed(),node=seed.nodes.find(n=>n.node_id==="node-mac")!,agent=node.agents.find(a=>a.kind==="codex")!;
  const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  const cards=await api.resetCredits(node.node_id,agent.agent_id);
  expect(cards.available_count).toBe(2);
  const credit=cards.credits![0].id;
  const result=await api.consumeResetCredit(node.node_id,agent.agent_id,credit,"one");
  expect(result).toMatchObject({outcome:"reset",available_count:1});
  expect(await api.consumeResetCredit(node.node_id,agent.agent_id,credit,"one")).toEqual(result);
  expect((await api.consumeResetCredit(node.node_id,agent.agent_id,credit,"two")).outcome).toBe("alreadyRedeemed");
  expect((await api.consumeResetCredit(node.node_id,agent.agent_id,null,"three")).outcome).toBe("nothingToReset");
  expect((await api.consumeResetCredit(node.node_id,agent.agent_id,"missing","four")).outcome).toBe("noCredit");
  expect((await api.load()).nodes.find(n=>n.node_id===node.node_id)!.agents.find(a=>a.agent_id===agent.agent_id)!.quota!.windows!.map(w=>w.used_percent)).toEqual([0,0]);
  expect((await api.resetCredits(node.node_id,agent.agent_id)).available_count).toBe(1);
});

it("fills grouped Agy preview quotas in caches created before the fixture existed", async()=>{
  const seed=previewSeed(),node=seed.nodes.find(n=>n.node_id==="node-mac")!;
  const agy=node.agents.find(a=>a.kind==="agy")!,codex=node.agents.find(a=>a.kind==="codex")!;
  delete agy.quota;
  const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  const restored=(await api.load()).nodes.find(n=>n.node_id===node.node_id)!.agents;
  expect(restored.find(a=>a.kind==="agy")!.quota!.windows!.map(w=>[w.group,w.name,w.used_percent])).toEqual([
    ["Gemini Models","7天窗口",11],["Gemini Models","5小时窗口",4],
    ["Claude and GPT models","7天窗口",0],["Claude and GPT models","5小时窗口",0],
  ]);
  expect(restored.find(a=>a.kind==="codex")!.quota).toEqual(codex.quota);
});

it("drops retired agents, probes and defaults from cached preview devices",async()=>{
  const seed=previewSeed(),device=seed.nodes.find(node=>node.type==="device")!;
  Object.assign(device,{agents:[{kind:"retired",enabled:true}],agent_probes:[{engine:"retired",found:true}],default_worker_engine:"retired"});
  const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  expect((await api.load()).nodes.find(n=>n.node_id===device.node_id)).toMatchObject({agents:[],agent_probes:[],default_worker_engine:null});
});

it("upgrades legacy cloud previews with a platform-opened Agy and persists independent worker/model preferences",async()=>{
  const seed=previewSeed(),cloud=seed.nodes.find(n=>n.type==="cloud")!;
  cloud.agents=cloud.agents.filter(a=>a.kind==="codex");
  cloud.agents[0].model="preview/reasoning";
  cloud.agents[0].thinking="high";
  cloud.agent_probes=[];
  const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  const state=await api.load(),node=state.nodes.find(n=>n.type==="cloud")!;
  expect(node.agents.map(a=>a.kind)).toEqual(["codex","agy"]);
  expect(node.agents[0]).toMatchObject({model:"preview/reasoning",thinking:"high"});
  const agy=node.agents[1],bot=state.bots[0];
  expect(agy).toMatchObject({enabled:true,ready:true,quota:{scope:"shared"}});
  expect(agy.quota!.windows!.map(w=>[w.group,w.used_percent])).toEqual([["Gemini Models",11],["Gemini Models",4],["Claude and GPT models",0],["Claude and GPT models",0]]);
  expect(node.agent_probes?.find(p=>p.engine==="agy")?.models?.map(m=>m.id)).toEqual(["agy/standard","agy/fast"]);
  const assigned=await api.mutate({type:"node.default-worker",node_id:node.node_id,engine:"agy"});
  const assignedQuota=assigned.nodes.find(n=>n.type==="cloud")!.agents[1].quota;
  await api.mutate({type:"node.agent.save",node_id:node.node_id,agent:{...agy,model:"agy/standard",thinking:"xhigh"}});
  const changed=await api.load();
  expect(previewRoute(changed,bot,node.node_id)).toMatchObject({engine:"agy",model:"agy/standard",thinking:"xhigh"});
  expect(changed.nodes.find(n=>n.type==="cloud")?.agents[1].quota).toEqual(assignedQuota);
  await api.mutate({type:"node.agent.save",node_id:node.node_id,agent:{...agy,model:"agy/fast",thinking:"off"}});
  expect(previewRoute(await api.load(),bot,node.node_id)).toMatchObject({engine:"agy",model:"agy/fast",thinking:"off"});
  await expect(api.mutate({type:"node.agent.save",node_id:node.node_id,agent:{...agy,model:"preview/standard",thinking:"medium"}})).rejects.toThrow();
  await expect(api.mutate({type:"node.agent.save",node_id:node.node_id,agent:{...agy,model:"agy/fast",thinking:"high"}})).rejects.toThrow();
  await expect(api.mutate({type:"node.agent.save",node_id:node.node_id,agent:{...agy,enabled:false}})).rejects.toThrow();
  await expect(api.mutate({type:"node.agent.enable",node_id:node.node_id,engine:"codex",enabled:true})).rejects.toThrow();
  await expect(api.mutate({type:"node.agent.delete",node_id:node.node_id,agent_id:agy.agent_id})).rejects.toThrow();
  await api.mutate({type:"node.default-worker",node_id:node.node_id,engine:null});
  expect(previewRoute(await api.load(),bot,node.node_id).status).toBe("agent_unavailable");
});

it("keeps webhook directions, one-time credentials and member ownership independent", async () => {
  const storage = new Map<string,string>();
  const api = createPreviewApi({getItem:k=>storage.get(k)||null, setItem:(k,v)=>{storage.set(k,v);}}, 0);
  const bot = "bot-secretary", input = {kind:"webhook" as const, name:"Events", enabled:true,
    config:{outbound_enabled:true, target_url:"https://example.test/events", outbound_secret:"private-outgoing"}};
  const row = await api.createBotConnector(bot,input);
  expect(row.inbound_secret).toBeUndefined();
  const inbound = await api.updateBotConnector(bot,row.id,{config:{inbound_enabled:true, outbound_enabled:false}});
  expect(inbound.inbound_secret).toBeTruthy();
  expect(await api.testBotConnector(bot,row.id)).not.toHaveProperty("http_status");
  const rotated = await api.rotateBotConnectorSecret(bot,row.id,"private-incoming");
  expect(rotated).toMatchObject({inbound_secret:"private-incoming",config:{inbound_url:inbound.config.inbound_url,has_outbound_secret:true}});
  const twoWay = await api.updateBotConnector(bot,row.id,{config:{outbound_enabled:true,reply_callback:true,events:["bot.send","schedule.failed"],outbound_secret:""}});
  expect(twoWay).toMatchObject({config:{inbound_enabled:true,outbound_enabled:true,reply_callback:true,has_outbound_secret:false}});
  expect(twoWay).not.toHaveProperty("inbound_secret");
  expect(await api.testBotConnector(bot,row.id)).toMatchObject({ok:true,http_status:200});
  await expect(api.updateBotConnector(bot,row.id,{config:{inbound_enabled:false,outbound_enabled:false}})).rejects.toThrow();
  await expect(api.updateBotConnector(bot,row.id,{config:{rate_limit_per_hour:301}})).rejects.toThrow();
  await expect(api.updateBotConnector(bot,row.id,{config:{target_url:"http://example.test"}})).rejects.toThrow();
  await expect(api.deleteBotConnector("bot-orange",row.id)).rejects.toThrow();
  expect(storage.get("skiff.preview.v2")).not.toContain("private-");
  expect(storage.get("skiff.preview.v2")).not.toContain(inbound.inbound_secret!);
  await api.deleteBotConnector(bot,row.id);
  expect(await api.listBotConnectors(bot)).toEqual([]);
});

it("restores old preview channels to their members and keeps prior inbound deliveries", async () => {
  const seed = previewSeed();
  const old = { ...seed, connectors: [
    {id:"legacy-im",name:"Shared team",kind:"feishu",app_id:"cli_legacy",enabled:true,configured:true,
      bindings:[{bot_id:"bot-orange",sender_open_id:"user_a"}]},
    {id:"legacy-wx",name:"Customer service",kind:"wechat",enabled:true,configured:true},
  ], bots: seed.bots.map(b => b.bot_id === "bot-orange" ? {...b, connectors:undefined, webhooks: [
    {id:"old-in",name:"Events",enabled:true,public_id:"wh_old",url:"https://preview.invalid/wh_old",secret_hint:"••••demo",
      recent_deliveries:[{id:"old-delivery",session_id:"session-architecture"}]},
  ]} : b), sessions:seed.sessions.map(s => ({...s,connector_kind:null,connector_id:null})) };
  const storage = new Map([["skiff.preview.v2",JSON.stringify(old)]]);
  const api = createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  expect(await api.listBotConnectors("bot-orange")).toEqual([
    expect.objectContaining({id:"legacy-im",enabled:false,config:{app_id:"cli_legacy",has_app_secret:true,allowed_senders:["user_a"]}}),
    expect.objectContaining({id:"old-in",enabled:true,config:expect.objectContaining({inbound_url:"https://preview.invalid/wh_old"})}),
  ]);
  expect(await api.listBotConnectors("bot-secretary")).toEqual([expect.objectContaining({id:"legacy-wx",enabled:false,configured:false})]);
  const next = await api.mutate({type:"session.close",session_id:"session-architecture"});
  expect(next.sessions.find(s=>s.session_id==="session-architecture")).toMatchObject({connector_id:"old-in",connector_kind:"webhook"});
  expect(await api.listBotConnectors("bot-orange")).toHaveLength(2);
});
it("preserves the connector conversation history and its original close time", async () => {
  const storage = new Map<string,string>();
  const api = createPreviewApi({getItem:k=>storage.get(k)||null, setItem:(k,v)=>{storage.set(k,v);}}, 0);
  const message = {botId:"bot-orange",connectorId:"connector-feishu",externalChatId:"one-group",senderId:"alice",text:"Hello"};
  const session = api.receivePreviewIM(message);
  const reply = api.receivePreviewIM({...message,text:"Before close"});
  expect(reply.session_id).toBe(session.session_id);
  const close = async () => (await api.mutate({type:"session.close",session_id:session.session_id})).sessions.find(s=>s.session_id===session.session_id)!;
  const closed = await close();
  expect(closed.closed_at).toBeTruthy();
  expect(await close()).toMatchObject({closed_at:closed.closed_at, connector_kind:"feishu", messages:reply.messages});
  const next = api.receivePreviewIM({...message,text:"After close"});
  expect(next.session_id).not.toBe(closed.session_id);
  expect(next.messages).toHaveLength(1);
  expect((await api.load()).sessions.find(s=>s.session_id===closed.session_id)).toEqual(closed);
});

it("separates the six recommendations from the personal library and migrates old cached internal skill IDs", async () => {
  const seed=previewSeed();
  expect(seed.skills.every(s=>!s.builtin)).toBe(true);
  seed.skills.push({...seed.skills[0],skill_id:"hidden-skill",name:"project-bootstrap",builtin:true});
  seed.bots[0].skill_ids.push("hidden-skill","missing-internal-id");
  const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const storage={getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>{memory.set(k,v);}};
  let api=createPreviewApi(storage,0);
  expect((await api.load()).skills).toHaveLength(2);
  expect((await api.load()).bots[0].skill_ids).toEqual(["skill-review","skill-docs"]);
  const list=await api.listRecommendedSkills();
  expect(list.map(s=>s.slug)).toEqual(["paico-design","okf-generate","okf-consume","okf-audit","ui-auto-test","flow-closure-audit"]);
  expect(list.every(s=>!s.installed && s.content===undefined)).toBe(true);
  const id=list[0].id, detail=await api.getRecommendedSkill(id);
  expect(detail.references).toHaveLength(2);
  expect(detail.content_hash).toMatch(/^[a-f0-9]{64}$/);
  const copy=await api.installRecommendedSkill(id);
  expect(copy).toMatchObject({recommended_skill_id:id,name:detail.name,content:detail.content,reference_count:2,references:detail.references});
  expect(copy.skill_id).not.toBe(detail.id);
  expect(copy.builtin).not.toBe(true);
  expect(await api.skillReferenceContent!(copy.skill_id,copy.references![0].path)).toContain("# layout.md");
  await expect(api.skillReferenceContent!(copy.skill_id,"missing.md")).rejects.toThrow();
  expect((await api.installRecommendedSkill(id)).skill_id).toBe(copy.skill_id);
  expect((await api.load()).skills).toHaveLength(3);
  await api.mutate({type:"skill.save",skill:{...copy,name:"Personal design",content:"# My version",recommended_skill_id:"another-source"}});
  expect((await api.load()).skills.find(s=>s.skill_id===copy.skill_id)?.recommended_skill_id).toBe(id);
  api=createPreviewApi(storage,0);
  expect(await api.getRecommendedSkill(id)).toMatchObject({installed:true,installed_skill_id:copy.skill_id,name:detail.name,content:detail.content});
  let state=await api.load();
  await api.mutate({type:"bot.save",bot:{...state.bots[0],skill_ids:[copy.skill_id]}});
  state=await api.mutate({type:"skill.delete",skill_id:copy.skill_id});
  expect(state.bots[0].skill_ids).toEqual([]);
  expect(await api.getRecommendedSkill(id)).toMatchObject({installed:false,installed_skill_id:undefined});
  expect((await api.installRecommendedSkill(id)).skill_id).not.toBe(copy.skill_id);
});

it("normalizes mixed commas and searches all skill metadata, using the same recommendation tags in both locales",()=>{
  expect(parseSkillTags(" 设计，UI, 测试 , UI,，")).toEqual(["设计","UI","测试"]);
  expect(parseSkillTags(" ， ,  ")).toEqual([]);
  const row={name:"Design Guide",description:"Review layouts",tags:["自动化","UI"],slug:"guide-v2"};
  for (const query of ["design","LAYOUT"," ui ","自动化","guide-v2","  "]) expect(matchesSkillQuery(row,query)).toBe(true);
  expect(matchesSkillQuery(row,"not found")).toBe(false);
  for(const lang of ["zh","en"] as const) expect(previewRecommendedSkills(lang).map(s=>s.tags)).toEqual([
    ["设计","UI","通用"],["文档","开发","通用"],["文档","通用"],["文档","审查","开发"],["测试","自动化","UI"],["测试","审查","通用"],
  ]);
});

it("installs alongside a same-name personal skill and migrates prior copies using catalog IDs", async () => {
  const seed=previewSeed();
  const memory=new Map<string,string>();
  const storage={getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>{memory.set(k,v);}};
  const api=createPreviewApi(storage,0);
  const rec=(await api.listRecommendedSkills())[0];
  const personal={...seed.skills[0],name:rec.name,content:"# Personal"};
  memory.set("skiff.preview.v2",JSON.stringify({...seed,skills:[personal]}));
  expect(await api.getRecommendedSkill(rec.id)).toMatchObject({installed:false});
  const copy=await api.installRecommendedSkill(rec.id);
  expect(copy).toMatchObject({name:rec.name,recommended_skill_id:rec.id});
  expect((await api.load()).skills).toEqual([personal,copy]);
  const {recommended_skill_id: _,...legacyCopy}=copy;
  memory.set("skiff.preview.v2",JSON.stringify({...seed,skills:[personal,{...legacyCopy,name:"Renamed"}],recommended_skill_installs:{[rec.id]:copy.skill_id}}));
  expect(await api.getRecommendedSkill(rec.id)).toMatchObject({installed:true,installed_skill_id:copy.skill_id});
  expect(await api.installRecommendedSkill(rec.id)).toMatchObject({name:"Renamed",recommended_skill_id:rec.id});
  expect((await api.load()).skills).toHaveLength(2);
});

it("keeps router bots and their references out of the visible workspace", () => {
  const s = previewSeed();
  const router = {...s.bots[0], bot_id:"hidden-router", role_kind:"router", name:"Hidden router"};
  const secretSession = {...s.sessions[0], session_id:"hidden-session", bot_id:router.bot_id};
  const hidden = {...s,bots:[...s.bots,router],sessions:[...s.sessions,secretSession],
    projects:s.projects.map(p=>({...p,bot_ids:[...p.bot_ids,router.bot_id],members:[{bot_id:router.bot_id,relation_description:"Hidden router"}]}))};
  const result = publicWorkspace(hidden);
  expect(JSON.stringify(result)).not.toContain("hidden-router");
  expect(JSON.stringify(result)).not.toContain("hidden-session");
  expect(result.bots).toEqual(s.bots);
});

it("simulates a decision and rejects stale, invalid or duplicate responses", async () => {
  const seed = previewSeed();
  const memory = new Map([["skiff.preview.v2", JSON.stringify(seed)]]);
  const api = createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  const session = seed.sessions.find(s=>s.session_id==="session-preview-decision")!;
  const question = session.messages[1].question_card!.worker_decision!;
  const action = {...decisionRef(session.messages[1])!,type:"worker.decision" as const,session_id:session.session_id,worker_id:question.worker_id,question_id:question.question_id,option_id:"merge",custom_input:"Keep dates"};
  await expect(api.mutate({...action,task_id:"wrong"})).rejects.toThrow();
  await expect(api.mutate({...action,activity_id:"wrong"})).rejects.toThrow();
  await expect(api.mutate({...action,option_id:"unknown"})).rejects.toThrow();
  await expect(api.mutate({...action,question_id:"old"})).rejects.toThrow();
  const followup = await api.send({session_id:session.session_id,agent_id:"",content:"Continue"},()=>{});
  expect(followup.sessions.find(s=>s.session_id===session.session_id)?.needs_you).toBe(true);
  const result = await api.mutate(action);
  expect(result.sessions.find(s=>s.session_id===session.session_id)).toMatchObject({needs_you:false,status:"idle"});
  expect(result.sessions.find(s=>s.session_id===session.session_id)?.messages[1].card_status).toBe("confirmed");
  expect(result.sessions.find(s=>s.session_id===session.session_id)?.messages.at(-1)?.content).toContain("Keep dates");
  expect(result.workers.find(w=>w.worker_id===question.worker_id)).toMatchObject({status:"completed",progress:100});
  await expect(api.mutate(action)).rejects.toThrow();
});
describe("workspace mutations", () => {
  it("recovers preview runs after reload, enforces conflicts and keeps dedicated chats on deletion", async () => {
    vi.useFakeTimers();
    try {
      const seed=previewSeed(), daily=seed.schedules[0], paused=seed.schedules[1];
      seed.schedule_limits={...seed.schedule_limits,max_active:1};
      const memory=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
      const storage={getItem:(k:string)=>memory.get(k)||null,setItem:(k:string,v:string)=>{memory.set(k,v);}};
      let api=createPreviewApi(storage,0);
      await expect(api.mutate({type:"schedule.toggle",schedule_id:paused.id,enabled:true})).rejects.toThrow("SCHEDULE_LIMIT_REACHED");
      await expect(api.mutate({type:"schedule.run",schedule_id:paused.id})).rejects.toThrow("SCHEDULE_LIMIT_REACHED");
      const started=await api.mutate({type:"schedule.run",schedule_id:daily.id});
      expect(started.schedules[0]).toMatchObject({last_run_status:"running"});
      await expect(api.mutate({type:"schedule.run",schedule_id:daily.id})).rejects.toThrow("SCHEDULE_ALREADY_RUNNING");
      vi.clearAllTimers(); // Simulate the original page unloading while the run is pending.
      api=createPreviewApi(storage,0);
      expect((await api.load()).schedules[0].last_run_status).toBe("running");
      await vi.advanceTimersByTimeAsync(1200);
      const done=await api.load();
      expect(done.schedules[0]).toMatchObject({last_run_status:"succeeded",running_at:null,session_id:daily.session_id});
      expect(done.sessions.find(s=>s.session_id===daily.session_id)?.messages).toHaveLength(4);
      const deleted=await api.mutate({type:"schedule.delete",schedule_id:daily.id});
      expect(deleted.sessions.some(s=>s.session_id===daily.session_id)).toBe(true);
      expect(deleted.schedules.some(t=>t.id===daily.id)).toBe(false);
      await api.mutate({type:"schedule.run",schedule_id:paused.id});
      await vi.advanceTimersByTimeAsync(1200);
      const retried=(await api.load()).schedules.find(t=>t.id===paused.id)!;
      expect(retried).toMatchObject({enabled:true,status:"active",last_run_status:"succeeded",last_error:"",consecutive_failures:0});
      expect(retried.session_id).toBeTruthy();
      expect((await api.load()).sessions.find(s=>s.session_id===retried.session_id)?.bot_id).toBe(paused.executor_bot_id);
    } finally { vi.useRealTimers(); }
  });
  it("creates independently coded projects and groups without generating members",()=>{
    const start=previewSeed();const next=reduceWorkspace(start,{type:"project.create",data:{name:"项目",description:"",bot_ids:[]}});const p=next.projects.at(-1)!;
    expect(p.code).toBe("P-004");expect(p.bot_ids).toEqual([]);expect(p.node_ids).toEqual([]);expect(next.bots).toEqual(start.bots);
    const grouped=reduceWorkspace(next,{type:"group.create",data:{name:"合并",description:"",project_ids:[p.project_id,start.projects[0].project_id]}});
    expect(grouped.groups.at(-1)?.code).toBe("PG-002");expect(grouped.bots).toEqual(start.bots);
    const deleted=reduceWorkspace(grouped,{type:"project.delete",project_id:p.project_id});expect(deleted.bots).toEqual(start.bots);
    expect(reduceWorkspace(deleted,{type:"project.create",data:{name:"第二个",description:""}}).projects.at(-1)?.code).toBe("P-005");
  });
  it("creates an independent member and aligns shared project memory",async()=>{
    const storage=new Map<string,string>();const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v)}},0);
    const member=await api.mutate({type:"bot.create",description:"帮我开发网页"});const id=member.created_id!;
    const next=await api.mutate({type:"project.create",data:{name:"初始名称",description:"",bot_ids:[id]}});const p=next.projects.at(-1)!;
    const updated=await api.mutate({type:"project.save",project:{...p,name:"新名称"}});
    expect(updated.bots.find(b=>b.bot_id===id)?.memory).toContain("新名称");
    const deleted=await api.mutate({type:"project.delete",project_id:p.project_id});expect(deleted.bots.find(b=>b.bot_id===id)?.memory).toContain("已删除");
  });
  it("stores relationship descriptions and Markdown context, and confirms relation cards atomically",async()=>{
    const storage=new Map<string,string>(),api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v)}},0);
    const member=await api.mutate({type:"bot.create",description:"帮我开发网页"});const bot=member.created_id!;
    const created=await api.mutate({type:"project.create",data:{name:"共享项目",description:"短简介",context_note:"# 公共信息\n目录 /docs",member_relations:[{bot_id:bot,relation_description:"部署"}]}});const p=created.projects.at(-1)!;
    expect(p.context_note).toContain("目录 /docs");expect(created.bots.find(b=>b.bot_id===bot)?.memory).toContain("部署");
    const time=new Date().toISOString(),session_id="a".repeat(32);await api.mutate({type:"session.create",session:{session_id,bot_id:bot,title:"新会话",updated_at:time,last_message_at:time,last_message_preview:"",status:"idle",unread_count:0,has_unread:false,needs_you:false,messages:[]}});
    const send=async(content:string)=>{const state=await api.send({session_id,content,agent_id:""},()=>{});const message=state.sessions.find(s=>s.session_id===session_id)!.messages.at(-1)!;return {...message.question_card!.relation!,ref:decisionRef(message)!};};
    let proposal=await send("帮我负责 PaiCo Web 的接口开发");expect(proposal.action).toBe("link_existing");expect((await api.load()).projects.find(p=>p.code==="P-003")?.bot_ids).not.toContain(bot);
    const linked=await api.mutate({...proposal.ref,type:"project.relation.answer",session_id,proposal_id:proposal.proposal_id,choice:"link_existing"});expect(linked.projects.find(p=>p.code==="P-003")?.members?.find(m=>m.bot_id===bot)?.relation_description).toContain("接口开发");
    proposal=await send("退出 PaiCo Web");const unlinked=await api.mutate({...proposal.ref,type:"project.relation.answer",session_id,proposal_id:proposal.proposal_id,choice:"unlink"});expect(unlinked.bots.find(b=>b.bot_id===bot)?.memory).toContain("[P-003] 已不再参与");
    proposal=await send("负责 PaiCo Server 的测试");const duplicate=await api.mutate({...proposal.ref,type:"project.relation.answer",session_id,proposal_id:proposal.proposal_id,choice:"create_and_link"});expect(duplicate.projects.at(-1)?.code).toBe("P-005");expect(duplicate.sessions.find(s=>s.session_id===session_id)?.needs_you).toBe(false);
  });
  it("does not turn a discussion about creating a project group into a pending decision",async()=>{
    const storage=new Map<string,string>(),api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v)}},0);
    const state=await api.load();
    const id="a".repeat(32);
    const next=await api.send({bot_id:"bot-secretary",new_session_id:id,client_message_id:"b".repeat(32),content:"为什么要创建项目组？",agent_id:""},()=>{});
    const reply=next.sessions.find(s=>s.session_id===id)!.messages.at(-1)!;
    expect(reply.role).toBe("assistant");
    expect(reply.question_card).toBeUndefined();
    expect(next.groups).toEqual(state.groups);
  });
  it("creates empty and single-project groups and clears a handled decision in its conversation",()=>{
    const start=previewSeed();
    const empty=reduceWorkspace(start,{type:"group.bootstrap",data:{name:"体验提升",description:"",project_ids:[]}});
    expect(empty.groups.at(-1)?.project_ids).toEqual([]);
    expect(empty.bots).toEqual(start.bots);
    const merged=reduceWorkspace(empty,{type:"group.bootstrap",data:{name:"",description:"",project_ids:[start.projects[0].project_id]}});
    expect(merged.groups.at(-1)?.name).toContain(start.projects[0].name);
    const item=start.items.find(i=>i.item_id==="item-scope")!;
    const next=reduceWorkspace(start,{type:"item.update",activity_id:"m2",item:resolveItem(item,"确认","负责人")});
    expect(start.sessions.find(s=>s.session_id==="session-launch")?.needs_you).toBe(true);
    expect(next.sessions.find(s=>s.session_id==="session-launch")?.needs_you).toBe(false);
    const session = start.sessions.find(s => s.session_id === "session-launch")!;
    session.messages.push({...session.messages[0], message_id:"pending-group", question_card:{kind:"group-bootstrap", title:"新建项目组"}});
    const retained = reduceWorkspace(start, {type:"item.update",activity_id:"m2", item:resolveItem(item,"确认","负责人")});
    expect(retained.sessions.find(s => s.session_id === session.session_id)?.needs_you).toBe(true);
  });
  it("confirmed Skill deletion detaches every Bot without deleting memory", () => {
    const s = previewSeed(),
      next = reduceWorkspace(s, {
        type: "skill.delete",
        skill_id: "skill-docs",
      });
    expect(
      next.skills.find((x) => x.skill_id === "skill-docs"),
    ).toBeUndefined();
    expect(next.bots.every((x) => !x.skill_ids.includes("skill-docs"))).toBe(
      true,
    );
    expect(next.bots.map((x) => x.memory)).toEqual(s.bots.map((x) => x.memory));
    expect(next.workers).toEqual(s.workers);
  });
  it("allows member removal without touching projects; only secretary protected", () => {
    const s=previewSeed(),p=s.projects[0];
    expect(reduceWorkspace(s,{type:"project.save",project:{...p,node_ids:[]}}).projects[0].node_ids).toEqual([]);
    expect(reduceWorkspace(s,{type:"bot.delete",bot_id:"bot-web-manager"}).projects).toHaveLength(s.projects.length);
    expect(()=>reduceWorkspace(s,{type:"bot.delete",bot_id:"bot-secretary"})).toThrow();
  });
  it("resolve a needs-you item once and retain the comment and decision", () => {
    const s = previewSeed();
    const item = resolveItem(s.items[0], "同意", "负责人");
    const next = reduceWorkspace(s, { type: "item.update", activity_id:"m2", item });
    expect(next.items[0].status).toBe("completed");
    expect(next.items[0].resolution).toBe("同意");
    expect(next.items[0].comments.at(-1)?.text).toBe("同意");
    expect(next.items.filter((i) => i.status === "needs-you")).toHaveLength(0);
  });
  it("only lists online and enabled Agents", () => {
    const s = previewSeed();
    expect(onlineAgents(s).map((x) => x.id)).toContain("agent-cloud-codex");
    expect(onlineAgents(s).map((x) => x.id)).not.toContain("agent-linux-zcode");
    const node = {
      ...s.nodes[0],
      agents: s.nodes[0].agents.map((a) => ({ ...a, enabled: false })),
    };
    expect(
      onlineAgents(reduceWorkspace(s, { type: "node.save", node })).map(
        (x) => x.id,
      ),
    ).not.toContain("agent-cloud-codex");
  });
  it("reading and ordinary replies preserve unresolved needs-you items", async () => {
    const map = new Map<string, string>();
    const api = createPreviewApi(
      {
        getItem: (k) => map.get(k) || null,
        setItem: (k, v) => {
          map.set(k, v);
        },
      },
      0,
    );
    const id = "session-launch";
    const marked = await api.mutate({
      type: "session.state",
      session_id: id,
      patch: { needs_you: true, has_unread: true },
    });
    expect(marked.sessions[0]).toMatchObject({
      has_unread: true,
      unread_count: 1,
      needs_you: true,
    });
    const read = await api.mutate({ type: "session.read", session_id: id });
    expect(read.sessions[0]).toMatchObject({
      has_unread: false,
      unread_count: 0,
      needs_you: true,
    });
    const reply = await api.send(
      { session_id: id, content: "回应", agent_id: "agent-cloud-codex" },
      () => {},
    );
    expect(reply.sessions[0]).toMatchObject({
      status: "running", // The linked Worker is still executing.
      active_turn_id: null,
      needs_you: true,
      has_unread: true,
      unread_count: 1,
    });
    const reset = await api.mutate({
      type: "session.state",
      session_id: id,
      patch: { status: "idle", title: "新标题", has_unread: false },
    });
    expect(reset.sessions[0]).toMatchObject({
      status: "idle",
      title: "新标题",
      has_unread: false,
      unread_count: 0,
    });
  });
  it("manual reset fences an in-flight ordinary preview reply", async () => {
    const map = new Map<string, string>();
    const api = createPreviewApi(
      {
        getItem: (k) => map.get(k) || null,
        setItem: (k, v) => {
          map.set(k, v);
        },
      },
      1,
    );
    const id = "session-launch";
    const pending = api.send(
      { session_id: id, content: "尚未回复", agent_id: "agent-cloud-codex" },
      () => {},
    );
    expect((await api.load()).sessions[0].status).toBe("running");
    await api.mutate({
      type: "session.state",
      session_id: id,
      patch: { status: "idle" },
    });
    await expect(pending).rejects.toThrow("会话已重置或删除");
    const latest = (await api.load()).sessions[0];
    expect(latest.status).toBe("idle");
    expect(latest.messages.at(-1)?.content).toBe("尚未回复");
  });
  it("streams explicitly labelled preview messages, isolated across sessions", async () => {
    const map = new Map<string, string>();
    const api = createPreviewApi(
      {
        getItem: (k) => map.get(k) || null,
        setItem: (k, v) => {
          map.set(k, v);
        },
      },
      0,
    );
    let text = "";
    const next = await api.send(
      {
        session_id: "session-launch",
        content: "测试消息",
        agent_id: "agent-cloud-codex",
      },
      (d) => (text += d),
    );
    expect(text).toMatch(/本地预览模式|Local preview/);
    expect(next.sessions[0].messages.at(-2)?.content).toBe("测试消息");
    expect(next.sessions[0].messages.at(-1)?.content).toBe(text);
    expect(next.sessions[1].messages).toHaveLength(0);
    expect(await api.load()).toEqual(next);
    expect(next.sessions[0]).toMatchObject({
      status: "running", // The linked Worker is still executing.
      active_turn_id: null,
      has_unread: true,
      unread_count: 2,
    });
    const read = await api.mutate({
      type: "session.read",
      session_id: "session-launch",
    });
    expect(read.sessions[0]).toMatchObject({
      has_unread: false,
      unread_count: 0,
    });
    expect(read.sessions[0].last_read_at).toBeTruthy();
    const removed = await api.mutate({
      type: "session.delete",
      session_id: "session-architecture",
    });
    expect(
      removed.sessions.some((s) => s.session_id === "session-architecture"),
    ).toBe(false);

    await expect(
      api.send(
        {
          session_id: "session-launch",
          content: "x",
          agent_id: "agent-linux-zcode",
        },
        () => {},
      ),
    ).rejects.toThrow("不在线");
  });
});

describe("node Worker preferences",()=>{
  const setup=()=>{
    const state=previewSeed();
    const node=state.nodes.find(n=>n.node_id==="node-mac")!;
    const project=state.projects[0];
    project.node_ids=[node.node_id];
    const bot={...state.bots.find(b=>b.bot_id==="bot-orange")!,last_node_id:node.node_id,default_agent_id:"",worker_model:"",worker_thinking:""};
    return {state,node,bot};
  };
  it("uses node default regardless of legacy member and turn settings",()=>{
    const {state,node,bot}=setup();
    expect(previewRoute(state,bot).engine).toBe("codex");
    const updated=reduceWorkspace(state,{type:"node.default-worker",node_id:node.node_id,engine:"codex"});
    expect(previewRoute(updated,bot).engine).toBe("codex");
    expect(previewRoute(updated,{...bot,default_agent_id:"agent-mac-agy"}).engine).toBe("codex");
    expect(previewRoute(updated,{...bot,last_node_id:node.node_id,last_engine:"agy"}).engine).toBe("codex");
    expect(previewRoute(updated,{...bot,last_node_id:node.node_id,last_engine:"agy"},node.node_id,"codex").engine).toBe("codex");
  });
  it("does not silently override an unavailable default agent",()=>{
    const {state,node,bot}=setup();
    node.agents.forEach(agent=>agent.ready=false);
    const route=previewRoute(state,bot);
    expect(route.status).toBe("agent_unavailable");
    expect(route.engine).toBe("codex");
    expect(previewRoute(state,bot,node.node_id,"codex").status).toBe("agent_unavailable");
  });
  it("keeps external model choices and falls back to the only ready CLI on removal",()=>{
    const {state,node,bot}=setup();
    const selected=node.agents[0];
    const configured=reduceWorkspace(state,{type:"node.agent.save",node_id:node.node_id,agent:{...selected,model:"preview/reasoning",thinking:"high"}});
    expect(previewRoute(configured,bot)).toMatchObject({engine:"codex",model:"preview/reasoning",thinking:"high"});
    expect(previewRoute(configured,{...bot,worker_model:"preview/standard",worker_thinking:"low"})).toMatchObject({model:"preview/reasoning",thinking:"high"});
    const assigned=reduceWorkspace(configured,{type:"node.default-worker",node_id:node.node_id,engine:"codex"});
    const codex=node.agents.find(a=>a.kind==="codex")!;
    for(const changed of [
      reduceWorkspace(assigned,{type:"node.agent.delete",node_id:node.node_id,agent_id:codex.agent_id}),
      reduceWorkspace(assigned,{type:"node.agent.save",node_id:node.node_id,agent:{...codex,enabled:false}}),
    ]) {
      expect(changed.nodes.find(n=>n.node_id===node.node_id)?.default_worker_engine).toBeNull();
      expect(previewRoute(changed,bot).engine).toBe("agy");
    }
  });
});

it.each(["queued", "running", "waiting_user"] as const)("cancels a %s Worker and recomputes only its linked session", async status => {
  const seed = previewSeed();
  const session = seed.sessions.find(s => s.session_id === "session-preview-decision")!;
  const otherSession = seed.sessions.find(s => s.session_id === "session-preview-permission")!;
  const id = session.messages[1].question_card!.worker_decision!.worker_id;
  const worker = seed.workers.find(w => w.worker_id === id)!;
  worker.status = status;
  session.status = "running";
  session.workers = [{id, status}, {id:"other-active", status:"queued"}];
  session.messages[1].workers = [{id, status}];
  seed.workers.push({...worker,worker_id:"other-active",status:"queued"});
  // An unrelated pending item must not be cleared by worker cancellation.
  session.messages.push({...session.messages[1],message_id:"item-message",question_card:undefined,workers:undefined,item_ids:[seed.items[0].item_id]});
  const memory = new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api = createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  const controller = new AbortController(), onEvent = vi.fn();
  const subscription = api.subscribe!(seed.account!.user_id,controller.signal,onEvent);
  try {
    await expect(api.cancelWorker(id)).resolves.toBeUndefined();
    let state = await api.load();
    let updated = state.sessions.find(s => s.session_id === session.session_id)!;
    expect(updated).toMatchObject({status:"running",needs_you:true,workers:[{id,status:"canceled"},{id:"other-active",status:"queued"}]});
    expect(updated.messages[1]).toMatchObject({card_status:"canceled",workers:[{id,status:"canceled"}]});
    expect(state.workers.find(w=>w.worker_id===id)?.status).toBe("canceled");
    expect(state.sessions.find(s=>s.session_id===otherSession.session_id)).toMatchObject({needs_you:true});
    if (typeof window !== "undefined") expect(onEvent).toHaveBeenCalledWith(expect.objectContaining({type:"worker.updated",resource_id:id}));
    await api.mutate({type:"item.update",activity_id:"m2",item:{...seed.items[0],status:"completed"}});
    await api.cancelWorker("other-active");
    state = await api.load();
    updated = state.sessions.find(s => s.session_id === session.session_id)!;
    expect(updated).toMatchObject({status:"idle",needs_you:false});
    await expect(api.cancelWorker(id)).resolves.toBeUndefined();
    expect((await api.load()).sessions.find(s=>s.session_id===session.session_id)).toEqual(updated);
  } finally {
    controller.abort();
    await subscription;
  }
});

it("retains the confirmed decision card when its resumed queue is canceled and preserves other pending questions",async()=>{
  const state = previewSeed();
  const session = state.sessions.find(s=>s.session_id==="session-preview-decision")!;
  const id = session.messages[1].question_card!.worker_decision!.worker_id;
  session.messages[1].card_status="confirmed";
  state.workers.find(w=>w.worker_id===id)!.status="queued";
  session.messages.push(state.sessions.find(s=>s.session_id==="session-preview-permission")!.messages[1]);
  session.status="running";
  const memory=new Map([["skiff.preview.v2",JSON.stringify(state)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  await api.cancelWorker(id);
  const updated=(await api.load()).sessions.find(s=>s.session_id===session.session_id)!;
  expect(updated).toMatchObject({status:"idle",needs_you:true});
  expect(updated.messages[1].card_status).toBe("confirmed");
  expect(updated.messages[2].card_status).toBeUndefined();
});


it.each(["feishu", "wechat"] as const)("keeps %s credentials through name edits and preserves member ownership",async kind=>{
  const storage = new Map<string,string>();
  const api = createPreviewApi({getItem:k=>storage.get(k)||null, setItem:(k,v)=>{storage.set(k,v);}},0);
  const bot = "bot-secretary";
  const account = kind === "wechat" ? {bot_id:"support",secret:"private-wecom"} : {app_id:"test-app",app_secret:"private-feishu"};
  const row = await api.createBotConnector(bot,{kind,name:"Support",enabled:true,config:{...account,allowed_senders:["alice"]}});
  expect(row).toMatchObject({bot_id:bot,configured:true,config:{allowed_senders:["alice"]}});
  await api.updateBotConnector(bot,row.id,{name:"Team",config:{allowed_senders:[]}});
  expect(await api.testBotConnector(bot,row.id)).toMatchObject({ok:true,status:"connected"});
  expect(await api.getBotConnectorStatus(bot,row.id)).toMatchObject({last_test_ok:true,last_tested_at:expect.any(String)});
  const before = (await api.load()).bots.find(b=>b.bot_id===bot)!;
  await api.mutate({type:"bot.save",bot:{...before,connectors:[],name:"Updated member"}});
  expect(await api.listBotConnectors(bot)).toHaveLength(1);
  expect(storage.get("skiff.preview.v2")).not.toContain("private-");
  await api.deleteBotConnector(bot,row.id);
  expect(await api.listBotConnectors(bot)).toHaveLength(0);
});

it("queues attachments by durable ID, releases canceled drafts, skips the queue on interrupt and stops only the observed reply", async()=>{
  vi.useFakeTimers();
  try {
    const memory=new Map<string,string>();
    const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},20);
    const session_id="session-launch", req=(content:string)=>({session_id,agent_id:"agent-cloud-codex",content});
    const session=async()=>(await api.load()).sessions.find(s=>s.session_id===session_id)!;
    const first=api.send(req("First"),()=>{}).catch(error=>error);
    const firstTurn=(await session()).active_turn_id!;
    await vi.advanceTimersByTimeAsync(80);
    const partial=(await api.activeStreams!())[0].text;
    expect(partial.length).toBeGreaterThan(0);
    const attachment=await api.uploadAttachment(new File(["abc"],"queue.txt",{type:"text/plain"}),{session_id,bot_id:"bot-orange"});
    const receipt=vi.fn();
    await api.send({...req("Cancel me"),attachment_ids:[attachment.id],onAccepted:receipt},()=>{});
    const canceled=(await session()).messages.find(m=>m.content==="Cancel me")!;
    expect(receipt).toHaveBeenCalledWith(expect.objectContaining({message_id:canceled.message_id,status:"queued"}),expect.objectContaining({active_turn_id:firstTurn}));
    expect(canceled.attachments).toEqual([attachment]);expect((await session()).draft_attachments).toEqual([]);
    await api.send(req("FIFO"),()=>{});
    await api.send(req("Immediate"),()=>{});
    const immediate=(await session()).messages.find(m=>m.content==="Immediate")!;
    await api.mutate({type:"session.queue.cancel",session_id,message_id:canceled.message_id});
    await expect(api.attachmentContent(attachment.id)).rejects.toThrow("附件不存在");
    const running=await api.mutate({type:"session.queue.interrupt",session_id,message_id:immediate.message_id});
    const interrupted=running.sessions.find(s=>s.session_id===session_id)!;
    expect(interrupted.active_turn_id).not.toBe(firstTurn);
    expect(interrupted.messages.find(m=>m.turn_id===firstTurn&&m.role==="assistant")).toMatchObject({interrupted:true,content:partial});
    expect(interrupted.messages.find(m=>m.message_id===immediate.message_id)).toMatchObject({status:"sending",turn_id:interrupted.active_turn_id});
    expect(interrupted.messages.find(m=>m.content==="FIFO")).toMatchObject({status:"queued"});
    await expect(api.mutate({type:"session.queue.cancel",session_id,message_id:immediate.message_id})).rejects.toMatchObject({status:409});
    await api.mutate({type:"session.stop",session_id,turn_id:firstTurn});
    expect((await session()).active_turn_id).toBe(interrupted.active_turn_id);
    await vi.advanceTimersByTimeAsync(80);
    const stopped=await api.mutate({type:"session.stop",session_id,turn_id:interrupted.active_turn_id!});
    const next=stopped.sessions.find(s=>s.session_id===session_id)!;
    expect(next.messages.find(m=>m.content==="FIFO")).toMatchObject({status:"sending",turn_id:next.active_turn_id});
    expect(stopped.workers.find(w=>w.worker_id==="worker-web")?.status).toBe("running");
    await vi.runAllTimersAsync();
    expect(await first).toMatchObject({status:409});
    const final=await session();
    expect(final.status).toBe("running");expect(final.active_turn_id).toBeNull();
    expect(final.messages.filter(m=>m.interrupted)).toHaveLength(2);
    expect(final.messages.find(m=>m.content==="Cancel me")).toBeUndefined();
    expect(final.messages.find(m=>m.content==="FIFO")?.status).toBe("sent");
  } finally {vi.useRealTimers();}
});

it("keeps directed collaboration input with its order and removes finished project tasks", async () => {
  const state = previewProjectTasks("en", "dual"), session = state.sessions[0];
  const [incoming, forward] = session.messages;
  const order = {id:incoming.source!.collaboration_id!, kind:"delegate" as const,
    from_bot_id:"bot-server", to_bot_id:session.bot_id, origin_session_id:"session-schedule-daily",
    target_session_id:session.session_id, title:"Check keyboard navigation", status:"queued" as const};
  state.collaborations = [order];
  const storage = new Map([["skiff.preview.v2", JSON.stringify(state)]]);
  const api = createPreviewApi({getItem:k=>storage.get(k)??null, setItem:(k,v)=>{storage.set(k,v);}}, 0);
  for (const type of ["session.queue.cancel", "session.queue.interrupt"] as const) {
    await expect(api.mutate({type, session_id:session.session_id, message_id:incoming.message_id})).rejects.toMatchObject({status:409});
  }
  await api.cancelCollaboration(order.id);
  const updated = (await api.load()).sessions.find(s=>s.session_id===session.session_id)!;
  expect(updated.messages).toEqual([forward]);
  expect(updated.status).toBe("running");
  expect(await api.listProjectActiveTasks("project-web")).toHaveLength(3);
  await api.cancelWorker("worker-web");
  expect((await api.listProjectActiveTasks("project-web")).map(t=>t.worker_id)).not.toContain("worker-web");
  await expect(api.listProjectActiveTasks("missing")).rejects.toMatchObject({status:404});
});

it("renames persistent preview devices without changing the original name, derived tasks or agent preferences",async()=>{
  const fixture=previewProjectTasks("zh","dual");
  const memory=new Map([["skiff.preview.v2",JSON.stringify(fixture)]]);
  const api=createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  for(const node of fixture.nodes.filter(n=>!n.ephemeral && n.type!=="cloud")){
    let state=await api.mutate({type:"node.rename",node_id:node.node_id,alias:"  研发设备 🧭  "});
    expect(state.nodes.find(n=>n.node_id===node.node_id)).toMatchObject({name:node.name,alias:"研发设备 🧭",agents:node.agents});
    if(node.supports_agents){
      expect(onlineAgents(state).filter(a=>node.agents.some(n=>n.agent_id===a.id)).every(a=>a.label.startsWith("研发设备 🧭 · "))).toBe(true);
      const route=previewRoute(state,state.bots[0],node.node_id);
      if(route.node_id===node.node_id)expect(route.node_name).toBe("研发设备 🧭");
    }
    const tasks=state.projects.flatMap(p=>p.active_tasks||[]).filter(t=>t.node_id===node.node_id);
    expect(tasks.every(t=>t.node_name==="研发设备 🧭")).toBe(true);
    for(const bad of ["坏\n名称","名称\u0001","🧭".repeat(61)]){
      expect(()=>reduceWorkspace(state,{type:"node.rename",node_id:node.node_id,alias:bad})).toThrow();
    }
    state=await api.mutate({type:"node.save",node:{...node,name:"重新上报"}});
    expect(state.nodes.find(n=>n.node_id===node.node_id)).toMatchObject({name:"重新上报",alias:"研发设备 🧭"});
    state=await api.mutate({type:"node.rename",node_id:node.node_id,alias:" "});
    expect(state.nodes.find(n=>n.node_id===node.node_id)).toMatchObject({name:"重新上报",alias:""});
    expect(state.projects.flatMap(p=>p.active_tasks||[]).filter(t=>t.node_id===node.node_id).every(t=>t.node_name==="重新上报")).toBe(true);
  }
  await expect(api.mutate({type:"node.rename",node_id:"browser-preview",alias:"no"})).rejects.toThrow();
  await expect(api.mutate({type:"node.rename",node_id:"missing",alias:"no"})).rejects.toThrow();
  expect(reduceWorkspace(fixture,{type:"node.rename",node_id:"node-mac",alias:"🧭".repeat(60)}).nodes.find(n=>n.node_id==="node-mac")?.alias).toBe("🧭".repeat(60));
});

it("hides cached switch markers from search and sends independently of old snapshots", async()=>{
  const seed=previewSeed(), bot=seed.bots.find(b=>b.bot_id==="bot-orange")!;
  const history=emptySession("live-switch",bot.bot_id);
  history.messages=[{message_id:"earlier",role:"assistant",content:"Earlier reply",created_at:new Date().toISOString()}];
  seed.sessions=[history];
  seed.workers=[];
  const mem=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>mem.get(k)||null,setItem:(k,v)=>{mem.set(k,v);}},0);
  history.chat_engine = "claude";
  history.chat_model = "old";
  history.chat_thinking = "high";
  history.messages.push({message_id:"old-switch",role:"system",content:"切换为",created_at:new Date().toISOString(),engine_switch:{from_engine:"codex",to_engine:"claude",to_model:"old"}});
  mem.set("skiff.preview.v2", JSON.stringify(seed));
  const next = await api.send({session_id:history.session_id,content:"Continue",dispatch:false,agent_id:""},()=>{});
  const finished = next.sessions.find(s=>s.session_id===history.session_id)!;
  expect(finished.chat_engine).toBe("codex");
  expect(finished.messages.filter(m=>m.role==="system")).toEqual([history.messages[1]]);
  expect(finished.messages.at(-1)?.content).not.toMatch(/本次对话模型|Chat model/);
  expect((await api.search!({q:"切换为",scope:"messages"})).messages).toEqual([]);
});
it("keeps the platform preview default independent of device Worker preferences", async () => {
  const seed = previewSeed(), bot = seed.bots[0], cloud = seed.nodes.find(n=>n.type==="cloud")!;
  bot.chat_engine = "claude";
  const memory = new Map([["skiff.preview.v2", JSON.stringify(seed)]]);
  const api = createPreviewApi({getItem:k=>memory.get(k)||null,setItem:(k,v)=>{memory.set(k,v);}},0);
  await api.mutate({type:"node.default-worker",node_id:cloud.node_id,engine:"agy"});
  const id="b".repeat(32), shell=await api.prepareSession(bot.bot_id,id);
  expect(shell.chat_engine).toBe("codex");
  const result=await api.load();
  expect(result.sessions.some(s=>s.session_id===id)).toBe(false);
  expect(result.nodes.find(n=>n.node_id===cloud.node_id)?.default_worker_engine).toBe("agy");
});

it("keeps permanent task numbers across preview history, search and project deletion",async()=>{
  const storage=new Map<string,string>();
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  const project=(await api.mutate({type:"project.create",data:{name:"Queue",description:""}})).projects.at(-1)!;
  const create={type:"task.create",project_id:project.project_id,title:"Review",description:""} as const;
  const [task]=(await api.mutate(create)).tasks!;
  expect(task).toMatchObject({code:"T-011",status:"planned",activities:[]});
  await expect(api.mutate({type:"project.delete",project_id:project.project_id})).rejects.toMatchObject({status:409});
  await api.mutate({type:"task.cancel",task_id:task.id});
  await expect(api.mutate({type:"task.start",task_id:task.id})).rejects.toMatchObject({status:409});
  expect((await api.search({q:"t-011"})).projects).toMatchObject([{id:project.project_id,matched_field:"task_code",snippet:"T-011 Review"}]);
  await api.mutate({type:"project.delete",project_id:project.project_id});
  expect((await api.mutate({...create,project_id:"project-web"})).tasks![0].code).toBe("T-012");
});

it("rejects stale and mismatched approvals without resolving a parallel card",async()=>{
  const {previewStage2}=await import("./preview"),seed=previewStage2("en");
  const chat=seed.sessions.find(s=>s.session_id==="session-workspace-stage2")!;
  chat.messages=["one","two"].map(id=>({message_id:id,role:"assistant",content:"",created_at:new Date().toISOString(),
    question_card:{kind:"agent-approval",activity_id:id,task_id:"task-"+id,approval_id:"approval-"+id,expires_at:new Date(Date.now()+60_000).toISOString()}}));
  const storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v)}},0);
  await api.load();
  const answer={type:"approval.answer" as const,session_id:chat.session_id,task_id:"task-two",activity_id:"two",approval_id:"approval-two",decision:"deny" as const};
  await expect(api.mutate({...answer,task_id:"task-one"})).rejects.toMatchObject({status:409});
  const next=await api.mutate(answer);
  const active=next.sessions.find(s=>s.session_id===chat.session_id)!;
  expect(active.needs_you).toBe(true);
  expect(active.messages.map(m=>m.card_status)).toEqual([undefined,"denied"]);
  await expect(api.mutate(answer)).rejects.toMatchObject({status:409});
});

it("previews parallel durable tasks, explicitly owned activity, owner operations and device purposes",async()=>{
  const {previewStage2}=await import("./preview"),seed=previewStage2("en"),storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  const state=await api.load(),task=state.projects[0].tasks![0];
  expect(state.tasks?.filter(t=>t.session_id===task.session_id).map(t=>t.project_id)).toContain("project-server");
  expect(state.projects[0].activities).toEqual([]);
  expect(state.tasks?.every(t=>t.activities.every(a=>a.task_id===t.id&&a.activity_id===a.id))).toBe(true);
  expect(state.projects[0].tasks?.flatMap(t=>t.activities).map(a=>a.activity_type)).toEqual(expect.arrayContaining(["device_run","collaboration","needs_you"]));
  expect((await api.mutate({type:"task.cancel",task_id:"task-preview-api"})).has_active_workers).toBe(false);
  const edited=await api.mutate({type:"task.edit",task_id:task.id,patch:{title:"Updated",summary:"Progress"}});
  expect(edited.tasks?.find(t=>t.id===task.id)).toMatchObject({title:"Updated",summary:"Progress",status:"doing"});
  const canceled=await api.mutate({type:"task.cancel",task_id:task.id});
  expect(canceled.has_active_workers).toBe(true);
  expect(canceled.workers.find(w=>w.worker_id==="worker-stage2")?.status).toBe("running");
  expect(canceled.tasks?.some(t=>t.id===task.id)).toBe(false);
  expect((await api.listProjectTasks("project-web")).tasks.find(t=>t.id===task.id)?.status).toBe("canceled");
  await api.mutate({type:"task.complete",task_id:"task-preview-docs"});
  expect((await api.listProjectTasks("project-web")).tasks.find(t=>t.id==="task-preview-docs")?.status).toBe("done");
  for(const note of ["Build and test",""]){
    const edited=await api.mutate({type:"project.node.relation",project_id:"project-web",node_id:"node-mac",relation_description:note});
    expect(edited.projects[0].node_relations![0].relation_description).toBe(note);
  }
  await expect(api.mutate({type:"project.node.relation",project_id:"project-web",node_id:"node-mac",relation_description:"a".repeat(201)})).rejects.toMatchObject({status:400});
  const saved=await api.mutate({type:"project.node.relation",project_id:"project-web",node_id:"node-linux",relation_description:"Deploy"});
  expect(saved.projects[0].node_relations).toHaveLength(2);
  await api.cancelWorker("worker-stage2");
  expect((await api.listProjectTasks("project-web")).tasks.find(t=>t.id===task.id)?.activities[0].status).toBe("canceled");
});

it("reopens historical tasks by ID in preview, retains their activity and supports idempotent summary updates",async()=>{
  const {previewStage2}=await import("./preview"),seed=previewStage2("en"),storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>storage.get(k)||null,setItem:(k,v)=>{storage.set(k,v);}},0);
  const done=seed.closed_project_tasks![0],canceled=seed.tasks![0];
  await api.mutate({type:"task.cancel",task_id:canceled.id});
  for(const task of [done,canceled]){
    const state=await api.reopenProjectTask(task.id);
    const reopened=state.tasks!.find(t=>t.id===task.id)!;
    expect(reopened).toMatchObject({...task,status:"doing",closed_at:null,updated_at:expect.any(String)});
    expect(reopened.updated_at).not.toBe(task.updated_at);
    expect(state.projects.find(p=>p.project_id===task.project_id)?.tasks?.[0]).toEqual(reopened);
    expect(state.has_active_workers).toBe(task.id===canceled.id);
    expect((await api.listProjectTasks(task.project_id!)).tasks.filter(t=>t.id===task.id)).toEqual([reopened]);
    expect((await api.reopenProjectTask(task.id)).tasks!.find(t=>t.id===task.id)).toEqual(reopened);
  }
  const edited=await api.reopenProjectTask(done.id,"New follow-up");
  expect(edited.tasks!.find(t=>t.id===done.id)?.summary).toBe("New follow-up");
  await expect(api.reopenProjectTask("missing")).rejects.toMatchObject({status:404});
  await expect(api.reopenProjectTask(done.id,"a".repeat(4001))).rejects.toMatchObject({status:400});
  expect((await api.load()).tasks!.find(t=>t.id===done.id)?.summary).toBe("New follow-up");
});

it("settles only the chosen activity even when sibling workspace cards share their proposal", async () => {
  const {previewStage2} = await import("./preview");
  const seed = previewStage2("en");
  const chat = seed.sessions.find(s=>s.session_id==="session-workspace-stage2")!;
  const original = chat.messages.at(-1)!;
  const card = original.question_card!;
  chat.messages.push({...original,message_id:"sibling",question_card:{...card,activity_id:"sibling"}});
  const store = new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api = createPreviewApi({getItem:k=>store.get(k)??null,setItem:(k,v)=>{store.set(k,v);}},0);
  const answer = {type:"workspace.action.answer" as const,session_id:chat.session_id,task_id:card.task_id!,
    activity_id:original.message_id,proposal_id:card.workspace_action!.proposal_id,choice:"cancel" as const};
  const after = await api.mutate(answer);
  const current = after.sessions.find(s=>s.session_id===chat.session_id)!;
  expect(current.needs_you).toBe(true);
  expect(current.messages.at(-1)?.card_status).toBeFalsy();
  expect(after.tasks?.find(t=>t.id===card.task_id)?.activities[0].status).toBe("canceled");
  await expect(api.mutate(answer)).rejects.toMatchObject({status:409});
  const done = await api.mutate({...answer,activity_id:"sibling"});
  expect(done.sessions.find(s=>s.session_id===chat.session_id)?.needs_you).toBe(false);
});

it("previews workspace action confirmation and cancellation without canceling a Worker; persists expiry and retains conflicts",async()=>{
  const {previewStage2}=await import("./preview"),seed=previewStage2("en"),store=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
  const api=createPreviewApi({getItem:k=>store.get(k)||null,setItem:(k,v)=>{store.set(k,v);}},0);
  const answer={type:"workspace.action.answer" as const,session_id:"session-workspace-stage2",task_id:"task-preview-config",activity_id:"workspace-stage2-update",proposal_id:"workspace-stage2-update",choice:"confirm" as const};
  await expect(api.mutate({task_id:answer.task_id,activity_id:answer.activity_id,type:"worker.decision",session_id:answer.session_id,worker_id:answer.proposal_id,question_id:answer.proposal_id,option_id:"confirm"})).rejects.toThrow();
  await expect(api.mutate({...answer,activity_id:"other"})).rejects.toMatchObject({status:409});
  await expect(api.mutate({...answer,task_id:"other"})).rejects.toMatchObject({status:409});
  const confirmed=await api.mutate(answer);
  expect(confirmed.sessions.find(s=>s.session_id===answer.session_id)?.messages.at(-1)?.card_status).toBe("confirmed");
  expect(confirmed.workers.find(w=>w.worker_id==="worker-stage2")?.status).toBe("running");
  const canceled=await api.mutate({...answer,session_id:"session-workspace-stage2-cancel",task_id:"task-preview-cleanup",activity_id:"workspace-stage2-delete",proposal_id:"workspace-stage2-delete",choice:"cancel"});
  expect(canceled.skills.some(s=>s.skill_id==="skill-review")).toBe(true);
  expect(canceled.sessions.find(s=>s.session_id==="session-workspace-stage2-cancel")?.messages.at(-1)?.card_status).toBe("canceled");
  const card=seed.sessions.find(s=>s.session_id===answer.session_id)!.messages.at(-1)!.question_card!;
  card.workspace_action!.action="disable_device_agent";card.workspace_action!.target_id="agent-mac-codex";
  store.set("skiff.preview.v2",JSON.stringify(seed));
  await expect(api.mutate(answer)).rejects.toMatchObject({status:409,message:"ACTIVE_WORKERS_EXIST"});
  expect((await api.load()).sessions.find(s=>s.session_id===answer.session_id)?.messages.at(-1)?.card_status).toBeFalsy();
  card.workspace_action!.target_id="missing";
  store.set("skiff.preview.v2",JSON.stringify(seed));
  await expect(api.mutate(answer)).rejects.toMatchObject({status:409,responseStatus:"expired"});
  expect((await api.load()).sessions.find(s=>s.session_id===answer.session_id)?.messages.at(-1)?.card_status).toBe("expired");
});


it("ending a Preview device run or collaboration updates its activity, not the parent task",async()=>{
  const {previewStage2}=await import("./preview"),fixture=previewStage2("zh"),store=new Map([["skiff.preview.v2",JSON.stringify(fixture)]]);
  const api=createPreviewApi({getItem:k=>store.get(k)||null,setItem:(k,v)=>{store.set(k,v);}},0);
  await api.cancelWorker("worker-stage2");
  await api.cancelCollaboration("activity-review");
  const task=(await api.load()).projects[0].tasks!.find(t=>t.id==="task-preview-release")!;
  expect(task.status).toBe("doing");
  expect(task.activities.map(a=>a.status)).toEqual(["canceled","canceled"]);
});

it("keeps preview upload shells and invalid first admissions out of storage, then promotes attachments and idempotent messages",async()=>{
 const seed=previewSeed(),storage=new Map([["skiff.preview.v2",JSON.stringify(seed)]]);
 const memory={getItem:(k:string)=>storage.get(k)||null,setItem:(k:string,v:string)=>{storage.set(k,v);}};
 const api=createPreviewApi(memory,0),bot=seed.bots[0],uploadId="c".repeat(32),id="d".repeat(32),key="e".repeat(32);
 const before=storage.get("skiff.preview.v2");
 expect(await api.prepareSession(bot.bot_id,uploadId)).toMatchObject({session_id:uploadId,bot_id:bot.bot_id});
 await api.prepareSession(bot.bot_id,uploadId);
 expect(storage.get("skiff.preview.v2")).toBe(before);
 const request={new_session_id:id,client_message_id:key,bot_id:bot.bot_id,agent_id:"",content:"Hello lazy"};
 await expect(api.send({...request,new_session_id:"invalid"},()=>{})).rejects.toMatchObject({status:400,code:"INVALID_SESSION_ID"});
 await expect(api.send({...request,content:" "},()=>{})).rejects.toMatchObject({status:400});
 expect(storage.get("skiff.preview.v2")).toBe(before);
 const file=await api.uploadAttachment(new File(["hello"],"notes.txt",{type:"text/plain"}),{bot_id:bot.bot_id,session_id:uploadId});
 expect((await api.load()).sessions.find(s=>s.session_id===uploadId)?.draft_attachments).toEqual([file]);
 await api.deleteAttachment(file.id);
 expect((await api.load()).sessions.some(s=>s.session_id===uploadId)).toBe(false);
 expect((await api.prepareSession(bot.bot_id,uploadId)).session_id).toBe(uploadId);
 const accepted=vi.fn();
 await api.send({...request,onAccepted:accepted},()=>{});
 expect(accepted.mock.calls[0][0]).toMatchObject({content:"Hello lazy",status:"queued"});
 const firstId=accepted.mock.calls[0][0].message_id;
 const fresh=createPreviewApi(memory,0);
 await fresh.send({...request,onAccepted:accepted},()=>{});
 expect(accepted.mock.calls[1][0].message_id).toBe(firstId);
 await expect(fresh.send({...request,client_message_id:"other"},()=>{})).rejects.toMatchObject({status:409,code:"SESSION_ID_CONFLICT"});
 await fresh.send({session_id:id,bot_id:bot.bot_id,agent_id:"",content:"Next"},()=>{});
 const session=(await fresh.load()).sessions.find(s=>s.session_id===id)!;
 expect(session.messages.filter(m=>m.role==="user").map(m=>m.content)).toEqual(["Hello lazy","Next"]);
});

it("confirms dispatch with exactly one pure worker card and no synthetic Pai reply", async () => {
  const seed = previewSeed();
  const bot = seed.bots.find(b => b.kind === "project")!;
  const session = emptySession("dispatch-preview", bot.bot_id, "Dispatch");
  seed.sessions.push(session);
  const memory = new Map([["skiff.preview.v2", JSON.stringify(seed)]]);
  const api = createPreviewApi({getItem: k => memory.get(k) ?? null, setItem: (k,v) => {memory.set(k,v);}}, 0);
  await api.send({session_id: session.session_id, content: "Execute the task", agent_id: "", dispatch: true}, () => {});
  const messages = (await api.load()).sessions.find(s => s.session_id === session.session_id)!.messages;
  const before = messages.length;
  const node = seed.nodes.find(n => n.type === "cloud")!;
  const next = await api.mutate({...decisionRef(messages.at(-1)!)!, type: "execution.confirm", session_id: session.session_id, node_id: node.node_id});
  const updated = next.sessions.find(s => s.session_id === session.session_id)!;
  expect(updated.messages).toHaveLength(before + 1);
  const card = updated.messages[before];
  expect(card.content).toBe("");
  expect(card.worker_ids).toHaveLength(1);
  expect(next.workers.find(w => w.worker_id === card.worker_ids![0])?.status).toBe("completed");
  expect(updated.last_message_preview).toBe("Execute the task");
});
