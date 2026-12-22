import { useSyncExternalStore, type ComponentType } from "react";
import type { ExtensionKey } from "../api/hostSnapshot";
import type { HostSync } from "../api/hostSync";
import type { Lang } from "../preferences";
import { desktop } from "../desktop";

const permissions = {
  "host.acquire":"host_acquisition",
  "node.detail":"node_detail",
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
export type HostExtensions = {
  sync: HostSync;
  registered?: Readonly<Partial<Record<Slot,ComponentType<Context>>>>;
};

// The build entry supplies component references. The network can only grant
// a named slot and can never supply markup, scripts or a destination.
export function HostExtension({extensions,...context}: Context & {extensions: HostExtensions}) {
  const {sync,registered} = extensions;
  const state = useSyncExternalStore(sync.observe, () => sync.confirmed);
  const key = context.slot;
  if (!state || !registered || !Object.hasOwn(registered,key) || !Object.hasOwn(permissions,key) ||
      !state.onboarding.extensions[permissions[key]]) return null;
  if (context.slot === "node.detail" && !state.nodes.some(n => n.host_attached && n.node_id === context.nodeId)) return null;
  if (context.slot === "operations.panels" && (desktop || !context.administrator)) return null;
  const Component = registered[key];
  return Component ? <Component {...context}/> : null;
}
