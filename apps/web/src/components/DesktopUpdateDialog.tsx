import { useCallback, useEffect, useRef, useState } from "react";
import { CheckCircle2, FileUp, RefreshCw } from "lucide-react";
import ReactMarkdown from "react-markdown";
import type { DesktopBridge, DesktopUpdateCheck, UpdateProgress } from "../desktop";
import type { Lang } from "../preferences";
import { Modal } from "./ui";

type Phase = "checking" | "current" | "available" | "downloading" | "ready" | "error";
type State = {
  phase: Phase;
  result?: DesktopUpdateCheck;
  progress?: UpdateProgress;
  filePath?: string;
  error?: string;
};
const code = (error: unknown) => String(error).match(/UPDATE_[A-Z_]+/)?.[0] || "UPDATE_NETWORK";

export function useDesktopUpdates(bridge?: DesktopBridge) {
  const [state, setState] = useState<State>();
  const [visible, setVisible] = useState(false);
  const checkFlight = useRef(false);
  const manual = useRef(false);
  const checked = useRef(false);
  const downloading = useRef(false);
  const opening = useRef(false);
  const enabled = Boolean(bridge?.isDesktop && bridge.checkForUpdates);

  const check = useCallback(async (interactive = true) => {
    if (!bridge?.checkForUpdates) return;
    if (interactive) setVisible(true);
    if (downloading.current || opening.current) return;
    if (interactive) manual.current = true;
    if (checkFlight.current) return;
    checked.current = true;
    checkFlight.current = true;
    setState(previous => ({ phase: "checking", result: previous?.result?.force_update ? previous.result : undefined }));
    try {
      const result = await bridge.checkForUpdates();
      setState({ phase: result.has_update ? "available" : "current", result });
      if (manual.current || result.has_update) setVisible(true);
    } catch (error) {
      setState(previous => ({ phase: "error", error: code(error), result: previous?.result }));
      if (manual.current) setVisible(true);
    } finally {
      checkFlight.current = false; manual.current = false;
    }
  }, [bridge]);

  useEffect(() => {
    if (!enabled) return;
    const offRequest = bridge?.onUpdateCheckRequested?.(() => void check());
    const offProgress = bridge?.onUpdateProgress?.(progress => {
      if (downloading.current) setState(previous => previous?.phase === "downloading" ? { ...previous, progress } : previous);
    });
    const timer = setTimeout(() => { if (!checked.current) void check(false); }, 3500);
    return () => { clearTimeout(timer); offRequest?.(); offProgress?.(); };
  }, [bridge, enabled, check]);

  async function download() {
    const result = state?.result;
    if (!bridge?.downloadUpdate || !result?.artifact || downloading.current) return;
    downloading.current = true;
    setState({ phase: "downloading", result, progress: { received: 0, total: result.artifact.size_bytes, percent: 0, verifying: false } });
    try {
      const { filePath } = await bridge.downloadUpdate(result.artifact);
      setState({ phase: "ready", result, filePath });
    } catch (error) {
      const reason = code(error);
      setState({ phase: "available", result, error: reason === "UPDATE_CANCELLED" ? undefined : reason });
    } finally { downloading.current = false; }
  }
  async function cancel() {
    try { await bridge?.cancelUpdateDownload?.(); } catch { /* the active download reports its own result */ }
  }
  async function open() {
    if (!state || opening.current) return;
    opening.current = true;
    try {
      if (state.filePath) await bridge?.openDownloadedUpdate?.(state.filePath);
      else if (state.result?.latest?.external_url) await bridge?.openExternalReleaseUrl?.(state.result.latest.external_url);
      setState(previous => previous && ({ ...previous, error: undefined }));
    } catch (error) {
      const reason = code(error);
      setState(previous => previous && (reason === "UPDATE_INTEGRITY" ? { phase: "available", result: previous.result, error: reason } : { ...previous, error: reason }));
    } finally { opening.current = false; }
  }
  const close = () => {
    if (state?.result?.force_update || downloading.current) return;
    manual.current = false;
    setVisible(false);
  };
  return { enabled, state, visible, check, download, cancel, open, close };
}

