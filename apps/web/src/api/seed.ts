import { ellaAvatarId, mascotAvatars } from "./avatars";
import { previewGithub } from "./deviceTools";
import { previewAgentProbes } from "./agentModels";
import { defaultCloudQuotaBytes } from "./cloudStorage";
import type { PreviewWorkspace } from "./previewAttachments";
import { defaultScheduleLimits, type AgentQuota, type Message, type ProjectActiveTask, type RecommendedSkill, type ScheduledTask, type Session, type WorkerDecisionCard } from "./models";
import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex, utf8ToBytes } from "@noble/hashes/utils";
import { emptySession } from "./sessions";
const gib = (n:number) => n * 1024 ** 3;
const resetIn = (hours:number) => new Date(Date.now()+hours*60*60*1000).toISOString();
const agyQuota = (scope:"shared"|"user"):AgentQuota => ({scope,windows:[
  {group:"Gemini Models",name:"7天窗口",used_percent:11,resets_at:resetIn(6*24+8)},
  {group:"Gemini Models",name:"5小时窗口",used_percent:4,resets_at:resetIn(3+25/60)},
  {group:"Claude and GPT models",name:"7天窗口",used_percent:0,resets_at:resetIn(6*24+6)},
  {group:"Claude and GPT models",name:"5小时窗口",used_percent:0},
]});
// The preview's daily example runs at 09:00 Asia/Shanghai (01:00 UTC).
export function nextPreviewRun(task: ScheduledTask, date = new Date()): string | null {
  if (task.schedule_kind === "once") return task.run_at;
  if (task.schedule_kind === "interval") return new Date(date.getTime() + task.interval_seconds * 1000).toISOString();
  const next = new Date(date);
  next.setUTCHours(1, 0, 0, 0);
  if (next <= date) next.setUTCDate(next.getUTCDate() + 1);
  return next.toISOString();
}
const developerName = (lang: "zh" | "en") => lang === "zh" ? "开发派派" : "Dev Pai";
function previewSchedules(lang: "zh" | "en"): ScheduledTask[] {
  const base: ScheduledTask = {
    id: "schedule-daily", user_id: "user-owner", creator_bot_id: "bot-secretary",
    creator_bot_name: "艾拉", executor_bot_id: "bot-server", executor_bot_name: "项目经理",
    session_id: "session-schedule-daily", schedule_kind: "cron", cron_expr: "0 9 * * *",
    interval_seconds: 0, timezone: "Asia/Shanghai", run_at: null,
    content: "汇总项目进度与待办事项，发送每日简报",
    enabled: true, status: "active", next_run_at: null, last_run_at: "2026-12-06T01:00:00Z",
    last_run_status: "succeeded", last_error: "", consecutive_failures: 0,
    running_at: null, created_at: "2026-12-04T01:00:00Z", updated_at: "2026-12-06T01:00:00Z",
  };
  return [
    {...base, next_run_at: nextPreviewRun(base)},
    {...base, id: "schedule-research", executor_bot_id: "bot-research", executor_bot_name: "研究员",
      session_id: null, schedule_kind: "interval", cron_expr: "", interval_seconds: 43200,
      content: "整理近期行业动态与重要研究资料", enabled: false, status: "paused",
      last_run_status: "failed", last_error: "模型服务暂时不可用 / Model service unavailable", consecutive_failures: 3},
    {...base, id: "schedule-review", creator_bot_id: "bot-orange", creator_bot_name: developerName(lang),
      executor_bot_id: "bot-orange", executor_bot_name: developerName(lang), session_id: null,
      schedule_kind: "once", cron_expr: "", run_at: "2026-12-06T02:00:00Z",
      content: "检查本周迭代的交付清单", enabled: false, status: "completed",
      last_run_at: "2026-12-06T02:00:00Z", updated_at: "2026-12-06T02:00:00Z"},
  ];
}
function previewDecisionSessions(lang: "zh" | "en"): Session[] {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const permission: WorkerDecisionCard = {
    worker_id: "worker-preview-permission", question_id: "preview-permission",
    kind: "permission", node_id: "node-mac", node_name: "MacBook Pro",
    title: t("无法读取项目文档", "Cannot read project documents"),
    summary: t("本机系统尚未授予派派协作访问该文件夹的权限，任务已暂停。", "PaiCo does not have system permission to access this folder. The task is paused."),
    blocked_path: "/Users/demo/Documents/Skiff/Project Notes",
    guide: t("在 Mac 的系统设置 → 隐私与安全性 → 文件与文件夹中检查派派协作的「文稿」访问权限，然后重试。", "On your Mac, check PaiCo’s Documents access in System Settings → Privacy & Security → Files and Folders, then retry."),
    options: [
      {id: "retry", label: t("已放行，重试", "Access granted, retry"), style: "primary"},
      {id: "cancel", label: t("取消任务", "Cancel task"), style: "danger"},
    ],
  };
  const decision: WorkerDecisionCard = {
    worker_id: "worker-preview-decision", question_id: "preview-decision",
    kind: "decision", node_id: "node-mac", node_name: "MacBook Pro",
    title: t("选择文档整理方式", "Choose how to organize the documents"),
    summary: t("发现多份内容相近的笔记。是合并为一份摘要，还是保留各自的原始结构？", "Several notes cover similar topics. Merge them into one summary, or preserve their original structure?"),
    options: [
      {id: "merge", label: t("合并摘要", "Merge summaries"), style: "primary"},
      {id: "keep", label: t("保留原结构", "Keep structure"), style: "secondary"},
      {id: "cancel", label: t("取消任务", "Cancel task"), style: "danger"},
    ],
    allow_custom_input: true,
  };
  const timestamp = "2026-12-04T08:00:00Z";
  return [permission, decision].map(card => {
    const title = card.kind === "permission" ? t("文档访问权限", "Document access") : t("文档整理方案", "Document organization");
    const request = card.kind === "permission" ? t("请读取项目笔记并整理摘要。", "Read the project notes and prepare a summary.") : t("请整理项目中的笔记。", "Organize the project notes.");
    return {
      ...emptySession("session-" + card.question_id, "bot-orange", title),
      chat_engine: "codex",
      needs_you: true, updated_at: timestamp, last_message_at: timestamp, last_message_preview: card.title,
      messages: [
        {message_id: card.question_id + "-user", role: "user", content: request, created_at: timestamp},
        {message_id: card.question_id + "-card", role: "assistant", content: "", created_at: timestamp,
          question_card: {kind: "worker-decision", task_id: "task-" + card.question_id, activity_id: card.question_id + "-card", worker_decision: card}},
      ],
    };
  });
}
// Search fixtures share the existing workspace and transcript, so clicking a
// hit always opens real preview data rather than a separate mock message.
function previewSearchSessions(): Session[] {
  const make = (id: string, botId: string, title: string, ageHours: number, content: string, channel?: "feishu" | "wechat" | "webhook", closed = false): Session => {
    const timestamp = resetIn(-ageHours);
    const messages: Message[] = [
      {message_id: id + "-user", role: "user", content, created_at: resetIn(-ageHours - 1)},
      ...Array.from({length: 8}, (_, i): Message => ({message_id: id + "-reply-" + i, role: i % 2 ? "user" : "assistant",
        content: i % 2 ? "已记录，继续确认下一项。 / Noted, let's check the next item." : "已整理本次会议的行动清单和验收记录。 / Action items and acceptance notes are ready.",
        created_at: new Date(Date.parse(timestamp) - (8 - i) * 60000).toISOString()})),
    ];
    return {...emptySession(id, botId, title), chat_engine: "codex", updated_at: timestamp, last_message_at: timestamp,
      last_message_preview: messages.at(-1)!.content, ...(channel ? {connector_kind: channel, connector_id: "connector-feishu", external_chat_id: id} : {}),
      ...(closed ? {closed_at: resetIn(-ageHours + 1)} : {}), messages};
  };
  return [
    make("session-search-recent", "bot-research", "Release 研究记录", 1, "😀飞书 Release 12小时：发布前核对研究资料和行动清单。"),
    make("session-search-history", "bot-research", "飞书 Release 历史讨论", 72, "😀飞书 Release 12小时：请回看历史发布计划与验收记录。"),
    make("session-search-closed", "bot-orange", "飞书 Release 已归档", 96, "😀飞书 Release 12小时：已确认连接器会话的原始结论。", "feishu", true),
  ];
}

