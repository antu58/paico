// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DesktopHostSetup, HostGuide, HostWaiting } from "./HostSetup";
import { HostProfile } from "./HostProfile";
import { HostSync } from "../api/hostSync";
import { decodeHosts } from "../api/hostSnapshot";
import vectors from "../../../../packages/protocol/testdata/host-v1/http.json";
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

it("offers setup instructions and downloads without a manual refresh", async () => {
  const download = vi.fn();
  act(() => root.render(<HostGuide {...options} download={download}/>));
  const choices = document.querySelectorAll<HTMLButtonElement>(".host-options button");
  expect(choices).toHaveLength(2);
  for (const [i, detail] of ["打开内置工具箱", "终端"].entries()) {
    act(() => choices[i].click());
    const modal = document.querySelector("dialog")!;
    expect(modal.textContent).toContain(detail);
    if (!i) await click("打开官网下载页");
    else expect(modal.textContent).not.toContain("打开官网下载页");
    expect(modal.textContent).not.toMatch(/刷新状态|再次刷新/);
    act(() => modal.querySelector<HTMLButtonElement>("header button")!.click());
  }
  expect(document.querySelector(".host-refresh")).toBeNull();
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
    expect(document.querySelectorAll("button").length).toBe(status === "failed" ? 1 : 0);
  }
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

it("renders only a scoped summary date or explicit null, clearing it on disconnect and revocation",()=>{
  const sync=new HostSync();
  vi.spyOn(api,"hosts","get").mockImplementation(()=>sync);
  const read=vi.spyOn(api,"readHostMemory");
  const state=decodeHosts(vectors.complete.body);
  sync.connection(true);
  sync.begin().publish(state);
  const draw=(memory_updated_at?:string|null)=>act(()=>{
    const body=structuredClone(vectors.complete.body);
    Object.assign(body.bots[0],{memory_updated_at});
    sync.begin().publish(decodeHosts(body));
    root.render(<HostProfile id={state.bots[0].id} lang="zh"/>);
  });
  draw();
  const text=()=>document.querySelector(".host-origin:nth-child(2)")!.textContent;
  expect(text()).toContain("暂不可用");
  draw(null);
  expect(text()).toContain("暂无长期记忆");
  draw("2026-12-20T00:00:00Z");
  expect(text()).toContain("2026");
  expect(document.querySelector(".host-origin button, .host-origin svg, dialog")).toBeNull();
  act(()=>sync.connection(false));
  expect(text()).toContain("确认中");
  state.nodes[0].capabilities.memory_read=false;
  act(()=>{sync.connection(true);sync.begin().publish({...state});});
  expect(text()).toContain("暂不可用");
  expect(read).not.toHaveBeenCalled();
});
