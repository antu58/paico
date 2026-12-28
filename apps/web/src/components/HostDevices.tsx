import { cloudName } from "#workspace";
import {ServiceMark} from "./ServiceMark";
import { MonitorOff, WifiOff } from "lucide-react";
import { RiverEmpty } from "./RiverEmpty";
import { createContext, useContext, useSyncExternalStore } from "react";
import { api } from "../api";
import { hostExtensions } from "#host-mode";
import type { HostSnapshot } from "../api/hostSnapshot";
import type { Node } from "../api/models";
import type { Lang } from "../preferences";
import { HostExtension } from "./HostExtensions";
import { deviceName } from "./NodeActions";
import { DeviceDisks } from "./StorageMeter";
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

function watchNetwork(change:()=>void) {
  window.addEventListener("online",change);
  window.addEventListener("offline",change);
  return ()=>{
    window.removeEventListener("online",change);
    window.removeEventListener("offline",change);
  };
}

export function useDeviceConnection(offline?:boolean, enabled=true) {
  const sync=enabled ? api.hosts : undefined;
  const disconnected=useSyncExternalStore(enabled ? watchNetwork : idle,()=>navigator.onLine===false,()=>false);
  const status=useSyncExternalStore(sync?.observe ?? idle,()=>sync?.deviceIssue,()=>undefined);
  const cached = useDeviceDisplay(enabled);
  if (status==="denied") return status;
  if (disconnected) return "network";
  return offline ? "interrupted" : cached ? undefined : status;
}

export function DeviceNotice({reason,lang}:{reason:NonNullable<ReturnType<typeof useDeviceConnection>>|"device";lang:Lang}) {
  const zh=lang==="zh";
  if (reason==="device") return <div className="device-notice" role="status"><MonitorOff size={16} aria-hidden/>
    {zh?"设备离线":"Device offline"}</div>;
  return <div className="device-notice" role="status">
    {reason!=="denied" && <WifiOff size={16} aria-hidden/>}
    {reason==="denied" ? (zh?"无权查看设备":"You don’t have access to devices")
      : reason==="network" ? (zh?"网络已断开，正在重连":"Network offline. Reconnecting…")
      : (zh?"连接中断，正在重连":"Connection lost. Reconnecting…")}
  </div>;
}

export function useHostBaseline() {
  const sync = api.hosts;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.snapshot, () => undefined);
}

export function hostDeviceName(node: Node, lang: Lang) {
  const zh = lang === "zh";
  if (node.device_type === "cloud") return node.alias?.trim() || cloudName(lang,node.name);
  return node.alias?.trim() || node.name?.trim() || (node.device_type === "server" ? (zh ? "自建 Server" : "Server")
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

export function AgentSummary({device,lang,stale}: {device: Device; lang: Lang; stale?:boolean}) {
  const zh = lang === "zh";
  const agents=device.agents.filter(agent=>agent.enabled);
  if (!agents.length) return null;
  return <Section title={zh ? "智能体" : "Agents"}>
    {agents.map(agent => <div className="agent-compact-row agent-card-header" key={agent.id}>
      {device.device_type!=="cloud" && <ServiceMark engine={agent.engine}/>}
      <strong className="agent-card-info" title={agent.name}>{agent.name || (zh ? "智能体" : "Agent")}</strong>
      {!stale && device.online && <span className="muted small">{agent.ready ? (zh ? "就绪" : "Ready") : (zh ? "不可用" : "Unavailable")}</span>}
    </div>)}
  </Section>;
}

// Read-only projections never mount physical command handlers.
export function DeviceSummary({node,device,lang,mobile,children,connection,actions}: {
  actions?:React.ReactNode;
  connection?:ReturnType<typeof useDeviceConnection>;
  node: Node; device?: Device; lang: Lang; mobile?: boolean; children?: React.ReactNode;
}) {
  const title = hostDeviceName(node,lang);
  const type = device?.host_attached ? deviceName(node,lang) : title;
  const heading=!mobile && <div className="detail-title-row node-title-row"><h1>{title}</h1>{actions}</div>;
  if (connection) return <>
    {heading}
    <DeviceNotice reason={connection} lang={lang}/>
    {children}
    {device && <>
      {node.os_version && <span className="muted small">{node.os_version}</span>}
      <DeviceDisks node={node} lang={lang} pending={false} quiet/>
      <AgentSummary device={device} lang={lang} stale/>
    </>}
  </>;
  if (!device) return <>{heading}<div className="device-notice" role="status">{deviceAvailability(device,lang)}</div></>;
  return <>
    {heading}
    {!device.online && device.worker_enabled!==false ? <DeviceNotice reason="device" lang={lang}/> :
      <Section title={lang === "zh" ? "设备信息" : "Device Info"}>
        {children && device.device_type==="cloud" ? <DeviceRuntime node={{type:"cloud",online:device.online}} paused={device.worker_enabled===false} lang={lang}/> :
          <span role="status">{title === type ? "" : type+" · "}{deviceAvailability(device,lang)}</span>}
      </Section>}
    {children || <>{device.device_type!=="cloud" && <AgentSummary device={device} lang={lang}/>}<DeviceExtension device={device} lang={lang}/></>}
  </>;
}

export const AddDevice=createContext<(()=>void)|undefined>(undefined);

export function EmptyDevices({lang,loading,offline,sidebar}: {lang: Lang;loading?:boolean;offline?:boolean;sidebar?:boolean}) {
  const devices = useHostBaseline();
  const connection = useDeviceConnection(offline);
  const add=useContext(AddDevice);
  const zh=lang==="zh";
  if (connection) return sidebar ? null : <DeviceNotice reason={connection} lang={lang}/>;
  if (devices?.nodes.some(node => (node.host_attached && !node.ownershipKnown) ||
    (node.owned && !node.ephemeral && node.device_type !== "browser" && !node.node_id.startsWith("browser-")))) return null;
  if (sidebar) return loading || api.hosts && !devices ? null :
    <RiverEmpty scene="drift" title={zh?"尚未接入设备":"No connected devices"}/>;
  const title=loading ? zh?"正在载入设备…":"Loading devices…" : api.hosts && !devices
    ? zh?"设备暂不可用":"Devices unavailable" : zh?"暂无设备":"No devices yet";
  return <RiverEmpty scene="crossing" title={title}>
    {add && <button className="primary" onClick={add}>{zh?"添加设备":"Add device"}</button>}
  </RiverEmpty>;
}
