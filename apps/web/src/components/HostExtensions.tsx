import {HostAcquisition,acquisitionLifetime} from "./useHostAcquisition";
import { ChevronRight, type LucideIcon } from "lucide-react";
import { createContext,useContext,useLayoutEffect,useMemo,useSyncExternalStore, isValidElement, type ReactElement, type ComponentType } from "react";
import type { ExtensionKey } from "../api/hostSnapshot";
import type { HostSync } from "../api/hostSync";
import type { Lang } from "../preferences";
import { desktop } from "../desktop";
import "./host-devices.css";

export const PhoneProfileGroup = createContext(false);

export function HostActionRow({icon: Icon, title, subtitle, onClick, disabled}: {
  icon: ComponentType<{size: number}>; title: string; subtitle?: string; onClick: () => void; disabled?: boolean;
}) {
  return <button type="button" className="host-action-row" onClick={onClick} disabled={disabled}>
    <Icon size={24} aria-hidden/>
    <span>{title}{subtitle && <small>{subtitle}</small>}</span>
    <ChevronRight size={16} aria-hidden/>
  </button>;
}

const permissions = {
  "host.acquire":"host_acquisition",
  "node.detail":"node_detail",
  "node.list.banner":"node.list.banner",
  "account.extensions":"account_extensions",
} as const satisfies Record<string,ExtensionKey>;
type Slot = keyof typeof permissions;
type Context = {lang: Lang} & (
  | {slot:"node.detail"; nodeId:string}
  | {slot:Exclude<Slot,"node.detail">}
);
type Entry="host.acquire"|"node.list.banner";
type EntryProps={slot:Entry;lang:Lang;onHostAcquired:(nodeId:string)=>void};
export type OperationsPanel = {
  role?: "model" | "sales";
  id: string;
  label: Record<Lang, string>;
  icon: LucideIcon;
  Panel: ComponentType<{lang: Lang}>;
};
export type UserRowAction = {
  id: string;
  label: Record<Lang, string>;
  Dialog: ComponentType<{subject: string; name: string; email?: string; lang: Lang; close: () => void}>;
};
export type UserStatus = ComponentType<{subject: string; lang: Lang}>;
export type HostExtensions = {
  sync: HostSync;
  registered?: Readonly<Partial<Record<Exclude<Slot,"node.detail"|Entry>,ComponentType<Context>> & Record<Entry,ComponentType<EntryProps>>> & {
    "seat.subscription"?: ComponentType<{lang: Lang; close: () => void; confirmed: () => void}>;
    "operations.panels"?: readonly OperationsPanel[];
    "operations.userStatus"?: UserStatus;
    "operations.userRowActions"?: readonly UserRowAction[];
    // A pure resolver returns the complete agent section or declines this node.
    "node.detail"?: (context: Extract<Context,{slot:"node.detail"}> & {deviceType:string; owner?:string; createdAt?:string; readOnly?:boolean}) => ReactElement | null;
  }>;
};

const idle = () => () => {};
export function useOperationsExtensions(extensions: HostExtensions | undefined, authorized: boolean) {
  const sync = extensions?.sync;
  const state = useSyncExternalStore(sync?.observe ?? idle, () => sync?.confirmed);
  if (authorized && !desktop && state?.onboarding.extensions.operations_panels === true) return extensions?.registered;
}

// The build entry supplies component references. The network can only grant
// a named slot and can never supply markup, scripts or a destination.
export function HostExtension({extensions,children=null,...context}: Context & {extensions: HostExtensions;children?:ReactElement|null}) {
  const {sync,registered} = extensions;
  const key = context.slot;
  const state = useSyncExternalStore(sync.observe, () => key==="account.extensions" ? sync.snapshot : sync.deviceDisplay);
  const accept=useContext(HostAcquisition);
  const granted=state?.onboarding.extensions[permissions[key]]===true;
  const lease=useMemo(()=>({until:Infinity,used:false}),[key,accept,granted]);
  useLayoutEffect(()=>{
    lease.until=Infinity;
    return ()=>{lease.until=Date.now()+acquisitionLifetime;};
  },[lease]);
  if (!state || !registered || !Object.hasOwn(registered,key) || !Object.hasOwn(permissions,key) ||
      !granted) return children;
  if(key==="host.acquire" || key==="node.list.banner"){
    const Entry=registered[key];
    return Entry ? <Entry slot={key} lang={context.lang} onHostAcquired={id=>{
      if(!lease.used && Date.now()<lease.until && accept?.(id))lease.used=true;
    }}/> : null;
  }
  if (key === "node.detail") {
    const device=state.nodes.find(n=>n.host_attached && n.node_id===context.nodeId);
    if (!device || (device.device_type==="cloud" && !device.owned)) return children;
    const section=registered[key]?.({...context,deviceType:device.device_type});
    return isValidElement(section) ? section : children;
  }
  const Component = registered[key];
  return Component ? <Component key={sync.session} {...context}/> : null;
}
