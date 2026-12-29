import { lazy, Suspense, useEffect, useRef, type ReactNode } from "react";
import { useTopics } from "../api/topics";
import { PaiStatus } from "./PaiPresence";
import { sessionDisplayTitle, sidebarSessionStatus, type SidebarSessionStatus } from "../api/sessions";
import { RiverEmpty } from "./RiverEmpty";
import { SessionChannel } from "./SessionChannel";
import { memberDisplayName } from "../api/memberNames";
import {
  Box,
  Hash,
  Search,
  Plus,
  X,
} from "lucide-react";
import {HostExtension} from "./HostExtensions";
import {hostExtensions} from "#host-mode";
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
import { SessionPreview } from "./CollaborationCard";
import type { Mutate } from "./BotView";
import { DeviceIcon } from "./NodeActions";
import { DeviceNotice, useDeviceConnection, EmptyDevices, deviceAvailability, hostDeviceName, useDeviceDisplay } from "./HostDevices";

const ManagedNodeActions = lazy(() => import("./NodeView").then(m => ({default: m.ManagedNodeActions})));

export type Page =
  | "bots"
  | "tasks"
  | "skills"
  | "mcp"
  | "nodes"
  | "schedules"
  | "notifications"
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
        <strong title={title}>{title}</strong>
      </span>
    </button>
  );
}
export function nodeListName(node: Node, lang: "zh" | "en") {
  return hostDeviceName(node,lang);
}
function SidebarStatus({status, lang, unread}: {
  status: SidebarSessionStatus;
  lang: "zh" | "en";
  unread: number;
}) {
  if (status === "complete-read") return <span className="sidebar-status-slot" aria-hidden="true"/>;
  const labels = {
    attention: {zh: "需要你", en: "Needs you"},
    running: {zh: "进行中", en: "Running"},
    "complete-unread": {zh: "完成（未读）", en: "Completed (unread)"},
  };
  const label = labels[status][lang];
  const withUnread=status==="running" && unread>0;
  return <span className="sidebar-status-slot" role="img" aria-label={label} title={label}
    aria-description={withUnread ? (lang==="zh"?"有未读消息":"Unread messages") : undefined}>
    <span className="sidebar-status-mark" data-status={status} aria-hidden="true">{status==="attention" && label}</span>
  </span>;
}

function PaiGroup({id, children}: {id?: string; children: ReactNode}) {
  const ref = useRef<HTMLDivElement>(null);
  const {watch} = useTopics();
  useEffect(() => {
    if (!id) return;
    if (typeof IntersectionObserver === "undefined") return watch(id);
    let release: (()=>void) | undefined;
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) release ??= watch(id);
      else { release?.(); release = undefined; }
    });
    observer.observe(ref.current!);
    return () => { observer.disconnect(); release?.(); };
  }, [id, watch]);
  return <div className="sidebar-pai" ref={ref}>{children}</div>;
}

