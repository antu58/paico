import type { Lang } from "../preferences";
import { imageMimeTypes } from "./attachments";
import type { LocalFileRef, Node, Workspace } from "./models";
import type { createNodeCapabilitiesApi } from "./nodeCapabilities";
import { nodeDisplayName } from "./nodeNames";

export function isUploadComputer(node: Node) {
  return node.type === "device" && !node.ephemeral && node.owned === true && node.supports_file_transfer === true &&
    (node.device_type === "desktop" || node.device_type === "server");
}

export function isChatImage(file: File) {
  return imageMimeTypes.has(file.type.toLowerCase()) || (!file.type && /\.(png|jpe?g|webp|gif)$/i.test(file.name));
}

export function previewUploadName(name:string, exists:(candidate:string)=>boolean) {
  const dot=name.lastIndexOf(".");
  const stem=dot>0?name.slice(0,dot):name, ext=dot>0?name.slice(dot):"";
  let next=name;
  for(let n=1;exists(next);n++)next=stem+" ("+n+")"+ext;
  return next;
}

type Upload = {
  signal?: AbortSignal;
  state: Workspace;
  bot_id: string;
  session_id: string;
  prepare?:()=>Promise<unknown>;
  lang: Lang;
  transfers: Pick<ReturnType<typeof createNodeCapabilitiesApi>, "send">;
};

export const transferredDrafts=new WeakSet<LocalFileRef>();

export async function uploadDeviceFile(file: File, {state,lang,transfers,bot_id,session_id,prepare,signal}:Upload): Promise<LocalFileRef> {
  const zh=lang==="zh";
  const target=state.bots.find(bot=>bot.bot_id===bot_id)?.host_node_id;
  if(!file.size)throw Error(zh?"无法上传空文件。":"Cannot upload an empty file.");
  if(!file.name || file.name.trim()!==file.name || file.name==="." || file.name===".." || /[\\/\p{Cc}]/u.test(file.name) || new TextEncoder().encode(file.name).length>255)
    throw Error(zh?"请缩短文件名或移除特殊字符。":"Shorten the file name or remove special characters.");
  const node=state.nodes.find(n=>n.node_id===target&&isUploadComputer(n));
  if(!node||!target)throw Error(zh?"接收设备不可用，无法上传文件。":"The receiving computer is unavailable.");
  const device_name=nodeDisplayName(node,lang);
  if(!node.online)throw Error(zh?`${device_name} 已离线，无法上传文件。`:`${device_name} is offline. Could not upload the file.`);
  await prepare?.();
  try {
    const receipt=await transfers.send(file,target,undefined,signal??new AbortController().signal,()=>{},{bot_id,session_id});
    const path=receipt.saved_path;
    if(receipt.status!=="completed" || receipt.target_node_id!==target || receipt.file_size!==file.size ||
       !/^(?:\/|[a-z]:[\\/])/i.test(path) || /\p{Cc}/u.test(path) || [...path].length>2048)
      throw Error("Missing transfer receipt");
    const name=path.split(/[\\/]/).pop();
    if(!name || name==="." || name==="..")throw Error("Missing file name");
    const ref={node_id:target,device_name,name,path,size_bytes:file.size,is_directory:false};
    transferredDrafts.add(ref);
    return ref;
  } catch {
    throw Error(zh?`上传到 ${device_name} 失败，请检查网络和磁盘空间。`:`Upload to ${device_name} failed. Check the connection and disk space.`);
  }
}
