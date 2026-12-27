// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {expect,it,vi} from "vitest";
import {HostExtension, type HostExtensions} from "./HostExtensions";
import {HostSync} from "../api/hostSync";

it("keeps registered device slots visible during refresh without retaining command grants",()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const sync=new HostSync(), target=document.createElement("div"), root=createRoot(target);
  const Slot = () => <button/>;
  const registered = {"node.list.banner":Slot,"host.acquire":Slot,"node.detail":Slot,"account.extensions":Slot};
  const refresh=(extensions:unknown)=>{
    const batch=sync.begin();
    const state=batch.decode({host_schema_version:1,cursor:"cur",nodes:[{node_id:"desk",device_type:"desktop",
      host_attached:true,host_protocol:1,host_configured:false,host_revision:"rev",all_agents_disabled:false,
      host_ready:false,online:true}],bots:[],onboarding:{ever_configured:false,stage:"host_required",
      setup_host_node_id:null,configured_host_node_ids:[],ready_host_node_ids:[],first_bot_id:null,
      first_session_id:null,can_create_first:false,extensions}},false);
    act(()=>batch.publish(state));
  };
  const draw=(extensions:HostExtensions)=>{
    const props={extensions,lang:"zh"} as const;
    act(()=>root.render(<>
      <HostExtension {...props} slot="node.list.banner"/>
      <HostExtension {...props} slot="host.acquire"/>
      <HostExtension {...props} slot="node.detail" nodeId="desk"/>
      <HostExtension {...props} slot="node.detail" nodeId="missing"/>
      <HostExtension {...props} slot="account.extensions"/>
    </>));
  };
  try {
    sync.connection(true);
    draw({sync,registered});
    expect(target.innerHTML).toBe("");
    refresh({unknown:true,host_acquisition:1,node_detail:"true"});
    expect(target.innerHTML).toBe("");
    refresh({host_acquisition:true});
    expect(target.childElementCount).toBe(1);
    refresh({host_acquisition:true,node_detail:true,account_extensions:true,operations_panels:true});
    expect(target.childElementCount).toBe(3);
    refresh({"node.list.banner":"true",node_list_banner:true});
    expect(target.innerHTML).toBe("");
    refresh({"node.list.banner":true});
    expect(target.childElementCount).toBe(1);
    draw({sync,registered:{"node.list.banner":()=>null}});
    expect(target.innerHTML).toBe("");
    draw({sync});
    expect(target.innerHTML).toBe("");
    draw({sync,registered});
    expect(target.childElementCount).toBe(1);
    draw({sync:new HostSync(),registered});
    expect(target.innerHTML).toBe("");
    draw({sync,registered});
    expect(target.childElementCount).toBe(1);
    act(()=>sync.event({type:"profile.updated",resource_id:"test"}));
    expect(sync.confirmed).toBeUndefined();
    expect(target.childElementCount).toBe(1);
    refresh({});
    expect(target.innerHTML).toBe("");
  } finally {
    act(()=>root.unmount());
    vi.unstubAllGlobals();
  }
});

it("resolves a managed section once and keeps the complete summary when the provider is absent or declines",async()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const sample=(await import("../../../../packages/protocol/testdata/host-v1/http.json")).default.managed.body;
  const sync=new HostSync(),target=document.createElement("div"),root=createRoot(target);
  const node={...sample.nodes[0],owned:true};
  const publish=(allowed:boolean)=>{
    const batch=sync.begin();
    act(()=>batch.publish(batch.decode({...sample,nodes:[node],onboarding:{...sample.onboarding,extensions:{node_detail:allowed}}},false)));
  };
  const draw=(registered?:HostExtensions["registered"])=>act(()=>root.render(
    <HostExtension lang="en" slot="node.detail" nodeId={node.node_id} extensions={{sync,registered}}>
      <section><h2>Agents</h2>Summary</section>
    </HostExtension>));
  try {
    sync.connection(true);
    publish(true);
    draw();
    expect(target.textContent).toBe("AgentsSummary");
    const resolve=vi.fn<()=>React.ReactElement|null>().mockReturnValueOnce(null).mockReturnValue(<section>Custom</section>);
    draw({"node.detail":resolve});
    expect(target.textContent).toBe("AgentsSummary");
    expect(resolve).toHaveBeenCalledTimes(1);
    draw({"node.detail":resolve});
    expect(target.textContent).toBe("Custom");
    expect(target.querySelectorAll("section")).toHaveLength(1);
    expect(resolve).toHaveBeenCalledTimes(2);
    publish(false);
    expect(target.textContent).toBe("AgentsSummary");
    expect(resolve).toHaveBeenCalledTimes(2);
  } finally { act(()=>root.unmount());vi.unstubAllGlobals(); }
});

it("builds the standalone client with explicit local dependencies and no remote extensions",async()=>{
  const {hostExtensions,seatSubscription}=await import("#host-mode");
  const {workspacePath,seatSubscriptionRequests,cloudName}=await import("#workspace");
  const {IdentityPage}=await import("#identity-page");
  const sync=new HostSync();
  expect(typeof IdentityPage).toBe("function");
  expect(hostExtensions(sync).registered).toEqual({});
  expect(seatSubscription).toBeUndefined();
  expect(seatSubscriptionRequests.size).toBe(0);
  expect(workspacePath).toBe("/api/v1/workspace");
  expect(cloudName("en","Lab")).toBe("Lab");
  expect(cloudName("zh")).toBe("云电脑");
});
