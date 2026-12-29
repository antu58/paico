import { cleanWorkspace } from "./workspaceSync";
import { previewDeviceTools } from "./deviceTools";
import { previewSearch } from "./previewSearch";
import { nodeDisplayName, aliasValidationError } from "./nodeNames";
import { RemoteRequestError } from "./remote";
import { hasPendingCard, needsAttention } from "./attention";
import { publicWorkspace } from "./publicWorkspace";
import { type Action, type Bot, type Task, type TaskActivity, type Collaboration, type Attachment, type AttachmentContext, type SkiffApi, type Session, type Skill, skillScope, type RecommendedSkill, type Workspace, type Message, type ActiveChatStream, type SendMessage, isWorkerCancellation, type AgentKind, type ScheduledTask, type UserProfile, maxLocalFiles, now, uid } from "./models";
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
import { previewAttachmentIds, previewBlobStore, releasePreviewAttachments, type PreviewWorkspace } from "./previewAttachments";
import { attachmentErrorMessage, imageMimeTypes, maxAttachmentBytes, maxMessageAttachments, maxMessageImageBytes } from "./attachments";
import {canonicalAvatarId, jellyImage, ellaAvatarId, mascotAvatars, unusedAvatar} from "./avatars";
import {previewAgentProbes, supportedAgents, supportedLevels} from "./agentModels";
import { previewSeed, previewRecommendedSkills, previewReferenceContent, nextPreviewRun } from "./seed";
import { validWorkspaceAction } from "./workspaceAction";
import { validTopicTitle } from "./topics";
import { canHideEmptyChat, decisionRef, emptySession, isActiveWorker, matchesDecision, matchesWorkspaceAction, sessionWorkers } from "./sessions";
import type { WorkspaceEvent } from "./notifications";
import { executionIntent, previewRoute, memberSummary } from "./bootstrap";
import { currentLanguage } from "../preferences";
import { migratePreviewConnectors, previewConnectors } from "./previewConnectors";
const supportedEngine = (value: string) => supportedAgents.some(({engine}) => engine === value);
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
  return {bot_id:uid("bot"),host_node_id:"node-mac",kind:"member",name,summary,soul,
    avatar:unusedAvatar(state.bots.map(b=>b.avatar)),color:"teal",skill_ids:[]};
}
const taskCode = (n:number) => "T-"+String(n).padStart(3,"0");

