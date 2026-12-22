// @vitest-environment jsdom
import {act} from "react";
import {createRoot} from "react-dom/client";
import {expect,it,vi} from "vitest";
import {HostExtension, type HostExtensions} from "./HostExtensions";
import {HostSync} from "../api/hostSync";

it("renders only statically registered, authorized slots and withdraws them before refresh",()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  const sync=new HostSync(), target=document.createElement("div"), root=createRoot(target);
  const Slot = () => <button/>;
  const registered = {"host.acquire":Slot,"node.detail":Slot,"account.extensions":Slot,
    "file.destinations":Slot,"operations.panels":Slot};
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
      <HostExtension {...props} slot="host.acquire"/>
      <HostExtension {...props} slot="node.detail" nodeId="desk"/>
      <HostExtension {...props} slot="node.detail" nodeId="missing"/>
      <HostExtension {...props} slot="account.extensions"/>
      <HostExtension {...props} slot="file.destinations"/>
      <HostExtension {...props} slot="operations.panels" administrator/>
      <HostExtension {...props} slot="operations.panels" administrator={false}/>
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
    refresh({host_acquisition:true,node_detail:true,account_extensions:true,file_destinations:true,operations_panels:true});
    expect(target.childElementCount).toBe(5);
    draw({sync});
    expect(target.innerHTML).toBe("");
    draw({sync,registered});
    act(()=>sync.event({type:"profile.updated",resource_id:"test"}));
    expect(target.innerHTML).toBe("");
  } finally {
    act(()=>root.unmount());
    vi.unstubAllGlobals();
  }
});
