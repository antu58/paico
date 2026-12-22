import type {HostSnapshot} from "./hostSnapshot";
import type {HostSync} from "./hostSync";
import type {HostExtensions} from "../components/HostExtensions";

// The isolated host build uses the real authenticated client. Neither the
// address bar nor a server response can opt a release build into this route.
export const hostMode = import.meta.env.VITE_PAI_HOST_V1 === "1";
const registered: HostExtensions["registered"] = Object.freeze({});
export const hostExtensions = (sync: HostSync): HostExtensions => ({sync, registered});

// An authorized attempt may still be rejected as offline by Core.
export function canSubmitChat(hosts:HostSnapshot|undefined, bot:string) {
  if (!hostMode) return true;
  const pai=hosts?.bots.find(b=>b.id===bot);
  return !!pai && hosts?.nodes.some(n=>n.node_id===pai.host_node_id && n.capabilities.chat)===true;
}
