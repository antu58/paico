import {afterEach,expect,it,vi} from "vitest";
import {canSubmitChat,decodeHosts,InvalidHostSnapshot} from "./hostSnapshot";
import {HostSync} from "./hostSync";
import {createRemoteApi} from "./remote";

// Client-only examples of blueprint §4.1–4.3 until the shared vectors land.
const pai = "b".repeat(32);
function fixture() {
  const node = {node_id:"desk",device_type:"desktop",owned:true,online:true,host_protocol:1,
    host_attached:true,host_configured:true,host_revision:"rev",host_ready:true,all_agents_disabled:false,
    capabilities:{memory_read:true,configure_chat:true},name:"Studio",alias:"Office"};
  const bot = {id:pai,kind:"member",host_node_id:"desk",host_epoch:2,host_online:true,online:true,availability:"ready",
    chat:null,effective_chat:{engine:"codex",model:"a",thinking:"",source:"host_default"}};
  const onboarding = {stage:"complete",ever_configured:true,setup_host_node_id:"desk",configured_host_node_ids:["desk"],
    ready_host_node_ids:["desk"],first_bot_id:pai,first_session_id:null,can_create_first:false};
  return {host_schema_version:1,cursor:"opaque:Z+/=",nodes:[node],bots:[bot],onboarding};
}
function start() {
  const sync = new HostSync();
  sync.connection(true);
  const batch = sync.begin();
  batch.publish(batch.decode(fixture(),false));
  return sync;
}

it("freezes only the affected entities and drains a flood without reviving old grants",()=>{
  const s=start(), state=s.snapshot!, lease=s.lease("desk")!;
  for(let i=0;i<30;i++){
    const ticket=s.begin();
    s.event({type:"node.agent.updated",resource_id:"agent",payload:{node_id:"other"}});
    ticket.publish(ticket.decode({...fixture(),cursor:String(i)},true));
    expect(s.snapshot?.cursor).toBe(String(i));
    expect(s.snapshot?.nodes).toBe(state.nodes);
    expect(s.snapshot?.bots).toBe(state.bots);
    expect(s.confirmed?.nodes[0]).toBe(state.nodes[0]);
    expect(s.lease("desk")).toBe(lease);
  }
  const read=s.begin();
  s.event({type:"node.updated",resource_id:"desk"});
  read.publish(read.decode(fixture(),true));
  expect(s.confirmed?.nodes).toEqual([]);
  expect(s.lease("desk")).toBeUndefined();
  s.begin().publish(state);
  expect(s.lease("desk")).not.toBe(lease);
  const confirmed=s.confirmed;
  s.event({type:"transfer.signal",resource_id:"transfer"});
  expect(s.requiresFull).toBe(false);
  expect(s.confirmed).toBe(confirmed);
});

it("isolates Pai presence by host generation, login and confirmed connection",()=>{
  const sync = start(), base = sync.confirmed!, bot = base.bots[0];
  const status = () => sync.paiPresence(pai,"desk");
  expect(status()).toBe("online");
  sync.begin().publish({...base,bots:[{...bot,online:false,availability:"model_unavailable"}]});
  expect(status()).toBe("unavailable");
  const offline = {...base,bots:[{...bot,online:false,host_online:false,availability:"host_offline" as const}]};
  sync.begin().publish(offline);
  expect(status()).toBe("offline");
  expect(sync.paiPresence(pai,"other")).toBeUndefined();
  sync.connection(false);
  sync.begin().publish(base);
  expect(status()).toBe("offline");
  sync.begin().publish({...base,bots:[{...bot,host_epoch:bot.host_epoch+1}]});
  expect(status()).toBeUndefined();
  sync.reset();
  sync.begin().publish(offline);
  expect(status()).toBeUndefined();
});

