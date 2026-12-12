import { useEffect, useId, useRef, useState } from "react";
import { BatteryCharging } from "lucide-react";
import { desktop, type PowerSaveState } from "../desktop";

type Props = { lang: "zh" | "en"; compact?: boolean; preview?: boolean; minimal?: boolean };

// Feature detection also keeps the shared Web bundle usable with older shells.
export function PreventSleepSetting(props: Props) {
  if (!desktop?.isDesktop || !desktop.powerSettings ||
      !desktop.setPreventSleep || !desktop.onPowerSettingsChanged) return props.preview ? <PreviewPowerControl lang={props.lang}/> : null;
  return <PowerControl {...props} />;
}

function PreviewPowerControl({lang}: Props) {
  const [enabled,setEnabled] = useState(true);
  const label = lang==="zh" ? "防止电脑休眠" : "Prevent computer sleep";
  return <section className="power-setting"><div className="power-setting-copy"><strong>{label}</strong></div><button type="button" className="power-switch" role="switch" aria-label={label} aria-checked={enabled} onClick={()=>setEnabled(value=>!value)}><span className="power-switch-knob"/><span className="power-status">{enabled ? (lang==="zh"?"开启中":"On") : (lang==="zh"?"已关闭":"Off")}</span></button></section>;
}

function PowerControl({ lang, compact = false, minimal = false }: Props) {
  const [state, setState] = useState<PowerSaveState | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const revision = useRef(0);
  const descriptionId = useId();
  const zh = lang === "zh";
  const label = zh ? "防止电脑休眠" : "Prevent computer sleep";
  const description = zh ? "保持设备在线，允许息屏" : "Keeps the device online; display may still sleep";
  const status = state === null
    ? (zh ? "读取中…" : "Loading…")
    : state.preventSleep ? (zh ? "开启中" : "On") : (zh ? "已关闭" : "Off");

  useEffect(() => {
    let mounted = true;
    // Subscribe before reading. A newer tray event wins over an in-flight read.
    const readRevision = revision.current;
    const unsubscribe = desktop!.onPowerSettingsChanged!((next) => {
      revision.current++;
      setState(next);
      setError(false);
    });
    void desktop!.powerSettings!().then((next) => {
      if (mounted && revision.current === readRevision) setState(next);
    }).catch(() => {
      if (mounted && revision.current === readRevision) setError(true);
    });
    return () => { mounted = false; unsubscribe(); };
  }, []);

  async function toggle() {
    if (!state || busy) return;
    const requestRevision = revision.current;
    setBusy(true);
    setError(false);
    try {
      const next = await desktop!.setPreventSleep!(!state.preventSleep);
      if (revision.current === requestRevision) setState(next);
    } catch {
      setError(true);
    } finally {
      setBusy(false);
    }
  }

  const control = (
    <button
      type="button"
      role="switch"
      className={compact ? "power-quick-toggle" : "power-switch"}
      aria-checked={state?.preventSleep ?? false}
      aria-label={label}
      aria-describedby={compact || minimal ? undefined : descriptionId}
      title={compact ? `${label} (${description})` : undefined}
      disabled={!state || busy}
      onClick={() => void toggle()}
    >
      {compact ? <><BatteryCharging size={16} strokeWidth={1.5} />{label}</> : <span className="power-switch-knob" />}
      <span className="power-status" aria-live="polite">{status}</span>
    </button>
  );
  const feedback = error && (
    <p className="danger-text power-error" role="alert">
      {zh ? "无法更新防休眠设置，请重试。" : "Could not update sleep prevention. Please try again."}
    </p>
  );
  return compact ? <>{control}{feedback}</> : (
    <section className="power-setting">
      <div className="power-setting-copy">
        <strong>{label}</strong>
        {!minimal&&<small id={descriptionId}>{description}</small>}
      </div>
      {control}
      {feedback}
    </section>
  );
}
