import {hostMode} from "./hostMode";
import type { Lang } from "../preferences";
import { imageMimeTypes, maxAttachmentBytes } from "./attachments";
import { quotaExceededCode } from "./cloudStorage";
import type { LocalFileRef, Node, SkiffApi, Workspace } from "./models";
import type { createNodeCapabilitiesApi } from "./nodeCapabilities";
import { nodeDisplayName } from "./nodeNames";

export function isUploadComputer(node: Node) {
  return node.type === "device" && !node.ephemeral && (hostMode ? node.owned === true : node.owned !== false) && node.supports_file_transfer === true &&
    (node.device_type === "desktop" || node.device_type === "server");
}

export function isChatImage(file: File) {
  return imageMimeTypes.has(file.type.toLowerCase()) || (!file.type && /\.(png|jpe?g|webp|gif)$/i.test(file.name));
}

// Keep the preview cloud and computer receipts consistent with receiver-side
// collision handling, including dot files and files without an extension.
export function previewUploadName(name:string, exists:(candidate:string)=>boolean) {
  const dot=name.lastIndexOf(".");
  const stem=dot>0?name.slice(0,dot):name, ext=dot>0?name.slice(dot):"";
  let next=name;
  for(let n=1;exists(next);n++)next=stem+" ("+n+")"+ext;
  return next;
}

type Upload = {
  state: Workspace;
  lang: Lang;
  bot_id: string;
  session_id: string;
  prepare?: () => Promise<unknown>;
  api: Pick<SkiffApi, "uploadCloudFile">;
  transfers: Pick<ReturnType<typeof createNodeCapabilitiesApi>, "send">;
};

// Preserve an ambiguous attempt while the selected file is retained. Once
// acknowledged, a new upload of the same File is a distinct user intent.
const pendingUploads = new WeakMap<File, Map<string,string>>();

// Capture the selected device at selection time. Neither a failed send nor an
// incomplete workspace projection authorizes trying a different destination.
export async function uploadDeviceFile(file: File, upload: Upload): Promise<LocalFileRef> {
  const {state,lang,bot_id,session_id,prepare,api,transfers}=upload;
  const zh=lang==="zh";
  if(state.default_upload_node_id===null || hostMode && !state.default_upload_node_id)throw Error(zh?"请先选择上传设备。":"Choose an upload device first.");
  const target=state.default_upload_node_id??"cloud";
  if(!file.size)throw Error(zh?"无法上传空文件。":"Cannot upload an empty file.");
  if(!file.name || file.name.trim()!==file.name || file.name==="." || file.name===".." || /[\\/\p{Cc}]/u.test(file.name) || new TextEncoder().encode(file.name).length>255)
    throw Error(zh?"请缩短文件名或移除特殊字符。":"Shorten the file name or remove special characters.");
  if(!hostMode && target==="cloud") {
    if(file.size>maxAttachmentBytes)throw Error(zh?"单个文件不能超过 20 MB。":"Files must be 20 MB or smaller.");
    try {
      await prepare?.();
      const scope=JSON.stringify([state.account?.user_id,bot_id,session_id]);
      const attempts=pendingUploads.get(file)??new Map<string,string>();
      const client_upload_id=attempts.get(scope)??crypto.randomUUID();
      attempts.set(scope,client_upload_id);
      pendingUploads.set(file,attempts);
      const ref=await api.uploadCloudFile(file,{session_id,bot_id,client_upload_id});
      if(ref.node_id!=="cloud" || !ref.name || ref.path!==`/uploads/${session_id}/${ref.name}` || ref.size_bytes!==file.size || ref.is_directory!==false)
        throw Error("Invalid cloud upload receipt");
      attempts.delete(scope);
      return ref;
    } catch(error) {
      const {code,status}=(error??{}) as {code?:string;status?:number};
      if(code===quotaExceededCode || status===507)
        throw Error(zh?"个人云空间不足，无法上传文件。":"Personal Cloud Space is full. Could not upload the file.");
      if(status===429)throw Error(zh?"个人云空间正忙，请稍后重试。":"Personal Cloud Space is busy. Try again shortly.");
      throw Error(zh?"上传到个人云空间失败，请稍后重试。":"Upload to Personal Cloud Space failed. Try again shortly.");
    }
  }
  const node=state.nodes.find(n=>n.node_id===target&&isUploadComputer(n));
  if(!node)throw Error(zh?"接收设备不可用，无法上传文件。":"The receiving computer is unavailable.");
  const device_name=nodeDisplayName(node,lang);
  if(!node.online)throw Error(zh?`${device_name} 已离线，无法上传文件。`:`${device_name} is offline. Could not upload the file.`);
  try {
    const receipt=await transfers.send(file,target,undefined,new AbortController().signal,()=>{});
    const path=receipt.saved_path;
    if(receipt.status!=="completed" || receipt.target_node_id!==target || receipt.file_size!==file.size ||
       !/^(?:\/|[a-z]:[\\/])/i.test(path) || /\p{Cc}/u.test(path) || [...path].length>2048)
      throw Error("Missing transfer receipt");
    const name=path.split(/[\\/]/).pop();
    if(!name || name==="." || name==="..")throw Error("Missing file name");
    return {node_id:target,device_name,name,path,size_bytes:file.size,is_directory:false};
  } catch {
    throw Error(zh?`上传到 ${device_name} 失败，请检查网络和磁盘空间。`:`Upload to ${device_name} failed. Check the connection and disk space.`);
  }
}
