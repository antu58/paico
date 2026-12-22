import {HostOrigin} from "./HostProfile";
import { storageSummary } from "../api/cloudStorage";
import { sessionDisplayTitle, sidebarSessionStatus, type SidebarSessionStatus } from "../api/sessions";
import { nodeDisplayName } from "../api/nodeNames";
import { SkillsEmptyIllustration } from "./SkillsEmptyIllustration";
import { SessionChannel } from "./SessionChannel";
import { memberDisplayName } from "../api/memberNames";
import {
  Box,
  Folder,
  FolderPlus,
  Plus,
  X,
} from "lucide-react";
import { api } from "../api";
import type {
  Bot,
  Node,
  Project,
  ProjectGroup,
  Session,
  Skill,
  Workspace,
} from "../api/models";
import type { Creation } from "./WorkspaceDialogs";
import { Avatar, IconButton } from "./ui";
import type { DraftPreviews } from "../api/chatDrafts";
import { DraftPreview } from "./SessionList";
import { SessionSource } from "./CollaborationCard";
import { ManagedNodeActions } from "./NodeView";
import type { Mutate } from "./BotView";
import { DeviceIcon } from "./NodeActions";
import { hostMode } from "../api/hostMode";
import { HostDeviceAccess, deviceAvailability, hostDeviceName, useHostDevices } from "./HostDevices";

export type Page =
  | "bots"
  | "tasks"
  | "projects"
  | "skills"
  | "nodes"
  | "schedules"
  | "profile";
