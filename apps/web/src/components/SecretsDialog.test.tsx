// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect,it,vi } from "vitest";
import { previewSecrets } from "../api/secrets";
import { SecretsDialog } from "./SecretsDialog";

it("uses write-only values, edits grants and confirms disabling and deletion",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  const host=document.createElement("div");
  document.body.append(host);
  const root=createRoot(host);
  const client=previewSecrets();
  const top=()=>[...document.querySelectorAll<HTMLDialogElement>("dialog[open]")].at(-1)!;
  const click=async(label:string)=>{
    const b=[...top().querySelectorAll("button")].find(b=>b.textContent?.includes(label))!;
    expect(b).toBeTruthy();await act(async()=>b.click());
  };
  const fill=async(index:number,text:string)=>{
    const field=top().querySelectorAll("input")[index];
    await act(async()=>{
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(field,text);
      field.dispatchEvent(new Event("input",{bubbles:true}));
    });
  };
  const check=async(index:number)=>act(async()=>top().querySelectorAll<HTMLInputElement>("input[type=checkbox]")[index].click());
  try {
    await act(async()=>root.render(<SecretsDialog client={client} lang="en" bots={[{bot_id:"one",name:"Tester"}]} close={()=>{}}/>));
    await click("New secret");
    await fill(0,"Release");await fill(1,"sign");await fill(2,"TEST_VAR");await fill(3,"demo-fixture");
    await check(1);await click("Save");
    expect(top().textContent).toContain("1 authorized");
    expect(JSON.stringify(await client.list())).not.toContain("demo-fixture");
    await click("Release");
    expect(top().querySelector<HTMLInputElement>("input[type=password]")?.value).toBe("");
    await fill(3,"other-fixture");await check(0);await click("Save");
    expect((await client.list())[0].enabled).toBe(true);
    await click("Disable secret");
    expect((await client.list())[0]).toMatchObject({version:2,enabled:false});
    await click("Release");await click("Delete");
    await click("Delete secret");
    expect(await client.list()).toHaveLength(0);
  } finally {act(()=>root.unmount());host.remove();vi.unstubAllGlobals();}
});
