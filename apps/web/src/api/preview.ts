import { previewDeviceTools } from "./deviceTools";
import { previewSearch } from "./previewSearch";
import { nodeDisplayName, nodeNameForId, aliasValidationError } from "./nodeNames";
import { RemoteRequestError } from "./remote";
import { memberDisplayName } from "./memberNames";
import { hasPendingCard, needsAttention } from "./attention";
import { isUploadComputer, previewUploadName } from "./deviceFiles";
import { publicWorkspace } from "./publicWorkspace";
import { needsCloudSetup } from "./cloudAgents";
import { createPreviewCloud, previewCloudScenario, type PreviewCloudScenario } from "./previewCloud";
import { type Action, type Bot, type ProjectTask, type ProjectActivity, type Collaboration, type Attachment, type AttachmentContext, type SkiffApi, type Session, type Skill, type RecommendedSkill, type Workspace, type Message, type ActiveChatStream, type SendMessage, isWorkerCancellation, type Agent, type AgentKind, type QuestionCard, type RelationProposal, type ScheduledTask, type WorkerSummary, type UserProfile, maxLocalFiles, now, uid } from "./models";
import { sha256 as hashSha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import {
  clearUserAvatarCache,
  isSupportedRasterBytes,
  normalizeUserProfile,
  primeUserAvatarCache,
  readBlobBytes,
  reconcileUserAvatarCache,
  USER_AVATAR_MAX_UPLOAD_BYTES,
  validUserAvatarId,
  validUserAvatarSha256,
} from "./userAvatar";
import { quotaErrorMessage, quotaExceededCode } from "./cloudStorage";
import { adjustPreviewStorage, previewAttachmentIds, previewBlobStore, releasePreviewAttachments, type PreviewWorkspace } from "./previewAttachments";
import { attachmentErrorMessage, imageMimeTypes, maxAttachmentBytes, maxMessageAttachments, maxMessageImageBytes } from "./attachments";
import {canonicalAvatarId, ellaAvatarId, unusedAvatar} from "./avatars";
import {previewChatResources, previewAgentProbes, isReadyAgent, supportedAgents, supportedLevels} from "./agentModels";
import { previewSeed, previewRecommendedSkills, previewReferenceContent, nextPreviewRun } from "./seed";
import { canHideEmptyChat, decisionRef, emptySession, isActiveWorker, matchesDecision, matchesWorkspaceAction, sessionWorkers } from "./sessions";
import type { WorkspaceEvent } from "./notifications";
import { executionIntent, previewCreateProject, previewGroup, previewRoute, memberSummary } from "./bootstrap";
import { currentLanguage } from "../preferences";
import { migratePreviewConnectors, previewConnectors } from "./previewConnectors";
import { parsePaiCreationMessage } from "./paiCreation";
const thinkingLevels = ["", "off", "minimal", "low", "medium", "high", "xhigh", "max"];
const supportedEngine = (value: string) => supportedAgents.some(({engine}) => engine === value);
const retainDefault = (node: Workspace["nodes"][number], agents: Agent[]) =>
  node.default_worker_engine && agents.some(a => a.kind === node.default_worker_engine && a.enabled)
    ? node.default_worker_engine : null;
function upsert<T>(list: T[], value: T, id: keyof T): T[] {
  return list.some((x) => x[id] === value[id])
    ? list.map((x) => (x[id] === value[id] ? value : x))
    : [...list, value];
}

// The preview is deterministic and works offline. Infer a suitable role and
// honor an explicit name; keep the entire brief in the new Pai's self-identity.
function previewPai(state: Workspace, description: string, lang: "zh" | "en"): Bot {
  const zh=lang==="zh";
  const roles: [RegExp,string,string,string,string][] = [
    [/设计|design/i,"设计助手","Design Assistant","设计工作","design"],
    [/开发|研发|编程|developer|development|coding|programming/i,"开发助手","Development Assistant","软件开发","software development"],
    [/运维|部署|devops|\bops\b|operations|deployment/i,"运维助手","Operations Assistant","运维与部署","operations and deployment"],
    [/测试|质检|testing|quality assurance|\bqa\b/i,"测试助手","QA Assistant","测试与质量检查","testing and quality assurance"],
    [/研究|调研|research/i,"研究助手","Research Assistant","资料调研与分析","research and analysis"],
    [/写作|文案|编辑|writing|copywriting|editor/i,"写作助手","Writing Assistant","写作与内容编辑","writing and editing"],
    [/产品|product/i,"产品助手","Product Assistant","产品规划","product planning"],
    [/财务|记账|finance|accounting/i,"财务助手","Finance Assistant","财务整理","financial organization"],
    [/翻译|translation|translator/i,"翻译助手","Translation Assistant","翻译与语言沟通","translation"],
    [/项目管理|project management/i,"项目助手","Project Assistant","项目管理","project management"],
  ];
  const role=roles.find(([pattern])=>pattern.test(description));
  const explicitName=description.match(/(?:名字(?:叫|为|是)?|名叫|命名为|取名(?:为)?|名称[：:]|\bnamed\b|\bcalled\b|\bname\s*:)[\s：:]*[「“"']([^」”"'\n]{1,30})[」”"']/i)?.[1]??
    description.match(/(?:名字(?:叫|为|是)?|名叫|命名为|取名(?:为)?|名称[：:])[\s：:]*([\p{L}\p{N}_-]{1,20}?)(?=，|。|、|,|;|；|\s|的派派|$)/u)?.[1]??
    description.match(/(?:\bnamed\b|\bcalled\b|\bname\s*:)\s*([\p{L}\p{N}_-]{1,24})/iu)?.[1];
  const base=explicitName||(role?(zh?role[1]:role[2]):zh?"协作助手":"Collaboration Assistant");
  let name=base;
  for(let number=2;state.bots.some(b=>b.name===name);number++)name=base+" "+number;
  const focus=role?(zh?role[3]:role[4]):zh?"你交代的工作":"the work you delegate";
  const styles:[RegExp,string,string][]=[
    [/简洁|简明|简短|concise|succinct/i,"简洁","concisely"],
    [/耐心|patient/i,"耐心","patiently"],
    [/严谨|细致|thorough|meticulous/i,"严谨","thoroughly"],
    [/亲切|友好|friendly/i,"友好","with warmth"],
  ];
  const style=styles.find(([pattern])=>pattern.test(description));
  const summary=zh?`我是${name}，专注于${focus}。${style?`我会保持${style[1]}的协作风格，`:"我会按你的要求协作，"}及时反馈进展。`:
    `I’m ${name}. I help with ${focus} and ${style?`work ${style[2]}.`:"keep you informed."}`;
  const soul=zh?`# 自我认知\n\n${summary}\n\n## 职责与协作风格\n\n${description}`:
    `# Self-identity\n\n${summary}\n\n## Responsibilities and collaboration style\n\n${description}`;
  return {bot_id:uid("bot"),kind:"project",project_id:null,role_kind:"member",name,summary,soul,memory:"# Memory",
    avatar:unusedAvatar(state.bots.map(b=>b.avatar)),color:"teal",model:"",thinking:"",default_agent_id:"",skill_ids:[]};
}
const taskCode = (n:number) => "T-"+String(n).padStart(3,"0");

// Old local fixtures may store the same task in both project and workspace arrays.
function restoreTaskCodes(state:PreviewWorkspace) {
  const tasks=[...(state.tasks||[]),...state.projects.flatMap(p=>p.tasks||[]),...(state.closed_project_tasks||[])];
  const codes=new Map<string,string>();
  let next=state.task_code_next??1;
  for(const row of [...tasks,...state.items]){
    if(!row.code)continue;
    codes.set("id" in row?row.id:row.item_id,row.code);
    next=Math.max(next,Number(row.code.slice(2))+1);
  }
  for(const row of [...tasks,...state.items]){
    const id="id" in row?row.id:row.item_id;
    row.code=codes.get(id)??taskCode(next++);
    codes.set(id,row.code);
  }
  state.task_code_next=next;
}

/** A fresh Preview shares the production task and confirmation contracts. */
export function previewStage2(lang:"zh"|"en"):PreviewWorkspace {
  const s=previewSeed(lang),zh=lang==="zh",t=(cn:string,en:string)=>zh?cn:en;
  const at="2026-12-06T08:30:00Z", session_id="session-workspace-stage2",bot_id="bot-orange";
  const node=s.nodes.find(n=>n.node_id==="node-mac")!;
  node.alias=t("研发 Mac","Dev Mac");
  const task=(number:number,id:string,project_id:string,title:string,summary:string,status:ProjectTask["status"],activities:ProjectActivity[]=[]):ProjectTask=>({
    id,code:taskCode(number),project_id,project_code:s.projects.find(p=>p.project_id===project_id)?.code,project_name:s.projects.find(p=>p.project_id===project_id)?.name,bot_id,bot_name:t("开发派派","Dev Pai"),session_id,session_title:t("发布与配置","Release & configuration"),
    title,summary,description:"",status,activities:activities.map(a=>({...a,task_id:id,activity_id:a.id})),created_at:at,updated_at:at,closed_at:status==="done"?at:null
  });
  const activity=(id:string,activity_type:ProjectActivity["activity_type"],summary:string,status:string,fields:Partial<ProjectActivity>={}):ProjectActivity=>
    ({id,activity_type,summary,status,bot_id,session_id,updated_at:at,...fields});
  const run=activity("worker-stage2","device_run",t("检查导航和响应式布局","Review navigation and responsive layouts"),"running",{node_id:node.node_id,node_name:node.name,node_alias:node.alias});
  const webTasks=[
    task(1,"task-preview-release","project-web",t("发布前界面验收","Release UI review"),t("已完成主要页面检查，正在验证深浅主题。","Main screens reviewed; checking both themes."),"doing",[
      run,activity("activity-review","collaboration",t("正在复核交付范围","Reviewing release scope"),"running",{target_bot_id:"bot-web-manager",target_bot_name:t("项目经理","Project lead")})]),
    task(2,"task-preview-config","project-web",t("更新共享文档技能","Update shared writing skill"),t("等待主人确认技能变更。","Waiting for approval of skill changes."),"needs-you",[
      activity("workspace-stage2-update","needs_you","","needs-you")]),
    task(3,"task-preview-docs","project-web",t("整理上线清单","Prepare rollout checklist"),t("汇总界面验收结果。","Collect UI review results."),"todo"),
    task(6,"task-preview-plan","project-web",t("安排发布演练","Plan release test"),"","planned")
  ];
  const serverTasks=[task(4,"task-preview-api","project-server",t("核对任务接口","Review task endpoints"),t("等待接口验收资料。","Waiting for API acceptance notes."),"blocked"),
    task(7,"task-preview-notes","project-server",t("准备变更说明","Draft change notes"),"","planned")];
  const summaryActivity=activity("activity-unlinked","collaboration",t("准备发布摘要","Preparing release summary"),"queued",{task_id:"task-preview-api",activity_id:"activity-unlinked",target_bot_id:"bot-server",target_bot_name:t("项目经理","Project lead")});
  serverTasks[0].activities.push(summaryActivity);
  const card=(id:string,action:"update_skill"|"delete_skill",target_id:string,name:string,members:string[]):Message=>({
    message_id:id,role:"assistant",content:"",created_at:at,question_card:{kind:"workspace-action",activity_id:id,task_id:action==="update_skill"?"task-preview-config":"task-preview-cleanup",workspace_action:{proposal_id:id,action,target_id,affected_members:members},
      title:t("确认工作台配置","Confirm workspace configuration"),description:`「${name}」`}});
  const skill=s.skills.find(v=>v.skill_id==="skill-docs")!;
  const review=s.skills.find(v=>v.skill_id==="skill-review")!;
  skill.name=t("技术文档","Technical writing");review.name=t("代码审查","Code review");
  const members=[t("研究员","Researcher"),t("项目经理","Project lead")];
  s.bots=s.bots.map(b=>b.bot_id==="bot-web-manager"?{...b,name:t("项目经理","Project lead"),skill_ids:[...b.skill_ids,skill.skill_id]}:
    b.bot_id==="bot-server"?{...b,name:t("项目经理","Project lead")}:b);
  const session:Session={...emptySession(session_id,bot_id,t("发布与配置","Release & configuration")),needs_you:true,updated_at:at,last_message_at:at,worker_ids:[run.id],
    messages:[{message_id:"workspace-stage2-request",role:"user",content:t("更新发布检查技能。","Update the release checklist skill."),created_at:at},
      card("workspace-stage2-update","update_skill",skill.skill_id,skill.name,members)]};
  const cancelSession:Session={...emptySession("session-workspace-stage2-cancel",bot_id,t("技能清理","Skill cleanup")),needs_you:true,updated_at:at,last_message_at:at,
    messages:[{message_id:"workspace-stage2-cancel-request",role:"user",content:t("移除不再使用的审查技能。","Remove the unused review skill."),created_at:at},card("workspace-stage2-delete","delete_skill",review.skill_id,review.name,[])]};
  serverTasks.push({...task(8,"task-preview-cleanup","project-server",cancelSession.title,"","needs-you",[
    activity("workspace-stage2-delete","needs_you","","needs-you",{session_id:cancelSession.session_id})]),session_id:cancelSession.session_id,session_title:cancelSession.title});
  const collaborations:Collaboration[]=[
    {task_id:"task-preview-release",activity_id:"activity-review",id:"activity-review",kind:"ask",from_bot_id:bot_id,to_bot_id:"bot-web-manager",origin_session_id:session_id,target_session_id:"session-stage2-review",title:t("复核交付范围","Review release scope"),status:"running",progress_note:webTasks[0].activities[1].summary},
    {task_id:"task-preview-api",activity_id:"activity-unlinked",id:"activity-unlinked",kind:"delegate",from_bot_id:bot_id,to_bot_id:"bot-server",origin_session_id:session_id,target_session_id:"session-stage2-summary",title:summaryActivity.summary,status:"queued"}
  ];
  const collaborationSessions=collaborations.map(c=>({...emptySession(c.target_session_id,c.to_bot_id,c.title),collaboration_id:c.id,source_bot_id:bot_id,updated_at:at,last_message_at:at,last_message_preview:c.title}));
  const ownerWorker={worker_id:run.id,node_id:node.node_id,bot_id,title:webTasks[0].title,agent_id:"agent-mac-codex",status:"running" as const,progress:0,progress_known:false,detail:run.summary};
  const layoutWorker=activity("worker-web","device_run",t("梳理前端工作台结构","Review the workspace layout"),"running",{task_id:"task-preview-docs",activity_id:"worker-web",session_id:"session-launch",node_id:"node-cloud",node_name:t("派派引擎","Pai Engine")});
  webTasks[2].activities.push(layoutWorker);
  return {...s,task_code_next:11,workers:[...s.workers,ownerWorker],sessions:[...s.sessions,session,cancelSession,...collaborationSessions],collaborations,tasks:[...webTasks,...serverTasks],activities:[],
    closed_project_tasks:[task(5,"task-preview-history","project-web",t("完成任务接口接入","Connect task endpoints"),t("接口和数据契约已验证。","API and data contracts verified."),"done")],
    projects:s.projects.map(p=>({...p,archived_task_count:p.project_id==="project-web"?1:0,bot_ids:p.project_id==="project-server"?[...p.bot_ids,bot_id]:p.bot_ids,tasks:p.project_id==="project-web"?webTasks:p.project_id==="project-server"?serverTasks:[],
      activities:[],
      active_tasks:p.project_id==="project-web"?[...(p.active_tasks||[]),{worker_id:run.id,project_id:p.project_id,project_code:p.code!,project_name:p.name,bot_id,bot_name:webTasks[0].bot_name!,node_id:node.node_id,node_name:node.alias||node.name,session_id,session_title:session.title,title:webTasks[0].title,description:run.summary,status:"running",created_at:at,updated_at:at,started_at:at}]:p.active_tasks,
      node_relations:p.project_id==="project-web"?[{project_id:p.project_id,node_id:node.node_id,node_name:node.alias||node.name,relation_description:t("界面开发与发布前视觉验收","UI development and pre-release visual review")}]:[]}))
  };
}
export function reduceWorkspace(s: Workspace, a: Action, lang: "zh" | "en" = "zh"): Workspace {
  const openTasks=s.tasks??s.projects.flatMap(p=>p.tasks||[]);
  if ((a.type==="session.delete" && openTasks.some(t=>t.session_id===a.session_id)) ||
      (a.type==="bot.delete" && openTasks.some(t=>t.bot_id===a.bot_id)) ||
      (a.type==="project.delete" && openTasks.some(t=>t.project_id===a.project_id)))
    throw new RemoteRequestError("请先完成或取消仍在推进的项目任务",409);
  switch (a.type) {
    case "session.stop":
    case "session.queue.cancel":
    case "session.queue.interrupt":
      // These actions also own simulated stream and attachment state; they
      // must go through the PreviewApi rather than the pure reducer.
      throw Error("Queue operation requires the preview endpoint");
    case "schedule.toggle":
    case "schedule.run": {
      const task = s.schedules.find(t => t.id === a.schedule_id);
      if (!task) throw Error("Scheduled task not found");
      const enabling = a.type === "schedule.toggle" ? a.enabled && !task.enabled : !task.enabled && task.schedule_kind !== "once" && task.consecutive_failures >= 3;
      if ((a.type === "schedule.run" || enabling) && task.running_at) throw Error("SCHEDULE_ALREADY_RUNNING");
      if (enabling && s.schedules.filter(t => t.enabled && t.status === "active").length >= s.schedule_limits.max_active)
        throw Error("SCHEDULE_LIMIT_REACHED");
      if (a.type === "schedule.toggle" && a.enabled && task.status === "completed") throw Error("Completed schedule cannot be enabled");
      const updated_at = now();
      const next = a.type === "schedule.toggle"
        ? {...task, enabled: a.enabled, status: a.enabled ? "active" as const : "paused" as const,
          next_run_at: a.enabled ? nextPreviewRun(task) : null,
          last_error: enabling ? "" : task.last_error, consecutive_failures: enabling ? 0 : task.consecutive_failures, updated_at}
        : {...task, enabled: enabling || task.enabled, status: enabling ? "active" as const : task.status,
          running_at: updated_at, last_run_at: updated_at, last_run_status: "running" as const, updated_at};
      return {...s, schedules: upsert(s.schedules, next, "id")};
    }
    case "schedule.delete":
      return {...s, schedules: s.schedules.filter(t => t.id !== a.schedule_id)};
    case "bot.create": {
      const text=a.description.trim();if(!text)throw Error(lang==="zh"?"请描述派派":"Describe the Pai");
      const bot=previewPai(s,text,lang);
      return {...s,created_id:bot.bot_id,bots:[...s.bots,bot]};
    }
    case "bot.profile":
      return reduceWorkspace(s,{type:"bot.save",bot:{...s.bots.find(b=>b.bot_id===a.bot_id)!,...a.patch}},lang);
    case "bot.save": {
      if (canonicalAvatarId(a.bot.avatar, a.bot.kind==="secretary") === ellaAvatarId && s.bots.find(b=>b.bot_id===a.bot.bot_id)?.kind !== "secretary") throw Error(lang==="zh"?"这是艾拉专属头像":"This avatar is exclusive to Ella");
      const bot={...a.bot,avatar:canonicalAvatarId(a.bot.avatar,a.bot.kind==="secretary"),connectors:s.bots.find(b=>b.bot_id===a.bot.bot_id)?.connectors,project_id:null,group_id:null,is_protected:a.bot.kind==="secretary"};
      return {...s,bots:upsert(s.bots,bot,"bot_id"),schedules:s.schedules.map(t=>({
        ...t,creator_bot_name:t.creator_bot_id===bot.bot_id?bot.name:t.creator_bot_name,
        executor_bot_name:t.executor_bot_id===bot.bot_id?bot.name:t.executor_bot_name,
      }))};
    }
    case "bot.delete": {
      const bot=s.bots.find(b=>b.bot_id===a.bot_id);if(!bot)throw Error(lang==="zh"?"派派不存在":"Pai not found");if(bot.kind==="secretary")throw Error(lang==="zh"?`${memberDisplayName(bot,lang)}不可删除`:`${memberDisplayName(bot,lang)} cannot be deleted`);
      if(s.workers.some(w=>w.bot_id===a.bot_id&&(w.status==="running"||w.status==="queued"||w.status==="waiting_user")))throw Error("ACTIVE_WORKERS_EXIST: 仍有任务正在执行，请等待完成或停止后再删除");
      return {...releasePreviewAttachments(s,{bot_id:a.bot_id}),bots:s.bots.filter(b=>b.bot_id!==a.bot_id),sessions:s.sessions.filter(x=>x.bot_id!==a.bot_id),workers:s.workers.filter(x=>x.bot_id!==a.bot_id),projects:s.projects.map(p=>({...p,bot_ids:p.bot_ids.filter(id=>id!==a.bot_id)})),groups:s.groups.map(g=>({...g,direct_bot_ids:g.direct_bot_ids?.filter(id=>id!==a.bot_id)})),schedules:s.schedules.filter(t=>t.executor_bot_id!==a.bot_id).map(t=>t.creator_bot_id===a.bot_id?{...t,creator_bot_id:null}:t)};
    }
    case "project.create":return previewCreateProject(s,a.data);
    case "group.create":return previewGroup(s,a.data);
    case "session.create": return s; // Reserved by the API, not the durable reducer.
    case "session.close": {
      const session = s.sessions.find(row => row.session_id === a.session_id);
      if (!session) throw Error("Chat unavailable");
      return session.closed_at ? s : {...s, sessions: s.sessions.map(row => row === session ? {...row, closed_at:now()} : row)};
    }
    case "session.read":
      return {
        ...s,
        sessions: s.sessions.map((x) =>
          x.session_id === a.session_id
            ? {
                ...x,
                unread_count: 0,
                has_unread: false,
                last_read_at: now(),
                updated_at: now(),
              }
            : x,
        ),
      };
    case "session.state":
      return {
        ...s,
        sessions: s.sessions.map((x) =>
          x.session_id === a.session_id
            ? {
                ...x,
                ...a.patch,
                ...(a.patch.status === "idle" ? {active_turn_id: null} : {}),
                ...(a.patch.needs_you === false ? {needs_you: needsAttention(x.messages, s.items)} : {}),
                updated_at: now(),
                unread_count:
                  a.patch.has_unread === undefined
                    ? x.unread_count
                    : a.patch.has_unread
                      ? Math.max(1, x.unread_count)
                      : 0,
                last_read_at:
                  a.patch.has_unread === false ? now() : x.last_read_at,
              }
            : x,
        ),
      };
    case "session.delete": {
      const waiting = new Set(s.sessions.find(x=>x.session_id===a.session_id)?.messages
        .filter(m=>!m.card_status && m.question_card?.kind==="worker-decision")
        .map(m=>m.question_card!.worker_decision?.worker_id));
      return {
        ...releasePreviewAttachments(s,{session_id:a.session_id}),
        sessions: s.sessions.filter((x) => x.session_id !== a.session_id),
        workers: s.workers.map(w=>waiting.has(w.worker_id)&&w.status==="waiting_user"?{...w,status:"canceled"}:w),
        schedules: s.schedules.map(t=>t.session_id===a.session_id?{...t,session_id:null}:t),
      };
    }
    case "item.update": {
      const id = a.item.item_id;
      if (a.item.status !== "cancelled" && !s.sessions.some(chat => chat.messages.some(m =>
        !m.card_status && m.message_id === a.activity_id && m.item_ids?.includes(id)))) {
        throw new RemoteRequestError("Invalid decision reference", 409);
      }
      const items = upsert(s.items, a.item, "item_id");
      const sessions = s.sessions.map(session =>
        session.messages.some(m => m.item_ids?.includes(a.item.item_id))
          ? {...session, needs_you: needsAttention(session.messages, items)}
          : session);
      return {...s, items, sessions};
    }
    case "approval.answer": {
      const chat=s.sessions.find(x=>x.session_id===a.session_id);
      const card=chat?.messages.find(m=>matchesDecision(m,a)&&m.question_card?.kind==="agent-approval"&&m.question_card.approval_id===a.approval_id&&m.question_card.task_id===a.task_id);
      if(!chat||!card||!(Date.parse(card.question_card?.expires_at??"")>Date.now()))throw new RemoteRequestError("Approval expired",409);
      const status=a.decision==="allow"?"allowed" as const:"denied" as const;
      const messages=chat.messages.map(m=>m===card?{...m,card_status:status}:m);
      const update=(task:ProjectTask)=>task.id===a.task_id?{...task,activities:task.activities.map(act=>act.id===a.activity_id?{...act,status}:act)}:task;
      return {...s,tasks:s.tasks?.map(update),projects:s.projects.map(p=>({...p,tasks:p.tasks?.map(update)})),sessions:s.sessions.map(x=>x===chat?{...chat,messages,needs_you:needsAttention(messages,s.items)}:x)};
    }
    case "workspace.action.answer": {
      const session=s.sessions.find(x=>x.session_id===a.session_id);
      const message=session?.messages.find(m=>matchesWorkspaceAction(m,a));
      const proposal=message?.question_card?.workspace_action;
      if(!session||!proposal)throw new RemoteRequestError("No pending workspace action",409);
      let next=s;
      if(a.choice==="confirm"){
        if(proposal.action==="disable_device_agent"){
          const node=s.nodes.find(n=>n.agents.some(agent=>(agent.record_id||agent.agent_id)===proposal.target_id));
          const agent=node?.agents.find(agent=>(agent.record_id||agent.agent_id)===proposal.target_id);
          if(node&&agent&&s.workers.some(w=>w.agent_id===agent.agent_id&&isActiveWorker(w.status)))throw new RemoteRequestError("ACTIVE_WORKERS_EXIST",409);
          if(!node||!agent)throw new RemoteRequestError("Configuration changed",409,undefined,undefined,"expired");
          next={...s,nodes:s.nodes.map(n=>n===node?{...n,agents:n.agents.map(v=>v===agent?{...v,enabled:false,ready:false}:v)}:n)};
        }else if(!s.skills.some(v=>v.skill_id===proposal.target_id)){
          throw new RemoteRequestError("Configuration changed",409,undefined,undefined,"expired");
        }else if(proposal.action==="delete_skill"){
          next={...s,skills:s.skills.filter(v=>v.skill_id!==proposal.target_id),bots:s.bots.map(b=>({...b,skill_ids:b.skill_ids.filter(id=>id!==proposal.target_id)}))};
        }else{
          next={...s,skills:s.skills.map(v=>v.skill_id===proposal.target_id?{...v,description:lang==="zh"?"补充交付前检查步骤。":"Include pre-release checks.",version:String(Number(v.version)||1)+"-updated"}:v)};
        }
      }
      const messages=session.messages.map(m=>m===message?{...m,card_status:a.choice==="confirm"?"confirmed" as const:"canceled" as const}:m);
      return {...next,sessions:next.sessions.map(x=>x===session?{...session,messages,needs_you:needsAttention(messages,s.items),updated_at:now()}:x)};
    }
    case "project.node.relation": {
      const project=s.projects.find(p=>p.project_id===a.project_id),node=s.nodes.find(n=>n.node_id===a.node_id&&!n.ephemeral&&n.owned!==false);
      if(!project||!node)throw new RemoteRequestError("Project or device not found",404);
      if([...a.relation_description.trim()].length>200||/[\p{Cc}\p{Zl}\p{Zp}]/u.test(a.relation_description))throw new RemoteRequestError("Invalid device purpose",400);
      const relation={project_id:project.project_id,node_id:node.node_id,node_name:nodeDisplayName(node,lang),relation_description:a.relation_description.trim()};
      return {...s,projects:s.projects.map(p=>p===project?{...p,node_relations:upsert(p.node_relations||[],relation,"node_id")}:p)};
    }
    case "task.create": {
      const project=s.projects.find(p=>p.project_id===a.project_id);
      if(a.project_id&&!project)throw new RemoteRequestError("Project not found",404);
      const title=a.title.trim(),description=a.description.trim(),at=now();
      if(!title||[...title].length>120||[...description].length>8000)throw new RemoteRequestError("Invalid task",400);
      const n=s.task_code_next??1;
      const task:ProjectTask={id:uid("task"),code:taskCode(n),title,description,summary:"",project_id:a.project_id,
        project_code:project?.code,project_name:project?.name,status:a.status??"planned",created_at:at,updated_at:at,closed_at:null,activities:[]};
      return {...s,task_code_next:n+1,tasks:[task,...openTasks],projects:s.projects.map(p=>p!==project?p:{...p,
        tasks:[task,...(p.tasks??openTasks.filter(t=>t.project_id===a.project_id))]})};
    }
    case "task.start":
    case "task.reopen": {
      const history=(s as PreviewWorkspace).closed_project_tasks||[];
      const task=s.projects.flatMap(p=>p.tasks||[]).find(t=>t.id===a.task_id)||s.tasks?.find(t=>t.id===a.task_id)||history.find(t=>t.id===a.task_id);
      if(!task||task.project_id&&!s.projects.some(p=>p.project_id===task.project_id))throw new RemoteRequestError("Task not found",404);
      if(a.type==="task.start"&&task.status!=="planned"&&task.status!=="doing")throw new RemoteRequestError("Task is not planned",409);
      const summary=a.type==="task.reopen"&&a.summary!==undefined?a.summary.trim():task.summary;
      if([...summary].length>4000)throw new RemoteRequestError("Invalid task summary",400);
      const updated:ProjectTask=task.status==="doing"&&task.summary===summary?task:{...task,summary,status:"doing",closed_at:null,updated_at:now()};
      const insert=(rows:ProjectTask[])=>[updated,...rows.filter(t=>t.id!==task.id)].sort((a,b)=>Date.parse(b.updated_at)-Date.parse(a.updated_at));
      const next:PreviewWorkspace={...s,
        tasks:insert(s.tasks??s.projects.flatMap(p=>p.tasks||[])),
        projects:s.projects.map(p=>p.project_id===task.project_id?{...p,tasks:insert(p.tasks??s.tasks?.filter(t=>t.project_id===p.project_id)??[])}:p),
        closed_project_tasks:history.filter(t=>t.id!==task.id),
        has_active_workers:task.activities.some(act=>act.activity_type==="device_run"&&["running","queued","waiting_user"].includes(act.status))};
      return next;
    }
    case "task.complete":
    case "task.cancel":
    case "task.edit": {
      const task=s.projects.flatMap(p=>p.tasks||[]).find(t=>t.id===a.task_id)||s.tasks?.find(t=>t.id===a.task_id);
      if(!task)throw new RemoteRequestError("Task not found",404);
      if(["done","canceled"].includes(task.status))throw new RemoteRequestError("Task already closed",409);
      const updated:ProjectTask={...task,updated_at:now(),...(a.type==="task.edit"?a.patch:{status:a.type==="task.complete"?"done":"canceled",closed_at:now()})};
      if(a.type==="task.edit"&&"project_id" in a.patch){
        const project=s.projects.find(p=>p.project_id===updated.project_id);
        updated.project_name=project?.name;updated.project_code=project?.code;
        return {...s,tasks:s.tasks?.map(t=>t.id===updated.id?updated:t),projects:s.projects.map(p=>({...p,tasks:[...(p===project?[updated]:[]),...(p.tasks??[]).filter(t=>t.id!==updated.id)]}))};
      }
      const closed=a.type!=="task.edit";
      const has_active_workers=closed&&task.activities.some(act=>act.activity_type==="device_run"&&["running","queued","waiting_user"].includes(act.status));
      const history=(s as PreviewWorkspace).closed_project_tasks||[];
      const replace=(rows:ProjectTask[]|undefined)=>rows?.flatMap(t=>t.id===task.id?(closed?[]:[updated]):[t]);
      const next:PreviewWorkspace={...s,tasks:replace(s.tasks),projects:s.projects.map(p=>({...p,tasks:replace(p.tasks)})),
        closed_project_tasks:closed?[updated,...history]:history,has_active_workers};
      return next;
    }
    case "project.save":
      return {...s,projects:upsert(s.projects,{...a.project,node_ids:[]},"project_id"),groups:s.groups.map(g=>({...g,project_ids:a.project.group_id===g.group_id?[...new Set([...g.project_ids,a.project.project_id])]:g.project_ids.filter(id=>id!==a.project.project_id)}))};
    case "project.delete":
      return {...s,projects:s.projects.filter(p=>p.project_id!==a.project_id),groups:s.groups.map(g=>({...g,project_ids:g.project_ids.filter(id=>id!==a.project_id)}))};
    case "group.bootstrap":return previewGroup(s,a.data);
    case "project.relation.answer": {
      const session=s.sessions.find(x=>x.session_id===a.session_id);
      const pending = session?.messages.find(m => matchesDecision(m,a) && m.question_card?.kind === "project-relation" && m.question_card.relation?.proposal_id === a.proposal_id);
      const proposal = pending?.question_card?.relation;
      if(!session?.needs_you||!proposal||proposal.proposal_id!==a.proposal_id)throw Error("项目关系确认已失效");
      if(!relationCard(proposal).fields![0].options.some(o=>o.id===a.choice))throw Error("无效选择");
      let next=s,code=proposal.code||"",text="已取消项目关系调整。";
      if(a.choice==="create_and_link") {next=previewCreateProject(s,{name:proposal.name||proposal.existing_name||"新项目",description:proposal.description||"",context_note:proposal.context_note||"",member_relations:[{bot_id:session.bot_id,relation_description:proposal.relation_description}]});code=next.projects.at(-1)?.code||"";text=`已创建并关联 [${code}]。`;}
      else if(a.choice!=="skip") {
        const p=s.projects.find(p=>p.code===code),g=s.groups.find(g=>g.code===code),unlink=a.choice==="unlink";
        if(!p&&!g)throw Error("项目不存在");
        const patch=<T extends {members?:import("./models").MemberRelation[]}>(entity:T,ids:string[])=>({...entity,members:[...(entity.members||[]).filter(m=>m.bot_id!==session.bot_id),...(!unlink?[{bot_id:session.bot_id,relation_description:proposal.relation_description,direct:true}]:[])],ids:unlink?ids.filter(id=>id!==session.bot_id):[...new Set([...ids,session.bot_id])]});
        if(p){const {ids,...fields}=patch(p,p.bot_ids);next={...s,projects:s.projects.map(x=>x===p?{...fields,bot_ids:ids}:x)};}
        else if(g){const {ids,...fields}=patch(g,g.direct_bot_ids||[]);next={...s,groups:s.groups.map(x=>x===g?{...fields,direct_bot_ids:ids}:x)};}
        text=`${unlink?"已解除关联":"已关联"} [${code}]。`;
      }
      const ts=now();return {...next,sessions:next.sessions.map(x=>x.session_id===session.session_id?{...x,needs_you:needsAttention(x.messages.filter(m => m !== pending), s.items),has_unread:true,unread_count:x.unread_count+1,updated_at:ts,last_message_at:ts,last_message_preview:text,messages:[...x.messages.map(m=>m===pending?{...m,card_status:a.choice==="skip"?"canceled" as const:"confirmed" as const}:m),{message_id:uid("msg"),role:"assistant",content:text,created_at:ts}]}:x)};
    }
    case "worker.decision": {
      const session = s.sessions.find(x => x.session_id === a.session_id);
      const message = session?.messages.find(m => matchesDecision(m,a) && m.question_card?.kind === "worker-decision" &&
        m.question_card.worker_decision?.worker_id === a.worker_id &&
        m.question_card.worker_decision.question_id === a.question_id);
      const card = message?.question_card?.kind === "worker-decision" ? message.question_card.worker_decision : undefined;
      if (!session || !card) throw Error("No pending task question");
      const option = card.options.find(o => o.id === a.option_id);
      const custom = card.kind==="decision" && !a.option_id && a.custom_input?.trim();
      if ((!option && !custom && a.option_id !== "cancel") || (a.custom_input && !card.allow_custom_input)) throw Error("Invalid task decision");
      const canceled = a.option_id === "cancel" || (option !== undefined && isWorkerCancellation(option));
      const content = canceled
        ? (lang === "zh" ? "任务已取消（本地预览）。" : "Task canceled (preview).")
        : (lang === "zh" ? "已收到你的确认，任务已恢复并模拟完成。" : "Decision received. The task resumed and completed (preview).") +
          (card.allow_custom_input && a.custom_input?.trim()
            ? "\n\n" + (lang === "zh" ? "补充说明：" : "Note: ") + a.custom_input.trim() : "");
      const ts = now();
      const messages = session.messages.map(m => m === message ? {...m,
        question_card: {...m.question_card!, worker_decision:{...card,answer:{option_label:option?.label??"",custom_input:a.custom_input??""}}},
        card_status: canceled ? "canceled" as const : "confirmed" as const} : m);
      const needs_you = needsAttention(messages, s.items);
      return {...s, workers: s.workers.map(w => w.worker_id === a.worker_id ? {...w, status: canceled ? "canceled" : "completed",
        progress: canceled ? w.progress : 100, progress_known: !canceled, detail: content} : w),
        sessions: s.sessions.map(x => x === session ? {...x, needs_you, status: "idle", updated_at: ts,
          last_message_at: ts, last_message_preview: content, has_unread: true, unread_count: x.unread_count + 1,
          messages: [...messages, {message_id: uid("msg"), role: "assistant", content, created_at: ts}]} : x)};
    }
    case "group.answer": {
      const session=s.sessions.find(x=>x.session_id===a.session_id);
      const pending = session?.messages.find(m => matchesDecision(m,a) && m.question_card?.kind === "group-bootstrap");
      if(!session?.needs_you||!pending)throw Error("没有待确认项目组");
      if(a.confirm===false)return cancelCard(s,session.session_id,pending.message_id,"已取消创建项目组。");
      return previewGroup(s,a.data,session,pending.message_id);
    }
    case "group.update": {
      const previous=s.groups.find(g=>g.group_id===a.group.group_id);
      const changed = !previous || previous.name!==a.group.name || previous.description!==a.group.description || (previous.context_note??"")!==(a.group.context_note??"");
      return {...s,groups:upsert(s.groups,{...a.group,updated_at:changed?now():previous.updated_at},"group_id")};
    }
    case "group.delete": {
      const group=s.groups.find(g=>g.group_id===a.group_id);
      if(!group)throw Error("项目组不存在");
      return {...s,groups:s.groups.filter(g=>g.group_id!==a.group_id),projects:s.projects.map(p=>p.group_id===a.group_id?{...p,group_id:null}:p)};
    }
    case "execution.confirm": {
      const session=s.sessions.find(x=>x.session_id===a.session_id),bot=s.bots.find(b=>b.bot_id===session?.bot_id);
      const pending = session?.messages.find(m => matchesDecision(m,a) && m.execution_route);
      const route = pending?.execution_route;
      if(!session||!bot||!session.needs_you||!route)throw Error("无待确认任务");
      if(a.confirm===false)return cancelCard(s,session.session_id,pending!.message_id,"已取消提交任务。");
      const node=a.node_id||route.node_id;
      const ready=previewRoute(s,bot,node);
      if(ready.status!=="ready"){
        const replacement = uid("msg");
        const timestamp=now();
        return {...s,sessions:s.sessions.map(x=>x.session_id===session.session_id?{...x,needs_you:true,status:"idle",last_message_at:timestamp,updated_at:timestamp,last_message_preview:ready.message,messages:[...x.messages.map(m=>m===pending?{...m,card_status:"expired" as const}:m),{message_id:replacement,role:"assistant",content:ready.message,created_at:timestamp,execution_route:{...ready,task_id:a.task_id,activity_id:replacement}}]}:x)};
      }
      const timestamp=now(),worker_id=uid("worker");
      const title=session.messages.slice(0,session.messages.indexOf(pending!)).reverse().find(m=>m.role==="user")?.content.trim() || (lang==="zh"?"演示任务":"Demo task");
      return {...s,bots:s.bots.map(b=>b.bot_id===bot.bot_id?{...b,last_node_id:ready.node_id,last_engine:ready.engine as AgentKind,memory:b.memory.replace(/^最近(?:工作节点|设备)：.*\n?/gm,"")+"\n最近设备："+ready.node_name}:b),workers:[...s.workers,{worker_id,bot_id:bot.bot_id,title,agent_id:s.nodes.find(n=>n.node_id===ready.node_id)?.agents.find(a=>a.kind===ready.engine)?.agent_id||"",status:"completed",progress:100,detail:lang==="zh"?"模拟执行":"Simulated run",model:ready.model,thinking:ready.thinking}],sessions:s.sessions.map(x=>x.session_id===session.session_id?{...x,needs_you:needsAttention(x.messages.filter(m => m !== pending), s.items),has_unread:true,unread_count:x.unread_count+1,last_message_at:timestamp,updated_at:timestamp,last_message_preview:title.slice(0,160),messages:[...x.messages.map(m=>m===pending?{...m,card_status:"confirmed" as const}:m),{message_id:uid("msg"),role:"assistant",content:"",created_at:timestamp,worker_ids:[worker_id]}]}:x)};
    }
    case "skill.save": {
      // The catalog origin belongs to the installed copy, not its editable fields.
      const {recommended_skill_id: _origin, ...editable} = a.skill;
      const origin = s.skills.find(skill=>skill.skill_id===a.skill.skill_id)?.recommended_skill_id;
      const skill = origin === undefined ? editable : {...editable, recommended_skill_id:origin};
      return { ...s, skills: upsert(s.skills, skill, "skill_id") };
    }
    case "skill.delete":
      return {
        ...s,
        skills: s.skills.filter((x) => x.skill_id !== a.skill_id),
        bots: s.bots.map((b) => ({
          ...b,
          skill_ids: b.skill_ids.filter((id) => id !== a.skill_id),
        })),
      };
    case "node.save": {
      const existing=s.nodes.find(n=>n.node_id===a.node.node_id);
      return {...s,nodes:upsert(s.nodes,{...a.node,alias:existing?.alias??a.node.alias??""},"node_id")};
    }
    case "node.rename": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if (!node || node.owned===false || node.ephemeral || node.device_type==="browser")
        throw Error(lang==="zh"?"此设备不可修改名称。":"This device cannot be renamed.");
      const invalid=aliasValidationError(a.alias,lang);
      if(invalid)throw Error(invalid);
      const renamed={...node,alias:a.alias.trim()};
      return {...s,nodes:s.nodes.map(n=>n===node?renamed:n),
        projects:s.projects.map(p=>({...p,active_tasks:p.active_tasks?.map(task=>task.node_id===renamed.node_id?{...task,node_name:nodeDisplayName(renamed)}:task)}))};
    }
    case "account.upload-target":
      if(a.node_id!=="cloud"&&!s.nodes.some(n=>n.node_id===a.node_id&&isUploadComputer(n)))throw Error("Invalid upload target");
      return {...s,default_upload_node_id:a.node_id};
    case "node.delete": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(!node||node.ephemeral||node.device_type==="browser"||node.type==="cloud")throw Error("设备不可删除");
      return {...s,default_upload_node_id:s.default_upload_node_id===a.node_id?"cloud":s.default_upload_node_id,bots:s.bots.map(b=>({...b,...(b.default_node_id===a.node_id?{default_node_id:null,default_agent_id:"",default_engine:null}:{}),...(b.last_node_id===a.node_id?{last_node_id:null,last_engine:null}:{})})),nodes:s.nodes.filter(n=>n.node_id!==a.node_id),projects:s.projects.map(p=>({...p,node_ids:p.node_ids.filter(id=>id!==a.node_id)}))};
    }
    case "node.default-worker": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(!node||node.supports_agents===false || (a.engine && !node.agents.some(agent=>agent.kind===a.engine&&(node.type==="cloud"?isReadyAgent(agent):agent.enabled))))
        throw Error("请选择该设备已启用的 Agent");
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,default_worker_engine:a.engine}:n)};
    }
    case "node.agent.enable": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(!node||node.supports_agents===false)throw Error("该设备不支持 Agent");
      if(node.type==="cloud")throw Error("派派引擎智能体由平台管理");
      const existing=node.agents.find(agent=>agent.kind===a.engine);
      const agents=existing?node.agents.map(agent=>agent===existing?{...agent,enabled:a.enabled}:agent):a.enabled?[...node.agents,{agent_id:uid("agent"),kind:a.engine,enabled:true}]:node.agents;
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents,default_worker_engine:retainDefault(n,agents)}:n)};
    }
    case "node.agent.save": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(!node||node.supports_agents===false)throw Error("该设备不支持 Agent");
      const previous=node.agents.find(agent=>agent.agent_id===a.agent.agent_id);
      if (!thinkingLevels.includes(a.agent.thinking||"")) throw Error("思考强度无效");
      const preferencesOnly=node.type==="cloud";
      if (node.type==="cloud"&&!previous) throw Error("派派引擎智能体由平台管理");
      if (preferencesOnly && previous && (
        previous.name!==a.agent.name || previous.kind!==a.agent.kind || previous.command!==a.agent.command || previous.enabled!==a.agent.enabled
      )) throw Error("仅允许设置模型与思考强度");
      if(node.type==="cloud"&&previous&&a.agent.model){
        const model=node.agent_probes?.find(p=>p.engine===previous.kind)?.models?.find(m=>m.id===a.agent.model);
        if(!model)throw Error("请选择该智能体的模型");
        const levels=supportedLevels(model);
        if(a.agent.thinking&&!(levels.length?levels:["off"]).includes(a.agent.thinking))throw Error("思考强度无效");
      }
      const next=preferencesOnly&&previous?{...previous,model:a.agent.model,thinking:a.agent.thinking}:a.agent;
      const agents=upsert(node.agents,next,"agent_id");
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents,default_worker_engine:retainDefault(n,agents)}:n)};
    }
    case "node.agent.delete": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(node?.type==="cloud")throw Error("派派引擎智能体由平台管理");
      const agents=node?.agents.filter(x=>x.agent_id!==a.agent_id)||[];
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents,default_worker_engine:retainDefault(n,agents)}:n)};
    }
    case "session.retry": {
      const session=s.sessions.find(x=>x.session_id===a.session_id),message=session?.messages.find(m=>m.message_id===a.message_id&&m.status==="failed");
      if(!session||!message||session.active_turn_id)throw Error("消息不可重试");
      if(message.source?.kind==="collaboration")throw new RemoteRequestError("请通过原协作单重新发送",409);
      const ts=now(),content="本地预览：已重试原消息。";return {...s,sessions:s.sessions.map(x=>x===session?{...x,status:"idle",has_unread:true,unread_count:x.unread_count+1,updated_at:ts,last_message_at:ts,last_message_preview:content,messages:[...x.messages.filter(m=>m!==message||m.role==="user").map(m=>m===message?{...m,status:"sent",error:undefined}:m),{message_id:uid("msg"),role:"assistant",reply_to_message_id:message.reply_to_message_id??message.message_id,content,created_at:ts}]}:x)};
    }
    case "account.logout":
      return { ...s, account: null };
    case "account.login":
      return {
        ...s,
        account: previewSeed(lang).account,
        profile: s.profile ?? previewSeed().profile,
      };
  }
}
function cancelCard(s:Workspace,id:string,messageID:string,content:string):Workspace {
 const ts=now();return {...s,sessions:s.sessions.map(x=>x.session_id===id?{...x,needs_you:needsAttention(x.messages.filter(m => m.message_id !== messageID), s.items),updated_at:ts,last_message_at:ts,last_message_preview:content,messages:[...x.messages.map(m=>m.message_id===messageID?{...m,card_status:"canceled" as const}:m),{message_id:uid("msg"),role:"assistant",content,created_at:ts}]}:x)};
}
function alignProjectMemories(next:Workspace,previous:Workspace):Workspace {
  const projects=next.projects.map(p=>({...p,members:p.bot_ids.map(bot_id=>({...p.members?.find(m=>m.bot_id===bot_id),bot_id,relation_description:p.members?.find(m=>m.bot_id===bot_id)?.relation_description||""}))}));
  const groups=next.groups.map(g=>{const direct=g.direct_bot_ids||[],bot_ids=[...new Set([...direct,...projects.filter(p=>p.group_id===g.group_id).flatMap(p=>p.bot_ids)])];return {...g,bot_ids,members:bot_ids.map(bot_id=>({bot_id,direct:direct.includes(bot_id),relation_description:direct.includes(bot_id)?g.members?.find(m=>m.bot_id===bot_id)?.relation_description||"":""}))};});
  const start="<!-- skiff:project-memory:start -->",end="<!-- skiff:project-memory:end -->";
  return {...next,projects,groups,bots:next.bots.map(b=>{
    const entries=new Map<string,string>(),old=b.memory||"# Memory";
    const first=old.indexOf(start),last=old.indexOf(end,first+start.length);
    if(first>=0&&last>=0)for(const line of old.slice(first+start.length,last).split("\n")){const m=line.match(/^- \[([^\]]+)\]/);if(m)entries.set(m[1],line.includes("已删除（历史归档，不再有效）")?line:`- [${m[1]}] 已不再参与`);}
    for(const p of previous.projects)if(p.code&&p.bot_ids.includes(b.bot_id)&&!next.projects.some(n=>n.project_id===p.project_id))entries.set(p.code,`- [${p.code}] 已删除（历史归档，不再有效）`);
    for(const g of previous.groups)if(g.code&&(g.bot_ids||g.direct_bot_ids||[]).includes(b.bot_id)&&!groups.some(n=>n.group_id===g.group_id))entries.set(g.code,`- [${g.code}] 已删除（历史归档，不再有效）`);
    for(const p of projects)if(p.code&&p.bot_ids.includes(b.bot_id)){const g=groups.find(g=>g.group_id===p.group_id),relation=p.members.find(m=>m.bot_id===b.bot_id)?.relation_description;entries.set(p.code,`- [${p.code}] 名称：${JSON.stringify(p.name)}；描述：${JSON.stringify(p.description)}；${relation?`我的关系：${relation}；`:""}${g?`所属项目组：[${g.code}] ${g.name}`:"当前独立项目"}`);}
    for(const g of groups)if(g.code&&g.bot_ids.includes(b.bot_id))entries.set(g.code,`- [${g.code}] 名称：${JSON.stringify(g.name)}；描述：${JSON.stringify(g.description)}；${g.members.find(m=>m.bot_id===b.bot_id)?.relation_description?`我的关系：${g.members.find(m=>m.bot_id===b.bot_id)?.relation_description}；`:""}子项目：${next.projects.filter(p=>p.group_id===g.group_id).map(p=>`[${p.code}]`).join(", ")}`);
    const block=start+"\n"+[...entries].sort(([a],[b])=>a.localeCompare(b)).map(([,line])=>line).join("\n")+"\n"+end;
    return {...b,project_relations:[...projects.filter(p=>p.code&&p.bot_ids.includes(b.bot_id)).map(p=>({entity_id:p.project_id,kind:"project" as const,project_id:p.project_id,code:p.code!,name:p.name,relation_description:p.members.find(m=>m.bot_id===b.bot_id)?.relation_description||""})),...groups.filter(g=>g.code&&g.direct_bot_ids?.includes(b.bot_id)).map(g=>({entity_id:g.group_id,kind:"project_group" as const,group_id:g.group_id,code:g.code!,name:g.name,relation_description:g.members.find(m=>m.bot_id===b.bot_id)?.relation_description||""}))],memory:entries.size?first>=0&&last>=0?old.slice(0,first)+block+old.slice(last+end.length):old+"\n"+block+"\n":old};
  })};
}
function relationCard(p:RelationProposal):QuestionCard {
 const options=p.action==="link_existing"?[{id:"link_existing",label:`关联到已有项目 [${p.code}] ${p.existing_name}`}]:[];
 options.push(p.action==="unlink"?{id:"unlink",label:"确认解除关联"}:{id:"create_and_link",label:"新建并关联"},{id:"skip",label:"暂不关联"});
 return {kind:"project-relation",title:"确认项目关系",name:p.existing_name||p.name||"",description:p.relation_description,relation:p,fields:[{id:"choice",label:"确认项目关系",mode:"single",options}]};
}
function previewProposal(state:Workspace,content:string):QuestionCard|undefined {
 if(!/负责|参与|加入|关联|退出|不再负责|开始为/.test(content))return;
 const match=[...state.projects,...state.groups].find(p=>content.toLowerCase().includes(p.name.toLowerCase())||(p.code&&content.toUpperCase().includes(p.code)));
 if(!match){const name=content.match(/(?:有个|有一个|新建|创建)([^，。；,;]{1,80}?)项目/)?.[1]?.trim();if(name&&!/退出|不再负责|解除关联/.test(content))return relationCard({proposal_id:uid("proposal"),action:"create_and_link",name,relation_description:content.split(/负责|开始为|参与/).at(-1)?.trim()||""});return;}
 const unlink=/退出|不再负责|解除关联/.test(content),relation=content.split(/负责|开始为|参与/).at(-1)?.trim()||"";
 return relationCard({proposal_id:uid("proposal"),action:unlink?"unlink":"link_existing",code:match.code,existing_name:match.name,name:match.name,relation_description:unlink?"":relation});
}
type PreviewIncomingMessage = {botId:string; connectorId:string; externalChatId:string; senderId:string; text:string};
type PreviewApi = SkiffApi & {receivePreviewIM(message: PreviewIncomingMessage): Session};

