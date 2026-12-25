import { useLayoutEffect, useRef, useState } from "react";
import type { Message } from "../api/models";
import type { Lang } from "../preferences";

type Counts = NonNullable<Message["memory_update"]>;

export function memoryLabels({added,edited,removed}: Counts, lang: Lang) {
  const zh = lang === "zh";
  const parts = [
    added && (zh ? `已添加 ${added} 项` : `${added} added`),
    edited && (zh ? `已更正 ${edited} 项` : `${edited} edited`),
    removed && (zh ? `已移除 ${removed} 项` : `${removed} removed`),
  ].filter(Boolean);
  const total = added + edited + removed;
  return {
    full: (zh ? "记忆已更新 · " : "Memory updated · ") + parts.join(zh ? "、" : ", "),
    short: zh ? `记忆已更新 · 共变更 ${total} 项` : `Memory updated · ${total} change${total===1?"":"s"}`,
  };
}

export function SystemNote({counts,lang,id}: {counts?:Counts; lang:Lang; id:string}) {
  const labels = counts && memoryLabels(counts,lang);
  const full = labels?.full ?? (lang === "zh" ? "已整理较早对话上下文" : "Earlier context summarized");
  const measureWidth = counts && !(counts.added && counts.edited && counts.removed);
  const row = useRef<HTMLDivElement>(null);
  const [narrow,setNarrow] = useState(false);
  useLayoutEffect(() => {
    const column = row.current;
    if (!column || !measureWidth) return;
    const measure = column.firstElementChild!;
    const fit = () => setNarrow(measure.getBoundingClientRect().width > column.clientWidth);
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(column);
    observer.observe(measure);
    return () => observer.disconnect();
  }, [full,measureWidth]);
  return <div ref={row} className="memory-update-row" data-message-id={id}>
    {measureWidth && <span aria-hidden="true" data-label={full}/>}
    <div className="memory-update" role="note" aria-label={full}>
      <span aria-hidden="true">{labels && (!measureWidth || narrow) ? labels.short : full}</span>
    </div>
  </div>;
}
