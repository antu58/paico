import { WorkspacePageHeader } from "./WorkspacePageHeader";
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
  RefreshCw,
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
import { Avatar, Dot, IconButton } from "./ui";
import { DraftPreview } from "./SessionList";
import { SessionSource } from "./CollaborationCard";
import { DeviceIcon } from "./NodeActions";

export type Page =
  | "bots"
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
  return nodeDisplayName(node,lang);
}
function SidebarStatus({status, lang}: {
  status: SidebarSessionStatus;
  lang: "zh" | "en";
}) {
  // Shared tab/history rings still show completed read sessions.
  if (status === "complete-read") return null;
  const labels = {
    attention: {zh: "需要你", en: "Needs you"},
    running: {zh: "进行中", en: "Running"},
    "complete-unread": {zh: "完成（未读）", en: "Completed (unread)"},
  };
  const label = labels[status][lang];
  return <span className="sidebar-status-slot" role="img" aria-label={label} title={label}>
    <span className="sidebar-status-mark" data-status={status} aria-hidden="true"/>
  </span>;
}

export function WorkspaceSidebar({
  state,
  page,
  lang,
  sidebarTitle,
  bot,
  sidebar,
  session,
  currentGroup,
  currentProject,
  currentSkill,
  currentNode,
  nodes,
  select,
  selectGroup,
  expandedBots,
  draftStatus,
  draftPreviews,
  clickBot,
  selectSession,
  newSession,
  setCreation,
  closeList,
  mergedHeader=false,
  retryRunner,
  retryingRunner=false,
}: {
  state: Workspace;
  page: Page;
  lang: "zh" | "en";
  sidebarTitle: string;
  bot?: Bot;
  sidebar: Session[];
  session?: Session;
  currentGroup?: ProjectGroup;
  currentProject?: Project;
  currentSkill?: Skill;
  currentNode?: Node;
  nodes: Node[];
  select: (page: Page, id: string) => void;
  selectGroup: (id: string) => void;
  expandedBots: ReadonlySet<string>;
  draftPreviews: ReadonlyMap<string, string>;
  draftStatus: (botId:string)=>"active"|"resume"|undefined;
  clickBot: (bot: Bot) => void;
  selectSession: (id: string) => void;
  newSession: (bot: Bot) => Promise<void>;
  setCreation: (type: Creation) => void;
  setCreationProject?: (id: string) => void;
  closeList: () => void;
  mergedHeader?:boolean;
  retryRunner?:()=>void;
  retryingRunner?:boolean;
}) {
  const skills = state.skills.filter(s=>s.builtin!==true);
  const renderBot = (b: Bot) => {
    const resume=draftStatus(b.bot_id)==="resume";
    const ownSidebarSessions = sidebar.filter(s => s.bot_id === b.bot_id);
    const hasShortcuts = ownSidebarSessions.length > 0;
    const expanded = hasShortcuts && expandedBots.has(b.bot_id);
    const active = b.bot_id === bot?.bot_id;
    const hasSelectedVisibleShortcut = expanded && Boolean(session && ownSidebarSessions.some(s => s.session_id === session.session_id));
    const rowSelected = active && !hasSelectedVisibleShortcut;
    const name = memberDisplayName(b, lang);
    const zh = lang === "zh";
    const composeLabel = zh ? `与${name}开启新会话` : `New chat with ${name}`;
    const mainLabel = resume ? (zh ? `返回${name}的草稿` : `Resume draft with ${name}`) : hasShortcuts
      ? (zh ? `${expanded ? "折叠" : "展开"}${name}的会话` : `${expanded ? "Collapse" : "Expand"} chats with ${name}`)
      : (zh ? `打开与${name}的新会话` : `Open new chat with ${name}`);
    return (
      <div className="sidebar-pai" key={b.bot_id}>
        <div className={"sidebar-member-row" + (rowSelected ? " selected" : "")}>
          <button
            type="button"
            className="sidebar-pai-main"
            aria-expanded={hasShortcuts && !resume ? expanded : undefined}
            aria-label={mainLabel}
            title={b.summary ? `${name} — ${b.summary}` : name}
            onMouseDown={e => e.preventDefault()}
            onClick={() => clickBot(b)}
            disabled={Boolean(b.deleting_at)}
          >
            <span className="av-wrap">
              <Avatar bot={b} size={32}/>
            </span>
            <span className="list-row-text">
              <strong>{name}</strong>
              {!expanded && hasShortcuts && <span className="sidebar-fold-count">{ownSidebarSessions.length}</span>}
            </span>
            {b.deleting_at && <span className="member-deleting-label">{zh ? "删除中…" : "Deleting…"}</span>}
          </button>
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
          </button>
        </div>
        {expanded && (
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
                <SidebarStatus status={status} lang={lang}/>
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
    <aside className={"context-sidebar" + (page === "bots" ? " chat-sidebar" : "")} aria-label={sidebarTitle + "列表"}>
      {!mergedHeader&&<WorkspacePageHeader className={"sidebar-head"+(page!=="bots"?" workspace-page-header":"")}>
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
        {page==="nodes"&&retryRunner&&<button className="icon-button" disabled={retryingRunner} aria-label={lang==="zh"?"重试启动本机设备":"Retry local device startup"} title={lang==="zh"?"重试启动本机设备":"Retry local device startup"} onClick={retryRunner}><RefreshCw size={16}/></button>}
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
      </WorkspacePageHeader>}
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
                          lang === "zh" ? `${p.bot_ids.length} 个派派 · ${p.node_ids.length} 个设备` : `${p.bot_ids.length} ${p.bot_ids.length===1?"Pai":"Pais"} · ${p.node_ids.length} ${p.node_ids.length===1?"device":"devices"}`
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
                    lang === "zh" ? `${p.bot_ids.length} 个派派 · ${p.node_ids.length} 个设备` : `${p.bot_ids.length} ${p.bot_ids.length===1?"Pai":"Pais"} · ${p.node_ids.length} ${p.node_ids.length===1?"device":"devices"}`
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
            {!state.nodes.length && <p className="sidebar-empty">{lang === "zh" ? "暂无设备" : "No devices"}</p>}
            {nodes.map(n=>(
              <button key={n.node_id} className={"list-row device-node-card "+(currentNode?.node_id===n.node_id?"selected":"")} onClick={()=>select("nodes",n.node_id)}>
                <span className="node-card-heading"><DeviceIcon node={n} size={18}/><strong title={nodeListName(n,lang)}>{nodeListName(n,lang)}</strong><Dot online={n.online}/></span>
              </button>
            ))}
          </>
        )}
      </div>
      {api.mode === "preview" && <footer className="sidebar-foot">{lang==="zh"?"本地预览":"Local preview"}</footer>}
    </aside>
  );
}