import { previewSecrets } from "./secrets";
export function createPreviewApi(
  storage: Pick<Storage, "getItem" | "setItem"> = localStorage,
  delay = 125,
  scenario: PreviewCloudScenario | undefined = previewCloudScenario(),
): PreviewApi {
  const listeners = new Set<(event?: WorkspaceEvent) => void>();
  const cloud = createPreviewCloud(scenario, () => {
    const user = load().account?.user_id;
    if (!user) return;
    const event: WorkspaceEvent = {event_id:uid("event"),type:"node.updated",user_id:user,
      resource_type:"node",resource_id:"cloud",payload:{},occurred_at:now()};
    listeners.forEach(listener => listener(event));
  });
  const key = "skiff.preview.v2" + (scenario ? `.${scenario}` : "");
  const blobs = previewBlobStore(storage, typeof localStorage !== "undefined" && storage === localStorage);
  // Empty server shells exist solely to scope an upload. They never enter
  // Preview history or storage until an attachment or message commits.
  const prepared = new Map<string,{account:string;session:Session}>();
  const validChatID = (id:string)=>/^[0-9a-f]{32}$/.test(id);
  const createShell = (id:string,bot:string):Session=>({...emptySession(id,bot),chat_engine:"codex",chat_model:"",chat_thinking:""});
  function reserved(state:Workspace,id:string) {
    const shell=prepared.get(id);
    return shell?.account===state.account?.user_id?shell?.session:undefined;
  }
  function conflict() {return new RemoteRequestError("SESSION_ID_CONFLICT: session ID is already in use",409,undefined,"SESSION_ID_CONFLICT");}

  function withDrafts(state:PreviewWorkspace):PreviewWorkspace {
    return publicWorkspace({...state,cloud_setup:cloud.setup(),sessions:state.sessions.map(s=>{
      const hasOldCard=s.messages.some(m=>m.question_card?.kind==="project-bootstrap");
      const messages=s.messages.map(m=>{
        if (m.question_card?.kind === "project-bootstrap") return {...m,question_card:undefined,card_status:"expired" as const};
        const card = m.question_card ?? m.execution_route;
        if (!card || card.task_id || card.activity_id || !hasPendingCard(m)) return m;
        const binding = {task_id:"task-"+m.message_id, activity_id:m.message_id};
        return m.question_card ? {...m,question_card:{...m.question_card,...binding}}
          : {...m,execution_route:{...m.execution_route!,...binding}};
      });
      return {...s,messages,draft_attachments:(state.attachment_drafts||[]).filter(d=>d.session_id===s.session_id).map(d=>d.attachment),needs_you:hasOldCard?needsAttention(messages,state.items):s.needs_you};
    })});
  }
  function load(): PreviewWorkspace {
    try {
      const stored = storage.getItem(key);
      if (stored) {
        const {recommended_skill_installs: legacyInstalls, ...state} = publicWorkspace(migratePreviewConnectors(JSON.parse(stored)));
        restoreTaskCodes(state);
        // Preserve the source of copies made before Skill carried the catalog ID.
        if (legacyInstalls) {
          const origins = new Map(Object.entries(legacyInstalls).map(([catalogId, skillId])=>[skillId, catalogId]));
          state.skills = state.skills.map(skill => skill.recommended_skill_id === undefined && origins.has(skill.skill_id)
            ? {...skill, recommended_skill_id: origins.get(skill.skill_id)} : skill);
        }
        const seed = previewSeed(currentLanguage());
        const schedules = state.schedules ?? seed.schedules.filter(t => state.bots.some(b => b.bot_id === t.executor_bot_id));
        const missingScheduleSessions = state.schedules === undefined ? seed.sessions.filter(s => schedules.some(t => t.session_id === s.session_id) && !state.sessions.some(old => old.session_id === s.session_id)) : [];
        return {
          ...withDrafts({...state, sessions: [...state.sessions, ...missingScheduleSessions]}),
          default_upload_node_id:state.default_upload_node_id??"cloud",
          profile: state.account
            ? (normalizeUserProfile(state.profile, state.account.user_id) ?? {
                user_id: state.account.user_id,
                avatar_url: null,
                avatar_sha256: null,
                avatar_updated_at: null,
              })
            : state.profile,
          schedules,
          schedule_limits: state.schedule_limits ?? seed.schedule_limits,
          avatar_pool:seed.avatar_pool,
          bots:state.bots.map(b=>({...b,avatar:canonicalAvatarId(b.avatar,b.kind==="secretary"),name:({"项目管理 Bot":"项目经理","项目组管理者 Bot":"项目总监","开发 Bot":"开发","产品 Bot":"产品","设计 Bot":"设计","测试 Bot":"测试","运维 Bot":"运维","增长 Bot":"增长","自定义 Bot":"自定义派派"} as Record<string,string>)[b.name]||b.name,summary:b.summary??memberSummary(b.role_type),kind:b.kind==="secretary"?"secretary":"project",project_id:null,group_id:null,is_protected:b.kind==="secretary",role_kind:"member"})),
          projects:state.projects.map((p,i)=>({...p,archived_task_count:state.closed_project_tasks?.filter(t=>t.project_id===p.project_id).length,code:p.code||"P-"+String(i+1).padStart(3,"0"),node_ids:[],created_at:p.created_at||seed.projects.find(x=>x.project_id===p.project_id)?.created_at})),
          groups:state.groups.map((g,i)=>({...g,code:g.code||"PG-"+String(i+1).padStart(3,"0"),direct_bot_ids:g.direct_bot_ids||[...(g.manager_bot_id?[g.manager_bot_id]:[])]})),
          project_code_next:state.project_code_next||state.projects.length+1,group_code_next:state.group_code_next||state.groups.length+1,
          nodes: state.nodes.map((node) => {
            const example = seed.nodes.find((n) => n.node_id === node.node_id);
            const agents = node.agents.filter(agent => supportedEngine(agent.kind));
            // Platform-managed cloud fixtures are not user-removable; add new
            // offerings to legacy Preview caches without losing preferences.
            const cloudAgents=node.type==="cloud"?example?.agents.filter(a=>!node.agents.some(old=>old.kind===a.kind))||[]:[];
            const probes=node.type==="cloud"
              ? [...(node.agent_probes||[]),...(example?.agent_probes||[]).filter(p=>!node.agent_probes?.some(old=>old.engine===p.engine))]
              : node.agent_probes || (node.supports_agents?previewAgentProbes:undefined);
            let storage = node.cloud_storage ?? example?.cloud_storage;
            if (node.type === "cloud" && !node.cloud_storage && node.storage_used_bytes !== undefined && node.storage_quota_bytes !== undefined) {
              const used = node.storage_used_bytes, quota = node.storage_quota_bytes;
              const bot = Math.min(used, storage?.bot_used_bytes || 0);
              storage = {used_bytes: used, quota_bytes: quota, bot_used_bytes: bot, worker_used_bytes: used - bot, free_bytes: Math.max(0, quota - used)};
            }
            return {
              ...example, ...node, cloud_storage: storage,
              default_worker_engine: retainDefault(node, agents),
              agent_probes: probes?.filter(probe => supportedEngine(probe.engine)),
              agents: [...agents,...cloudAgents].map(agent=>{
                const quota=example?.agents.find(a=>a.agent_id===agent.agent_id&&a.kind===agent.kind)?.quota;
                const expired=agent.quota?.windows?.some(w=>w.resets_at&&Date.parse(w.resets_at)<=Date.now());
                return quota&&(!agent.quota||expired)?{...agent,quota}:agent;
              }),
            };
          }),
        };
      }
    } catch {
      /* fresh preview */
    }
    const lang = currentLanguage();
    const seed = previewStage2(lang);
    if (scenario) {
      const at = now();
      seed.sessions.push({...emptySession("session-preview-welcome","bot-secretary",lang==="zh" ? "欢迎使用派派协作" : "Welcome to PaiCo"),
        updated_at:at,last_message_at:at,has_unread:true,unread_count:1,
        messages:[{message_id:"preview-welcome",role:"assistant",content:lang==="zh" ? "你好，我是艾拉。今天想一起做点什么？" : "Hi, I’m Ella. What would you like to work on today?",created_at:at}]});
    }
    return withDrafts(seed);
  }
  function save(s: PreviewWorkspace) {
    const projects = s.projects.map(project => ({...project, active_tasks:project.active_tasks?.flatMap(task => {
      const worker = s.workers.find(w => w.worker_id === task.worker_id);
      const status = worker?.status ?? task.status;
      if (status !== "queued" && status !== "running" && status !== "waiting_user") return [];
      return [{...task, status, project_name:project.name,
        bot_name:s.bots.find(b => b.bot_id === task.bot_id)?.name ?? task.bot_name,
        node_name:nodeNameForId(s.nodes,task.node_id,task.node_name),
        session_title:s.sessions.find(chat => chat.session_id === task.session_id)?.title ?? task.session_title}];
    })}));
    const refreshActivity=(a:ProjectActivity):ProjectActivity=>{
      const run=a.activity_type==="device_run"?s.workers.find(w=>w.worker_id===a.id):undefined;
      const collab=a.activity_type==="collaboration"?s.collaborations?.find(c=>c.id===a.id):undefined;
      return {...a,status:run?(run.status==="completed"?"succeeded":run.status):collab?.status||a.status};
    };
    const activeActivity=(a:ProjectActivity)=>["queued","running","waiting_user"].includes(a.status);
    const refreshTask=(t:ProjectTask):ProjectTask=>({...t,activities:t.activities.map(a=>{
      if(a.activity_type!=="needs_you")return refreshActivity(a);
      const message=s.sessions.find(chat=>chat.session_id===a.session_id)?.messages.find(m=>{
        const bound=decisionRef(m);
        return bound?.task_id===t.id && bound.activity_id===(a.activity_id??a.id);
      });
      return message?.card_status?{...a,status:message.card_status}:a;
    })});
    const first_chat_receipts=s.first_chat_receipts&&Object.fromEntries(Object.entries(s.first_chat_receipts).filter(([id])=>s.sessions.some(row=>row.session_id===id)));
    const next=withDrafts({...s,first_chat_receipts,projects:projects.map(p=>({...p,archived_task_count:s.closed_project_tasks?.filter(t=>t.project_id===p.project_id).length,tasks:p.tasks?.map(refreshTask),activities:p.activities?.map(refreshActivity).filter(activeActivity),
      node_relations:p.node_relations?.filter(r=>s.nodes.some(n=>n.node_id===r.node_id)).map(r=>({...r,node_name:nodeNameForId(s.nodes,r.node_id,r.node_name)}))})),
      tasks:s.tasks?.filter(t=>!t.project_id||projects.some(p=>p.project_id===t.project_id)).map(refreshTask),activities:s.activities?.filter(a=>projects.some(p=>p.project_id===a.project_id)).map(refreshActivity).filter(activeActivity),
      closed_project_tasks:s.closed_project_tasks?.filter(t=>!t.project_id||projects.some(p=>p.project_id===t.project_id)).map(refreshTask)});
    const {cloud_setup: _cloudSetup, ...persisted} = next;
    storage.setItem(key, JSON.stringify(persisted));
    return next;
  }
  function resetCardState(nodeId:string,agentId:string) {
    const state=load(), node=state.nodes.find(n=>n.node_id===nodeId);
    const agent=node?.agents.find(a=>(a.record_id||a.agent_id)===agentId&&a.kind==="codex"&&a.enabled);
    if(!node||!agent) throw Error("CODEX_RESET_UNAVAILABLE");
    const cardKey=JSON.stringify([nodeId,agentId]);
    const stamp=Math.floor(Date.now()/1000);
    const credits=state.reset_credits?.[cardKey]??[1,2].map(i=>({id:"preview-card-"+i,title:null,description:null,status:"available" as const,reset_type:"codexRateLimits" as const,granted_at:stamp-86400*i,expires_at:stamp+86400*(30+i)}));
    return {state,node,agent,cardKey,credits};
  }
  const finishing = new Map<string, string>();
  function schedulePreviewFinish(task: ScheduledTask) {
    const started = task.running_at;
    if (!started || finishing.get(task.id) === started) return;
    finishing.set(task.id, started);
    // Recover the simulated run after reload, using one deadline rather than
    // polling. A different tab may already have finished it; check the marker.
    const elapsed = Date.now() - Date.parse(started);
    setTimeout(() => {
      if (finishing.get(task.id) === started) finishing.delete(task.id);
      finishSchedule(task.id, started);
    }, Math.max(0, 1200 - elapsed));
  }
  function finishSchedule(id: string, started: string) {
    const current = load();
    const task = current.schedules.find(t => t.id === id && t.running_at === started);
    if (!task || current.account?.user_id !== task.user_id) return;
    const timestamp = now();
    const existing = current.sessions.find(s => s.session_id === task.session_id && s.bot_id === task.executor_bot_id);
    const session = existing || emptySession(uid("session"), task.executor_bot_id, task.content.slice(0, 24));
    const reply = "定时任务执行完成（本地预览） / Scheduled task completed (preview).";
    const completed = task.schedule_kind === "once";
    const enabled = !completed && task.enabled;
    const next = {...task, session_id: session.session_id, running_at: null, last_run_status: "succeeded" as const,
      last_error: "", consecutive_failures: 0, enabled, status: completed ? "completed" as const : task.status,
      next_run_at: enabled ? (task.next_run_at || nextPreviewRun(task)) : null, updated_at: timestamp};
    save({...current, schedules: upsert(current.schedules, next, "id"),
      sessions: upsert(current.sessions, {...session, updated_at: timestamp, last_message_at: timestamp,
        last_message_preview: reply, has_unread: true, unread_count: session.unread_count + 1,
        messages: [...session.messages, {message_id: uid("msg"), role:"user", content: task.content, created_at: started},
          {message_id: uid("msg"), role:"assistant", content: reply, created_at: timestamp}]}, "session_id")});
    const event: WorkspaceEvent = {event_id: uid("event"), type:"schedule.updated", user_id: task.user_id,
      resource_type:"schedule", resource_id:id, occurred_at:timestamp, payload:{operation:"update",status:next.status,enabled:next.enabled}};
    for (const listener of listeners) listener(event);
  }
  function checkUpload(state: PreviewWorkspace, file: File, context: AttachmentContext) {
    if (!state.account) throw Error("请先登录");
    if (!file.size || file.size > maxAttachmentBytes) throw Error("单个附件大小须在 20 MB 以内。");
    const cloud = state.nodes.find(n => n.type === "cloud");
    if (cloud?.storage_quota_bytes !== undefined && (cloud.storage_used_bytes || 0) + file.size > cloud.storage_quota_bytes)
      throw new RemoteRequestError(quotaErrorMessage(quotaExceededCode)!,413,undefined,quotaExceededCode);
    if (context.bot_id && !state.bots.some(b => b.bot_id === context.bot_id)) throw Error("派派不存在");
    const session=context.session_id&&(state.sessions.find(s=>s.session_id===context.session_id)||reserved(state,context.session_id));
    if(!session || (context.bot_id&&session.bot_id!==context.bot_id))throw Error("会话不存在");
  }
  function recommended(state = load()): RecommendedSkill[] {
    return previewRecommendedSkills(currentLanguage()).map(skill => {
      const installed = state.skills.find(s=>s.recommended_skill_id===skill.id);
      return {...skill, installed:!!installed, installed_skill_id:installed?.skill_id};
    });
  }
  function recommendation(id: string, state = load()) {
    const skill = recommended(state).find(s=>s.id===id);
    if (!skill) throw Error("Recommended skill not found");
    return skill;
  }
  const streams = new Map<string, ActiveChatStream>();
  const queueInputs = new Map<string, Pick<SendMessage,"dispatch"|"agent_id">>();
  const canceling = new Set<string>();
  const cancelIntents = new Set<string>();
  function emit(session:Session,type:string,payload:Record<string,unknown>={}) {
    const user_id=load().account?.user_id;
    if(!user_id)return;
    const event:WorkspaceEvent={event_id:uid("event"),type,user_id,resource_type:"session",resource_id:session.session_id,occurred_at:now(),payload:{session_id:session.session_id,bot_id:session.bot_id,...payload}};
    listeners.forEach(listener=>listener(event));
  }
  function backgroundRunning(state:PreviewWorkspace, session:Session) {
    return sessionWorkers(session,state.workers).some(w=>isActiveWorker(w.status))||
      state.collaborations?.some(c=>["queued","running"].includes(c.status)&&[c.origin_session_id,c.target_session_id].includes(session.session_id));
  }
  function publishSession(state:PreviewWorkspace,session:Session) {
    const next=save({...state,sessions:upsert(state.sessions,session,"session_id")});
    emit(session,"session.updated");return next;
  }
  function claim(state:PreviewWorkspace,session:Session,message:Message) {
    const turn=uid("turn");
    const updated:Session={...session,chat_engine:"codex",chat_model:"",chat_thinking:"",active_turn_id:turn,status:"running",updated_at:now(),
      messages:session.messages.map(m=>m.message_id===message.message_id?{...m,status:"sending",turn_id:turn}:m)};
    const next=publishSession(state,updated);
    return {next,session:updated,turn};
  }
  function stopTurn(state:PreviewWorkspace,session:Session) {
    const turn=session.active_turn_id;
    if(!turn)return state;
    const stream=streams.get(session.session_id);
    const user=session.messages.find(m=>m.role==="user"&&m.turn_id===turn);
    const timestamp=now();
    const reply:Message|undefined=stream?.turn_id===turn&&stream.text?{message_id:uid("msg"),turn_id:turn,reply_to_message_id:user?.message_id,
      role:"assistant",content:stream.text,created_at:timestamp,interrupted:true,status:"sent"}:undefined;
    const messages=session.messages.map(m=>m.turn_id===turn&&m.role==="user"?{...m,status:"sent"}:m);
    if(reply)messages.push(reply);
    const updated:Session={...session,status:backgroundRunning(state,session)?"running":"idle",active_turn_id:null,updated_at:timestamp,
      messages,...(reply?{last_message_at:timestamp,last_message_preview:reply.content.slice(0,160)}:{})};
    const next=publishSession(state,updated);
    if(stream?.turn_id===turn)streams.delete(session.session_id);
    emit(session,"chat.stream.end",{turn_id:turn,seq:(stream?.seq??0)+1,status:"canceled",message_id:reply?.message_id});
    return next;
  }
  function drain(sessionId:string, selected?:string) {
    const state=load(), session=state.sessions.find(s=>s.session_id===sessionId);
    if(!session||session.active_turn_id)return state;
    const next=session.messages.find(m=>m.status==="queued"&&m.source?.kind!=="collaboration"&&!cancelIntents.has(m.message_id)&&(!selected||m.message_id===selected));
    if(!next)return state;
    const claimed=claim(state,session,next);
    void runTurn(sessionId,next.message_id,claimed.turn,queueInputs.get(next.message_id)??{agent_id:""},()=>{}).catch(()=>{});
    return load();
  }
  async function runTurn(sessionId:string,messageId:string,turn:string,req:Pick<SendMessage,"dispatch"|"agent_id"|"signal">,onDelta:(text:string)=>void) {
    const s=load(), session=s.sessions.find(x=>x.session_id===sessionId)!;
    const message=session.messages.find(m=>m.message_id===messageId)!;
    const content=message.content;
    const hasLocalFiles=Boolean(message.local_files?.length);
    const bot=s.bots.find(b=>b.bot_id===session.bot_id);
    const agent=s.nodes.flatMap(n=>n.agents.map(a=>({...a,node:n}))).find(a=>a.agent_id===req.agent_id);
    const pending=session.messages.some(hasPendingCard);
    const creation=!hasLocalFiles&&bot&&(bot.kind==="secretary"||bot.is_protected)&&parsePaiCreationMessage(content);
    const relation=hasLocalFiles||pending||creation?undefined:previewProposal(s,content);
    const route=!pending&&!creation&&!relation&&bot?.kind==="project"&&req.dispatch?previewRoute(s,bot,s.nodes.find(n=>content.includes(nodeDisplayName(n))||content.includes(n.name))?.node_id):undefined;
    const zh=currentLanguage()==="zh";
    let creationReply: string | undefined;
    if(creation&&s.account){
      const member=previewPai(s,creation.description,creation.lang);
      save({...s,bots:[...s.bots,member]});
      const event:WorkspaceEvent={event_id:uid("event"),type:"bot.created",user_id:s.account.user_id,
        resource_type:"bot",resource_id:member.bot_id,occurred_at:now(),payload:{}};
      listeners.forEach(listener=>listener(event));
      creationReply=creation.lang==="zh"?
        `已为你创建 **${member.name}**。\n\n**自我介绍**\n\n${member.summary}\n\n我已将你的完整描述写入 TA 的自我认知。你现在可以在派派列表中找到 TA，直接开始对话。`:
        `I've created **${member.name}** for you.\n\n**Introduction**\n\n${member.summary}\n\nYour full description is part of this Pai’s self-identity. You can find your new Pai in the list and start a chat.`;
    }
    const response=creationReply??(relation?"请确认项目关系。":route?route.message:
      zh?"收到，我会先确认目标和交付范围，再整理需要核对的内容，方便你随时跟进。\n\n**本地预览模式**：当前不会调用真实模型。\n\n"+
      (req.dispatch?"设备："+(agent?nodeDisplayName(agent.node,currentLanguage()):"未选择")+"。":"")+"连接后端后，将在这里实时呈现回复、任务状态与待确认事项。":
      "Got it. I'll review the goals and deliverables, then organize the details that need checking so you can follow along.\n\n**Local preview**: no real model is called.\n\n"+
      (req.dispatch?"Device: "+(agent?nodeDisplayName(agent.node,currentLanguage()):"Not selected")+". ":"")+"Once connected, replies, task progress and confirmations will appear here.");
    let stream:ActiveChatStream={session_id:sessionId,bot_id:session.bot_id,turn_id:turn,seq:0,text:""};
    streams.set(sessionId,stream);
    emit(session,"chat.stream.start",{turn_id:turn,seq:0});
    try {
      for(let i=0;i<response.length;i+=5) {
        if(delay)await new Promise(r=>setTimeout(r,delay));
        if(req.signal?.aborted||load().sessions.find(x=>x.session_id===sessionId)?.active_turn_id!==turn)
          throw new RemoteRequestError("会话已重置或删除",409,messageId);
        const delta=response.slice(i,i+5);
        stream={...stream,seq:stream.seq+1,text:stream.text+delta};
        streams.set(sessionId,stream);
        onDelta(delta);emit(session,"chat.stream.delta",{turn_id:turn,seq:stream.seq,delta});
      }
      const current=load(), latest=current.sessions.find(x=>x.session_id===sessionId);
      if(!latest||latest.active_turn_id!==turn)throw new RemoteRequestError("会话已重置或删除",409,messageId);
      const timestamp=now();
      const reply:Message={message_id:uid("msg"),turn_id:turn,reply_to_message_id:messageId,role:"assistant",status:"sent",
        content:response,question_card:relation,execution_route:route,created_at:timestamp};
      const updated:Session={...latest,status:backgroundRunning(current,latest)?"running":"idle",active_turn_id:null,
        unread_count:latest.unread_count+1,has_unread:true,
        needs_you:Boolean(relation||route||needsAttention(latest.messages,current.items)),updated_at:timestamp,last_message_at:timestamp,
        last_message_preview:response.slice(0,160),messages:[...latest.messages.map(m=>m.message_id===messageId?{...m,status:"sent"}:m),reply]};
      publishSession(current,updated);
      if(streams.get(sessionId)?.turn_id===turn)streams.delete(sessionId);
      emit(session,"chat.stream.end",{turn_id:turn,seq:stream.seq+1,status:"completed",message_id:reply.message_id});
      drain(sessionId);
      return load();
    } finally {
      queueInputs.delete(messageId);
      if(streams.get(sessionId)?.turn_id===turn)streams.delete(sessionId);
    }
  }
  async function mutateQueue(action:Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) {
    const state=load(),session=state.sessions.find(s=>s.session_id===action.session_id);
    if(!session)throw Error("Chat not found");
    if(action.type==="session.stop") {
      if(action.scope==="all") {
        const stopped=stopTurn(state,session);
        const current=stopped.sessions.find(s=>s.session_id===session.session_id)!;
        const active=new Set(sessionWorkers(current,stopped.workers).filter(w=>isActiveWorker(w.status)||w.status==="waiting_user").map(w=>w.id));
        const cancel=(w:WorkerSummary):WorkerSummary=>active.has(w.id)?{...w,status:"canceled"}:w;
        const queued=current.messages.filter(m=>m.status==="queued");
        for (const message of queued) {
          queueInputs.delete(message.message_id);
          await Promise.all((message.attachments??[]).map(a=>blobs.delete(a.id)));
        }
        const freed=queued.flatMap(m=>m.attachments??[]).reduce((sum,a)=>sum+a.size_bytes,0);
        const updated:Session={...current,status:"idle",updated_at:now(),runtime_activity:undefined,
          workers:current.workers?.map(cancel),
          messages:current.messages.filter(m=>m.status!=="queued").map(m=>({...m,workers:m.workers?.map(cancel)}))};
        return publishSession({...adjustPreviewStorage(stopped,-freed),
          workers:stopped.workers.map(w=>active.has(w.worker_id)?{...w,status:"canceled",progress_known:false,detail:""}:w),
          collaborations:stopped.collaborations?.map(c=>!["queued","running","waiting_user"].includes(c.status)?c:
            c.target_session_id===current.session_id?{...c,status:"canceled"}:c.origin_session_id===current.session_id&&c.expect_reply!==false?{...c,status:"canceled"}:c)
        },updated);
      }
      if(session.active_turn_id!==action.turn_id)return state;
      stopTurn(state,session);return drain(session.session_id);
    }
    const message=session.messages.find(m=>m.message_id===action.message_id&&m.status==="queued");
    if(!message||canceling.has(action.message_id))throw new RemoteRequestError("Message already started",409);
    if(message.source?.kind==="collaboration")throw new RemoteRequestError("Managed by collaboration",409);
    if(action.type==="session.queue.interrupt") {
      if(cancelIntents.has(message.message_id))throw new RemoteRequestError("Message cancellation in progress",409);
      stopTurn(state,session);
      return drain(session.session_id,message.message_id);
    }
    canceling.add(message.message_id);cancelIntents.add(message.message_id);
    try {
      await Promise.all((message.attachments??[]).map(a=>blobs.delete(a.id)));
      const current=load(),latest=current.sessions.find(s=>s.session_id===session.session_id);
      if(!latest)return current;
      const updated={...latest,messages:latest.messages.filter(m=>m.message_id!==message.message_id),updated_at:now()};
      const last=updated.messages.filter(m=>m.role!=="system").at(-1);
      updated.last_message_preview=last?.content??"";updated.last_message_at=last?.created_at??updated.updated_at;
      publishSession(adjustPreviewStorage(current,-(message.attachments??[]).reduce((n,a)=>n+a.size_bytes,0)),updated);
      queueInputs.delete(message.message_id);cancelIntents.delete(message.message_id);
      return drain(session.session_id);
    } catch {
      throw new RemoteRequestError("附件暂时无法清理，请重试取消。",503);
    } finally {canceling.delete(message.message_id);}
  }
  const api:PreviewApi = {
    ...cloud.api,
    ...previewDeviceTools(id => load().nodes.find(n=>n.node_id===id)?.tools ?? [], (id,tools) => {
      const state=load();
      save({...state,nodes:state.nodes.map(n=>n.node_id===id ? {...n,tools} : n)});
      if (state.account) listeners.forEach(listener=>listener({event_id:uid("event"),type:"node.updated",user_id:state.account!.user_id,
        resource_type:"node",resource_id:id,payload:{},occurred_at:now()}));
    }),
    mode: "preview",
    secrets: previewSecrets(),
    ...(scenario ? {sync: async ({signal}: {signal?:AbortSignal} = {}) => {signal?.throwIfAborted();return api.load(signal);}} : {}),
    async search(options, signal) {
      signal?.throwIfAborted();
      return previewSearch(load(), options);
    },
    async activeStreams() {return [...streams.values()];},
    // Local provider fixture for exercising an incoming message without a tenant.
    receivePreviewIM({botId, connectorId, externalChatId, senderId, text}) {
      const state = load(), bot = state.bots.find(b => b.bot_id === botId);
      const channel = bot?.connectors?.find(row => row.id === connectorId);
      if (!state.account || !channel?.enabled || channel.kind === "webhook" || !externalChatId) throw Error("IM connector unavailable");
      const allowed = channel.config.allowed_senders ?? [];
      if (allowed.length && !allowed.includes(senderId)) throw Error("Sender not allowed");
      const stamp = now();
      const previous = state.sessions.find(s => s.bot_id === botId && s.connector_id === connectorId && s.external_chat_id === externalChatId && !s.closed_at);
      const expired = previous && Date.parse(stamp) - Date.parse(previous.last_message_at) >= 12*60*60*1000;
      const session = previous && !expired ? previous : {...emptySession(uid("session"),botId,text.slice(0,48)),chat_engine:"codex",chat_model:"",chat_thinking:""};
      const updated: Session = {...session, connector_id:connectorId, connector_kind:channel.kind, external_chat_id:externalChatId,
        updated_at:stamp, last_message_at:stamp, last_message_preview:text, has_unread:true, unread_count:session.unread_count+1,
        messages:[...session.messages,{message_id:uid("msg"),role:"user",content:text,created_at:stamp}]};
      const sessions = expired ? state.sessions.map(s => s === previous ? {...s,closed_at:stamp} : s) : state.sessions;
      save({...state,sessions:upsert(sessions,updated,"session_id")});
      for (const listener of listeners) listener({event_id:uid("event"),type:"session.updated",resource_type:"session",
        resource_id:updated.session_id,user_id:state.account.user_id,occurred_at:stamp,payload:{session_id:updated.session_id}});
      return updated;
    },
    ...previewConnectors(load, (state, botId, id, rows) => {
      save({...state, bots:state.bots.map(b => b.bot_id === botId ? {...b, connectors:rows} : b)});
      const event: WorkspaceEvent = {type:"connector.updated", event_id:uid("event"), user_id:state.account!.user_id,
        resource_type:"connector", resource_id:id, occurred_at:now(), payload:{bot_id:botId}};
      for (const listener of listeners) listener(event);
    }),
    async listRecommendedSkills() {
      return recommended().map(({content, references, ...summary})=>summary);
    },
    async getRecommendedSkill(id) {
      return recommendation(id);
    },
    async skillReferenceContent(skillId, path, signal) {
      signal?.throwIfAborted();
      const skill = load().skills.find(s => !s.builtin && s.skill_id === skillId);
      const reference = skill?.references?.find(ref => ref.path === path);
      if (!reference) throw Error("Reference file not found");
      const content = previewReferenceContent(reference);
      if (content === undefined) throw Error("Reference content unavailable");
      return content;
    },
    async installRecommendedSkill(id) {
      const state = load();
      if (!state.account) throw Error("Please sign in");
      const template = recommendation(id, state);
      if (template.installed) return state.skills.find(s=>s.skill_id===template.installed_skill_id)!;
      const skill: Skill = {skill_id:uid("skill"), recommended_skill_id:template.id, name:template.name, description:template.description,
        version:"1", source_type:"manual", source_ref:"", content:template.content || "",
        tags:[...template.tags], recommended_roles:[...template.recommended_roles],
        reference_count:template.reference_count, references:template.references?.map(ref=>({...ref}))};
      save({...state,skills:[...state.skills,skill]});
      return skill;
    },
    async load() {
      const state = load();
      if(!storage.getItem(key))save(state);
      if (state.account) state.schedules.forEach(schedulePreviewFinish);
      return state;
    },
    reopenProjectTask(taskId,summary) {return api.mutate({type:"task.reopen",task_id:taskId,summary});},
    async taskCards(task,before,_signal,cardId) {
      const cards=new Map<string,import("./models").HandoffCard>();
      for(const session of load().sessions) for(const message of session.messages){
        const card=message.task_card;
        if(card?.task_id===task && (!cardId || card.id===cardId) && (!before || card.created_seq<before)) cards.set(card.id,card);
      }
      return {cards:Array.from(cards.values()).sort((a,b)=>b.created_seq-a.created_seq).slice(0,50)};
    },
    async listWorkspaceTasks() {
      const state = load();
      const open = state.tasks ?? state.projects.flatMap(p => p.tasks ?? []);
      return {tasks:[...open, ...state.closed_project_tasks ?? []], activities:state.activities ?? []};
    },
    async listProjectTasks(id) {
      const state=load(),project=state.projects.find(p=>p.project_id===id);
      if(!project)throw new RemoteRequestError("Project not found",404);
      return {tasks:[...(project.tasks||state.tasks?.filter(t=>t.project_id===id)||[]),...(state.closed_project_tasks||[]).filter(t=>t.project_id===id)],activities:project.activities||[]};
    },
    async listProjectActiveTasks(id) {
      const project = load().projects.find(p => p.project_id === id);
      if (!project) throw new RemoteRequestError("Project not found", 404);
      return project.active_tasks ?? [];
    },
    async chatResources() { return previewChatResources; },
    async probeNodeAgents(nodeId) {
      const state=load(),node=state.nodes.find(n=>n.node_id===nodeId);
      const zh=currentLanguage()==="zh";
      if(!node||node.type==="cloud"||node.ephemeral||node.owned===false||node.supports_agents===false)throw Error(zh?"该设备不支持扫描智能体。":"This device does not support agent scanning.");
      if(!node.online)throw Error(zh?"设备离线，上线后可重新扫描。":"Device is offline. Rescan when it is online.");
      save({...state,nodes:state.nodes.map(n=>n===node?{...n,agent_probes:previewAgentProbes}:n)});
      listeners.forEach(listener=>listener());
      return previewAgentProbes;
    },
    async resetCredits(nodeId,agentId,signal) {
      signal?.throwIfAborted();
      const {credits,agent}=resetCardState(nodeId,agentId);
      return {available_count:credits.filter(c=>c.status==="available").length,credits,quota:agent.quota};
    },
    async consumeResetCredit(nodeId,agentId,creditId,idempotencyKey) {
      const {state,node,agent,cardKey,credits}=resetCardState(nodeId,agentId);
      const attemptKey=JSON.stringify([cardKey,idempotencyKey]);
      const previous=state.reset_attempts?.[attemptKey];if(previous)return previous;
      const card=creditId?credits.find(c=>c.id===creditId):credits.find(c=>c.status==="available");
      const available=credits.filter(c=>c.status==="available").length;
      if(card?.status==="redeemed")return {outcome:"alreadyRedeemed",available_count:available,credits};
      if(!card||card.status!=="available")return {outcome:"noCredit",available_count:available,credits};
      if(agent.quota?.windows?.length&&agent.quota.windows.every(w=>w.used_percent===0))return {outcome:"nothingToReset",available_count:available,credits};
      const remaining=credits.map(c=>c.id===card.id?{...c,status:"redeemed" as const}:c);
      const quota={scope:node.type==="cloud"?"shared" as const:"user" as const,updated_at:now(),windows:(agent.quota?.windows??[{name:"5小时窗口",used_percent:0},{name:"7天窗口",used_percent:0}]).map(w=>({...w,used_percent:0}))};
      const result={outcome:"reset" as const,available_count:available-1,credits:remaining,quota};
      save({...state,reset_credits:{...state.reset_credits,[cardKey]:remaining},reset_attempts:{...state.reset_attempts,[attemptKey]:result},nodes:state.nodes.map(n=>n.node_id===nodeId?{...n,agents:n.agents.map(a=>a.agent_id===agent.agent_id?{...a,quota}:a)}:n)});
      listeners.forEach(listener=>listener());
      return result;
    },
    subscribe(userId,signal,onChange) {
      // Browser tabs share the preview workspace through storage events, not polling.
      return new Promise<void>(resolve=>{
        if (signal.aborted || typeof window==="undefined") {resolve();return;}
        const changed=(event:StorageEvent)=>{if(event.key===key)onChange();};
        const memorySave=(event:Event)=>{
          const detail=(event as CustomEvent<Record<string,unknown>>).detail;
          if(!detail||typeof detail!=="object")return;
          const sessionId=typeof detail.session_id==="string"?detail.session_id:"";
          onChange({
            event_id:uid("evt"),
            type:"memory.save.status",
            user_id:load().account?.user_id||userId,
            resource_type:"session",
            resource_id:sessionId,
            occurred_at:now(),
            payload:detail,
          });
        };
        listeners.add(onChange);
        window.addEventListener("storage",changed);
        window.addEventListener("skiff:preview-memory-save",memorySave);
        signal.addEventListener("abort",()=>{
          listeners.delete(onChange);
          window.removeEventListener("storage",changed);
          window.removeEventListener("skiff:preview-memory-save",memorySave);
          resolve();
        },{once:true});
      });
    },
    async mutate(action) {
      if(action.type==="session.create"){
        const session=await api.prepareSession(action.session.bot_id,action.session.session_id);
        return {...load(),created_id:session.session_id};
      }
      if(action.type==="account.logout"){
        prepared.clear();
        await clearUserAvatarCache();
      }
      if(action.type==="bot.delete"){
        for(const [id,row] of prepared)if(row.session.bot_id===action.bot_id)prepared.delete(id);
      }
      if(action.type==="session.stop"||action.type==="session.queue.cancel"||action.type==="session.queue.interrupt")return mutateQueue(action);
      const previous={...load(),created_id:undefined,created_session_id:undefined};
      let reduced:PreviewWorkspace;
      try{reduced=alignProjectMemories(reduceWorkspace({...previous,has_active_workers:undefined},action,currentLanguage()),previous);}
      catch(e){
        if(action.type==="workspace.action.answer"&&e instanceof RemoteRequestError&&e.responseStatus==="expired"){
          save({...previous,sessions:previous.sessions.map(chat=>{
            if(chat.session_id!==action.session_id)return chat;
            const messages=chat.messages.map(m=>matchesWorkspaceAction(m,action)?{...m,card_status:"expired" as const}:m);
            return {...chat,messages,needs_you:needsAttention(messages,previous.items)};
          })});listeners.forEach(listener=>listener());
        }
        throw e;
      }
      const {has_active_workers,...durable}=reduced;
      const updated=save(durable);
      if(updated.account&&previous.default_upload_node_id!==updated.default_upload_node_id){
        const user=updated.account.user_id;
        const event:WorkspaceEvent={event_id:uid("event"),type:"profile.updated",user_id:user,resource_type:"profile",resource_id:user,occurred_at:now(),payload:{operation:"update"}};
        listeners.forEach(listener=>listener(event));
      }
      if(updated.account&&(action.type.startsWith("task.")||action.type==="project.node.relation"||action.type==="workspace.action.answer")){
        const task=action.type==="task.create"?updated.tasks?.[0]:"task_id" in action?
          (updated.tasks?.find(t=>t.id===action.task_id)??updated.closed_project_tasks?.find(t=>t.id===action.task_id)):undefined;
        const event:WorkspaceEvent={event_id:uid("event"),type:action.type.startsWith("task.")?"task.updated":action.type==="project.node.relation"?"project.updated":"question.updated",
          resource_type:task?"task":"project_id" in action?"project":"session",resource_id:task?.id??("project_id" in action?action.project_id??"":"session_id" in action?action.session_id:""),
          user_id:updated.account.user_id,occurred_at:now(),payload:task?{operation:action.type==="task.create"?"insert":"update",code:task.code}:{}};
        listeners.forEach(listener=>listener(event));
      }
      if (action.type === "worker.decision" && updated.account) {
        const event:WorkspaceEvent = {event_id:uid("event"),type:"worker.updated",user_id:updated.account.user_id,
          resource_type:"worker",resource_id:action.worker_id,occurred_at:now(),payload:{session_id:action.session_id}};
        for (const listener of listeners) listener(event);
      }
      if (action.type === "schedule.run") {
        const task = updated.schedules.find(t => t.id === action.schedule_id);
        if (task) schedulePreviewFinish(task);
      }
      const retained=previewAttachmentIds(updated);
      await Promise.all([...previewAttachmentIds(previous)].filter(id=>!retained.has(id)).map(id=>blobs.delete(id)));
      return {...updated,has_active_workers};
    },
    async cancelCollaboration(id) {
      const state = load();
      if (!state.account) throw Error("Please sign in");
      const order = state.collaborations?.find(row => row.id === id);
      if (!order) throw Error("Collaboration not found");
      if (!["queued", "running", "waiting_user"].includes(order.status)) return;
      const canceled = {...order, status: "canceled" as const};
      const collaborations = state.collaborations!.map(row => row.id === id ? canceled : row);
      const sessions = state.sessions.map(s => {
        if (s.session_id === order.target_session_id) {
          if (s.messages.some(m => m.source?.collaboration_id === id)) {
            const messages = s.messages.filter(m => !(m.source?.collaboration_id === id && m.status === "queued"));
            const last = messages.filter(m=>m.role!=="system").at(-1);
            return {...s, messages, last_message_preview:last?.content ?? "", last_message_at:last?.created_at ?? s.updated_at};
          }
          return {...s, status: "idle" as const, needs_you: false};
        }
        if (s.session_id !== order.origin_session_id) return s;
        const messages = s.messages.map(m => m.question_card?.collaboration?.id === id
          ? {...m, question_card: {...m.question_card, collaboration: canceled}} : m);
        const needs_you = messages.some(m => !m.card_status && (m.execution_route ||
          (m.question_card?.kind === "bot-collaboration"
            ? m.question_card.collaboration?.status === "waiting_user" && m.question_card.collaboration.expect_reply !== false : m.question_card))) ||
          state.items.some(item => item.status === "needs-you" && messages.some(m => m.item_ids?.includes(item.item_id)));
        return {...s, messages, needs_you};
      });
      save({...state, sessions:sessions.map(s=>({...s,messages:s.messages.map(m=>m.task_card?.id===id
        ? {...m,task_card:{...m.task_card,status:"canceled"}} : m)})), collaborations});
      for (const listener of listeners) listener();
    },
    async cancelWorker(workerId) {
      const state = load();
      if (!state.account) throw Error("Please sign in");
      const linked = state.sessions.filter(session => sessionWorkers(session, state.workers).some(w => w.id === workerId)
        || session.messages.some(m=>m.task_card?.id===workerId && m.task_card.to_kind==="device"));
      const worker = state.workers.find(w => w.worker_id === workerId) ??
        linked.flatMap(session => sessionWorkers(session, state.workers)).find(w => w.id === workerId) ??
        linked.flatMap(session=>session.messages).find(m=>m.task_card?.id===workerId)?.task_card;
      if (!worker) throw Error("Task not found");
      if (!["pending","queued","running","waiting_user"].includes(worker.status)) return;

      const timestamp = now();
      const updateSummary = (summary: WorkerSummary): WorkerSummary =>
        summary.id === workerId ? {...summary, status: "canceled", updated_at: timestamp} : summary;
      const workers = state.workers.map(w => w.worker_id === workerId
        ? {...w, status: "canceled" as const, progress_known: false, detail: ""} : w);
      const sessions = state.sessions.map(session => {
        if (!linked.includes(session)) return session;
        const messages = session.messages.map(message => ({
          ...message,
          ...(message.workers ? {workers: message.workers.map(updateSummary)} : {}),
          ...(message.task_card?.id===workerId ? {task_card:{...message.task_card,status:"canceled",phase:"canceled"}} : {}),
          ...(!message.card_status && message.question_card?.kind === "worker-decision" &&
            message.question_card.worker_decision?.worker_id === workerId ? {card_status: "canceled" as const} : {}),
        }));
        const updated = {...session, messages, workers: session.workers?.map(updateSummary)};
        const active = sessionWorkers(updated, workers).some(w => isActiveWorker(w.status));
        const needs_you = needsAttention(messages, state.items);
        return {...updated, status: active || messages.some(m => m.status === "sending") ? "running" as const : "idle" as const,
          needs_you, updated_at: timestamp};
      });
      save({...state, workers, sessions});
      const event: WorkspaceEvent = {event_id: uid("event"), type: "worker.updated", user_id: state.account.user_id,
        resource_type: "worker", resource_id: workerId, occurred_at: timestamp,
        payload: linked.length ? {session_id: linked[0].session_id} : {}};
      for (const listener of listeners) listener(event);
    },
    async prepareSession(botId,id) {
      const state=load();
      if(!validChatID(id))throw new RemoteRequestError("INVALID_SESSION_ID",400,undefined,"INVALID_SESSION_ID");
      if(!state.account||!state.bots.some(b=>b.bot_id===botId))throw Error("派派不存在");
      if(state.sessions.some(s=>s.session_id===id))throw conflict();
      const existing=reserved(state,id);
      if(existing){if(existing.bot_id!==botId)throw conflict();return existing;}
      const session=createShell(id,botId);
      prepared.set(id,{account:state.account.user_id,session});return session;
    },
    async uploadCloudFile(file,context) {
      const s=load();
      checkUpload(s,file,context);
      if(!s.nodes.find(n=>n.type==="cloud")?.online)throw Error("Cloud unavailable");
      const paths=new Set(s.cloud_upload_paths);
      const prefix="/uploads/"+context.session_id+"/";
      const name=previewUploadName(file.name,candidate=>paths.has(prefix+candidate));
      const path=prefix+name;
      paths.add(path);
      save(adjustPreviewStorage({...s,cloud_upload_paths:[...paths]},file.size,"worker"));
      const user=s.account!.user_id;
      const event:WorkspaceEvent={event_id:uid("event"),type:"cloud_storage.updated",user_id:user,resource_type:"workspace",resource_id:user,occurred_at:now(),payload:{}};
      listeners.forEach(listener=>listener(event));
      return {node_id:"cloud",device_name:"个人云空间",path,name,size_bytes:file.size,is_directory:false};
    },
    async uploadAttachment(file, context = {}) {
      const existing=context.client_upload_id&&load().attachment_drafts?.find(d=>d.session_id===context.session_id&&d.client_upload_id===context.client_upload_id);if(existing)return existing.attachment;
      checkUpload(load(),file,context);
      const id=uid("attachment");
      const mime_type=file.type||"application/octet-stream";
      const attachment: Attachment={id,filename:file.name,mime_type,size_bytes:file.size,kind:imageMimeTypes.has(mime_type)?"image":"file",content_url:`/api/v1/attachments/${id}/content`};
      await blobs.put(id,file);
      try {
        // Recheck after the asynchronous write: two pending uploads share the quota.
        const s=load();checkUpload(s,file,context);
        const session=s.sessions.find(row=>row.session_id===context.session_id)||reserved(s,context.session_id!);
        const updated=save(adjustPreviewStorage({...s,sessions:session?upsert(s.sessions,session,"session_id"):s.sessions,attachment_drafts:[...(s.attachment_drafts||[]),{...context,attachment}]},file.size));
        if(session)emit(updated.sessions.find(row=>row.session_id===session.session_id)!,"session.updated");
      } catch (e) { await blobs.delete(id); throw e; }
      return attachment;
    },
    async deleteAttachment(id) {
      const s=load(),draft=s.attachment_drafts?.find(d=>d.attachment.id===id);
      if (!s.account || !draft) throw Error("附件不存在或已发送");
      const remaining=s.attachment_drafts!.filter(d=>d!==draft);
      const session=s.sessions.find(row=>row.session_id===draft.session_id);
      const hide=session&&canHideEmptyChat(session)&&!remaining.some(d=>d.session_id===session.session_id)&&
        !s.schedules.some(t=>t.session_id===session.session_id)&&
        !s.collaborations?.some(c=>c.origin_session_id===session.session_id||c.target_session_id===session.session_id)&&
        !s.tasks?.some(t=>t.session_id===session.session_id)&&!s.activities?.some(a=>a.session_id===session.session_id);
      if(hide&&s.account)prepared.set(session.session_id,{account:s.account.user_id,session:{...session,draft_attachments:[]}});
      save(adjustPreviewStorage({...s,sessions:hide?s.sessions.filter(row=>row!==session):s.sessions,attachment_drafts:remaining},-draft.attachment.size_bytes));
      await blobs.delete(id);
      if(session)emit(session,"session.updated");
    },
    async attachmentContent(id,signal) {
      const s=load();if (!s.account || !previewAttachmentIds(s).has(id)) throw Error("附件不存在");
      const blob=await blobs.get(id);
      if(signal?.aborted)throw new DOMException("Aborted","AbortError");
      if(!blob)throw Error("无法读取附件");
      return blob;
    },
    async updateRegion(patch) {
      const s = load();
      if (!s.account) throw new RemoteRequestError("Session expired", 401);
      const profile = normalizeUserProfile({...s.profile,...patch}, s.account.user_id)!;
      save({...s,profile});
      return profile;
    },
    async getProfile(signal) {
      if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
      const s = load();
      if (!s.account) throw new RemoteRequestError("登录已过期，请重新登录", 401);
      return normalizeUserProfile(s.profile, s.account.user_id) ?? {
        user_id: s.account.user_id,
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      };
    },
    async uploadUserAvatar(file: Blob, contentType?: string) {
      const s = load();
      if (!s.account) throw new RemoteRequestError("登录已过期，请重新登录", 401);
      const bytes = await readBlobBytes(file);
      if (bytes.byteLength === 0 || !isSupportedRasterBytes(bytes)) {
        throw new RemoteRequestError("invalid or oversized raster image", 400);
      }
      if (bytes.byteLength > USER_AVATAR_MAX_UPLOAD_BYTES) {
        throw new RemoteRequestError("avatar input too large", 413);
      }
      const hash = bytesToHex(hashSha256(bytes));
      const userId = s.account.user_id;
      const previousSha = s.profile?.avatar_sha256 ?? null;
      const mime = contentType || file.type || "image/png";
      const storedBlob = new Blob([bytes], { type: mime });
      const blobKey = "user-avatar:" + userId + ":" + hash;
      await blobs.put(blobKey, storedBlob);
      if (previousSha && previousSha !== hash) {
        await blobs.delete("user-avatar:" + userId + ":" + previousSha).catch(() => {});
      }
      const profile: UserProfile = {
        ...s.profile,
        user_id: userId,
        avatar_url: "/api/v1/users/" + userId + "/avatar/" + hash,
        avatar_sha256: hash,
        avatar_updated_at: now(),
      };
      save({ ...s, profile });
      await primeUserAvatarCache(userId, hash, storedBlob).catch(() => {});
      const event: WorkspaceEvent = {
        event_id: uid("event"),
        type: "profile.updated",
        user_id: userId,
        resource_type: "profile",
        resource_id: userId,
        occurred_at: now(),
        payload: { operation: "update" },
      };
      for (const listener of listeners) listener(event);
      return profile;
    },
    async deleteUserAvatar() {
      const s = load();
      if (!s.account) throw new RemoteRequestError("登录已过期，请重新登录", 401);
      const userId = s.account.user_id;
      const previousSha = s.profile?.avatar_sha256 ?? null;
      if (previousSha) {
        await blobs.delete("user-avatar:" + userId + ":" + previousSha).catch(() => {});
      }
      const profile: UserProfile = {
        ...s.profile,
        user_id: userId,
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      };
      save({ ...s, profile });
      await reconcileUserAvatarCache(userId, null);
      const event: WorkspaceEvent = {
        event_id: uid("event"),
        type: "profile.updated",
        user_id: userId,
        resource_type: "profile",
        resource_id: userId,
        occurred_at: now(),
        payload: { operation: "delete" },
      };
      for (const listener of listeners) listener(event);
      return profile;
    },
    async readUserAvatar(targetUserId, sha256, signal) {
      if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
      const s = load();
      if (!s.account || s.account.user_id !== targetUserId) {
        throw new RemoteRequestError("avatar not found", 404);
      }
      if (!validUserAvatarId(targetUserId) || !validUserAvatarSha256(sha256)) {
        throw new RemoteRequestError("avatar not found", 404);
      }
      if (s.profile?.avatar_sha256 !== sha256) {
        throw new RemoteRequestError("avatar not found", 404);
      }
      const blob = await blobs.get("user-avatar:" + targetUserId + ":" + sha256);
      if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
      if (!blob) throw new RemoteRequestError("avatar not found", 404);
      return blob;
    },
    async send(req, onDelta) {
      let s = load();
      if (needsCloudSetup(s.cloud_setup)) throw new RemoteRequestError("CLOUD_AGENT_SETUP_REQUIRED",409,undefined,"CLOUD_AGENT_SETUP_REQUIRED");
      const id=req.new_session_id??req.session_id;
      const refs=req.local_files??[];
      if(refs.length>maxLocalFiles)throw new RemoteRequestError("每条消息最多添加 10 个文件或文件夹。",400);
      const localFiles=refs.filter((file,i)=>refs.findIndex(ref=>ref.node_id===file.node_id&&ref.path===file.path)===i);
      const localFilesMatch=(message:Message)=>JSON.stringify(message.local_files??[])===JSON.stringify(localFiles);
      if(req.new_session_id) {
        if(!validChatID(id!)||!req.client_message_id||new TextEncoder().encode(req.client_message_id).length>128)
          throw new RemoteRequestError("INVALID_SESSION_ID",400,undefined,"INVALID_SESSION_ID");
        const first=s.first_chat_receipts?.[id!];
        const current=s.sessions.find(x=>x.session_id===id);
        if(first&&first.account===s.account?.user_id&&first.bot===req.bot_id&&first.client===req.client_message_id&&current){
          const message=current.messages.find(m=>m.message_id===first.messageId);
          if(message){
            if(!localFilesMatch(message))throw new RemoteRequestError("INTENT_CONFLICT",409,undefined,"INTENT_CONFLICT");
            req.onAccepted?.(message,current);return s;
          }
        }
        if(current||reserved(s,id!))throw conflict();
        if(!s.account||!s.bots.some(b=>b.bot_id===req.bot_id))throw Error("派派不存在");
        s={...s,sessions:[...s.sessions,createShell(id!,req.bot_id)]};
      }else if(!s.sessions.some(x=>x.session_id===id)){
        const shell=reserved(s,id!);
        if(shell)s={...s,sessions:[...s.sessions,shell]};
      }
      const session = s.sessions.find((x) => x.session_id === id);
      if (!session || req.bot_id&&session.bot_id!==req.bot_id) throw Error("会话不存在");
      const ids=req.attachment_ids||[];
      if(req.client_message_id&&!req.new_session_id){
        const old=session.messages.find(m=>m.role==="user"&&m.client_message_id===req.client_message_id);
        if(old){
          if(old.content!==req.content||!localFilesMatch(old)||JSON.stringify((old.attachments??[]).map(a=>a.id))!==JSON.stringify(ids))throw new RemoteRequestError("INTENT_CONFLICT",409,undefined,"INTENT_CONFLICT");
          req.onAccepted?.(old,session);return s;
        }
      }
      if(ids.length>maxMessageAttachments || new Set(ids).size!==ids.length)throw Error("每条消息最多发送 5 个不同的附件。");
      const attachments=ids.map(id=>{
        const draft=s.attachment_drafts?.find(d=>d.attachment.id===id);
        if(!draft || (draft.session_id&&draft.session_id!==session.session_id) || (draft.bot_id&&draft.bot_id!==session.bot_id))throw Error("附件不存在或不属于当前会话");
        return draft.attachment;
      });
      if(attachments.filter(a=>a.kind==="image").reduce((bytes,a)=>bytes+a.size_bytes,0)>maxMessageImageBytes)throw Error(attachmentErrorMessage("CHAT_IMAGE_SIZE_EXCEEDED"));
      if(req.dispatch&&(attachments.length||localFiles.length))throw Error("附件只能用于普通对话");
      if(!req.content.trim()&&!attachments.length&&!localFiles.length)throw new RemoteRequestError("请输入消息或添加附件",400);
      if(req.new_session_id){
        const cloud=s.nodes.find(n=>n.type==="cloud");
        if(cloud?.storage_quota_bytes!==undefined&&(cloud.storage_used_bytes||0)+new TextEncoder().encode(req.content).length>cloud.storage_quota_bytes)
          throw new RemoteRequestError(quotaErrorMessage(quotaExceededCode)!,413,undefined,quotaExceededCode);
      }
      const agent = s.nodes
        .flatMap((n) => n.agents.map((a) => ({ ...a, node: n })))
        .find((a) => a.agent_id === req.agent_id && a.enabled && a.node.online);
      const bot = s.bots.find(b => b.bot_id === session.bot_id);
      // The member's old worker preference is not the engine of an ordinary
      // chat. Keep validating explicit legacy worker IDs, not cloud chat IDs.
      const cloud = s.nodes.find(n => n.type === "cloud" || n.node_id === "cloud");
      const implicitAgent = req.agent_id === bot?.default_agent_id || cloud?.agents.some(a => a.agent_id === req.agent_id);
      if(req.agent_id&&!agent&&!implicitAgent&&!req.dispatch&&!executionIntent(req.content)&&bot?.kind!=="secretary")throw Error("该工作 Agent 不在线，请重新选择");
      const queued=Boolean(req.new_session_id)||req.delivery!=="interrupt"&&(Boolean(session.active_turn_id)||session.messages.some(m=>m.status==="queued"));
      const state=req.delivery==="interrupt"&&!req.new_session_id?stopTurn(s,session):s;
      const latest=state.sessions.find(x=>x.session_id===session.session_id)!;
      const startedAt=now(), preview=req.content.trim()||attachments[0]?.filename||localFiles[0]?.name||"附件";
      const message:Message={message_id:uid("msg"),role:"user",client_message_id:req.client_message_id,content:req.content,status:"queued",turn_id:null,
        ...(attachments.length?{attachments}:{}),...(localFiles.length?{local_files:localFiles}:{}),created_at:startedAt};
      queueInputs.set(message.message_id,{dispatch:req.dispatch,agent_id:req.agent_id});
      const updated:Session={...latest,updated_at:startedAt,last_message_at:startedAt,
        last_message_preview:preview.slice(0,160),title:!latest.messages.some(m=>m.role!=="system")&&latest.title==="新会话"?preview.slice(0,24):latest.title,
        messages:[...latest.messages,message]};
      const first_chat_receipts=req.new_session_id&&s.account?{...state.first_chat_receipts,[session.session_id]:{account:s.account.user_id,bot:session.bot_id,client:req.client_message_id!,messageId:message.message_id}}:state.first_chat_receipts;
      const saved=publishSession({...state,first_chat_receipts,attachment_drafts:state.attachment_drafts?.filter(d=>!ids.includes(d.attachment.id))},updated);
      prepared.delete(session.session_id);
      if(queued) {
        req.onAccepted?.(message,saved.sessions.find(x=>x.session_id===session.session_id)!);
        if(req.new_session_id){drain(session.session_id);return load();}
        return drain(session.session_id);
      }
      const claimed=claim(saved,saved.sessions.find(x=>x.session_id===session.session_id)!,message);
      const accepted=claimed.next.sessions.find(x=>x.session_id===session.session_id)!;
      req.onAccepted?.(accepted.messages.find(m=>m.message_id===message.message_id)!,accepted);
      const running=runTurn(session.session_id,message.message_id,claimed.turn,req,onDelta);
      if(req.delivery==="interrupt"){void running.catch(()=>{});return load();}
      return running;
    },
  };
  return api;
}
