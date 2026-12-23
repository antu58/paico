// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DesktopHostSetup, FirstPai, HostGuide, HostWaiting } from "./HostSetup";
import { PaiMemoryDialog } from "./PaiHost";
import { Server } from "lucide-react";
import { HostActionRow } from "./HostExtensions";
import { fixtureHosts } from "../hostFixture";
import { api } from "../api";
import type { Node } from "../api/models";

const toolboxStatus = vi.hoisted(() => vi.fn());
vi.mock("../desktop", () => ({ desktop: {isDesktop: true, toolboxStatus} }));
let root: Root;
const options = {theme: "light", lang: "zh"} as const;
const button = (text: string) => [...document.querySelectorAll("button")].find(b => b.textContent === text)!;
const click = (text: string) => act(async () => button(text).click());
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function() { this.open = true; };
  HTMLDialogElement.prototype.close = function() { this.open = false; };
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("keeps the guide on refresh failure, without leaking diagnostics or adding a third option", async () => {
  const refresh = vi.fn().mockRejectedValueOnce(Error("private")).mockResolvedValue(undefined);
  const download = vi.fn();
  act(() => root.render(<HostGuide {...options} refresh={refresh} download={download}/>));
  const choices = document.querySelectorAll<HTMLButtonElement>(".host-options button");
  expect(choices).toHaveLength(2);
  for (const [i, detail] of ["打开内置工具箱", "终端"].entries()) {
    act(() => choices[i].click());
    const modal = document.querySelector("dialog")!;
    expect(modal.textContent).toContain(detail);
    if (!i) await click("打开官网下载页");
    else expect(modal.textContent).not.toContain("打开官网下载页");
    const check = modal.querySelector<HTMLButtonElement>("footer button")!;
    await act(async () => check.click());
    if (!i) {
      expect(modal.querySelector("[role=alert]")?.textContent).toContain("刷新失败");
      expect(modal.textContent).not.toContain("private");
      await act(async () => check.click());
    }
    expect(modal.querySelector("[role=alert]")).toBeNull();
    act(() => modal.querySelector<HTMLButtonElement>("header button")!.click());
  }
  expect(refresh).toHaveBeenCalledTimes(3);
  expect(download).toHaveBeenCalledOnce();
});

it.each([true,false])("groups a granted third choice without leaving a gap on revocation, desktop=%s",desktop=>{
  const sync=fixtureHosts({nodes:[],bots:[]});
  const action=vi.fn();
  const Entry=()=> <HostActionRow icon={Server} title="Test" subtitle="Details" onClick={action}/>;
  const draw=(entry?:()=>React.ReactElement|null)=>{
    const props={...options,refresh:vi.fn(),extensions:{sync,registered:{"host.acquire":entry}}};
    act(()=>root.render(desktop ? <HostWaiting {...props} status="connecting"/> : <HostGuide {...props}/>));
  };
  const rows=()=>[...document.querySelectorAll<HTMLButtonElement>(".host-options > .host-action-row")];
  const initial=desktop ? 0 : 2;
  draw(Entry);
  expect(rows()).toHaveLength(initial);
  const base=sync.confirmed!;
  act(()=>sync.begin().publish({...base,onboarding:{...base.onboarding,extensions:{...base.onboarding.extensions,host_acquisition:true}}}));
  expect(rows()).toHaveLength(3);
  expect(rows()[2].querySelector("small")?.textContent).toBe("Details");
  act(()=>rows()[2].click());
  expect(action).toHaveBeenCalledOnce();
  draw(()=>null);
  expect(rows()).toHaveLength(initial);
  draw();
  expect(rows()).toHaveLength(initial);
  draw(Entry);
  act(()=>sync.connection(false));
  expect(rows()).toHaveLength(initial);
});

it("does not offer first creation or local skip during unresolved or unavailable states", () => {
  for (const status of ["loading","failed","offline","disabled","attached"] as const) {
    act(() => root.render(<HostWaiting {...options} status={status} refresh={vi.fn()}/>));
    expect(document.querySelector("input")).toBeNull();
    expect(document.querySelectorAll("button").length).toBe(status === "loading" ? 0 : 1);
  }
});

