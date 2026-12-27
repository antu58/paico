import {beforeEach,expect,it,vi} from "vitest";
import vectors from "../../../../packages/protocol/testdata/host-v1/http.json";
import {hostCommands,choices,validHostChoice,validName} from "./hostCommands";
import {decodeHosts} from "./hostSnapshot";

const fetcher=vi.hoisted(()=>vi.fn());
vi.mock("./auth",()=>({authorizedFetch:fetcher,authGeneration:()=>1}));
const signal=new AbortController().signal;
const reply=({body,status}:{body:unknown;status:number})=>fetcher.mockResolvedValueOnce(Response.json(body,{status}));
beforeEach(()=>{fetcher.mockReset();});

const input={name:"小禾",purpose:"整理资料",host_node_id:"desk-1",idempotency_key:"one"};

it("uses a single idempotent endpoint and requires a setup receipt for first and subsequent Pai",async()=>{
  const state=decodeHosts(vectors.complete.body);
  const command=hostCommands("",()=>state);
  for(const avatar of ["mascot:design",undefined]){
    if(!avatar){state.bots=[];state.onboarding=decodeHosts(vectors.first.body).onboarding;}
    reply({status:201,body:{...vectors.bot.body,setup_status:"initializing"}});
    expect(await command.create({...input,avatar},signal)).toEqual({id:vectors.bot.body.id,status:"initializing"});
    const [url,init,replay]=fetcher.mock.lastCall!;
    expect(url).toBe("/api/v1/bots");
    expect(JSON.parse(init.body)).toStrictEqual(avatar ? {...input,avatar} : input);
    expect(replay).toBe(false);
  }
  reply(vectors.create_pai);
  await expect(command.create(input,signal)).rejects.toThrow();
  expect(validName("😀".repeat(60))).toBe(true);
  for(const name of [" ","x\ny","a".repeat(61)])expect(validName(name)).toBe(false);
});

it("only retries failed setup on the original Pai and never posts a second creation",async()=>{
  const state=decodeHosts(vectors.complete.body);
  const command=hostCommands("",()=>state),bot=state.bots[0];
  await expect(command.retrySetup(bot.id,signal)).rejects.toThrow();
  bot.setup_status="failed";
  reply({status:202,body:{}});
  await command.retrySetup(bot.id,signal);
  expect(fetcher.mock.lastCall!.slice(0,2)).toEqual(["/api/v1/bots/"+bot.id+"/retry-setup",expect.objectContaining({method:"POST",body:undefined})]);
  state.nodes[0].ready_for_bots=false;
  await expect(command.retrySetup(bot.id,signal)).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledOnce();
});

