import { useEffect, useState } from "react";

export type Lang = "zh" | "en";
export type LanguagePreference = "system" | Lang;
export type Theme = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";
const languageKey = "skiff.language";
const themeKey = "skiff.theme";
export const languages = ["system", "zh", "en"] as const;
export const themes = ["system", "light", "dark"] as const;

function readPreference<T extends string>(key: string, choices: readonly T[], fallback: T): T {
  try {
    const stored = globalThis.localStorage?.getItem(key);
    if (choices.includes(stored as T)) return stored as T;
  } catch { /* storage may be unavailable */ }
  return fallback;
}

export function systemLanguage(): Lang {
  return /^zh(?:-|$)/i.test(globalThis.navigator?.language || "") ? "zh" : "en";
}

export function currentLanguage(): Lang {
  const language = readPreference(languageKey, languages, "system");
  return language === "system" ? systemLanguage() : language;
}

export function requestLanguage(): string {
  const language = readPreference(languageKey, languages, "system");
  return language === "system" ? globalThis.navigator?.language || "en-US" : language === "zh" ? "zh-CN" : "en-US";
}

export function systemTheme(): ResolvedTheme {
  return globalThis.window?.matchMedia?.("(prefers-color-scheme: light)")?.matches ? "light" : "dark";
}

export function resolveTheme(theme: Theme, system: ResolvedTheme = systemTheme()): ResolvedTheme {
  return theme === "system" ? system : theme;
}

function usePreference<T extends string>(key: string, choices: readonly T[], fallback: T) {
  const [value, setValue] = useState(() => readPreference(key, choices, fallback));
  useEffect(() => {
    try { localStorage.setItem(key, value); } catch { /* storage may be unavailable */ }
  }, [key, value]);
  return [value, setValue] as const;
}

export function useLanguagePreference() {
  const [language, setLanguage] = usePreference(languageKey, languages, "system");
  const [system, setSystem] = useState(systemLanguage);
  useEffect(() => {
    const sync = () => setSystem(systemLanguage());
    window.addEventListener("languagechange", sync);
    return () => window.removeEventListener("languagechange", sync);
  }, []);
  return [language, setLanguage, language === "system" ? system : language] as const;
}

export const sizes = ["0.9", "1", "1.15", "1.3"] as const;
export function useMessageSize() {
  const [size, change] = usePreference("skiff.messageSize", sizes, "1");
  useEffect(()=>{ document.documentElement.style.setProperty("--message-scale",size); },[size]);
  return [size, change] as const;
}

export function useThemePreference() {
  const [theme, setTheme] = usePreference(themeKey, themes, "system");
  const [system, setSystem] = useState(systemTheme);
  useEffect(() => {
    const media = globalThis.window?.matchMedia?.("(prefers-color-scheme: light)");
    if (!media) return;
    const sync = () => setSystem(media.matches ? "light" : "dark");
    sync();
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, []);
  return [theme, setTheme, resolveTheme(theme, system)] as const;
}
