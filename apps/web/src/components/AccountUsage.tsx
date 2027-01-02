import { recoverRead } from "../api/recoverRead";
import { ChartColumn, ChevronRight } from "lucide-react";
import { PhoneProfileGroup } from "./HostExtensions";
import { useContext, useState, useSyncExternalStore } from "react";
import type { Lang } from "../preferences";
import { Modal } from "./overlays";
import "./account-usage.css";

const periods = [1, 7, 30] as const;
export type UsageDays = typeof periods[number];
export type ModelUsage = { model: string; chat: number; execution: number };
export type UsageSource = {
  canRead: () => boolean;
  summary: (signal: AbortSignal) => Promise<{ used: number; limit: number | null } | null>;
  breakdown: (days: UsageDays, signal: AbortSignal) => Promise<ModelUsage[] | null>;
};

function count(value: number) {
  if (!Number.isSafeInteger(value) || value < 0) throw new Error("Invalid count");
  return value;
}

function formatTokenUsage(value: number, lang: Lang) {
  if (value < 1_000) return String(value);
  const millions = value >= 999_950;
  const step = millions ? 100_000n : 100n;
  const tenths = (BigInt(value) + step / 2n) / step;
  const exact = value.toLocaleString(lang);
  return <abbr title={exact} aria-label={exact}>{`${tenths / 10n}.${tenths % 10n}${millions ? "M" : "K"}`}</abbr>;
}

function totals(rows: ModelUsage[] | null) {
  if (rows === null) return null;
  let chat = 0, execution = 0;
  const models = new Map<string, number>();
  for (const row of rows) {
    if (!row.model.trim()) throw new Error("Missing model");
    chat += count(row.chat);
    execution += count(row.execution);
    models.set(row.model, (models.get(row.model) ?? 0) + row.chat + row.execution);
  }
  return { chat, execution, total: count(chat + execution), models: [...models].sort((a, b) => b[1] - a[1]) };
}

// Only observed, uncached reads can start. Transient readiness changes never evict data.
function resource<T>(canRead: () => boolean, read: (signal: AbortSignal) => Promise<T>) {
  const listeners = new Set<() => void>();
  let value: T | "error" | "revoked" | undefined;
  let cancel: (() => void) | undefined;
  let stale = true;
  function publish(next: typeof value) {
    value = next;
    listeners.forEach(notify => notify());
  }
  function resume() {
    if (!listeners.size || cancel || !stale || !canRead()) return;
    cancel = recoverRead(signal => {
      if (!listeners.size || !canRead()) throw new DOMException("Inactive", "AbortError");
      return read(signal);
    }, result => {
      cancel = undefined;
      if (!canRead()) return;
      stale = false;
      publish(result);
    }, error => {
      cancel = undefined;
      if (!listeners.size || !canRead()) return;
      const status = (error as {status?:number})?.status;
      if (status === 401 || status === 403) publish("revoked");
      else if (value === undefined) publish("error");
      stale = false;
    });
  }
  return {
    snapshot: () => value,
    subscribe(notify: () => void) {
      listeners.add(notify);
      resume();
      return () => { listeners.delete(notify); };
    },
    resume,
    reset(revoke: boolean) {
      if (value === "revoked") return;
      cancel?.();
      cancel = undefined;
      stale = !revoke;
      if (revoke) publish("revoked");
      else queueMicrotask(resume);
    },
  };
}

let nextSession = 0;
// The owner creates one instance per login and account grant, even on same-account re-login.
export function createUsageSession(source: UsageSource) {
  const summary = resource(source.canRead, async signal => {
    const data = await source.summary(signal);
    return data && { used: count(data.used), limit: data.limit === null ? null : count(data.limit) };
  });
  const details = periods.map(days => resource(source.canRead, async signal => totals(await source.breakdown(days, signal))));
  const all = [summary, ...details];
  return {
    id: ++nextSession, summary,
    detail: (days: UsageDays) => details[periods.indexOf(days)],
    resume: () => all.forEach(item => void item.resume()),
    invalidate: () => all.forEach(item => item.reset(false)),
    revoke: () => all.forEach(item => item.reset(true)),
  };
}

type Props = { session: ReturnType<typeof createUsageSession>; lang: Lang };

export function AccountUsage(props: Props) {
  return <UsageCard key={props.session.id} {...props}/>;
}

function UsageCard({ session, lang }: Props) {
  const grouped = useContext(PhoneProfileGroup);
  const [open, setOpen] = useState(false);
  const summary = useSyncExternalStore(session.summary.subscribe, session.summary.snapshot);
  if (summary === "revoked") return null;
  const zh = lang === "zh";
  const title = zh ? "Token 用量" : "Token usage";
  const subtitle = summary === undefined ? (zh ? "加载中…" : "Loading…")
    : summary === "error" ? (zh ? "暂时无法加载" : "Usage unavailable")
    : summary === null ? (zh ? "暂无用量数据" : "No usage data")
    : <>{zh ? "累计已用 " : "All-time used "}{formatTokenUsage(summary.used, lang)}
      {summary.limit !== null && (zh ? " / 额度 " : " / Limit ") + summary.limit.toLocaleString(lang)}</>;
  const entry = <button type="button" className="profile-item" aria-haspopup="dialog" onClick={() => setOpen(true)}>
    <ChartColumn aria-hidden/>
    <span>{title}{!grouped && <small aria-live="polite">{subtitle}</small>}</span>
    <ChevronRight size={17} aria-hidden/>
  </button>;
  return <>
    {grouped ? entry : <div className="profile-card usage-card">{entry}</div>}
    {open && <Modal title={title} className="usage-dialog" closeLabel={zh ? "关闭" : "Close"} close={() => setOpen(false)}>
      {grouped && <p className="muted" aria-live="polite">{subtitle}</p>}
      <UsageDetails session={session} lang={lang}/>
    </Modal>}
  </>;
}

function UsageDetails({ session, lang }: Props) {
  const [days, setDays] = useState<UsageDays>(1);
  const selected = session.detail(days);
  const data = useSyncExternalStore(selected.subscribe, selected.snapshot);
  const zh = lang === "zh";
  return <>
    <div className="usage-periods" role="group" aria-label={zh ? "统计周期" : "Period"}>
      {periods.map(n => <button type="button" key={n} aria-pressed={days === n} onClick={() => setDays(n)}>
        {n === 1 ? (zh ? "今日" : "Today") : zh ? `近 ${n} 天` : `Last ${n} days`}
      </button>)}
    </div>
    <div aria-live="polite">
      {data === undefined ? (zh ? "加载中…" : "Loading…")
        : data === "error" ? (zh ? "暂时无法加载" : "Usage unavailable")
        : data === null ? (zh ? "暂无用量数据" : "No usage data")
        : data !== "revoked" && <>
          <div className="usage-total">{zh ? "周期总量" : "Period total"}<strong>{formatTokenUsage(data.total, lang)}</strong></div>
          <dl>
            <div><dt>{zh ? "对话" : "Chat"}</dt><dd>{formatTokenUsage(data.chat, lang)}</dd></div>
            <div><dt>{zh ? "执行" : "Execution"}</dt><dd>{formatTokenUsage(data.execution, lang)}</dd></div>
          </dl>
          <h3>{zh ? "按模型" : "By model"}</h3>
          {data.models.length ? <dl>{data.models.map(([name, total]) =>
            <div key={name}><dt>{name}</dt><dd>{formatTokenUsage(total, lang)}</dd></div>)}</dl>
            : (zh ? "本周期暂无用量" : "No usage this period")}
        </>}
    </div>
  </>;
}
