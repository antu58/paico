import { useEffect, useRef, useState } from "react";
import { Folder, Plus } from "lucide-react";
import { DeviceSectionHelp } from "./AgentHelp";
import { desktop } from "../desktop";

// Host confirmation can remount the panel while the native picker is open.
// Share only the outstanding edit, never its paths, with the next mount.
const editing = new Map<string,Promise<string[]>>();

export type WorkingFoldersPanelProps = {
  lang: "zh" | "en";
  userId: string;
  local: boolean;
  disabled?: boolean;
  folders?: string[];
  embedded?: boolean;
  onStateChange?: (summary: { count: number; loading: boolean }) => void;
};

export function WorkingFoldersPanel(props: WorkingFoldersPanelProps) {
  return <FolderList key={`${props.userId}:${props.local}`} {...props}/>;
}

function FolderList({lang, userId, local, disabled, folders, embedded, onStateChange}: WorkingFoldersPanelProps) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const editable = Boolean(local && userId && desktop?.isDesktop && desktop.workingFoldersList && desktop.workingFoldersAdd && desktop.workingFoldersRemove);
  const [paths, setPaths] = useState<string[]>([]);
  const [loading, setLoading] = useState(editable);
  const [error, setError] = useState(false);
  const rows = editable ? paths : folders ?? [];
  const notify = useRef(onStateChange);
  notify.current = onStateChange;
  useEffect(() => { notify.current?.({count:rows.length, loading}); }, [rows.length, loading]);

  // Serialize IPC reads with the native picker and removals. A change during
  // either needs one trailing read, even when the latest snapshot is empty.
  const busy = useRef(false);
  const dirty = useRef(false);
  const snapshot = JSON.stringify(folders ?? []);
  async function run(action: "list" | "add" | "remove", path?: string) {
    if (action !== "list" && editing.has(userId)) return;
    if (busy.current) {
      if (action === "list") dirty.current = true;
      return;
    }
    busy.current = true;
    setLoading(true);
    setError(false);
    try {
      const edit = editing.get(userId);
      if (edit) await edit.catch(()=>{});
      const request = action === "list" ? desktop!.workingFoldersList!(userId) : action === "add"
        ? desktop!.workingFoldersAdd!(userId) : desktop!.workingFoldersRemove!(userId, path!);
      if (action !== "list") editing.set(userId,request);
      const result = await request;
      if (!dirty.current) setPaths(result);
    } catch { setError(true); }
    finally {
      if (action !== "list") editing.delete(userId);
      busy.current = false;
      if (dirty.current) {
        dirty.current = false;
        void run("list");
      } else setLoading(false);
    }
  }
  useEffect(() => {
    if (editable) void run("list");
    return () => { dirty.current = false; };
  }, [editable, snapshot]);

  return <section className={embedded ? "working-folders" : "working-folders section"} aria-busy={loading}>
    <div className="section-heading">
      <h3><Folder size={18} aria-hidden/>{t("工作文件夹", "Working folders")}</h3>
      <DeviceSectionHelp lang={lang} label={t("工作文件夹使用说明", "About working folders")}
        title={t("派派能在哪里启动任务？", "Where can Pai start tasks?")}>
        <p>{t("派派只能在已添加的工作文件夹内启动任务。访问受系统保护的位置可能还需授权。",
          "Pai can start tasks only in folders you add. Access to protected locations may require additional system permissions.")}</p>
      </DeviceSectionHelp>
      {editable && <button type="button" className="secondary" disabled={disabled || loading} onClick={() => void run("add")}>
        <Plus size={14}/>{t("添加文件夹", "Add folders")}
      </button>}
    </div>
    {!editable && <div className="muted">{t("请在这台电脑上选择文件夹", "Select folders on this computer.")}</div>}
    {rows.map(path => <div className="working-folder" key={path}>
      <Folder size={17} aria-hidden/><div><strong>{path.split(/[\\/]/).pop()}</strong><div className="muted">{path}</div></div>
      {editable && <button type="button" className="secondary ghost" disabled={disabled || loading}
        aria-label={t(`移除 ${path}`, `Remove ${path}`)} onClick={() => void run("remove", path)}>{t("移除", "Remove")}</button>}
    </div>)}
    {loading && <span role="status">{t("正在读取…", "Loading…")}</span>}
    {error && <div role="alert" className="danger-text">
      {t("请确认本机已启用，并选择安全、不重叠的文件夹。", "Enable this computer and select safe, non-overlapping folders.")}
      <button type="button" className="text-button" onClick={() => void run("list")}>{t("重试", "Retry")}</button>
    </div>}
  </section>;
}
