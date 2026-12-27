// @vitest-environment jsdom
import {act} from "react";
import {createRoot,type Root} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import {createPreviewApi} from "../api/preview";
import {deviceChallenge,githubAuthorizationPage,previewGithub,type ToolLogin} from "../api/deviceTools";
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

it.each([["DEVICE_TOOL_NETWORK","无法连接 GitHub"],["DEVICE_TOOL_RATE_LIMIT","请求过于频繁"],["DEVICE_TOOL_AUTH","授权失败"],["DEVICE_TOOL_NO_CODE","未发放设备码"]])("explains %s without retaining the code", async(error_code,message)=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const session=await client.startDeviceToolLogin(node.node_id,"github");
  vi.spyOn(client,"startDeviceToolLogin").mockResolvedValue(session);
  vi.spyOn(client,"getDeviceToolLogin").mockResolvedValue({...session,status:"failed",error_code});
  await act(async()=>root.render(<DeviceToolsSection node={node} client={client} lang="zh"/>));
  await act(async()=>host.querySelector<HTMLButtonElement>(".device-tool button")!.click());
  await act(async()=>vi.advanceTimersByTimeAsync(2000).then(()=>{}));
  expect(document.querySelector("dialog")?.textContent).toContain(message);
  expect(document.querySelector("dialog code")).toBeNull();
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

it.each(["snapshot","receipt"])("keeps the same session through offline, confirms on resume and succeeds once via %s",async source=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const session=await client.startDeviceToolLogin(node.node_id,"github");
  const start=vi.spyOn(client,"startDeviceToolLogin").mockResolvedValue(session);
  const cancel=vi.spyOn(client,"cancelDeviceToolLogin");
  let resolve!:(r:ToolLogin)=>void;
  const get=vi.spyOn(client,"getDeviceToolLogin").mockReturnValue(new Promise(done=>{resolve=done;}));
  const render=(online:boolean,loggedIn=false)=>act(async()=>root.render(<ToastProvider lang="zh">
    <DeviceToolsSection node={{...node,online,tools:loggedIn?[previewGithub("logged_in")]:node.tools}} client={client} lang="zh"/>
  </ToastProvider>));
  await render(true);
  await act(async()=>host.querySelector<HTMLButtonElement>(".device-tool button")!.click());
  await render(false);
  expect(document.querySelector("dialog")?.textContent).toContain("等待重新连接…");
  expect(document.querySelector("dialog code")).toBeNull();
  await render(true);
  await act(async()=>{
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(1);
  });
  expect(document.querySelector("dialog")?.textContent).toContain("正在确认授权…");
  expect(get).toHaveBeenCalledOnce();
  expect(get.mock.calls[0][1]).toBe(session.session_id);
  await render(false,source==="snapshot");
  if(source==="snapshot")expect(document.querySelector("dialog")).toBeNull();
  await act(async()=>resolve({...session,status:"completed",tools:[previewGithub("logged_in")]}));
  expect(document.querySelector("dialog")).toBeNull();
  await render(true,true);
  expect(document.querySelectorAll('.toast[data-tone="success"]')).toHaveLength(1);
  expect(document.body.textContent).toContain("GitHub 登录成功");
  expect(start).toHaveBeenCalledOnce();
  expect(cancel).not.toHaveBeenCalled();
});

it.each(["snapshot","cancel"])("rejects late cloud current after %s",async reason=>{
  const client=createPreviewApi(localStorage,0);
  const node=(await client.load()).nodes.find(n=>n.node_id==="node-mac")!;
  const session=await client.startDeviceToolLogin(node.node_id,"github");
  vi.spyOn(client,"startDeviceToolLogin").mockResolvedValue(session);
  let resolve!:(r:ToolLogin)=>void;
  vi.spyOn(client,"getDeviceToolLogin").mockReturnValue(new Promise(done=>{resolve=done;}));
  const render=(loggedIn=false)=>act(async()=>root.render(<DeviceToolsSection resume
    node={{...node,tools:loggedIn?[previewGithub("logged_in")]:node.tools}} client={client} lang="zh"/>));
  await render();
  if(reason==="cancel"){
    await act(async()=>host.querySelector<HTMLButtonElement>(".device-tool button")!.click());
    await act(async()=>document.querySelector<HTMLButtonElement>("dialog .modal-footer button")!.click());
  } else await render(true);
  await act(async()=>resolve(session));
  expect(document.querySelector("dialog")).toBeNull();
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
  expect(host.querySelector(".section-empty")).toBeNull();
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
  expect(host.querySelector(".section-empty")).toBeNull();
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