// A separate public catalog: nothing here is mounted until the user copies it.
export function previewRecommendedSkills(lang: "zh" | "en" = "zh"): RecommendedSkill[] {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const hash = (value: string) => bytesToHex(sha256(utf8ToBytes(value)));
  const specs = [
    {slug:"paico-design", description:t("统一界面风格，打磨深浅主题、布局和交互细节。","Design consistent interfaces with polished themes, layouts, and interactions."), tags:["设计","UI","通用"], roles:["design","developer"], refs:["layout.md","themes.md"], body:t("沿用项目的设计规范，使用克制的配色与细描边。验证深浅主题和不同屏幕尺寸。","Follow the project design system. Use restrained colors and subtle borders; verify both themes and viewport sizes.")},
    {slug:"okf-generate", description:t("用结构化格式维护清晰、可追溯的项目文档。","Maintain structured, traceable project documentation."), tags:["文档","开发","通用"], roles:["developer","product"], refs:["format.md"], body:t("记录来源、状态与验证依据，维护概念索引。","Record sources, status, and verification evidence; maintain the concept index.")},
    {slug:"okf-consume", description:t("从项目知识库查找信息，并核对来源与可信度。","Find information in project knowledge bases and check its provenance."), tags:["文档","通用"], roles:["general"], refs:["reading.md"], body:t("根据问题查找相关概念，引用来源并标明时效与可信度。","Find relevant concepts, cite sources, and report freshness and confidence.")},
    {slug:"okf-audit", description:t("检查文档与实际实现的一致性，清理过时内容。","Check documentation against the implementation and remove stale information."), tags:["文档","审查","开发"], roles:["developer","qa"], refs:[], body:t("对照实现核对文档描述，记录实际差异，保留重要约束。","Compare documentation with implementation, record discrepancies, and preserve important constraints.")},
    {slug:"ui-auto-test", description:t("自动验证关键界面交互，并通过真实截图复核。","Automate key UI interactions and review real screenshots."), tags:["测试","自动化","UI"], roles:["qa","developer"], refs:["web.md","checklist.md"], body:t("隔离测试数据，覆盖关键交互和主题，逐张检查截图。","Isolate test data, cover key interactions and themes, and inspect each screenshot.")},
    {slug:"flow-closure-audit", description:t("逐页核对业务流程，定位遗漏状态与反馈断点。","Review business flows page by page to find missing states and feedback gaps."), tags:["测试","审查","通用"], roles:["qa","product"], refs:["checklist.md"], body:t("从实际操作出发核对流程，记录可复现的问题与验证依据。","Verify flows through real interactions and record reproducible problems and evidence.")},
  ];
  return specs.map(spec => {
    const content = `# ${spec.slug}\n\n${spec.body}`;
    const references = spec.refs.map(path => {
      const text = `# ${path}\n\n${spec.body}`;
      return {path:"references/"+path, size:utf8ToBytes(text).length, content_hash:hash(text)};
    });
    return {id:"recommended-"+spec.slug, slug:spec.slug, name:spec.slug, description:spec.description,
      scope:"both", tags:spec.tags, recommended_roles:spec.roles, content,
      content_hash:hash(content), reference_count:references.length, references, installed:false};
  });
}
export function previewReferenceContent(reference: {path: string; content_hash: string}): string | undefined {
  for (const lang of ["zh", "en"] as const) {
    for (const skill of previewRecommendedSkills(lang)) {
      if (skill.references?.some(ref => ref.path === reference.path && ref.content_hash === reference.content_hash)) {
        return `# ${reference.path.split("/").at(-1)}\n\n${skill.content?.split("\n\n").slice(1).join("\n\n") || ""}`;
      }
    }
  }
}
function releaseTask(lang: "zh" | "en"): ProjectActiveTask {
  const zh = lang === "zh";
  return {
    worker_id: "worker-web", project_id: "project-web", project_code: "P-003", project_name: "PaiCo Web",
    bot_id: "bot-orange", bot_name: developerName(lang), node_id: "node-cloud", node_name: zh ? "派派引擎" : "Pai Engine",
    session_id: "session-launch", session_title: "派派协作 MVP 产品计划", status: "running",
    title: zh ? "梳理前端工作台结构" : "Review the workspace layout",
    description: zh ? "整理各页面的导航与交互。" : "Review navigation and interactions across pages.",
    created_at: "2026-12-05T13:25:00Z", updated_at: "2026-12-05T13:26:00Z", started_at: "2026-12-05T13:25:00Z",
  };
}
function directedMessages(lang: "zh" | "en", status: "queued" | "sent"): Message[] {
  const zh = lang === "zh";
  const reference = {project_id:"project-web", worker_id:"worker-web"};
  return [
    {message_id:"release-collaboration", role:"user", status, content:zh ? "请把键盘导航也纳入检查。" : "Please check keyboard navigation as well.",
      source:{kind:"collaboration", channel:"session", session_id:"session-schedule-daily", bot_id:"bot-server",
        bot_name:zh ? "项目经理" : "Project lead", collaboration_id:"release-review", ...reference}, created_at:"2026-12-05T13:28:00Z"},
    {message_id:"release-forward", role:"user", status, content:zh ? "设计评审补充了窄屏布局，请一起核对。" : "Design review added a narrow layout. Please check it too.",
      source:{kind:"forward", channel:"feishu", session_id:"session-launch", bot_id:"bot-orange", ...reference}, created_at:"2026-12-05T13:29:00Z"},
  ];
}
export const previewSeed = (lang: "zh" | "en" = "zh"): PreviewWorkspace => ({
  default_upload_node_id: "cloud",
  account: {
    user_id: "user-owner",
    name: developerName(lang),
    email: "preview@skiff.local",
  },
  profile: {
    user_id: "user-owner",
    avatar_url: null,
    avatar_sha256: null,
    avatar_updated_at: null,
  },
  attachment_drafts: [],
  project_code_next:4,group_code_next:2,
  schedules: previewSchedules(lang),
  schedule_limits: defaultScheduleLimits,
  bots: [
    {
      bot_id: "bot-orange",
      project_id: null, kind: "project",role_kind:"member",role_type:"developer",
      name: developerName(lang),
      summary:"负责技术方案、功能开发与代码质量",
      avatar: "mascot:cat",
      color: "orange",
      soul: lang === "zh" ? "# 开发派派\n\n我专注产品与研发。我会拆解任务，遇到重要决策先和你确认。" : "# Dev Pai\n\nI work on product design and development. I break down tasks and check with you before making important decisions.",
      memory:
        "# MEMORY.md\n\n· 优先遵循项目内的 AGENTS.md。\n· 重要决策需要负责人确认。\n· 在项目关联设备开展工作。",
      model: "默认模型",
      thinking: "medium",
      default_agent_id: "agent-cloud-codex",
      skill_ids: ["skill-review", "skill-docs"],
      connectors: [
        {id:"connector-feishu", bot_id:"bot-orange", name:lang === "zh" ? "研发群" : "Engineering", kind:"feishu", enabled:true, configured:true, status:"connected",
          config:{app_id:"cli_preview", has_app_secret:true, allowed_senders:[]}},
        {id:"connector-wecom", bot_id:"bot-orange", name:lang === "zh" ? "客户服务" : "Customer support", kind:"wechat", enabled:false, configured:true, status:"disabled",
          config:{bot_id:"support-preview", has_secret:true, allowed_senders:[]}},
        {id:"connector-hook", bot_id:"bot-orange", name:lang === "zh" ? "项目事件" : "Project events", kind:"webhook", enabled:true, configured:true, status:"configured",
          trust_mode:"require_approval", config:{inbound_enabled:true, outbound_enabled:false, adapter:"github", session_mode:"reuse", rate_limit_per_hour:60,
            inbound_url:"https://preview.invalid/api/v1/webhooks/inbound/wh_project", public_id:"wh_project", inbound_secret_hint:"••••demo"},
          deliveries:[{id:"delivery-preview", event_key:"issue-18", session_id:"session-architecture", status:"succeeded", signature_valid:true, is_sample:false,
            payload_preview:"Issue #18", error_message:"", created_at:"2026-12-04T09:00:00Z"}]},
      ],
    },
    {
      bot_id: "bot-research",
      project_id: null, kind: "project",role_kind:"member",role_type:"general",
      name: "研究员",summary:"收集研究资料，分析并总结重要发现",
      avatar: "mascot:scallop",
      color: "purple",
      soul: "# 研究员\n\n严谨地收集资料，清晰总结。",
      memory: "# MEMORY.md\n\n暂无记录。",
      model: "默认模型",
      thinking: "low",
      default_agent_id: "agent-cloud-codex",
      skill_ids: ["skill-docs"],
    },
    {bot_id:"bot-secretary",project_id:null,kind:"secretary",is_protected:true,role_type:"secretary",name:"艾拉",summary:"协助安排个人事务、创建项目并协调派派之间的协作",avatar:ellaAvatarId,color:"teal",soul:"你的个人工作台总入口",memory:"# 个人工作台",model:"默认模型",thinking:"medium",default_agent_id:"agent-cloud-codex",skill_ids:[]},
    {bot_id:"bot-server",project_id:null,kind:"project",is_protected:false,role_kind:"member",role_type:"project_manager",name:"项目经理",summary:"负责项目目标、计划、进度与派派协作",avatar:"mascot:seraph",color:"teal",soul:"管理服务端项目",memory:"# 项目背景：Go 云端大脑与业务服务",model:"默认模型",thinking:"medium",default_agent_id:"agent-cloud-codex",skill_ids:[]},
    ...["web","notes"].map(project=>({bot_id:"bot-"+project+"-manager",project_id:null,kind:"project" as const,role_kind:"member",role_type:"project_manager",is_protected:false,name:"项目经理",summary:"负责项目目标、计划、进度与派派协作",avatar:"mascot:seraph",color:"teal",soul:"管理项目",memory:"# 项目管理："+project,model:"默认模型",thinking:"medium",default_agent_id:"agent-cloud-codex",skill_ids:[]})),
  ],
  // The secretary is always pinned above project groups.
  sessions: [
    {
      session_id: "session-launch",
      connector_kind:"feishu", connector_id:"connector-feishu", external_chat_id:"engineering-preview",
      chat_engine: "codex",
      bot_id: "bot-orange",
      title: "派派协作 MVP 产品计划",
      updated_at: "2026-12-05T13:25:00Z",
      last_message_at: "2026-12-05T13:25:00Z",
      last_message_preview: "好的，我先按三条主线拆解一期范围。",
      status: "idle",
      unread_count: 1,
      has_unread: true,
      needs_you: true,
      messages: [
        {
          message_id: "m1",
          role: "user",
          content: "帮我梳理派派协作一期 MVP 的开发计划，并把待确认的事项列出来。",
          created_at: "2026-12-05T13:20:00Z",
        },
        {
          message_id: "m-worker-web", role: "assistant", content: "", worker_ids: ["worker-web"],
          created_at: "2026-12-05T13:24:00Z",
        },
        {
          message_id: "m2",
          role: "assistant",
          content:
            "好的，我先按 **云端、设备、客户端** 三条主线拆解一期范围。\n\n### 一期交付重点\n\n- **云端大脑**：统一派派、Skill 与项目权限，派派引擎可连接外部智能体。\n- **设备**：接入本机 Agent，按项目关联设备执行。\n- **多端体验**：Web 与桌面端共享界面，手机随时确认任务。\n\n请先确认一期范围，我会据此细化开发计划。",
          thinking:
            "先以已确认的产品边界为准，按独立模块拆解。交互设计需要负责人确认后再推进。",
          item_ids: ["item-scope"],
          created_at: "2026-12-05T13:25:00Z",
        },
      ],
    },
    {
      session_id: "session-architecture",
      connector_kind:"webhook", connector_id:"connector-hook",
      chat_engine: null,
      bot_id: "bot-orange",
      title: "架构与技术选型",
      updated_at: "2026-12-04T09:00:00Z",
      last_message_at: "2026-12-04T09:00:00Z",
      last_message_preview: "",
      status: "idle",
      unread_count: 0,
      has_unread: false,
      needs_you: false,
      messages: [],
    },
    {
      session_id: "session-research",
      chat_engine: null,
      bot_id: "bot-research",
      title: "日常调研",
      updated_at: "2026-12-05T08:00:00Z",
      last_message_at: "2026-12-05T08:00:00Z",
      last_message_preview: "",
      status: "idle",
      unread_count: 0,
      has_unread: false,
      needs_you: false,
      messages: [],
    },
    {
      session_id: "session-schedule-daily",
      chat_engine: "codex",
      bot_id: "bot-server",
      title: "每日项目简报",
      updated_at: "2026-12-06T01:00:00Z",
      last_message_at: "2026-12-06T01:00:00Z",
      last_message_preview: "今日项目进度已整理。",
      status: "idle",
      unread_count: 0,
      has_unread: false,
      needs_you: false,
      messages: [
        {message_id:"schedule-daily-user",role:"user",content:"汇总项目进度与待办事项，发送每日简报",created_at:"2026-12-06T01:00:00Z"},
        {message_id:"schedule-daily-reply",role:"assistant",content:"今日项目进度已整理。请关注迭代交付和待确认事项。",created_at:"2026-12-06T01:00:00Z"},
      ],
    },
    {...emptySession("session-release-notes", "bot-orange", lang === "zh" ? "发布前检查" : "Release checks"),
      last_message_at:"2026-12-05T13:29:00Z", updated_at:"2026-12-05T13:29:00Z", last_message_preview:directedMessages(lang, "sent")[1].content,
      messages:directedMessages(lang, "sent")},
    ...previewDecisionSessions(lang),
    ...previewSearchSessions(),
  ],
  workers: [
    {
      worker_id: "worker-web",
      bot_id: "bot-orange",
      title: "梳理前端工作台结构",
      agent_id: "agent-cloud-codex",
      status: "running",
      progress: 65,
      detail: "正在整理页面模块与交互骨架",
    },
    ...previewDecisionSessions(lang).map(session => ({
      worker_id: session.messages[1].question_card!.worker_decision!.worker_id,
      bot_id: session.bot_id, agent_id: "agent-mac-codex", title: session.title,
      status: "waiting_user" as const, progress: 0, detail: "", progress_known: false,
    })),
  ],
  items: [
    {
      item_id: "item-scope", code:"T-008",
      title: "确认一期交付范围",
      description:
        "首期以 Web + 手机 PWA + Electron 桌面壳为主，暂不接入其他即时通讯平台。是否按此范围推进？",
      bot_id: "bot-orange",
      status: "needs-you",
      options: ["确认，按计划推进", "需要调整"],
      comments: [
        {
          author: developerName(lang),
          text: "等待负责人确认后继续推进。",
          at: "2026-12-05T13:25:00Z",
        },
      ],
    },
    {
      item_id: "item-ui", code:"T-009",
      title: "整理工作台交互骨架",
      description: "按六个主入口整理桌面与移动端界面。",
      bot_id: "bot-orange",
      status: "in-progress",
      options: [],
      comments: [],
    },
    {
      item_id: "item-foundation", code:"T-010",
      title: "完成技术选型",
      description: "确定 Web + Electron + Go 的技术架构。",
      bot_id: "bot-orange",
      status: "completed",
      options: [],
      comments: [],
    },
  ],
  groups: [{group_id:"group-search",code:"PG-001",name:"发布项目组",description:"发布协作记录",project_ids:[],
    created_at:"2026-12-03T10:00:00Z",updated_at:"2026-12-05T10:00:00Z",direct_bot_ids:["bot-orange"],bot_ids:["bot-orange"],
    context_note:"😀飞书 Release：发布记录与共享档案。"}],
  avatar_pool:[...mascotAvatars,ellaAvatarId].map(id=>({id,file_id:"",filename:"",protected:true,...(id===ellaAvatarId?{exclusive_to:"ella"}:{})})),
  projects: [
    {
      project_id: "project-web",code:"P-003",created_at:"2026-12-05T10:00:00Z",
      name: "PaiCo Web",
      active_tasks: [releaseTask(lang)],
      description: "派派协作统一 Web、PWA 与 Electron 客户端。",
      node_ids: [],
      bot_ids: ["bot-web-manager","bot-orange"],
    },
    {
      project_id: "project-server",code:"P-002",created_at:"2026-12-04T10:00:00Z",
      name: "PaiCo Server",
      description: "Go 云端大脑与业务服务。",
      node_ids: [],
      bot_ids: ["bot-server"],
    },
    {
      project_id: "project-notes",code:"P-001",created_at:"2026-12-03T10:00:00Z",
      name: "个人知识库",
      description: "日常文档与研究资料。",
      context_note: "😀飞书 Release 12小时：共享档案记录了验收清单与发布计划。",
      node_ids: [],
      bot_ids: ["bot-notes-manager","bot-research"],
    },
  ],
  skills: [
    {
      skill_id: "skill-review",
      name: "代码审查",
      description: "检查代码质量，与项目约定保持一致。",
      tags: ["开发", "审查"],
      version: "1.0.0",
      source_type: "manual",
      source_ref: "",
      content:
        "# 代码审查\n\n检查变更范围、可维护性、测试覆盖率。\n\n## 输出\n列出问题、影响范围和验证结果。",
    },
    {
      skill_id: "skill-docs",
      name: "技术文档",
      description: "编写简洁、准确、可维护的技术说明。",
      tags: ["文档", "通用"],
      version: "1.2.0",
      source_type: "manual",
      source_ref: "",
      content: "# 技术文档\n\n以读者为中心，给出关键背景、操作步骤与验证方法。",
    },
  ],
  nodes: [
    {
      node_id: "node-cloud",
      tools:[previewGithub("logged_in")],
      cloud_storage: {bot_used_bytes:120*1024**2,worker_used_bytes:860*1024**2,free_bytes:defaultCloudQuotaBytes-980*1024**2,used_bytes:980*1024**2,quota_bytes:defaultCloudQuotaBytes},
      storage_used_bytes: 980*1024**2,
      storage_quota_bytes: defaultCloudQuotaBytes,
      name: "派派引擎",
      alias: "",
      type: "cloud",
      device_type: "cloud",
      metrics: {scope:"shared",cpu_percent:18,disk_used_bytes:gib(86),disk_total_bytes:gib(117)},
      supports_agents: true,
      supports_file_transfer: false,
      supports_terminal: false,
      supports_remote_desktop: false,
      online: true,
      agent_probes:previewAgentProbes.filter(p=>p.engine==="agy").map(p=>({
        ...p, models:p.models?.map(m=>({...m,name:m.id==="agy/standard"?"Gemini 4 Neon":"Fast"})),
      })),
      default_worker_engine: "codex",
      agents: [
        { agent_id: "agent-cloud-codex", kind: "codex", enabled: true, name:"Codex", auth_status:"authenticated", ready:true, quota:{scope:"shared",windows:[{name:"7天窗口",used_percent:10,resets_at:resetIn(120)}]} },
        { agent_id: "agent-cloud-agy", kind: "agy", name:"Agy", enabled:true, ready:true, runnable:true, auth_status:"authenticated", quota:agyQuota("shared") },
      ],
    },
    {
      node_id: "node-mac",
      tools:[previewGithub("logged_out")],
      name: "MacBook Pro",
      alias: "",
      type: "device",
      device_type: "desktop",
      os_version: "macOS 15.4",
      metrics: {scope:"user",cpu_percent:18,memory_used_bytes:gib(8),memory_total_bytes:gib(16),gpu_percent:42,gpu_name:"NVIDIA GPU",disk_used_bytes:gib(86),disk_total_bytes:gib(117)},
      supports_agents: true,
      supports_file_transfer: true,
      supports_terminal: true,
      supports_remote_desktop: true,
      online: true,
      agent_probes:previewAgentProbes,
      default_worker_engine: "codex",
      agents: [
        { agent_id: "agent-mac-codex", kind: "codex", enabled: true, model:"gpt-6.2-sol",thinking:"xhigh",quota:{scope:"user",windows:[{name:"5小时窗口",used_percent:22,resets_at:resetIn(3+20/60)},{name:"7天窗口",used_percent:54,resets_at:resetIn(4*24+17)}]} },
        { agent_id: "agent-mac-agy", kind: "agy", enabled: true, quota:agyQuota("user") },
      ],
    },
    {
      node_id: "node-linux",
      tools:[previewGithub("not_installed")],
      name: "Linux Server",
      alias: "",
      type: "device",
      device_type: "server",
      os_version: "Ubuntu 24.04 LTS",
      metrics: {scope:"user",cpu_percent:18,gpu_percent:42,gpu_name:"NVIDIA GPU",disk_used_bytes:gib(86),disk_total_bytes:gib(117)},
      supports_agents: true,
      supports_file_transfer: true,
      supports_terminal: true,
      supports_remote_desktop: false,
      online: false,
      agent_probes:previewAgentProbes,
      agents: [{ agent_id: "agent-linux-zcode", kind: "zcode", enabled: true },{agent_id:"agent-linux-codex",kind:"codex",enabled:true,quota:{scope:"user",windows:[{name:"7天窗口",used_percent:18,resets_at:resetIn(96)}]}}],
    },
    { node_id: "browser-preview", name: "Safari · iPad", alias: "", type: "device", device_type: "browser", os_version: "iPadOS · Safari 18.4", ephemeral:true, online:true, supports_agents:false, supports_file_transfer:false, supports_terminal:false, supports_remote_desktop:false, agents:[] },
    {
      node_id: "node-ios",
      name: "iPhone",
      alias: lang === "zh" ? "iPhone · 随身" : "iPhone · Personal",
      type: "device",
      device_type: "ios",
      os_version: "iOS 18.4",
      supports_agents: false,
      supports_file_transfer: true,
      supports_terminal: false,
      supports_remote_desktop: false,
      online: true,
      agents: [],
    },
    {
      node_id: "node-android",
      name: "Android",
      alias: "",
      type: "device",
      device_type: "android",
      os_version: "Android 15",
      supports_agents: false,
      supports_file_transfer: true,
      supports_terminal: false,
      supports_remote_desktop: false,
      online: true,
      agents: [],
    },
  ],

});

