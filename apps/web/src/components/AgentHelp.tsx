import { type ReactNode, useId, useRef, useState } from "react";
import { CircleHelp, X } from "lucide-react";
import { Popover } from "./overlays";

export function AgentHelp({lang, local}: {lang:"zh"|"en"; local:boolean}) {
  const zh = lang === "zh";
  return <DeviceSectionHelp lang={lang} label={zh ? "智能体使用说明" : "About agents"}
    title={zh ? "智能体有什么用？" : "What do agents do?"}>
    <p>{zh ? "启用智能体后，派派就能使用这台电脑工作，比如运行项目、整理文件。" :
      "Enable an agent so Pai can run projects or organize files on this computer."}</p>
    <p>{local
      ? zh ? "要处理本机文件，请先添加对应的工作文件夹。" : "To work with local files, add the relevant work folder first."
      : zh ? "要处理电脑上的文件，请先在这台电脑上添加对应的工作文件夹。" : "To work with its files, add the relevant work folder on that computer first."}</p>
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
