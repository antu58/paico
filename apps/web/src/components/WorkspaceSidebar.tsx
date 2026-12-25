import { PaiStatus } from "./PaiPresence";
import { sessionDisplayTitle, sidebarSessionStatus, type SidebarSessionStatus } from "../api/sessions";
import { SkillsEmptyIllustration } from "./SkillsEmptyIllustration";
import { SessionChannel } from "./SessionChannel";
import { memberDisplayName } from "../api/memberNames";
import {
  Box,
  Plus,
  X,
} from "lucide-react";
import {HostExtension} from "./HostExtensions";
import {hostExtensions} from "../api/hostMode";
import { api } from "../api";
import type {
  Bot,
  Node,
  Session,
  Skill,
  Workspace,
} from "../api/models";
import type { Creation } from "./WorkspaceDialogs";
import { Avatar, IconButton } from "./ui";
import type { DraftPreviews } from "../api/chatDrafts";
import { DraftPreview } from "./SessionList";
import { SessionMore } from "./SessionTitle";
import { SessionSource } from "./CollaborationCard";
import { ManagedNodeActions } from "./NodeView";
import type { Mutate } from "./BotView";
import { DeviceIcon } from "./NodeActions";
import { DeviceNotice, useDeviceConnection, EmptyDevices, deviceAvailability, hostDeviceName, useDeviceDisplay } from "./HostDevices";

export type Page =
  | "bots"
  | "tasks"
  | "skills"
  | "mcp"
  | "nodes"
  | "schedules"
  | "profile";
function ListRow({
  active,
  icon,
  title,
  onClick,
}: {
  active: boolean;
  icon?: React.ReactNode;
  title: string;
  onClick: () => void;
}) {
  return (
    <button
      className={"list-row " + (active ? "selected" : "")}
      onClick={onClick}
    >
      {icon}
      <span className="list-row-text">
        <strong>{title}</strong>
      </span>
    </button>
  );
}
export function nodeListName(node: Node, lang: "zh" | "en") {
  return hostDeviceName(node,lang);
}
function SidebarStatus({status, lang, observe}: {
  observe?: React.Ref<HTMLSpanElement>;
  status: SidebarSessionStatus;
  lang: "zh" | "en";
}) {
  // Shared tab/history rings still show completed read sessions.
  if (status === "complete-read") return <span className="sidebar-status-slot" aria-hidden="true"/>;
  const labels = {
    attention: {zh: "需要你", en: "Needs you"},
    running: {zh: "进行中", en: "Running"},
    "complete-unread": {zh: "完成（未读）", en: "Completed (unread)"},
  };
  const label = labels[status][lang];
  return <span className="sidebar-status-slot" role="img" aria-label={label} title={label}>
    <span ref={status === "running" ? observe : undefined} className="sidebar-status-mark" data-status={status} aria-hidden="true"/>
  </span>;
}

