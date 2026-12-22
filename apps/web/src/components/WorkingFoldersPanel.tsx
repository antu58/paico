import { useEffect, useRef, useState } from "react";
import { CircleHelp, Folder, Plus } from "lucide-react";
import { Modal } from "./overlays";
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
  const [help, setHelp] = useState(false);
  const scope = t("授权范围", "Working folder access");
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
      <h3><Folder size={18} aria-hidden/>{t("工作文件夹", "Working folders")}</h3>
      {editable && <button className="icon-button" type="button" aria-label={scope} title={scope} onClick={() => setHelp(true)}>
        <CircleHelp size={16} aria-hidden/>
      </button>}
      {editable && <button type="button" className="secondary" disabled={loading} onClick={() => void run("add")}>
        <Plus size={14}/>{t("添加文件夹", "Add folders")}
      </button>}
    </div>
    <div className="muted">{editable ? t("派派只会在你添加的文件夹内启动任务。", "Pai starts tasks only in folders you add.")
      : t("请在这台电脑上选择文件夹", "Select folders on this computer.")}</div>
    {rows.map(path => <div className="working-folder" key={path}>
      <Folder size={17} aria-hidden/><div><strong>{path.split(/[\\/]/).pop()}</strong><div className="muted">{path}</div></div>
      {editable && <button type="button" className="secondary ghost" disabled={loading}
        aria-label={t(`移除 ${path}`, `Remove ${path}`)} onClick={() => void run("remove", path)}>{t("移除", "Remove")}</button>}
    </div>)}
    {loading && <span role="status">{t("正在读取…", "Loading…")}</span>}
    {error && <div role="alert" className="danger-text">
      {t("请确认本机已启用，并选择安全、不重叠的文件夹。", "Enable this computer and select safe, non-overlapping folders.")}
      <button type="button" className="text-button" onClick={() => void run("list")}>{t("重试", "Retry")}</button>
    </div>}
    {help && <Modal title={scope} close={() => setHelp(false)} closeLabel={t("关闭", "Close")}>
      <p>{t("派派只在已添加的工作文件夹内启动任务。工具支持时，会启用工作区写入保护。系统权限仍然有效。",
        "Pai starts tasks only in the folders you add and uses workspace write protection when the tool supports it. System permissions still apply.")}</p>
    </Modal>}
  </section>;
}
