import type { DeviceTool, DeviceToolsApi } from "./deviceTools";
export type { DeviceTool, ToolLogin } from "./deviceTools";
import type { CloudExecutionApi, CloudSelection, CloudCatalog, CloudSetup } from "./cloudAgents";
import type { SearchOptions, SearchResult } from "./search";
import { nodeDisplayName } from "./nodeNames";
import type { ConnectorKind, MemberConnector, MemberConnectorApi } from "./types";
export type * from "./types";
export type AgentKind = "codex" | "claude" | "gemini" | "agy" | "zcode" | "copilot" | "cursor" | "kimi" | "custom";
export type TelemetryScope = "shared" | "user";
export type NodeMetrics = {
  cpu_percent?: number; gpu_percent?: number; gpu_name?: string;
  gpu_memory_used_mb?: number; gpu_memory_total_mb?: number;
  disk_used_bytes?: number; disk_total_bytes?: number;
  memory_used_bytes?: number; memory_total_bytes?: number;
  scope?: TelemetryScope; sampled_at?: string;
};
export interface QuotaWindow {
  group?: string;
  name: string;
  used_percent?: number;
  resets_at?: string;
}
export type AgentQuota = { scope?: TelemetryScope; label?: string; windows?: QuotaWindow[]; summary?: string; updated_at?: string };
export type ResetCredit = { id:string; title:string|null; description:string|null; status:"available"|"redeeming"|"redeemed"|"unknown"; reset_type:"codexRateLimits"|"unknown"; granted_at:number; expires_at:number|null };
export type ResetCredits = { available_count:number; credits:ResetCredit[]|null; quota?:AgentQuota };
export type ResetCreditOutcome = "reset"|"nothingToReset"|"noCredit"|"alreadyRedeemed";
export type ResetCreditResult = Partial<ResetCredits> & {outcome:ResetCreditOutcome};
export type AgentModel = { id: string; name?: string; owned_by?: string; is_default?: boolean; supported_thinking_levels?: string[]; default_thinking?: string };
export type AgentModelList = { data: AgentModel[]; default_model?: string; default_thinking?: string };
export type CloudUsage = {bot_used_bytes:number; worker_used_bytes:number; free_bytes:number; quota_bytes:number; used_bytes:number};
export type ChatDefaults = {chat?:CloudSelection|null; chat_engine?:string | null; chat_model?:string | null; chat_thinking?:string | null};
export type CLIAction = "install" | "update" | "cancel" | "uninstall";
export type AgentCapability = {engine: AgentKind; supports_chat?: boolean; managed?:boolean; reason?:string; latest_version?:string; progress?:{action:CLIAction;bytes?:number;total?:number;error?:string}; interactive_approval?:boolean; found: boolean; runnable: boolean; available?: boolean; status?: "available"|"unavailable"|"not_installed"|"needs_login"|"ready"|"update_available"|"update_required"; version?: string; default_model?: string; default_thinking?: string; models?: AgentModel[]};
export type Agent = { agent_id: string; record_id?: string; kind: AgentKind; enabled: boolean; name?: string; command?: string;auth_status?:"authenticated"|"unauthenticated"|"not_required";ready?:boolean;quota?:AgentQuota; model?: string | null; thinking?: string | null; runnable?:boolean; reason?:string };
export type DeviceType = "cloud" | "desktop" | "server" | "ios" | "android" | "browser";
export type Node = {
  node_id: string;
  created_at?: string;
  name: string;
  alias?: string;
  type: "cloud" | "device";
  online: boolean;
  ephemeral?: boolean;
  local?: boolean;
  agents: Agent[];
  agent_probes?: AgentCapability[];
  tools?: DeviceTool[];
  default_worker_engine?: AgentKind | null;
  device_type?: DeviceType;
  os_version?: string;
  node_update?: {client_version?:string; compatibility:"compatible"|"update_available"|"update_required"; self_update?:boolean; result?:string};
  update_status?: string;
  supports_agents?: boolean;
  supports_file_transfer?: boolean;
  supports_terminal?: boolean;
  supports_remote_desktop?: boolean;
  mcp_capabilities?: unknown[];
  owned?: boolean;
  cloud_storage?: CloudUsage;
  storage_used_bytes?: number;
  storage_quota_bytes?: number;
  metrics?: NodeMetrics;
  working_folders?: string[];
};
export type Bot = ChatDefaults & {
  bot_id: string;
  project_relations?:ProjectRelation[];
  kind: "secretary" | "project" | "group_manager";
  role_type?: string;
  deleting_at?: string | null;
  last_node_id?: string | null;
  last_engine?: AgentKind | null;
  name: string;
  summary?: string;
  avatar: string;
  avatar_file_id?:string;
  avatar_filename?:string;
  color: string;
  soul: string;
  skill_ids: string[];
  connectors?: MemberConnector[];
};
export type CollaborationStatus = "queued" | "running" | "waiting_user" | "completed" | "failed" | "canceled";
export type Collaboration = DecisionRef & {
  id: string;
  kind: "ask" | "delegate";
  from_bot_id: string;
  to_bot_id: string;
  origin_session_id: string;
  origin_message_id?: string;
  completed_at?: string | null;
  target_session_id: string;
  title: string;
  status: CollaborationStatus;
  expect_reply?: boolean;
  progress_note?: string | null;
  result_summary?: string | null;
  error_message?: string | null;
};
export type RuntimeActivity = {
  running: boolean;
  active_turn: boolean;
  running_workers: number;
  active_collaborations: number;
  pending_receipts: number;
  queued_messages: number;
};
export type Session = ChatDefaults & {
  runtime_activity?: RuntimeActivity;
  connector_id?: string | null;
  connector_kind?: ConnectorKind | null;
  external_chat_id?: string | null;
  closed_at?: string | null;
  deleting_at?: string | null;
  source_bot_id?: string | null;
  collaboration_id?: string | null;
  collaboration_needs_you?: boolean;
  collaboration_unread?: boolean;
  background_running?: boolean;
  replying?: boolean;
  session_id: string;
  bot_id: string;
  title: string;
  updated_at: string;
  status: "idle" | "running";
  active_turn_id?: string | null;
  unread_count: number;
  needs_you: boolean;
  last_message_at: string;
  last_message_preview: string;
  last_read_at?: string | null;
  messages: Message[];
  history_pending?: boolean;
  next_before_cursor?: string;
  draft_attachments?: Attachment[];
};
export type HandoffCard = {
  id:string; task_id?:string; task_code?:string; kind:"request"|"receipt"|"decision";
  title?:string; from_bot_id?:string; to_bot_id?:string;
  from_name?:string; to_name?:string; from_kind:string; to_kind:string;
  status:string; outcome?:string; phase?:string; progress_note?:string;
  created_seq:number; created_at:string; reply_to_message_id?:string; need_callback:boolean;
  description:string; result_summary?:string; reason?:string; output_report_id?:string;
  attachments?:{kind:"report"|"file"; ref:string; display_name:string; task_id?:string}[];
};
export type Quote = {message_id:string; role?:"user"|"assistant"; content?:string};
export type ReplyTarget = {id:string; kind:"message"|"question"; version?:number | null};
export type Message = {
  canvas_ack?: unknown;
  reply_kind?: ReplyTarget["kind"] | null;
  quote?: Quote | null;
  resource_card?: import("./messageResources").ResourceCard;
  task_card?:HandoffCard;
  message_id: string;
  client_message_id?: string;
  awaiting_claim?: boolean;
  role: "user" | "assistant" | "system";
  engine_switch?: {from_engine:string;to_engine:string;to_model:string} | null;
  source?: {
    kind: "collaboration" | "forward";
    channel: "session" | "feishu" | "wechat" | "webhook";
    bot_id?: string;
    bot_name?: string;
    session_id?: string;
    project_id?: string;
    worker_id?: string;
    collaboration_id?: string;
  } | null;
  turn_id?: string | null;
  reply_to_message_id?: string | null;
  retryable?: boolean | null;
  activity_turn_id?: string | null;
  interrupted?: boolean;
  content: string;
  attachments?: Attachment[];
  local_files?: LocalFileRef[];
  created_at: string;
  thinking?: string;
  status?: string;
  error?: string;
  card_status?:"confirmed"|"canceled"|"expired"|"allowed"|"denied"|null;
  secret_export_card?: import("./secrets").SecretExportCard;
  question_card?: QuestionCard;
  execution_route?: ExecutionRoute;
  created_project_id?: string;
  created_group_id?: string;
};
export const maxLocalFiles = 10;
export type LocalFileRef = {
  node_id?: string;
  device_name: string;
  name: string;
  path: string;
  size_bytes: number;
  is_directory: boolean;
};
export type Attachment = {
  id: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
  kind: "image" | "file";
  content_url: string;
  deleting?:boolean;
};
export type AttachmentContext = { bot_id?: string; session_id?: string; client_upload_id?:string };
export type QuestionOption = { id: string; label: string; recommended?: boolean; reason?:string;online?:boolean;agent_count?:number };
export type QuestionField = { id: string; label: string; mode: "single" | "multiple"; options: QuestionOption[]; default?: string[]; custom_input?: boolean };
export type RelationChoice="link_existing"|"create_and_link"|"unlink"|"skip";
export type RelationProposal={proposal_id:string;action:Exclude<RelationChoice,"skip">;code?:string;existing_name?:string;name?:string;description?:string;context_note?:string;relation_description:string};
export type WorkerDecisionOption = {
  description?: string;
  recommended?: boolean;
  id: string;
  label: string;
  style?: "primary" | "secondary" | "danger";
};
// Match the cancellation semantics used by the worker-decision endpoint.
export function isWorkerCancellation(option: WorkerDecisionOption): boolean {
  const id = option.id.toLowerCase();
  return id === "cancel" || id === "reject" ||
    (option.style === "danger" && /cancel|reject|deny/.test(id));
}
export type WorkerDecisionCard = {
  worker_id: string;
  question_id: string;
  kind: "permission" | "decision";
  node_id?: string;
  node_name?: string;
  title: string;
  summary: string;
  guide?: string;
  blocked_path?: string;
  options: WorkerDecisionOption[];
  answer?: {option_label:string; custom_input:string};
  allow_custom_input?: boolean;
};
export type WorkspaceAction = {proposal_id:string; action:"update_skill"|"delete_skill"|"disable_device_agent"|"trigger_update"; target_id:string; affected_members?:string[]|null};
export type DecisionRef = { task_id?:string; activity_id?:string };
export type QuestionCard = DecisionRef & { version?:number; decision?:string; approval_id?:string; expires_at?:string; action_label?:string; action_label_en?:string; engine_name?:string; operation?:string; target?:string; workspace_action?:WorkspaceAction; kind: string; collaboration?: Collaboration; title?: string; name?: string; description?: string; fields?: QuestionField[]; relation?:RelationProposal; worker_decision?:WorkerDecisionCard };
export type MemberRelation={bot_id:string;relation_description:string;name?:string;summary?:string;updated_at?:string|null;direct?:boolean};
export type ProjectRelation={entity_id:string;kind:"project"|"project_group";project_id?:string|null;group_id?:string|null;code:string;name:string;relation_description:string;updated_at?:string};
export type ProjectInput = {name:string;description:string;context_note?:string;group_id?:string;bot_ids?:string[];member_relations?:MemberRelation[]};
export type GroupInput = {name:string;description:string;project_ids:string[];bot_ids?:string[];context_note?:string;member_relations?:MemberRelation[]};
export type ProjectGroup = GroupInput & {group_id:string;code?:string;direct_bot_ids?:string[];members?:MemberRelation[];created_at?:string;updated_at?:string};
export type ExecutionRoute = DecisionRef & {status:"ready"|"select_node"|"agent_unavailable"|"node_offline"|"update_required"|"updating";node_id?:string;node_name?:string;engine?:string;model?:string;thinking?:string;message:string;can_associate?:boolean;candidates?: {engine: string; name: string}[];options?:{id:string;name:string;online:boolean;engines:string[];recommended?:boolean}[]};
export type WorkerSummary = DecisionRef & {id:string;status:"queued"|"running"|"waiting_user"|"succeeded"|"failed"|"canceled"|"cancelled";summary?:string;error?:string;updated_at?:string};
export type Worker = {
  session_id?: string | null;
  task_id?:string|null;
  worker_id: string;
  updated_at?: string;
  node_id?: string;
  bot_id: string;
  title: string;
  agent_id: string;
  status: "running" | "completed" | "failed" | "queued" | "canceled" | "waiting_user";
  progress: number;
  detail: string;
  progress_known?: boolean;
  model?: string | null;
  thinking?: string | null;
};
export type ProjectActiveTask = {
  worker_id: string;
  project_id: string;
  project_code: string;
  project_name: string;
  bot_id: string;
  bot_name: string;
  node_id: string;
  node_name: string;
  session_id: string | null;
  session_title: string | null;
  title: string;
  description: string;
  status: "queued" | "running" | "waiting_user";
  created_at: string;
  updated_at: string;
  started_at: string | null;
};
export type TaskStatus = "planned"|"todo"|"doing"|"needs-you"|"blocked"|"done"|"canceled";
export type ProjectActivity = {
  id:string; message_id?:string|null; action_title?:string|null; activity_type:"device_run"|"collaboration"|"needs_you"; status:string; summary:string;
  project_id?:string|null; task_id?:string|null; activity_id?:string; approval_id?:string|null; expires_at?:string|null; decision_kind?:string|null; bot_id?:string|null; session_id?:string|null;
  node_id?:string|null; node_name?:string|null; node_alias?:string|null;
  target_bot_id?:string|null; target_bot_name?:string|null; updated_at:string;
};
export type ProjectTask = {
  version?:number;
  id:string; code:string; project_id:string|null; project_code?:string|null; project_name?:string|null; bot_id?:string|null; bot_name?:string;
  session_id?:string|null; session_title?:string; title:string; description:string; summary:string;
  status:TaskStatus; created_at:string; updated_at:string; closed_at?:string|null; activities:ProjectActivity[];
};
export type ProjectNodeRelation = {project_id:string; node_id:string; node_name:string; relation_description:string};
export type TaskProjection = {tasks:ProjectTask[]};
export type Project = {
  archived_task_count?: number;
  tasks?:ProjectTask[];
  node_relations?:ProjectNodeRelation[];
  project_id: string;
  active_tasks?: ProjectActiveTask[];
  code?:string;
  context_note?:string;
  members?:MemberRelation[];
  created_at?: string;
  name: string;
  description: string;
  group_id?:string|null;
  bot_ids: string[];
};
export type SkillReference = { path: string; size: number; content_hash: string };
export type RecommendedSkill = {
  id: string; slug: string; name: string; description: string;
  scope: "bot" | "worker" | "both";
  tags: string[]; recommended_roles: string[];
  content_hash: string; reference_count: number; references?: SkillReference[];
  content?: string; installed: boolean; installed_skill_id?: string;
};
export type Skill = {
  skill_id: string;
  recommended_skill_id?: string | null;
  name: string;
  description: string;
  version: string;
  source_type: "manual" | "link";
  source_ref: string;
  content: string;
  builtin?: boolean;
  reference_count?: number;
  references?: SkillReference[];
  recommended_roles?:string[];
  tags?:string[];
};
export type Account = { user_id: string; name: string; email: string };
export type RegionPatch = {preferred_locale:string|null;preferred_timezone?:never} | {preferred_timezone:string;preferred_locale?:never};
export type UserProfile = {
  preferred_locale?: string | null;
  preferred_timezone?: string | null;
  default_locale?: string;
  default_timezone?: string;
  user_id: string;
  avatar_url: string | null;
  avatar_sha256: string | null;
  avatar_updated_at: string | null;
};
export type NotificationToast = {
  kind: string;
  transfer_id?: string;
  title: string;
  title_en: string;
  message: string;
  message_en: string;
  resource_type: string;
  resource_id: string;
  resource_name: string;
  resolved_notification_id?: string;
};
export type UserNotification = NotificationToast & {
  id: string;
  user_id: string;
  error_code: string;
  retry_action: string;
  retry_payload: Record<string, unknown>;
  status: "pending" | "resolved" | "dismissed";
  attempts: number;
  created_at: string;
  updated_at: string;
  resolved_at?: string | null;
};
export type ScheduledTask = {
  task_id?:string;
  id: string;
  user_id: string;
  creator_bot_id: string | null;
  creator_bot_name: string;
  executor_bot_id: string;
  executor_bot_name: string;
  session_id: string | null;
  schedule_kind: "cron" | "interval" | "once";
  cron_expr: string;
  interval_seconds: number;
  timezone: string;
  run_at: string | null;
  content: string;
  enabled: boolean;
  status: "active" | "paused" | "completed";
  next_run_at: string | null;
  last_run_at: string | null;
  last_run_status: "" | "running" | "succeeded" | "failed" | "skipped_overlap";
  last_error: string;
  consecutive_failures: number;
  running_at: string | null;
  created_at: string;
  updated_at: string;
};
export type ScheduleLimits = { max_active: number; min_interval_hours: number };
export const defaultScheduleLimits: ScheduleLimits = { max_active: 20, min_interval_hours: 12 };
export type Workspace = {
  default_upload_node_id?: string | null;
  cloud_setup?: CloudSetup | null;
  account: Account | null;
  profile?: UserProfile;
  /** An in-memory local shell while credentials or the network recover. */
  offline?: boolean;
  bots: Bot[];
  sessions: Session[];
  workers: Worker[];
  collaborations?: Collaboration[];
  projects: Project[];
  tasks?:ProjectTask[];
  has_active_workers?:boolean;
  groups:ProjectGroup[];
  avatar_pool:AvatarAsset[];
  skills: Skill[];
  nodes: Node[];
  schedules: ScheduledTask[];
  schedule_limits: ScheduleLimits;
  notifications?: UserNotification[];
  created_id?: string;
  project_code_next?:number;
  task_code_next?:number;
  group_code_next?:number;
};
export type AvatarAsset={id:string;file_id:string;filename:string;protected:boolean;exclusive_to?:string};
export type SessionPatch = Partial<
  Pick<Session, "status" | "needs_you" | "title" | "chat">
