import { expect, it, vi } from "vitest";
import { previewSeed } from "./seed";
import { isUploadComputer, uploadDeviceFile } from "./deviceFiles";
import type { Transfer } from "./nodeCapabilities";

const file=new File(["test"],"report.txt",{type:"text/plain"});

it("uses the current Pai host's completed receipt, never falls back for failed, offline or invalid receipts",async()=>{
  const state=previewSeed();
  state.nodes.find(n=>n.node_id==="node-linux")!.owned=true;
  expect(state.nodes.filter(isUploadComputer).map(n=>n.node_id)).toEqual(["node-mac","node-linux"]);
  const done={status:"completed",saved_path:"D:\\Files\\report (1).txt",target_node_id:"node-mac",file_size:4} as Transfer;
  const send=vi.fn(async()=>done);
  const input={state,bot_id:state.bots[0].bot_id,session_id:"session",lang:"en" as const,transfers:{send}};
  const upload=()=>uploadDeviceFile(file,input);
  expect(await upload()).toEqual({node_id:"node-mac",device_name:"MacBook Pro",name:"report (1).txt",path:done.saved_path,size_bytes:4,is_directory:false});
  expect(send).toHaveBeenCalledWith(file,"node-mac",undefined,expect.any(AbortSignal),expect.any(Function),{bot_id:input.bot_id,session_id:"session"});
  for(const patch of [{saved_path:""},{saved_path:"relative.txt"},{target_node_id:"other"},{file_size:3},{status:"failed" as const}]){
    send.mockResolvedValueOnce({...done,...patch});
    await expect(upload()).rejects.toThrow("failed");
  }
  send.mockRejectedValueOnce(Error("network"));
  await expect(upload()).rejects.toThrow("failed");
  state.bots[0].host_node_id="node-linux";
  await expect(upload()).rejects.toThrow("offline");
  send.mockClear();
  for(const target of ["missing","cloud","node-cloud","",undefined]){
    state.bots[0].host_node_id=target;
    await expect(upload()).rejects.toThrow("unavailable");
  }
  expect(send).not.toHaveBeenCalled();
});
