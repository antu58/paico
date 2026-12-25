import { type ReactNode, useId, useRef, useState } from "react";
import { CircleHelp, X } from "lucide-react";
import { Popover } from "./overlays";

export const nativeNotice=(lang:"zh"|"en")=>lang==="zh" ? "智能体以当前系统账号的权限直接读写这台设备上的文件。停止任务不会撤销修改。" : "Agents read and write files directly on this device with the current account’s permissions. Stopping a task won’t undo changes.";

export function AgentHelp({lang}: {lang:"zh"|"en"}) {
  const zh = lang === "zh";
  return <DeviceSectionHelp lang={lang} label={zh ? "智能体使用说明" : "About agents"}
    title={zh ? "智能体有什么用？" : "What do agents do?"}>
    <p>{zh ? "启用智能体后，派派就能使用这台电脑工作，比如运行代码、整理文件。" :
      "Enable an agent so Pai can run code or organize files on this computer."}</p>
    <p>{nativeNotice(lang)}</p>
  </DeviceSectionHelp>;
}

export function DeviceSectionHelp({lang, label, title, children}: {
  lang: "zh" | "en"; label: string; title: string; children: ReactNode;
}) {
  const description = useId();
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" ref={anchor} className="icon-button agent-help" aria-expanded={open}
      aria-label={label} onClick={() => setOpen(!open)}>
      <CircleHelp size={16} aria-hidden="true"/>
    </button>
    {open && <Popover anchor={anchor} label={title} placement="below-start" className="agent-help-popup" close={() => setOpen(false)}>
      <div className="section-heading">
        <strong>{title}</strong>
        <button type="button" className="icon-button" aria-describedby={description} aria-label={lang === "zh" ? "关闭说明" : "Close help"}
          onClick={() => {setOpen(false); anchor.current?.focus();}}><X size={15}/></button>
      </div>
      <div id={description}>{children}</div>
    </Popover>}
  </>;
}
