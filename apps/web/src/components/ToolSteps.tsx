import { memo, useState } from "react";
import type { ToolStep } from "../api/models";

function revealSteps(list:HTMLOListElement|null) {
  list?.scrollIntoView?.({block:"nearest",behavior:"instant"});
}

function stepLabel(step:ToolStep, zh:boolean, active:boolean) {
  const label=zh ? step.label : step.label_en;
  switch (!active && step.status==="running" ? "canceled" : step.status) {
    case "running": return (zh ? "正在" : "") + label + "…";
    case "succeeded": return (zh ? "已完成 · " : "Completed · ") + label;
    case "failed": return (zh ? "失败 · " : "Failed · ") + label;
    case "canceled": return (zh ? "已取消 · " : "Canceled · ") + label;
  }
}

export const ToolSteps=memo(function ToolSteps({id,steps,zh,active}:{id:string; steps:ToolStep[]; zh:boolean; active:boolean}) {
  const [expanded,setExpanded]=useState(false);
  const last=steps.at(-1)!;
  const running=active && last.status==="running";
  const count=steps.length;
  const summary=running || count===1 ? stepLabel(last,zh,active) : steps.every(step=>step.status==="succeeded")
    ? zh ? `已完成 ${count} 步` : `${count} steps completed`
    : zh ? `共 ${count} 步 · 部分未完成` : `${count} steps · Some incomplete`;
  return <div className="tool-steps" id={"message-"+id} data-message-id={id}
    data-running={running || undefined} aria-live={active ? "polite" : undefined}>
    {count===1 ? <span>{summary}</span> :
      <button type="button" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>{summary}</button>}
    {expanded && count>1 && <ol ref={revealSteps}>{steps.map(step=><li key={step.id}>{stepLabel(step,zh,active)}</li>)}</ol>}
  </div>;
});