it("keeps an explicit Pai online after restart loses the device default",()=>{
  const raw=fixture(), previous=decodeHosts(raw);
  const choice={engine:"claude",provider:"anthropic",model:"sonnet",thinking:"medium",speed:"standard"};
  const node={...raw.nodes[0],host_ready:false,capabilities:{chat:true},default_chat_model:{...choice,model:"custom-sonnet"},
    model_catalog:[{...choice,supports_chat:true,supports_worker:true,thinking_levels:["medium"],speed_levels:["standard","fast"]}]};
  const bot={...raw.bots[0],chat:choice,chat_model:choice,effective_chat:{...choice,source:"bot"},effective_chat_model:{...choice,inherited:false}};
  const inherited={...raw.bots[0],id:"c".repeat(32),online:false,availability:"model_unavailable",effective_chat:null};
  const lost={...raw,nodes:[node],bots:[bot,inherited],onboarding:{...raw.onboarding,ready_host_node_ids:[]}};
  for(const s of [decodeHosts(lost),decodeHosts(lost,previous,true,true)]){
    expect(s.nodes[0].host_ready).toBe(false);
    expect(s.bots[0].effective_chat_model).toMatchObject(choice);
    expect(canSubmitChat(s,pai)).toBe(true);
    expect(s.bots[1]).toMatchObject({availability:"model_unavailable",effective_chat:null});
  }
  expect(canSubmitChat(decodeHosts({...lost,nodes:[{...node,owned:false}]}),pai)).toBe(false);
  expect(()=>decodeHosts({...lost,bots:[{...bot,host_epoch:1}]},previous,true)).toThrow(InvalidHostSnapshot);
  expect(()=>decodeHosts({...lost,bots:raw.bots})).toThrow(InvalidHostSnapshot);
});

it("allows a model-only Pai projection without relaxing legacy field checks",()=>{
  const raw=fixture();
  const bot={...raw.bots[0],chat:undefined,effective_chat:undefined};
  for(const chat_model of [null,{provider:"one",model:"alpha"}]) {
    const decoded=decodeHosts({...raw,bots:[{...bot,chat_model}]});
    expect(decoded.bots[0]).toMatchObject({chat_model,chat:null,effective_chat:null});
  }
  for(const chat_model of [undefined,"legacy"])
    expect(()=>decodeHosts({...raw,bots:[{...bot,chat_model}]})).toThrow(InvalidHostSnapshot);
});

it("distinguishes no device, old Worker, newly attached host and historical removal",()=>{
  const raw=fixture();
  const onboarding={...raw.onboarding,stage:"host_required",ever_configured:false,configured_host_node_ids:[],
    ready_host_node_ids:[],setup_host_node_id:null,first_bot_id:null};
  const blank={...raw,onboarding,bots:[],nodes:[]};
  expect(decodeHosts(blank).onboarding.stage).toBe("host_required");
  const legacy={node_id:"old",device_type:"desktop",online:true,capabilities:{memory_read:true}};
  const attached={...raw.nodes[0],host_configured:false,host_ready:false};
  const state=decodeHosts({...blank,nodes:[legacy,attached,{...legacy,node_id:"browser-1",device_type:"browser"}]});
  expect(state.nodes.map(n=>n.host_attached)).toEqual([false,true,false]);
  expect(state.nodes[0].capabilities.memory_read).toBe(false);
  expect(decodeHosts({...blank,onboarding:{...onboarding,ever_configured:true}},state,true).nodes).toEqual([]);
});

it("keeps configured Server, offline and explicitly disabled independent of first creation",()=>{
  const raw=fixture();
  const first={...raw,bots:[],nodes:[{...raw.nodes[0],device_type:"server"}],
    onboarding:{...raw.onboarding,stage:"first_pai_required",first_bot_id:null,can_create_first:true}};
  expect(decodeHosts(first).onboarding.can_create_first).toBe(true);
  const offline={...first,onboarding:{...first.onboarding,ready_host_node_ids:[],can_create_first:false},
    nodes:[{...first.nodes[0],online:false,host_ready:false,all_agents_disabled:true}]};
  expect(decodeHosts(offline).nodes[0]).toMatchObject({online:false,host_configured:true,all_agents_disabled:true});
  const sync=start();
  const batch=sync.begin();
  batch.publish(batch.decode({...raw,nodes:[{...offline.nodes[0],online:true}],
    bots:[{...raw.bots[0],online:false,availability:"agent_unavailable",effective_chat:null}],
    onboarding:{...raw.onboarding,ready_host_node_ids:[]}},true));
  expect(sync.deviceDisplay?.nodes[0].capabilities.memory_read).toBe(true);
});

