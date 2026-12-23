import vectors from "../../../packages/protocol/testdata/host-v1/http.json";
import {decodeHosts} from "./api/hostSnapshot";
import {HostSync} from "./api/hostSync";
import type {Node, Workspace} from "./api/models";

// UI test fixtures use human-readable keys. Protocol decoding is exercised
// independently against the shared wire examples, which use opaque IDs.
export function fixtureHosts({nodes,bots}:Pick<Workspace,"nodes"|"bots">) {
  const sample=decodeHosts(vectors.complete.body);
  const sync=new HostSync();
  const owner=nodes.find(n=>n.node_id==="node-mac") ?? nodes[0];
  const devices=nodes.map((n:Node)=>({...sample.nodes[0],node_id:n.node_id,name:n.name,
    host_attached:n.supports_agents===true,
    agents:n.agents.map(a=>({...sample.nodes[0].agents[0],id:a.agent_id,name:a.name??a.kind,engine:a.kind,enabled:a.enabled})),
    device_type:n.device_type??"desktop",online:n.online,host_ready:n.online && n.node_id===owner?.node_id,
    supports_agents:!!n.supports_agents,supports_file_transfer:!!n.supports_file_transfer,
    supports_terminal:!!n.supports_terminal,supports_remote_desktop:!!n.supports_remote_desktop,
    owned:n.owned===true,ownershipKnown:typeof n.owned==="boolean",ephemeral:!!n.ephemeral,host_bot_ids:undefined}));
  sync.connection(true);
  sync.begin().publish({...sample,nodes:devices,
    bots:bots.map(b=>({...sample.bots[0],id:b.bot_id,host_node_id:owner?.node_id})),
    onboarding:{...sample.onboarding,first_bot_id:bots[0]?.bot_id??null,first_session_id:null,
      setup_host_node_id:owner?.node_id??null,configured_host_node_ids:devices.map(n=>n.node_id),
      ready_host_node_ids:devices.filter(n=>n.host_ready).map(n=>n.node_id)}});
  return sync;
}