it("checks current permission, epoch, revision and supported models before writing",async()=>{
  const state=decodeHosts(vectors.complete.body);
  const command=hostCommands("",()=>state);
  const id=state.bots[0].id;
  const choice=vectors.choose_chat.request.chat;
  for(const sample of [vectors.choose_chat,vectors.follow]){
    reply(sample);
    await command.choose(id,1,"r1",sample.request.chat,signal);
    const [url,init,retry]=fetcher.mock.lastCall!;
    expect(url).toBe(sample.path);
    expect(JSON.parse(init.body)).toEqual(sample.request);
    expect(init.headers).toMatchObject(sample.headers);
    expect(retry).toBe(false);
  }
  await expect(command.choose(id,2,"r1",choice,signal)).rejects.toThrow();
  await expect(command.choose(id,1,"r2",choice,signal)).rejects.toThrow();
  for(const bad of [{thinking:""},{model:"other"},{thinking:"invalid"},{engine:"missing"}])
    await expect(command.choose(id,1,"r1",{...choice,...bad},signal)).rejects.toThrow();
  const host=state.nodes[0];
  for(const field of ["found","runnable","managed","supports_chat"] as const) {
    host.agent_probes[0][field]=false;
    expect(choices(host)).toEqual([]);
    host.agent_probes[0][field]=true;
  }
  host.capabilities.configure_chat=false;
  await expect(command.choose(id,1,"r1",null,signal)).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("requires a declared effort only for an explicitly selected adjustable model",()=>{
  const engines=choices(decodeHosts(vectors.complete.body).nodes[0]);
  const choice=vectors.choose_chat.request.chat;
  expect(validHostChoice(engines,{...choice,model:"",thinking:""})).toBe(true);
  expect(validHostChoice(engines,{...choice,thinking:""})).toBe(false);
  engines[0].models[0].supported_thinking_levels=["future"];
  expect(validHostChoice(engines,{...choice,thinking:"future"})).toBe(true);
  expect(validHostChoice(engines,{...choice,thinking:"high"})).toBe(false);
  engines[0].models[0].supported_thinking_levels=["--future"];
  expect(validHostChoice(engines,{...choice,thinking:"--future"})).toBe(false);
  engines[0].models[0].supported_thinking_levels=[];
  expect(validHostChoice(engines,{...choice,thinking:""})).toBe(true);
  expect(validHostChoice(engines,choice)).toBe(false);
});

it("respects explicit false, denies missing permissions, and requires no ordinary agent on cloud",async()=>{
  const state=decodeHosts(vectors.complete.body);
  const command=hostCommands("",()=>state);
  const node=state.nodes[0];
  for(const patch of [{owned:false},{capabilities:{...node.capabilities,chat:false}},{ready_for_bots:false},{has_configured_agent:false},{agent_probes:[]},{online:false}]){
    state.nodes=[{...node,...patch}];
    await expect(command.create(input,signal)).rejects.toThrow();
  }
  state.nodes=[{...node,is_cloud_pc:true,has_configured_agent:false,agents:[],agent_probes:[]}];
  await expect(command.create({...input,purpose:" "},signal)).rejects.toThrow();
  expect(fetcher).not.toHaveBeenCalled();
  reply({status:200,body:{...vectors.bot.body,setup_status:"ready"}});
  expect((await command.create(input,signal)).status).toBe("ready");
});

it("writes just one device default, verifies the receipt and refuses stale or unsupported writes",async()=>{
  const sample=vectors.complete.body;
  const value={provider:"one",engine:"codex",model:"beta"};
  const option={...value,provider_label:"One",model_label:"Beta",thinking_levels:[],speed_levels:[],
    supports_chat:true,supports_worker:true};
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[option]}]});
  const node=state.nodes[0], command=hostCommands("",()=>state);
  for(const target of ["chat","worker"] as const) {
    const field="default_"+target+"_model";
    reply({status:200,body:{node_id:node.node_id,[field]:{...value,speed:"standard",thinking:"off"}}});
    await command.deviceModel(node,target,value,signal);
    const [url,init,replay]=fetcher.mock.lastCall!;
    expect(url).toBe("/api/v1/nodes/"+node.node_id);
    expect(JSON.parse(init.body)).toEqual({[field]:value});
    expect(replay).toBe(false);
  }
  await expect(command.deviceModel({...node,host_revision:"old"},"chat",value,signal)).rejects.toThrow();
  await expect(command.deviceModel(node,"worker",{...value,speed:"fast"},signal)).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledTimes(2);
  reply({status:200,body:{node_id:node.node_id}});
  await expect(command.deviceModel(node,"chat",value,signal)).rejects.toThrow();
});

it("patches only the selected Pai model, fences stale hosts and restores inheritance even with no options",async()=>{
  const sample=vectors.complete.body;
  const model={provider:"one",engine:"codex",model:"alpha",thinking:"high",speed:"fast"};
  const option={...model,provider_label:"One",model_label:"Alpha",thinking_levels:["high"],speed_levels:["fast"],
    supports_chat:true,supports_worker:false};
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[option]}],
    bots:[{...sample.bots[0],chat_model:"legacy"}]});
  const command=hostCommands("",()=>state);
  const bot=state.bots[0], node=state.nodes[0];
  expect(bot.chat_model).toBeUndefined();
  const write=(value:typeof model|null)=>command.chooseModel(bot,"r1",value,signal);
  for(const bad of [{engine:"pi-agent"},{provider:"other"},{speed:"slow"},{thinking:""}])
    await expect(write({...model,...bad})).rejects.toThrow();
  await expect(command.chooseModel({...bot,host_epoch:3},"r1",null,signal)).rejects.toThrow();
  await expect(command.chooseModel(bot,"r2",null,signal)).rejects.toThrow();
  for(const permission of ["chat","configure_chat"] as const) {
    node.capabilities[permission]=false;
    await expect(write(null)).rejects.toThrow();
    node.capabilities[permission]=true;
  }
  expect(fetcher).not.toHaveBeenCalled();
  for(const value of [model,null]){
    if(!value)node.model_catalog=[];
    reply({status:200,body:{...bot,chat_model:value}});
    await write(value);
    const [url,init,retry]=fetcher.mock.lastCall!;
    expect(url).toBe(vectors.bot.path);
    expect(init.method).toBe("PATCH");
    expect(init.headers).toMatchObject({"X-Pai-Host-Epoch":"1","X-Pai-Host-Revision":"r1"});
    expect(JSON.parse(init.body)).toEqual({chat_model:value});
    expect(retry).toBe(false);
  }
  for(const chat_model of [undefined,model]){
    reply({status:200,body:{...bot,chat_model}});
    await expect(write(null)).rejects.toThrow();
  }
  for(const status of [409,412]){
    reply({status,body:{}});
    await expect(write(null)).rejects.toMatchObject({status});
  }
});