/** A fresh Preview shares the production task and confirmation contracts. */
export function previewStage2(lang:"zh"|"en"):PreviewWorkspace {
  const s=previewSeed(lang),zh=lang==="zh",t=(cn:string,en:string)=>zh?cn:en;
  const at="2026-12-06T08:30:00Z", session_id="session-workspace-stage2",bot_id="bot-orange";
  const node=s.nodes.find(n=>n.node_id==="node-mac")!;
  node.alias=t("研发 Mac","Dev Mac");
  const task=(number:number,id:string,title:string,summary:string,status:Task["status"],activities:TaskActivity[]=[]):Task=>({
    id,code:taskCode(number),version:1,epoch:1,bot_id,bot_name:t("开发派派","Dev Pai"),session_id,session_title:t("发布与配置","Release & configuration"),
    title,summary,description:number===1||number===5?"😀飞书 Release 12小时："+title:"",status,activities:activities.map(a=>({...a,task_id:id,activity_id:a.id})),created_at:at,updated_at:at,closed_at:status==="done"?at:null
  });
  const activity=(id:string,activity_type:TaskActivity["activity_type"],summary:string,status:string,fields:Partial<TaskActivity>={}):TaskActivity=>
    ({id,activity_type,summary,status,bot_id,session_id,updated_at:at,...fields});
  const run=activity("worker-stage2","device_run",t("检查导航和响应式布局","Review navigation and responsive layouts"),"running",{node_id:node.node_id,node_name:node.name,node_alias:node.alias});
  const summaryActivity=activity("activity-unlinked","collaboration",t("准备发布摘要","Preparing release summary"),"queued",{task_id:"task-preview-api",activity_id:"activity-unlinked",target_bot_id:"bot-server",target_bot_name:t("负责人","Lead")});
  const tasks=[
    task(1,"task-preview-release",t("发布前界面验收","Release UI review"),t("已完成主要页面检查，正在验证深浅主题。","Main screens reviewed; checking both themes."),"doing",[
      run,activity("activity-review","collaboration",t("正在复核交付范围","Reviewing release scope"),"running",{target_bot_id:"bot-web-manager",target_bot_name:t("负责人","Lead")})]),
    task(2,"task-preview-config",t("更新共享文档技能","Update shared writing skill"),t("等待主人确认技能变更。","Waiting for approval of skill changes."),"needs-you",[
      activity("workspace-stage2-update","needs_you","","needs-you")]),
    task(3,"task-preview-docs",t("整理上线清单","Prepare rollout checklist"),t("汇总界面验收结果。","Collect UI review results."),"todo"),
    task(6,"task-preview-plan",t("安排发布演练","Plan release test"),"","planned"),
    task(4,"task-preview-api",t("核对任务接口","Review task endpoints"),t("等待接口验收资料。","Waiting for API acceptance notes."),"blocked",[summaryActivity]),
    task(7,"task-preview-notes",t("准备变更说明","Draft change notes"),"","planned")];
  const card=(id:string,action:"update_skill"|"delete_skill",target_id:string,name:string,members:string[]):Message=>({
    message_id:id,role:"assistant",content:"",created_at:at,question_card:{kind:"workspace-action",activity_id:id,task_id:action==="update_skill"?"task-preview-config":"task-preview-cleanup",workspace_action:{proposal_id:id,action,target_id,affected_members:members},
      title:t("确认工作台配置","Confirm workspace configuration"),description:`「${name}」`}});
  const skill=s.skills.find(v=>v.skill_id==="skill-docs")!;
  const review=s.skills.find(v=>v.skill_id==="skill-review")!;
  skill.name=t("技术文档","Technical writing");review.name=t("代码审查","Code review");
  const members=[t("研究员","Researcher"),t("负责人","Lead")];
  s.bots=s.bots.map(b=>b.bot_id==="bot-web-manager"?{...b,name:t("负责人","Lead"),skill_ids:[...b.skill_ids,skill.skill_id]}:
    b.bot_id==="bot-server"?{...b,name:t("负责人","Lead")}:b);
  const session:Session={...emptySession(session_id,bot_id,t("发布与配置","Release & configuration")),needs_you:true,updated_at:at,last_message_at:at,
    messages:[{message_id:"workspace-stage2-request",role:"user",content:t("更新发布检查技能。","Update the release checklist skill."),created_at:at},
      card("workspace-stage2-update","update_skill",skill.skill_id,skill.name,members)]};
  const cancelSession:Session={...emptySession("session-workspace-stage2-cancel",bot_id,t("技能清理","Skill cleanup")),needs_you:true,updated_at:at,last_message_at:at,
    messages:[{message_id:"workspace-stage2-cancel-request",role:"user",content:t("移除不再使用的审查技能。","Remove the unused review skill."),created_at:at},card("workspace-stage2-delete","delete_skill",review.skill_id,review.name,[])]};
  tasks.push({...task(8,"task-preview-cleanup",cancelSession.title,"","needs-you",[
    activity("workspace-stage2-delete","needs_you","","needs-you",{session_id:cancelSession.session_id})]),session_id:cancelSession.session_id,session_title:cancelSession.title});
  const collaborations:Collaboration[]=[
    {task_id:"task-preview-release",activity_id:"activity-review",id:"activity-review",kind:"ask",from_bot_id:bot_id,to_bot_id:"bot-web-manager",origin_session_id:session_id,target_session_id:"session-stage2-review",title:t("复核交付范围","Review release scope"),status:"running",progress_note:tasks[0].activities[1].summary},
    {task_id:"task-preview-api",activity_id:"activity-unlinked",id:"activity-unlinked",kind:"delegate",from_bot_id:bot_id,to_bot_id:"bot-server",origin_session_id:session_id,target_session_id:"session-stage2-summary",title:summaryActivity.summary,status:"queued"}
  ];
  const collaborationSessions=collaborations.map(c=>({...emptySession(c.target_session_id,c.to_bot_id,session.title),source_bot_id:bot_id,updated_at:at,last_message_at:at,last_message_preview:c.title}));
  const ownerWorker={worker_id:run.id,session_id,task_id:tasks[0].id,node_id:node.node_id,bot_id,title:tasks[0].title,agent_id:"agent-mac-codex",status:"running" as const,progress:0,progress_known:false,detail:run.summary};
  const layoutWorker=activity("worker-web","device_run",t("梳理前端工作台结构","Review the workspace layout"),"running",{task_id:"task-preview-docs",activity_id:"worker-web",session_id:"session-launch",node_id:node.node_id,node_name:node.name,node_alias:node.alias});
  tasks[2].activities.push(layoutWorker);
  return {...s,task_code_next:11,workers:[...s.workers,ownerWorker],sessions:[...s.sessions,session,cancelSession,...collaborationSessions],collaborations,tasks,
    task_history:[task(5,"task-preview-history",t("完成任务接口接入","Connect task endpoints"),t("接口和数据契约已验证。","API and data contracts verified."),"done")],
  };
}
export function reduceWorkspace(s: Workspace, a: Action, lang: "zh" | "en" = "zh"): Workspace {
  function editableDevice(id:string) {
    const node=s.nodes.find(n=>n.node_id===id);
    if(!node||node.type==="cloud"||node.supports_agents===false)
      throw Error(lang==="zh"?"该设备不支持配置智能体。":"Agent configuration is unavailable on this device.");
    return node;
  }
  const openTasks=s.tasks;
  if ((a.type==="session.delete" && openTasks.some(t=>t.session_id===a.session_id)) ||
      (a.type==="bot.delete" && openTasks.some(t=>t.bot_id===a.bot_id)))
    throw new RemoteRequestError("请先完成或取消仍在推进的任务",409);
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
    case "bot.save": {
      const previous = s.bots.find(b=>b.bot_id===a.bot_id);
      if (!previous) throw Error(lang==="zh"?"派派不存在":"Pai not found");
      const patch=a.patch;
      let bot={...previous};
      if ("add" in patch) {
        const ids = new Set(previous.skill_ids);
        patch.remove.forEach(id=>ids.delete(id));
        patch.add.forEach(id=>ids.add(id));
        bot.skill_ids=[...ids];
      } else if ("avatar" in patch) {
        const photo = jellyImage(patch.avatar, previous.kind==="secretary");
        if (!photo && patch.avatar.startsWith("jelly:")) throw Error(lang==="zh"?"头像无效":"Invalid avatar");
        const avatar = photo ? patch.avatar : canonicalAvatarId(patch.avatar, previous.kind==="secretary");
        if (avatar === ellaAvatarId && previous.kind !== "secretary") throw Error(lang==="zh"?"这是艾拉专属头像":"This avatar is exclusive to Ella");
        if (!photo && previous.avatar !== patch.avatar && avatar !== ellaAvatarId && !mascotAvatars.includes(avatar)) throw Error(lang==="zh"?"请选择其他头像":"Choose another avatar");
        const asset=s.avatar_pool.find(item=>item.id===avatar);
        bot={...bot,avatar,avatar_file_id:asset?.file_id,avatar_filename:asset?.filename};
      } else if ("name" in patch) bot.name=patch.name;
      else bot.summary=patch.summary;
      return {...s,bots:upsert(s.bots,bot,"bot_id"),schedules:s.schedules.map(t=>({
        ...t,creator_bot_name:t.creator_bot_id===bot.bot_id?bot.name:t.creator_bot_name,
        executor_bot_name:t.executor_bot_id===bot.bot_id?bot.name:t.executor_bot_name,
      }))};
    }
    case "bot.delete": {
      const bot=s.bots.find(b=>b.bot_id===a.bot_id);if(!bot)throw Error(lang==="zh"?"派派不存在":"Pai not found");
      if(s.workers.some(w=>w.bot_id===a.bot_id&&(w.status==="running"||w.status==="queued"||w.status==="waiting_user")))throw Error("ACTIVE_WORKERS_EXIST: 仍有任务正在执行，请等待完成或停止后再删除");
      return {...releasePreviewAttachments(s,{bot_id:a.bot_id}),bots:s.bots.filter(b=>b.bot_id!==a.bot_id),sessions:s.sessions.filter(x=>x.bot_id!==a.bot_id),workers:s.workers.filter(x=>x.bot_id!==a.bot_id),schedules:s.schedules.filter(t=>t.executor_bot_id!==a.bot_id).map(t=>t.creator_bot_id===a.bot_id?{...t,creator_bot_id:null}:t)};
    }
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
          x.session_id === a.session_id && (a.through_revision===undefined || a.through_revision===x.revision)
            ? {
                ...x,
                unread_count: 0,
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
                ...(a.patch.needs_you === false ? {needs_you: needsAttention(x.messages)} : {}),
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
    case "task.answer": {
      const session=s.sessions.find(x=>x.messages.some(m=>matchesDecision(m,a)&&m.question_card?.kind==="item-decision"&&m.question_card.version===a.expected_version));
      if (!session) throw new RemoteRequestError("Invalid decision reference",409);
      const messages=session.messages.map(m=>matchesDecision(m,a)?{...m,card_status:a.cancel?"canceled" as const:"confirmed" as const,question_card:{...m.question_card!,decision:a.decision}}:m);
      const next={...s,sessions:s.sessions.map(x=>x===session?{...x,messages,needs_you:needsAttention(messages)}:x)};
      return openTasks.some(t=>t.id===a.task_id)
        ? reduceWorkspace(next,{type:a.cancel?"task.cancel":"task.complete",task_id:a.task_id,expected_version:a.expected_version},lang)
        : next;
    }
    case "pai.decide": throw new RemoteRequestError("Owner session required",409);
    case "approval.answer": {
      const chat=s.sessions.find(x=>x.session_id===a.session_id);
      const card=chat?.messages.find(m=>matchesDecision(m,a)&&m.question_card?.kind==="agent-approval"&&m.question_card.approval_id===a.approval_id&&m.question_card.task_id===a.task_id);
      if(!chat||!card||!(Date.parse(card.question_card?.expires_at??"")>Date.now()))throw new RemoteRequestError("Approval expired",409);
      const status=a.decision==="allow"?"allowed" as const:"denied" as const;
      const messages=chat.messages.map(m=>m===card?{...m,card_status:status}:m);
      const update=(task:Task)=>task.id===a.task_id?{...task,activities:task.activities.map(act=>act.id===a.activity_id?{...act,status}:act)}:task;
      return {...s,tasks:s.tasks.map(update),sessions:s.sessions.map(x=>x===chat?{...chat,messages,needs_you:needsAttention(messages)}:x)};
    }
    case "workspace.action.answer": {
      const session=s.sessions.find(x=>x.session_id===a.session_id);
      const message=session?.messages.find(m=>matchesWorkspaceAction(m,a));
      const card=message?.question_card, proposal=card?.workspace_action;
      if(!session||!proposal||!validWorkspaceAction(card))
        throw new RemoteRequestError("No pending workspace action",409);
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
      return {...next,sessions:next.sessions.map(x=>x===session?{...session,messages,needs_you:needsAttention(messages),updated_at:now()}:x)};
    }
    case "task.create": {
      const title=a.title.trim(),description=a.description.trim(),at=now();
      if(!title||[...title].length>120||[...description].length>8000)throw new RemoteRequestError("Invalid task",400);
      const n=s.task_code_next??1;
      const task:Task={id:uid("task"),code:taskCode(n),title,description,summary:"",version:1,epoch:1,
        status:a.status??"planned",created_at:at,updated_at:at,closed_at:null,activities:[]};
      return {...s,task_code_next:n+1,tasks:[task,...openTasks]};
    }
    case "task.start":
    case "task.reopen": {
      const history=(s as PreviewWorkspace).task_history||[];
      const task=openTasks.find(t=>t.id===a.task_id)||history.find(t=>t.id===a.task_id);
      if(!task)throw new RemoteRequestError("Task not found",404);
      if(a.expected_version!==undefined&&task.version!==a.expected_version)throw new RemoteRequestError("Task changed",409);
      if(a.type==="task.reopen"&&!["done","canceled","doing"].includes(task.status))throw new RemoteRequestError("Task is not closed",409);
      if(a.type==="task.start"&&!["planned","todo","doing"].includes(task.status))throw new RemoteRequestError("Task is not planned",409);
      const summary=a.type==="task.reopen"&&a.summary!==undefined?a.summary.trim():task.summary;
      if([...summary].length>4000)throw new RemoteRequestError("Invalid task summary",400);
      const updated:Task=task.status==="doing"?task:{...task,version:(task.version??0)+1,
        ...(a.type==="task.reopen"?{epoch:(task.epoch??1)+1,completion_note:"",cancel_reason:""}:{}),
        summary,status:"doing",closed_at:null,updated_at:now()};
      const insert=(rows:Task[])=>[updated,...rows.filter(t=>t.id!==task.id)].sort((a,b)=>Date.parse(b.updated_at)-Date.parse(a.updated_at));
      const next:PreviewWorkspace={...s,
        tasks:insert(openTasks),
        task_history:history.filter(t=>t.id!==task.id),
        has_active_workers:task.activities.some(act=>act.activity_type==="device_run"&&["running","queued","waiting_user"].includes(act.status))};
      return next;
    }
    case "task.complete":
    case "task.cancel":
    case "task.edit": {
      const task=openTasks.find(t=>t.id===a.task_id);
      if(!task)throw new RemoteRequestError("Task not found",404);
      if(a.expected_version!==undefined&&task.version!==a.expected_version)throw new RemoteRequestError("Task changed",409);
      const updated:Task={...task,version:(task.version??0)+1,updated_at:now(),...(a.type==="task.edit"?a.patch:{status:a.type==="task.complete"?"done":"canceled",closed_at:now()})};
      const closed=a.type!=="task.edit";
      const has_active_workers=closed&&task.activities.some(act=>act.activity_type==="device_run"&&["running","queued","waiting_user"].includes(act.status));
      const history=(s as PreviewWorkspace).task_history||[];
      const remaining=openTasks.filter(t=>t.id!==task.id);
      const next:PreviewWorkspace={...s,tasks:closed?remaining:[updated,...remaining],
        task_history:closed?[updated,...history]:history,has_active_workers};
      return next;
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
      const needs_you = needsAttention(messages);
      return {...s, workers: s.workers.map(w => w.worker_id === a.worker_id ? {...w, status: canceled ? "canceled" : "completed",
        progress: canceled ? w.progress : 100, progress_known: !canceled, detail: content} : w),
        sessions: s.sessions.map(x => x === session ? {...x, needs_you, status: "idle", updated_at: ts,
          last_message_at: ts, last_message_preview: content, unread_count: x.unread_count + 1,
          messages: [...messages, {message_id: uid("msg"), role: "assistant", content, created_at: ts}]} : x)};
    }
    case "execution.confirm": {
      const session=s.sessions.find(x=>x.session_id===a.session_id),bot=s.bots.find(b=>b.bot_id===session?.bot_id);
      const pending = session?.messages.find(m => matchesDecision(m,a) && m.execution_route);
      const route = pending?.execution_route;
      if(!session||!bot||!session.needs_you||!route)throw Error("无待确认任务");
      if(a.confirm===false)return cancelCard(s,session.session_id,pending!.message_id,"已取消提交任务。");
      const node=a.node_id||route.node_id;
      const ready=previewRoute(s,bot,route.status==="ready" ? route.node_id : node);
      const matches=route.status==="ready"
        ? route.node_id===node && route.engine===ready.engine && route.model===ready.model && route.thinking===ready.thinking
        : route.options?.some(o=>o.id===node && o.online && o.engines.length===1 && o.engines[0]===ready.engine);
      if(ready.status!=="ready" || !matches){
        const replacement = uid("msg");
        const timestamp=now();
        return {...s,sessions:s.sessions.map(x=>x.session_id===session.session_id?{...x,needs_you:true,status:"idle",last_message_at:timestamp,updated_at:timestamp,last_message_preview:ready.message,messages:[...x.messages.map(m=>m===pending?{...m,card_status:"expired" as const}:m),{message_id:replacement,role:"assistant",content:ready.message,created_at:timestamp,execution_route:{...ready,task_id:a.task_id,activity_id:replacement}}]}:x)};
      }
      const timestamp=now(),worker_id=uid("worker");
      const title=session.messages.slice(0,session.messages.indexOf(pending!)).reverse().find(m=>m.role==="user")?.content.trim() || (lang==="zh"?"演示任务":"Demo task");
      return {...s,bots:s.bots.map(b=>b.bot_id===bot.bot_id?{...b,last_node_id:ready.node_id,last_engine:ready.engine as AgentKind}:b),workers:[...s.workers,{worker_id,session_id:session.session_id,bot_id:bot.bot_id,title,agent_id:s.nodes.find(n=>n.node_id===ready.node_id)?.agents.find(a=>a.kind===ready.engine)?.agent_id||"",status:"completed",progress:100,detail:lang==="zh"?"模拟执行":"Simulated run",model:ready.model,thinking:ready.thinking}],sessions:s.sessions.map(x=>x.session_id===session.session_id?{...x,needs_you:needsAttention(x.messages.filter(m => m !== pending)),unread_count:x.unread_count+1,last_message_at:timestamp,updated_at:timestamp,last_message_preview:title.slice(0,160),messages:[...x.messages.map(m=>m===pending?{...m,card_status:"confirmed" as const}:m),{message_id:uid("msg"),role:"assistant",content:"",created_at:timestamp,task_card:{id:worker_id,kind:"request" as const,from_kind:"pai",to_kind:"device",status:"done",created_seq:1,created_at:timestamp,description:title,need_callback:true}}]}:x)};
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
    case "node.work": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if (!node?.owned || node.type==="cloud" || node.ephemeral || !["desktop","server"].includes(node.device_type??""))
        throw Error(lang==="zh"?"设备不可用":"Device unavailable");
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,accepting_work:a.accepting_work}:n)};
    }
    case "node.rename": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if (!node || node.owned===false || node.ephemeral || node.device_type==="browser")
        throw Error(lang==="zh"?"此设备不可修改名称。":"This device cannot be renamed.");
      const invalid=aliasValidationError(a.alias,lang);
      if(invalid)throw Error(invalid);
      const renamed={...node,alias:a.alias.trim()};
      return {...s,nodes:s.nodes.map(n=>n===node?renamed:n)};
    }
    case "node.delete": {
      const node=s.nodes.find(n=>n.node_id===a.node_id);
      if(!node||node.ephemeral||node.device_type==="browser"||node.type==="cloud")throw Error("设备不可删除");
      return {...s,bots:s.bots.map(b=>({...b,...(b.last_node_id===a.node_id?{last_node_id:null,last_engine:null}:{})})),nodes:s.nodes.filter(n=>n.node_id!==a.node_id)};
    }
    case "node.default-worker": {
      const node=editableDevice(a.node_id);
      if(a.engine && !node.agents.some(agent=>agent.kind===a.engine&&agent.enabled))
        throw Error("请选择该设备已启用的 Agent");
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,default_worker_engine:a.engine,worker_selection_required:!a.engine}:n)};
    }
    case "node.agent.enable": {
      const node=editableDevice(a.node_id);
      const existing=node.agents.find(agent=>agent.kind===a.engine);
      const agents=existing?node.agents.map(agent=>agent===existing?{...agent,enabled:a.enabled}:agent):a.enabled?[...node.agents,{agent_id:uid("agent"),kind:a.engine,enabled:true}]:node.agents;
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents}:n)};
    }
    case "node.agent.save": {
      const node=editableDevice(a.node_id);
      const probe=node.agent_probes?.find(p=>p.engine===a.agent.kind);
      const model=probe?.models?.find(m=>m.id===(a.agent.model || probe.default_model));
      if(a.agent.model && !model)throw Error("模型不可用，请重新选择");
      if(a.agent.thinking && !supportedLevels(model).includes(a.agent.thinking))throw Error("该模型不支持此思考强度");
      const agents=upsert(node.agents,a.agent,"agent_id");
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents}:n)};
    }
    case "node.agent.delete": {
      const node=editableDevice(a.node_id);
      const agents=node.agents.filter(x=>x.agent_id!==a.agent_id);
      return {...s,nodes:s.nodes.map(n=>n===node?{...n,agents}:n)};
    }
    case "session.retry": {
      const session=s.sessions.find(x=>x.session_id===a.session_id),message=session?.messages.find(m=>m.message_id===a.message_id&&m.status==="failed");
      if(!session||!message||session.active_turn_id)throw Error("消息不可重试");
      if(message.source?.kind==="collaboration")throw new RemoteRequestError("请通过原协作单重新发送",409);
      const ts=now(),content="本地预览：已重试原消息。";return {...s,sessions:s.sessions.map(x=>x===session?{...x,status:"idle",unread_count:x.unread_count+1,updated_at:ts,last_message_at:ts,last_message_preview:content,messages:[...x.messages.filter(m=>m!==message||m.role==="user").map(m=>m===message?{...m,status:"sent",error:undefined}:m),{message_id:uid("msg"),role:"assistant",reply_to_message_id:message.reply_to_message_id??message.message_id,content,created_at:ts}]}:x)};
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
 const ts=now();return {...s,sessions:s.sessions.map(x=>x.session_id===id?{...x,needs_you:needsAttention(x.messages.filter(m => m.message_id !== messageID)),updated_at:ts,last_message_at:ts,last_message_preview:content,messages:[...x.messages.map(m=>m.message_id===messageID?{...m,card_status:"canceled" as const}:m),{message_id:uid("msg"),role:"assistant",content,created_at:ts}]}:x)};
}
type PreviewIncomingMessage = {botId:string; connectorId:string; externalChatId:string; senderId:string; text:string};
type PreviewApi = SkiffApi & {beforeChunk?(turn:string,offset:number):Promise<void>|void; receivePreviewIM(message: PreviewIncomingMessage): Session};