export function updateSize(bytes: number) {
  if (bytes >= 1024 ** 3) return (bytes / 1024 ** 3).toFixed(1) + " GB";
  if (bytes >= 1024 ** 2) return (bytes / 1024 ** 2).toFixed(1) + " MB";
  if (bytes >= 1024) return (bytes / 1024).toFixed(1) + " KB";
  return bytes + " B";
}
function errorText(error: string, lang: Lang) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  switch (error) {
    case "UPDATE_UNSUPPORTED": return t("暂无适合本机的安装包。", "No compatible installer available.");
    case "UPDATE_UNAVAILABLE": return t("暂未找到发布信息，请稍后重试。", "Release information is unavailable. Try again later.");
    case "UPDATE_TIMEOUT": return t("检查更新超时，请重试。", "Update check timed out. Try again.");
    case "UPDATE_INTEGRITY": return t("安装包校验失败，请重新下载。", "Installer verification failed. Download again.");
    case "UPDATE_OPEN_FAILED": case "UPDATE_INVALID_URL": return t("无法打开，请重试。", "Could not open. Try again.");
    case "UPDATE_DOWNLOAD_FAILED": return t("下载失败，请重试。", "Download failed. Try again.");
    case "UPDATE_INVALID_RESPONSE": return t("发布信息无效，请稍后重试。", "Invalid release information. Try again later.");
    default: return t("无法检查更新，请检查网络后重试。", "Could not connect to the update service. Check your network and try again.");
  }
}

export function DesktopUpdateDialog({ updates, lang }: { updates: ReturnType<typeof useDesktopUpdates>; lang: Lang }) {
  const { state, visible, close, check, download, cancel, open } = updates;
  if (!visible || !state) return null;
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const { phase, result, progress, error } = state;
  const latest = result?.latest;
  const artifact = result?.artifact;
  const forced = Boolean(result?.force_update);
  const dismissible = !forced && phase !== "downloading";
  const heading = phase === "current"
    ? t(`已是最新版本 v${result?.current_version}`, `You’re up to date · v${result?.current_version}`)
    : latest ? t(`发现新版本 v${latest.version}`, `New version v${latest.version}`) : null;
  let action;
  if (phase === "checking") action = dismissible && <button className="secondary" onClick={close}>{t("关闭", "Close")}</button>;
  else if (phase === "current") action = <button className="primary" onClick={close}>{t("完成", "Done")}</button>;
  else if (phase === "error") action = <button className="primary" onClick={() => void check()}>{t("重试", "Retry")}</button>;
  else if (phase === "downloading") action = <button className="secondary" onClick={() => void cancel()}>{t("取消下载", "Cancel download")}</button>;
  else if (phase === "ready") action = <><button className="secondary" onClick={() => void download()}>{t("重新下载", "Download again")}</button><button className="primary" onClick={() => void open()}>{t("打开安装包", "Open installer")}</button></>;
  else if (artifact) action = <button className="primary" onClick={() => void download()}>{error ? t("重新下载", "Download again") : t("下载安装包", "Download installer")}</button>;
  else if (latest?.external_url) action = <button className="primary" onClick={() => void open()}>{t("打开下载页面", "Open download page")}</button>;
  else action = <button className="primary" onClick={() => void check()}>{t("重试", "Retry")}</button>;
  return <Modal title={t("检查更新", "Check for Updates")} close={close} closeLabel={t("关闭", "Close")}
    dismissible={dismissible} className={"desktop-update-modal" + (dismissible ? "" : " update-locked")}
    footer={<>{dismissible && (phase === "available" || phase === "ready" || phase === "error") && <button className="secondary" onClick={close}>{t("关闭", "Close")}</button>}{action}</>}>
    {phase === "checking" ? <div className="update-status" role="status"><RefreshCw size={21} className="update-spinner"/>{t("正在检查更新…", "Checking for updates…")}</div> : <>
      {heading && <div className="update-status">{phase === "current" ? <CheckCircle2 size={22} className="update-verified"/> : <FileUp size={22}/>}<strong>{heading}</strong></div>}
      {forced && <p className="update-required">{t("需要更新后才能继续使用。", "Update required to continue.")}</p>}
      {phase !== "current" && latest?.release_notes && <section className="update-notes"><ReactMarkdown skipHtml disallowedElements={["a", "img"]} unwrapDisallowed>{latest.release_notes}</ReactMarkdown></section>}
      {phase !== "current" && artifact && <div className="update-artifact">
        <div className="update-file"><span>{artifact.filename}</span><small>{updateSize(artifact.size_bytes)}</small></div>
        {phase === "downloading" && progress && <>
          <div className="update-progress"><progress aria-label={t("下载进度", "Download progress")} value={progress.percent} max={100}/><span>{progress.percent}%</span></div>
          <div className="update-file muted" role="status"><span>{progress.verifying ? t("正在校验…", "Verifying…") : t("正在下载…", "Downloading…")}</span><small>{updateSize(progress.received)} / {updateSize(progress.total)}</small></div>
        </>}
        {phase === "ready" && <div className="update-status update-verified" role="status"><CheckCircle2 size={15}/>{t("SHA-256 校验通过", "SHA-256 verified")}</div>}
      </div>}
      {phase === "available" && !artifact && !latest?.external_url && <p role="alert">{t("暂无适合本机的安装包。", "No compatible installer available.")}</p>}
      {error && <p className="danger-text" role="alert">{errorText(error, lang)}</p>}
    </>}
  </Modal>;
}
