// @vitest-environment jsdom
import {CloudDirectory,DirectoryContext} from "../api/cloudDirectory";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createPreviewCloud } from "../api/previewCloud";
import { ChatOverride, CloudModelSettings } from "./CloudModels";
import { AgentModelPicker } from "./UserModels";
import type { CloudSelection } from "../api/cloudAgents";

const host=document.createElement("div");
let root:ReturnType<typeof createRoot>;
let client:ReturnType<typeof createPreviewCloud>["api"];

const google={account_id:"oauth_google",model:"gemini-pro",thinking:"high"};
const projection=vi.fn();
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  vi.stubGlobal("ResizeObserver", class { observe(){} disconnect(){} });
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(host);
  client=createPreviewCloud("pool",()=>{}).api;
  projection.mockReset();
});
afterEach(async()=>{await act(async()=>root.unmount());vi.unstubAllGlobals();});
const render=(owner="one",revision=0)=>act(async()=>root.render(<CloudModelSettings key={owner} revision={revision} client={client} lang="en" onProjection={projection}/>));
const open=(index=0)=>act(async()=>host.querySelectorAll<HTMLButtonElement>(".cloud-agent-edit,.cloud-choice")[index].click());
function button(text:string){
  const element=[...document.querySelectorAll<HTMLButtonElement>("dialog button")].find(b=>b.textContent===text);
  expect(element,text).toBeDefined();
  return element!;
}
const click=(text:string)=>act(async()=>button(text).click());
const selected=(text:string)=>expect(button(text).getAttribute("aria-pressed")).toBe("true");

it("698 restricts the picker to one source and preserves a draft when its source disappears",async()=>{
  const cache=new CloudDirectory();
  const {catalog}=await cache.effective(client);
  const read=vi.spyOn(client,"cloudModels");
  const oldWrite=vi.spyOn(client,"updateCloudPreferences");
  const save=vi.fn(async()=>true);
  const picker=(accounts=catalog.accounts)=>act(async()=>root.render(<AgentModelPicker
    fixedSource="oauth_google" lang="en" title="Google" cache={cache} client={client}
    accounts={accounts} target={catalog.effective_exec} version={catalog.catalog_revision}
    reading={false} failed={false} reload={vi.fn()} close={vi.fn()} save={save} saved={vi.fn()}/>));
  await picker();
  expect(document.querySelector(".user-source")).toBeNull();
  await click("gemini-plain");
  expect(button("Save").disabled).toBe(true);
  await click("High");
  await picker(catalog.accounts.filter(a=>a.id!=="oauth_google"));
  expect(button("Save").disabled).toBe(true);
  await picker();selected("High");await click("Save");
  expect(save.mock.calls).toEqual([[{account_id:"oauth_google",model:"gemini-plain",thinking:"high"}]]);
  expect(read.mock.calls.map(([id])=>id)).toEqual(["oauth_google"]);
  expect(oldWrite).not.toHaveBeenCalled();
});

it("separates equal model IDs by source and omits unsupported thinking",async()=>{
  const save=vi.spyOn(client,"updateExecutionAgent");
  const list=vi.spyOn(client,"executionAgents");
  await render();
  expect(host.textContent).toContain("gemini-fast");
  expect(host.textContent).toContain("Not adjustable");
  await open(3);
  expect(document.body.textContent).not.toMatch(/Follow platform|Restore default|Automatic|API Key|oauth_google/);
  expect(document.querySelector(".user-source")).toBeNull();
  await click("preview-fast");await click("Cancel");
  expect(save).not.toHaveBeenCalled();
  await open(4);await click("preview-fast");await click("Save");
  expect(save).toHaveBeenCalledWith({account_id:"key_east",model:"preview-fast"});
  expect(list.mock.invocationCallOrder.at(-1)).toBeGreaterThan(save.mock.invocationCallOrder[0]);
  expect(host.querySelectorAll(".cloud-agent")[4].textContent).toContain("preview-fast");
  expect(projection).toHaveBeenCalledTimes(1);
});

