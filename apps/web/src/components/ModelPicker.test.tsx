// @vitest-environment jsdom
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {beforeEach,afterEach,expect,it,vi} from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import {decodeHosts,type ModelOption} from "../api/hostSnapshot";
import {RefreshHostContext} from "./HostRoute";
import {api} from "../api";
import {DeviceModels,HostModels,ModelWriters} from "./ModelPicker";
import {modelBrand} from "./ServiceMark";
import {levelLabel} from "../api/agentModels";

vi.mock("../api",()=>({api:{hostCommands:{chooseModel:vi.fn(),registerModel:vi.fn()}}}));
it("localizes every model level, including future unknowns",()=>{
  const keys="off minimal low medium high xhigh max none auto priority fast normal standard default flex batch turbo unknown".split(" ");
  expect(keys.map(k=>levelLabel(k,"zh"))).toEqual("关闭 极低 低 中 高 极高 最大 无 自动 快速 快速 标准 标准 标准 弹性 批量 极速 unknown".split(" "));
  expect(keys.map(k=>levelLabel(k,"en")).join(",")).toBe("Off,Minimal,Low,Medium,High,Extra High,Max,None,Auto,Fast,Fast,Standard,Standard,Standard,Flex,Batch,Turbo,unknown");
});
const base={provider:"one",engine:"codex",model:"a"};
const option:ModelOption={...base,provider_label:"Example",model_label:"A",thinking_levels:["high","low"],speed_levels:["standard","fast"],
  supports_chat:true,supports_worker:true};
const options=[option,{...option,engine:"pi-agent",thinking_levels:[]},
  {...option,model:"b",model_label:"B",speed_levels:[],supports_worker:false},
  {...option,model:"c",model_label:"C",thinking_levels:[],speed_levels:[],supports_chat:false}];
const props={device_type:"desktop",lang:"en" as const,scope:"first",online:true,model_catalog:options,
  default_chat_model:{...base,thinking:"high",speed:"fast"},default_worker_model:{...base,model:"c"}};
let root:Root;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(()=>{act(()=>root.unmount());document.body.replaceChildren();vi.unstubAllGlobals();vi.restoreAllMocks();});
const toggle=()=>document.querySelector<HTMLButtonElement>('dialog [role="switch"]')!;
const rows=()=>document.querySelectorAll<HTMLButtonElement>(".model-row");
const fields=()=>document.querySelectorAll<HTMLSelectElement>("dialog select");
const save=()=>document.querySelector<HTMLButtonElement>("dialog .primary")!;
const click=async(el:HTMLElement)=>act(async()=>el.click());
function pick(i:number,index:number) {
  const field=fields()[i];
  act(()=>{field.selectedIndex=index;field.dispatchEvent(new Event("change",{bubbles:true}));});
}

it.each([
  ["openai", "codex", "gpt-6.3-astra", "chatgpt"],
  ["openai-codex", undefined, "gpt-5.6-luna", "chatgpt"],
  ["github-copilot", "pi-agent", "gpt-4o", "chatgpt"],
  ["google", "agy", "gpt-5.4", "chatgpt"],
  ["google", "agy", "claude-opus-5-5", "claude"],
  ["anthropic", "claude", "sonnet", "claude"],
  ["openrouter", undefined, "anthropic/claude-fable-5", "claude"],
  ["google", "agy", "gemini-4-neon", "gemini"],
  ["google", undefined, "gemini-3-pro", "gemini"],
  ["alibaba", "qwen", "qwen3-coder", "qwen"],
  ["moonshot", "kimi", "kimi-k2.5", "kimi"],
  ["deepseek", "opencode", "deepseek-chat", "deepseek"],
  ["xai", undefined, "grok-4", "grok"],
  ["minimax", undefined, "MiniMax-M2.5", "minimax"],
  ["openai", "codex", "local-gpt-4o", undefined],
  ["openai", "codex", "gpt-custom", undefined],
  ["openai-compatible", "pi-agent", "gpt-4o", undefined],
  ["custom", "codex", "gpt-6.3-astra", undefined],
  ["openrouter", undefined, "custom/gpt-4o", undefined],
  ["google", "agy", "auto", undefined],
] as const)("brands %s via %s by model ID %s, ignoring display labels",(provider,engine,model,mark)=>{
  const value={provider,engine,model};
  act(()=>root.render(<DeviceModels {...props} device_type={engine?"desktop":"cloud"} managed_models={!engine} default_chat_model={value} default_worker_model={value}
    model_catalog={[{...option,...value,agent:engine ?? "pi-agent",provider_label:"OpenAI",model_label:"GPT-4o"}]}/>));
  for(const row of rows()) {
    expect(row.querySelector(".model-name")?.textContent).toBe("GPT-4o");
    expect(modelBrand(value)).toBe(mark);
    expect(row.querySelectorAll(".service-mark")).toHaveLength(1);
  }
});

