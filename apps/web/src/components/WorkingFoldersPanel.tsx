import { useEffect, useRef, useState } from "react";
import { Folder, Plus } from "lucide-react";
import { desktop } from "../desktop";

export type WorkingFoldersPanelProps = {
  lang: "zh" | "en";
  userId: string;
  local: boolean;
  folders?: string[];
  embedded?: boolean;
  onStateChange?: (summary: { count: number; loading: boolean }) => void;
};

export function WorkingFoldersPanel(props: WorkingFoldersPanelProps) {
  return <FolderList key={`${props.userId}:${props.local}`} {...props}/>;
}

function FolderList({lang, userId, local, folders, embedded, onStateChange}: WorkingFoldersPanelProps) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const editable = Boolean(local && userId && desktop?.isDesktop && desktop.workingFoldersList && desktop.workingFoldersAdd && desktop.workingFoldersRemove);
  const [paths, setPaths] = useState<string[]>([]);
  const [loading, setLoading] = useState(editable);
  const [error, setError] = useState(false);
  const rows = editable ? paths : folders ?? [];
  const notify = useRef(onStateChange);
  notify.current = onStateChange;
  useEffect(() => { notify.current?.({count:rows.length, loading}); }, [rows.length, loading]);

  async function run(action: "list" | "add" | "remove", path?: string) {
    setLoading(true);
    setError(false);
    try {
      setPaths(await (action === "list" ? desktop!.workingFoldersList!(userId) : action === "add"
        ? desktop!.workingFoldersAdd!(userId) : desktop!.workingFoldersRemove!(userId, path!)));
    } catch { setError(true); }
    finally { setLoading(false); }
  }
  useEffect(() => { if (editable) void run("list"); }, [editable]);

  return <section className={embedded ? "working-folders" : "working-folders section"} aria-busy={loading}>
    <div className="section-heading">
      <h3>{t("工作文件夹授权", "Working folders")}</h3>
      {editable && <button type="button" className="secondary" disabled={loading} onClick={() => void run("add")}>
        <Plus size={14}/>{t("添加文件夹", "Add folders")}
      </button>}
    </div>
    {rows.map(path => <div className="working-folder" key={path}>
      <Folder size={15} aria-hidden/><span>{path}</span>
      {editable && <button type="button" className="secondary ghost" disabled={loading}
        aria-label={t(`移除 ${path}`, `Remove ${path}`)} onClick={() => void run("remove", path)}>{t("移除", "Remove")}</button>}
    </div>)}
    {loading && <span role="status">{t("正在读取…", "Loading…")}</span>}
    {error && <div role="alert" className="danger-text">
      {t("请确认本机已启用，并选择安全、不重叠的文件夹。", "Enable this computer and select safe, non-overlapping folders.")}
      <button type="button" className="text-button" onClick={() => void run("list")}>{t("重试", "Retry")}</button>
    </div>}
    {editable ? <details><summary>{t("授权范围", "What access is granted?")}</summary>
      {t("仅在已选文件夹内启动任务，并在工具支持时启用自带的工作区写入保护；敏感系统目录仍受系统权限保护。",
        "Tasks start in selected folders with built-in workspace write protection where supported. System permissions still protect sensitive folders.")}
    </details> : <div className="muted">{t("请在这台电脑上选择文件夹", "Select folders on this computer.")}</div>}
  </section>;
}
