import { Ellipsis } from "lucide-react";
import { Modal, Popover } from "./overlays";
import { useToast } from "./Toast";
import { useEffect, useRef, useState } from "react";
import { desktop, type SkillCacheResult, type SkillCacheStats } from "../desktop";
import type { Lang } from "../preferences";

function formatBytes(bytes: number, lang: Lang): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let index = 0;
  while (bytes >= 1024 && index < units.length - 1) { bytes /= 1024; index++; }
  return new Intl.NumberFormat(lang === "zh" ? "zh-CN" : "en-US", { maximumFractionDigits: index ? 1 : 0 }).format(bytes) + " " + units[index];
}

export function SkillCacheSetting({lang}: {lang: Lang}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [stats, setStats] = useState<SkillCacheStats | null>(null);
  const {show} = useToast();
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const clearing = useRef(false);

  useEffect(() => {
    if (!open) return;
    let live = true;
    setStats(null);
    setBusy(true);
    setError(false);
    void desktop!.skillCacheStats!().then(value => {
      if (live) setStats(value);
    }).catch(() => {
      if (live) setError(true);
    }).finally(() => { if (live) setBusy(false); });
    return () => { live = false; };
  }, [open, retry]);

  async function clear() {
    if (busy || clearing.current) return;
    setConfirm(false);
    if (!stats) return;
    clearing.current = true;
    setBusy(true);
    setError(false);
    try {
      const next: SkillCacheResult = await desktop!.clearSkillCache!();
      const size = formatBytes(next.releasedBytes, lang);
      const count = next.protectedVersions;
      const cleaned = next.clearedVersions || next.releasedBytes;
      const kept = next.skippedNodes || next.skippedVersions;
      const retained = kept ? t("部分缓存无法安全清理，已保留", "Some caches could not be safely cleared")
        : count ? t(`已保留 ${count} 项正在使用的缓存`, `Kept ${count} ${count === 1 ? "item" : "items"} in use`) : undefined;
      const message = cleaned ? t(`已清理 ${size} 技能缓存`, `Cleared ${size} of skill cache`)
        : retained ?? t("暂无可清理的缓存", "No cache to clear");
      show(message, {tone:cleaned ? "success" : "info", detail:retained});
    } catch { show(t("缓存清理失败，请重试。", "Could not clear the skill cache. Try again."), {tone:"error"}); }
    finally { clearing.current = false; setBusy(false); }
  }

  if (!desktop?.isDesktop || !desktop.skillCacheStats || !desktop.clearSkillCache) return null;
  const label = t("存储空间 · 更多","Storage · More");
  const title = t("清理缓存","Clear cache");
  const usage = t("技能缓存","Skill cache") + " · " + (stats ? formatBytes(stats.bytes,lang) : busy ? t("读取中…","Loading…") : "—");
  const empty = stats && !stats.versions && !stats.bytes && !stats.skippedNodes && !stats.skippedVersions;
  return <>
    <button type="button" ref={anchor} className="icon-button storage-more" aria-expanded={open}
      disabled={clearing.current} aria-label={label} onClick={()=>setOpen(!open)}><Ellipsis size={18}/></button>
    {open && <Popover anchor={anchor} placement="below" label={label} className="agent-menu skill-cache-setting" close={()=>setOpen(false)}>
      {error ? <>
        <p className="danger-text small" role="alert">{t("无法读取技能缓存，请重试。", "Could not read the skill cache. Try again.")}</p>
        <button onClick={()=>setRetry(value=>value+1)}>{t("重试","Retry")}</button>
      </> : <>
        <p className="muted small">{usage}</p>
        <button disabled={busy || !stats || !!empty} onClick={()=>{setOpen(false);setConfirm(true);}}>{title}</button>
      </>}
    </Popover>}
    {confirm && <Modal title={title} close={()=>setConfirm(false)} closeLabel={t("关闭","Close")} footer={<>
      <button className="secondary ghost" onClick={()=>setConfirm(false)}>{t("取消","Cancel")}</button>
      <button className="primary" onClick={()=>void clear()}>{title}</button>
    </>}>
      <p>{usage}</p>
      <p>{t("清理本机未使用的技能缓存？正在使用的缓存会保留。","Clear unused skill cache on this device? Items in use will be kept.")}</p>
    </Modal>}
  </>;
}