it("follows the effective Pai model and blocks when the saved model leaves the catalog",()=>{
  const sample=http.complete.body;
  const saved={provider:"openai",engine:"codex",model:"gpt-4o"};
  const fallback={provider:"google",engine:"agy",model:"gemini-4-neon"};
  const draw=(effective_chat_model?:unknown)=>{
    const state=decodeHosts({...sample,
      nodes:[{...sample.nodes[0],default_chat_model:fallback,model_catalog:[{...option,...fallback}]}],
      bots:[{...sample.bots[0],chat_model:saved,effective_chat_model}]});
    act(()=>root.render(<HostModels node={state.nodes[0]} bot={state.bots[0]} lang="zh"/>));
  };
  draw({...fallback,model:"claude-sonnet-4-6",inherited:true,inherited_from:"device"});
  expect(rows()[0].querySelector(".model-source")).toBeNull();
  expect(rows()[0].textContent).toContain('claude-sonnet-4-6');
  draw();
  expect(rows()[0].querySelector(".model-source")).toBeNull();
  expect(rows()[0].textContent).toContain('gpt-4o');
  expect(rows()[0].textContent).toContain('不可用');
});

it("shows a bolt only for supported fast mode in both device defaults",()=>{
  const speeds=["priority","standard","normal","default","turbo","flex","batch","unknown","fast"];
  for(const speed of [...speeds,undefined]){
    const value={...base,speed};
    act(()=>root.render(<DeviceModels {...props} model_catalog={[{...option,speed_levels:speeds}]}
      default_chat_model={value} default_worker_model={value}/>));
    expect(document.querySelectorAll(".model-fast")).toHaveLength(speed==="fast"?2:0);
  }
});

it.each([["google","agy"],["anthropic","claude"]])("keeps %s models without speed controls unchanged",async(provider,engine)=>{
  const model={...option,provider,engine,speed_levels:[]};
  act(()=>root.render(<DeviceModels {...props} model_catalog={[model]}
    default_chat_model={{provider,engine,model:model.model,thinking:"high"}} onSave={vi.fn()}/>));
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  await click(rows()[0]);
  expect(fields()).toHaveLength(3);
  expect(fields()[2].value).toBe("high");
});

it("distinguishes sources, filters roles and removes hidden settings before independent writes",async()=>{
  const write=vi.fn(async()=>{});
  act(()=>root.render(<DeviceModels {...props} onSave={write}/>));
  await click(rows()[0]);
  expect(fields()).toHaveLength(3);
  expect(fields()[0].options[2].text).toBe("Pi");
  expect(fields()[1].options).toHaveLength(3);
  pick(1,2);
  expect(fields()).toHaveLength(3);
  expect(save().disabled).toBe(true);
  pick(2,2);
  await click(save());
  expect(write).toHaveBeenCalledWith("chat",{...base,model:"b",thinking:"low"},expect.any(AbortSignal));
  expect(rows()[1].title).toContain(" · C");
  await click(rows()[1]);
  expect(fields()).toHaveLength(2);
  expect(fields()[1].textContent).not.toContain("B");
  pick(0,2);
  expect(fields()[1].value).toBe("");
  pick(1,1);
  expect(fields()).toHaveLength(2);
  expect(toggle().getAttribute("aria-checked")==="true").toBe(false);
  expect(document.querySelector("dialog")?.textContent).toContain("Fast mode uses quota faster");
  await click(toggle());
  await click(save());
  expect(write).toHaveBeenLastCalledWith("worker",{...base,engine:"pi-agent",speed:"fast"},expect.any(AbortSignal));
});

it("keeps provider and model visible without guessing a first default",async()=>{
  act(()=>root.render(<DeviceModels {...props} default_chat_model={null} onSave={vi.fn()}/>));
  await click(rows()[0]);
  expect(fields()).toHaveLength(2);
  expect(fields()[0].value).toBe("");
  expect(fields()[1].disabled).toBe(true);
  pick(0,1);
  expect(fields()[1].value).toBe("");
  expect(save().disabled).toBe(true);
});

it("does not silently replace stale choices, drops pending requests when scope changes",async()=>{
  const first=vi.fn((_target:string,_model:unknown,_signal:AbortSignal)=>new Promise<void>(()=>{}));
  const draw=(scope:string)=>act(()=>root.render(<DeviceModels {...props} scope={scope} onSave={first}
    default_chat_model={{...base,thinking:"obsolete",speed:"fast"}}/>));
  draw("one");
  await click(rows()[0]);
  expect(fields()[2].value).toBe("obsolete");
  expect(save().disabled).toBe(true);
  pick(2,2);
  await click(save());
  await click(save());
  expect(first).toHaveBeenCalledTimes(1);
  draw("two");
  expect(first.mock.calls[0][2].aborted).toBe(true);
  expect(document.querySelector("dialog")).toBeNull();
});