it("dismisses once without a device lease and requires an explicit negative receipt",async()=>{
  const command=hostCommands("",()=>undefined);
  reply({status:200,body:{show_onboarding_guide:false}});
  await command.dismissGuide(signal);
  expect(fetcher).toHaveBeenCalledExactlyOnceWith("/api/v1/workspace/onboarding",
    expect.objectContaining({method:"PATCH",body:'{"dismissed":true}'}),false);
  reply({status:200,body:{}});
  await expect(command.dismissGuide(signal)).rejects.toThrow();
});

const channel={engine:"codex",provider:"channel-7",model:"gpt-6.3-sol"};
const levels={thinking:"high",speed:"fast"};
const registration={...channel,...levels,provider_name:"飞天橙子"};
const receipt={...channel,...levels,custom_provider:true,provider_label:"飞天橙子",model_label:"GPT-6.3 Sol",thinking_levels:["medium","high"],
  speed_levels:["default","fast"],supports_chat:true,supports_worker:true};
function modelState() {
  const sample=vectors.complete.body;
  return decodeHosts({...sample,nodes:[{...sample.nodes[0],capabilities:{...sample.nodes[0].capabilities,register_models:true},model_catalog:[receipt]}]});
}

it("registers and renames by exact source, never writes defaults or forwards unrelated metadata",async()=>{
  const state=modelState(),node=state.nodes[0],command=hostCommands("",()=>state);
  const input={...registration,custom_provider:true,provider_label:"untrusted",extra:"ignored",supports_chat:false,speed_levels:["fast"]};
  reply({status:200,body:receipt});
  expect(await command.registerModel(node,input,signal)).toEqual({...receipt,speed_levels:["standard","fast"]});
  const [path,init,replay]=fetcher.mock.lastCall!;
  expect(path).toBe("/api/v1/nodes/"+node.node_id+"/models");
  expect(init.method).toBe("PUT");
  expect(JSON.parse(init.body)).toStrictEqual(registration);
  expect(replay).toBe(false);
  const added={...channel,provider:"channel-8",provider_name:"New"};
  reply({status:200,body:{...receipt,provider:added.provider,provider_label:"New"}});
  await command.registerModel(node,added,signal);
  expect(JSON.parse(fetcher.mock.lastCall![1].body)).toStrictEqual(added);
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("blocks invalid names, capabilities and stale registration requests before sending",async()=>{
  const state=modelState(),node=state.nodes[0],command=hostCommands("",()=>state);
  const write=(patch:Partial<typeof registration>)=>command.registerModel(node,{...registration,...patch},signal);
  for(const provider_name of [" ","a\nb","a\u2028b","x".repeat(61)])await expect(write({provider_name})).rejects.toThrow();
  for(const bad of [{provider:"source/key"},{provider:"https://example.test"},{model:"../model"},
    {engine:"other"},{thinking:"low"},{speed:"priority"},{provider:"channel-8"}])
    await expect(write(bad)).rejects.toThrow();
  for(const patch of [{online:false},{owned:false},{device_type:"cloud"},{model_catalog:null},
    {capabilities:{...node.capabilities,register_models:false}},{agents:[]}]){
    state.nodes=[{...node,...patch}];
    await expect(command.registerModel(state.nodes[0],{...channel,provider_name:"New",model:"other"},signal)).rejects.toThrow();
  }
  state.nodes=[{...node,host_revision:"r2"}];
  await expect(write({})).rejects.toThrow();
  expect(fetcher).not.toHaveBeenCalled();
});

it("rejects missing model IDs before a manual registration can reach the device",async()=>{
  const state=modelState(),command=hostCommands("",()=>state);
  const input={...channel,provider_name:"New"};
  for(const model of [null,undefined]) {
    await expect(command.registerModel(state.nodes[0],Object.assign({},input,{model}),signal)).rejects.toMatchObject({code:"INVALID_INPUT"});
  }
  expect(fetcher).not.toHaveBeenCalled();
});

it("accepts only neutral defaults on Pai receipts without selectable levels",async()=>{
  const state=modelState(),node=state.nodes[0],bot=state.bots[0],command=hostCommands("",()=>state);
  node.model_catalog=[{...receipt,thinking_levels:[],speed_levels:[],thinking:"off",speed:"standard"}];
  const decorated={...channel,reasoning_effort:"high",provider_label:"ignored"};
  const choose=()=>command.chooseModel(bot,"r1",decorated,signal);
  reply({status:200,body:{...bot,chat_model:{...channel,thinking:"off",speed:"standard"}}});
  await choose();
  expect(JSON.parse(fetcher.mock.lastCall![1].body)).toStrictEqual({chat_model:channel});
  reply({status:200,body:{...bot,chat_model:{...channel,speed:"fast"}}});
  await expect(choose()).rejects.toThrow();
});

it("rejects missing grants and prevents a hand-entered model from bypassing a built-in channel",async()=>{
  const state=modelState(),node=state.nodes[0],command=hostCommands("",()=>state);
  const register=()=>command.registerModel(node,registration,signal);
  for(const key of ["register_models","configure_agents"] as const) {
    for(const grant of [undefined,false]) {
      Object.assign(node.capabilities,{[key]:grant});
      await expect(register()).rejects.toThrow();
    }
    node.capabilities[key]=true;
  }
  for(const custom_provider of [false,undefined]) {
    node.model_catalog=[{...receipt,custom_provider}];
    await expect(register()).rejects.toThrow();
    await expect(command.registerModel(node,{...channel,provider_name:"New",model:"other"},signal)).rejects.toThrow();
  }
  expect(fetcher).not.toHaveBeenCalled();
  node.model_catalog=[receipt,{...receipt,engine:"pi-agent",custom_provider:false}];
  const added={...channel,provider_name:"New",model:"other"};
  reply({status:200,body:{...receipt,model:"other",provider_label:"New"}});
  await command.registerModel(node,added,signal);
  expect(JSON.parse(fetcher.mock.lastCall![1].body)).toStrictEqual(added);
});

it("requires the registered identity, name and levels in a successful receipt and ignores raw failures",async()=>{
  const state=modelState(),node=state.nodes[0],command=hostCommands("",()=>state);
  const register=()=>command.registerModel(node,registration,signal);
  for(const patch of [{custom_provider:false},{custom_provider:undefined},{provider:"CHANNEL-7"},{engine:"pi-agent"},{model:"other"},{provider_label:"old"},
    {speed:"default"},{thinking:"medium"},{speed_levels:["default"]},{supports_chat:undefined}]){
    reply({status:200,body:{...receipt,...patch}});
    await expect(register()).rejects.toThrow();
  }
  for(const [status,code] of [[400,"INVALID_INPUT"],[403,"HOST_FORBIDDEN"],[404,"HOST_NOT_FOUND"],
    [409,"HOST_MODEL_UNAVAILABLE"],[409,"HOST_MODEL_UNSUPPORTED"],[409,"HOST_MANAGED"],[409,"PAI_HOST_OFFLINE"]] as const){
    reply({status,body:{code,message:"private failure"}});
    await expect(register()).rejects.toMatchObject({status,code,message:expect.not.stringContaining("private failure")});
  }
  for(const status of [400,403,404,409,412,500]){
    reply({status,body:{code:"private failure",message:"private failure"}});
    await expect(register()).rejects.toMatchObject({status,message:expect.not.stringContaining("private failure")});
  }
});

it("sends only current managed choices, keeps host headers and refuses a substituted receipt",async()=>{
  const state=modelState(),node=state.nodes[0],bot=state.bots[0],command=hostCommands("",()=>state);
  node.device_type="cloud";
  node.managed_models=true;
  node.model_catalog=[{...receipt,engine:undefined}];
  state.onboarding.extensions.node_detail=true;
  const input={provider:channel.provider,model:channel.model,...levels};
  const decorated={...input,custom_provider:true,provider_label:"ignored",inherited:true};
  const choose=()=>command.chooseModel(bot,"r1",decorated,signal);
  reply({status:200,body:{...bot,chat_model:input}});
  await choose();
  const [,init]=fetcher.mock.lastCall!;
  expect(init.headers).toMatchObject({"X-Pai-Host-Epoch":"1","X-Pai-Host-Revision":"r1"});
  expect(JSON.parse(init.body)).toStrictEqual({chat_model:input});
  reply({status:200,body:{...bot,chat_model:{...input,provider:"other"},effective_chat_model:input}});
  await expect(choose()).rejects.toThrow();
  await expect(command.chooseModel(bot,"r1",{...input,engine:""},signal)).rejects.toThrow();
  node.managed_models=false;
  await expect(choose()).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("does not confirm an in-flight registration after revocation",async()=>{
  const state=modelState(),node=state.nodes[0],command=hostCommands("",()=>state);
  reply({status:200,body:receipt});
  const result=command.registerModel(node,registration,signal);
  state.nodes=[{...node,capabilities:{...node.capabilities,register_models:false}}];
  await expect(result).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledOnce();
});
