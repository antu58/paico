import { useEffect, useRef, useState } from "react";
import type { Agent, Node, QuotaWindow } from "../api/models";
import { Popover } from "./overlays";
import { Dot } from "./ui";

type Lang = "zh" | "en";
type MetricPart = { text: string; high?: boolean; detail?: string };
const percent = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= 100;
const capacity = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0;
const rounded = (v: number) => String(Math.round(v));
const gb = (v: number) => v < 1024 ** 3 ? (v / 1024 ** 3).toFixed(1) : rounded(v / 1024 ** 3);

export function hardwareParts(node: Node, lang: Lang, compact = false): MetricPart[] {
  if (!node.online || node.type === "cloud" || !["desktop", "server"].includes(node.device_type || "desktop")) return [];
  const m = node.metrics;
  if (!m) return [];
  const parts: MetricPart[] = [];
  if (percent(m.cpu_percent)) parts.push({ text: `CPU ${rounded(m.cpu_percent)}%`, high: m.cpu_percent >= 85 });
  if (capacity(m.memory_used_bytes) && capacity(m.memory_total_bytes) && m.memory_total_bytes > 0 && m.memory_used_bytes <= m.memory_total_bytes) parts.push({text: `${lang === "zh" ? "内存" : "Memory"} ${compact?rounded(m.memory_used_bytes/m.memory_total_bytes*100)+"%":`${gb(m.memory_used_bytes)}/${gb(m.memory_total_bytes)} GB`}`, high: m.memory_used_bytes/m.memory_total_bytes>=.9});
  if (m.gpu_name && percent(m.gpu_percent)) parts.push({ text: `GPU ${rounded(m.gpu_percent)}%`, high: m.gpu_percent >= 85, detail: m.gpu_name });
  if (capacity(m.disk_used_bytes) && capacity(m.disk_total_bytes) && m.disk_total_bytes > 0 && m.disk_used_bytes <= m.disk_total_bytes) {
    parts.push({text: `${lang === "zh" ? "硬盘" : "Disk"} ${compact?rounded(m.disk_used_bytes/m.disk_total_bytes*100)+"%":`${gb(m.disk_used_bytes)}/${gb(m.disk_total_bytes)} GB`}`, high: m.disk_used_bytes / m.disk_total_bytes >= .9});
  }
  return parts;
}

export function DeviceRuntime({node, lang}: {node: Node; lang: Lang}) {
  const status = node.online ? (lang === "zh" ? "设备在线" : "Device online") : (lang === "zh" ? "设备离线" : "Device offline");
  return <div className="device-runtime hardware-detail">
    <span className="device-status"><Dot online={node.online}/>{status}</span>
    {node.os_version && <span className="device-os">{node.os_version}</span>}
    {hardwareParts(node,lang).map(part=><span key={part.text} title={part.detail}>{part.text}</span>)}
  </div>;
}

export function resetLabel(date: string | undefined, lang: Lang, now: number): string {
  const delta = date ? Date.parse(date) - now : NaN;
  if (!Number.isFinite(delta) || delta <= 0) return "";
  const minutes = Math.ceil(delta / 60000);
  const days = Math.floor(minutes / 1440), hours = Math.floor(minutes % 1440 / 60), remainder = minutes % 60;
  const parts = days ? [[days,"天","d"],[hours,"小时","h"]] : hours ? [[hours,"小时","h"],[remainder,"分钟","m"]] : [[remainder,"分钟","m"]];
  const value = parts.filter(([n])=>n).map(([n,zh,en])=>String(n)+(lang==="zh"?zh:en)).join(lang==="zh"?"":" ");
  return lang === "zh" ? value+"后重置" : "Resets in "+value;
}

const windowUnits: Record<string, [string, string, string]> = {
  分钟:["m","分钟","minute"], 分:["m","分钟","minute"], minute:["m","分钟","minute"], min:["m","分钟","minute"], m:["m","分钟","minute"],
  小时:["h","小时","hour"], hour:["h","小时","hour"], hr:["h","小时","hour"], h:["h","小时","hour"],
  天:["d","天","day"], 日:["d","天","day"], day:["d","天","day"], d:["d","天","day"],
  周:["w","周","week"], week:["w","周","week"], w:["w","周","week"],
};
function windowName(name: string, lang: Lang) {
  const match = name.trim().match(/^(\d+)\s*[- ]?\s*(分钟|分|小时|天|日|周|minutes?|mins?|m|hours?|hrs?|h|days?|d|weeks?|w)\s*(?:窗口|window)?$/i);
  const unit=match && (windowUnits[match[2].toLowerCase()] || windowUnits[match[2].toLowerCase().replace(/s$/,"")]);
  return match && unit ? {short:match[1]+unit[0],full:match[1]+(lang==="zh"?unit[1]:"-"+unit[2]+" window")} : {short:name.trim(),full:name.trim()};
}