it("preselects the concrete default, saves only changed fields and follows the next effective model",async()=>{
  const sample=http.complete.body;
  const write=vi.fn(async()=>{});
  vi.spyOn(api.hostCommands!,"chooseModel").mockImplementation(write);
  const model={...option,speed_levels:["priority","fast","default","flex","normal","standard","batch","turbo"]};
  const draw=(chat_model:unknown,model_catalog:ModelOption[],effective_chat_model?:unknown)=>{
    const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],...props,model_catalog}],bots:[{...sample.bots[0],chat_model,effective_chat_model}]});
    act(()=>root.render(<RefreshHostContext.Provider value={async()=>{}}>
      <HostModels node={state.nodes[0]} bot={state.bots[0]} lang="zh"/>
    </RefreshHostContext.Provider>));
  };
  draw(null,[model]);
  expect(rows()[0].title).toBe("Codex · A · 高 · 快速");
  expect(rows()[0].textContent).toBe("对话模型A高");
  expect(rows()[0].querySelector(".model-fast")).not.toBeNull();
  await click(rows()[0]);
  expect([...fields()].map(s=>s.selectedOptions[0].text)).toEqual(["Codex","A","高"]);
  expect(fields()[0].textContent).not.toMatch(/跟随/);
  expect(toggle().getAttribute("aria-checked")==="true").toBe(true);
  expect(save().disabled).toBe(true);
  await click(toggle());
  await click(save());
  const changed={...props.default_chat_model,speed:"standard"};
  expect(write).toHaveBeenCalledWith(expect.objectContaining({id:sample.bots[0].id}),"r1",changed,expect.any(AbortSignal));
  draw(props.default_chat_model,[{...model,speed_levels:["priority"]}]);
  expect(rows()[0].querySelector(".model-fast")).not.toBeNull();
  draw(changed,[model,options[2]]);
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  await click(rows()[0]);
  pick(1,2);
  pick(2,2);
  await click(save());
  const switched={...base,model:"b",thinking:"low"};
  expect(write).toHaveBeenLastCalledWith(expect.anything(),"r1",switched,expect.any(AbortSignal));
  draw(switched,[model,options[2]]);
  expect(rows()[0].textContent).toBe("对话模型B低");
  draw(changed,[options[2]],{...base,model:"b",reasoning_effort:"low",speed:"fast",inherited:true,inherited_from:"device"});
  expect(rows()[0].title).toBe("Codex · B · 低");
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  await click(rows()[0]);
  expect([...fields()].map(s=>s.selectedOptions[0].text)).toEqual(["Codex","B","低"]);
  expect(save().disabled).toBe(true);
  pick(2,1);
  expect(save().disabled).toBe(true);
  await click(document.querySelector<HTMLButtonElement>(".model-fields button")!);
  await click(save());
  expect(write).toHaveBeenLastCalledWith(expect.anything(),"r1",{...base,model:"b",thinking:"high"},expect.any(AbortSignal));
  draw(changed,[]);
  expect(rows()[0].textContent).toContain("不可用");
  await click(rows()[0]);
  expect(fields()).toHaveLength(0);
  expect(save().disabled).toBe(true);
});

it("blocks malformed, empty, loading, offline and unauthorized directories, cancellation never writes",async()=>{
  const sample=http.complete.body;
  const broken=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[option,option]}]}).nodes[0].model_catalog;
  expect(broken).toBeNull();
  const write=vi.fn(async()=>{});
  for(const change of [{model_catalog:broken},{model_catalog:[]},{model_catalog:undefined},{online:false},{onSave:undefined}]) {
    act(()=>root.render(<DeviceModels {...props} onSave={write} {...change}/>));
    await click(rows()[0]);
    expect(save().disabled).toBe(true);
    expect(document.querySelector('dialog [role="status"]')?.textContent).toBeTruthy();
    await click(document.querySelector("dialog header button")!);
  }
  expect(write).not.toHaveBeenCalled();
});

it.each([409,412])("keeps confirmed values on rejection and requires a new choice on conflict %i",async status=>{
  const write=vi.fn().mockRejectedValueOnce(new Error()).mockRejectedValueOnce({status});
  act(()=>root.render(<DeviceModels {...props} onSave={write}/>));
  await click(rows()[0]);pick(2,2);
  await click(save());
  expect(document.querySelector("dialog")?.textContent).toContain("Could not save");
  await click(save());
  expect(document.querySelector("dialog")?.textContent).toContain("Settings changed");
  expect(save().disabled).toBe(true);
  expect(fields()[2].value).toBe("high");
});