> & {has_unread?:boolean};
export type Action =
  | { type: "account.upload-target"; node_id: string }
  | {type:"bot.create";description:string}
  | {type:"project.create";data:ProjectInput}
  | {type:"group.create";data:GroupInput}
  | { type: "bot.profile"; bot_id:string; patch: {name:string} | {summary:string} | {chat:CloudSelection|null} }
  | { type: "bot.save"; bot: Bot }
  | { type: "bot.delete"; bot_id: string }
  | { type: "session.create"; session: Session }
  | { type: "session.close"; session_id: string }
  | { type: "session.read"; session_id: string }
  | { type: "session.delete"; session_id: string }
  | { type: "session.state"; session_id: string; patch: SessionPatch }
  | Required<DecisionRef> & {type:"task.answer";expected_version:number;decision:string;cancel:boolean}
  | { type: "project.save"; project: Project }
  | { type:"approval.answer"; session_id:string; task_id:string; activity_id:string; approval_id:string; decision:"allow"|"deny" }
  | Required<DecisionRef> & { type:"workspace.action.answer"; session_id:string; proposal_id:string; choice:"confirm"|"cancel" }
  | { type:"project.node.relation"; project_id:string; node_id:string; relation_description:string }
  | { type:"task.create"; client_request_id?:string; project_id:string|null; status?:"todo"|"planned"; title:string; description:string }
  | { type:"task.start"|"task.complete"|"task.cancel"; expected_version?:number; task_id:string }
  | { type:"task.reopen"; expected_version?:number; task_id:string; summary?:string }
  | { type:"task.edit"; expected_version?:number; task_id:string; patch:{title:string;description?:string;summary:string;status?:TaskStatus} | {project_id:string|null} }
  | { type: "project.delete"; project_id: string }
  | Required<DecisionRef> & {type:"worker.decision";session_id:string;worker_id:string;question_id:string;option_id:string;custom_input?:string}
  | Required<DecisionRef> & {type:"project.relation.answer";session_id:string;proposal_id:string;choice:RelationChoice}
  | {type:"group.update";group:ProjectGroup}
  | {type:"group.delete";group_id:string}
  | Required<DecisionRef> & { type:"execution.confirm"; session_id:string; node_id?:string;local_path?:string;confirm?:boolean }
  | { type: "skill.save"; skill: Skill }
  | { type: "skill.delete"; skill_id: string }
  | { type: "node.save"; node: Node }
  | { type: "node.rename"; node_id: string; alias: string }
  | {type:"node.delete";node_id:string}
  | { type: "node.agent.enable"; node_id: string; engine: AgentKind; enabled: boolean }
  | { type: "node.agent.save"; node_id: string; agent: Agent }
  | { type: "node.agent.delete"; node_id: string; agent_id: string }
  | { type: "node.default-worker"; node_id: string; engine: AgentKind | null }
  | { type: "schedule.toggle"; schedule_id: string; enabled: boolean }
  | { type: "schedule.run"; schedule_id: string }
  | { type: "schedule.delete"; schedule_id: string }
  | { type: "session.retry"; session_id:string; message_id:string }
  | { type: "session.stop"; session_id:string; turn_id:string; scope?:"turn" }
  | { type: "session.stop"; session_id:string; scope:"all" }
  | { type: "session.queue.cancel" | "session.queue.interrupt"; session_id:string; message_id:string }
  | { type: "account.login" | "account.logout" };
