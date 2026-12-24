import { RiverEmpty } from "./RiverEmpty";
import { createContext, useContext, useSyncExternalStore } from "react";
import { api } from "../api";
import { hostExtensions } from "../api/hostMode";
import type { HostSnapshot } from "../api/hostSnapshot";
import type { Node } from "../api/models";
import type { Lang } from "../preferences";
import { HostExtension } from "./HostExtensions";
import { deviceName } from "./NodeActions";
import { DeviceRuntime } from "./NodeTelemetry";
import { Section } from "./ui";

export type Device = HostSnapshot["nodes"][number];
const idle = () => () => {};

export function useHostValue<T>(read:(state:HostSnapshot|undefined,baseline?:HostSnapshot)=>T) {
  const sync=api.hosts;
  return useSyncExternalStore(sync?.observe ?? idle,()=>read(sync?.confirmed,sync?.snapshot),()=>read(undefined));
}

export function useWorkspaceNode<T extends Node|undefined>(node:T) {
  const sync=api.hosts;
  const row=useSyncExternalStore(sync?.observe ?? idle,()=>node && sync?.device?.(node.node_id),()=>undefined);
  return (row && row.created_at===node?.created_at ? row : node) as T;
}

export function useHostDevices() {
  const sync = api.hosts;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.confirmed, () => undefined);
}

export function useDeviceDisplay(enabled = true) {
  const sync = enabled ? api.hosts : undefined;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.deviceDisplay, () => undefined);
}

export function useHostBaseline() {
  const sync = api.hosts;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.snapshot, () => undefined);
}

export function hostDeviceName(node: Node, lang: Lang) {
  const zh = lang === "zh";
  return node.alias?.trim() || node.name?.trim() || (node.device_type === "cloud" ? (zh ? "云电脑" : "Cloud Computer")
    : node.device_type === "server" ? (zh ? "自建 Server" : "Server")
    : node.device_type === "desktop" ? (zh ? "桌面电脑" : "Desktop")
    : (zh ? "设备" : "Device"));
}

export function deviceAvailability(device: Device | undefined, lang: Lang) {
  const zh = lang === "zh";
  if (!device) return zh ? "确认中…" : "Checking…";
  if (!device.online) return zh ? "离线" : "Offline";
  if (device.device_type === "cloud") return zh ? "在线" : "Online";
  if (device.all_agents_disabled) return zh ? "智能体已全部停用" : "All agents disabled";
  if (!device.host_attached) return zh ? "在线" : "Online";
  if (!device.host_configured) return zh ? "待配置智能体" : "Set up an agent";
  if (!device.host_ready) return zh ? "智能体未就绪" : "Agent not ready";
  return zh ? "在线" : "Online";
}

export function canManageDevice(node: Node, device?: Device): device is Device {
  return !!device?.owned && node.owned === true && node.type === "device" && !node.ephemeral &&
    (!device.host_attached || device.host_protocol === 1) && device.device_type === node.device_type &&
    device.online === node.online && ["desktop","server","ios","android"].includes(device.device_type);
}

export function DeviceExtension({device,lang}: {device: Device; lang: Lang}) {
  const summary=device.device_type==="cloud" ? <AgentSummary device={device} lang={lang}/> : null;
  return api.hosts ? <HostExtension key={device.node_id} slot="node.detail" extensions={hostExtensions(api.hosts)}
    nodeId={device.node_id} lang={lang}>{summary}</HostExtension> : summary;
}

export function AgentSummary({device,lang}: {device: Device; lang: Lang}) {
  const zh = lang === "zh";
  const agents=device.agents.filter(agent=>agent.enabled);
  if (!agents.length) return null;
  return <Section title={zh ? "智能体" : "Agents"}>
    {agents.map(agent => <div className="agent-compact-row agent-card-header" key={agent.id}>
      <strong className="agent-card-info" title={agent.name}>{agent.name || (zh ? "智能体" : "Agent")}</strong>
      <span className="muted small">{device.online && agent.ready ? (zh ? "就绪" : "Ready") : (zh ? "不可用" : "Unavailable")}</span>
    </div>)}
  </Section>;
}

// Read-only projections never mount physical command handlers.
export function DeviceSummary({node,device,lang,mobile,children}: {
  node: Node; device?: Device; lang: Lang; mobile?: boolean; children?: React.ReactNode;
}) {
  const title = hostDeviceName(node,lang);
  const type = device?.host_attached ? deviceName(node,lang) : title;
  return <>
      {!mobile && <div className="detail-title-row node-title-row"><h1>{title}</h1></div>}
      <Section title={lang === "zh" ? "设备信息" : "Device Info"}>
        {children && device?.device_type==="cloud" ? <DeviceRuntime node={{type:"cloud",online:device.online}} lang={lang}/> :
          <span role="status">{title === type ? "" : type+" · "}{deviceAvailability(device,lang)}</span>}
      </Section>
      {children || (device && <>{device.device_type!=="cloud" && <AgentSummary device={device} lang={lang}/>}<DeviceExtension device={device} lang={lang}/></>)}
  </>;
}

export const AddDevice=createContext<(()=>void)|undefined>(undefined);

export function EmptyDevices({lang,loading,offline}: {lang: Lang;loading?:boolean;offline?:boolean}) {
  const devices = useHostBaseline();
  const add=useContext(AddDevice);
  const zh=lang==="zh";
  if (devices?.nodes.some(node => (node.host_attached && !node.ownershipKnown) ||
    (node.owned && !node.ephemeral && node.device_type !== "browser" && !node.node_id.startsWith("browser-")))) return null;
  const title=loading ? zh?"正在载入设备…":"Loading devices…" : offline || (api.hosts && !devices)
    ? zh?"设备暂不可用":"Devices unavailable" : zh?"暂无设备":"No devices yet";
  return <RiverEmpty scene="crossing" title={title}>
    {add && <button className="primary" onClick={add}>{zh?"添加设备":"Add device"}</button>}
  </RiverEmpty>;
}