it("shows concrete effective values without inheritance labels",async()=>{
  const sample=http.complete.body;
  const effective={provider:"Two",model:"B",reasoning_effort:"high",speed:"fast",inherited:true,inherited_from:"platform"};
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],...props,effective_chat_model:effective,
    effective_worker_model:{provider:"Worker",model:"C",inherited:false}}],
    bots:[{...sample.bots[0],chat_model:null,effective_chat_model:{...effective,inherited_from:"device"}}]});
  act(()=>root.render(<>
    <DeviceModels {...state.nodes[0]} scope="example" lang="en" onSave={vi.fn()}/>
    <HostModels node={state.nodes[0]} bot={state.bots[0]} lang="en"/>
  </>));
  expect(rows()[0].title).toBe("B · Fast");
  expect(rows()[1].title).toBe("C");
  expect(rows()[2].title).toBe("B · Fast");
  await click(rows()[0]);
  expect(fields()[1].disabled).toBe(true);
  expect(save().disabled).toBe(true);
});
it("keeps provider, model and active speed distinct as the draft changes",async()=>{
  const agy={provider:"google",engine:"agy",model:"gpt-4o"};
  const active={...option,...agy,speed_levels:["standard","fast"]};
  const catalog=[active,{...active,model:"gemini-3-pro",speed_levels:[]},{...active,provider:"custom"}];
  act(()=>root.render(<DeviceModels {...props} model_catalog={catalog} default_chat_model={{...agy,speed:"standard"}}/>));
  await click(rows()[0]);
  expect(fields()[0].dataset.mark).toBe("antigravity");
  expect(fields()[1].dataset.mark).toBe("chatgpt");
  expect(fields()[1].options[2].dataset.mark).toBe("gemini");
  expect(fields()[0].options).toHaveLength(2);
  expect(toggle().getAttribute("aria-checked")==="true").toBe(false);
  await click(toggle());
  expect(toggle().getAttribute("aria-checked")==="true").toBe(true);
  pick(1,2);
  expect(fields()[1].dataset.mark).toBe("gemini");
  expect(fields()).toHaveLength(3);
  expect(document.querySelector("dialog .model-fast")).toBeNull();
  pick(1,3);
  expect(fields()[0].dataset.mark).toBe("antigravity");
  expect(fields()[1].selectedIndex).toBe(3);
  expect(fields()[1].querySelectorAll("optgroup")).toHaveLength(2);
  expect(fields()[1].options[3].value).not.toBe(fields()[1].options[1].value);
  expect(toggle().getAttribute("aria-checked")==="true").toBe(false);
  expect(document.querySelector("dialog .model-fast")).toBeNull();
});

it("separates same-name channels and engines, reloading renamed labels without changing IDs",async()=>{
  const write=vi.fn(async()=>{});
  const selected={engine:"codex",provider:"channel-7",model:"gpt-6.3-sol",thinking:"high",speed:"fast"};
  const worker={engine:"pi-agent",provider:"openai",model:"gpt-6.3-astra",thinking:"high",speed:"standard"};
  const draw=(name:string)=>act(()=>root.render(<DeviceModels {...props} device_type="server" lang="zh"
    default_chat_model={selected} default_worker_model={worker} onSave={write}
    model_catalog={[
      {...option,...selected,provider_label:name,model_label:""},
      {...option,...selected,provider:"channel-8",provider_label:"蓝天",model_label:"",thinking_levels:[],speed_levels:[]},
      {...option,...worker,provider_label:"OpenAI",model_label:"",speed_levels:["standard","fast"]},
      {...option,...selected,engine:"pi-agent",provider_label:name,model_label:""},
    ]}/>));
  draw("飞天橙子");
  expect(rows()[0].textContent).toBe("默认对话gpt-6.3-sol飞天橙子");
  expect(rows()[0].title).toBe("Codex · gpt-6.3-sol · 飞天橙子 · 快速");
  expect(rows()[0].querySelector('[data-mark="chatgpt"]')).toBeNull();
  expect(rows()[1].title).toBe("Pi · gpt-6.3-astra");
  await click(rows()[0]);
  expect(fields()[0].value).toBe("codex");
  expect(fields()[1].querySelectorAll("optgroup")).toHaveLength(2);
  expect(toggle().getAttribute("aria-checked")==="true").toBe(true);
  pick(1,2);
  expect(fields()).toHaveLength(2);
  await click(save());
  expect(write).toHaveBeenCalledWith("chat",{engine:"codex",provider:"channel-8",model:selected.model},expect.any(AbortSignal));
  draw("改名渠道");
  expect(rows()[0].title).toContain("改名渠道");
  await click(rows()[0]);
  expect(fields()[1].querySelector("optgroup")?.label).toBe("改名渠道");
  pick(0,2);
  expect(fields()[0].dataset.mark).toBe("pi");
  expect(fields()[1].value).toBe("");
  expect(save().disabled).toBe(true);
});

