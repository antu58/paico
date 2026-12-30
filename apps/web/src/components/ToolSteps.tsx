import { memo, useState } from "react";
import type { ToolStep } from "../api/models";

function revealSteps(list:HTMLOListElement|null) {
  list?.scrollIntoView?.({block:"nearest",behavior:"instant"});
}

export const ToolSteps=memo(function ToolSteps({id,steps,zh,active}:{id:string; steps:ToolStep[]; zh:boolean; active:boolean}) {
  const [expanded,setExpanded]=useState(false);
  const last=steps.at(-1)!;
  const running=active && last.status==="running";
  const labels=[...new Set(steps.map(step=>zh ? step.label : step.label_en))];
  const count=labels.length;
  const summary=running ? (zh?"正在"+last.label:last.label_en)+"…" : count===1 ? labels[0]
    : zh ? `共 ${count} 项操作` : `${count} actions`;
  return <div className="tool-steps" id={"message-"+id} data-message-id={id}
    data-running={running || undefined} aria-live={active ? "polite" : undefined}>
    {count===1 ? <span>{summary}</span> :
      <button type="button" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>{summary}</button>}
    {expanded && count>1 && <ol ref={revealSteps}>{labels.map(label=><li key={label}>{label}</li>)}</ol>}
  </div>;
});
