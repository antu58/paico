import { HostOrigin } from "./HostProfile";
import { api } from "../api";
import { sessionDisplayTitle } from "../api/sessions";
import { memberDisplayName } from "../api/memberNames";
import { useEffect, useRef, type CSSProperties } from "react";
import { PanelLeftClose, PanelLeftOpen, PanelRightClose, PanelRightOpen, Plus, X } from "lucide-react";
import type { Session, Bot } from "../api/models";
import { WindowControls } from "./WindowControls";
import type { DesktopBridge } from "../desktop";
import type { ResolvedTheme } from "../preferences";
import { AppIcon } from "./AppIcon";
import { IconButton } from "./ui";
import { SessionChannel } from "./SessionChannel";
import { SessionStatusRing } from "./SessionStatusRing";

type Props = {
  lang: "zh" | "en";
  bridge?: DesktopBridge;
  theme: ResolvedTheme;
  openChats: () => void;
  tabs: Session[];
  bots: Bot[];
  activeSessionId?: string;
  temporarySessionIds?: string[];
  bot?: Bot;
  panelOpen: boolean;
  sidebarOpen: boolean;
  sidebarRunningVisible?: boolean;
  toggleSidebar?: () => void;
  newSession: () => void;
  newMember?:()=>void;
  togglePanel: () => void;
  selectSession: (id: string) => void;
  closeSession: (id: string) => void;
};

export function WorkspaceTitleBar({ lang, bridge, theme, openChats, tabs, bots, activeSessionId, temporarySessionIds=[], bot, panelOpen, sidebarOpen, sidebarRunningVisible, toggleSidebar, newMember, newSession, togglePanel, selectSession, closeSession }: Props) {
  const chrome = bridge?.windowChrome;
  const zh = lang === "zh";
  const controls = chrome?.immersive ? chrome.controlsSide : "none";
  const style = {
    "--titlebar-inset-left": `${controls === "left" ? chrome?.insetLeft ?? 0 : 0}px`,
  } as CSSProperties;
  const activeTab = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const tab = activeTab.current;
    if (!tab) return;
    const reveal = () => tab.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    reveal();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(reveal);
    observer.observe(tab.parentElement!);
    observer.observe(tab);
    return () => observer.disconnect();
  }, [activeSessionId, tabs.length]);
  const panelToggle = <IconButton label={panelOpen ? (zh ? "收起派派详情" : "Collapse Pai Details") : (zh ? "展开派派详情" : "Expand Pai Details")} onClick={togglePanel}>{panelOpen ? <PanelRightClose size={18} strokeWidth={1.6} /> : <PanelRightOpen size={18} strokeWidth={1.6} />}</IconButton>;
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
          {(!tabs.length || api.hosts) && <span className="titlebar-current-member">
            <span>{memberDisplayName(bot,lang)}</span>
            <HostOrigin id={bot.bot_id} lang={lang}/>
          </span>}
          <div className="session-tabs" role="tablist" aria-label={zh ? "已打开会话" : "Open chats"}>
            {tabs.filter(session => session.bot_id === bot.bot_id).map(session => {
              const owner = bots.find(b => b.bot_id === session.bot_id);
              if (!owner) return null;
              const active = session.session_id === activeSessionId;
              const temporary=temporarySessionIds.includes(session.session_id);
              const title=sessionDisplayTitle(session,lang);
              return <div className={`session-tab${active ? " active" : ""}${session.unread_count > 0 ? " unread" : ""}`} key={session.session_id} data-temporary={temporary||undefined} ref={active ? activeTab : undefined} title={`${memberDisplayName(owner,lang)} · ${title}`}>
                <button type="button" role="tab" aria-selected={active} aria-label={`${memberDisplayName(owner,lang)} · ${title}`} className="session-tab-select" onClick={() => selectSession(session.session_id)}>
                  {!temporary&&<SessionStatusRing session={session} lang={lang} hideRunning={active && sidebarOpen && sidebarRunningVisible} />}
                  <span className="session-tab-title">{title}</span>
                  <SessionChannel session={session} lang={lang}/>
                </button>
                <button type="button" className="session-tab-close" aria-label={`${zh ? "关闭会话" : "Close chat"} ${title}`} title={zh ? "关闭会话" : "Close chat"} onClick={() => closeSession(session.session_id)}><X size={14} strokeWidth={1.6} /></button>
              </div>;
            })}
          </div>
          <div className="workspace-titlebar-actions">
            <IconButton label={zh ? "新建会话" : "New chat"} onClick={newSession}><Plus size={18} strokeWidth={1.6} /></IconButton>
            {panelToggle}<WindowControls bridge={bridge} lang={lang} />
          </div>
        </>}
        {!bot && <div className="workspace-titlebar-actions"><WindowControls bridge={bridge} lang={lang} /></div>}
      </div>
    </header>
  );
}