it("switches Agent on host change and preserves the managed choice on save",async()=>{
  const write=vi.fn(async()=>{});
  const draw=(cloud:boolean)=>{
    const value={provider:"channel-7",model:"same",thinking:"high",speed:"standard",...(!cloud && {engine:"codex"})};
    const catalog=[{...value,agent:"pi-agent",provider_label:"橙子",model_label:"Same",thinking_levels:["high"],speed_levels:["standard","fast"],supports_chat:true,supports_worker:true}];
    act(()=>root.render(<DeviceModels {...props} scope="same-route" device_type={cloud?"cloud":"desktop"} managed_models={cloud}
      capabilities={{...decodeHosts(http.complete.body).nodes[0].capabilities,configure_chat:true,configure_agents:!cloud}}
      default_chat_model={value} default_worker_model={value} model_catalog={catalog} onSave={write}/>));
  };
  draw(false);
  await click(rows()[0]);
  draw(true);
  expect(document.querySelector("dialog")).toBeNull();
  for(const row of rows()) {
    expect(row.querySelector(".service-mark")).not.toBeNull();
    expect(row.title).toBe("Pi · Same");
    expect(row.getAttribute("aria-label")).toContain(row.title);
  }
  expect(rows()).toHaveLength(1);
  await click(rows()[0]);
  expect(fields()).toHaveLength(3);
  expect(fields()[0].value).toBe("pi-agent");
  expect(fields()[0].dataset.mark).toBe("pi");
  expect(toggle().getAttribute("aria-checked")==="true").toBe(false);
  await click(toggle());
  await click(save());
  expect(write).toHaveBeenCalledWith("worker",{provider:"channel-7",model:"same",thinking:"high",speed:"fast"},expect.any(AbortSignal));
});

it.each(["","channel-7"])("falls back to the stable channel ID for a missing label %s",provider_label=>{
  const value={...base,provider:"channel-7"};
  act(()=>root.render(<DeviceModels {...props} model_catalog={[{...option,...value,provider_label,speed_levels:[]}]}
    default_chat_model={value}/>));
  expect(rows()[0].title).toBe("Codex · A");
});

it("accepts missing display labels without inferring a provider name or changing identity",()=>{
  const sample=http.complete.body;
  const value={...base,provider:"internal-route-9"};
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[{...option,...value,provider_label:undefined,model_label:undefined}]}]});
  act(()=>root.render(<DeviceModels {...props} model_catalog={state.nodes[0].model_catalog} default_chat_model={value}/>));
  expect(rows()[0].title).toBe("Codex · a");
  expect(state.nodes[0].model_catalog?.[0].provider).toBe(value.provider);
});

it("offers identical OpenAI channels in parallel and reads the exact engine back",async()=>{
  const write=vi.fn(async()=>{});
  const value={provider:"openai",model:"gpt-4o",thinking:"high",speed:"standard"};
  const catalog=["codex","pi-agent"].map(engine=>({...option,engine,provider:"openai",model:"gpt-4o",
    provider_label:"OpenAI",model_label:"GPT-4o",speed_levels:["standard","fast"]}));
  const draw=(engine:string)=>act(()=>root.render(<DeviceModels {...props} model_catalog={catalog}
    default_chat_model={{...value,engine}} onSave={write}/>));
  draw("codex");
  await click(rows()[0]);
  const channels=[...fields()[0].options].slice(1);
  expect(channels.map(o=>[o.text,o.dataset.mark,o.getAttribute("aria-label")])).toEqual([
    ["Codex","codex",null],["Pi","pi",null]]);
  expect(channels[0].value).not.toBe(channels[1].value);
  pick(0,2);
  expect(fields()).toHaveLength(2);
  expect(fields()[1].value).toBe("");
  pick(1,1); pick(2,1);
  await click(save());
  expect(write).toHaveBeenCalledWith("chat",{...value,engine:"pi-agent"},expect.any(AbortSignal));
  draw("pi-agent");
  expect(rows()[0].querySelector(".service-mark")?.getAttribute("data-mark")).toBe("pi");
  expect(rows()[0].textContent).toBe("Default chatGPT-4oHigh");
  expect(rows()[0].getAttribute("aria-label")).toContain("Pi · GPT-4o");
  await click(rows()[0]);
  expect(fields()[0].selectedIndex).toBe(2);
});

it("prefers effective labels even when the catalog no longer lists that model",()=>{
  const sample=http.complete.body;
  const effective_chat_model={...base,provider_label:"Live",model_label:"New title",thinking:"high",speed:"fast",inherited:false};
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[],effective_chat_model}],
    bots:[{...sample.bots[0],effective_chat_model}]});
  act(()=>root.render(<HostModels node={state.nodes[0]} bot={state.bots[0]} lang="en"/>));
  expect(rows()[0].title).toBe("Codex · New title · Fast");
});

