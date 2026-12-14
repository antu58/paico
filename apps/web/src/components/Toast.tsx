import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CircleAlert, CircleCheck, Info, X } from "lucide-react";
import type { Lang } from "../preferences";
import { mountFloatingLayer } from "./overlays";

export type ToastTone = "info" | "success" | "error";
type ToastOptions = { tone?: ToastTone; detail?: string; scope?: string; duration?: number };
type ToastEntry = ToastOptions & { id: number; message: string; tone: ToastTone };
const icons = { info: Info, success: CircleCheck, error: CircleAlert };
const fadeDuration = 120;
const sameContent = (a: ToastEntry, b: ToastEntry) =>
  a.message === b.message && a.detail === b.detail && a.tone === b.tone && a.scope === b.scope;
const ToastContext = createContext({
  show: (_message: string, _options?: ToastOptions) => {},
  clear: () => {},
});

export function useToast() {
  return useContext(ToastContext);
}

export function ToastProvider({ lang, children }: { lang: Lang; children: ReactNode }) {
  const [entries, setEntries] = useState<ToastEntry[]>([]);
  const recent = useRef<{ entry: ToastEntry; time: number }[]>([]);
  const sequence = useRef(0);
  const show = useCallback((message: string, options?: ToastOptions) => {
    message = message.trim();
    if (!message) return;
    const entry = { ...options, message, tone: options?.tone ?? "info", id: ++sequence.current } satisfies ToastEntry;
    const now = Date.now();
    const latest = recent.current.filter(row => now - row.time < 750);
    if (latest.some(row => sameContent(row.entry, entry))) return;
    recent.current = [...latest.slice(-7), { entry, time: now }];
    setEntries(current => current.some(row => sameContent(row, entry)) ? current : [entry, ...current].slice(0, 3));
  }, []);
  const clear = useCallback(() => {
    recent.current = [];
    setEntries([]);
  }, []);
  const dismiss = useCallback((id: number) => setEntries(current => current.filter(entry => entry.id !== id)), []);
  const actions = useMemo(() => ({show, clear}), [show, clear]);

  return <ToastContext.Provider value={actions}>
    {children}
    <ToastViewport lang={lang} entries={entries} dismiss={dismiss}/>
  </ToastContext.Provider>;
}

function ToastViewport({ lang, entries, dismiss }: { lang: Lang; entries: ToastEntry[]; dismiss: (id: number) => void }) {
  const [placement, setPlacement] = useState(0);
  const [surface] = useState(() => {
    const element = document.createElement("div");
    element.className = "toast-stack";
    if (typeof element.showPopover === "function") element.setAttribute("popover", "manual");
    return element;
  });
  const visible = entries.length > 0;
  useLayoutEffect(() => {
    if (!visible) return;
    return mountFloatingLayer(surface, () => {
      setPlacement(value => value + 1);
      if (!surface.isConnected || !surface.hasAttribute("popover")) return;
      try {
        surface.showPopover();
      } catch {
        // Preserve the fixed stack even if the browser rejects top-layer entry.
        surface.removeAttribute("popover");
      }
    });
  }, [visible, surface]);

  if (!visible) return null;
  return createPortal(entries.map(entry => <ToastCard key={entry.id} entry={entry} lang={lang} placement={placement} dismiss={dismiss}/>), surface);
}

function ToastCard({ entry, lang, placement, dismiss }: { entry: ToastEntry; lang: Lang; placement: number; dismiss: (id: number) => void }) {
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const remaining = useRef(entry.duration ?? (entry.tone === "error" ? 4800 : 3300));
  useLayoutEffect(() => {
    setHovered(false);
    setFocused(false);
  }, [placement]);
  useEffect(() => {
    if (hovered || focused) {
      setLeaving(false);
      return;
    }
    const started = Date.now();
    const fade = setTimeout(() => setLeaving(true), Math.max(0, remaining.current - fadeDuration));
    const timer = setTimeout(() => dismiss(entry.id), remaining.current);
    return () => {
      clearTimeout(fade);
      clearTimeout(timer);
      remaining.current = Math.max(0, remaining.current - (Date.now() - started));
    };
  }, [entry.id, dismiss, hovered, focused]);
  const Icon = icons[entry.tone];
  const assertive = entry.tone === "error";
  return <div className="toast" data-tone={entry.tone} data-leaving={leaving || undefined}
    onPointerEnter={event => { if (event.pointerType === "mouse") setHovered(true); }}
    onPointerLeave={() => setHovered(false)}
    onFocus={() => setFocused(true)} onBlur={event => {
      if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false);
    }}>
    <Icon className="toast-icon" size={17} strokeWidth={1.7} aria-hidden="true"/>
    <div className="toast-copy" role={assertive ? "alert" : "status"} aria-live={assertive ? "assertive" : "polite"} aria-atomic="true">
      <span>{entry.message}</span>
      {entry.detail && entry.detail !== entry.message && <small>{entry.detail}</small>}
    </div>
    <button type="button" className="icon-button toast-close" aria-label={lang === "zh" ? "关闭提示" : "Dismiss toast"} onClick={() => dismiss(entry.id)}>
      <X size={15} strokeWidth={1.6} aria-hidden="true"/>
    </button>
  </div>;
}