/** Isolated examples for the project list, source chat and composer activity. */
export function previewProjectTasks(lang: "zh" | "en", pills: "single" | "dual"): PreviewWorkspace {
  const state = previewSeed(lang);
  const zh = lang === "zh";
  const run = {...releaseTask(lang), session_id:"session-project-release", session_title:zh ? "发布前检查" : "Release checks",
    bot_name:developerName(lang), node_id:"node-mac", node_name:"MacBook Pro",
    title:zh ? "检查工作台布局" : "Check the workspace layout",
    description:zh ? "核对项目页在手机与桌面的布局。" : "Review the project page on mobile and desktop."};
  const queued: ProjectActiveTask = {...run, worker_id:"worker-release-notes", session_id:null, session_title:null,
    title:zh ? "整理更新说明" : "Draft release notes", description:zh ? "汇总本次更新的界面改动。" : "Summarize the interface changes in this release.",
    status:"queued", started_at:null, created_at:"2026-12-05T13:23:00Z"};
  const decisionSession = state.sessions.find(s => s.session_id === "session-preview-decision")!;
  const decision = decisionSession.messages[1].question_card!.worker_decision!;
  const waiting: ProjectActiveTask = {...run, worker_id:decision.worker_id, session_id:decisionSession.session_id,
    session_title:decisionSession.title, title:decision.title, description:decision.summary, status:"waiting_user", created_at:"2026-12-05T13:24:00Z"};
  const tasks = pills === "dual" ? [run, waiting, queued] : [run, queued];
  const messages = directedMessages(lang, "queued");
  const release: Session = {...emptySession(run.session_id, run.bot_id, run.session_title), chat_engine:"codex", status:"running",
    messages, worker_ids:[run.worker_id], last_message_at:messages[1].created_at,
    updated_at:messages[1].created_at, last_message_preview:messages[1].content};
  return {...state,
    bots:state.bots.map(b => b.bot_id === run.bot_id ? {...b, name:run.bot_name} : b),
    sessions:pills === "dual" ? [release, decisionSession] : [release], items:[], collaborations:[], schedules:[], notifications:[],
    workers:tasks.map(task => ({worker_id:task.worker_id, bot_id:task.bot_id, node_id:task.node_id,
      title:task.title, detail:task.description, status:task.status, progress:0, progress_known:false, agent_id:"agent-mac-codex"})),
    projects:state.projects.map(project => project.project_id === run.project_id ? {...project, active_tasks:tasks,
      description:zh ? "派派协作的网页与桌面客户端。" : "PaiCo’s web and desktop clients."} : project),
  };
}
