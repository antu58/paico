import { useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowDownCircle, Info, RefreshCw } from "lucide-react";
import { version } from "../../package.json";
import { desktop } from "../desktop";
import { checkPackages, downloadPackage, type Installer } from "../api/browserUpdates";
import { busy, UpdateCard, useAppUpdate } from "./AppUpdate";
import { useToast } from "./Toast";
import "./Updates.css";

type Props = {zh:boolean};

function Controls({zh,beta,checking,locked,retry,partial,toggle,check,children}:Props & {
  beta:boolean; checking:boolean; locked:boolean; retry?:boolean; partial?:boolean;
  toggle:()=>Promise<void>; check:()=>Promise<void>; children?:ReactNode;
}) {
  const {show} = useToast();
  const [saving,setSaving] = useState(false);
  async function change() {
    setSaving(true);
    try { await toggle(); }
    catch { show(zh ? "无法保存更新设置，请重试。" : "Could not save update settings. Try again.", {tone:"error"}); }
    finally { setSaving(false); }
  }
  const label = checking ? zh ? "正在检查…" : "Checking…" : retry ? zh ? "重试" : "Retry" : zh ? "检查更新" : "Check for updates";
  return <div className="updates">
    <div className="profile-card">
      <div className="profile-item"><Info/><strong>{desktop?.isDesktop ? zh ? "当前版本" : "Current version" : zh ? "Web 版本" : "Web version"}</strong>
        <span className="muted">{desktop?.isDesktop ? desktop.appVersion || "—" : version} ({desktop?.isDesktop ? desktop.appBuild : import.meta.env.WEB_BUILD})</span>
      </div>
      <button className="profile-item power-switch" role="switch" aria-checked={beta} disabled={locked || saving} onClick={change}>
        <ArrowDownCircle/><strong>{zh ? "接收 Beta 版更新" : "Receive Beta Updates"}</strong><span className="power-switch-knob"/>
      </button>
      <button className="profile-item" disabled={checking || locked || saving} onClick={()=>void check().catch(()=>
        show(zh ? "检查更新失败，请重试。" : "Could not check for updates. Try again.", {tone:"error"}))}>
        <RefreshCw/><strong>{label}</strong>
      </button>
    </div>
    {partial && <p role="alert">{zh ? "部分更新未能检查，请重试。" : "Could not check all channels. Try again."}</p>}
    <div aria-live="polite">{children}</div>
  </div>;
}

export function Updates({zh}:Props) {
  const state = useAppUpdate();
  if (!desktop?.isDesktop) return <BrowserUpdates zh={zh}/>;
  const {setBetaUpdates,checkUpdate} = desktop;
  const available = !!(state?.release || state?.manual || state?.error);
  return <Controls zh={zh} beta={!!state?.beta} checking={state?.status==="checking"}
    locked={!state || !setBetaUpdates || !checkUpdate || busy(state) || !!state.required} retry={state?.error==="check"} partial={state?.partial}
    toggle={async()=>setBetaUpdates?.(!state?.beta)} check={async()=>checkUpdate?.()}>
    {state?.status==="current" && !state.partial && <p>{zh ? "已是最新版本" : "Up to date"}</p>}
    {state && available && <div className="profile-card"><UpdateCard state={state} zh={zh}/></div>}
  </Controls>;
}

const betaKey = "skiff.betaUpdates";
function readBeta() {
  try { return localStorage.getItem(betaKey)==="true"; } catch { return false; }
}

function BrowserUpdates({zh}:Props) {
  const [beta,setBeta] = useState(readBeta);
  const [result,setResult] = useState<Awaited<ReturnType<typeof checkPackages>>>();
  const [selected,select] = useState("");
  const [checking,setChecking] = useState(false);
  const [progress,setProgress] = useState<number>();
  const [error,setError] = useState<"check"|"download">();
  const active = useRef<AbortController | undefined>(undefined);
  const downloading = progress !== undefined;

  async function check(enabled:boolean) {
    active.current?.abort();
    const {signal} = active.current = new AbortController();
    setChecking(true);
    setProgress(undefined);
    setResult(undefined);
    setError(undefined);
    try {
      const next = await checkPackages(enabled,signal);
      if (!signal.aborted) setResult(next);
    } catch { if (!signal.aborted) setError("check"); }
    finally { if (!signal.aborted) setChecking(false); }
  }
  useEffect(()=>{
    function sync(e:StorageEvent) {
      if (e.key !== betaKey && e.key !== null) return;
      const enabled = readBeta();
      setBeta(enabled);
      void check(enabled);
    }
    window.addEventListener("storage",sync);
    return ()=>{window.removeEventListener("storage",sync);active.current?.abort();};
  },[]);

  async function download({file}:Installer) {
    if (downloading || checking) return;
    const {signal} = active.current = new AbortController();
    setProgress(0);
    setError(undefined);
    try { await downloadPackage(file,signal,setProgress); }
    catch { if (!signal.aborted) setError("download"); }
    finally { if (!signal.aborted) setProgress(undefined); }
  }
  const packages = result?.packages ?? [];
  // A Mac user agent alone cannot distinguish Intel from Apple silicon.
  const ua = navigator.userAgent;
  const platform = /Android/.test(ua) ? "android" : /Windows/.test(ua) ? "windows" :
    /Macintosh/.test(ua) && navigator.maxTouchPoints<2 ? "macos" : "";
  const item = packages.find(p=>p.target===selected) ?? packages.find(p=>p.release.platform===platform &&
    ["universal","any"].includes(p.release.arch));
  const release = item?.release;
  return <Controls zh={zh} beta={beta} checking={checking} locked={downloading} retry={error==="check"} partial={result?.partial}
    check={()=>check(beta)} toggle={async()=>{
      localStorage.setItem(betaKey,String(!beta));
      setBeta(!beta);
      void check(!beta);
    }}>
    {packages.length > 0 && <div className="profile-card">
      <label className="profile-item"><strong>{zh ? "安装包" : "Installer"}</strong>
        <select value={item?.target ?? ""} disabled={downloading} onChange={e=>{select(e.target.value);setError(undefined)}}>
          {!item && <option value="" disabled>{zh ? "选择平台" : "Choose platform"}</option>}
          {packages.map(p=><option key={p.target}>{p.target}</option>)}
        </select>
      </label>
      {item && release && <article className="notification-item app-update">
        <strong>{release.version} ({release.build_number}) · {release.channel==="beta" ? "Beta" : zh ? "正式版" : "Stable"}</strong>
        {typeof release.release_notes==="string" && <p>{release.release_notes}</p>}
        {downloading ? <div className="update-progress">
          <progress className="progress" aria-label={zh ? "下载进度" : "Download progress"} value={progress} max={100}/>{progress}%
        </div> : <button className="primary" onClick={()=>void download(item)}>
          {error==="download" ? zh ? "重新下载" : "Retry download" : zh ? "下载安装包" : "Download installer"} · {item.file.kind.toUpperCase()}
        </button>}
      </article>}
    </div>}
    {error && <p role="alert">{error==="check" ? zh ? "检查更新失败，请重试。" : "Could not check for updates. Try again." :
      zh ? "下载或校验失败，请重试。" : "Download or verification failed. Try again."}</p>}
    {result && !packages.length && <p>{zh ? "暂无可用安装包" : "No installers available"}</p>}
    {(error || (result && !packages.length)) && <a className="text-button" href="/download" target="_blank" rel="noreferrer">
      {zh ? "打开官网下载页" : "Open download page"}</a>}
  </Controls>;
}