it("reads only known extension grants and strips provider data, probes and write capabilities on cloud",()=>{
  const raw=fixture();
  const state=decodeHosts({...raw,nodes:[{...raw.nodes[0],device_type:"cloud",agent_probes:[{secret:"private"}],
    agents:[{id:"d".repeat(32),engine:"managed",model:"private",account_id:"private",name:"Preset",enabled:true,ready:true}]}],
    bots:[{...raw.bots[0],memory:"private",memory_change:"private",effective_chat:null}],
    onboarding:{...raw.onboarding,extensions:{new_feature:true,host_acquisition:1,node_detail:true}}});
  expect(JSON.stringify(state)).not.toContain("private");
  expect(state.nodes[0].capabilities.configure_chat).toBe(false);
  expect(state.nodes[0].agents[0].name).toBe("Preset");
  expect(state.onboarding.extensions).toEqual({host_acquisition:false,node_detail:true,
    operations_panels:false,account_extensions:false,"node.list.banner":false});
});

it("only advances a matching baseline and rejects malformed or stale whole batches",()=>{
  const raw=fixture(), state=decodeHosts(raw), delta={host_schema_version:1,cursor:"A"};
  expect(decodeHosts(delta,state,true).nodes).toBe(state.nodes);
  expect(decodeHosts(delta,state,true).cursor).toBe("A");
  expect(()=>decodeHosts(delta,state,true,true)).toThrow(InvalidHostSnapshot);
  for(const change of [{cursor:""},{host_schema_version:undefined},{host_schema_version:2},{resync_required:true},
    {nodes:undefined},{bots:undefined},{onboarding:undefined},{nodes:[...raw.nodes,...raw.nodes]},
    {bots:[...raw.bots,...raw.bots]},{bots:[{...raw.bots[0],host_epoch:1}]},
    {nodes:[{...raw.nodes[0],host_bot_ids:[]}]},{nodes:[{...raw.nodes[0],host_bot_ids:[pai,"a".repeat(32)]}]},
    {onboarding:{...raw.onboarding,stage:"first_pai_required",first_bot_id:null}},
    {nodes:[{...raw.nodes[0],host_protocol:0}]},{bots:[{...raw.bots[0],host_node_id:"gone"}]},
    {bots:[{...raw.bots[0],availability:"unknown"}]},{bots:[{...raw.bots[0],host_epoch:1.1}]}])
    expect(()=>decodeHosts({...raw,...change},state,true)).toThrow(InvalidHostSnapshot);
  const moved={...raw,bots:[{...raw.bots[0],host_node_id:"server"}],nodes:[{...raw.nodes[0],node_id:"server"}],
    onboarding:{...raw.onboarding,configured_host_node_ids:["server"],ready_host_node_ids:["server"],setup_host_node_id:"server"}};
  expect(()=>decodeHosts(moved,state,true)).toThrow(InvalidHostSnapshot);
  moved.bots[0].host_epoch++;
  expect(decodeHosts(moved,state,true).bots[0].host_node_id).toBe("server");
});

it("requires ready and a later complete read, revokes before processing changes, and rejects late results",()=>{
  const s=start(), pending=s.begin();
  s.connection(false);
  expect(s.confirmed).toBeUndefined();
  s.connection(true);
  expect(s.lease("desk")).toBeUndefined();
  expect(()=>pending.publish(decodeHosts(fixture()))).toThrow();
  const next=s.begin();
  expect(next.domains).toEqual(["onboarding","nodes","bots"]);
  next.publish(next.decode(fixture(),true));
  s.event({type:"bot.updated",resource_id:pai});
  expect(s.confirmed?.bots).toEqual([]);
  expect(s.lease("desk")).toBeDefined();
  s.event({type:"node.agent.updated",resource_id:"agent"});
  expect(s.confirmed).toBeUndefined();
  const latest=s.begin(), raw=fixture();
  raw.nodes[0].capabilities.memory_read=false;
  latest.publish(latest.decode(raw,true));
  expect(s.deviceDisplay?.nodes[0].capabilities.memory_read).toBe(false);
  s.event({type:"future.unknown",resource_id:"node"});
  expect(s.requiresFull).toBe(true);
  expect(s.confirmed).toBeUndefined();
});

