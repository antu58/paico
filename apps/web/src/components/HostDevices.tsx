import { RiverEmpty } from "./RiverEmpty";
import { Plus } from "lucide-react";
import {HostAcquisition} from "./useHostAcquisition";
import { useContext, useMemo, useState, useSyncExternalStore } from "react";
import { api } from "../api";
import { hostExtensions } from "../api/hostMode";
import type { HostSnapshot } from "../api/hostSnapshot";
import type { Node } from "../api/models";
import type { Lang } from "../preferences";
import { HostOptions } from "./HostSetup";
import { HostExtension } from "./HostExtensions";
import { DetailHeader } from "./DetailHeader";
import { deviceName } from "./NodeActions";
import { Section } from "./ui";
import { Modal } from "./overlays";
import "./host-devices.css";

export type Device = HostSnapshot["nodes"][number];
const idle = () => () => {};

export function useHostDevices(enabled = true) {
  const sync = enabled ? api.hosts : undefined;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.confirmed, () => undefined);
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
  if (!device.agents.length) return null;
  return <Section title={zh ? "智能体" : "Agents"}>
    {device.agents.map(agent => <div className="agent-compact-row agent-card-header" key={agent.id}>
      <strong className="agent-card-info" title={agent.name}>{agent.name || (zh ? "智能体" : "Agent")}</strong>
      <span className="muted small">{!agent.enabled ? (zh ? "已停用" : "Disabled")
        : device.online && agent.ready ? (zh ? "就绪" : "Ready") : (zh ? "不可用" : "Unavailable")}</span>
    </div>)}
  </Section>;
}

// Read-only projections never mount physical command handlers.
export function DeviceSummary({node,device,lang,mobile,notificationEntry,openList}: {
  node: Node; device?: Device; lang: Lang; mobile?: boolean; notificationEntry?: React.ReactNode; openList: () => void;
}) {
  const title = hostDeviceName(node,lang);
  const type = device?.host_attached ? deviceName(node,lang) : title;
  return <div className="detail-view">
    {mobile && <DetailHeader title={title} openList={openList} notificationEntry={notificationEntry}/>}
    <div className="detail-scroll node-detail-scroll"><div className="detail-inner"><div className="node-detail-main">
      {!mobile && <div className="detail-title-row node-title-row"><h1>{title}</h1></div>}
      <Section title={lang === "zh" ? "设备信息" : "Device Info"}>
        <span role="status">{title === type ? "" : type+" · "}{deviceAvailability(device,lang)}</span>
      </Section>
      {device && <>{device.device_type!=="cloud" && <AgentSummary device={device} lang={lang}/>}<DeviceExtension device={device} lang={lang}/></>}
    </div></div></div>
  </div>;
}

export function HostDeviceAccess({lang, refresh, empty=false}: {empty?: boolean; lang: Lang; refresh: () => Promise<void>}) {
  const [open,setOpen] = useState(false);
  const accept=useContext(HostAcquisition);
  const view=useMemo(()=>({cancelled:false}),[open,accept]);
  const devices = useHostDevices(empty);
  const label = lang === "zh" ? "接入设备" : "Connect a device";
  const action = <button className="secondary ghost host-device-access" onClick={() => setOpen(true)}>
      <Plus size={16} aria-hidden/>{label}
    </button>;
  return <>
    {empty && (!api.hosts || (devices && !devices.nodes.some(node=>node.device_type !== "browser" && !node.node_id.startsWith("browser-") && (node.owned || node.host_attached))))
      ? <RiverEmpty scene="crossing" title={lang === "zh" ? "暂无设备" : "No devices yet"}>{action}</RiverEmpty>
      : action}
    {open && <Modal title={label} closeLabel={lang === "zh" ? "关闭" : "Close"} close={() => {view.cancelled=true;setOpen(false);}}>
      <HostAcquisition.Provider value={id=>{
        if(view.cancelled || !accept?.(id))return false;
        setOpen(false);
        return true;
      }}>
        <HostOptions lang={lang} refresh={refresh} extensions={api.hosts && hostExtensions(api.hosts)}/>
      </HostAcquisition.Provider>
    </Modal>}
  </>;
}
