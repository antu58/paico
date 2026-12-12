import { useRef, useState } from "react";
import { GitBranch, LoaderCircle, ShieldAlert } from "lucide-react";
import { isWorkerCancellation, type WorkerDecisionCard } from "../api/models";

type Props = {
  card: WorkerDecisionCard;
  lang: "zh" | "en";
  disabled: boolean;
  submit: (optionId: string, customInput?: string) => Promise<boolean>;
};

export function WorkerDecisionQuestion({ card, lang, disabled, submit }: Props) {
  const zh = lang === "zh";
  const permission = card.kind === "permission";
  const Icon = permission ? ShieldAlert : GitBranch;
  const label = permission
    ? (zh ? "系统权限受阻" : "Permission needed")
    : (zh ? "需要决策" : "Decision needed");
  const noteLabel = zh ? "补充说明（可选）" : "Optional note…";
  const fallbackCancel = !card.options.some(isWorkerCancellation);
  const options = fallbackCancel
    ? [...card.options, {id:"cancel", label:zh ? "取消任务" : "Cancel task", style:"danger" as const}]
    : card.options;
  const [note, setNote] = useState("");
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState(false);
  const lock = useRef(false);

  async function answer(optionId: string) {
    if (disabled || lock.current) return;
    lock.current = true;
    setError(false);
    setPending(optionId);
    try {
      // Keep the card locked after acceptance until the updated message arrives.
      if (await submit(optionId, card.allow_custom_input && !(fallbackCancel && optionId === "cancel") ? note.trim() || undefined : undefined)) return;
    } catch {
      // The user can retry if the request fails.
    }
    lock.current = false;
    setPending(undefined);
    setError(true);
  }

  return <section className={`question-card worker-decision-card ${permission ? "permission" : "decision"}`}
    aria-label={label} aria-busy={Boolean(pending)}>
    <header className="worker-decision-header">
      <span className="worker-decision-badge"><Icon size={15} aria-hidden="true"/>{label}</span>
      {card.node_name && <span className="worker-decision-node">{card.node_name}</span>}
    </header>
    <div className="worker-decision-body">
      <h3>{card.title}</h3>
      <p>{card.summary}</p>
    </div>
    {permission && (card.blocked_path || card.guide) && <div className="worker-decision-guide">
      {card.blocked_path && <code>{card.blocked_path}</code>}
      {card.guide && <p>{card.guide}</p>}
    </div>}
    {card.allow_custom_input && <input
      className="worker-decision-note"
      aria-label={noteLabel}
      placeholder={noteLabel}
      value={note}
      disabled={disabled || Boolean(pending)}
      onChange={event => setNote(event.target.value)}
    />}
    {error && <p className="danger-text small" role="alert">{zh ? "提交失败，请重试。" : "Could not submit. Try again."}</p>}
    <div className="worker-decision-actions">
      {options.map(option => <button
        type="button"
        key={option.id}
        className={fallbackCancel && option.id === "cancel" ? "secondary worker-decision-cancel" : option.style || "secondary"}
        disabled={disabled || Boolean(pending)}
        onClick={() => void answer(option.id)}
      >
        {pending === option.id && <LoaderCircle size={14} className="worker-decision-spinner" aria-hidden="true"/>}
        {pending === option.id ? (zh ? "正在提交…" : "Submitting…") : option.label}
      </button>)}
    </div>
  </section>;
}