it("closes registration on either capability loss, allows only custom renames and keeps errors local",async()=>{
  const sample=http.complete.body, desk=sample.nodes[0], refresh=vi.fn(async()=>{});
  const patch=vi.spyOn(api.hostCommands!,"chooseModel");
  const draw=(register?:boolean,configure?:boolean,host_revision=desk.host_revision,device_type=desk.device_type)=>{
    const state=decodeHosts({...sample,nodes:[{...desk,device_type,host_revision,capabilities:{...desk.capabilities,configure_agents:configure,register_models:register},
      model_catalog:[{...option,custom_provider:true},{...option,provider:"openai",provider_label:"OpenAI"}]}]});
    act(()=>root.render(<RefreshHostContext.Provider value={refresh}><HostModels node={state.nodes[0]} lang="en"/></RefreshHostContext.Provider>));
  };
  const add=()=>document.querySelector<HTMLButtonElement>(".model-register")!;
  const register=async()=>{
    expect(add()).toBeNull();
    await click(rows()[1]);
    expect(add().closest("dialog")).toBeTruthy();
    await click(add());
  };
  draw(true,true,desk.host_revision,"server");
  expect(add()).toBeNull();
  for(const v of [false,undefined]){
    draw(true,true);await register();
    draw(v,true);
    expect(add()).toBeNull();
    expect(document.querySelector("dialog")).toBeNull();
    draw(true,v);
    expect(add()).toBeNull();
  }
  draw(true,true);
  await register();
  expect(fields()[0].textContent).not.toContain("OpenAI");
  pick(0,1);
  expect(fields()[0].value).toBe("codex");
  expect(fields()[1].selectedOptions[0].text).toBe("New channel");
  const input=(name:string,value:string)=>act(()=>{
    const el=document.querySelector<HTMLInputElement>('dialog input[name="'+name+'"]')!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(el,value);
    el.dispatchEvent(new Event("input",{bubbles:true}));
  });
  input("provider","openai");input("provider_name","New");input("model","test");
  expect(save().disabled).toBe(true);
  input("provider","channel-7");input("model","test");
  const put=vi.mocked(api.hostCommands!.registerModel);
  put.mockRejectedValueOnce(new Error("private-detail"));
  await click(save());
  expect(put).toHaveBeenCalledWith(expect.anything(),{engine:"codex",provider:"channel-7",model:"test",provider_name:"New"},expect.any(AbortSignal));
  expect(document.querySelector('dialog [role="alert"]')?.textContent).toBeTruthy();
  expect(document.body.textContent).not.toContain("private-detail");
  expect(document.querySelector<HTMLInputElement>('dialog input[name="model"]')?.value).toBe("test");
  put.mockResolvedValueOnce({...option,custom_provider:true,model:"test",model_label:"Verified",provider_label:"New",
    provider:"channel-7",thinking_levels:[],speed_levels:[]});
  let finish!:()=>void;
  refresh.mockImplementationOnce(()=>new Promise<void>(resolve=>{finish=resolve;}));
  await click(save());
  expect(refresh).toHaveBeenCalledOnce();
  draw(true,true,"echo");
  expect(document.querySelector('dialog [role="alert"]')).toBeNull();
  expect(save().disabled).toBe(true);
  await act(async()=>finish());
  expect(document.querySelector("dialog .model-value")?.textContent).toBe("Verified");
  expect(patch).not.toHaveBeenCalled();
});

it("uses permission keys and labels from the selected execution adapter only",async()=>{
  const permissions=[{key:"native_a",label:"甲",label_en:"Fixture A",default:true},{key:"native_b",label:"乙",label_en:"Fixture B"}];
  const write=vi.fn();
  act(()=>root.render(<DeviceModels {...props} model_catalog={[{...option,permissions}]} default_worker_model={props.default_chat_model} onSave={write}/>));
  await click(rows()[1]);
  expect(fields()[3].value).toBe("native_a");
  expect(fields()[3].options[1].text).toBe("Fixture B");
  pick(3,1);
  await click(save());
  expect(JSON.stringify(write.mock.calls)).toContain("native_b");
  await click(rows()[0]);
  expect(fields()).toHaveLength(3);
});

it("separates physical chat and worker permissions",async()=>{
  const sample=http.complete.body, desk=sample.nodes[0];
  const writer={scope:"t",device:()=>vi.fn()};
  const node=decodeHosts({...sample,nodes:[{...desk,model_catalog:[option],
    capabilities:{...desk.capabilities,configure_chat:false,configure_agents:true}}]}).nodes[0];
  act(()=>root.render(<ModelWriters.Provider value={writer}><HostModels node={node} lang="en"/></ModelWriters.Provider>));
  await click(rows()[0]);
  expect(document.querySelector('dialog [role="status"]')?.textContent).toBe("Changes unavailable");
  expect(save().disabled).toBe(true);
});

