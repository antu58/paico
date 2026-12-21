import type { Lang } from "../preferences";
import { useToast } from "./Toast";

// Keep focus and selection intact, including inside a native modal dialog.
function legacyCopy(text: string) {
  let handled = false;
  const copy = (event: ClipboardEvent) => {
    if (!event.clipboardData) return;
    event.preventDefault();
    event.clipboardData.setData("text/plain", text);
    handled = true;
  };
  document.addEventListener("copy", copy);
  try {
    return document.execCommand("copy") && handled;
  } catch {
    return false;
  } finally {
    document.removeEventListener("copy", copy);
  }
}

export function useCopyText(lang: Lang, sensitive = false) {
  const {show} = useToast();
  return async (text: string, success?: string, signal?: AbortSignal) => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      if (sensitive || !legacyCopy(text)) {
        if (!signal?.aborted) show(lang === "zh" ? "复制失败，请手动复制。" : "Copy failed. Copy manually.", {tone:"error", scope:"clipboard"});
        return false;
      }
    }
    if (!signal?.aborted) show(success ?? (lang === "zh" ? "已复制" : "Copied"), {tone:"success", scope:"clipboard"});
    return true;
  };
}
