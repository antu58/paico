import { useToast } from "./Toast";
import { useEffect, useRef, useState } from "react";
import { desktop, type SkillCacheResult, type SkillCacheStats } from "../desktop";
import type { Lang } from "../preferences";

const empty: SkillCacheStats = { bytes: 0, versions: 0, protectedVersions: 0, skippedVersions: 0, skippedNodes: 0 };
const demo: SkillCacheStats = { ...empty, bytes: 24 * 1024, versions: 3 };

function formatBytes(bytes: number, lang: Lang): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let index = 0;
  while (bytes >= 1024 && index < units.length - 1) { bytes /= 1024; index++; }
  return new Intl.NumberFormat(lang === "zh" ? "zh-CN" : "en-US", { maximumFractionDigits: index ? 1 : 0 }).format(bytes) + " " + units[index];
}

// Keep cache usage current across settings tab switches.
export function useSkillCacheSetting(preview: boolean, visible: boolean, lang: Lang) {
  const supported = Boolean(desktop?.skillCacheStats && desktop?.clearSkillCache);
  const simulated = preview && !supported;
  const [stats, setStats] = useState<SkillCacheStats | null>(simulated ? demo : null);
  const {show} = useToast();
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const clearing = useRef(false);

  useEffect(() => {
    if (!visible || !supported || clearing.current) return;
    let live = true;
    setBusy(true);
    setError(false);
    void desktop!.skillCacheStats!().then(value => {
      if (live) setStats(value);
    }).catch(() => {
      if (live) setError(true);
    }).finally(() => { if (live) setBusy(false); });
    return () => { live = false; };
  }, [visible, supported, retry]);

  async function clear() {
    if (busy || clearing.current) return;
    if (error) { setRetry(value => value + 1); return; }
    if (!stats) return;
    clearing.current = true;
    setBusy(true);
    setError(false);
    try {
      const next: SkillCacheResult = simulated ? { ...empty, releasedBytes: stats.bytes, clearedVersions: stats.versions } : await desktop!.clearSkillCache!();
      setStats(next);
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

  return { available: supported || simulated, stats, busy, clearing: clearing.current, error, clear };
}

export function SkillCacheSetting({lang, state}: {lang: Lang; state: ReturnType<typeof useSkillCacheSetting>}) {
  if (!state.available) return null;
  const {stats, busy, error, clear} = state;
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const size = (bytes: number) => formatBytes(bytes, lang);
  const uncertain = Boolean(stats && (stats.skippedNodes || stats.skippedVersions));
  return <section className="settings-block skill-cache-setting">
    <div className="skill-cache-row">
      <div className="skill-cache-copy">
        <strong>{t("缓存清理", "Cache cleanup")}</strong>
        <span className="muted">{t("技能缓存", "Skill cache")} · {stats ? size(stats.bytes) : busy ? t("读取中…", "Loading…") : "—"}</span>
      </div>
      <button type="button" className="secondary" disabled={busy || (!stats && !error) || Boolean(stats && !stats.versions && !stats.bytes && !uncertain && !error)} onClick={() => void clear()}>
        {error ? t("重试", "Retry") : state.clearing ? t("清理中…", "Clearing…") : t("清理缓存", "Clear cache")}
      </button>
    </div>
    {error && <p className="danger-text small skill-cache-feedback" role="alert">{t("无法读取技能缓存，请重试。", "Could not read the skill cache. Try again.")}</p>}
  </section>;
}
