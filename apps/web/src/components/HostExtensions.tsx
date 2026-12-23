import {HostAcquisition,acquisitionLifetime} from "./useHostAcquisition";
import { ChevronRight } from "lucide-react";
import { createContext, useContext,useLayoutEffect,useMemo,useSyncExternalStore, isValidElement, type ReactElement, type ComponentType } from "react";
import type { ExtensionKey } from "../api/hostSnapshot";
import type { HostSync } from "../api/hostSync";
import type { Lang } from "../preferences";
import { desktop } from "../desktop";
import "./host-devices.css";

// Desktop onboarding shows alternative choices only when an extension renders a row.
export const HostActionGroup = createContext<((row: ReactElement) => ReactElement) | null>(null);

export function HostActionRow({icon: Icon, title, subtitle, onClick, disabled}: {
  icon: ComponentType<{size: number}>; title: string; subtitle?: string; onClick: () => void; disabled?: boolean;
}) {
  const group = useContext(HostActionGroup);
  const row = <button type="button" className="host-action-row" onClick={onClick} disabled={disabled}>
    <Icon size={24} aria-hidden/>
    <span>{title}{subtitle && <small>{subtitle}</small>}</span>
    <ChevronRight size={16} aria-hidden/>
  </button>;
  return group ? <HostActionGroup.Provider value={null}>{group(row)}</HostActionGroup.Provider> : row;
}

const permissions = {
  "host.acquire":"host_acquisition",
  "node.detail":"node_detail",
  "node.list.banner":"node.list.banner",
  "account.extensions":"account_extensions",
  "file.destinations":"file_destinations",
  "operations.panels":"operations_panels",
} as const satisfies Record<string,ExtensionKey>;
type Slot = keyof typeof permissions;
type Context = {lang: Lang} & (
  | {slot:"node.detail"; nodeId:string}
  | {slot:"operations.panels"; administrator:boolean}
  | {slot:Exclude<Slot,"node.detail" | "operations.panels">}
);
type Entry="host.acquire"|"node.list.banner";
type EntryProps={slot:Entry;lang:Lang;onHostAcquired:(nodeId:string)=>void};
export type HostExtensions = {
  sync: HostSync;
  registered?: Readonly<Partial<Record<Exclude<Slot,"node.detail"|Entry>,ComponentType<Context>> & Record<Entry,ComponentType<EntryProps>>> & {
    // A pure resolver returns the complete agent section or declines this node.
    "node.detail"?: (context: Extract<Context,{slot:"node.detail"}> & {deviceType:string}) => ReactElement | null;
  }>;
};

// The build entry supplies component references. The network can only grant
// a named slot and can never supply markup, scripts or a destination.
export function HostExtension({extensions,children=null,...context}: Context & {extensions: HostExtensions;children?:ReactElement|null}) {
  const {sync,registered} = extensions;
  const key = context.slot;
  // Only the read-only account surface survives a lease gap.
  const state = useSyncExternalStore(sync.observe, () => key==="account.extensions" ? sync.snapshot : sync.confirmed);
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
  if (context.slot === "operations.panels" && (desktop || !context.administrator)) return null;
  const Component = registered[key];
  return Component ? <Component key={sync.session} {...context}/> : null;
}
