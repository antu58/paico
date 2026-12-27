import type { ReactNode } from "react";
import { ArrowLeft, X } from "lucide-react";
import { desktop } from "../desktop";
import type { Lang } from "../preferences";
import { DialogSurface } from "./overlays";
import { WindowControls } from "./WindowControls";
import "./rail-layer.css";

// The native modal owns focus. Keep the original workspace mounted underneath.
export function RailLayer({lang, label, close, notice, shortcut, list, detail, className=""}:{
  lang:Lang; label:string; close:()=>void; notice?:boolean;
  shortcut:ReactNode; list:ReactNode; detail?:ReactNode; className?:string;
}) {
  const zh=lang==="zh";
  const exit=<button type="button" className="icon-button rail-close" aria-label={zh?"关闭":"Close"} onClick={close}><X size={19}/></button>;
  return <DialogSurface label={label} className={"rail-layer "+(desktop?"native ":"")+(detail?"expanded ":"")+className}
    close={close} cancel={close} dismissible={!detail}>
    <div className="rail-shade" onClick={detail?undefined:close}/>
    {desktop&&<div className="rail-drag"><WindowControls bridge={desktop} lang={lang}/></div>}
    {detail
      ? <button className="rail-back" onClick={close} aria-label={zh?"返回工作台":"Back to workspace"}>
          <ArrowLeft size={18}/>{zh?"返回":"Back"}
        </button>
      : <div className="rail-bottom">{notice?exit:shortcut}{notice?shortcut:exit}</div>}
    <nav className={"rail-list"+(notice?"":" account-options")} aria-label={label} onClick={e=>{if(!detail&&e.target===e.currentTarget)close()}}>{list}</nav>
    {detail&&<section key={label} className="rail-detail">{detail}</section>}
  </DialogSurface>;
}
