import { currentLanguage } from "../preferences";

export const quotaExceededCode = "CLOUD_STORAGE_QUOTA_EXCEEDED";

export function formatStorage(bytes: number): string {
  if (bytes >= 1024 ** 3) return (bytes / 1024 ** 3).toFixed(1) + " GB";
  if (bytes >= 1024 ** 2) return (bytes / 1024 ** 2).toFixed(1) + " MB";
  if (bytes >= 1024) return (bytes / 1024).toFixed(1) + " KB";
  return bytes.toFixed(0) + " B";
}

export function quotaErrorMessage(code: unknown, lang = currentLanguage()): string | undefined {
  if (code !== quotaExceededCode) return;
  return lang === "en"
    ? "Storage is full. Free up space and try again."
    : "存储空间不足，请清理后重试。";
}