export type SendMessage = ({
  session_id: string; bot_id?: string; new_session_id?: never; client_message_id?: string;
} | {
  session_id?: never; bot_id: string; new_session_id: string; client_message_id: string;
}) & {
  canvas?: import("./canvasState").FrozenCanvas;
  reply?: ReplyTarget;
  content: string;
  agent_id: string;
  dispatch?: boolean;
  project_id?: string;
  signal?: AbortSignal;
  attachment_ids?: string[];
  local_files?: LocalFileRef[];
  delivery?: "queue" | "interrupt" | "enqueue";
  onAccepted?: (message: Message, session: Session) => void;
};
export type WorkspaceSyncOptions = { admission?: { session: Session; key: string; quote?: string }; cloudStorage?: boolean; signal?: AbortSignal; domains?: string[]; sessionIds?: string[]; history?: { id: string; before?: string; through?: string } };
export type ActiveChatStream = { session_id: string; bot_id: string; turn_id: string; seq: number; text: string };
export type TokenUsageGroup = {id: string; name: string; total_tokens: number; models: {model: string; series: string; total_tokens: number}[]};
export type TokenUsage = {total_tokens?: number; bots: TokenUsageGroup[]; nodes: TokenUsageGroup[]};
export interface SkiffApi extends MemberConnectorApi, CloudExecutionApi, DeviceToolsApi {
  readHostMemory?: import("./hostMemory").ReadHostMemory;
  hostCommands?: ReturnType<typeof import("./hostCommands").hostCommands>;
  readonly hosts?: import("./hostSync").HostSync;
  tokenUsage(days: number, signal: AbortSignal): Promise<TokenUsage>;
  mcp: import("./mcp").McpClient;
  secrets: import("./secrets").SecretClient;
  mode: "preview" | "remote";
  auth?: {
    beginLogin(): Promise<void>;
    trySilentLogin?(): Promise<boolean>;
    completeLogin(): Promise<void>;
    requestCode(identifier: string): Promise<void>;
    verifyCode(identifier: string, code: string): Promise<void>;
  };
  load(signal?:AbortSignal): Promise<Workspace>;
  search(options: SearchOptions, signal?: AbortSignal): Promise<SearchResult>;
  sync?(options?: WorkspaceSyncOptions): Promise<Workspace>;
  taskCards?(id:string,before:number,signal?:AbortSignal,cardId?:string):Promise<{cards:HandoffCard[]}>;
  taskReport?(task:string,id:string,offset:number):Promise<{text:string;next_offset:number;report_chars:number}>;
  listWorkspaceTasks(signal?:AbortSignal):Promise<TaskProjection>;
  listProjectTasks(id:string, signal?:AbortSignal):Promise<TaskProjection>;
  reopenProjectTask(taskId:string, summary?:string, version?:number):Promise<Workspace>;
  listProjectActiveTasks(id: string, signal?: AbortSignal): Promise<ProjectActiveTask[]>;
  activeStreams?(signal?: AbortSignal): Promise<ActiveChatStream[]>;
  retryLocalRunner?(): Promise<void>;
  listRecommendedSkills(): Promise<RecommendedSkill[]>;
  getRecommendedSkill(id: string): Promise<RecommendedSkill>;
  installRecommendedSkill(id: string): Promise<Skill>;
  /** Current reference text, or null for a binary file. */
  skillReferenceContent?(skillId: string, path: string, signal?: AbortSignal): Promise<string | null>;
  chatResources(signal?: AbortSignal): Promise<CloudCatalog>;
  triggerNodeUpdate(nodeId:string):Promise<{node_id:string;status:'checking'}>;
  manageNodeCLI(nodeId:string, engine:AgentKind, action:CLIAction):Promise<void>;
  probeNodeAgents(nodeId: string): Promise<AgentCapability[]>;
  resetCredits(nodeId:string,agentId:string,signal?:AbortSignal):Promise<ResetCredits>;
  consumeResetCredit(nodeId:string,agentId:string,creditId:string|null,idempotencyKey:string):Promise<ResetCreditResult>;
  subscribe?(userId: string, signal: AbortSignal, onChange: (event?: import("./notifications").WorkspaceEvent) => void, onDisconnect?: () => void, onReady?: () => void): Promise<void>;
  mutate(action: Action): Promise<Workspace>;
  cancelWorker(workerId: string): Promise<void>;
  cancelCollaboration(id: string): Promise<void>;
  deleteBotAsync?(id: string): Promise<{status: "accepted"; bot_id: string; bot_name: string}>;
  retryNotification?(id: string): Promise<{status: "accepted"; notification_id: string}>;
  dismissNotification?(id: string): Promise<UserNotification>;
  /** Reserve an upload scope without adding an unused shell to history. */
  prepareSession(botId: string, sessionId: string): Promise<Session>;
  uploadCloudFile(file: File, context: AttachmentContext & {session_id:string}): Promise<LocalFileRef>;
  uploadAttachment(file: File, context?: AttachmentContext): Promise<Attachment>;
  deleteAttachment(id: string): Promise<void>;
  attachmentContent(id: string, signal?: AbortSignal): Promise<Blob>;
  canvas?(owner:string,session:string): import("./canvasHost").CanvasClient | undefined;
  resourceClient?(userId: string): import("./resourceRequests").ResourceClient;
  getProfile?(signal?: AbortSignal): Promise<UserProfile>;
  updateRegion?(patch: RegionPatch): Promise<UserProfile>;
  uploadUserAvatar?(file: Blob, contentType?: string): Promise<UserProfile>;
  deleteUserAvatar?(): Promise<UserProfile>;
  readUserAvatar?(userId: string, sha256: string, signal?: AbortSignal): Promise<Blob>;
  send(
    request: SendMessage,
    onDelta: (text: string) => void,
  ): Promise<Workspace>;
}
export const uid = (prefix: string) =>
  prefix +
  "-" +
  (globalThis.crypto?.randomUUID?.() ?? Math.random().toString(36).slice(2));
export const now = () => new Date().toISOString();
export const onlineAgents = (state: Workspace, lang?: "zh"|"en") =>
  state.nodes.flatMap((node) =>
    node.online
      ? node.agents
          .filter((agent) => agent.enabled&&agent.ready!==false&&agent.runnable!==false)
          .map((agent) => ({
            id: agent.agent_id,
            label: nodeDisplayName(node,lang) + " · " + (agent.name||agent.kind),
          }))
      : [],
  );
