import type { Lang } from "../preferences";

export const workspacePath = "/api/v1/workspace";
export const seatSubscriptionRequests: ReadonlySet<string> = new Set();

export function cloudName(lang: Lang, reported?: string) {
  return reported?.trim() || (lang === "zh" ? "云电脑" : "Cloud Computer");
}
