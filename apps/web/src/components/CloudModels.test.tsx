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
const open=()=>act(async()=>host.querySelector<HTMLButtonElement>(".cloud-choice")!.click());
function button(text:string){
  const element=[...document.querySelectorAll<HTMLButtonElement>("dialog button")].find(b=>b.textContent===text);
  expect(element,text).toBeDefined();
  return element!;
}
const click=(text:string)=>act(async()=>button(text).click());
const selected=(text:string)=>expect(button(text).getAttribute("aria-pressed")).toBe("true");

const switchTo=async(name:string)=>{
  await act(async()=>document.querySelector<HTMLButtonElement>(".user-source")!.click());
  await click(name);
};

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

it("separates equal model IDs by safe name and omits unsupported thinking",async()=>{
  const save=vi.spyOn(client,"updateCloudPreferences");
  const list=vi.spyOn(client,"listCloudAgents");
  await render();
  expect(host.textContent).toContain("Google · gemini-fast");
  expect(host.textContent).toContain("Not adjustable");
  await open();
  expect(document.body.textContent).not.toMatch(/Follow platform|Restore default|Automatic|API Key|oauth_google/);
  await switchTo("Studio");await click("preview-fast");await click("Cancel");
  expect(save).not.toHaveBeenCalled();
  await open();await switchTo("East");await click("preview-fast");await click("Save");
  expect(save).toHaveBeenCalledWith({exec:{account_id:"key_east",model:"preview-fast"}});
  expect(list.mock.invocationCallOrder.at(-1)).toBeGreaterThan(save.mock.invocationCallOrder[0]);
  expect(host.textContent).toContain("East · preview-fast");
  expect(host.querySelector(".service-mark")).toBeNull();
  expect(projection).toHaveBeenCalledTimes(1);
});

it("requires a single supported level, preserves drafts and uses only execution defaults",async()=>{
  const save=vi.spyOn(client,"updateCloudPreferences");
  const read=vi.spyOn(client,"cloudModels");
  await render();await open();
  await click("gemini-pro");selected("Low");
  await click("High");await click("High");selected("High");
  await click("gemini-plain");
  expect(button("Save").disabled).toBe(true);
  expect(document.querySelector(".user-model-levels [aria-pressed=true]")).toBeNull();
  await click("gemini-pro");selected("High");await click("Save");
  expect(save).toHaveBeenCalledWith({exec:google});
  await open();selected("High");expect(read).toHaveBeenCalledTimes(1);
  await click("gemini-plain");await click("Low");await click("Save");
  expect(save).toHaveBeenLastCalledWith({exec:{...google,model:"gemini-plain",thinking:"low"}});
});

it.each(["empty","unconfigured"] as const)("does not invent an effective model (%s)",async scenario=>{
  client=createPreviewCloud(scenario,()=>{}).api;
  await render();await open();
  expect(host.textContent).toContain("No models available");
  expect(button("Save").disabled).toBe(true);
  if(scenario==="empty"){
    await click("Retry");expect(button("Save").disabled).toBe(true);
  }else{
    await switchTo("Google");await click("gemini-pro");expect(button("Save").disabled).toBe(false);
  }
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
  await client.updateCloudPreferences({exec:google});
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
  vi.spyOn(client,"updateCloudPreferences").mockImplementationOnce(()=>new Promise((_,fail)=>{reject=()=>fail({code:"INVALID_CLOUD_SELECTION",message:"private"});}));
  const read=vi.spyOn(client,"cloudModels");
  await render();await open();await click("gemini-pro");await click("Save");
  expect([...document.querySelectorAll<HTMLButtonElement>("dialog button")].every(b=>b.disabled)).toBe(true);
  read.mockResolvedValueOnce({id:"oauth_google",models:[]});
  await act(async()=>reject());
  expect(read).toHaveBeenCalledWith("oauth_google",expect.anything(),true);
  expect(document.body.textContent).not.toContain("private");
  expect(button("Save").disabled).toBe(true);
  await switchTo("OpenAI");await click("openai-codex-fast");await click("Save");
  expect(document.querySelector("dialog")).toBeNull();
});

it("marks stale preferences on read-back failure and recovers with the server selection",async()=>{
  await render();await open();
  await click("gemini-pro");
  const list=vi.spyOn(client,"listCloudAgents");
  list.mockRejectedValueOnce(new Error("private upstream details"));
  await click("Save");
  expect(host.textContent).toContain("Could not verify");
  expect(host.textContent).not.toMatch(/private|gemini-pro|Follow platform/);
  const updated=await client.listCloudAgents();
  list.mockResolvedValueOnce({...updated,effective_exec:{...updated.effective_exec!,model:"openai-codex-fast"}});
  await open();
  expect(host.textContent).toContain("openai-codex-fast");
});

it("does not refresh another owner's projection when an old write completes",async()=>{
  let finish!:()=>void;
  vi.spyOn(client,"updateCloudPreferences").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
  await render();await open();await click("gemini-pro");await click("Save");
  client=createPreviewCloud("empty",()=>{}).api;
  await render("another");
  await act(async()=>finish());
  expect(host.textContent).toContain("No models available");
  expect(projection).not.toHaveBeenCalled();
});

it("keeps a draft through a changed effective selection and demands confirmation",async()=>{
  const cache=new CloudDirectory();
  const view=(revision:number)=>act(async()=>root.render(<DirectoryContext.Provider value={cache}>
    <CloudModelSettings revision={revision} client={client} lang="en" onProjection={projection}/>
  </DirectoryContext.Provider>));
  await view(0);await open();await click("gemini-pro");await click("High");
  await client.updateCloudPreferences({exec:{...google,thinking:"low"}});
  cache.expire();await view(1);
  selected("High");expect(button("Save").disabled).toBe(true);
  await click("Keep choice");expect(button("Save").disabled).toBe(false);
  client=createPreviewCloud("empty",()=>{}).api;
  cache.expire();await view(2);
  expect(button("Save").disabled).toBe(true);
  expect(document.body.textContent).not.toContain("gemini-pro");
});

it("691 omits fixed automatic off but never silently accepts a historical provider default",async()=>{
  const catalog=await client.listCloudAgents();
  const save=vi.spyOn(client,"updateCloudPreferences").mockResolvedValue();
  vi.spyOn(client,"listCloudAgents").mockResolvedValue({...catalog,effective_exec:{
    ...catalog.effective_exec!,model:"gemini-pro",thinking:{state:"provider_default"}}});
  vi.spyOn(client,"cloudModels").mockImplementation(async id=>({id,models:[
    {id:"gemini-pro",thinking:["low","high"],exec_thinking:{state:"auto",value:"low"}},
    {id:"fixed",exec_thinking:{state:"auto",value:"off"}}
  ]}));
  await render();await open();await click("gemini-pro");
  expect(button("Save").disabled).toBe(true);
  await click("fixed");await click("gemini-pro");
  expect(button("Save").disabled).toBe(true);
  await click("fixed");await click("Save");
  expect(save).toHaveBeenCalledWith({exec:{account_id:"oauth_google",model:"fixed"}});
});
