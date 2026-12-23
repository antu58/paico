import {beforeEach,expect,it,vi} from "vitest";
import vectors from "../../../../packages/protocol/testdata/host-v1/http.json";
import errors from "../../../../packages/protocol/testdata/host-v1/errors.json";
import {hostCommands,choices,validHostChoice,validName} from "./hostCommands";
import {decodeHosts} from "./hostSnapshot";

const fetcher=vi.hoisted(()=>vi.fn());
vi.mock("./auth",()=>({authorizedFetch:fetcher,authGeneration:()=>1}));
const signal=new AbortController().signal;
const reply=({body,status}:{body:unknown;status:number})=>fetcher.mockResolvedValueOnce(Response.json(body,{status}));
beforeEach(()=>{fetcher.mockReset();});

it("uses the same two fields for a first creation and only confirms ambiguous results",async()=>{
  const command=hostCommands("",()=>decodeHosts(vectors.first.body));
  for(const response of [vectors.create_first,vectors.replay_first,errors.find(e=>e.body.code==="FIRST_PAI_EXISTS")!,{status:503,body:{}}]){
    reply(response);
    expect(await command.first(" 小禾 ","desk-1",signal)).toBe("confirm");
    const [url,init,retry]=fetcher.mock.lastCall!;
    expect(url).toBe(vectors.create_first.path);
    expect(JSON.parse(init.body)).toEqual(vectors.create_first.request);
    expect(retry).toBe(false);
  }
  expect(await command.first("name","other",signal)).toBe("rejected");
  expect(fetcher).toHaveBeenCalledTimes(4);
  expect(validName("😀".repeat(60))).toBe(true);
  for(const input of [" ","x\ny","a".repeat(61)])expect(validName(input)).toBe(false);
});

it("unlocks only explicit validation and host rejections, never a timeout",async()=>{
  const command=hostCommands("",()=>decodeHosts(vectors.first.body));
  reply({status:409,body:{code:"HOST_AGENT_UNAVAILABLE"}});
  expect(await command.first("小禾","desk-1",signal)).toBe("agent_unavailable");
  reply({status:503,body:{code:"HOST_AGENT_UNAVAILABLE"}});
  expect(await command.first("小禾","desk-1",signal)).toBe("confirm");
  for(const code of ["HOST_NOT_FOUND","HOST_UNSUPPORTED","PAI_HOST_OFFLINE","HOST_AGENT_UNAVAILABLE","INVALID_INPUT","HOST_TIMEOUT"]) {
    reply(errors.find(e=>e.body.code===code)!);
    expect(await command.first("小禾","desk-1",signal)).toBe(code==="HOST_TIMEOUT"?"confirm":code==="HOST_AGENT_UNAVAILABLE"?"agent_unavailable":"rejected");
  }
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

it("requires a known effort only for an explicitly selected adjustable model",()=>{
  const engines=choices(decodeHosts(vectors.complete.body).nodes[0]);
  const choice=vectors.choose_chat.request.chat;
  expect(validHostChoice(engines,{...choice,model:"",thinking:""})).toBe(true);
  expect(validHostChoice(engines,{...choice,thinking:""})).toBe(false);
  engines[0].models[0].supported_thinking_levels=["future"];
  expect(validHostChoice(engines,{...choice,thinking:"future"})).toBe(false);
  engines[0].models[0].supported_thinking_levels=[];
  expect(validHostChoice(engines,{...choice,thinking:""})).toBe(true);
  expect(validHostChoice(engines,choice)).toBe(false);
});

it("reads the winning Pai's existing sessions without creating a replacement",async()=>{
  const command=hostCommands("",()=>decodeHosts(vectors.complete.body));
  reply(vectors.sessions);
  expect(await command.sessions(vectors.bot.body.id,signal)).toEqual([vectors.create_first.body.session_id]);
  expect(fetcher.mock.lastCall![0]).toBe(vectors.sessions.path);
  expect(fetcher.mock.lastCall![1].method).toBe("GET");
});

it("rejects a worker-only probe even if a detailed host still advertises readiness",async()=>{
  const state=decodeHosts(vectors.first.body);
  const node=decodeHosts(vectors.complete.body).nodes[0];
  state.nodes=[node];
  const command=hostCommands("",()=>state);
  node.agent_probes[0].supports_chat=false;
  expect(await command.first("小禾",node.node_id,signal)).toBe("rejected");
  expect(fetcher).not.toHaveBeenCalled();
  node.agent_probes[0].supports_chat=true;
  node.capabilities.configure_chat=false;
  reply(vectors.create_first);
  expect(await command.first("小禾",node.node_id,signal)).toBe("confirm");
  expect(fetcher).toHaveBeenCalledOnce();
});

it("includes a chosen avatar in first and later creation only when provided",async()=>{
  const first=hostCommands("",()=>decodeHosts(vectors.first.body));
  const later=hostCommands("",()=>decodeHosts(vectors.complete.body));
  const avatar="mascot:design";
  reply(vectors.create_first);
  await first.first("小禾","desk-1",signal,avatar);
  expect(JSON.parse(fetcher.mock.lastCall![1].body)).toEqual({...vectors.create_first.request,avatar});
  for(const selected of [undefined, avatar]){
    reply(vectors.create_pai);
    await later.create("小雨","desk-1",signal,selected);
    const expected=vectors.create_pai.request;
    expect(JSON.parse(fetcher.mock.lastCall![1].body)).toEqual(selected ? {...expected,avatar} : expected);
  }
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
    reply({status:200,body:{node_id:node.node_id,[field]:{...value,speed:"",thinking:""}}});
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
