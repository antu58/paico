import { useEffect, useState } from "react";
import { Minus, Square, X } from "lucide-react";
import type { DesktopBridge } from "../desktop";

type Props = {bridge?: DesktopBridge; lang: "zh" | "en"};

export function WindowBar({bridge, lang}: Props) {
  const chrome = bridge?.windowChrome;
  if (!chrome?.immersive) return null;
  return <header className="cloud-window-bar" style={{height:chrome.titleBarHeight,paddingLeft:chrome.insetLeft,paddingRight:chrome.insetRight}}>
    <span>{lang === "zh" ? "派派协作" : "PaiCo"}</span><WindowControls bridge={bridge} lang={lang}/>
  </header>;
}

export function WindowControls({bridge, lang}: Props) {
  const [maximized, setMaximized] = useState(false);
  const custom = bridge?.windowChrome?.platform === "win32" && bridge.windowChrome.customWindowControls === true;
  useEffect(() => {
    if (!custom) return;
    let active = true, changed = false;
    const dispose = bridge?.onWindowMaximizedChanged?.(value => {
      changed = true;
      if (active) setMaximized(value);
    });
    void bridge?.isWindowMaximized?.().then(value => { if (active && !changed) setMaximized(value); }).catch(() => {});
    return () => { active = false; dispose?.(); };
  }, [bridge, custom]);
  if (!custom) return null;
  const zh = lang === "zh";
  const minimum = zh ? "最小化" : "Minimize";
  const toggle = maximized ? (zh ? "还原" : "Restore") : (zh ? "最大化" : "Maximize");
  const close = zh ? "关闭窗口" : "Close window";
  return <div className="window-controls">
    <span className="window-controls-divider" aria-hidden="true"/>
    <button className="icon-button" type="button" aria-label={minimum} title={minimum} onClick={() => void bridge?.minimizeWindow?.().catch(() => {})}><Minus size={17} strokeWidth={1.5}/></button>
    <button className="icon-button" type="button" aria-label={toggle} title={toggle} onClick={() => void bridge?.toggleMaximizeWindow?.().then(setMaximized).catch(() => {})}>{maximized ? <svg className="window-restore-icon" width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M6.2 3.2V1.8h8v8h-1.5"/><rect x="2.2" y="5.8" width="8" height="8" rx=".5"/></svg> : <Square size={15} strokeWidth={1.5}/>}</button>
    <button className="icon-button window-close" type="button" aria-label={close} title={close} onClick={() => void bridge?.closeWindow?.().catch(() => {})}><X size={18} strokeWidth={1.5}/></button>
  </div>;
}