export function WorkspaceSidebar({
  configuring,
  openSearch,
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
  openMain,
  setCreation,
  closeList,
  mobile,
  toggleList,
  retryRunner,
  retryingRunner=false,
}: {
  configuring?: string;
  state: Workspace;
  mutate: Mutate;
  page: Page;
  lang: "zh" | "en";
  sidebarTitle: string;
  openSearch: ()=>void;
  sidebar: Session[];
  session?: Session;
  currentSkill?: Skill;
  currentNode?: Node;
  nodes: Node[];
  select: (page: Page, id: string) => void;
  draftPreviews: DraftPreviews;
  selectSession: (id: string) => void;
  openMain: (bot: Bot) => void;
  setCreation: (type: Creation) => void;
  closeList: () => void;
  mobile: boolean;
  toggleList?:ReactNode;
  retryRunner?:()=>void;
  retryingRunner?:boolean;
}) {
  const mergedHeader = mobile && page === "nodes";
  const devices = useDeviceDisplay(page === "nodes");
  const connection = useDeviceConnection(state.offline,page === "nodes");
  const skills = state.skills.filter(s=>s.builtin!==true);
  const renderBot = (b: Bot) => {
    const ownSidebarSessions = sidebar.filter(s => s.bot_id === b.bot_id);
    const main = ownSidebarSessions.find(s => s.is_main);
    const current = !!main && main.session_id === session?.session_id;
    const topics = ownSidebarSessions.filter(s => s.topic_status === "active" && !s.is_main);
    const name = memberDisplayName(b, lang);
    const zh = lang === "zh";
    const setup=b.setup_status && b.setup_status!=="ready";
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
      <PaiGroup key={b.bot_id} id={setup || b.deleting_at ? undefined : b.bot_id}>
        <div className="sidebar-member-row">
          <button
            type="button"
            className={"sidebar-pai-main" + (current ? " selected" : "")}
            aria-current={current || undefined}
            aria-description={setup ? undefined : zh ? "主会话" : "Main"}
            title={title}
            onMouseDown={e => e.preventDefault()}
            onClick={() => openMain(b)}
            disabled={Boolean(b.deleting_at)}
          >
            {identity}
            {!setup && main && <SidebarStatus status={sidebarSessionStatus(main)} unread={main.unread_count} lang={lang}/>}
          </button>
          <SessionMore session={main} lang={lang}/>
        </div>
        {!setup && topics.length > 0 && (
          <div className="session-list sidebar-shortcuts">
            {topics.map(s => {
              const status = sidebarSessionStatus(s);
              const preview = draftPreviews.get(s.session_id);
              return <div key={s.session_id} className="sidebar-session-entry">
              <button
                className={"session-row sidebar-session-row " + (s.session_id === session?.session_id ? "selected " : "") + (status !== "complete-read" ? "highlighted" : "")}
                aria-current={s.session_id === session?.session_id || undefined}
                onClick={() => selectSession(s.session_id)}
                disabled={Boolean(b.deleting_at)}
                title={sessionDisplayTitle(s,lang)}
              >
                <Hash className="sidebar-hash" size={14} aria-hidden/>
                <span className="session-label">
                  <span className="session-name">{preview ? <DraftPreview text={preview} lang={lang}/> : sessionDisplayTitle(s,lang)}</span>
                  {!preview && <SessionPreview compact session={s} bots={state.bots} lang={lang}/>}
                </span>
                <SessionChannel session={s} lang={lang}/>
                <SidebarStatus status={status} unread={s.unread_count} lang={lang}/>
              </button>
              <SessionMore session={s} lang={lang}/>
              </div>;
            })}
          </div>
        )}
      </PaiGroup>
    );
  };
  const add =
    state.offline ? null : page === "bots"
      ? "bot"
      : page === "skills" ? "skill" : null;
  return (
    <aside className={"context-sidebar" + (page === "bots" ? " chat-sidebar" : page === "nodes" ? " device-sidebar" : "")} aria-label={sidebarTitle + "列表"}>
      {!mergedHeader&&<header className={"sidebar-head"+(page!=="bots"?" workspace-page-header":"")}>
        {toggleList}
        <div>
          <div className="sidebar-brand">
            {lang === "zh" ? "派派协作" : "PaiCo"}
          </div>
          <h2 className={page!=="bots"?"workspace-page-title":undefined}>{sidebarTitle}</h2>
        </div>
        {page==="bots" && mobile && <IconButton className="sidebar-search"
          label={lang==="zh"?"全局搜索":"Global search"} onClick={openSearch}><Search size={19}/></IconButton>}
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
            {!state.bots.length && !state.loading && !state.offline && <RiverEmpty scene={mobile?"call":"drift"} title={lang==="zh"?"暂无派派":"No Pais"}/>}
            {state.bots.filter(b=>b.kind==="secretary").map(renderBot)}
            {state.bots.filter(b=>b.kind!=="secretary").map(renderBot)}
          </>
        )}
        {page === "skills" && (
          <>
            {!skills.length && !state.loading && !state.offline && <RiverEmpty scene="summit" title={lang==="zh"?"暂无技能":"No skills"}/>}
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
          <Suspense>
            {mergedHeader && !!nodes.length && connection && <DeviceNotice reason={connection} lang={lang}/>}
            {nodes.map(n=>{
              const active = state.workers.some(w=>w.node_id===n.node_id && ["queued","running","waiting_user"].includes(w.status));
              const device = devices?.nodes.find(d => d.node_id === n.node_id);
              const status = connection ? undefined : !device ? "checking" : n.accepting_work===false || device.worker_enabled===false ? "paused" : !device.online ? "offline" : active ? "running" : "standby";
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
                        {status === "paused" ? (lang==="zh"?"已暂停使用":"Paused") : status === "running" ? (lang==="zh"?"正在执行":"Running") : deviceAvailability(device,lang)}
                      </span>}
                    </span>
                  </button>
                  {!connection && menu}
                </div>}
              </ManagedNodeActions>;
            })}
            {!nodes.length && <EmptyDevices lang={lang} loading={state.loading} offline={state.offline} sidebar={!mergedHeader}/>}
            {!connection && api.hosts && <HostExtension extensions={hostExtensions(api.hosts)} slot="node.list.banner" lang={lang}/>}
          </Suspense>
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
