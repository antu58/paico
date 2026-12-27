import type { CSSProperties } from "react";
import { PanelLeft, PanelRight } from "lucide-react";
import { WindowControls } from "./WindowControls";
import type { DesktopBridge } from "../desktop";
import type { Lang } from "../preferences";

export function PanelToggle({lang, side, open, toggle}: {
  lang:Lang; side:"left"|"right"; open:boolean; toggle:()=>void;
}) {
  const left = side==="left";
  const label = lang==="zh"
    ? (open?"收起":"展开") + (left?"左侧栏":"派派详情")
    : (open?"Collapse ":"Expand ") + (left?"sidebar":"Pai Details");
  const Icon = left ? PanelLeft : PanelRight;
  return <button type="button" className={"icon-button panel-anchor anchor-"+side} title={label} aria-label={label} aria-expanded={open} onClick={toggle} onMouseDown={e=>e.preventDefault()}>
    <Icon size={18} strokeWidth={1.6}/>
  </button>;
}

type Props = {
  lang: Lang;
  bridge: DesktopBridge;
  openChats: () => void;
  panelOpen: boolean;
  sidebarOpen: boolean;
  toggleSidebar?: () => void;
  togglePanel?: () => void;
};

export function WorkspaceTitleBar({lang, bridge, openChats, panelOpen, sidebarOpen, toggleSidebar, togglePanel}: Props) {
  const chrome = bridge.windowChrome;
  const controls = chrome?.immersive ? chrome.controlsSide : "none";
  const style = {"--titlebar-inset-left": (controls==="left" ? chrome?.insetLeft : 0)+"px"} as CSSProperties;
  return (
    <header className="workspace-titlebar" data-controls-side={controls} style={style}>
      <div className="workspace-titlebar-leading">
        <button className="workspace-brand" onClick={openChats} title={lang==="zh"?"派派协作":"PaiCo"}>PaiCo</button>
        {toggleSidebar&&<PanelToggle lang={lang} side="left" open={sidebarOpen} toggle={toggleSidebar}/>}
      </div>
      <div className="workspace-titlebar-center">
        <div className="workspace-titlebar-actions">
          {togglePanel&&<PanelToggle lang={lang} side="right" open={panelOpen} toggle={togglePanel}/>}
          <WindowControls bridge={bridge} lang={lang}/>
        </div>
      </div>
    </header>
  );
}
