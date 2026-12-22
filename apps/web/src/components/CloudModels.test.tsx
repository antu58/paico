// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createPreviewCloud } from "../api/previewCloud";
import { ChatOverride, CloudModelSettings } from "./CloudModels";
import type { CloudSelection } from "../api/cloudAgents";

const host=document.createElement("div");
let root:ReturnType<typeof createRoot>;
let client:ReturnType<typeof createPreviewCloud>["api"];
const follow="Follow platform recommendation";
const google={account_id:"oauth_google",model:"gemini-pro",thinking:"high"};
const projection=vi.fn();
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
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

it("distinguishes equal model IDs, cancels drafts, and reads the effective execution selection after PATCH",async()=>{
  const save=vi.spyOn(client,"updateCloudPreferences");
  const list=vi.spyOn(client,"listCloudAgents");
  await render();
  expect(host.textContent).toContain(follow);
  expect(host.textContent).not.toContain("Chat model");
  await open();
  selected(follow);
  await click("preview-fastStudio");
  await click("Cancel");
  expect(save).not.toHaveBeenCalled();
  await open();
  await click("preview-fastEast");
  expect(document.body.textContent).toContain("Not supported");
  await click("Save");
  expect(save).toHaveBeenCalledWith({exec:{account_id:"key_east",model:"preview-fast"}});
  expect(list.mock.invocationCallOrder.at(-1)).toBeGreaterThan(save.mock.invocationCallOrder[0]);
  expect(host.textContent).toContain("preview-fast · East");
  expect(host.querySelectorAll<HTMLButtonElement>(".cloud-choice")[1].disabled).toBe(true);
  await open();
  selected("preview-fastEast");
  await click(follow);
  await click("Save");
  expect(save).toHaveBeenLastCalledWith({exec:null});
  expect(host.textContent).toContain(follow);
  expect(projection).toHaveBeenCalledTimes(2);
});

it("retains level drafts across A–B–A, refreshes every open, and omits unsupported or default levels",async()=>{
  const save=vi.spyOn(client,"updateCloudPreferences");
  const read=vi.spyOn(client,"cloudModels");
  await render();await open();
  await click("gemini-pro");await click("High");await click("openai-codex-fast");await click("gemini-pro");
  selected("High");await click("Save");
  expect(save).toHaveBeenCalledWith({exec:google});
  read.mockClear();
  await open();
  expect(read.mock.calls.map(([id])=>id)).toContain("oauth_google");
  selected("High");await click("Default");await click("Save");
  expect(save).toHaveBeenLastCalledWith({exec:{account_id:"oauth_google",model:"gemini-pro"}});
  await open();await click("openai-codex-fast");await click("Save");
  expect(save).toHaveBeenLastCalledWith({exec:{account_id:"oauth_openai-codex",model:"openai-codex-fast"}});
});

it.each(["empty","unconfigured"] as const)("does not invent a recommendation or offer credentials (%s)",async scenario=>{
  client=createPreviewCloud(scenario,()=>{}).api;
  await render();await open();
  expect(host.textContent).toContain("No platform recommendation");
  expect(document.body.textContent).not.toMatch(/API key|Add account|Sign in/i);
  expect(button("Save").disabled).toBe(true);
  if(scenario==="empty"){
    expect(document.body.textContent).toContain("No models available");
    await click("Retry");
    expect(button("Save").disabled).toBe(true);
  }else{
    await click("gemini-pro");expect(button("Save").disabled).toBe(false);
  }
});

it.each([true,false])("blocks a missing model or unsupported level until corrected (%s)",async missing=>{
  await client.updateCloudPreferences({exec:google});
  vi.spyOn(client,"cloudModels").mockImplementation(async id=>({id,models:id==="oauth_google"?[{id:missing?"new":"gemini-pro",thinking:["low"]}]:[]}));
  await render();await open();
  expect(document.body.textContent).toContain(missing?"Model unavailable":"Thinking level unavailable");
  expect(button("Save").disabled).toBe(true);
  await click(missing?"new":"Low");
  expect(button("Save").disabled).toBe(false);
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
  await click("openai-codex-fast");await click("Save");
  expect(document.querySelector("dialog")).toBeNull();
});

it("saves chat only via the active Pai and clears its override",async()=>{
  const save=vi.fn(async(_value:CloudSelection|null)=>true);
  const globalWrite=vi.spyOn(client,"updateCloudPreferences");
  const chat=(value?:CloudSelection)=>act(async()=>root.render(<ChatOverride title="This Pai" lang="en" client={client} value={value} revision={0} save={save}/>));
  await chat();await open();await click("gemini-pro");await click("High");await click("Save");
  expect(save).toHaveBeenCalledWith(google);
  await chat(google);await open();await click(follow);await click("Save");
  expect(save).toHaveBeenLastCalledWith(null);
  expect(globalWrite).not.toHaveBeenCalled();
});

it("hides stale preferences on read-back failure and recovers with the server selection",async()=>{
  await render();await open();
  await click("gemini-pro");
  const list=vi.spyOn(client,"listCloudAgents");
  list.mockRejectedValueOnce(new Error("private upstream details"));
  await click("Save");
  expect(host.textContent).toContain("Failed to load models");
  expect(host.textContent).not.toMatch(/private|gemini-pro|Follow platform/);
  const updated=await client.listCloudAgents();
  list.mockResolvedValueOnce({...updated,exec:{account_id:"oauth_openai-codex",model:"openai-codex-fast"}});
  await act(async()=>host.querySelector<HTMLButtonElement>(".cloud-error button")!.click());
  expect(host.textContent).toContain("openai-codex-fast");
});

it("does not refresh another owner's projection when an old write completes",async()=>{
  let finish!:()=>void;
  vi.spyOn(client,"updateCloudPreferences").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
  await render();await open();await click("gemini-pro");await click("Save");
  client=createPreviewCloud("empty",()=>{}).api;
  await render("another");
  await act(async()=>finish());
  expect(host.textContent).toContain("No platform recommendation");
  expect(projection).not.toHaveBeenCalled();
});

it("invalidates a draft when a listing changes while the picker is open",async()=>{
  await render();await open();await click("gemini-pro");await click("High");
  let complete!:()=>void;
  vi.spyOn(client,"cloudModels").mockImplementationOnce(id=>new Promise(resolve=>{complete=()=>resolve({id,models:[{id:"obsolete"}]});}));
  await render("one",1);
  expect(button("Save").disabled).toBe(true);
  vi.spyOn(client,"listCloudAgents").mockResolvedValueOnce({accounts:[],chat:null,exec:null,exec_inherited:false});
  await render("one",2);
  await act(async()=>complete());
  expect(document.body.textContent).not.toMatch(/obsolete|gemini-pro/);
  expect(button("Save").disabled).toBe(true);
});
