import type { MemoryLease } from "../api/hostSync";
import type { ReadHostMemory } from "../api/hostMemory";
import { useEffect, useState, useSyncExternalStore } from "react";
import type { Lang } from "../preferences";
import { Modal } from "./overlays";
import "./pai-host.css";

type Origin = { lang: Lang; device: string; online: boolean | undefined };

export function PaiOrigin({lang, device, online, stale}: Origin & {stale?:boolean}) {
  const zh = lang === "zh";
  return <span className="pai-origin">
    <span title={device}>{zh ? "来自 " : "From "}{device}</span>
    <span data-online={stale ? undefined : online}>{online === undefined ? (zh ? "确认中…" : "Checking…")
      : online && stale ? (zh ? "上次在线" : "Last seen online") : online ? (zh ? "在线" : "Online") : (zh ? "离线" : "Offline")}</span>
  </span>;
}

// A lease is issued after the current SSE connection and workspace agree.
// Never revive one after a page resumes, even if the same device is online.
export function PaiMemoryDialog({lang, device, online, lease, entry, read, close}: Origin & {
  lease?: MemoryLease; entry?: string; read: ReadHostMemory; close: () => void;
}) {
  const active = useSyncExternalStore(update => {
    lease?.signal.addEventListener("abort", update);
    return () => lease?.signal.removeEventListener("abort", update);
  }, () => Boolean(lease && !lease.signal.aborted && !document.hidden && navigator.onLine));
  const zh = lang === "zh";
  return <Modal title={zh ? "长期记忆" : "Long-term memory"} closeLabel={zh ? "关闭" : "Close"} close={close}>
    <PaiOrigin lang={lang} device={device} online={online && !active ? undefined : online}/>
    {online && active && lease ? <MemoryReader key={lease.generation + "/" + entry}
      lang={lang} lease={lease} entry={entry} read={read}/> :
      <p role="status">{online === false ? (zh ? "宿主机离线，暂不可查看。" : "The host is offline. Its memory is unavailable.")
        : (zh ? "暂时无法查看本机记忆。" : "Memory is currently unavailable.")}</p>}
  </Modal>;
}

function MemoryReader({lang, lease, entry, read}: {
  lang: Lang; lease: MemoryLease; entry?: string; read: ReadHostMemory;
}) {
  const [text, setText] = useState<string | null>();
  const [attempt, setAttempt] = useState(0);
  const zh = lang === "zh";
  useEffect(() => {
    const controller = new AbortController();
    const {signal} = controller;
    async function load() {
      try {
        const body = await read(lease, signal, entry);
        if (!signal.aborted && !lease.signal.aborted) setText(body);
      } catch {
        if (!signal.aborted && !lease.signal.aborted) setText(null);
      }
    }
    void load();
    return () => controller.abort();
  }, [attempt]);
  if (text === undefined) return <p role="status">{zh ? "正在读取记忆…" : "Reading memory…"}</p>;
  if (text === null) return <>
    <p role="alert">{zh ? "无法读取本机记忆。" : "Couldn’t read memory on this device."}</p>
    <button className="secondary" onClick={() => { setText(undefined); setAttempt(n => n + 1); }}>{zh ? "重试" : "Retry"}</button>
  </>;
  if (text === "") return <p role="status">{zh ? "还没有长期记忆" : "No long-term memory yet"}</p>;
  return <div className="pai-memory">
    <small className="muted">{zh ? "只读" : "Read only"}</small>
    <p>{text}</p>
  </div>;
}
