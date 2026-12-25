import type {HostSnapshot} from "./hostSnapshot";
import type {HostSync} from "./hostSync";
import type {HostExtensions} from "../components/HostExtensions";

const registered: HostExtensions["registered"] = Object.freeze({});
export const seatSubscription = registered?.["seat.subscription"];
export const hostExtensions = (sync: HostSync): HostExtensions => ({sync, registered});

// An authorized attempt may still be rejected as offline by Core.
export function canSubmitChat(hosts:HostSnapshot|undefined, bot:string) {
  const pai=hosts?.bots.find(b=>b.id===bot);
  return !!pai && (!pai.setup_status || pai.setup_status==="ready") && hosts?.nodes.some(n=>n.node_id===pai.host_node_id && n.capabilities.chat)===true;
}
