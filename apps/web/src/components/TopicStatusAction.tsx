import { useRef, useState } from "react";
import { Archive, ArchiveRestore } from "lucide-react";
import type { Session } from "../api/models";
import { useTopics } from "../api/topics";
import type { Lang } from "../preferences";

export function useTopicAction(lang: Lang) {
  const lock = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function run(action: ()=>Promise<void>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try { await action(); }
    catch (e) {
      const {status,code} = (e ?? {}) as {status?:number;code?:string};
      const zh = lang === "zh";
      setError(status === 403 || status === 404 ? (zh ? "此话题不可用。" : "Topic unavailable.") :
        code === "TOPIC_BUSY" ? (zh ? "话题正在忙，请稍后再试。" : "Topic is busy. Try again later.") :
        (zh ? "操作未完成，请重试。" : "Couldn’t finish. Try again."));
    } finally { lock.current = false; setBusy(false); }
  }
  return {run,busy,feedback:error && <small role="alert" className="topic-error">{error}</small>};
}

export function TopicStatusAction({session,lang,done}: {session:Session;lang:Lang;done?:()=>void}) {
  const {change} = useTopics();
  const {run,busy,feedback} = useTopicAction(lang);
  const zh = lang === "zh", archived = session.topic_status === "archived";
  const Icon = archived ? ArchiveRestore : Archive;
  const label = archived ? (zh ? "重新激活" : "Reactivate") : (zh ? "归档话题" : "Archive topic");
  return <>
    <button type="button" className={done ? "edit-title-action" : "secondary"} disabled={busy}
      onClick={()=>run(async()=>{await change(session,archived ? "active" : "archived");done?.();})}>
      {done && <Icon size={15} aria-hidden/>}{busy ? (zh ? "处理中…" : "Working…") : label}
    </button>
    {feedback}
  </>;
}