it("does not brand custom providers that happen to share an official key",async()=>{
  const value={engine:"codex",provider:"openai",model:"gpt-4o"};
  const item={...option,...value,custom_provider:true,provider_label:"My studio"};
  act(()=>root.render(<DeviceModels {...props} model_catalog={[item]} default_chat_model={value}/>));
  await click(rows()[0]);
  expect(fields()[0].dataset.mark).toBe("codex");
  expect(fields()[1].dataset.mark).toBeUndefined();
  expect(fields()[1].options[1].dataset.mark).toBeUndefined();
});

it("keeps managed channels hidden without authoritative flags or unambiguous rows",async()=>{
  const item={...option,engine:undefined};
  for(const [managed,catalog] of [[false,[item]],[true,[item,item]],[true,[option]]] as const){
    act(()=>root.render(<DeviceModels {...props} device_type="cloud" managed_models={managed}
      model_catalog={[...catalog]} onSave={vi.fn()}/>));
    await click(rows()[0]);
    expect(fields()).toHaveLength(0);
    expect(save().disabled).toBe(true);
    await click(document.querySelector("dialog header button")!);
  }
});

it("keeps authoritative inherited labels even when a retired chat override and an empty directory remain",()=>{
  const sample=http.complete.body;
  const active={...base,model:"new",provider_label:"Updated",model_label:"Current",thinking:"high",speed:"fast",inherited:true};
  const render=(effective?:typeof active)=>{
    const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],model_catalog:[],default_chat_model:base,effective_chat_model:effective}],
      bots:[{...sample.bots[0],chat_model:null}]});
    act(()=>root.render(<HostModels node={state.nodes[0]} bot={state.bots[0]} lang="en"/>));
  };
  render(active);
  expect(rows()[0].title).toBe("Codex · Current · Fast");
  render();
  expect(rows()[0].title).toBe("No models available");
});

it.each([0,1])("keeps editor %i stable during an early revision echo",async index=>{
  let finish!:()=>void;
  const write=vi.fn(()=>new Promise<void>(resolve=>{finish=resolve;}));
  const registration={node:decodeHosts(http.complete.body).nodes[0],refresh:async()=>{}};
  const draw=(rev:string)=>act(()=>{root.render(<DeviceModels {...props} host_revision={rev} onSave={write} registration={registration}/>);});
  draw("v1");
  await click(rows()[index]);
  if(index===0)pick(2,2);else {pick(0,2);pick(1,1);}
  await click(save());
  expect(write).toHaveBeenCalledTimes(1);
  const entry=document.querySelector<HTMLButtonElement>(".model-register");
  if(index===1)expect(entry?.matches(":disabled")).toBe(true);
  else expect(entry).toBeNull();
  draw("v2");
  expect(document.querySelector("dialog")?.textContent).not.toContain("Settings changed");
  await click(save());
  expect(write).toHaveBeenCalledTimes(1);
  await act(async()=>finish());
  draw("v3");
  expect(document.querySelector("dialog")).toBeNull();
  await click(rows()[index]);
  draw("external");
  expect(document.querySelector("dialog")?.textContent).toContain("Settings changed");
  expect(save().disabled).toBe(true);
});

it("unified groups identical models by stable source and saves the selected source",async()=>{
  const write=vi.fn().mockResolvedValue(undefined);
  const other={...option,provider:"two",provider_label:"Second",thinking:"low",speed_levels:[]};
  act(()=>root.render(<DeviceModels {...props} model_catalog={[option,other]} onSave={write}/>));
  expect(rows()[0].textContent).toContain("Example");
  await click(rows()[0]);
  expect(fields()[0].options[1].text).toBe("Codex");
  expect(fields()[1].querySelectorAll("optgroup")).toHaveLength(2);
  pick(1,2);
  expect(document.querySelector('[role=switch]')).toBeNull();
  await click(save());
  expect(write.mock.calls[0][1]).toEqual({...base,provider:"two",thinking:"low"});
});
it("unified managed agent, single source and safe chat controls",async()=>{
  const managed={...option,engine:undefined,agent:"pi-agent",thinking:"high",permissions:[{key:"x",label:"X",label_en:"X"}]};
  const sample=http.complete.body;
  const state=decodeHosts({...sample,nodes:[{...sample.nodes[0],device_type:"cloud",managed_models:true,model_catalog:[managed]}],
    bots:[{...sample.bots[0],chat:null,effective_chat:null,chat_model:{...base,engine:undefined,thinking:"high",speed:"standard"}}]});
  act(()=>root.render(<HostModels node={state.nodes[0]} bot={state.bots[0]} lang="en"/>));
  expect(rows()[0].getAttribute("aria-label")).toBe("Chat model: Pi · A");
  await click(rows()[0]);
  expect(fields()[1].querySelector("optgroup")).toBeNull();
  expect(document.querySelector("dialog")!.textContent).not.toContain("Permissions");
  expect(document.querySelector('[role=switch]')).toBeTruthy();
});

