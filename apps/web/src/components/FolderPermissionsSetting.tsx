import { useToast } from "./Toast";
import { useEffect, useId, useRef, useState } from "react";
import { desktop, type FolderPermission, type FolderPermissionStatus, type FolderPermissionsResult, type SystemPrivacyTarget } from "../desktop";
import type { Lang } from "../preferences";

const demoEntries: FolderPermission[] = [
  { id: "desktop", kind: "desktop", name: "Desktop", status: "unchecked" },
  { id: "documents", kind: "documents", name: "Documents", status: "unchecked" },
  { id: "downloads", kind: "downloads", name: "Downloads", status: "unchecked" },
  { id: "volume:Backup", kind: "volume", name: "Backup", status: "unchecked" },
];

type Operation = { kind: "list" | "all" | "settings" } | { kind: "check"; id: string };

export function useFolderPermissionsSetting(preview: boolean, visible: boolean, lang: Lang) {
  const native = Boolean(desktop?.isDesktop && desktop.windowChrome?.platform === "darwin" &&
    desktop.folderPermissionsList && desktop.folderPermissionCheck &&
    desktop.folderPermissionsAuthorizeAll && desktop.openSystemPrivacySettings);
  // The standalone visual preview uses in-memory sample entries, never native
  // permission prompts. Windows/Linux desktop windows do not show this panel.
  const simulated = preview && !native && (!desktop?.isDesktop || desktop.windowChrome?.platform === "darwin");
  const enabled = native || simulated;
  const [result, setResult] = useState<FolderPermissionsResult | null>(simulated ? { supported: true, entries: demoEntries } : null);
  const [busy, setBusy] = useState<Operation | null>(null);
  const [error, setError] = useState<"list" | null>(null);
  const pending = useRef(false);
  const {show} = useToast();
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;

  async function run(operation: Operation, action: () => Promise<FolderPermissionsResult | void>) {
    if (pending.current) return;
    pending.current = true;
    setBusy(operation);
    setError(null);
    try {
      const next = await action();
      if (next) setResult(next);
    } catch {
      if (operation.kind === "list") setError("list");
      else {
        const message = {
          check: t("无法检测该目录，请重试。", "Could not check this folder. Try again."),
          all: t("无法完成预授权，请重试。", "Could not finish pre-authorization. Try again."),
          settings: t("无法打开系统设置。", "Could not open System Settings."),
        };
        show(message[operation.kind], {tone:"error"});
      }
    } finally {
      pending.current = false;
      setBusy(null);
    }
  }

  const load = () => run({ kind: "list" }, () => desktop!.folderPermissionsList!());
  useEffect(() => {
    // Loading the panel calls the non-probing list IPC only.
    if (visible && native) void load();
  }, [visible, native]);

  const simulate = (id?: string): FolderPermissionsResult => ({
    supported: true,
    entries: (result?.entries ?? demoEntries).map(entry => !id || id === entry.id
      ? { ...entry, status: entry.kind === "volume" ? "denied" : "granted" }
      : entry),
  });
  const check = (id: string) => run({ kind: "check", id },
    async () => simulated ? simulate(id) : desktop!.folderPermissionCheck!(id));
  const authorizeAll = () => run({ kind: "all" },
    async () => simulated ? simulate() : desktop!.folderPermissionsAuthorizeAll!());
  const openSettings = (target: SystemPrivacyTarget) => run({ kind: "settings" },
    async () => { if (native) await desktop!.openSystemPrivacySettings!(target); });

  return { enabled: enabled && result?.supported !== false, entries: result?.entries, busy, error, load, check, authorizeAll, openSettings };
}

export function FolderPermissionsSetting({ lang, state }: { lang: Lang; state: ReturnType<typeof useFolderPermissionsSetting> }) {
  const headingId = useId();
  const { enabled, entries, busy, error, load, check, authorizeAll, openSettings } = state;
  if (!enabled) return null;

  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const names = {
    desktop: t("桌面", "Desktop"), documents: t("文稿", "Documents"), downloads: t("下载", "Downloads"),
  };
  const statuses: Record<FolderPermissionStatus, string> = {
    unchecked: t("未检测", "Not checked"),
    granted: t("已授权", "Granted"),
    denied: t("未授权", "Not granted"),
    missing: t("不存在", "Missing"),
    error: t("检查失败", "Check failed"),
  };
  const fullDiskAccess = t("打开完全磁盘访问权限", "Open Full Disk Access");
  return <section className="settings-block folder-permissions-setting" aria-labelledby={headingId}>
    <div className="folder-permissions-heading">
      <strong id={headingId}>{t("本机目录权限", "Local folder permissions")}</strong>
      <button className="secondary" type="button" disabled={Boolean(busy) || !entries?.length} onClick={() => void authorizeAll()}>
        {busy?.kind === "all" ? t("授权中…", "Authorizing…") : t("一键预授权", "Authorize all")}
      </button>
    </div>
    <details className="folder-permissions-description">
      <summary>{t("何时需要授权？", "When is access needed?")}</summary>
      {t("macOS 会在访问目录时询问。提前授权可避免远程任务中断。", "macOS asks when a folder is accessed. Grant access in advance to avoid interrupting remote tasks.")}
    </details>
    {entries ? <ul className="folder-permissions-list" aria-busy={Boolean(busy)}>
      {entries.map(entry => {
        const name = entry.kind === "volume" ? entry.name : names[entry.kind];
        const checking = busy?.kind === "check" && busy.id === entry.id;
        const action = entry.status === "unchecked" ? t("检查 / 授权", "Check / Allow") : t("重新检测", "Recheck");
        return <li className="folder-permissions-row" key={entry.id}>
          <span className="folder-permissions-name" title={name}>{name}</span>
          <div className="folder-permissions-row-actions">
            <span className={`folder-permissions-status ${entry.status}`} aria-live="polite">{statuses[entry.status]}</span>
            <button className="secondary" type="button" disabled={Boolean(busy)}
              aria-label={`${action}: ${name}`} onClick={() => void check(entry.id)}>
              {checking ? t("检测中…", "Checking…") : action}
            </button>
            {entry.status === "denied" && <button className="text-button" type="button" disabled={Boolean(busy)}
              aria-label={t(`打开文件与文件夹：${name}`, `Open Files and Folders: ${name}`)}
              onClick={() => void openSettings("files_and_folders")}>{t("文件与文件夹", "Files & Folders")}</button>}
          </div>
        </li>;
      })}
    </ul> : !error && <p className="muted small" role="status">{t("正在读取目录…", "Loading folders…")}</p>}
    {error && <div className="folder-permissions-feedback">
      <p className="danger-text small" role="alert">{t("无法读取目录清单，请重试。", "Could not load folders. Try again.")}</p>
      <button type="button" className="text-button" disabled={Boolean(busy)} onClick={() => void load()}>{t("重试", "Retry")}</button>
    </div>}
    <button type="button" className="text-button folder-permissions-system" disabled={Boolean(busy)}
      onClick={() => void openSettings("full_disk_access")}>{fullDiskAccess}</button>
  </section>;
}