export function WorkspaceSidebar({
  configuring,
  observeRunning,
  state,
  mutate,
  page,
  lang,
  sidebarTitle,
  sidebar,
  session,
  currentSkill,
  currentNode,
  nodes,
  select,
  draftPreviews,
  selectSession,
  newSession,
  setCreation,
  closeList,
  mergedHeader=false,
  retryRunner,
  retryingRunner=false,
}: {
  configuring?: string;
  state: Workspace;
  mutate: Mutate;
  page: Page;
  lang: "zh" | "en";
  sidebarTitle: string;
  observeRunning?: React.Ref<HTMLSpanElement>;
  sidebar: Session[];
  session?: Session;
  currentSkill?: Skill;
  currentNode?: Node;
  nodes: Node[];
  select: (page: Page, id: string) => void;
  draftPreviews: DraftPreviews;
  selectSession: (id: string) => void;
  newSession: (bot: Bot) => Promise<void>;
  setCreation: (type: Creation) => void;
  closeList: () => void;
  mergedHeader?:boolean;
  retryRunner?:()=>void;
  retryingRunner?:boolean;
}) {
  const devices = useDeviceDisplay(page === "nodes");
  const connection = useDeviceConnection(state.offline,page === "nodes");
  const skills = state.skills.filter(s=>s.builtin!==true);
  const renderBot = (b: Bot) => {
    const ownSidebarSessions = sidebar.filter(s => s.bot_id === b.bot_id);
    const empty = ownSidebarSessions.length === 0;
    const first = ownSidebarSessions.find(s => !s.deleting_at);
    const name = memberDisplayName(b, lang);
    const zh = lang === "zh";
    const setup=b.setup_status && b.setup_status!=="ready";
    const composeLabel = zh ? `与${name}开启新会话` : `New chat with ${name}`;
    const title = b.summary ? `${name} — ${b.summary}` : name;
    const identity = <>
      <span className="av-wrap"><Avatar bot={b} size={19}/></span>
      <span className="list-row-text"><strong>{name}</strong>
        <PaiStatus bot={b} lang={lang}/>
      </span>
      {setup && <span className="member-deleting-label">{b.setup_status==="failed" && b.bot_id!==configuring ? (zh?"配置失败":"Setup failed") : (zh?"配置中":"Setting up")}</span>}
      {b.deleting_at && <span className="member-deleting-label">{zh ? "删除中…" : "Deleting…"}</span>}
    </>;
    return (
      <div className="sidebar-pai" key={b.bot_id}>
        <div className={"sidebar-member-row" + (empty ? " sidebar-empty" : "")}>
          <button
            type="button"
            className="sidebar-pai-main"
            aria-description={setup ? undefined : empty ? (zh ? "新建会话" : "New chat") : (zh ? "打开首个会话" : "Open first conversation")}
            title={title}
            onMouseDown={e => e.preventDefault()}
            onClick={() => {
              if (setup || !first) return void newSession(b);
              if (first.session_id === session?.session_id) closeList();
              else selectSession(first.session_id);
            }}
            disabled={Boolean(b.deleting_at) || (!first && !empty)}
          >{identity}</button>
          {!setup && <button
            type="button"
            className="sidebar-compose"
            aria-label={composeLabel}
            title={composeLabel}
            disabled={Boolean(b.deleting_at)}
            onMouseDown={e => e.preventDefault()}
            onClick={e => {e.stopPropagation(); void newSession(b);}}
          >
            <svg
              width="15"
              height="15"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M9.5 2.5H4a1.5 1.5 0 0 0-1.5 1.5v8A1.5 1.5 0 0 0 4 13.5h8a1.5 1.5 0 0 0 1.5-1.5V6.5" />
              <path d="M12.2 2.3a1.3 1.3 0 0 1 1.8 1.8L8.2 9.9l-2.4.6.6-2.4 5.8-5.8Z" />
            </svg>
            {empty && <span className="sidebar-compose-hint">{zh ? "新会话" : "New chat"}</span>}
          </button>}
        </div>
        {!setup && !empty && (
          <div className="session-list sidebar-shortcuts">
            {ownSidebarSessions.map(s => {
              const status = sidebarSessionStatus(s);
              const preview = draftPreviews.get(s.session_id);
              return <div key={s.session_id} className="sidebar-session-entry">
              <button
                className={"session-row sidebar-session-row " + (s.session_id === session?.session_id ? "selected " : "") + (status !== "complete-read" ? "highlighted" : "")}
                onClick={() => selectSession(s.session_id)}
                disabled={Boolean(b.deleting_at)}
                title={sessionDisplayTitle(s,lang)}
              >
                <span className="session-label">
                  <span className="session-name">{preview ? <DraftPreview text={preview} lang={lang}/> : sessionDisplayTitle(s,lang)}</span>
                  <SessionSource sourceId={s.source_bot_id} bots={state.bots} lang={lang}/>
                </span>
                <SessionChannel session={s} lang={lang}/>
                <SidebarStatus status={status} lang={lang} observe={s.session_id === session?.session_id ? observeRunning : undefined}/>
              </button>
              <SessionMore session={s} lang={lang}/>
              </div>;
            })}
          </div>
        )}
      </div>
    );
  };
  const add =
    state.offline ? null : page === "bots"
      ? "bot"
      : page === "skills" ? "skill" : null;
  return (
    <aside className={"context-sidebar" + (page === "bots" ? " chat-sidebar" : page === "nodes" ? " device-sidebar" : "")} aria-label={sidebarTitle + "列表"}>
      {!mergedHeader&&<header className={"sidebar-head"+(page!=="bots"?" workspace-page-header":"")}>
        <div>
          <div className="sidebar-brand">
            {lang === "zh" ? "派派协作" : "PaiCo"}
          </div>
          <h2 className={page!=="bots"?"workspace-page-title":undefined}>{sidebarTitle}</h2>
        </div>
        {page === "bots" && <button
          className="mobile-close icon-button"
          aria-label={lang === "zh" ? "关闭列表" : "Close list"}
          onClick={closeList}
        >
          <X size={19} />
        </button>}
        {add && (
          <IconButton
            className={add==="bot" ? "sidebar-new-pai" : undefined}
            label={
              add==="bot" ? (lang==="en"?"New Pai":"新建派派") : (lang==="zh"?"添加技能":"Add skill")
            }
            onClick={() => setCreation(add)}
          >
            <Plus size={add === "bot" ? 17 : 20} strokeWidth={add === "bot" ? 1.6 : undefined} />
          </IconButton>
        )}
        {page !== "bots" && <button
          className="mobile-close icon-button"
          aria-label="关闭列表"
          onClick={closeList}
        >
          <X size={19} />
        </button>}
      </header>}
      <div className="sidebar-scroll">
        {page === "bots" && (
          <>
            {state.bots.filter(b=>b.kind==="secretary").map(renderBot)}
            {state.bots.filter(b=>b.kind!=="secretary").map(renderBot)}
          </>
        )}
        {page === "skills" && (
          <>
            {!skills.length&&<SkillsEmptyIllustration lang={lang}/>}
            {skills.map((s) => (
              <ListRow
                key={s.skill_id}
                active={currentSkill?.skill_id === s.skill_id}
                icon={
                  <span className="skill-icon">
                    <Box size={19} />
                  </span>
                }
                title={s.name}
                onClick={() => select("skills", s.skill_id)}
              />
            ))}
          </>
        )}
        {page === "nodes" && (
          <>
            {mergedHeader && !!nodes.length && connection && <DeviceNotice reason={connection} lang={lang}/>}
            {nodes.map(n=>{
              const active = state.workers.some(w=>w.node_id===n.node_id && ["queued","running","waiting_user"].includes(w.status));
              const device = devices?.nodes.find(d => d.node_id === n.node_id);
              const status = connection ? undefined : !device ? "checking" : !device.online ? "offline" : active ? "running" : "standby";
              return <ManagedNodeActions key={n.node_id} node={n} lang={lang} mutate={mutate} quick protectedNode={active || (n.local && n.online)}>
                {menu=><div className={"device-row"+(currentNode?.node_id===n.node_id?" selected":"")} data-status={status}>
                  <button type="button" className={"list-row device-node-card "+(currentNode?.node_id===n.node_id?"selected":"")} onClick={()=>select("nodes",n.node_id)}>
                    <span className="device-icon"><DeviceIcon node={n} size={17}/></span>
                    <span className="device-copy">
                      <span className="node-card-heading">
                        <strong title={nodeListName(n,lang)}>{nodeListName(n,lang)}</strong>
                        {n.type!=="cloud"&&n.local&&<span className="device-local">{lang==="zh"?"本机":"This device"}</span>}
                      </span>
                      {!connection && <span className="device-status">
                        {status !== "checking" && <span className="status-dot"/>}
                        {status === "running" ? (lang==="zh"?"正在执行":"Running") : deviceAvailability(device,lang)}
                      </span>}
                    </span>
                  </button>
                  {!connection && menu}
                </div>}
              </ManagedNodeActions>;
            })}
            {mergedHeader && !nodes.length && <EmptyDevices lang={lang} loading={state.loading} offline={state.offline}/>}
            {!connection && api.hosts && <HostExtension extensions={hostExtensions(api.hosts)} slot="node.list.banner" lang={lang}/>}
          </>
        )}
      </div>
      {page === "nodes" && retryRunner && (
        <button className="secondary" disabled={retryingRunner} onClick={retryRunner}>
          {retryingRunner ? (lang === "zh" ? "正在重试…" : "Retrying…") : (lang === "zh" ? "重试启动本机设备" : "Retry local device startup")}
        </button>
      )}
      {api.mode === "preview" && <footer className="sidebar-foot">{lang==="zh"?"本地预览":"Local preview"}</footer>}
    </aside>
  );
}