// Older snapshots embedded the model group in the window name. Prefer the
// structured field, but preserve the display of cached windows as well.
function quotaWindowName(window: QuotaWindow) {
  const group = typeof window.group === "string" ? window.group.trim() : "";
  const name = window.name.trim();
  const separator = name.indexOf(" · ");
  if (!group && separator > 0) {
    const prefix = name.slice(0,separator).trim(), suffix = name.slice(separator+3).trim();
    if (prefix && suffix) return {group:prefix,name:suffix};
  }
  return {group,name};
}

type QuotaSource = Pick<Agent,"enabled"|"quota">;
export function quotaParts(agent: QuotaSource, lang: Lang, now = Date.now()) {
  if (!agent.enabled || !Array.isArray(agent.quota?.windows)) return [];
  return agent.quota.windows.flatMap(w=>{
    if (!w || typeof w.name !== "string" || !w.name.trim() || !percent(w.used_percent)) return [];
    const {group,name} = quotaWindowName(w);
    const {short,full} = windowName(name,lang);
    const remaining = Math.max(0,Math.min(100,Math.round(100-w.used_percent)));
    const reset = resetLabel(w.resets_at,lang,now);
    const description = (lang==="zh"?full+"剩余 "+remaining+"%":full+": "+remaining+"% remaining")+(reset?" · "+reset:"");
    return [{group,short,remaining,reset,description}];
  });
}

type QuotaPart = ReturnType<typeof quotaParts>[number];
function groupQuotaParts(parts: QuotaPart[]) {
  const groups = new Map<string,QuotaPart[]>();
  for (const part of parts) {
    if (!groups.has(part.group)) groups.set(part.group,[]);
    groups.get(part.group)!.push(part);
  }
  return Array.from(groups,([name,windows])=>({name,windows}));
}

function QuotaRow({part,open}: {part: QuotaPart;open:boolean}) {
  return <button type="button" className="quota-window" aria-label={part.group?part.group+" · "+part.description:part.description} aria-expanded={open}>
      <span className="quota-window-label">{part.short}</span>
      <span className="quota-track"><span className={"quota-fill"+(part.remaining<=15?" low":"")} style={{width:part.remaining+"%"}}/></span>
      <span className="quota-percent">{part.remaining}%</span>
      {part.reset&&<span className="quota-reset">{part.reset}</span>}
  </button>;
}

export function AgentQuotaLine({agent,lang}: {agent: QuotaSource;lang: Lang}) {
  const anchor=useRef<HTMLDivElement>(null);
  const [open,setOpen]=useState(false);
  const [now,setNow]=useState(Date.now);
  const windows=agent.quota?.windows;
  useEffect(()=>{
    if(!Array.isArray(windows))return;
    const next=Math.min(...windows.map(w=>Date.parse(w?.resets_at||"")).filter(t=>t>now));
    if(!Number.isFinite(next))return;
    const timer=setTimeout(()=>setNow(Date.now()),Math.min(60_000,Math.max(1,next-Date.now())));
    return ()=>clearTimeout(timer);
  },[windows,now]);
  const active=Array.isArray(windows)?windows.filter(w=>!w?.resets_at||Date.parse(w.resets_at)>now):[];
  const groups = groupQuotaParts(quotaParts({enabled:agent.enabled,quota:{windows:active}},lang,now));
  if (!groups.length) return null;
  const shared = agent.quota?.scope==="shared";
  const label = shared?(lang==="zh"?"共享额度":"Shared quota"):(lang==="zh"?"剩余用量":"Remaining usage");
  return <>
    <div ref={anchor} className="agent-quota-line" role="group" aria-label={label}
      onPointerEnter={event=>{if(event.pointerType==="mouse")setOpen(true);}}
      onPointerLeave={event=>{if(event.pointerType==="mouse"&&!event.currentTarget.querySelector(":focus-visible"))setOpen(false);}}
      onFocus={event=>{if((event.target as HTMLElement).matches(":focus-visible"))setOpen(true);}}
      onBlur={event=>{if(!event.currentTarget.contains(event.relatedTarget))setOpen(false);}}
      onClick={()=>setOpen(true)}>
      {groups.map(({name,windows},index)=><div className="quota-group" key={name}>
        {(name||(shared&&index===0))&&<div className="quota-group-heading">
          {name&&<div className="quota-group-title">{name}</div>}
          {shared&&index===0&&<span className="quota-scope-label">{label}</span>}
        </div>}
        {windows.map((part,i)=><QuotaRow part={part} open={open} key={i}/>)}
      </div>)}
    </div>
    {open&&<Popover anchor={anchor} autoFocus={false} role="tooltip" className="quota-tooltip" label={label} close={()=>setOpen(false)} placement="above">
      {shared&&<div className="quota-tooltip-scope">{label}</div>}
      {groups.map(({name,windows})=><div className="quota-tooltip-group" key={name}>
        {name&&<div className="quota-tooltip-title">{name}</div>}
        {windows.map((part,i)=><div key={i}>{part.description}</div>)}
      </div>)}
    </Popover>}
  </>;
}
