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

// Keep preview and feedback state across settings tab/language switches.
export function useSkillCacheSetting(preview: boolean, visible: boolean) {
  const supported = Boolean(desktop?.skillCacheStats && desktop?.clearSkillCache);
  const simulated = preview && !supported;
  const [stats, setStats] = useState<SkillCacheStats | null>(simulated ? demo : null);
  const [result, setResult] = useState<SkillCacheResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<"read" | "clear" | null>(null);
  const [retry, setRetry] = useState(0);
  const clearing = useRef(false);

  useEffect(() => {
    if (!visible || !supported || clearing.current) return;
    let live = true;
    setBusy(true);
    setError(null);
    void desktop!.skillCacheStats!().then(value => {
      if (live) setStats(value);
    }).catch(() => {
      if (live) setError("read");
    }).finally(() => { if (live) setBusy(false); });
    return () => { live = false; };
  }, [visible, supported, retry]);

  async function clear() {
    if (busy || clearing.current) return;
    if (error === "read") { setRetry(value => value + 1); return; }
    if (!stats) return;
    clearing.current = true;
    setBusy(true);
    setResult(null);
    setError(null);
    try {
      const next = simulated ? { ...empty, releasedBytes: stats.bytes, clearedVersions: stats.versions } : await desktop!.clearSkillCache!();
      setStats(next);
      setResult(next);
    } catch { setError("clear"); }
    finally { clearing.current = false; setBusy(false); }
  }

  return { available: supported || simulated, stats, result, busy, clearing: clearing.current, error, clear };
}

export function SkillCacheSetting({lang, state}: {lang: Lang; state: ReturnType<typeof useSkillCacheSetting>}) {
  if (!state.available) return null;
  const {stats, result, busy, error, clear} = state;
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const size = (bytes: number) => formatBytes(bytes, lang);
  const uncertain = Boolean(stats && (stats.skippedNodes || stats.skippedVersions));
  let feedback = "";
  if (result) {
    if (result.clearedVersions || result.releasedBytes) feedback = t(`已清理 ${size(result.releasedBytes)} 技能缓存`, `Cleared ${size(result.releasedBytes)} of skill cache`);
    if (result.protectedVersions) {
      const count = result.protectedVersions;
      const retained = t(`${count} 项正在使用，已保留`, `Kept ${count} ${count === 1 ? "item" : "items"} in use`);
      feedback = feedback ? `${feedback} · ${retained}` : retained;
    }
  }
  if (uncertain) {
    const retained = t("部分缓存无法安全清理，已保留", "Some caches could not be safely cleared");
    feedback = feedback ? `${feedback} · ${retained}` : retained;
  }
  if (!feedback && stats && !stats.versions && !stats.bytes) feedback = t("暂无可清理的缓存", "No cache to clear");
  return <section className="settings-block skill-cache-setting">
    <div className="skill-cache-row">
      <div className="skill-cache-copy">
        <strong>{t("缓存清理", "Cache cleanup")}</strong>
        <span className="muted">{t("技能缓存", "Skill cache")} · {stats ? size(stats.bytes) : busy ? t("读取中…", "Loading…") : "—"}</span>
      </div>
      <button type="button" className="secondary" disabled={busy || (!stats && error !== "read") || Boolean(stats && !stats.versions && !stats.bytes && !uncertain && !error)} onClick={() => void clear()}>
        {error === "read" ? t("重试", "Retry") : state.clearing ? t("清理中…", "Clearing…") : t("清理缓存", "Clear cache")}
      </button>
    </div>
    {error ? <p className="danger-text small skill-cache-feedback" role="alert">{error === "read" ? t("无法读取技能缓存，请重试。", "Could not read the skill cache. Please try again.") : t("缓存清理失败，请重试。", "Could not clear the cache. Please try again.")}</p> : <p className="muted small skill-cache-feedback" role="status" hidden={!feedback}>{feedback}</p>}
  </section>;
}