afterEach(()=>vi.unstubAllGlobals());
it("resyncs partial, missing version and expired deltas without publishing their cursors",async()=>{
  const auth=JSON.stringify({token:"fixture",email:"test@example.test",expiresAt:Date.now()+900_000});
  vi.stubGlobal("sessionStorage",{getItem:(k:string)=>k==="skiff.auth.session"?auth:null});
  const deltas=[{cursor:"bad",host_schema_version:1,nodes:[]},{cursor:"bad"},{resync_required:true}];
  let full=0;
  const params:URLSearchParams[]=[];
  vi.stubGlobal("fetch",async (url:string)=>{
    if(url==="/api/me")return Response.json({user_id:"test",subject:"owner"});
    if(url==="/api/v1/bot-avatars")return Response.json([]);
    if(url.startsWith("/api/v1/workspace/delta?")){
      params.push(new URL(url,"https://example.test").searchParams);
      return Response.json(deltas.shift());
    }
    if(url.startsWith("/api/v1/workspace?")) { full++; return Response.json(fixture()); }
    throw Error(url);
  });
  const api=createRemoteApi("");
  expect((await api.load()).bots[0]?.host_node_id).toBe(fixture().bots[0]?.host_node_id);
  for(let i=0;i<3;i++)await api.sync!({domains:["nodes"]});
  expect(full).toBe(4);
  expect(params.map(p=>p.get("since"))).toEqual(Array(3).fill("opaque:Z+/="));
  expect(params[0].get("domains")?.split(",").sort()).toEqual(["bots","nodes","onboarding"]);
  expect(api.hosts?.snapshot?.nodes[0].name).toBe("Office");
});

it("requires a new connection and snapshot after a hidden window, freeze, sign-out or network loss",()=>{
  vi.stubGlobal("window",new EventTarget());
  vi.stubGlobal("document",Object.assign(new EventTarget(),{hidden:true}));
  for (const name of ["visibilitychange","freeze","pagehide","skiff:auth-cleared","skiff:auth-restored","offline","abort"]) {
    const sync=start(), stream=new AbortController();
    sync.watchLifecycle(stream.signal);
    expect(sync.lease("desk")).toBeDefined();
    if(name==="abort") stream.abort();
    else (["visibilitychange","freeze"].includes(name) ? document : window).dispatchEvent(new Event(name));
    expect(sync.lease("desk")).toBeUndefined();
    const logout=name.startsWith("skiff:auth-");
    expect(!!sync.snapshot).toBe(!logout);
    const batch=sync.begin();
    batch.publish(batch.decode(fixture(),!logout));
    expect(sync.lease("desk")).toBeUndefined();
    stream.abort();
  }
});

it("keeps catalog suggestions separate from effective labels and reads legacy effort aliases",()=>{
  const raw=fixture();
  const key={engine:"codex",provider:"channel-7",model:"gpt-6.3-sol"};
  const option={...key,provider_label:"旧名",model_label:"Sol",thinking:"medium",speed:"default",
    thinking_levels:["medium","high"],speed_levels:["default","fast"],supports_chat:true,supports_worker:true};
  const labels={provider_label:"飞天橙子",model_label:"GPT-6.3 Sol"};
  for(const field of ["thinking","reasoning","reasoning_effort"]){
    const resolved={...key,...labels,[field]:"high",speed:"priority",inherited:false};
    for(const speed_levels of [option.speed_levels,["priority"]]){
      const catalog={...option,speed_levels};
      const state=decodeHosts({...raw,nodes:[{...raw.nodes[0],model_catalog:[catalog],effective_worker_model:resolved}],
        bots:[{...raw.bots[0],chat_model:resolved,effective_chat_model:resolved}]});
      expect(state.nodes[0].model_catalog).toEqual([{...option,speed:"standard",speed_levels:["standard","fast"]}]);
      for(const value of [state.nodes[0].effective_worker_model,state.bots[0].effective_chat_model])
        expect(value).toMatchObject({...labels,thinking:"high",speed:"fast"});
      expect(state.bots[0].chat_model).toEqual({...key,thinking:"high",speed:"fast"});
    }
  }
});

it("allows registration only with an explicit physical grant",()=>{
  const raw=fixture();
  for(const [device_type,grant,expected] of [["desktop",undefined,false],["desktop",1,false],["server",true,true],["cloud",true,false]] as const){
    const state=decodeHosts({...raw,nodes:[{...raw.nodes[0],device_type,capabilities:{register_models:grant}}],
      bots:[{...raw.bots[0],effective_chat:null}]});
    expect(state.nodes[0].capabilities.register_models).toBe(expected);
  }
});