it("unified worker keeps the missing choice visible and saves future levels verbatim",async()=>{
  const {nodes}=http.complete.body;
  const value={...base,model:"retired",engine:"agy"};
  const write=vi.fn();
  const levels=["low","medium","high","xhigh","max","ultra","persistent","new_v1","new_v2","<bad>"];
  const state=decodeHosts({...http.complete.body,nodes:[{...nodes[0],default_worker_model:value,model_catalog:[{...option,thinking_levels:levels}]}]});
  act(()=>root.render(<DeviceModels {...props} {...state.nodes[0]} onSave={write}/>));
  expect(rows()[1].title).toContain("Agy");
  expect(rows()[1].textContent).toContain("retired");
  expect(rows()[1].textContent).toContain("Unavailable");
  await click(rows()[1]);
  expect(document.querySelector("dialog")?.textContent).toContain("retired");
  expect(save().disabled).toBe(true);
  pick(0,1);
  pick(1,1);
  expect([...fields()[2].options].slice(1).map(o=>o.text)).toEqual(["Low","Medium","High","Extra High","Max","Ultra","Persistent","new_v1","new_v2"]);
  pick(2,9);
  await click(save());
  expect(write).toHaveBeenCalledWith("worker",{...base,thinking:"new_v2",speed:"standard"},expect.any(AbortSignal));
});

it.each(["desktop","cloud"])("unified %s Pai can withdraw an unavailable override without registering a fallback",async type=>{
  const sample=http.complete.body;
  const cloud=type==="cloud";
  const write=vi.fn(async()=>{});
  vi.spyOn(api.hostCommands!,"chooseModel").mockImplementation(write);
  const saved={provider:"one",model:"saved",...(!cloud && {engine:"agy"})};
  const draw=(chat_model:unknown)=>{
    const state=decodeHosts({...sample,
      nodes:[{...sample.nodes[0],device_type:type,managed_models:cloud,model_catalog:[],default_chat_model:{...saved,model:"old-node"}}],
      bots:[{...sample.bots[0],chat:null,effective_chat:null,chat_model}]});
    act(()=>root.render(<RefreshHostContext.Provider value={async()=>{}}>
      <ModelWriters.Provider value={{scope:"one",pai:()=>write}}>
        <HostModels node={state.nodes[0]} bot={state.bots[0]} lang="en"/>
      </ModelWriters.Provider>
    </RefreshHostContext.Provider>));
  };
  draw(saved);
  await click(rows()[0]);
  const clear=document.querySelector<HTMLButtonElement>("dialog .model-reset")!;
  expect(clear?.textContent).toBe(cloud ? "Use platform default" : "Use device default");
  await click(clear);
  expect(write).not.toHaveBeenCalled();
  await click(save());
  expect(write).toHaveBeenCalledOnce();
  expect(write).toHaveBeenCalledWith(...(cloud ? [] : [expect.anything(),"r1"]),null,expect.any(AbortSignal));
  draw(null);
  expect(rows()[0].title).not.toContain("saved");
  if(cloud)expect(rows()[0].title).not.toContain("old-node");
  await click(rows()[0]);
  expect(document.querySelector("dialog .model-reset")).toBeNull();
});

it("unified cloud exposes only execution and never reads the old chat default",()=>{
  const cloud={...option,engine:undefined,agent:"pi-agent",model:"worker"};
  act(()=>root.render(<DeviceModels {...props} device_type="cloud" managed_models model_catalog={[cloud]}
    default_worker_model={cloud} default_chat_model={{provider:"one",model:"old-node"}}/>));
  expect(rows()).toHaveLength(1);
  expect(rows()[0].textContent).toContain("Default execution");
  expect(document.body.textContent).not.toContain("old-node");
});

it("does not mistake a reissued catalog entry for the previously authorized source", async()=>{
  const write=vi.fn();
  const value={provider:"one",model:"a",thinking:"high",speed:"standard"};
  const catalog=[{...option,engine:undefined,agent:"pi-agent",thinking:"high"}];
  act(()=>root.render(<DeviceModels {...props} device_type="cloud" managed_models model_catalog={catalog}
    default_worker_model={value} effective_worker_model={null} onSave={write}/>));
  expect(rows()).toHaveLength(1);
  expect(rows()[0].textContent).toContain("Unavailable");
  await click(rows()[0]);
  expect(document.querySelector("dialog")?.textContent).toContain("Choose again");
  expect(save().disabled).toBe(true);
  pick(0,1);
  pick(1,1);
  await click(save());
  expect(write).toHaveBeenCalledWith("worker",value,expect.any(AbortSignal));
});
