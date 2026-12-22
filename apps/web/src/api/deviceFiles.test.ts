import { expect, it, vi } from "vitest";
import { previewSeed } from "./seed";
import { createPreviewApi } from "./preview";
import { isUploadComputer, uploadCloudReceipt, uploadDeviceFile } from "./deviceFiles";
import type { Transfer } from "./nodeCapabilities";

const file=new File(["test"],"report.txt",{type:"text/plain"});

it("uses the selected computer's completed receipt, never falls back for failed, offline or invalid receipts",async()=>{
  const state=previewSeed();
  state.nodes.find(n=>n.node_id==="node-linux")!.owned=true;
  expect(state.nodes.filter(isUploadComputer).map(n=>n.node_id)).toEqual(["node-mac","node-linux"]);
  state.default_upload_node_id="node-mac";
  const done={status:"completed",saved_path:"D:\\Files\\report (1).txt",target_node_id:"node-mac",file_size:4} as Transfer;
  const send=vi.fn(async()=>done),uploadCloudFile=vi.fn(),prepare=vi.fn();
  const input={state,lang:"en" as const,transfers:{send},api:{uploadCloudFile},prepare};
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
  for(const target of ["missing","cloud","",null]){
    state.default_upload_node_id=target;
    await expect(upload()).rejects.toThrow(target?"unavailable":"Choose an upload device first");
  }
  expect(send).not.toHaveBeenCalled();
  expect(uploadCloudFile).not.toHaveBeenCalled();expect(prepare).not.toHaveBeenCalled();
});

it("reuses a cloud intent after a lost response, but not after success",async()=>{
  const state=previewSeed();
  state.default_upload_node_id="cloud";
  const uploadCloudFile=vi.fn().mockRejectedValueOnce(Error("lost response")).mockResolvedValue({
    node_id:"cloud",name:file.name,path:"/uploads/chat/"+file.name,size_bytes:file.size,is_directory:false,
  });
  const send=()=>uploadCloudReceipt(file,{state,lang:"en",bot_id:"bot",session_id:"chat",transfers:{send:vi.fn()},api:{uploadCloudFile}});
  await expect(send()).rejects.toThrow();
  await send(); await send();
  const ids=uploadCloudFile.mock.calls.map(([,scope])=>scope.client_upload_id);
  expect(ids[0]).toBeTruthy();
  expect(ids[1]).toBe(ids[0]);
  expect(ids[2]).not.toBe(ids[0]);
});

it("models worker storage and deletion fallback without creating attachment drafts",async()=>{
  const state=previewSeed();
  const cloud=state.nodes.find(n=>n.type==="cloud")!;
  cloud.storage_quota_bytes=cloud.storage_used_bytes!+4;
  cloud.cloud_storage!.quota_bytes=cloud.storage_quota_bytes;
  let data=JSON.stringify(state);
  const api=createPreviewApi({getItem:()=>data,setItem:(_,v)=>{data=v;}},0);
  await expect(api.mutate({type:"account.upload-target",node_id:"node-ios"})).rejects.toThrow();
  await api.mutate({type:"account.upload-target",node_id:"node-mac"});
  expect((await api.load()).default_upload_node_id).toBe("node-mac");
  expect((await api.mutate({type:"node.delete",node_id:"node-mac"})).default_upload_node_id).toBe("cloud");
  const {session_id,bot_id}=state.sessions[0];
  const send=vi.fn();
  const upload=()=>uploadCloudReceipt(file,{state,lang:"zh",bot_id,session_id,transfers:{send},api});
  expect((await upload()).path).toBe("/uploads/"+session_id+"/report.txt");
  await expect(upload()).rejects.toThrow("空间不足");
  const updated=await api.load();
  expect(updated.nodes.find(n=>n.type==="cloud")!.cloud_storage!.worker_used_bytes).toBe(cloud.cloud_storage!.worker_used_bytes+4);
  expect(updated.sessions[0].draft_attachments??[]).toHaveLength(0);expect(send).not.toHaveBeenCalled();
});

it("does not upload or prepare a transfer for an unset v1 destination",async()=>{
  const state=previewSeed();
  state.default_upload_node_id=null;
  const prepare=vi.fn(),send=vi.fn(),uploadCloudFile=vi.fn();
  const input={state,lang:"en" as const,transfers:{send},api:{uploadCloudFile},prepare};
  await expect(uploadDeviceFile(file,input)).rejects.toThrow("Choose an upload device");
  for(const fn of [prepare,send,uploadCloudFile])expect(fn).not.toHaveBeenCalled();
});
