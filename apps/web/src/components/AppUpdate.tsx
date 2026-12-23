import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { ArrowDownCircle } from "lucide-react";
import type { UpdateState } from "../update-state";
import { desktop } from "../desktop";
import { useToast } from "./Toast";
import { WindowBar } from "./WindowControls";

function useUpdateUI(locale?: "zh" | "en", release?: string) {
  useEffect(() => {
    if (locale || release) void desktop?.updateUI?.(locale, release).catch(() => {});
  }, [locale, release]);
}

export function useAppUpdate(open?: (value: boolean) => void) {
  const [state, setState] = useState<UpdateState>();
  useEffect(() => {
    if (!desktop?.updateState || !desktop.onUpdate) return;
    let initial = true;
    const unsubscribe = desktop.onUpdate((next, show) => {
      initial = false;
      setState(next);
      if (show) open?.(true);
    });
    void desktop.updateState().then(value => { if (initial) setState(value); }).catch(() => {});
    return () => { initial = false; unsubscribe(); };
  }, [open]);
  useUpdateUI(undefined, open ? state?.release?.id : undefined);
  return state;
}

const UpdateContext = createContext<UpdateState | undefined>(undefined);

export function UpdateGate({zh, children}: {zh: boolean; children: ReactNode}) {
  const state = useAppUpdate();
  useUpdateUI(zh ? "zh" : "en");
  if (state?.required || state?.release?.forced) return <main className="login-screen" style={{padding:0}}>
    <WindowBar bridge={desktop} lang={zh ? "zh" : "en"}/>
    <div className="login-main" style={{paddingInline:16}}>
      <div className="login-card">
        <h2>{zh ? "当前版本过旧，请先更新" : "Update required to continue"}</h2>
        <UpdateCard state={state} zh={zh}/>
      </div>
    </div>
  </main>;
  return <UpdateContext.Provider value={state}>{children}</UpdateContext.Provider>;
}

export function AvailableUpdate({zh}: {zh: boolean}) {
  const state = useContext(UpdateContext);
  return state?.release ? <UpdateCard state={state} zh={zh}/> : null;
}

const busy = (state: UpdateState) => ["downloading", "verifying", "draining", "installing"].includes(state.status);

export function BetaUpdatesSetting({zh}: {zh: boolean}) {
  const update = useAppUpdate();
  const {show} = useToast();
  if (!update || !desktop?.setBetaUpdates) return null;
  const label = zh ? "接收测试版更新" : "Receive beta updates";
  return <button className="profile-item power-switch" role="switch" aria-checked={update.beta} disabled={busy(update)}
    onClick={() => void desktop!.setBetaUpdates!(!update.beta).catch(() =>
      show(zh ? "无法保存更新设置，请重试。" : "Could not save update settings. Try again.", {tone:"error"}))}>
    <ArrowDownCircle/><strong>{label}</strong><span className="power-switch-knob"/>
  </button>;
}

export function UpdateCard({state, zh}: {state: UpdateState; zh: boolean}) {
  const {release, beta, status, progress, error} = state;
  useUpdateUI(undefined, release?.id);
  const {show} = useToast();
  const required = state.required || release?.forced;
  const origin = state.origin;
  const download = (required || error) && origin?.startsWith("https://") && URL.canParse(origin) && new URL(origin).origin === origin;
  const failed = () => show(zh ? "操作失败，请重试。" : "Action failed. Try again.", {tone:"error"});
  const message = {
    download: zh ? "下载失败，请检查网络后重试。" : "Download failed. Check your connection and try again.",
    checksum: zh ? "更新包不完整，请重新下载。" : "The download failed verification. Download it again.",
    identity: zh ? "更新包与当前应用不匹配。" : "This package does not match the installed app.",
    readonly: zh ? "当前位置不可写，请将应用移到可写目录后重试。" : "Move the app to a writable folder and try again.",
    development: zh ? "开发模式不覆盖源码目录。" : "Development mode will not overwrite the source directory.",
    install: zh ? "无法安装更新，请检查可用空间后重试。" : "Could not install the update. Check available space and try again.",
  };
  return <article className="notification-item app-update">
    {release && <strong>{zh ? `发现新版本 ${release.label}` : `Version ${release.label} available`}{beta && (zh ? " · 测试版" : " · Beta")}</strong>}
    {release?.notes && <p>{release.notes}</p>}
    {status === "downloading" && <div className="update-progress">
      <progress className="progress" aria-label={zh ? "下载进度" : "Download progress"} value={progress} max={100}/>{progress}%
    </div>}
    {status === "verifying" && <p role="status">{zh ? "正在验证更新…" : "Verifying update…"}</p>}
    {status === "draining" && <p role="status">{zh ? "正在等待设备空闲…" : "Waiting for the device to be idle…"}</p>}
    {status === "installing" && <p role="status">{zh ? "正在替换并重启…" : "Installing and restarting…"}</p>}
    {error && <p role="alert">{message[error]}</p>}
    {(!busy(state) || download) && <div className="notification-actions">
      {release && !busy(state) && <button className="secondary" onClick={() => void desktop?.installUpdate?.(release.id).catch(failed)}>
        {error ? zh ? "重试" : "Retry" : zh ? "更新并重启" : "Update and restart"}
      </button>}
      {download && <button className={release ? "text-button" : "primary"} onClick={() => window.open(origin + "/download", "_blank", "noopener,noreferrer")}>
        {zh ? "打开官网下载页" : "Open download page"}
      </button>}
      {error === "readonly" && <button className="text-button" onClick={() => void desktop?.revealUpdate?.().catch(failed)}>{zh ? "显示下载文件" : "Show download"}</button>}
      {release && !required && <button className="text-button" onClick={() => void desktop?.dismissUpdate?.(release.id).catch(failed)}>{zh ? "忽略" : "Dismiss"}</button>}
    </div>}
  </article>;
}
