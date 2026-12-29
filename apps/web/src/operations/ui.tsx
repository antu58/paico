import { recoverRead } from "../api/recoverRead";
import { useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { Inbox, LoaderCircle } from "lucide-react";
import { Modal } from "../components/overlays";
import { Toggle } from "../components/ui";
import { t, type AccountClient } from "./api";

export function Button({appearance = "secondary", icon, children, className, ...props}: ButtonHTMLAttributes<HTMLButtonElement> & {
  appearance?: "quiet" | "primary" | "secondary" | "danger"; icon?: ReactNode;
}) {
  return <button type="button" {...props} className={`${appearance === "quiet" ? "text-button" : appearance} ${className || ""}`}>{icon}{children}</button>;
}
export function onResume(callback: () => void) {
  const resume = () => { if (!document.hidden) callback(); };
  const events = ["focus","online","pageshow"];
  for (const event of events) window.addEventListener(event, resume);
  document.addEventListener("visibilitychange", resume);
  return () => {
    for (const event of events) window.removeEventListener(event, resume);
    document.removeEventListener("visibilitychange", resume);
  };
}

// Only GET requests participate. Changing page or starting a write retires the old read.
export function usePanelRead<T>(client: AccountClient, url: string, accept: (data:T) => void,
  failed: (error:unknown) => void, writing: boolean, editing = false) {
  const current = useRef({accept,failed,editing});
  current.current = {accept,failed,editing};
  useEffect(() => {
    if (writing) return;
    let cancel: (() => void) | undefined;
    function load() {
      if (cancel) return;
      cancel = recoverRead(signal => client.request<T>(url, {signal}),
        value => { cancel = undefined; current.current.accept(value); },
        error => { cancel = undefined; current.current.failed(error); });
    }
    load();
    const stop = onResume(() => { if (!current.current.editing) load(); });
    return () => { cancel?.(); stop(); };
  }, [client,url,writing]);
}
export function Switch({label, className, ...props}: {label?: string; className?: string; "aria-label"?: string; checked: boolean; disabled?: boolean; onChange: (checked: boolean) => void}) {
  const toggle = <Toggle {...props} label={label || props["aria-label"]!} />;
  return label ? <div className={`ops-toggle ${className || ""}`}>{label}{toggle}</div> : toggle;
}
export function Field({label, required, validationMessage, hint, children, className}: {
  label: string; required?: boolean; validationMessage?: string; hint?: string; children: ReactNode; className?: string;
}) {
  return <label className={`field ${className || ""}`}><span>{label}{required && " *"}</span>{children}
    {validationMessage ? <small role="alert" className="danger-text">{validationMessage}</small> : hint && <small>{hint}</small>}</label>;
}
export function PageHeader({title, description, actions, loading}: {title: string; description?: string; actions?: ReactNode; loading?: boolean}) {
  return <header className="ops-heading" aria-busy={loading}><div><h1>{title}</h1>{description && <small>{description}</small>}</div><div className="ops-actions">{actions}</div></header>;
}
export function Status({active, children}: {active: boolean; children: ReactNode}) {
  return <span className="ops-badge" data-active={active}>{children}</span>;
}
export function EmptyList({loading, text}: {loading: boolean; text: string}) {
  return <p className="ops-empty" role="status" aria-busy={loading}>
    {loading ? <LoaderCircle aria-hidden /> : <Inbox aria-hidden />}
    {loading ? t("加载中…", "Loading…") : text}
  </p>;
}
export function ResponsiveTable({headers, children}: {headers: string[]; children: ReactNode}) {
  return <div className="ops-table"><table><thead><tr>{headers.map(name => <th key={name}>{name}</th>)}</tr></thead><tbody>{children}</tbody></table></div>;
}
export function PaginatedList<T>({items, label, emptyText, loading, children, header, className, resetKey}: {
  items: T[]; label: string; emptyText: string; loading: boolean; children: (items: T[]) => ReactNode; header: ReactNode; className?: string; resetKey?: string;
}) {
  const [cursor, setCursor] = useState({key: resetKey, page: 0});
  const page = cursor.key === resetKey ? Math.min(cursor.page, Math.max(0, Math.ceil(items.length / 20) - 1)) : 0;
  return <section className={className} aria-label={label} aria-busy={loading}>{header}
    {items.length ? children(items.slice(page * 20, page * 20 + 20)) : <EmptyList loading={loading} text={emptyText} />}
    {items.length > 20 && <div className="ops-pages">
      <Button disabled={!page} onClick={() => setCursor({key: resetKey, page: page - 1})}>{t("上一页", "Previous")}</Button>
      {page + 1} / {Math.ceil(items.length / 20)}
      <Button disabled={(page + 1) * 20 >= items.length} onClick={() => setCursor({key: resetKey, page: page + 1})}>{t("下一页", "Next")}</Button>
    </div>}
  </section>;
}
export function ConfirmDialog({open, title, detail, onCancel, onConfirm, busy, confirmLabel, danger = true}: {
  open: boolean; title: string; detail: string; onCancel: () => void; onConfirm: () => void; busy: boolean; confirmLabel: string; danger?: boolean;
}) {
  return open && <Modal closeLabel={t("关闭", "Close")} className="ops-modal" title={title} close={onCancel} dismissible={!busy} footer={<>
    <Button disabled={busy} onClick={onCancel}>{t("取消", "Cancel")}</Button>
    <Button appearance={danger ? "danger" : "primary"} disabled={busy} onClick={onConfirm}>{confirmLabel}</Button></>}>{detail}</Modal>;
}
export function formatDate(value?: string) {
  return value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString() : "-";
}
