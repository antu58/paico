import { useEffect } from "react";
import type { ResolvedTheme } from "./preferences";

export function appIconURL(theme: ResolvedTheme) {
  return `${import.meta.env.BASE_URL}icon-${theme}.svg`;
}

export function useSystemFavicon() {
  useEffect(() => {
    const favicon = document.querySelector<HTMLLinkElement>("link[data-app-favicon]");
    if (!favicon) return;
    const dark = window.matchMedia?.("(prefers-color-scheme: dark)");
    // Resolve the media links to a single URL so browsers refresh the tab icon
    // on live system appearance changes, whether or not the app follows the OS.
    document.querySelector("link[data-system-dark-favicon]")?.remove();
    const sync = () => {
      const href = appIconURL(dark?.matches ? "dark" : "light");
      if (favicon.getAttribute("href") !== href) favicon.setAttribute("href", href);
    };
    dark?.addEventListener("change", sync);
    sync();
    return () => dark?.removeEventListener("change", sync);
  }, []);
}
