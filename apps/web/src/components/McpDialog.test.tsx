// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { previewMcp } from "../api/previewMcp";
import { McpDialog } from "./McpDialog";

afterEach(()=>vi.unstubAllGlobals());
async function mount() {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  const root=createRoot(document.createElement("div"));
  const client=previewMcp();
  const render=async(key:string)=>act(async()=>root.render(<McpDialog key={key} client={client} lang="en" close={()=>{}}/>));
  const click=async(text:string)=>{
    const button=[...document.querySelectorAll("dialog[open] button")].find(b=>b.textContent===text);
    expect(!!button).toBe(true);
    await act(async()=>(button as HTMLButtonElement).click());
  };
  const fill=async(index:number,value:string)=>{
    const field=document.querySelectorAll("input")[index];
    await act(async()=>{
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(field,value);
      field.dispatchEvent(new Event("input",{bubbles:true}));
    });
  };
  return {client,render,click,fill,unmount:()=>act(()=>root.unmount())};
}

it("blocks invalid names, blank replacement values and oversized bodies before sending",async()=>{
  const {client,render,click,fill,unmount}=await mount();
  try {
    await render("one");
    await click("Add server");
    await fill(0,"中".repeat(81));
    await fill(1,"https://example.org/mcp");
    await click("Save");
    const alert=()=>document.querySelector("[role=alert]")?.textContent;
    expect(alert()).toContain("1–80");
    await fill(0,"中".repeat(80));
    await click("Add header");
    await click("Save");
    expect(alert()).toContain("header");
    for (let i=0;i<4;i++) {
      if (i) await click("Add header");
      await fill(2+i*2,"X-"+i);
      await fill(3+i*2,crypto.randomUUID().repeat(113));
    }
    await click("Save");
    expect(alert()).toContain("16 KiB");
    expect(await client.list()).toHaveLength(0);
    await fill(1,"https://example.org/other");
    expect(document.querySelectorAll("input[type=password]")).toHaveLength(0);
    await click("Save");
    expect(await client.list()).toHaveLength(1);
  } finally {unmount();}
});

it("drops an old account response and retries list failures without rendering diagnostics",async()=>{
  const {client,render,click,unmount}=await mount();
  try {
    let reject!:(error:Error)=>void;
    const list=vi.spyOn(client,"list").mockImplementationOnce(()=>new Promise((_,fail)=>{reject=fail;}))
      .mockRejectedValueOnce({status:403,message:"private-upstream-diagnostic"});
    await render("previous");
    await render("new");
    await act(async()=>reject(Error("late")));
    expect(document.querySelector("[role=alert]")?.textContent).toContain("cannot manage");
    expect(document.body.textContent).not.toContain("private-upstream-diagnostic");
    await click("Retry");
    expect(document.body.textContent).toContain("No MCP servers yet");
    expect(list).toHaveBeenCalledTimes(3);
  } finally {unmount();}
});

it("does not re-enable stale actions when a conflict reload goes offline",async()=>{
  const {client,render,click,fill,unmount}=await mount();
  try {
    const row=await client.create({name:"Demo",url:"https://example.org",enabled:true});
    await render("one");
    await act(async()=>document.querySelector<HTMLButtonElement>(".mcp-row button")!.click());
    await click("Edit");
    await fill(0,"Local");
    await client.update(row.id,{expected_version:1,name:"Elsewhere"});
    await click("Save");
    vi.spyOn(client,"list").mockRejectedValueOnce(new TypeError());
    await click("Reload");
    expect(document.body.textContent).not.toContain("Delete");
    await click("Retry");
    expect(document.querySelector(".modal-title h2")?.textContent).toBe("Elsewhere");
  } finally {unmount();}
});
