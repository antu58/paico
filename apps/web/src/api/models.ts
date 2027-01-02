import type { DeviceTool, DeviceToolsApi } from "./deviceTools";
export type { DeviceTool, ToolLogin } from "./deviceTools";
import type { SearchOptions, SearchResult } from "./search";
import { nodeDisplayName } from "./nodeNames";
import type { ConnectorKind, MemberConnector, MemberConnectorApi } from "./types";
export type * from "./types";
export type AgentKind = "codex" | "claude" | "gemini" | "agy" | "zcode" | "copilot" | "cursor" | "kimi" | "pi-agent" | "opencode" | "qwen" | "custom";
export type TelemetryScope = "shared" | "user";
export type NodeMetrics = {
  cpu_percent?: number; gpu_percent?: number; gpu_name?: string;
  gpu_memory_used_mb?: number; gpu_memory_total_mb?: number;
  disks?: {id:string; name:string; total_bytes:number; used_bytes:number; free_bytes:number}[] | null;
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
export type ChatDefaults = {chat_engine?:string | null; chat_model?:string | null; chat_thinking?:string | null};
export type CLIAction = "install" | "update" | "cancel" | "uninstall" | "logout";
export type AgentCapability = {engine: AgentKind; supports_chat?: boolean; managed?:boolean; reason?:string; latest_version?:string; progress?:{action:CLIAction;bytes?:number;total?:number;error?:string}; interactive_approval?:boolean; found: boolean; runnable: boolean; available?: boolean; status?: "available"|"unavailable"|"not_installed"|"needs_login"|"ready"|"update_available"|"update_required"; version?: string; default_model?: string; default_thinking?: string; models?: AgentModel[]};
export type Agent = { agent_id: string; record_id?: string; kind: AgentKind; enabled: boolean; name?: string; command?: string;auth_status?:"authenticated"|"unauthenticated"|"not_required";ready?:boolean;quota?:AgentQuota; model?: string | null; thinking?: string | null; runnable?:boolean; reason?:string };
export type DeviceType = "cloud" | "desktop" | "server" | "ios" | "android" | "browser";
export type Node = {
  node_id: string;
  created_at?: string;
  name: string;
  alias?: string;
  accepting_work?: boolean;
  type: "cloud" | "device";
  online: boolean;
  ephemeral?: boolean;
  local?: boolean;
  agents: Agent[];
  agent_probes?: AgentCapability[];
  tools?: DeviceTool[];
  default_worker_engine?: AgentKind | null;
  worker_selection_required?: boolean;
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
  metrics?: NodeMetrics;
};
export type SkillChanges = {add:string[]; remove:string[]};
export type Bot = ChatDefaults & {
  setup_status?: ReturnType<typeof import("./hostSnapshot").setupStatus>;
  setup_error?: string;
  host_node_id?: string;
  bot_id: string;
  kind: "secretary" | "member";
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
  created_at?: string;
  history_cleared_through?: number;
  revision?: number;
  turn_revision?: number;
  // Historical pages are separate from the live tail until the reader returns.
  historyFocus?: {messages: Message[]; before?: string; after?: string};
  is_main?: boolean;
  topic_status?: "active" | "archived" | null;
  user_id?: string;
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
  handoff_preview?: boolean;
  last_read_at?: string | null;
  messages: Message[];
  history_pending?: boolean;
  next_before_cursor?: string;
  draft_attachments?: Attachment[];
};
export type ReceiptSource = "dispatch"|"reply"|"unknown";
export type HandoffCard = {
  activity_id?:string;
  receipt_source?: ReceiptSource;
  id:string; task_id?:string; task_code?:string; kind:"request"|"receipt"|"decision";
  title?:string; from_bot_id?:string; to_bot_id?:string;
  from_name?:string; to_name?:string; from_kind:string; to_kind:string;
  status:string; outcome?:string; phase?:string; progress_note?:string;
  model?:string; thinking?:string;
  created_seq:number; created_at:string; reply_to_message_id?:string; need_callback:boolean;
  description:string; result_summary?:string; output_report_id?:string;
  peer?:{session_id:string;message_id:string}|null; elapsed_ms?:number|null;
  attachments?:{kind:"report"|"file"; ref:string; display_name:string; task_id?:string; managed_copy?:boolean}[];
};
export type Quote = {message_id:string; answered?:boolean; role?:"user"|"assistant"; content?:string};
export type ReplyTarget = {id:string; kind:"message"|"question"; version?:number | null};
export type TopicSplit = {
  proposal_id: string; status: "pending" | "accepted" | "declined" | "expired";
  title: string; context_summary: string; session_id?: string | null;
};
export type TopicContext = {source_session_id:string; proposal_id:string; context_summary:string};
export type TopicMessage = {source_session_id:string; source_bot_id:string; ask:boolean; conclusion?:string | null};
export type ToolStep = {id:string; label:string; label_en:string; status:"running"|"succeeded"|"failed"|"canceled"};
export type Message = {
  full_text_length?: number;
  position?: number;
  thinking_ms?: number;
  topic_split?: TopicSplit | null;
  topic_context?: TopicContext | null;
  topic_message?: TopicMessage | null;
  canvas_ack?: unknown;
  attachment_count?: number;
  reply_kind?: ReplyTarget["kind"] | null;
  quote?: Quote | null;
  resource_card?: import("./messageResources").ResourceCard;
  resource_links?: import("./messageResources").ResourceCard[];
  task_card?:HandoffCard;
  message_id: string;
  client_message_id?: string;
  awaiting_claim?: boolean;
  role: "user" | "assistant" | "system";
  context_compaction?: {summarized_messages:number};
  memory_update?: {added:number; edited:number; removed:number};
  tool_steps?: ToolStep[];
  engine_switch?: {from_engine:string;to_engine:string;to_model:string} | null;
  source?: {
    kind: "collaboration" | "forward" | "admission";
    channel: "session" | "feishu" | "wechat" | "webhook";
    bot_id?: string;
    bot_name?: string;
    session_id?: string;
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
  card_status?:"confirmed"|"canceled"|"expired"|"missing"|"allowed"|"denied"|null;
  secret_export_card?: boolean; // Legacy mixed cards must still block canvas execution.
  question_card?: QuestionCard;
  execution_route?: ExecutionRoute;
};
export const maxLocalFiles = 10;
export type LocalFileRef = {
  cleared?:boolean;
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
  content_url?:string;
  cleared?:boolean;
  deleting?:boolean;
};
export type AttachmentContext = { bot_id?: string; session_id?: string; client_upload_id?:string; target_node_id?:string };
export type QuestionOption = { id: string; label: string; recommended?: boolean; reason?:string;online?:boolean;agent_count?:number };
export type QuestionField = { id: string; label: string; mode: "single" | "multiple"; options: QuestionOption[]; default?: string[]; custom_input?: boolean };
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
  live_request?: string;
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
export type QuestionCard = DecisionRef & { receipt_failed?:boolean; device?:string; bot_id?:string|null; target_kind?:string; target_id?:string; revision?:number; decision_id?:string; decision_only?:boolean; version?:number; decision?:string; approval_id?:string; expires_at?:string; action_label?:string; action_label_en?:string; engine_name?:string; operation?:string; target?:string; workspace_action?:WorkspaceAction; kind: string; collaboration?: Collaboration; title?: string; description?: string; fields?: QuestionField[]; worker_decision?:WorkerDecisionCard };
export type ExecutionRoute = DecisionRef & {status:"ready"|"select_node"|"agent_unavailable"|"node_offline"|"device_paused"|"update_required"|"updating";node_id?:string;node_name?:string;engine?:string;model?:string;thinking?:string;message:string;candidates?: {engine: string; name: string}[];options?:{id:string;name:string;online:boolean;engines:string[];recommended?:boolean}[]};
export type WorkerSummary = DecisionRef & {id:string;status:"queued"|"running"|"waiting_user"|"succeeded"|"failed"|"canceled"|"cancelled";summary?:string;error?:string;updated_at?:string};
export type Worker = {
  stop_id?:string | null;
  started_at?:string | null;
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
export type TaskStatus = "planned"|"todo"|"doing"|"needs-you"|"blocked"|"done"|"canceled";
export type TaskActivity = {
  created_at?:string; created_seq?:number; receipt_source?: ReceiptSource;
  channel_status?:"returned"|"undelivered"|"disconnected"|"timeout"|"interrupted"|"receipt_error"|null;
  id:string; message_id?:string|null; action_title?:string|null; activity_type:"device_run"|"collaboration"|"receipt"|"schedule"|"needs_you"; status:string; summary:string;
  task_epoch?:number; reply_to_card_id?:string|null; source_bot_id?:string|null; source_bot_name?:string|null;
  task_id?:string|null; activity_id?:string; approval_id?:string|null; expires_at?:string|null; decision_kind?:string|null; revision?:number|null; decision_id?:string|null; bot_id?:string|null; session_id?:string|null;
  node_id?:string|null; node_name?:string|null; node_alias?:string|null;
  target_bot_id?:string|null; target_bot_name?:string|null; updated_at:string;
};
export type Task = {
  version?:number; epoch?:number; schedule_id?:string|null; done_means?:string; completion_note?:string; cancel_reason?:string; last_activity_at?:string;
  id:string; code:string; bot_id?:string|null; bot_name?:string;
  session_id?:string|null; session_title?:string; title:string; description:string; summary:string;
  status:TaskStatus; created_at:string; updated_at:string; closed_at?:string|null; activities:TaskActivity[];
};
export type TaskList = {tasks:Task[]};
export type SkillReference = { path: string; size: number; content_hash: string };
export type RecommendedSkill = {
  id: string; slug: string; name: string; description: string;
  scope: "bot" | "worker" | "both";
  tags: string[]; recommended_roles: string[];
  content_hash: string; reference_count: number; references?: SkillReference[];
  content?: string; installed: boolean; installed_skill_id?: string;
};
export type SkillScope = "pai" | "device" | "both";
export function skillScope(scope: unknown): SkillScope {
  if (scope==="bot" || scope==="pai") return "pai";
  if (scope==="worker" || scope==="device") return "device";
  return "both";
}
export type Skill = {
  skill_id: string;
  scope?: SkillScope;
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
  loading?: boolean;
  show_onboarding_guide?: boolean;
  account: Account | null;
  profile?: UserProfile;
  /** An in-memory local shell while credentials or the network recover. */
  offline?: boolean;
  bots: Bot[];
  sessions: Session[];
  workers: Worker[];
  collaborations?: Collaboration[];
  tasks:Task[];
  has_active_workers?:boolean;
  avatar_pool:AvatarAsset[];
  skills: Skill[];
  nodes: Node[];
  schedules: ScheduledTask[];
  schedule_limits: ScheduleLimits;
  notifications?: UserNotification[];
  created_id?: string;
  task_code_next?:number;
};
export type AvatarAsset={id:string;file_id:string;filename:string;protected:boolean;exclusive_to?:string};
export type SessionPatch = Partial<
  Pick<Session, "status" | "needs_you" | "title">
> & {has_unread?:boolean};
export type Action =
  | {type:"bot.create";description:string}
  | { type: "bot.profile"; bot_id:string; patch: {name:string} | {summary:string} }
  | { type: "bot.save"; bot_id:string; patch: SkillChanges | {avatar:string} }
  | { type: "bot.delete"; bot_id: string }
  | { type: "session.create"; session: Session }
  | { type: "session.close"; session_id: string }
  | { type: "session.read"; session_id: string; through_revision?: number }
  | { type: "session.delete"; session_id: string }
  | { type: "session.state"; session_id: string; patch: SessionPatch }
  | Required<DecisionRef> & {type:"task.answer";expected_version:number;decision:string;cancel:boolean}
  | { type:"pai.decide"; kind?:"pai-delete"; session_id:string; task_id:string; activity_id:string; expected_revision:number; decision:"confirm"|"cancel" }
  | { type:"approval.answer"; session_id:string; task_id:string; activity_id:string; approval_id:string; decision:"allow"|"deny" }
  | Required<DecisionRef> & { type:"workspace.action.answer"; session_id:string; proposal_id:string; choice:"confirm"|"cancel" }
  | { type:"task.create"; client_request_id?:string; status?:"todo"|"planned"|"doing"; title:string; description:string }
  | { type:"task.start"|"task.complete"|"task.cancel"; expected_version?:number; task_id:string }
  | { type:"task.reopen"; expected_version?:number; task_id:string; summary?:string }
  | { type:"task.edit"; expected_version?:number; task_id:string; patch:{title:string;description?:string;summary:string;status?:TaskStatus} }
  | Required<DecisionRef> & {type:"worker.decision";session_id:string;worker_id:string;question_id:string;option_id:string;custom_input?:string}
  | Required<DecisionRef> & { type:"execution.confirm"; session_id:string; node_id?:string;local_path?:string;confirm?:boolean }
  | { type: "skill.save"; skill: Skill }
  | { type: "skill.delete"; skill_id: string }
  | { type: "node.save"; node: Node }
  | { type: "node.work"; node_id: string; accepting_work: boolean }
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
  | { type: "session.queue.cancel" | "session.queue.interrupt"; session_id:string; message_id:string; turn_id?:string }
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
  signal?: AbortSignal;
  attachment_ids?: string[];
  local_files?: LocalFileRef[];
  delivery?: "queue" | "interrupt" | "enqueue";
  turn_id?: string;
  onAccepted?: (message: Message, session: Session) => void;
};
export type WorkspaceSyncOptions = { canCommit?:()=>boolean; receiptBot?:string; admission?: { session: Session; key: string; quote?: string; onCanvasReceipt?: (message:Message)=>void }; signal?: AbortSignal; domains?: string[]; sessionIds?: string[]; historyId?: string; history?: { id: string; before?: string; after?: string; through?: string; latest?: boolean } };
export type ActiveChatStream = {
  session_id: string;
  bot_id: string;
  turn_id: string;
  turn_revision?: number;
  seq: number;
  text: string;
  started_at?: string;
  waiting_ms?: number;
  thinking_ms?: number;
};
export type RunnerStartup = "pending" | "ready" | "failed";

export interface SkiffApi extends MemberConnectorApi, DeviceToolsApi {
  readonly seats?: import("./seats").SeatSession;
  topics?: import("./topics").TopicClient;
  messageFullText?(session:Session,id:string):Promise<string>;
  sessionHistory?: {
    get(session:Session): Promise<string>;
    clear(session:Session,version:string): Promise<{pending:boolean;history_cleared_through:number}>;
  };
  hostCommands?: ReturnType<typeof import("./hostCommands").hostCommands>;
  readonly hosts?: import("./hostSync").HostSync;
  mcp: import("./mcp").McpClient;
  nodeSecrets?: import("./nodeSecrets").NodeSecrets;
  mode: "preview" | "remote";
  auth?: {
    beginLogin(option?: import("./auth").LoginOption): Promise<void>;
    loginOptions?(): Promise<import("./auth").LoginOption[]>;
    trySilentLogin?(): Promise<boolean>;
    completeLogin(): Promise<void>;
    requestCode(identifier: string): Promise<void>;
    verifyCode(identifier: string, code: string): Promise<import("./auth").PendingInvite | void>;
  };
  load(signal?:AbortSignal, authenticated?:(shell:Workspace)=>void): Promise<Workspace>;
  search(options: SearchOptions, signal?: AbortSignal): Promise<SearchResult>;
  sync?(options?: WorkspaceSyncOptions): Promise<Workspace>;
  taskCards?(id:string,before:number,signal?:AbortSignal,cardId?:string):Promise<{cards:HandoffCard[]}>;
  taskReport?(task:string,id:string,offset:number):Promise<{text:string;next_offset:number;report_chars:number}>;
  listWorkspaceTasks(signal?:AbortSignal, taskId?:string, taskCode?:string):Promise<TaskList>;
  activeStreams?(signal?: AbortSignal): Promise<ActiveChatStream[]>;
  localRunnerStatus?(): RunnerStartup | undefined;
  observeLocalRunner?(notify:()=>void): ()=>void;
  retryLocalRunner?(): Promise<boolean>;
  listRecommendedSkills(): Promise<RecommendedSkill[]>;
  getRecommendedSkill(id: string): Promise<RecommendedSkill>;
  installRecommendedSkill(id: string): Promise<Skill>;
  /** Current reference text, or null for a binary file. */
  skillReferenceContent?(skillId: string, path: string, signal?: AbortSignal): Promise<string | null>;
  triggerNodeUpdate(nodeId:string):Promise<{node_id:string;status:'checking'}>;
  manageNodeCLI(nodeId:string, engine:AgentKind, action:CLIAction):Promise<void>;
  probeNodeAgents(nodeId: string): Promise<AgentCapability[]>;
  resetCredits(nodeId:string,agentId:string,signal?:AbortSignal):Promise<ResetCredits>;
  consumeResetCredit(nodeId:string,agentId:string,creditId:string|null,idempotencyKey:string):Promise<ResetCreditResult>;
  subscribe?(userId: string, signal: AbortSignal, onChange: (event?: import("./notifications").WorkspaceEvent) => void, onDisconnect?: () => void, onReady?: () => void): Promise<void>;
  mutate(action: Action, onQueueDeleted?: () => void): Promise<Workspace>;
  cancelWorkers(session: string, activities: string[]): Promise<number>;
  cancelCollaboration(id: string): Promise<void>;
  retryNotification?(id: string): Promise<{status: "accepted"; notification_id: string}>;
  dismissNotification?(id: string): Promise<UserNotification>;
  /** Reserve an upload scope without adding an unused shell to history. */
  prepareSession(botId: string, sessionId: string): Promise<Session>;
  generateChatSessionTitle(session: Session, signal: AbortSignal): Promise<string>;
  updateChatSession(session: Session, title: string, signal: AbortSignal): Promise<Session>;
  uploadAttachment(file: File, context?: AttachmentContext): Promise<Attachment>;
  deleteAttachment(id: string): Promise<void>;
  attachmentContent(id: string, signal?: AbortSignal, request?:"inline"|{start:number;end:number;size:number}): Promise<Blob>;
  paiPreview?(session:string, ref:Required<DecisionRef>, revision:number):Promise<string>;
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
    node.online && node.accepting_work!==false
      ? node.agents
          .filter((agent) => agent.enabled&&agent.ready!==false&&agent.runnable!==false)
          .map((agent) => ({
            id: agent.agent_id,
            label: nodeDisplayName(node,lang) + " · " + (agent.name||agent.kind),
          }))
      : [],
  );
