// @vitest-environment jsdom
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {beforeEach,afterEach,expect,it,vi} from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import {decodeHosts,type ModelOption} from "../api/hostSnapshot";
import {RefreshHostContext} from "./HostRoute";
import {api} from "../api";
import {DeviceModels,HostModels} from "./ModelPicker";
import {levelLabel} from "../api/agentModels";

vi.mock("../api",()=>({api:{hostCommands:{chooseModel:vi.fn()}}}));
it("localizes every model level, including future unknowns",()=>{
  const keys="off minimal low medium high xhigh max none auto priority fast normal standard default flex batch turbo unknown".split(" ");
  expect(keys.map(k=>levelLabel(k,"zh"))).toEqual("关闭 极低 低 中 高 极高 最大 无 自动 标准 快速 标准 标准 标准 弹性 批量 极速 其他".split(" "));
  expect(keys.map(k=>levelLabel(k,"en")).join(",")).toBe("Off,Minimal,Low,Medium,High,Extra High,Max,None,Auto,Standard,Fast,Standard,Standard,Standard,Flex,Batch,Turbo,Other");
});
const base={provider:"one",engine:"codex",model:"a"};
const option:ModelOption={...base,provider_label:"Example",model_label:"A",thinking_levels:["high","low"],speed_levels:["fast"],
  supports_chat:true,supports_worker:true};
const options=[option,{...option,engine:"pi-agent",thinking_levels:[]},
  {...option,model:"b",model_label:"B",speed_levels:[],supports_worker:false},
  {...option,model:"c",model_label:"C",thinking_levels:[],speed_levels:[],supports_chat:false}];
const props={lang:"en" as const,scope:"first",online:true,model_catalog:options,
  default_chat_model:{...base,thinking:"high",speed:"fast"},default_worker_model:{...base,model:"c"}};
let root:Root;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(()=>{act(()=>root.unmount());document.body.replaceChildren();vi.unstubAllGlobals();vi.restoreAllMocks();});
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
  act(()=>root.render(<DeviceModels {...props} default_chat_model={value} default_worker_model={value}
    model_catalog={[{...option,...value,provider_label:"OpenAI",model_label:"GPT-4o"}]}/>));
  for(const row of rows()) {
    expect(row.querySelector(".model-name")?.textContent).toBe("GPT-4o");
    expect(row.querySelector(mark ? `[data-mark="${mark}"]` : ".lucide-box")).not.toBeNull();
  }
});

it("follows the effective Pai model and falls back when the saved model leaves the catalog",()=>{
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
  expect(rows()[0].querySelector('[data-mark="claude"]')).not.toBeNull();
  draw();
  expect(rows()[0].querySelector('[data-mark="gemini"]')).not.toBeNull();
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
  expect(fields()).toHaveLength(4);
  expect(fields()[0].textContent).toContain("Pi Agent");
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
  expect(fields()).toHaveLength(3);
  expect(save().disabled).toBe(true);
  pick(2,1);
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
  expect(rows()[0].title).toBe("Example · Codex · A · 高 · 快速");
  expect(rows()[0].textContent).toBe("对话模型A高");
  expect(rows()[0].querySelector(".model-fast")).not.toBeNull();
  await click(rows()[0]);
  expect([...fields()].map(s=>s.selectedOptions[0].text)).toEqual(["Example · Codex","A","高","快速"]);
  expect(fields()[0].textContent).not.toMatch(/跟随/);
  expect([...fields()[3].options].slice(1).map(o=>o.text)).toEqual(["标准","快速","标准","弹性","标准","标准","批量","极速"]);
  expect(save().disabled).toBe(true);
  pick(3,1);
  await click(save());
  const changed={...props.default_chat_model,speed:"priority"};
  expect(write).toHaveBeenCalledWith(expect.objectContaining({id:sample.bots[0].id}),"r1",changed,expect.any(AbortSignal));
  draw(props.default_chat_model,[{...model,speed_levels:["priority"]}]);
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  draw(changed,[model]);
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  draw(changed,[options[2]],{...base,model:"b",reasoning_effort:"low",speed:"fast",inherited:true,inherited_from:"device"});
  expect(rows()[0].title).toBe("Example · Codex · B · 低");
  expect(rows()[0].querySelector(".model-fast")).toBeNull();
  await click(rows()[0]);
  expect([...fields()].map(s=>s.selectedOptions[0].text)).toEqual(["Example · Codex","B","低"]);
  expect(save().disabled).toBe(true);
  pick(2,1);
  await click(save());
  expect(write).toHaveBeenLastCalledWith(expect.anything(),"r1",{...base,model:"b",thinking:"high"},expect.any(AbortSignal));
  draw(changed,[]);
  expect(rows()[0].textContent).toContain("没有可用模型");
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

it("keeps confirmed values on rejection and requires a new choice on conflict",async()=>{
  const write=vi.fn().mockRejectedValueOnce(new Error()).mockRejectedValueOnce({status:409});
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
  expect(rows()[0].title).toBe("Two · B · High · Fast");
  expect(rows()[1].title).toBe("Worker · C");
  expect(rows()[2].title).toBe("Two · B · High · Fast");
  await click(rows()[0]);
  expect(fields()[1].value).toBe("B");
  expect(save().disabled).toBe(true);
});