it("requires a single supported level, preserves drafts and uses only execution defaults",async()=>{
  const save=vi.spyOn(client,"updateExecutionAgent");
  const read=vi.spyOn(client,"cloudModels");
  await render();await open();
  await click("gemini-pro");selected("Low");
  await click("High");await click("High");selected("High");
  await click("gemini-plain");
  expect(button("Save").disabled).toBe(true);
  expect(document.querySelector(".user-model-levels [aria-pressed=true]")).toBeNull();
  await click("gemini-pro");selected("High");await click("Save");
  expect(save).toHaveBeenCalledWith(google);
  await open();selected("High");expect(read).toHaveBeenCalledTimes(2);
  await click("gemini-plain");await click("Low");await click("Save");
  expect(save).toHaveBeenLastCalledWith({...google,model:"gemini-plain",thinking:"low"});
});

it("rejects an old overview and distinguishes empty directories from loading failures",async()=>{
  client=createPreviewCloud("empty",()=>{}).api;
  vi.spyOn(client,"executionAgents").mockResolvedValueOnce(await client.listCloudAgents() as never);
  await render();
  expect(host.textContent).toContain("Could not load agents");
  expect(host.textContent).not.toContain("No agents available");
  await act(async()=>host.querySelector<HTMLButtonElement>(".secondary")!.click());
  expect(host.textContent).toContain("No agents available");
});

it("uses only the active Pai and chat directory, never infers a missing level",async()=>{
  const save=vi.fn(async(_value:CloudSelection)=>true);
  const list=vi.spyOn(client,"listCloudAgents");
  const globalWrite=vi.spyOn(client,"updateCloudPreferences");
  const read=vi.spyOn(client,"cloudModels").mockImplementation(async id=>({id,models:[
    {id:"gemini-pro",thinking:["low","medium","high"],chat_thinking:{state:"auto",value:"low"}},
    {id:"plain",thinking:["medium","high"],chat_thinking:{state:"provider_default"}},
    {id:"other",thinking:["low","off"],chat_thinking:{state:"auto",value:"off"},exec_thinking:{state:"auto",value:"low"}},
    {id:"unknown",thinking:["medium"],chat_thinking:{state:"unknown"}}
  ]}));
  await act(async()=>root.render(<ChatOverride botId="pai" lang="en" client={client} revision={0} save={save}/>));
  expect(list).toHaveBeenCalledWith(expect.anything(),"pai");
  expect(read).not.toHaveBeenCalled();
  await open();selected("Medium");expect(save).not.toHaveBeenCalled();
  await click("plain");expect(button("Save").disabled).toBe(true);
  await click("unknown");expect(button("Save").disabled).toBe(true);button("Retry");
  await click("other");selected("Off");await click("Save");
  expect(save).toHaveBeenCalledWith({...google,model:"other",thinking:"off"});
  expect(globalWrite).not.toHaveBeenCalled();
  expect(list).toHaveBeenCalledTimes(2);
});

it("never reselects a fallback when a level expires",async()=>{
  await client.updateExecutionAgent(google);
  vi.spyOn(client,"cloudModels").mockImplementation(async id=>({id,models:[{id:"gemini-pro",thinking:["low"],exec_thinking:{state:"auto",value:"low"}}]}));
  await render();await open();
  expect(button("Save").disabled).toBe(true);
  expect(button("Low").getAttribute("aria-pressed")).toBe("false");
  await click("Low");expect(button("Save").disabled).toBe(false);
});

it("ignores a late failed read on owner change and retries only against the current directory",async()=>{
  let reject!:()=>void;
  vi.spyOn(client,"cloudModels").mockImplementationOnce(()=>new Promise((_,fail)=>{reject=()=>fail(Error("old-owner"));}));
  await render();await open();
  client=createPreviewCloud("pool",()=>{}).api;
  const read=vi.spyOn(client,"cloudModels").mockResolvedValueOnce({id:"wrong",models:[{id:"wrong-model"}]});
  await render("another");await open();
  expect(document.body.textContent).not.toContain("wrong-model");
  await click("Retry");
  expect(read).toHaveBeenCalledWith("oauth_google",expect.anything(),true);
  await act(async()=>reject());
  await click("gemini-pro");
  expect(document.querySelector(".cloud-error")).toBeNull();
});

