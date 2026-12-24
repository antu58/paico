import { useEffect, useRef, useState } from "react";
import { ChevronDown, CircleAlert, CircleArrowDown, CircleCheck, FileText, HardDrive, Monitor } from "lucide-react";
import { desktop, type FolderPermission, type FolderPermissionsResult } from "../desktop";
import type { Lang } from "../preferences";
import { DialogActions, Modal } from "./overlays";
import { useToast } from "./Toast";

const icons = { desktop: Monitor, documents: FileText, downloads: CircleArrowDown, volume: HardDrive };

export function FolderPermissionsSetting({ lang, settings }: { lang: Lang; settings?: boolean }) {
  const enabled = Boolean(desktop?.isDesktop && desktop.windowChrome?.platform === "darwin" &&
    desktop.folderPermissionsList && desktop.folderPermissionCheck);
  const [expanded, setExpanded] = useState(true);
  const [result, setResult] = useState<FolderPermissionsResult>();
  const [selected, setSelected] = useState<string>();
  const detail = result?.entries.find(entry=>entry.id===selected && entry.status!=="unchecked");
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState(false);
  const pending = useRef(false);
  const refresh = useRef(false);
  const { show } = useToast();
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;

  // Only a deliberate single-location request may probe a protected directory.
  // Listing refreshes mount identities and returns the last known results.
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
  const status = {
    unchecked: t("未检查", "Not checked"), granted: t("已授权", "Authorized"),
    denied: t("未授权", "Not authorized"), missing: t("位置不存在", "Not found"), error: t("失败", "Failed"),
  };
  const label = (entry: FolderPermission) => status[entry.status] ?? t("无法确认", "Unknown");
  const request = t("请求访问", "Request access");
  const title = t("macOS 系统权限", "macOS permissions");
  const checking = t("检查中…", "Checking…");
  const entries = result?.entries;

  return <section className={`folder-permissions-setting ${settings ? "settings-block" : "section"}`} aria-label={title}>
    <div className="section-heading">
      <h3><button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" aria-hidden>
          <path d="M12 2 4 5v6q0 7 8 11 8-4 8-11V5ZM10 11V9a2 2 0 0 1 4 0v2"/>
          <rect x="9" y="11" width="6" height="5" rx="1"/>
        </svg>
        {title}<ChevronDown size={15} aria-hidden/>
      </button></h3>
    </div>
    <div className="muted">{t("以下位置受 macOS 保护，访问时可能需要额外授权。允许访问不会自动添加工作文件夹。",
      "macOS protects these locations and may ask for permission. Allowing access won’t add a working folder.")}</div>
    {expanded && (failed ? <div className="danger-text" role="alert">{t("无法读取位置。", "Could not load locations.")}
        <button type="button" className="secondary ghost" onClick={()=>void run()}>{t("重试","Retry")}</button></div>
      : !entries ? <div role="status">{t("正在读取位置…", "Loading locations…")}</div>
      : <ul className="folder-permissions-list" aria-busy={!!busy}>
        {entries.map(entry => {
          const Icon = icons[entry.kind];
          const denied = entry.status === "denied";
          const unchecked = entry.status === "unchecked";
          const action = unchecked ? request : denied ? t("如何开启", "How to allow") : t("查看详情", "Details");
          return <li key={entry.id}>
            <Icon size={18} aria-hidden/>
            <div className="folder-permissions-name">{name(entry)}{entry.kind === "volume" && <small>{t("外置磁盘", "External drive")}</small>}</div>
            <div className="folder-permissions-actions" aria-live="polite">
              {busy === entry.id ? checking : <>
                {unchecked && <small>{status.unchecked}</small>}
                <button type="button" disabled={!!busy} className={unchecked ? "secondary" : "folder-result"}
                  title={action} aria-label={`${action} · ${name(entry)}${unchecked ? "" : " · " + label(entry)}`} onClick={() => unchecked ? void run(entry.id) : setSelected(entry.id)}>
                  {unchecked ? request : <>
                    {entry.status === "granted" && <CircleCheck size={15} className="granted" aria-hidden/>}
                    {denied && <CircleAlert size={15} className="denied" aria-hidden/>}
                    {label(entry)}
                  </>}
                </button>
              </>}
            </div>
          </li>;
        })}
      </ul>)}
    {detail && <Modal title={name(detail)} close={() => setSelected(undefined)} closeLabel={t("关闭", "Close")}>
      <p>{label(detail)}</p>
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