import { previewMcp } from "./previewMcp";
// No cursor or arbitrary raw response belongs to the synthetic disk format.
const previewFields = new Set<keyof PreviewWorkspace | "preview_format">([
  "account","profile","offline","bots","sessions","workers","collaborations","tasks",
  "has_active_workers","avatar_pool","skills","nodes","schedules","schedule_limits",
  "notifications","created_id","task_code_next",
  "first_chat_receipts","task_receipts","task_history","attachment_drafts",
  "recommended_skill_installs","reset_credits","reset_attempts","preview_format",
]);
function restorePreviewWorkspace(state: PreviewWorkspace) {
  const keys = Object.keys(state) as (keyof PreviewWorkspace)[];
  const known = keys.filter(k => previewFields.has(k));
  return cleanWorkspace(known.length === keys.length ? state :
    Object.fromEntries(known.map(k => [k,state[k]])) as PreviewWorkspace);
}

export function createPreviewApi(
  storage: Pick<Storage, "getItem" | "setItem"> = localStorage,
  delay = 125,
): PreviewApi {
  const listeners = new Set<(event?: WorkspaceEvent) => void>();
  const key = "skiff.preview.v2";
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
    // The offline provider has its own stable Main IDs, independent of sort order.
    const sessions=[...state.sessions];
    for(const {bot_id} of state.bots)if(!sessions.some(s=>s.bot_id===bot_id && s.is_main))
      sessions.push({...emptySession("main-"+bot_id,bot_id,"Main"),is_main:true});
    return publicWorkspace({...state,sessions:sessions.map(s=>{
      const messages=s.messages.map(m=>{
        const card = m.question_card ?? m.execution_route;
        if (!card || card.task_id || card.activity_id || !hasPendingCard(m)) return m;
        const binding = {task_id:"task-"+m.message_id, activity_id:m.message_id};
        return m.question_card ? {...m,question_card:{...m.question_card,...binding}}
          : {...m,execution_route:{...m.execution_route!,...binding}};
      });
      const topic_status=s.is_main || s.connector_kind || s.connector_id ? null : s.topic_status??(s.closed_at?"archived":"active");
      return {...s,is_main:!!s.is_main,topic_status,messages,draft_attachments:(state.attachment_drafts||[]).filter(d=>d.session_id===s.session_id).map(d=>d.attachment)};
    })});
  }
  function load(): PreviewWorkspace {
    try {
      const stored = storage.getItem(key);
      if (stored) {
        const raw = JSON.parse(stored) as PreviewWorkspace;
        if (!Array.isArray(raw.tasks) || raw.bots.some(b=>b.kind!=="member" && b.kind!=="secretary")) return withDrafts(previewStage2(currentLanguage()));
        const migrated = migratePreviewConnectors(raw);
        const restored = restorePreviewWorkspace(migrated);
        // Only the synthetic preview has a persisted workspace. Upgrade before exposing it.
        if (restored !== migrated) {
          storage.setItem(key, JSON.stringify({...restored, preview_format: 3}));
        }
        const {recommended_skill_installs: legacyInstalls, ...state} = publicWorkspace(restored);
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
          profile: state.account
            ? (normalizeUserProfile(state.profile, state.account.user_id) ?? {
                user_id: state.account.user_id,
                avatar_url: null,
                avatar_sha256: null,
                avatar_updated_at: null,
              })
            : state.profile,
          skills:state.skills.map(skill=>skill.scope===undefined ? skill : {...skill,scope:skillScope(skill.scope)}),
          schedules,
          schedule_limits: state.schedule_limits ?? seed.schedule_limits,
          avatar_pool:seed.avatar_pool,
          bots:state.bots.map(b=>({...b,summary:b.summary??memberSummary(b.role_type)})),
          nodes: state.nodes.map((node) => {
            const example = seed.nodes.find((n) => n.node_id === node.node_id);
            const agents = node.type==="cloud" ? [] : node.agents.filter(agent => supportedEngine(agent.kind));
            const selected=node.type!=="cloud" && node.default_worker_engine && supportedEngine(node.default_worker_engine) ? node.default_worker_engine : null;
            return {
              ...example, ...node,
              default_worker_engine:selected,
              worker_selection_required:node.worker_selection_required || !!node.default_worker_engine && !selected,
              agent_probes: node.type==="cloud" ? [] : (node.agent_probes ?? (node.supports_agents ? previewAgentProbes : undefined))?.filter(probe => supportedEngine(probe.engine)),
              agents: agents.map(agent=>{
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
    return withDrafts(seed);
  }
  function save(s: PreviewWorkspace) {
    s = restorePreviewWorkspace(s);
    const refreshActivity=(a:TaskActivity):TaskActivity=>{
      const run=a.activity_type==="device_run"?s.workers.find(w=>w.worker_id===a.id):undefined;
      const collab=a.activity_type==="collaboration"?s.collaborations?.find(c=>c.id===a.id):undefined;
      return {...a,status:run?(run.status==="completed"?"succeeded":run.status):collab?.status||a.status};
    };
    const refreshTask=(t:Task):Task=>({...t,activities:t.activities.map(a=>{
      if(a.activity_type!=="needs_you")return refreshActivity(a);
      const message=s.sessions.find(chat=>chat.session_id===a.session_id)?.messages.find(m=>{
        const bound=decisionRef(m);
        return bound?.task_id===t.id && bound.activity_id===(a.activity_id??a.id);
      });
      return message?.card_status?{...a,status:message.card_status}:a;
    })});
    const first_chat_receipts=s.first_chat_receipts&&Object.fromEntries(Object.entries(s.first_chat_receipts).filter(([id])=>s.sessions.some(row=>row.session_id===id)));
    const next=withDrafts({...s,first_chat_receipts,tasks:s.tasks.map(refreshTask),
      task_history:s.task_history?.map(refreshTask)});
    storage.setItem(key, JSON.stringify({...next, preview_format: 3}));
    return next;
  }
  function resetCardState(nodeId:string,agentId:string) {
    const state=load(), node=state.nodes.find(n=>n.node_id===nodeId);
    const agent=node?.agents.find(a=>(a.record_id||a.agent_id)===agentId&&a.kind==="codex"&&a.enabled);
    if(!node||node.type==="cloud"||!agent) throw Error("CODEX_RESET_UNAVAILABLE");
    const cardKey=JSON.stringify([nodeId,agentId]);
    const stamp=Math.floor(Date.now()/1000);
    const credits=state.reset_credits?.[cardKey]??[1,2].map(i=>({id:"preview-card-"+i,title:null,description:null,status:"available" as const,reset_type:"codexRateLimits" as const,granted_at:stamp-86400*i,expires_at:stamp+86400*(30+i)}));
    return {state,agent,cardKey,credits};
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
        last_message_preview: reply, unread_count: session.unread_count + 1,
        messages: [...session.messages, {message_id: uid("msg"), role:"user", content: task.content, created_at: started},
          {message_id: uid("msg"), role:"assistant", content: reply, created_at: timestamp}]}, "session_id")});
    const event: WorkspaceEvent = {event_id: uid("event"), type:"schedule.updated", user_id: task.user_id,
      resource_type:"schedule", resource_id:id, occurred_at:timestamp, payload:{operation:"update",status:next.status,enabled:next.enabled}};
    for (const listener of listeners) listener(event);
  }
  function checkUpload(state: PreviewWorkspace, file: File, context: AttachmentContext) {
    if (!state.account) throw Error("请先登录");
    if (!file.size || file.size > maxAttachmentBytes) throw Error("单个附件大小须在 20 MB 以内。");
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
  function retireDestination(state:PreviewWorkspace, id:string) {
    for (const bot of state.bots) for (const row of bot.connectors ?? []) {
      if (row.default_topic_id === id) {
        row.default_topic_id = "";
        row.topic_unavailable = true;
      }
    }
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
    const bot=s.bots.find(b=>b.bot_id===session.bot_id);
    const agent=s.nodes.flatMap(n=>n.agents.map(a=>({...a,node:n}))).find(a=>a.agent_id===req.agent_id);
    const pending=session.messages.some(hasPendingCard);
    const route=!pending&&bot?.kind==="member"&&req.dispatch?previewRoute(s,bot,s.nodes.find(n=>content.includes(nodeDisplayName(n))||content.includes(n.name))?.node_id):undefined;
    const zh=currentLanguage()==="zh";
    const response=route?route.message:
      zh?"收到，我会先确认目标和交付范围，再整理需要核对的内容，方便你随时跟进。\n\n**本地预览模式**：当前不会调用真实模型。\n\n"+
      (req.dispatch?"设备："+(agent?nodeDisplayName(agent.node,currentLanguage()):"未选择")+"。":"")+"连接后端后，将在这里实时呈现回复、任务状态与待确认事项。":
      "Got it. I'll review the goals and deliverables, then organize the details that need checking so you can follow along.\n\n**Local preview**: no real model is called.\n\n"+
      (req.dispatch?"Device: "+(agent?nodeDisplayName(agent.node,currentLanguage()):"Not selected")+". ":"")+"Once connected, replies, task progress and confirmations will appear here.";
    let stream:ActiveChatStream={session_id:sessionId,bot_id:session.bot_id,turn_id:turn,seq:0,text:""};
    streams.set(sessionId,stream);
    emit(session,"chat.stream.start",{turn_id:turn,seq:0});
    try {
      for(let i=0;i<response.length;i+=5) {
        if(api.beforeChunk)await api.beforeChunk(turn,i);
        else if(delay)await new Promise(r=>setTimeout(r,delay));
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
        content:response,execution_route:route,created_at:timestamp};
      const updated:Session={...latest,status:backgroundRunning(current,latest)?"running":"idle",active_turn_id:null,
        unread_count:latest.unread_count+1,needs_you:Boolean(route||needsAttention(latest.messages)),updated_at:timestamp,last_message_at:timestamp,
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
        const queued=current.messages.filter(m=>m.status==="queued");
        for (const message of queued) {
          queueInputs.delete(message.message_id);
          await Promise.all((message.attachments??[]).map(a=>blobs.delete(a.id)));
        }
        const updated:Session={...current,status:"idle",updated_at:now(),runtime_activity:undefined,
          messages:current.messages.filter(m=>m.status!=="queued")};
        return publishSession({...stopped,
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
      publishSession(current,updated);
      queueInputs.delete(message.message_id);cancelIntents.delete(message.message_id);
      return drain(session.session_id);
    } catch {
      throw new RemoteRequestError("附件暂时无法清理，请重试取消。",503);
    } finally {canceling.delete(message.message_id);}
  }
  function previewCache(target:Session) {
    const state=load();
    const session=state.sessions.find(s=>s.session_id===target.session_id && s.bot_id===target.bot_id);
    if(!state.account || !session || (!session.is_main && !session.topic_status))throw Error("Invalid chat");
    const files=[...(session.draft_attachments??[]),...session.messages.flatMap(m=>m.attachments??[])].filter(a=>!a.cleared);
    const version=JSON.stringify([state.account.user_id,...files.map(a=>a.id)]);
    return {state,session,files,version};
  }
  const api:PreviewApi = {
    ...previewDeviceTools(id => load().nodes.find(n=>n.node_id===id)?.tools ?? [], (id,tools) => {
      const state=load();
      save({...state,nodes:state.nodes.map(n=>n.node_id===id ? {...n,tools} : n)});
      if (state.account) listeners.forEach(listener=>listener({event_id:uid("event"),type:"node.updated",user_id:state.account!.user_id,
        resource_type:"node",resource_id:id,payload:{},occurred_at:now()}));
    }),
    mode: "preview",
    sessionCache:{
      async get(target){
        const {files,version}=previewCache(target);
        return {size_bytes:files.reduce((sum,a)=>sum+a.size_bytes,0),estimated:false,version};
      },
      async clear(target,expected){
        const {state,session,files,version}=previewCache(target);
        if(session.status==="running")throw new RemoteRequestError("SESSION_CACHE_BUSY",409,undefined,"SESSION_CACHE_BUSY");
        if(version!==expected)throw new RemoteRequestError("SESSION_CACHE_CHANGED",409,undefined,"SESSION_CACHE_CHANGED");
        const messages=session.messages.map(m=>({...m,attachments:m.attachments?.map(a=>({...a,cleared:true,content_url:undefined}))}));
        publishSession(releasePreviewAttachments(state,{session_id:session.session_id}),{...session,messages,draft_attachments:[],updated_at:now()});
        await Promise.all(files.map(file=>blobs.delete(file.id)));
        return {pending:false};
      },
    },
    topics:{
      async list(id,status,limit,offset){
        const rows=load().sessions.filter(s=>s.bot_id===id && !s.deleting_at);
        const main_session=rows.find(s=>s.is_main);
        if(!main_session)throw Error("Missing Main");
        const items=rows.filter(s=>s.topic_status===status).sort((a,b)=>Date.parse(b.last_message_at)-Date.parse(a.last_message_at));
        return {main_session,items:items.slice(offset,offset+limit),has_more:items.length>offset+limit};
      },
      async create(id,title){
        const state=load();
        if(!validTopicTitle(title)||!state.bots.some(b=>b.bot_id===id))throw Error("Invalid topic");
        const row:Session={...emptySession(uid("session"),id,title.trim()),is_main:false,topic_status:"active"};
        publishSession(state,row);
        return row;
      },
      async change(s,status){
        const state=load(),row=state.sessions.find(item=>item.bot_id===s.bot_id && item.session_id===s.session_id);
        if(!row?.topic_status)throw Error("Invalid topic");
        if (status==="archived") retireDestination(state,row.session_id);
        const next={...row,topic_status:status,closed_at:null,updated_at:now()};
        publishSession(state,next);
        return next;
      },
      async proposal(s,id){
        const split=load().sessions.find(row=>row.session_id===s.session_id && row.is_main)?.messages.find(m=>m.message_id===id)?.topic_split;
        if(!split)throw Error("Missing proposal");
        return split;
      },
      async decide(s,id,decision,title){
        const state=load(),main=state.sessions.find(row=>row.session_id===s.session_id && row.is_main);
        const message=main?.messages.find(m=>m.message_id===id);
        const split=message?.topic_split;
        if(!main || !message || !split || split.status!=="pending")throw Error("Missing proposal");
        if(decision==="decline"){
          split.status="declined";publishSession(state,main);
          return {topic_split:split};
        }
        if(!validTopicTitle(title??split.title))throw Error("Invalid title");
        const session:Session={...emptySession(uid("session"),s.bot_id,title?.trim()??split.title),is_main:false,topic_status:"active",
          messages:[{message_id:uid("msg"),role:"assistant",created_at:now(),content:split.context_summary,
            topic_context:{source_session_id:s.session_id,proposal_id:id,context_summary:split.context_summary}}]};
        Object.assign(split,{status:"accepted",session_id:session.session_id,title:session.title});
        publishSession(state,session);
        return {topic_split:split,session};
      },
    },
    mcp: previewMcp(),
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
      const session=state.sessions.find(s=>s.bot_id===botId && s.session_id===channel.default_topic_id && s.topic_status==="active" && !s.deleting_at)
        ?? state.sessions.find(s=>s.bot_id===botId && s.is_main);
      if(!session)throw Error("Missing Main");
      const updated:Session={...session,updated_at:stamp,last_message_at:stamp,last_message_preview:text,
        unread_count:session.unread_count+1,messages:[...session.messages,{message_id:uid("msg"),role:"user",
          content:text,created_at:stamp,source:{kind:"admission",channel:channel.kind}}]};
      publishSession(state,updated);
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
        scope:skillScope(template.scope), tags:[...template.tags], recommended_roles:[...template.recommended_roles],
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
    async taskCards(task,before,_signal,cardId) {
      const cards=new Map<string,import("./models").HandoffCard>();
      for(const session of load().sessions) for(const message of session.messages){
        const card=message.task_card;
        if(card?.task_id===task && (!cardId || card.id===cardId) && (!before || card.created_seq<before)) cards.set(card.id,card);
      }
      return {cards:Array.from(cards.values()).sort((a,b)=>b.created_seq-a.created_seq).slice(0,50)};
    },
    async listWorkspaceTasks(signal, taskId) {
      const state = load();
      signal?.throwIfAborted();
      if (!state.account) throw new RemoteRequestError("Sign in required",401);
      const tasks = [...state.tasks, ...state.task_history ?? []];
      return {tasks:taskId ? tasks.filter(task=>task.id===taskId) : tasks};
    },
    async triggerNodeUpdate(nodeId) {
      const state=load(), node=state.nodes.find(n=>n.node_id===nodeId);
      if(!node?.online||node.type==="cloud"||!node.owned||!node.node_update?.self_update)throw Error("device offline or unavailable");
      node.update_status="checking";
      save(state);listeners.forEach(listener=>listener());
      return {node_id:nodeId,status:"checking"};
    },
    async manageNodeCLI(nodeId,engine,action){
      const state=load(),node=state.nodes.find(n=>n.node_id===nodeId),row=node?.agent_probes?.find(p=>p.engine===engine);
      if(!node?.online||node.type==="cloud"||!row?.managed)throw Error("Device offline");
      if(action==="cancel")delete row.progress;
      else if(action==="logout")Object.assign(row,{available:false,runnable:false,status:"needs_login"});
      else if(action==="uninstall")Object.assign(row,{found:false,available:false,runnable:false,version:undefined,status:"not_installed"});
      else Object.assign(row,{found:true,version:row.latest_version||"1.0.0",status:row.available?"ready":"needs_login"});
      save(state);listeners.forEach(listener=>listener());
    },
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
      const {state,agent,cardKey,credits}=resetCardState(nodeId,agentId);
      const attemptKey=JSON.stringify([cardKey,idempotencyKey]);
      const previous=state.reset_attempts?.[attemptKey];if(previous)return previous;
      const card=creditId?credits.find(c=>c.id===creditId):credits.find(c=>c.status==="available");
      const available=credits.filter(c=>c.status==="available").length;
      if(card?.status==="redeemed")return {outcome:"alreadyRedeemed",available_count:available,credits};
      if(!card||card.status!=="available")return {outcome:"noCredit",available_count:available,credits};
      if(agent.quota?.windows?.length&&agent.quota.windows.every(w=>w.used_percent===0))return {outcome:"nothingToReset",available_count:available,credits};
      const remaining=credits.map(c=>c.id===card.id?{...c,status:"redeemed" as const}:c);
      const quota={scope:"user" as const,updated_at:now(),windows:(agent.quota?.windows??[{name:"5小时窗口",used_percent:0},{name:"7天窗口",used_percent:0}]).map(w=>({...w,used_percent:0}))};
      const result={outcome:"reset" as const,available_count:available-1,credits:remaining,quota};
      save({...state,reset_credits:{...state.reset_credits,[cardKey]:remaining},reset_attempts:{...state.reset_attempts,[attemptKey]:result},nodes:state.nodes.map(n=>n.node_id===nodeId?{...n,agents:n.agents.map(a=>a.agent_id===agent.agent_id?{...a,quota}:a)}:n)});
      listeners.forEach(listener=>listener());
      return result;
    },
    subscribe(_userId,signal,onChange) {
      // Browser tabs share the preview workspace through storage events, not polling.
      return new Promise<void>(resolve=>{
        if (signal.aborted || typeof window==="undefined") {resolve();return;}
        const changed=(event:StorageEvent)=>{if(event.key===key)onChange();};
        listeners.add(onChange);
        window.addEventListener("storage",changed);
        signal.addEventListener("abort",()=>{
          listeners.delete(onChange);
          window.removeEventListener("storage",changed);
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
        api.mcp=previewMcp();
        prepared.clear();
        await clearUserAvatarCache();
      }
      if(action.type==="bot.delete"){
        for(const [id,row] of prepared)if(row.session.bot_id===action.bot_id)prepared.delete(id);
      }
      if(action.type==="session.stop"||action.type==="session.queue.cancel"||action.type==="session.queue.interrupt")return mutateQueue(action);
      const previous={...load(),created_id:undefined};
      if((action.type==="session.close" || action.type==="session.delete") &&
        previous.sessions.some(s=>s.session_id===action.session_id && s.is_main))throw Error("MAIN_SESSION_FIXED");
      if(action.type==="task.create" && action.client_request_id) {
        const key=JSON.stringify([previous.account?.user_id,action.client_request_id]);
        const body=JSON.stringify([action.title,action.description,action.status??"planned"]);
        const saved=previous.task_receipts?.[key];
        if(saved===body)return previous;
        if(saved)throw new RemoteRequestError("Task request changed",409);
        previous.task_receipts={...previous.task_receipts,[key]:body};
      }
      let reduced:PreviewWorkspace;
      try{reduced=reduceWorkspace({...previous,has_active_workers:undefined},action,currentLanguage());}
      catch(e){
        if(action.type==="workspace.action.answer"&&e instanceof RemoteRequestError&&e.responseStatus==="expired"){
          save({...previous,sessions:previous.sessions.map(chat=>{
            if(chat.session_id!==action.session_id)return chat;
            const messages=chat.messages.map(m=>matchesWorkspaceAction(m,action)?{...m,card_status:"expired" as const}:m);
            return {...chat,messages,needs_you:needsAttention(messages)};
          })});listeners.forEach(listener=>listener());
        }
        throw e;
      }
      const {has_active_workers,...durable}=reduced;
      if (action.type==="session.delete") retireDestination(durable,action.session_id);
      const updated=save(durable);
      if(updated.account&&(action.type.startsWith("task.")||action.type==="workspace.action.answer")){
        const task=action.type==="task.create"?updated.tasks?.[0]:"task_id" in action?
          (updated.tasks?.find(t=>t.id===action.task_id)??updated.task_history?.find(t=>t.id===action.task_id)):undefined;
        const event:WorkspaceEvent={event_id:uid("event"),type:action.type.startsWith("task.")?"task.updated":"question.updated",
          resource_type:task?"task":"session",resource_id:task?.id??("session_id" in action?action.session_id:""),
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
        return {...s,messages,needs_you:needsAttention(messages)};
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
        linked.flatMap(session=>session.messages).find(m=>m.task_card?.id===workerId)?.task_card;
      if (!worker) throw Error("Task not found");
      if (!["pending","queued","running","waiting_user"].includes(worker.status)) return;

      const timestamp = now();
      const workers = state.workers.map(w => w.worker_id === workerId
        ? {...w, status: "canceled" as const, progress_known: false, detail: ""} : w);
      const sessions = state.sessions.map(session => {
        if (!linked.includes(session)) return session;
        const messages = session.messages.map(message => ({
          ...message,
          ...(message.task_card?.id===workerId ? {task_card:{...message.task_card,status:"canceled",phase:"canceled"}} : {}),
          ...(!message.card_status && message.question_card?.kind === "worker-decision" &&
            message.question_card.worker_decision?.worker_id === workerId ? {card_status: "canceled" as const} : {}),
        }));
        const updated = {...session, messages};
        const active = sessionWorkers(updated, workers).some(w => isActiveWorker(w.status));
        const needs_you = needsAttention(messages);
        return {...updated, status: active || messages.some(m => m.status === "sending") ? "running" as const : "idle" as const,
          needs_you, updated_at: timestamp};
      });
      save({...state, workers, sessions});
      const event: WorkspaceEvent = {event_id: uid("event"), type: "worker.updated", user_id: state.account.user_id,
        resource_type: "worker", resource_id: workerId, occurred_at: timestamp,
        payload: linked.length ? {session_id: linked[0].session_id} : {}};
      for (const listener of listeners) listener(event);
    },
    async generateChatSessionTitle(session,signal) {
      signal.throwIfAborted();
      const message=session.messages.filter(m=>m.role==="user" && m.content.trim()).at(-1);
      if(!message)throw new RemoteRequestError("Not enough context",422,undefined,"INSUFFICIENT_CONTEXT");
      return Array.from(message.content.trim()).slice(0,32).join("");
    },
    async updateChatSession(session,title,signal) {
      signal.throwIfAborted();
      const state=load(), current=state.sessions.find(s=>s.session_id===session.session_id && s.bot_id===session.bot_id);
      if(!current || current.is_main || current.topic_status==="archived" || current.title!==session.title || current.deleting_at)throw Error("Chat changed");
      const updated={...current,title,updated_at:now()};
      publishSession(state,updated);
      return updated;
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
    async uploadAttachment(file, context = {}) {
      const existing=context.client_upload_id&&load().attachment_drafts?.find(d=>d.session_id===context.session_id&&d.client_upload_id===context.client_upload_id);if(existing)return existing.attachment;
      checkUpload(load(),file,context);
      const id=uid("attachment");
      const mime_type=file.type||"application/octet-stream";
      const attachment: Attachment={id,filename:file.name,mime_type,size_bytes:file.size,kind:imageMimeTypes.has(mime_type)?"image":"file",content_url:`/api/v1/attachments/${id}/content`};
      await blobs.put(id,file);
      try {
        const s=load();checkUpload(s,file,context);
        const session=s.sessions.find(row=>row.session_id===context.session_id)||reserved(s,context.session_id!);
        const updated=save({...s,sessions:session?upsert(s.sessions,session,"session_id"):s.sessions,attachment_drafts:[...(s.attachment_drafts||[]),{...context,attachment}]});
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
        !s.tasks?.some(t=>t.session_id===session.session_id);
      if(hide&&s.account)prepared.set(session.session_id,{account:s.account.user_id,session:{...session,draft_attachments:[]}});
      save({...s,sessions:hide?s.sessions.filter(row=>row!==session):s.sessions,attachment_drafts:remaining});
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
      const agent = s.nodes
        .flatMap((n) => n.agents.map((a) => ({ ...a, node: n })))
        .find((a) => a.agent_id === req.agent_id && a.enabled && a.node.online);
      const bot = s.bots.find(b => b.bot_id === session.bot_id);
      if(req.agent_id&&!agent&&!req.dispatch&&!executionIntent(req.content)&&bot?.kind!=="secretary")throw Error("该工作 Agent 不在线，请重新选择");
      const queued=req.delivery==="enqueue"||Boolean(req.new_session_id)||req.delivery!=="interrupt"&&(Boolean(session.active_turn_id)||session.messages.some(m=>m.status==="queued"));
      const state=req.delivery==="interrupt"&&!req.new_session_id?stopTurn(s,session):s;
      const latest=state.sessions.find(x=>x.session_id===session.session_id)!;
      const startedAt=now(), preview=req.content.trim()||attachments[0]?.filename||localFiles[0]?.name||"附件";
      const message:Message={message_id:uid("msg"),role:"user",client_message_id:req.client_message_id,content:req.content,status:"queued",awaiting_claim:Boolean(req.new_session_id),turn_id:null,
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
