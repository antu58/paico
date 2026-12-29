import {expect,it} from "vitest";
import http from "../../../../packages/protocol/testdata/host-v1/http.json";
import sse from "../../../../packages/protocol/testdata/host-v1/sse.json";
import errors from "../../../../packages/protocol/testdata/host-v1/errors.json";
import frames from "../../../../packages/protocol/testdata/host-v1/frames.json";
import {decodeHosts,InvalidHostSnapshot} from "./hostSnapshot";
import {HostSync} from "./hostSync";

it("accepts the shared HTTP projections without granting implicit capabilities",()=>{
  for(const sample of Object.values(http).filter(s=>s.path.startsWith("/api/v1/workspace?"))){
    const state=decodeHosts('body' in sample && sample.body);
    expect(Object.values(state.onboarding.extensions).some(Boolean)).toBe(false);
    for(const node of state.nodes) if(!node.owned || !node.host_protocol)
      expect(Object.values(node.capabilities).some(Boolean)).toBe(false);
  }
  const initial=decodeHosts(http.first.body);
  expect(initial.onboarding.can_create_first).toBe(true);
  const removed=decodeHosts(http.removed.body,initial,true,true);
  expect(removed.nodes).toHaveLength(0);
  expect(decodeHosts(http.unchanged.body,removed,true).nodes).toBe(removed.nodes);
  expect(()=>decodeHosts(http.resync.body,removed,true)).toThrow(InvalidHostSnapshot);
  const raw=http.complete.body;
  for (const host_protocol of [undefined,0,2])
    expect(()=>decodeHosts({...raw,nodes:[{...raw.nodes[0],host_protocol}]})).toThrow(InvalidHostSnapshot);
  const unowned=decodeHosts({...raw,nodes:[{...raw.nodes[0],owned:undefined}]}).nodes[0];
  expect(Object.values(unowned.capabilities).some(Boolean)).toBe(false);
  expect(decodeHosts(raw).nodes[0].capabilities.memory_read).toBe(true);
});

it("keeps the transport layers separate and invalidates only affected hosts on shared SSE",()=>{
  expect([frames.length,Object.keys(http).length,errors.length]).toEqual([24,48,23]);
  expect(frames.filter(f=>f.type==="turn.context")).toHaveLength(1);
  expect(sse.events.some(e=>e.event==="turn.context")).toBe(false);
  const events=sse.events;
  expect(events.map(e=>e.event)).toEqual(expect.arrayContaining([
    "ready","node.updated","node.registered","node.deleted","node.agent.updated","bot.created","bot.updated",
    "bot.deleted","profile.updated","chat.stream.start","chat.stream.delta","chat.stream.snapshot","chat.stream.end",
  ]));
  const sync=new HostSync();
  for (const event of events) {
    if(!event.data || !event.data.type || !event.data.resource_id)continue;
    sync.connection(true);
    sync.begin().publish(decodeHosts(http.complete.body));
    const id=http.bot.body.id;
    sync.event({type:event.data.type,resource_id:event.data.resource_id});
    if(/^(node|bot|profile)\./.test(event.event))expect(sync.confirmed?.bots.some(b=>b.id===id),event.event).toBeFalsy();
  }
});