function GroupLabel({
  children,
  count,
}: {
  children: React.ReactNode;
  count?: number;
}) {
  return (
    <div className="group-label">
      {children}
      {count !== undefined && <span>{count}</span>}
    </div>
  );
}
function ListRow({
  active,
  icon,
  title,
  subtitle,
  metadata,
  end,
  extra,
  onClick,
}: {
  active: boolean;
  icon?: React.ReactNode;
  title: string;
  subtitle?: string;
  metadata?: React.ReactNode;
  end?: React.ReactNode;
  extra?: React.ReactNode;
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
        {metadata}
        {subtitle && <small>{subtitle}</small>}
        {extra}
      </span>
      {end}
    </button>
  );
}
export function nodeListName(node: Node, lang: "zh" | "en") {
  return hostMode ? hostDeviceName(node,lang) : nodeDisplayName(node,lang);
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
  observeRunning,
  state,
  mutate,
  page,
  lang,
  sidebarTitle,
  sidebar,
  session,
  currentGroup,
  currentProject,
  currentSkill,
  currentNode,
  nodes,
  select,
  selectGroup,
  draftPreviews,
  selectSession,
  newSession,
  setCreation,
  closeList,
  mergedHeader=false,
  retryRunner,
  refreshHosts,
  retryingRunner=false,
}: {
  state: Workspace;
  mutate: Mutate;
  page: Page;
  lang: "zh" | "en";
  sidebarTitle: string;
  observeRunning?: React.Ref<HTMLSpanElement>;
  sidebar: Session[];
  session?: Session;
  currentGroup?: ProjectGroup;
  currentProject?: Project;
  currentSkill?: Skill;
  currentNode?: Node;
  nodes: Node[];
  select: (page: Page, id: string) => void;
  selectGroup: (id: string) => void;
  draftPreviews: DraftPreviews;
  selectSession: (id: string) => void;
  newSession: (bot: Bot) => Promise<void>;
  setCreation: (type: Creation) => void;
  setCreationProject?: (id: string) => void;
  closeList: () => void;
  mergedHeader?:boolean;
  retryRunner?:()=>void;
  refreshHosts?:()=>Promise<void>;
  retryingRunner?:boolean;
}) {
  const devices = useHostDevices(page === "nodes");
  const skills = state.skills.filter(s=>s.builtin!==true);
  const renderBot = (b: Bot) => {
    const ownSidebarSessions = sidebar.filter(s => s.bot_id === b.bot_id);
    const empty = ownSidebarSessions.length === 0;
    const name = memberDisplayName(b, lang);
    const zh = lang === "zh";
    const composeLabel = zh ? `与${name}开启新会话` : `New chat with ${name}`;
    const title = b.summary ? `${name} — ${b.summary}` : name;
    const identity = <>
      <span className="av-wrap"><Avatar bot={b} size={19}/></span>
      <span className="list-row-text"><strong>{name}</strong>
        {hostMode && <HostOrigin id={b.bot_id} lang={lang}/>}
      </span>
      {b.deleting_at && <span className="member-deleting-label">{zh ? "删除中…" : "Deleting…"}</span>}
    </>;
    return (
      <div className="sidebar-pai" key={b.bot_id}>
        <div className={"sidebar-member-row" + (empty ? " sidebar-empty" : "")}>
          {empty ? (
            <button
              type="button"
              className="sidebar-pai-main"
              aria-label={zh ? `打开与${name}的新会话` : `Open new chat with ${name}`}
              title={title}
              onMouseDown={e => e.preventDefault()}
              onClick={() => void newSession(b)}
              disabled={Boolean(b.deleting_at)}
            >{identity}</button>
          ) : (
            <div className="sidebar-pai-main" role="heading" aria-level={3} title={title}>{identity}</div>
          )}
          <button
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
          </button>
        </div>
        {!empty && (
          <div className="session-list sidebar-shortcuts">
            {ownSidebarSessions.map(s => {
              const status = sidebarSessionStatus(s);
              const preview = draftPreviews.get(s.session_id);
              return <button
                key={s.session_id}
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
              </button>;
            })}
          </div>
        )}
      </div>
    );
  };
  const add =
    state.offline ? null : page === "bots"
      ? "bot"
      : page === "projects"
        ? "project"
        : page === "skills"
          ? "skill"
          : null;
  return (
    <aside className={"context-sidebar" + (page === "bots" ? " chat-sidebar" : page === "nodes" ? " device-sidebar" : "")} aria-label={sidebarTitle + "列表"}>
      {!mergedHeader&&<header className={"sidebar-head"+(page!=="bots"?" workspace-page-header":"")}>
        <div>
          <div className="sidebar-brand">
            {lang === "zh" ? "派派协作" : "PaiCo"}
          </div>
          <h2 className={page!=="bots"?"workspace-page-title":undefined}>{sidebarTitle}</h2>
        </div>
        {page === "projects" && (
          <IconButton label="新建项目组" onClick={() => setCreation("group")}>
            <FolderPlus size={18} />
          </IconButton>
        )}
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
              add==="bot" ? (lang==="en"?"New Pai":"新建派派") : add === "project"
                ? "新建项目"
                : (lang==="zh"?"添加技能":"Add skill")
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
        {page === "projects" && (
          <>
            {state.groups.map((g) => (
              <div key={g.group_id}>
                <ListRow
                  active={currentGroup?.group_id === g.group_id}
                  icon={<Folder size={18} />}
                  title={g.name}
                  subtitle={g.project_ids.length + " 个项目 · 项目组管理者"}
                  onClick={() => selectGroup(g.group_id)}
                />
                <div className="group-indent">
                  {state.projects
                    .filter((p) => p.group_id === g.group_id)
                    .map((p) => (
                      <ListRow
                        key={p.project_id}
                        active={
                          !currentGroup &&
                          currentProject?.project_id === p.project_id
                        }
                        icon={<Folder size={16} />}
                        title={p.name}
                        subtitle={
                          lang === "zh" ? `${p.bot_ids.length} 个派派` : `${p.bot_ids.length} ${p.bot_ids.length===1?"Pai":"Pais"}`
                        }
                        onClick={() => select("projects", p.project_id)}
                      />
                    ))}
                </div>
              </div>
            ))}
            <GroupLabel>独立项目</GroupLabel>
            {state.projects
              .filter((p) => !p.group_id)
              .map((p) => (
                <ListRow
                  key={p.project_id}
                  active={
                    !currentGroup && currentProject?.project_id === p.project_id
                  }
                  icon={<Folder size={18} />}
                  title={p.name}
                  subtitle={
                    lang === "zh" ? `${p.bot_ids.length} 个派派` : `${p.bot_ids.length} ${p.bot_ids.length===1?"Pai":"Pais"}`
                  }
                  onClick={() => select("projects", p.project_id)}
                />
              ))}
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
            {nodes.map(n=>{
              const active = state.workers.some(w=>w.node_id===n.node_id && ["queued","running","waiting_user"].includes(w.status));
              const device = devices?.nodes.find(d => d.node_id === n.node_id);
              const online = hostMode ? device?.online : n.online;
              const status = online === undefined ? "checking" : !online ? "offline" : active ? "running" : "standby";
              const legacyCloud = !hostMode && n.type === "cloud";
              const labels = {running: ["正在执行","Running"], standby: ["待命","Standby"], offline: ["离线","Offline"]};
              return <ManagedNodeActions key={n.node_id} node={n} lang={lang} mutate={mutate} quick protectedNode={active || (n.local && n.online)}>
                {menu=><div className={"device-row"+(currentNode?.node_id===n.node_id?" selected":"")} data-status={legacyCloud ? undefined : status}>
                  <button type="button" className={"list-row device-node-card "+(currentNode?.node_id===n.node_id?"selected":"")} onClick={()=>select("nodes",n.node_id)}>
                    <span className="device-icon"><DeviceIcon node={n} size={17}/></span>
                    <span className="device-copy">
                      <span className="node-card-heading">
                        <strong title={nodeListName(n,lang)}>{nodeListName(n,lang)}</strong>
                        {n.type!=="cloud"&&n.local&&<span className="device-local">{lang==="zh"?"本机":"This device"}</span>}
                      </span>
                      <span className="device-status">{legacyCloud ? storageSummary(n.cloud_storage,lang) : <>
                        {status !== "checking" && <span className="status-dot"/>}
                        {status === "checking" || (hostMode && status !== "running") ? deviceAvailability(device,lang) : labels[status][lang==="zh"?0:1]}
                      </>}</span>
                    </span>
                  </button>
                  {menu}
                </div>}
              </ManagedNodeActions>;
            })}
            {hostMode && refreshHosts && nodes.length > 0 && <HostDeviceAccess lang={lang} refresh={refreshHosts}/>}
          </>
        )}
      </div>
      {page === "nodes" && retryRunner && (
        <button className="secondary" disabled={retryingRunner} onClick={retryRunner}>
          {lang === "zh" ? "重试启动本机设备" : "Retry local device startup"}
        </button>
      )}
      {api.mode === "preview" && <footer className="sidebar-foot">{lang==="zh"?"本地预览":"Local preview"}</footer>}
    </aside>
  );
}
