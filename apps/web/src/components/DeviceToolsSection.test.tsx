// @vitest-environment jsdom
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import {createPreviewApi} from "../api/preview";
import {deviceChallenge,githubAuthorizationPage,type ToolLogin} from "../api/deviceTools";
import {ToastProvider} from "./Toast";
import {Modal, topDialog} from "./overlays";
import {DeviceToolsSection} from "./DeviceToolsSection";

let host: HTMLDivElement, root: Root;
beforeEach(()=>{
  vi.useFakeTimers();
  vi.stubGlobal("ResizeObserver",class{observe(){} disconnect(){}});
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const memory:Record<string,string>={};
  vi.stubGlobal("localStorage",{memory,getItem:(k:string)=>memory[k]??null,setItem:(k:string,v:string)=>{memory[k]=v;}});
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  host=document.createElement("div"); document.body.append(host); root=createRoot(host);
});
afterEach(()=>{
  act(()=>root.unmount()); host.remove(); vi.useRealTimers(); vi.unstubAllGlobals();
});

it.each(["node-cloud","node-mac"])("isolates and cancels a pending authorization on %s",async id=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id===id)!;
  const cancel=vi.spyOn(client,"cancelDeviceToolLogin");
  await act(async()=>root.render(<DeviceToolsSection node={node} client={client} lang="en"/>));
  const click=async(selector:string)=>act(async()=>document.querySelector<HTMLButtonElement>(selector)!.click());
  if(node.type==="cloud") {
    expect(host.textContent).toContain("@octocat"); await click(".device-tool button");
    expect((await client.listDeviceTools(id)).tools[0].logged_in).toBe(true);
    await click("dialog .danger");
  }
  await click(".device-tool button");
  expect(document.querySelector("dialog [data-mark=github]")).not.toBeNull();
  expect(document.querySelector("dialog a")?.getAttribute("href")).toBe(githubAuthorizationPage);
  expect(document.querySelector("dialog code")?.textContent).toBe("DEMO-1234");
  expect(JSON.stringify(localStorage)).not.toMatch(/login\/device|DEMO-1234/);
  await act(async()=>{window.dispatchEvent(new Event("pagehide"));});
  expect(cancel).toHaveBeenCalledTimes(1);
  expect(document.querySelector("dialog")).toBeNull();
  await click(".device-tool button");
  await act(async()=>vi.advanceTimersByTimeAsync(6000).then(()=>{}));
  expect(host.textContent).toContain("@octocat");
  expect(cancel).toHaveBeenCalledTimes(1);
  expect(JSON.stringify(localStorage)).not.toMatch(/login\/device|DEMO-1234/);
  const other=id==="node-cloud"?"node-mac":"node-cloud";
  expect((await client.listDeviceTools(other)).tools[0].logged_in).toBe(other==="node-cloud");
});

it("resumes the GitHub challenge once and closes without canceling the completed session",async()=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const get=client.getDeviceToolLogin.bind(client);
  const read=vi.spyOn(client,"getDeviceToolLogin").mockImplementation(async (node,id)=>{
    await get(node,id); await get(node,id);
    return {...await get(node,id),status:"succeeded"};
  });
  const cancel=vi.spyOn(client,"cancelDeviceToolLogin");
  await act(async()=>root.render(<DeviceToolsSection node={node} client={client} lang="en"/>));
  await act(async()=>host.querySelector<HTMLButtonElement>(".device-tool button")!.click());
  await act(async()=>{
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(1);
  });
  expect(read).toHaveBeenCalledOnce();
  expect(cancel).not.toHaveBeenCalled();
  expect(document.querySelector("dialog")).toBeNull();
  expect(host.textContent).toContain("@octocat");
});

it("cancels a delayed start on unmount, and refuses other origins and URL parameters",async()=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const session=await client.startDeviceToolLogin(node.node_id,"github");
  let resolve!:(value:ToolLogin)=>void;
  vi.spyOn(client,"startDeviceToolLogin").mockReturnValue(new Promise(done=>{resolve=done;}));
  const cancel=vi.spyOn(client,"cancelDeviceToolLogin");
  await act(async()=>root.render(<DeviceToolsSection node={node} client={client} lang="zh"/>));
  act(()=>host.querySelector<HTMLButtonElement>(".device-tool button")!.click());
  act(()=>root.render(null));
  await act(async()=>resolve(session));
  expect(cancel).toHaveBeenCalledWith(node.node_id,session.session_id);
  for(const url of ["https://example.org/login/device",githubAuthorizationPage+"?code=example"]) {
    expect(deviceChallenge({...session,auth_url:url})).toBeUndefined();
  }
});

it("adds a missing CLI, keeps the picker stable across refreshes and removes the tool",async()=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-linux")!;
  await act(async()=>root.render(<DeviceToolsSection node={{...node,online:true}} client={client} lang="zh"/>));
  expect(host.textContent).toContain("暂无第三方工具");
  expect(host.textContent).not.toContain("GitHub");
  expect(host.querySelector(".device-tool button")).toBeNull();
  expect(host.querySelector('[aria-label="第三方工具使用说明"]')).not.toBeNull();
  const click=(selector:string)=>act(async()=>document.querySelector<HTMLButtonElement>(selector)!.click());
  await click(".node-add-tool");
  const picker=document.querySelector("dialog");
  expect(picker?.textContent).toContain("GitHub");
  await act(async()=>root.render(<DeviceToolsSection node={{...node,online:true}} client={client} lang="zh"/>));
  expect(document.querySelector("dialog")).toBe(picker);
  await click("dialog .device-tool button");
  expect(host.textContent).toContain("未登录");
  await click(".tool-more");
  await click(".agent-menu .danger");
  await click("dialog .danger");
  expect(host.textContent).toContain("暂无第三方工具");
  expect(host.textContent).not.toContain("GitHub");
});

it("copies again inside a nested device dialog and recovers from clipboard denial", async()=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const writeText=vi.fn().mockRejectedValueOnce(new Error("denied"));
  vi.stubGlobal("navigator",{clipboard:{writeText}});
  await act(async()=>root.render(<ToastProvider lang="en"><Modal title="Device" close={()=>{}}>
    <DeviceToolsSection node={node} client={client} lang="en"/>
  </Modal></ToastProvider>));
  const click=(selector:string)=>act(async()=>document.querySelector<HTMLButtonElement>(selector)!.click());
  await click(".device-tool button");
  const button=".device-tool-code button";
  await click(button);
  expect(topDialog()?.querySelector(".toast [role=alert]")).toBeTruthy();
  await click(button);
  await act(async()=>vi.advanceTimersByTimeAsync(500).then(()=>{}));
  await click(button);
  expect(writeText.mock.calls).toEqual(Array(3).fill(["DEMO-1234"]));
  expect(document.querySelector(button)?.textContent?.trim()).toBe("Copy code");
  expect(document.querySelectorAll(".toast")).toHaveLength(1);
  expect(topDialog()?.querySelector(".toast")?.textContent).toBe("Copied");
  await click(".device-tool-modal button[aria-label=Close]");
  expect(topDialog()?.querySelector(".toast")?.textContent).toBe("Copied");
  await act(async()=>vi.advanceTimersByTimeAsync(3100).then(()=>{}));
  expect(document.querySelector(".toast")).toBeTruthy();
  await act(async()=>vi.advanceTimersByTimeAsync(200).then(()=>{}));
  expect(document.querySelector(".toast")).toBeNull();
});
