import { useToast } from "./Toast";
import { markdownSummary } from "./markdownSummary";
import { useRef, useState } from "react";
import { Check, GitBranch, LoaderCircle, ShieldAlert } from "lucide-react";
import { isWorkerCancellation, type WorkerDecisionCard } from "../api/models";

type Props = {
  card: WorkerDecisionCard;
  lang: "zh" | "en";
  disabled: boolean;
  status?: string | null;
  submit: (optionId: string, customInput?: string) => Promise<boolean>;
};

export function WorkerDecisionQuestion({ card, lang, disabled, submit, status }: Props) {
  const zh = lang === "zh";
  const permission = card.kind === "permission";
  const done = status === "confirmed";
  const Icon = done ? Check : permission ? ShieldAlert : GitBranch;
  const label = done ? (zh ? "已完成决策" : "Decision submitted")
    : status === "canceled" ? (zh ? "已取消" : "Canceled")
    : status ? (zh ? "已失效" : "Expired")
    : card.live_request ? (zh ? "权限申请" : "Permission request")
    : permission ? (zh ? "系统权限受阻" : "Permission needed")
    : (zh ? "需要决策" : "Decision needed");
  const noteLabel = permission ? (zh ? "补充说明（可选）" : "Optional note…")
    : (zh ? "补充说明，或直接输入你的决定（可选）…" : "Add a note or enter your own decision…");
  const cancel = card.options.find(isWorkerCancellation)?.id ?? "cancel";
  const options = card.options.filter(o=>!isWorkerCancellation(o));
  const [choice, choose] = useState("");
  const [note, setNote] = useState("");
  const [pending, setPending] = useState<string>();
  const {show} = useToast();
  const lock = useRef(false);

  async function answer(optionId: string) {
    if (disabled || lock.current) return;
    lock.current = true;
    setPending(optionId || "custom");
    try {
      // Keep the card locked after acceptance until the updated message arrives.
      if (await submit(optionId, card.allow_custom_input && optionId !== cancel ? note.trim() || undefined : undefined)) return;
    } catch {
      // The user can retry if the request fails.
    }
    lock.current = false;
    setPending(undefined);
    show(zh ? "提交失败，请重试。" : "Could not submit. Try again.", {tone:"error"});
  }

  return <section className={`question-card worker-decision-card ${permission ? "permission" : "decision"}`}
    aria-label={label} aria-busy={Boolean(pending)}>
    <header className="worker-decision-header">
      <span className={"worker-decision-badge"+(done?" completed":"")}><Icon size={15} aria-hidden="true"/>{label}</span>
      {card.node_name && <span className="worker-decision-node">{card.node_name}</span>}
    </header>
    <div className="worker-decision-body">
      <h3>{card.title}</h3>
      {status ? <>{done && <><p>{card.answer?.option_label}</p><p>{card.answer?.custom_input}</p></>}</>
        : <p>{card.live_request ? card.summary : markdownSummary(card.summary)}</p>}
    </div>
    {!status && <>
    {permission && (card.blocked_path || card.guide) && <div className="worker-decision-guide">
      {card.blocked_path && <code>{card.blocked_path}</code>}
      {card.guide && <p>{card.guide}</p>}
    </div>}
    {options.map((option,index) => <DecisionOption key={option.id} index={index} label={option.label}
      description={option.description} recommended={option.recommended} zh={zh} selected={choice===option.id}
      disabled={disabled || Boolean(pending)} toggle={()=>choose(choice===option.id?"":option.id)}/>)}
    {card.allow_custom_input && <input className="worker-decision-note" aria-label={noteLabel}
      placeholder={noteLabel} value={note} disabled={disabled || Boolean(pending)} onChange={event=>setNote(event.target.value)}/>}
    <div className="worker-decision-actions">
      <button type="button" className="worker-decision-cancel" disabled={disabled || Boolean(pending)}
        onClick={()=>void answer(cancel)}>{zh?"取消任务":"Cancel task"}</button>
      <button type="button" className="primary"
        disabled={disabled || Boolean(pending) || (!choice && (permission || !note.trim()))}
        onClick={()=>void answer(choice)}>
        {pending && <LoaderCircle size={14} className="worker-decision-spinner" aria-hidden/>}
        {pending ? (zh?"正在提交…":"Submitting…") : (zh?"确认提交":"Confirm")}
      </button>
    </div>
    </>}
  </section>;
}

export function DecisionOption({index,label,description,recommended,zh,selected,disabled,toggle}: {
  index:number; label:string; description?:string; recommended?:boolean; zh:boolean;
  selected:boolean; disabled:boolean; toggle:()=>void;
}) {
  return <button type="button" className="decision-option" aria-pressed={selected} disabled={disabled} onClick={toggle}>
    <span aria-hidden>{selected?<Check size={14}/>:index+1}</span>
    <div>{label}{description && <small>{description}</small>}</div>
    {recommended && <small>{zh?"推荐":"Recommended"}</small>}
  </button>;
}
