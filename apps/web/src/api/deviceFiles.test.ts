import { expect, it, vi } from "vitest";
import { previewSeed } from "./seed";
import { createPreviewApi } from "./preview";
import { isUploadComputer, uploadDeviceFile } from "./deviceFiles";
import type { Transfer } from "./nodeCapabilities";

const file=new File(["test"],"report.txt",{type:"text/plain"});

it("uses the selected computer's completed receipt, never falls back for failed, offline or invalid receipts",async()=>{
  const state=previewSeed();
  state.nodes.find(n=>n.node_id==="node-linux")!.owned=true;
  expect(state.nodes.filter(isUploadComputer).map(n=>n.node_id)).toEqual(["node-mac","node-linux"]);
  state.default_upload_node_id="node-mac";
  const done={status:"completed",saved_path:"D:\\Files\\report (1).txt",target_node_id:"node-mac",file_size:4} as Transfer;
  const send=vi.fn(async()=>done);
  const input={state,lang:"en" as const,transfers:{send}};
  const upload=()=>uploadDeviceFile(file,input);
  expect(await upload()).toEqual({node_id:"node-mac",device_name:"MacBook Pro",name:"report (1).txt",path:done.saved_path,size_bytes:4,is_directory:false});
  expect(send).toHaveBeenCalledWith(file,"node-mac",undefined,expect.any(AbortSignal),expect.any(Function));
  for(const patch of [{saved_path:""},{saved_path:"relative.txt"},{target_node_id:"other"},{file_size:3},{status:"failed" as const}]){
    send.mockResolvedValueOnce({...done,...patch});
    await expect(upload()).rejects.toThrow("failed");
  }
  send.mockRejectedValueOnce(Error("network"));
  await expect(upload()).rejects.toThrow("failed");
  state.default_upload_node_id="node-linux";
  await expect(upload()).rejects.toThrow("offline");
  send.mockClear();
  for(const target of ["missing","cloud","node-cloud","",null]){
    state.default_upload_node_id=target;
    await expect(upload()).rejects.toThrow(target?"unavailable":"Choose an upload device first");
  }
  expect(send).not.toHaveBeenCalled();
});

it("clears a deleted destination without sending to a different node or creating drafts",async()=>{
  const state=previewSeed();
  let data=JSON.stringify(state);
  const api=createPreviewApi({getItem:()=>data,setItem:(_,v)=>{data=v;}},0);
  await expect(api.mutate({type:"account.upload-target",node_id:"node-ios"})).rejects.toThrow();
  await expect(api.mutate({type:"account.upload-target",node_id:"cloud"})).rejects.toThrow();
  await api.mutate({type:"account.upload-target",node_id:"node-mac"});
  expect((await api.load()).default_upload_node_id).toBe("node-mac");
  expect((await api.mutate({type:"node.delete",node_id:"node-mac"})).default_upload_node_id).toBeNull();
  const send=vi.fn();
  const updated=await api.load();
  await expect(uploadDeviceFile(file,{state:updated,lang:"en",transfers:{send}})).rejects.toThrow("Choose an upload device");
  expect(updated.sessions[0].draft_attachments??[]).toHaveLength(0);expect(send).not.toHaveBeenCalled();
});

it("does not upload or prepare a transfer for an unset v1 destination",async()=>{
  const state=previewSeed();
  state.default_upload_node_id=null;
  const send=vi.fn();
  const input={state,lang:"en" as const,transfers:{send}};
  await expect(uploadDeviceFile(file,input)).rejects.toThrow("Choose an upload device");
  expect(send).not.toHaveBeenCalled();
});
