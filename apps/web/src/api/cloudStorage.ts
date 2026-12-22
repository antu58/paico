import type { Node } from "./models";
import { currentLanguage } from "../preferences";

export const quotaExceededCode = "CLOUD_STORAGE_QUOTA_EXCEEDED";
export const defaultCloudQuotaBytes = 5 * 1024 ** 3;

export function formatStorage(bytes: number): string {
  if (bytes >= 1024 ** 3) return (bytes / 1024 ** 3).toFixed(1) + " GB";
  if (bytes >= 1024 ** 2) return (bytes / 1024 ** 2).toFixed(1) + " MB";
  if (bytes >= 1024) return (bytes / 1024).toFixed(1) + " KB";
  return bytes.toFixed(0) + " B";
}

export function storageTone(used: number, quota: number) {
  return used >= quota ? "full" : used / quota >= .85 ? "warning" : "normal";
}

export function quotaErrorMessage(code: unknown, lang = currentLanguage()): string | undefined {
  if (code !== quotaExceededCode) return;
  return lang === "en"
    ? "Personal Cloud Space is full. Free up unused projects or sessions and try again."
    : "个人云空间不足。请清理无用项目或会话后重试。";
}

export function validUsage(usage:Node["cloud_storage"]): usage is NonNullable<Node["cloud_storage"]> {
  return !!usage && usage.quota_bytes>0 &&
    [usage.used_bytes,usage.quota_bytes,usage.bot_used_bytes,usage.worker_used_bytes,usage.free_bytes].every(n=>Number.isFinite(n)&&n>=0);
}

export function storageSummary(usage:Node["cloud_storage"],lang:"zh"|"en") {
  if (!validUsage(usage)) return lang==="zh"?"云空间用量暂不可用":"Storage usage unavailable";
  const amount = formatStorage(usage.used_bytes)+" / "+formatStorage(usage.quota_bytes);
  return lang==="zh"?"已用 "+amount:amount+" used";
}
