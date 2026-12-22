import { useEffect, useState, useSyncExternalStore } from "react";
import type { Lang } from "../preferences";
import { Modal } from "./overlays";
import "./pai-host.css";

type Origin = { lang: Lang; device: string; online: boolean | undefined };

export function PaiOrigin({lang, device, online}: Origin) {
  const zh = lang === "zh";
  return <span className="pai-origin">
    <span title={device}>{zh ? "来自 " : "From "}{device}</span>
    <span data-online={online}>{online === undefined ? (zh ? "确认中…" : "Checking…")
      : online ? (zh ? "在线" : "Online") : (zh ? "离线" : "Offline")}</span>
  </span>;
}

const visible = () => !document.hidden && navigator.onLine;
function subscribe(update: () => void) {
  document.addEventListener("visibilitychange", update);
  window.addEventListener("offline", update);
  window.addEventListener("online", update);
  return () => {
    document.removeEventListener("visibilitychange", update);
    window.removeEventListener("offline", update);
    window.removeEventListener("online", update);
  };
}

type ReadMemory = (signal: AbortSignal) => Promise<string>;

// Mount only while requested. The scope changes with sign-in, Pai, host,
// ownership revision and memory invalidation, even across a move back.
export function PaiMemoryDialog({lang, device, online, scope, read, close}: Origin & {
  scope: string; read: ReadMemory; close: () => void;
}) {
  const active = useSyncExternalStore(subscribe, visible);
  const zh = lang === "zh";
  return <Modal title={zh ? "长期记忆" : "Long-term memory"} closeLabel={zh ? "关闭" : "Close"} close={close}>
    <PaiOrigin lang={lang} device={device} online={online}/>
    {online && active && scope ? <MemoryReader key={scope} lang={lang} read={read}/> :
      <p role="status">{online === false ? (zh ? "所在电脑离线，暂无法查看本机记忆。" : "The host is offline. Its memory is unavailable.")
        : (zh ? "暂时无法查看本机记忆。" : "Memory is currently unavailable.")}</p>}
  </Modal>;
}

function MemoryReader({lang, read}: {lang: Lang; read: ReadMemory}) {
  const [text, setText] = useState<string | null>();
  const [attempt, setAttempt] = useState(0);
  const zh = lang === "zh";
  useEffect(() => {
    const controller = new AbortController();
    const {signal} = controller;
    async function load() {
      try {
        const body = await read(signal);
        if (!signal.aborted) setText(body);
      } catch {
        if (!signal.aborted) setText(null);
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
  if (!text.trim()) return <p role="status">{zh ? "还没有长期记忆" : "No long-term memory yet"}</p>;
  return <div className="pai-memory">
    <small className="muted">{zh ? "只读" : "Read only"}</small>
    <p>{text}</p>
  </div>;
}
