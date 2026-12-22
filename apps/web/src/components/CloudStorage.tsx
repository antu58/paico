import { useState } from "react";
import { ChevronRight } from "lucide-react";
import { Modal } from "./ui";
import { formatStorage, storageTone, validUsage } from "../api/cloudStorage";
import type { Node } from "../api/models";

export function CloudStorage({node,lang}: {node?:Node; lang:"zh"|"en"}) {
  const [open,setOpen]=useState(false);
  const usage = node?.cloud_storage;
  const zh = lang === "zh";
  if (!validUsage(usage)) {
    return <span className="cloud-storage">{zh ? "云空间用量暂不可用" : "Storage usage unavailable"}</span>;
  }
  const tone = storageTone(usage.used_bytes,usage.quota_bytes);
  const segments = [[zh ? "派派" : "Pais",usage.bot_used_bytes],[zh ? "任务" : "Tasks",usage.worker_used_bytes],[zh ? "闲置" : "Free",usage.free_bytes]] as const;
  const used=formatStorage(usage.used_bytes);
  const title=zh?"个人云空间":"Personal Cloud Space";
  return <div className="storage-details">
    <button className="storage-open" onClick={()=>setOpen(true)}>
      <span>{zh?"已用 "+used:used+" used"}</span><span>{zh?"查看":"View"}<ChevronRight size={16}/></span>
    </button>
    <span className={"cloud-storage " + tone}>
    <span className="cloud-storage-track" aria-hidden="true">{segments.map(([label,bytes],index) => bytes > 0 &&
      <span key={label} className={"storage-color-" + index} style={{flexGrow:bytes / Math.max(usage.used_bytes + usage.free_bytes,1)}}/>)}</span>
    <span className="storage-legend">{segments.map(([label,bytes],index) =>
      <span key={label}><i className={"storage-color-" + index}/>{label} {formatStorage(bytes)}</span>)}
      <span>{zh ? "共" : "Total"} {formatStorage(usage.quota_bytes)}</span>
    </span>
    {tone !== "normal" && <span className="cloud-storage-hint">{tone === "full" ? (zh ? "空间已满" : "Storage full") : (zh ? "空间即将用尽" : "Nearly full")}</span>}
    </span>
    {open && <Modal className="storage-dialog" title={title} close={()=>setOpen(false)} closeLabel={zh?"关闭":"Close"}>
      <div className="storage-breakdown">
        <strong>{zh?"已用 "+used:used+" used"} / {formatStorage(usage.quota_bytes)}</strong>
        {segments.map(([name,bytes],i)=><div key={name}><i className={"storage-color-"+i}/>{name}
          <span>{formatStorage(bytes)} · {Math.round(bytes/usage.quota_bytes*100)}%</span></div>)}
      </div>
    </Modal>}
  </div>;
}
