// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {AccountClient, ADMIN_PROVIDERS, t} from "./api";
import {SkiffCloudAgentsPanel} from "./SkiffCloudAgentsPanel";

const account_id="key_fixture";
const models=[
  {id:"adjustable",thinking:["low","medium","off","high"],chat_thinking:{state:"auto",value:"high"},exec_thinking:{state:"auto",value:"off"}},
  {id:"balanced",thinking:["low","medium"],chat_thinking:{state:"unknown"}},
  {id:"limited",thinking:["off","high"],chat_thinking:{state:"auto",value:"low"}},
  {id:"fixed",chat_thinking:{state:"auto",value:"off"}},
  {id:"unknown",chat_thinking:{state:"unknown"}},
];
const host=document.createElement("div");
let root:ReturnType<typeof createRoot>;
const fetcher=vi.fn();
const fields=()=>document.querySelectorAll<HTMLSelectElement>("dialog select");
const levels=()=>[...document.querySelectorAll<HTMLInputElement>('dialog input[name="thinking"]')];
const selected=()=>levels().find(input=>input.checked)!;
const save=()=>document.querySelector<HTMLButtonElement>("dialog .modal-footer .primary")!;
const click=(button:HTMLElement)=>act(async()=>button.click());
async function choose(index:number,value:string){
  const field=fields()[index];
  field.value=value;
  await act(async()=>{field.dispatchEvent(new Event("change",{bubbles:true}));});
}
async function open(index=0,chat?:object,name?:string){
  const catalog={accounts:[{id:account_id,name,provider:"openai-completions",status:"ready"}],chat};
  fetcher.mockImplementation(async(url:URL,init:RequestInit)=>{
    if(init.method==="PATCH")return new Response(null,{status:204});
    return Response.json(url.search?{id:account_id,models}:catalog);
  });
  await act(async()=>root.render(<SkiffCloudAgentsPanel client={new AccountClient("fixture",vi.fn())} notify={vi.fn()} onError={vi.fn()}/>));
  await click(host.querySelectorAll<HTMLButtonElement>(".ops-provider-defaults button")[index]);
}
const patches=()=>fetcher.mock.calls.filter(([,init])=>init.method==="PATCH").map(([url,init])=>[url.pathname,JSON.parse(init.body)]);
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("fetch",fetcher);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  document.body.append(host);
  root=createRoot(host);
});
afterEach(()=>{
  act(()=>root.unmount());host.remove();vi.resetAllMocks();vi.unstubAllGlobals();
});

it.each([[0,"chat","high"],[1,"exec","off"]] as const)("preselects the role-specific level for new default %i",async(index,role,thinking)=>{
  await open(index);
  expect(save().disabled).toBe(true);
  await choose(1,"adjustable");
  expect(levels().map(o=>o.value)).toEqual(models[0].thinking);
  expect(selected().value).toBe(thinking);
  expect(selected().required).toBe(true);
  await click(selected());
  expect(selected().value).toBe(thinking);
  await click(save());
  expect(patches()).toEqual([[ADMIN_PROVIDERS+"/defaults",{[role]:{account_id,model:"adjustable",thinking}}]]);
});

it("edits a legacy default without an empty option, falling back to medium then the first allowed level",async()=>{
  await open(0,{account_id,model:"balanced",thinking:""});
  expect(selected().value).toBe("medium");
  expect(patches()).toEqual([]);
  await choose(1,"limited");
  expect(selected().value).toBe("off");
  await click(levels().find(input=>input.value==="high")!);
  await click(save());
  expect(patches()).toEqual([[ADMIN_PROVIDERS+"/defaults",{chat:{account_id,model:"limited",thinking:"high"}}]]);
});

it("keeps a saved level but omits thinking after switching to a fixed model",async()=>{
  await open(0,{account_id,model:"adjustable",thinking:"low"});
  expect(selected().value).toBe("low");
  await choose(1,"fixed");
  expect(document.querySelector<HTMLFieldSetElement>("dialog fieldset")!.disabled).toBe(true);
  expect(document.querySelector("dialog")!.textContent).toContain(t("不可调节","Not adjustable"));
  await click(save());
  expect(patches()).toEqual([[ADMIN_PROVIDERS+"/defaults",{chat:{account_id,model:"fixed"}}]]);
});

it("stops using cached levels when save-time verification fails",async()=>{
  await open(0,{account_id,model:"adjustable",thinking:"off"});
  fetcher.mockResolvedValueOnce(Response.json({code:"CLOUD_AGENT_UNAVAILABLE"},{status:503}));
  await click(save());
  expect(levels()).toHaveLength(0);
  expect(save().disabled).toBe(true);
  expect(document.querySelector("dialog")!.textContent).toContain(t("暂时未知","Temporarily unknown"));
  await click(document.querySelector<HTMLButtonElement>("dialog .cloud-error button")!);
  expect(selected().value).toBe("off");
  expect(patches()).toHaveLength(1);
});

it("blocks unknown capabilities and failed probes until a verified retry",async()=>{
  await open(0,{account_id,model:"unknown"});
  fetcher.mockResolvedValueOnce(Response.json({},{status:503})).mockResolvedValueOnce(Response.json({id:account_id,models:[{id:"unknown",thinking:["high"]}]}));
  for(let i=0;i<2;i++){
    expect(document.querySelector("dialog")!.textContent).toContain(t("暂时未知","Temporarily unknown"));
    expect(levels()).toHaveLength(0);
    expect(save().disabled).toBe(true);
    await click(document.querySelector<HTMLButtonElement>("dialog .cloud-error button")!);
    expect(fetcher.mock.lastCall![0].searchParams.get("refresh")).toBe("1");
  }
  expect(patches()).toEqual([]);
  expect(selected().value).toBe("high");
  await click(save());
  expect(patches()).toEqual([[ADMIN_PROVIDERS+"/defaults",{chat:{account_id,model:"unknown",thinking:"high"}}]]);
});

it("keeps the complete custom name without appending a protocol",async()=>{
  const name="Qwen · Plan";
  await open(0,{account_id,model:"adjustable",thinking:"high"},name);
  expect(host.querySelector(".ops-provider bdi")?.textContent).toBe(name);
  expect(host.querySelector(".ops-provider small")?.textContent).toBe("API Key");
  expect(host.querySelector("#default-chat bdi")?.textContent).toBe(name);
  expect(fields()[0].selectedOptions[0].text).toBe(name);
  expect(host.textContent).not.toContain("Completions");
});
