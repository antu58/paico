import { Plus } from "lucide-react";
import { useState, useSyncExternalStore } from "react";
import { api } from "../api";
import { hostExtensions, hostMode } from "../api/hostMode";
import type { HostSnapshot } from "../api/hostSnapshot";
import type { Node } from "../api/models";
import type { Lang } from "../preferences";
import { HostOptions } from "./HostSetup";
import { Modal } from "./overlays";
import "./host-devices.css";

export type Device = HostSnapshot["nodes"][number];
const idle = () => () => {};

export function useHostDevices(enabled = true) {
  const sync = hostMode && enabled ? api.hosts : undefined;
  return useSyncExternalStore(sync?.observe ?? idle, () => sync?.confirmed);
}

export function hostDeviceName(node: Node, lang: Lang) {
  const zh = lang === "zh";
  return node.alias?.trim() || node.name.trim() || (node.device_type === "cloud" ? (zh ? "云电脑" : "Cloud Computer")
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

export function HostDeviceAccess({lang, refresh}: {lang: Lang; refresh: () => Promise<void>}) {
  const [open,setOpen] = useState(false);
  const label = lang === "zh" ? "接入设备" : "Connect a device";
  return <>
    <button className="secondary ghost host-device-access" onClick={() => setOpen(true)}>
      <Plus size={16} aria-hidden/>{label}
    </button>
    {open && <Modal title={label} closeLabel={lang === "zh" ? "关闭" : "Close"} close={() => setOpen(false)}>
      <HostOptions lang={lang} refresh={refresh} extensions={api.hosts && hostExtensions(api.hosts)}/>
    </Modal>}
  </>;
}