it("locks a pending write and revalidates a rejected choice without showing diagnostics",async()=>{
  let reject!:()=>void;
  vi.spyOn(client,"updateExecutionAgent").mockImplementationOnce(()=>new Promise((_,fail)=>{reject=()=>fail({code:"INVALID_CLOUD_SELECTION",message:"private"});}));
  const read=vi.spyOn(client,"cloudModels");
  await render();await open();await click("gemini-pro");await click("Save");
  expect([...document.querySelectorAll<HTMLButtonElement>("dialog button")].every(b=>b.disabled)).toBe(true);
  read.mockResolvedValueOnce({id:"oauth_google",models:[]});
  await act(async()=>reject());
  expect(read).toHaveBeenCalledWith("oauth_google",expect.anything(),true);
  expect(document.body.textContent).not.toContain("private");
  expect(button("Save").disabled).toBe(true);
  await click("Retry");selected("gemini-pro");await click("Save");
  expect(document.querySelector("dialog")).toBeNull();
});

it("marks stale preferences on read-back failure and recovers with the server selection",async()=>{
  await render();await open();
  await click("gemini-pro");
  const list=vi.spyOn(client,"executionAgents");
  list.mockRejectedValueOnce(new Error("private upstream details"));
  await click("Save");
  expect(host.textContent).toContain("Could not load agents");
  expect(host.textContent).not.toMatch(/private|gemini-pro|Follow platform/);
  await act(async()=>host.querySelector<HTMLButtonElement>(".secondary")!.click());
  expect(host.textContent).toContain("gemini-pro");
});

it("does not refresh another owner's projection when an old write completes",async()=>{
  let finish!:()=>void;
  vi.spyOn(client,"updateExecutionAgent").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
  await render();await open();await click("gemini-pro");await click("Save");
  client=createPreviewCloud("empty",()=>{}).api;
  await render("another");
  await act(async()=>finish());
  expect(host.textContent).toContain("No agents available");
  expect(projection).not.toHaveBeenCalled();
});

it("keeps a draft through a changed effective selection and demands confirmation",async()=>{
  const cache=new CloudDirectory();
  const view=(revision:number)=>act(async()=>root.render(<DirectoryContext.Provider value={cache}>
    <CloudModelSettings revision={revision} client={client} lang="en" onProjection={projection}/>
  </DirectoryContext.Provider>));
  await view(0);await open();await click("gemini-pro");await click("High");
  await client.updateExecutionAgent({...google,thinking:"low"});
  cache.expire();await view(1);
  selected("High");expect(button("Save").disabled).toBe(true);
  await click("Keep choice");expect(button("Save").disabled).toBe(false);
  client=createPreviewCloud("empty",()=>{}).api;
  cache.expire();await view(2);
  expect(button("Save").disabled).toBe(true);
  expect(document.body.textContent).not.toContain("gemini-pro");
});

it("691 omits fixed automatic off but never silently accepts a historical provider default",async()=>{
  const catalog=await client.executionAgents();
  const save=vi.spyOn(client,"updateExecutionAgent").mockResolvedValue();
  catalog.agents[0]={...catalog.agents[0],model:"gemini-pro",thinking:{state:"provider_default"}};
  vi.spyOn(client,"executionAgents").mockResolvedValue(catalog);
  vi.spyOn(client,"cloudModels").mockImplementation(async id=>({id,models:[
    {id:"gemini-pro",thinking:["low","high"],exec_thinking:{state:"auto",value:"low"}},
    {id:"fixed",exec_thinking:{state:"auto",value:"off"}}
  ]}));
  await render();await open();await click("gemini-pro");
  expect(button("Save").disabled).toBe(true);
  await click("fixed");await click("gemini-pro");
  expect(button("Save").disabled).toBe(true);
  await click("fixed");await click("Save");
  expect(save).toHaveBeenCalledWith({account_id:"oauth_google",model:"fixed"});
});

