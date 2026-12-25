import type { CSSProperties, ReactNode } from "react";
import { PanelLeftClose, PanelLeftOpen, PanelRightClose, PanelRightOpen, Plus } from "lucide-react";
import type { Bot } from "../api/models";
import { WindowControls } from "./WindowControls";
import type { DesktopBridge } from "../desktop";
import type { ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
import { IconButton } from "./ui";
type Props = {
  lang: "zh" | "en";
  bridge?: DesktopBridge;
  theme: ResolvedTheme;
  openChats: () => void;
  tabs?: ReactNode;
  bot?: Bot;
  panelOpen: boolean;
  sidebarOpen: boolean;
  toggleSidebar?: () => void;
  newMember?:()=>void;
  togglePanel: () => void;
};

export function WorkspaceTitleBar({ lang, bridge, theme, openChats, tabs, bot, panelOpen, sidebarOpen, toggleSidebar, newMember, togglePanel }: Props) {
  const chrome = bridge?.windowChrome;
  const zh = lang === "zh";
  const controls = chrome?.immersive ? chrome.controlsSide : "none";
  const style = {
    "--titlebar-inset-left": `${controls === "left" ? chrome?.insetLeft ?? 0 : 0}px`,
  } as CSSProperties;
  const panelToggle = <IconButton keepFocus={!bridge} label={panelOpen ? (zh ? "收起派派详情" : "Collapse Pai Details") : (zh ? "展开派派详情" : "Expand Pai Details")} onClick={togglePanel}>{panelOpen ? <PanelRightClose size={18} strokeWidth={1.6} /> : <PanelRightOpen size={18} strokeWidth={1.6} />}</IconButton>;
  return (
    <header className="workspace-titlebar" data-controls-side={controls} style={style}>
      <div className="workspace-titlebar-leading">
        {bridge && <button className="workspace-brand" onClick={openChats} title={zh ? "派派协作" : "PaiCo"}>{chrome?.platform === "win32" && <AppIcon theme={theme} />}{zh ? "派派协作" : "PaiCo"}</button>}
        {!bridge&&sidebarOpen&&<h2 className="browser-chat-title">{zh?"对话":"Chats"}</h2>}
        {!bridge&&sidebarOpen&&newMember&&<IconButton className="sidebar-new-pai" label={zh?"新建派派":"New Pai"} onClick={newMember}><Plus size={17} strokeWidth={1.6}/></IconButton>}
        {toggleSidebar&&<IconButton label={sidebarOpen?(zh?"收起左侧栏":"Collapse sidebar"):(zh?"展开左侧栏":"Expand sidebar")} onClick={toggleSidebar}>{sidebarOpen?<PanelLeftClose size={17} strokeWidth={1.6}/>:<PanelLeftOpen size={17} strokeWidth={1.6}/>}</IconButton>}
      </div>
      <div className="workspace-titlebar-center">
        {bot && <>
          {tabs}
          <div className="workspace-titlebar-actions">
            {panelToggle}<WindowControls bridge={bridge} lang={lang} />
          </div>
        </>}
        {!bot && <div className="workspace-titlebar-actions"><WindowControls bridge={bridge} lang={lang} /></div>}
      </div>
    </header>
  );
}
