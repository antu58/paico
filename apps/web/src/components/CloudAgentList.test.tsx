// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import {CloudAgentList, type CloudAgentRow} from "./CloudAgentList";

const rows:CloudAgentRow[]=["OpenAI","OpenAI","Google","千问"].map((name,i)=>({
  name,id:String(i),enabled:i!==2,mark:null,model:"Model "+i
}));
const apply=vi.fn(), edit=vi.fn(), retry=vi.fn();
const host=document.createElement("div");
let root:ReturnType<typeof createRoot>;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  root=createRoot(host);
});
afterEach(async()=>{
  await act(async()=>root.unmount());
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});
function render(data:CloudAgentRow[]|undefined,defaultId="0",failed=false,busy=false){
  return act(async()=>root.render(<CloudAgentList lang="en" rows={data} defaultId={defaultId} failed={failed}
    busy={busy} edit={edit} retry={retry} apply={apply}/>));
}
const click=(button:HTMLButtonElement)=>act(async()=>button.click());
const toggle=(i:number)=>click(host.querySelectorAll<HTMLButtonElement>("[role=switch]")[i]);
const dialog=(text:string)=>[...document.querySelectorAll<HTMLButtonElement>("dialog button")].find(b=>b.textContent===text)!;

it("keeps duplicate names and disabled rows, using the exact source ID",async()=>{
  await render(rows);
  expect(host.querySelectorAll(".cloud-agent")).toHaveLength(4);
  expect(host.querySelectorAll(".cloud-agent-default")).toHaveLength(2);
  await click(host.querySelectorAll<HTMLButtonElement>(".cloud-agent-edit")[2]);
  expect(edit).toHaveBeenCalledWith("2");
  await click(host.querySelector<HTMLButtonElement>(".cloud-agent-default")!);
  expect(apply).toHaveBeenCalledWith(["0","1","3"],"1");
  await toggle(1);
  expect(apply).toHaveBeenLastCalledWith(["0","3"],"0");
  await render(rows,"0",false,true);
  await toggle(1);
  expect(apply).toHaveBeenCalledTimes(2);
  expect(host.querySelectorAll("[aria-checked=true]")).toHaveLength(3);
});

it("requires a replacement, cancels cleanly and submits both changes together",async()=>{
  await render(rows);
  await toggle(0);
  expect(dialog("Switch and disable").disabled).toBe(true);
  await click(dialog("千问"));
  await click(dialog("Cancel"));
  expect(apply).not.toHaveBeenCalled();
  await toggle(0);
  await click(dialog("OpenAI"));
  await click(dialog("Switch and disable"));
  expect(apply.mock.calls).toEqual([[["1","3"],"1"]]);
});

it("drops stale confirmation, asks about a single replacement and warns on the last agent",async()=>{
  await render(rows);
  await toggle(0);
  await click(dialog("千问"));
  await render(rows.slice(0,2));
  expect(document.querySelector("dialog")).toBeNull();
  await render(rows);
  expect(document.querySelector("dialog")).toBeNull();
  await render(rows.slice(0,2));
  await toggle(0);
  expect(document.querySelector("dialog")?.textContent).toContain("OpenAI will be the default");
  await click(dialog("Switch and disable"));
  await render([rows[1]],"1");
  await toggle(0);
  expect(document.querySelector("dialog")?.textContent).toContain("new tasks");
  await click(dialog("Disable"));
  await render([rows[2]],"");
  expect(host.textContent).toContain("Enable an agent");
  expect(host.querySelector("small")).toBeNull();
  await toggle(0);
  expect(apply.mock.calls).toEqual([[["1"],"1"],[[],undefined],[["2"],"2"]]);
});

it("distinguishes loading, no sources and a retryable failure",async()=>{
  await render(undefined);
  expect(host.textContent).toContain("Loading");
  await render([]);
  expect(host.textContent).toContain("No agents");
  await render(rows,"0",true);
  await toggle(2);
  expect(apply).not.toHaveBeenCalled();
  await click(host.querySelector<HTMLButtonElement>(".secondary")!);
  expect(retry).toHaveBeenCalledOnce();
});