it("698 ignores out-of-order reads and keeps model health independent of switches",async()=>{
  const original=await client.executionAgents();
  let release!:()=>void;
  vi.spyOn(client,"executionAgents").mockImplementationOnce(()=>new Promise(resolve=>{release=()=>resolve(original);}))
    .mockResolvedValueOnce({...original,agents:original.agents.map((a,i)=>({...a,
      status:i===0?"unverified":"invalid",enabled:i===0,display_name:"Team"}))});
  await render();
  await render("one",1);
  await act(async()=>release());
  expect(host.querySelectorAll(".cloud-agent")).toHaveLength(original.agents.length);
  expect(host.querySelectorAll("[aria-checked=true]")).toHaveLength(1);
  expect(host.textContent).toContain("Could not verify");
  expect(host.textContent).toContain("Model unavailable");
  expect(host.textContent).not.toContain("Google");
});

it("698 serializes changes, rereads a 409 and never retries a rejected action",async()=>{
  const reads=vi.spyOn(client,"executionAgents");
  let reject!:()=>void;
  const write=vi.spyOn(client,"updateExecutionAgent").mockImplementationOnce(()=>new Promise((_,fail)=>{
    reject=()=>fail({status:409,code:"CLOUD_AGENT_CONFLICT",message:"sensitive"});
  }));
  await render();
  const makeDefault=host.querySelector<HTMLButtonElement>(".cloud-agent-default")!;
  await act(async()=>{makeDefault.click();makeDefault.click();});
  expect(makeDefault.disabled).toBe(true);
  expect(write.mock.calls).toEqual([[{account_id:"oauth_openai-codex",is_default:true}]]);
  await act(async()=>reject());
  expect(reads).toHaveBeenCalledTimes(2);
  expect(host.textContent).toContain("Agents changed");
  expect(host.textContent).not.toContain("sensitive");
  expect(write).toHaveBeenCalledTimes(1);
  await act(async()=>makeDefault.click());
  expect(host.querySelectorAll(".cloud-agent")[1].querySelector("small")).toBeTruthy();
});

it("698 preserves a draft while offline and blocks an unknown execution capability",async()=>{
  const save=vi.spyOn(client,"updateExecutionAgent");
  await render();await open();await click("gemini-pro");await click("High");
  await act(async()=>root.render(<CloudModelSettings key="one" revision={0} offline client={client} lang="en" onProjection={projection}/>));
  expect(button("Save").disabled).toBe(true);
  vi.spyOn(client,"cloudModels").mockResolvedValueOnce({id:"oauth_google",models:[{id:"gemini-pro",
    thinking:["high"],chat_thinking:{state:"auto",value:"high"},exec_thinking:{state:"unknown"}}]});
  await render("one",1);
  expect(button("Save").disabled).toBe(true);
  await click("Retry");selected("High");
  await click("Cancel");
  expect(save).not.toHaveBeenCalled();
});

it("698 rechecks a withdrawn source without a refresh loop or fallback",async()=>{
  const first=await client.executionAgents();
  const list=vi.spyOn(client,"executionAgents").mockResolvedValueOnce(first).mockResolvedValue({agents:[],all_disabled:false});
  const models=vi.spyOn(client,"cloudModels").mockRejectedValue({status:404,code:"CLOUD_ACCOUNT_NOT_FOUND"});
  await render();await open();
  expect(button("Save").disabled).toBe(true);
  expect(host.textContent).toContain("No agents available");
  expect(models).toHaveBeenCalledTimes(1);
  expect(list).toHaveBeenCalledTimes(2);
});

it("698 keeps a disabled row usable when the last active source disappears",async()=>{
  const {agents}=await client.executionAgents();
  vi.spyOn(client,"executionAgents").mockResolvedValue({all_disabled:false,agents:[{...agents[0],enabled:false,is_default:false}]});
  const write=vi.spyOn(client,"updateExecutionAgent");
  await render();
  const toggle=host.querySelector<HTMLButtonElement>("[role=switch]")!;
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  await act(async()=>toggle.click());
  expect(write.mock.calls).toEqual([[{account_id:"oauth_google",enabled:true}]]);
  expect(host.querySelector(".cloud-agent small")).toBeNull();
});