it("accepts a name without customization, prevents duplicate submission, and drops the old draft when the target changes", async () => {
  const create = vi.fn().mockRejectedValueOnce(Error()).mockResolvedValue(undefined);
  const draw = (scope: string) => act(() => root.render(<FirstPai {...options} scope={scope} device="NAS" create={create}/>));
  draw("a");
  const preview=()=>document.querySelector<HTMLImageElement>(".member-avatar-button img")!.src;
  expect(preview()).toMatch(/jelly-avatar\/first-pai\.png$/);
  act(()=>document.querySelector<HTMLButtonElement>(".member-avatar-button")!.click());
  expect(document.querySelector("iframe")?.src).toMatch(/jelly-avatar\/editor\.html$/);
  act(()=>document.querySelector<HTMLButtonElement>("dialog header button")!.click());
  expect(preview()).toMatch(/jelly-avatar\/first-pai\.png$/);
  expect(document.querySelectorAll("input")).toHaveLength(1);
  const input = document.querySelector("input")!;
  expect(input.value).toBe("");
  const enter = (value: string) => act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(input,value);
    input.dispatchEvent(new Event("input", {bubbles: true}));
  });
  enter("  ");
  expect(button("创建派派").disabled).toBe(true);
  enter("  星辉  ");
  await click("创建派派");
  expect(input.value).toBe("  星辉  ");
  expect(create).toHaveBeenCalledWith("星辉", undefined);
  await click("创建派派");
  expect(button("正在创建…").disabled).toBe(true);
  await click("正在创建…");
  expect(create).toHaveBeenCalledTimes(2);
  draw("b");
  expect(document.querySelector("input")!.value).toBe("");
  expect(document.body.textContent).not.toMatch(/艾拉|Ella/);
});

it("keeps a restored name locked until the outstanding creation settles", async () => {
  const create=vi.fn();
  const png="iVBORw0KGgoAAAANSUhEUgAAAIAAAACA" + "A".repeat(80);
  act(()=>root.render(<FirstPai {...options} scope="a" device="NAS" locked initialName="小禾"
    initialAvatar={"jelly:1:6068DE:8:-3300:-1600:"+png} create={create}/>));
  expect(document.querySelector<HTMLImageElement>(".member-avatar-button img")?.src).toBe("data:image/png;base64,"+png);
  const input=document.querySelector("input")!;
  expect(input.value).toBe("小禾");
  expect(input.disabled).toBe(true);
  await click("正在创建…");
  expect(create).not.toHaveBeenCalled();
});

it("uses the managed local catalog, resumes on sign-in and only offers an explicitly supplied skip", async () => {
  const node: Node = {node_id:"test", name:"Mac", agents:[], type:"device", online:true, local:true, owned:true,
    device_type:"desktop", supports_agents:true, supports_terminal:true};
  const row = {managed:true, engine:"codex", runnable:false, found:false, status:"not_installed"};
  toolboxStatus.mockResolvedValueOnce([row, {...row,engine:"custom",managed:false}])
    .mockResolvedValueOnce([{...row,found:true,status:"needs_login"}]);
  const install = vi.spyOn(api, "manageNodeCLI").mockResolvedValue(undefined);
  const skip = vi.fn();
  const draw = (optional: boolean) => act(async () => root.render(<DesktopHostSetup {...options} node={node}
    user="test" toggle={vi.fn()} refresh={vi.fn()} skip={optional ? skip : undefined}/>));
  await draw(false);
  expect(document.body.textContent).not.toMatch(/跳过|工作文件夹|custom/);
  expect(document.querySelector(".host-agent-mark [data-mark=chatgpt]")).not.toBeNull();
  expect(document.body.textContent).toContain("启用至少一个支持对话的智能体");
  expect(button("启用").title).toBe("启用 Codex");
  await click("启用");
  expect(install).toHaveBeenCalledWith("test","codex","install");
  act(() => root.render(null));
  await draw(true);
  expect(button("登录").disabled).toBe(false);
  await click("跳过，先远程使用");
  expect(skip).toHaveBeenCalledOnce();
});

