import { ListTodo } from "lucide-react";
export function DetailHeader({
  title,
  notificationEntry,
  openList,
}: {
  title: string;
  notificationEntry?: React.ReactNode;
  openList: () => void;
}) {
  return (
    <header className="topbar mobile-detail-header workspace-page-header">
      <button
        className="mobile-list-button"
        onClick={openList}
        aria-label="打开列表"
      >
        <ListTodo size={20} />
      </button>
      <strong className="workspace-page-title">{title}</strong>
      <div className="topbar-actions">{notificationEntry}</div>
    </header>
  );
}
