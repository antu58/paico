import { useEffect, useRef, useState } from "react";
import { ChevronDown, CircleAlert, CircleArrowDown, CircleCheck, FileText, HardDrive, Monitor } from "lucide-react";
import { desktop, type FolderPermission, type FolderPermissionsResult } from "../desktop";
import type { Lang } from "../preferences";
import { DialogActions, Modal } from "./overlays";
import { useToast } from "./Toast";

const icons = { desktop: Monitor, documents: FileText, downloads: CircleArrowDown, volume: HardDrive };

export function FolderPermissionsSetting({ lang }: { lang: Lang }) {
  const enabled = Boolean(desktop?.isDesktop && desktop.windowChrome?.platform === "darwin" &&
    desktop.folderPermissionsList && desktop.folderPermissionCheck);
  const [expanded, setExpanded] = useState(true);
  const [result, setResult] = useState<FolderPermissionsResult>();
  const [selected, setSelected] = useState<string>();
  const detail = result?.entries.find(entry=>entry.id===selected);
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState(false);
  const pending = useRef(false);
  const refresh = useRef(false);
  const { show } = useToast();
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;

  async function run(id?: string) {
    if (pending.current) {
      if (!id) refresh.current = true;
      return;
    }
    pending.current = true;
    setBusy(id);
    if (id) setSelected(undefined);
    setFailed(false);
    try {
      setResult(await (id ? desktop!.folderPermissionCheck!(id) : desktop!.folderPermissionsList!()));
    } catch {
      if (id) show(t("无法检查此位置，请重试。", "Could not check this location. Try again."), { tone: "error" });
      else setFailed(true);
    } finally {
      pending.current = false;
      setBusy(undefined);
      if (refresh.current) {
        refresh.current = false;
        void run();
      }
    }
  }
  useEffect(() => {
    if (!enabled) return;
    const off = desktop?.onFolderPermissionsChanged?.(()=>void run());
    void run();
    return ()=>{off?.();refresh.current=false;};
  }, [enabled]);
  if (!enabled || result?.supported === false) return null;

  const names = { desktop: t("桌面", "Desktop"), documents: t("文稿", "Documents"), downloads: t("下载", "Downloads") };
  const name = (entry: FolderPermission) => entry.kind === "volume" ? entry.name : names[entry.kind];
  const label = (entry: FolderPermission) => ({
    granted:t("已授权","Authorized"), denied:t("未授权","Not authorized"), unchecked:t("未检查","Not checked"),
    missing:t("位置不存在","Not found"), error:t("检查失败","Check failed"),
  })[entry.status] ?? t("未检查","Not checked");
  const title = t("macOS 系统权限", "macOS permissions");
  const checking = t("检查中…", "Checking…");
  const entries = result?.entries;

  return <section className="folder-permissions-setting section" aria-label={title}>
    <div className="section-heading">
      <h3><button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" aria-hidden>
          <path d="M12 2 4 5v6q0 7 8 11 8-4 8-11V5ZM10 11V9a2 2 0 0 1 4 0v2"/>
          <rect x="9" y="11" width="6" height="5" rx="1"/>
        </svg>
        {title}<ChevronDown size={15} aria-hidden/>
      </button></h3>
      {expanded && entries?.some(e=>e.status!=="unchecked") && <small className="muted">{t("最近检查结果","Last check")}</small>}
    </div>
    {expanded && (failed ? <div className="danger-text" role="alert">{t("无法读取位置。", "Could not load locations.")}
        <button type="button" className="secondary ghost" onClick={()=>void run()}>{t("重试","Retry")}</button></div>
      : !entries ? <div role="status">{t("正在读取位置…", "Loading locations…")}</div>
      : <ul className="folder-permissions-list" aria-busy={!!busy}>
        {entries.map(entry => {
          const Icon = icons[entry.kind];
          const denied = entry.status === "denied";
          const action = denied ? t("如何开启", "How to allow") : t("查看详情", "Details");
          return <li key={entry.id}>
            <Icon size={18} aria-hidden/>
            <div className="folder-permissions-name">{name(entry)}{entry.kind === "volume" && <small>{t("外置磁盘", "External drive")}</small>}</div>
            <div className="folder-permissions-actions" aria-live="polite">
              {busy === entry.id ? checking : <>
                <button type="button" disabled={!!busy} className="folder-result"
                  title={action} aria-label={`${action} · ${name(entry)} · ${label(entry)}`} onClick={() => setSelected(entry.id)}>
                  {denied ? <CircleAlert size={15} className="denied" aria-hidden/> : entry.status === "granted" && <CircleCheck size={15} className="granted" aria-hidden/>}
                  {label(entry)}
                </button>
              </>}
            </div>
          </li>;
        })}
      </ul>)}
    {detail && <Modal title={name(detail)} close={() => setSelected(undefined)} closeLabel={t("关闭", "Close")}>
      <p>{detail.status!=="unchecked" && t("最近检查结果 · ","Last check · ")}{label(detail)}</p>
      {detail.status === "denied" && <p>{t("在「系统设置 → 隐私与安全性 → 文件与文件夹」中，为派派协作开启这个位置的访问权限。返回后点「重新检查」。",
        "In System Settings → Privacy & Security → Files and Folders, allow PaiCo to access this location. Then return here and select Check again.")}</p>}
      <p>{t("重新检查时，macOS 可能会询问是否允许访问这个位置。", "When you check again, macOS may ask for permission to access this location.")}</p>
      <DialogActions>
        {detail.status === "denied" && desktop?.openSystemPrivacySettings && <button className="secondary ghost" type="button"
          onClick={() => desktop!.openSystemPrivacySettings!("files_and_folders").catch(() =>
            show(t("无法打开系统设置。", "Could not open System Settings."), { tone: "error" }))}>{t("打开系统设置", "Open System Settings")}</button>}
        <button className="secondary" type="button" onClick={() => void run(detail.id)}>{t("重新检查", "Check again")}</button>
      </DialogActions>
    </Modal>}
  </section>;
}
