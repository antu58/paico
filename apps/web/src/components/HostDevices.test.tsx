// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import { HostSync } from "../api/hostSync";
import { api } from "../api";
import { HostDeviceAccess, deviceAvailability } from "./HostDevices";

vi.mock("../api/mode", () => ({isPreviewMode:()=>false}));
vi.mock("../api/hostMode", () => ({
  hostMode: true,
  hostExtensions: (sync: HostSync) => ({sync,registered:{
    "host.acquire": () => <button>Test option</button>,
    "node.detail": () => <span>Test details</span>,
  }}),
}));

let root: Root, sync: HostSync;
function publish(raw: unknown) {
  const batch = sync.begin();
  act(() => batch.publish(batch.decode(raw,false)));
}
const button = (text: string) => [...document.querySelectorAll("button")].find(b=>b.textContent?.includes(text));
const click = async (text: string) => act(async()=>button(text)!.click());

beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal = function(){this.open=true;};
  HTMLDialogElement.prototype.close = function(){this.open=false;};
  sync = new HostSync();
  sync.connection(true);
  vi.spyOn(api,"hosts","get").mockReturnValue(sync);
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(()=>{
  act(()=>root.unmount());
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("keeps authoritative offline, disabled, attached and unavailable states distinct from disconnection",()=>{
  for(const [sample,label] of [[http.offline,"Offline"],[http.disabled,"All agents disabled"],
    [http.attached,"Set up an agent"],[http.zero_agents,"Agent not ready"],[http.managed,"Online"]] as const){
    publish(sample.body);
    expect(deviceAvailability(sync.confirmed?.nodes[0],"en")).toBe(label);
  }
  sync.connection(false);
  expect(deviceAvailability(sync.confirmed?.nodes[0],"en")).toBe("Checking…");
});

it("reuses both host guides in Devices and immediately hides an acquisition option on revocation",async()=>{
  const refresh = vi.fn(async()=>{});
  const initial = http.zero.body;
  publish({...initial,onboarding:{...initial.onboarding,extensions:{host_acquisition:true}}});
  act(()=>root.render(<HostDeviceAccess lang="en" refresh={refresh}/>));
  await click("Connect a device");
  expect(button("Your computer")).toBeDefined();
  expect(button("Test option")).toBeDefined();
  act(()=>sync.event({type:"profile.updated",resource_id:"test"}));
  expect(button("Test option")).toBeUndefined();
  await click("Self-hosted Server");
  await click("Refresh status");
  expect(refresh).toHaveBeenCalledOnce();
});