it("keeps a neutral visual slot for a managed engine without a local mark",async()=>{
  toolboxStatus.mockResolvedValueOnce([{engine:"custom",managed:true,status:"not_installed"}]);
  const node:Node={node_id:"test",name:"Mac",agents:[],type:"device",device_type:"desktop",online:true,local:true,owned:true,supports_agents:true};
  await act(async()=>root.render(<DesktopHostSetup {...options} node={node} user="test" toggle={vi.fn()} refresh={vi.fn()}/>));
  expect(document.querySelector(".host-agent-mark[aria-hidden=true] svg")).not.toBeNull();
  expect(button("启用").disabled).toBe(false);
});

let sequence = 0;
function grant() {
  const controller = new AbortController();
  return {controller, lease:{bot:"b".repeat(32), node:"desk", revision:"r1", epoch:1,
    generation:++sequence, signal:controller.signal}};
}

it("unmounts memory on disconnect, invalidates old reads across moves and discards plaintext on close", async () => {
  const write = vi.fn();
  vi.stubGlobal("localStorage", {setItem: write});
  vi.stubGlobal("sessionStorage", {setItem: write});
  let finish!: (text: string) => void;
  let old!: AbortSignal;
  const read = vi.fn((_,signal: AbortSignal) => new Promise<string>(resolve => { old = signal; finish = resolve; }));
  const draw = (scope: string, online: boolean | undefined) => act(async () => root.render(
    <PaiMemoryDialog lease={scope ? grant().lease : undefined} lang="en" device="Studio" online={online} read={read} close={vi.fn()}/>
  ));
  const body = () => document.body.textContent;
  await draw("", true);
  await draw("target", undefined);
  expect(read).not.toHaveBeenCalled();
  await draw("target", true);
  const late = finish, previous = old;
  await draw("new owner", true);
  expect(previous.aborted).toBe(true);
  await act(async () => finish("Only here"));
  await act(async () => late("stale text"));
  expect(body()).toContain("Only here");
  expect(body()).not.toContain("stale text");
  await draw("new owner", false);
  expect(body()).not.toContain("Only here");
  expect(body()).toContain("offline");
  await draw("new owner", true);
  expect(body()).not.toContain("Only here");
  await act(async () => finish("new memory"));
  await draw("different account", true);
  expect(body()).not.toContain("new memory");
  act(() => root.render(null));
  expect(old.aborted).toBe(true);
  await act(async () => finish("after close"));
  expect(body()).not.toContain("after close");
  expect(write).not.toHaveBeenCalled();
});

it("handles a failed live read and an empty retry without exposing error details", async () => {
  const read = vi.fn().mockRejectedValueOnce(Error("private")).mockResolvedValue("");
  await act(async () => root.render(<PaiMemoryDialog lease={grant().lease} lang="zh" device="NAS" online read={read} close={vi.fn()}/>));
  expect(document.body.textContent).not.toContain("private");
  await click("重试");
  expect(document.body.textContent).toContain("还没有长期记忆");
});

it("clears visible text and errors on revocation, without waiting for a parent refresh", async () => {
  for (const fail of [false,true]) {
    const {controller,lease}=grant();
    const read=vi.fn(async () => { if (fail) throw Error(); return "only until revoked"; });
    await act(async () => root.render(<PaiMemoryDialog lease={lease} lang="en" device="Office" online read={read} close={vi.fn()}/>));
    expect(document.body.textContent).toContain(fail ? "Retry" : "only until revoked");
    act(() => controller.abort());
    expect(document.body.textContent).toContain("currently unavailable");
    expect(document.body.textContent).not.toMatch(/Retry|only until revoked/);
  }
});
