export type WorkerCancelAction = {
  cancel: (id: string) => void;
  pending: ReadonlySet<string>;
};

export function WorkerCancelButton({id, lang, action}: {
  id: string;
  lang: "zh" | "en";
  action: WorkerCancelAction;
}) {
  const pending = action.pending.has(id);
  return <button type="button" className="worker-cancel" disabled={pending}
    onClick={() => action.cancel(id)}>
    {pending ? (lang === "zh" ? "取消中…" : "Canceling…") : (lang === "zh" ? "取消任务" : "Cancel")}
  </button>;
}
