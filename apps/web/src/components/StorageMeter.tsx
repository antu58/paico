import {useLayoutEffect, useRef, useState} from "react";
import type {Node} from "../api/models";
import type {Lang} from "../preferences";
import {Section} from "./ui";
import "./storage-meter.css";

type Bytes = number | null | undefined;
const valid = (n:Bytes): n is number => typeof n==="number" && Number.isSafeInteger(n) && n >= 0;
function size(bytes:Bytes) {
  if (!valid(bytes)) return "—";
  const units = ["B","KiB","MiB","GiB","TiB"];
  let i = 0;
  while (bytes >= 1024 && i<units.length-1) { bytes /= 1024; i++; }
  return Number(bytes.toFixed(2))+" "+units[i];
}

type MeterProps = {
  title:string; lang:Lang; totalBytes:Bytes; usedBytes:Bytes; paiBytes?:Bytes;
  showsBreakdown?:boolean; online?:boolean; calculating?:boolean;
};

// Only the free segment may contain text. Measure the actual font, also on resize.
function Bar({used,primary,free,lang,breakdown}:{
  used:number; primary:number; free:number; lang:Lang; breakdown:boolean;
}) {
  const label = useRef<HTMLSpanElement>(null);
  const [inside,setInside] = useState(false);
  useLayoutEffect(()=>{
    const text = label.current!, segment = text.parentElement!;
    const fit = () => setInside(segment.clientWidth >= text.offsetWidth + 12 && text.offsetWidth > 0);
    fit();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(fit);
    observer.observe(segment);
    observer.observe(text);
    return ()=>observer.disconnect();
  },[free]);
  return <>
    <div className="storage-bar" aria-hidden={!inside} role="img" aria-label={(lang==="zh"?"剩余 ":"Free ")+size(free)}>
      {primary>0 && <span style={{width:100*primary/(used+free)+"%"}}/>}
      {used>primary && <span className="storage-other" style={{width:100*(used-primary)/(used+free)+"%"}}/>}
      <span className="storage-free"><span ref={label} style={{visibility:inside?"visible":"hidden"}}>{size(free)}</span></span>
    </div>
    {!breakdown && !inside && <span className="storage-outside">{lang==="zh"?"剩余":"Free"} {size(free)}</span>}
    {breakdown && <Legend lang={lang} free={free} inside={inside} pai={primary} other={used-primary}/>}
  </>;
}

function Legend({lang,pai,other,free,inside}:{
  lang:Lang; pai?:Bytes; other?:Bytes; free?:Bytes; inside?:boolean;
}) {
  const zh = lang==="zh";
  return <div className="storage-legend">
    <span>{zh?"派派占用":"Pais"} {size(pai)}</span>
    <span className="storage-other">{zh?"其他":"Other"} {size(other)}</span>
    <span className="storage-free">{zh?"剩余":"Free"} {!inside && size(free)}</span>
  </div>;
}

export function StorageMeter({title,lang,totalBytes:total,usedBytes:used,paiBytes:pai,
  showsBreakdown=pai!=null,online=true,calculating=false}:MeterProps) {
  const zh = lang==="zh";
  const unavailable = zh?"暂不可用":"Unavailable";
  const ready = online && !calculating;
  const free = ready && valid(total) && valid(used) ? Math.max(0,total-used) : undefined;
  const primary = showsBreakdown ? (valid(pai) && valid(used) && pai>used ? undefined : pai) : used;
  const over = valid(used) && valid(total) && used>total;
  return <div className="storage-meter">
    <div className="storage-caption">
      <strong>{title}</strong>
      <span>{!online ? unavailable : calculating ? (zh?"计算中…":"Calculating…") :
        !valid(total) ? unavailable :
        <>{zh?"已使用":"Used"} {size(used)} / {size(total)}{over && <em> · {zh?"超出":"Over by"} {size(used-total)}</em>}</>}</span>
    </div>
    {valid(total) && total>0 && free!==undefined && valid(used) && valid(primary) ?
      <Bar used={used} primary={primary} free={free} lang={lang} breakdown={showsBreakdown}/> :
      ready && showsBreakdown && valid(total) &&
        <Legend lang={lang} free={free} pai={primary}/>}
  </div>;
}

export function DeviceDisks({node,lang,pending,quiet,action}:{action?:React.ReactNode;node:Node;lang:Lang;pending:boolean;quiet?:boolean}) {
  const zh = lang==="zh", m = node.metrics, fallback = zh?"硬盘":"Disk";
  // Legacy clients report one volume. An explicit null or empty list supersedes it.
  const volumes = m?.disks===undefined && valid(m?.disk_total_bytes) && valid(m?.disk_used_bytes)
    ? [{id:"legacy",name:fallback,total_bytes:m.disk_total_bytes,used_bytes:m.disk_used_bytes,free_bytes:m.disk_total_bytes-m.disk_used_bytes}]
    : m?.disks;
  const disks = node.online && !pending && Array.isArray(volumes) ? volumes.filter(d=>d && typeof d.id==="string" && d.id) : [];
  if (quiet && !disks.length && !action) return null;
  const names = disks.map(d=>typeof d.name==="string" && d.name.trim() || fallback);
  const seen = new Map<string,number>();
  const rows = disks.map(({id,total_bytes:total,used_bytes:used,free_bytes:free},i)=>{
    const name = names[i];
    seen.set(name,(seen.get(name) ?? 0)+1);
    const title = names.indexOf(name)===names.lastIndexOf(name) ? name : name+" "+seen.get(name);
    const complete = valid(total) && total>0 && valid(used) && valid(free) && total-used===free;
    return {id,title,total:complete?total:null,used};
  });
  return <Section title={zh?"存储空间":"Storage"} action={action}>
    {!disks.length ? <span className="muted small">{pending ? (zh?"确认中…":"Checking…") : (zh?"暂不可用":"Unavailable")}</span> :
      <div className="device-disks">
        {rows.map(({id,title,total,used})=>
          <StorageMeter key={id} lang={lang} title={title} totalBytes={total} usedBytes={used}/>)}
        {rows.some(row=>row.total!==null) && <div className="storage-legend">
          <span>{zh?"已用":"Used"}</span><span className="storage-free">{zh?"剩余":"Free"}</span>
        </div>}
      </div>}
  </Section>;
}
