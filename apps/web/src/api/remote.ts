import {inlineImageLimit,mediaCache} from "./mediaCache";
import { RemoteRequestError } from "./clientErrors";
import { workspacePath } from "#workspace";
import { canvasSpec } from "./canvasHost";
import { coreCanvas } from "./canvasSurface";
import {hostCommands} from "./hostCommands";
import {systemZone} from "./systemZone";
import { authGeneration } from "./auth";
import {SeatSession, type Seat} from "./seats";
import { HostSync } from "./hostSync";
import { InvalidHostSnapshot, setupStatus, type HostSnapshot } from "./hostSnapshot";
import { currentLanguage } from "../preferences";
import { chatID } from "./chatDrafts";
import { validWorkspaceAction } from "./workspaceAction";
import { replySource } from "./chatReply";
import { searchParams, type SearchResult } from "./search";
import { publicWorkspace } from "./publicWorkspace";
import { normalizeSkillMetadata } from "./skillSearch";
import { quotaErrorMessage, quotaExceededCode } from "./storage";
import { attachmentErrorMessage, imageMimeTypes } from "./attachments";
import {
  clearUserAvatarCache,
  isPngBytes,
  normalizeUserProfile,
  readBlobBytes,
  reconcileUserAvatarCache,
  USER_AVATAR_MAX_REMOTE_BYTES,
  validUserAvatarId,
  validUserAvatarSha256,
} from "./userAvatar";
import { sha256 as hashSha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { authorizedFetch, authIdentity, desktopAuthIdentity, getAuth, getDesktopAuthState, isDesktopAuthRestoring, validAuth, RemoteAuth, gateway } from "./auth";
import { createResourceClient } from "./resourceRequests";
import {
  type Action,
  type Attachment,
  type AttachmentContext,
  type AvatarAsset,
  type Bot,
  type Collaboration,
  type DecisionRef,
  type DeviceType,
  type Node,
  type Task,
  type TaskList,
  type SendMessage,
  type SkiffApi,
  type RunnerStartup,
  type Workspace,
  type WorkspaceSyncOptions,
  type ActiveChatStream,
  type Skill,
  skillScope,
  type RecommendedSkill,
  type Session,
  type Message,
  type ToolStep,
  type ResetCredits,
  type ResetCreditResult,
  type AgentModel,
  type AgentCapability,
  type UserNotification,
  type UserProfile,
  type ScheduledTask,
  type ScheduleLimits,
  defaultScheduleLimits,
} from "./models";
import { desktop, type RunnerState } from "../desktop";
import {keepDecisions,knownSplit,validSplit,validTopicTitle,type TopicClient,type TopicStatus} from "./topics";
import { clearedHistory, matchesWorkspaceAction, recentSessions } from "./sessions";
import { shareRows, sameSnapshot, mergeChatReceipt, mergeSessionDelta, mergeMessageChanges } from "./workspaceSync";
import { parseResourceCard, reconcileResources } from "./messageResources";
import { subscribeWorkspace } from "./notifications";
import { deviceEngineNames } from "./agentModels";
import type { MemberConnector, MemberConnectorResult, MemberConnectorStatus, ConnectorTestResult, ProbeNodeAgentsResult } from "./types";
import { mcpClient, mcpPath } from "./mcp";
import { nodeSecrets } from "./nodeSecrets";
export const staleHost = (e:unknown) => e instanceof DOMException && e.name==="AbortError" && e.message==="Stale host response";
export { RemoteRequestError };
type Row = { id: string; [key: string]: any }; // API wire rows are normalized at this boundary.
type WorkspaceSnapshot = {
  show_onboarding_guide?:unknown;
  capabilities?:{canvas?:unknown};
  host_schema_version?: unknown;
  profile?: UserProfile;
  tasks?: TaskList["tasks"];
  bots?: Row[]; skills?: Row[]; nodes?: Row[];
  collaborations?: Collaboration[];
  workers?: Row[]; sessions?: Row[]; notifications?: UserNotification[];
  schedules?: ScheduledTask[]; schedule_limits?: ScheduleLimits;
  cursor?: string; session_ids?: string[]; resync_required?: boolean;
};
const mapMessage = (m: Row): Message => ({awaiting_claim:m.awaiting_claim,client_message_id:m.client_message_id??undefined,message_id:m.id,
  position:m.position,thinking_ms:m.thinking_ms??undefined,full_text_length:m.full_text_length??undefined,
  topic_split:m.topic_split,topic_context:m.topic_context,topic_message:m.topic_message,
  reply_kind:m.reply_kind,quote:m.quote,attachment_count:m.attachment_count,canvas_ack:m.role==="user"?m.canvas_ack:undefined,
  resource_card:m.role==="assistant"?parseResourceCard(m.resource_card,m.id):undefined,
  resource_links:m.role==="assistant"&&Array.isArray(m.resource_links)?m.resource_links.flatMap((raw:Row)=>{
    const card=parseResourceCard(raw,raw?.id);
    return card && card.kind!=="transfer" ? [card] : [];
  }):undefined,
  task_card:m.task_card??undefined,secret_export_card:m.secret_export_card ? true : undefined,role:m.role,engine_switch:m.engine_switch??null,source:m.source??null,turn_id:m.turn_id,interrupted:m.interrupted,reply_to_message_id:m.reply_to_message_id,retryable:m.retryable,activity_turn_id:m.activity_turn_id,content:typeof m.content==="string"?m.content:"",attachments:m.attachments||undefined,local_files:m.local_files?.length?m.local_files:undefined,status:m.status,error:m.error,card_status:m.card_status,thinking:m.thinking,question_card:m.question_card||undefined,execution_route:m.execution_route||undefined,created_at:m.created_at});
function publicSteps(rows: unknown): ToolStep[] | undefined {
  if (!Array.isArray(rows) || !rows.length || rows.length > 12) return;
  const field=(v:unknown,limit:number):v is string=>typeof v==="string" && v.length<=limit && !!v.trim() && !/\p{Cc}/u.test(v);
  const steps: ToolStep[] = [];
  for (const row of rows) {
    const {id,label,label_en,status} = row ?? {};
    if (!field(id,128) || steps.some(step=>step.id===id) || !field(label,16) || !field(label_en,48) ||
        !["running","succeeded","failed","canceled"].includes(status) ||
        (status==="running" && steps.length!==rows.length-1)) return;
    steps.push({id,label,label_en,status});
  }
  return steps;
}

// Only committed counts and public labels. Never copy body, cards or invocation metadata into a note.
function mapMessages(rows: Row[], session: string, seen = new Set<string>()): Message[] {
  const messages: Message[] = [];
  for (const row of rows) {
    const summarized_messages = row.context_compaction?.summarized_messages;
    const compacted = Number.isSafeInteger(summarized_messages) && summarized_messages > 0;
    if (row.role !== "system" || row.engine_switch || (row.memory_update == null && row.tool_steps == null && !compacted && row.content)) {
      const message=mapMessage(row);
      if(message.topic_split){
        if(row.session_id && row.session_id!==session)delete message.topic_split;
        else if(validSplit(message.topic_split,message.message_id,session)){
          if(seen.has(message.message_id))continue;
          seen.add(message.message_id);
        }
      }
      messages.push(message);
      continue;
    }
    const {id, created_at, memory_update} = row;
    if (!session || row.session_id !== session || row.status !== "sent" ||
        typeof id !== "string" || !id.trim() || seen.has(id) ||
        typeof created_at !== "string" || !Number.isFinite(Date.parse(created_at))) continue;
    const note: Message = {message_id:id,position:row.position,created_at,role:"system",status:"sent",content:""};
    if (row.tool_steps != null) {
      const steps=publicSteps(row.tool_steps);
      if (!steps || memory_update!=null || compacted || row.content!=="" ||
          typeof row.activity_turn_id!=="string" || !row.activity_turn_id.trim()) continue;
      note.activity_turn_id=row.activity_turn_id;
      note.tool_steps=steps;
    } else if (memory_update != null) {
      const {added,edited,removed} = memory_update;
      if (row.content !== "" || ![added,edited,removed].every(n=>Number.isSafeInteger(n) && n>=0)) continue;
      const total = added + edited + removed;
      if (!total || !Number.isSafeInteger(total)) continue;
      note.memory_update = {added,edited,removed};
    } else if (compacted) {
      note.context_compaction = {summarized_messages};
    } else continue;
    seen.add(id);
    messages.push(note);
  }
  return messages;
}
const mapSession = (row: Row): Session => ({session_id:row.id,created_at:row.created_at,history_cleared_through:row.history_cleared_through??undefined,revision:row.revision,turn_revision:row.turn_revision,user_id:row.user_id,is_main:row.is_main,topic_status:row.topic_status,history_pending:row.history_pending,next_before_cursor:row.next_before_cursor,connector_id:row.connector_id,connector_kind:row.connector_kind,external_chat_id:row.external_chat_id,closed_at:row.closed_at,...(row.deleting_at?{deleting_at:row.deleting_at}:{}),chat_model:row.chat_model,chat_thinking:row.chat_thinking,source_bot_id:row.source_bot_id,collaboration_id:row.collaboration_id,chat_engine:typeof row.chat_engine==="string"&&row.chat_engine?row.chat_engine:null,bot_id:row.bot_id,title:row.title,updated_at:row.updated_at,last_message_at:row.last_message_at,last_message_preview:row.last_message_preview,handoff_preview:row.handoff_preview,last_read_at:row.last_read_at,status:row.runtime_activity?(row.runtime_activity.running?"running":"idle"):row.status,runtime_activity:row.runtime_activity,active_turn_id:row.active_turn_id,unread_count:row.unread_count,needs_you:row.needs_you??false,draft_attachments:row.draft_attachments||[],messages:mapMessages(row.messages||[],row.id)});
const publicModels = (rows: unknown): AgentModel[] => (Array.isArray(rows)?rows:[]).filter(m=>typeof m?.id==="string"&&m.id.length>0).map(m=>({id:m.id,owned_by:typeof m.owned_by==="string"?m.owned_by:undefined,...(typeof m.name==="string"?{name:m.name}:{}),...(typeof m.is_default==="boolean"?{is_default:m.is_default}:{}),...(Array.isArray(m.supported_thinking_levels)?{supported_thinking_levels:m.supported_thinking_levels.filter((v:unknown)=>typeof v==="string")}:{}),...(typeof m.default_thinking==="string"?{default_thinking:m.default_thinking}:{})}));
const publicAgentProbes = (rows: unknown): AgentCapability[] => (Array.isArray(rows)?rows:[]).filter(p=>typeof p?.engine==="string").map(p=>({engine:p.engine,supports_chat:p.supports_chat===true,...(typeof p.interactive_approval==="boolean"?{interactive_approval:p.interactive_approval}:{}),found:p.found===true,runnable:p.runnable===true,available:typeof p.available==="boolean"?p.available:undefined,...(p.managed===true?{managed:true,latest_version:p.latest_version,reason:p.reason,progress:p.progress}:{}),status:["available","unavailable","not_installed","ready","needs_login","update_available","update_required"].includes(p.status)?p.status:undefined,version:typeof p.version==="string"?p.version:undefined,default_model:typeof p.default_model==="string"?p.default_model:undefined,default_thinking:typeof p.default_thinking==="string"?p.default_thinking:undefined,models:publicModels(p.models)}));
// The skill write endpoints may return skill_id while snapshots use id.
function mapSkill(s: Row): Skill {
  return normalizeSkillMetadata<Skill>({skill_id:s.skill_id || s.id,name:s.name,description:s.description,version:String(s.version),
    scope:skillScope(s.scope),
    source_type:s.source_type==="external" || s.source_type==="link" ? "link" : "manual",
    source_ref:String(s.source_ref || ""),content:String(s.content || ""),builtin:s.builtin===true,
    recommended_roles:s.recommended_roles||[],tags:s.tags||[],
    ...(typeof s.recommended_skill_id==="string" || s.recommended_skill_id===null ? {recommended_skill_id:s.recommended_skill_id}:{}),
    ...(typeof s.reference_count==="number"?{reference_count:s.reference_count}:{}),
    ...(Array.isArray(s.references)?{references:s.references}:{}),
  });
}
const agentId = (node: string, engine: string) => node + ":" + engine;
const blank = (): Workspace => ({
  account: null,
  bots: [],
  sessions: [],
  workers: [],
  collaborations: [],
  tasks:[],
  avatar_pool:[],
  skills: [],
  nodes: [],
  schedules: [],
  schedule_limits: defaultScheduleLimits,
  notifications: [],
});
export function createRemoteApi(base: string, injectedCanvas?:SkiffApi["canvas"]): SkiffApi {
  const copy = (zh: string, en: string) => currentLanguage() === "zh" ? zh : en;
  const auth = new RemoteAuth(base);
  const seats = new SeatSession(base);
  let cache = blank(),
    userId = "",
    subject = "";
  type RunnerAttempt = {identity:string;userId:string;status:RunnerStartup;removed?:boolean;nodeId?:string};
  let runnerAttempt:RunnerAttempt|undefined;
  let runnerQueue=Promise.resolve();
  const runnerListeners=new Set<()=>void>();
  let cacheIdentity="", cursor="";
  const canvases=new Map<string,ReturnType<typeof coreCanvas>>();
  const canvasDigests=new Map<string,string>();
  let capable=false;
  function resetCanvases() {
    capable=false;
    for(const client of canvases.values())client.dispose?.();
    canvases.clear();
    canvasDigests.clear();
  }
  const canvas:NonNullable<SkiffApi["canvas"]>=injectedCanvas??((owner,id)=>{
    const identity=cacheIdentity, generation=accountGeneration;
    const botId=cache.sessions.find(s=>s.session_id===id)?.bot_id;
    const bot=hosts.snapshot?.bots.find(b=>b.id===botId);
    const current=()=>capable && !!identity && !!bot && generation===authGeneration() && identity===authIdentity() &&
      (getAuth()?.expiresAt??0)>Date.now() && cache.account?.user_id===owner &&
      cache.sessions.some(s=>s.session_id===id && !s.closed_at && !s.deleting_at &&
        hosts.confirmed?.bots.some(b=>b.id===s.bot_id && b.id===bot.id && b.host_epoch===bot.host_epoch && b.host_node_id===bot.host_node_id && b.host_online && b.online));
    if (!current())return;
    let client=canvases.get(id);
    if(!client?.state.active(owner,id)){
      client=coreCanvas(base,owner,id,current,work=>{
        return !!cache.sessions.find(s=>s.session_id===id)?.messages.some(m=>
          canvasSpec(m,work.message_id)?.version===work.version);
      },canvasDigests);
      canvases.set(id,client);
    }
    return client;
  });
  const device=(id:string)=>cache.nodes.find(n=>n.node_id===id);
  let hosts = new HostSync(device), accountGeneration = authGeneration();
  let unfilteredCache=blank();
  let offlineSinceLastLoad=false;
  // A receipt can precede the session delta. Do not reopen a decided card.
  async function request<T = Row>(
    path: string,
    method = "GET",
    body?: unknown,
    signal?: AbortSignal,
    expectedStatus?: number,
  ): Promise<T> {
    const nodeAction = /^\/api\/v1\/nodes\/[^/]+\/(?:update|agents\/[^/]+\/reset-credits(?:\/consume)?)$/.test(path);
    const titleRequest = path.endsWith("/title/generate") || (path.endsWith("/state") && (body as Row)?.title !== undefined);
    if(nodeAction)signal=AbortSignal.any([...(signal?[signal]:[]),AbortSignal.timeout(30_000)]);
    const protectedRequest = path.startsWith(mcpPath);
    const sensitive = protectedRequest || /^\/api\/v1\/nodes\/[^/]+\/tools(?:\/|$)/.test(path);
    const r = await authorizedFetch(base.replace(/\/$/, "") + path, {
      method,
      signal,
      ...(expectedStatus || nodeAction || titleRequest || path.endsWith("/chat") || path.includes("/messages?client_message_id=") ? {cache:"no-store",redirect:"error"} as const : {}),
      ...(sensitive ? {cache:"no-store",redirect:"error",keepalive:path.endsWith("/cancel")} as const : {}),
      ...((path.startsWith(workspacePath)||path.startsWith("/api/v1/workspace/")||path.startsWith("/api/v1/bots")||path.startsWith("/api/v1/search?")||path==="/api/v1/me/profile"||path==="/api/me")?{cache:"no-store" as const}:{}),
      headers: {
        Accept: "application/json",
        ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    }, method==="GET" || (!expectedStatus && !titleRequest && !nodeAction && !protectedRequest && !path.endsWith("/chat")));
    if (r.status === 401) {
      throw new RemoteRequestError(copy("登录已过期，请重新登录", "Your session expired. Sign in again."),401);
    }
    if (!r.ok) {
      const response = await r.json().catch(() => ({}));
      if (titleRequest) throw new RemoteRequestError("Title request failed", r.status, undefined, response?.code);
      // Do not carry arbitrary CLI/provider diagnostics into client errors.
      if (sensitive) {
        const code = response?.code ?? (!protectedRequest && typeof response?.error === "string" ? response.error.match(/^(DEVICE_TOOL_[A-Z_]+|operation_not_found|route_not_found)(?::|$)/)?.[1] : undefined);
        throw new RemoteRequestError(copy("请求失败", "Request failed"),r.status,undefined,typeof code === "string" ? code : undefined);
      }
      if (path.endsWith("/chat")) {
        const gatewayCodes=["bad_gateway","identity_unavailable","protection_state_unavailable","rate_limit_exceeded",
          "concurrency_limit_exceeded","duplicate_request_limit_exceeded","request_body_too_large","insufficient_scope",
          "unauthorized","invalid_access_token","invalid_request_path","workload_principal_not_supported"];
        const code=typeof response?.code==="string" && response.code.trim() ? response.code :
          gatewayCodes.includes(response?.error) ? response.error : undefined;
        const request=body as {session_id?:string;new_session_id?:string};
        const saved=response?.session_id===(request.session_id??request.new_session_id) && typeof response?.message_id==="string";
        const message=code==="APPROVAL_EXPIRED" ? copy("审批已超时，请重新发起。", "Approval timed out. Please request again.") :
          copy("消息请求失败","Message request failed");
        throw new RemoteRequestError(message,r.status,saved?response.message_id:undefined,code);
      }
      if (response?.code === "APPROVAL_EXPIRED")
        throw new RemoteRequestError(copy("审批已超时，请重新发起。", "Approval timed out. Please request again."),r.status,response.message_id,response.code);
      throw new RemoteRequestError(quotaErrorMessage(response.code) || attachmentErrorMessage(response.code) || response.message || response.error || copy("服务请求失败 (", "Request failed (") + r.status + ")",r.status,response.message_id,response.code,response.status);
    }
    if(expectedStatus && r.status!==expectedStatus)throw Error("Unconfirmed topic response");
    if(titleRequest && r.status!==200)throw Error("Unconfirmed title");
    if(path.endsWith("/chat") && (body as Row)?.canvas_states && r.status!==202)throw Error("Unconfirmed canvas admission");
    if(nodeAction&&path.endsWith("/update")&&r.status!==202)throw new RemoteRequestError("Invalid update response",r.status);
    return r.status === 204 ? (undefined as T) : ((await r.json()) as T);
  }
  const toolPath = (node:string) => "/api/v1/nodes/"+encodeURIComponent(node)+"/tools";
  const path = (part: string) => "/api/v1" + part;
  function titleTarget(session: Session, signal: AbortSignal) {
    const generation=accountGeneration, identity=cacheIdentity;
    return () => {
      signal.throwIfAborted();
      const current=cache.sessions.find(s=>s.session_id===session.session_id && s.bot_id===session.bot_id);
      if(!current || current.is_main || current.topic_status==="archived" || current.deleting_at || (current.user_id && current.user_id!==userId) ||
        generation!==authGeneration() || identity!==authIdentity() ||
        !cache.bots.some(b=>b.bot_id===session.bot_id && !b.deleting_at))
        throw new RemoteRequestError("Chat unavailable",403,undefined,"SESSION_ACCESS_DENIED");
      return current;
    };
  }
  async function topicRequest(bot:string,part:string,method="GET",body?:unknown,expected=200) {
    const identity=cacheIdentity,generation=accountGeneration;
    const check=()=>{
      if(!identity || identity!==authIdentity() || generation!==authGeneration() || cache.account?.user_id!==userId ||
        !cache.bots.some(b=>b.bot_id===bot && !b.deleting_at))throw Error("Topic unavailable");
    };
    check();
    const result=await request(path(part),method,body,AbortSignal.timeout(20000),expected);
    check();
    return result;
  }

  function topicRow(row:Row,bot:string,status:TopicStatus|null) {
    if(!row || typeof row.id!=="string" || !row.id.trim() || row.user_id!==userId || row.bot_id!==bot ||
      row.is_main!==(status===null) || row.topic_status!==status || row.deleting_at ||
      row.connector_kind || row.connector_id || row.external_chat_id || typeof row.title!=="string" ||
      (status!=="archived" && row.closed_at))throw Error("Invalid topic");
    return mapSession({...row,history_pending:row.history_pending??!Array.isArray(row.messages)});
  }

  // A newly created or paged topic can precede its workspace delta. Register
  // missing IDs for /messages and title operations without replacing live rows.
  function register(rows:Session[]) {
    const ids=new Set(unfilteredCache.sessions.map(s=>s.session_id));
    const extra=rows.filter(row=>!ids.has(row.session_id));
    if(!extra.length)return;
    unfilteredCache={...unfilteredCache,sessions:[...unfilteredCache.sessions,...extra]};
    cache=publicWorkspace(unfilteredCache);
  }
  const topics:TopicClient={
    async list(bot,status,limit,offset) {
      const page=await topicRequest(bot,"/bots/"+encodeURIComponent(bot)+"/topics?"+new URLSearchParams({
        status,limit:String(limit),offset:String(offset),
      }));
      const main_session=topicRow(page.main_session,bot,null);
      if(page.items===null)page.items=[];
      if(!Array.isArray(page.items) || typeof page.has_more!=="boolean" || page.items.length>limit ||
        (!page.items.length && page.has_more))throw Error("Invalid page");
      const items:Session[]=page.items.map((row:Row)=>topicRow(row,bot,status));
      const rows=[main_session,...items];
      if(new Set(rows.map(row=>row.session_id)).size!==rows.length)throw Error("Duplicate topic");
      register(rows);
      return {main_session,items,has_more:page.has_more};
    },
    async create(bot,title) {
      if(!validTopicTitle(title))throw Error("Invalid title");
      const row=await topicRequest(bot,"/bots/"+encodeURIComponent(bot)+"/topics","POST",{title:title.trim()},201);
      const topic=topicRow(row,bot,"active");
      register([topic]);
      return topic;
    },
    async change(session,status) {
      if(session.is_main!==false || !session.topic_status)throw Error("Invalid target");
      const row=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/topic","PATCH",{status});
      if(row.id!==session.session_id)throw Error("Invalid target");
      return topicRow(row,session.bot_id,status);
    },
    async decide(session,proposal_id,decision,title) {
      if(session.is_main!==true || !session.messages.some(m=>m.message_id===proposal_id && m.role==="assistant" &&
        m.topic_split?.status==="pending" && validSplit(m.topic_split,proposal_id,session.session_id)) ||
        decision==="accept" && title!==undefined && !validTopicTitle(title))throw Error("Invalid proposal");
      const result=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/topic-split",
        "POST",{proposal_id,decision,...(decision==="accept" && title!==undefined?{title:title.trim()}:{})});
      const {topic_split}=result;
      if(!validSplit(topic_split,proposal_id,session.session_id) ||
        topic_split.status!==(decision==="accept"?"accepted":"declined"))throw Error("Invalid decision");
      if(decision==="decline")return {topic_split};
      const target=topicRow(result.session,session.bot_id,"active");
      if(target.session_id!==result.session_id || result.session_id!==topic_split.session_id)throw Error("Invalid target");
      register([target]);
      return {topic_split,session:target};
    },
    async proposal(session,id) {
      const params=new URLSearchParams({message_limit:"1",message_id:id});
      const page=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/messages?"+params);
      const item=page.items.find((m:Row)=>m.id===id && m.role==="assistant" && m.session_id===session.session_id);
      if(!item || !validSplit(item.topic_split,id,session.session_id))throw new RemoteRequestError("Missing proposal",404);
      return item.topic_split;
    },
  };
  const connectorPath = (botId: string, id?: string) =>
    path("/bots/" + encodeURIComponent(botId) + "/connectors" + (id === undefined ? "" : "/" + encodeURIComponent(id)));
  const get = (part: string) => request<Row[]>(path(part));
  const write = (part: string, method: string, body?: unknown) =>
    request<Row>(path(part), method, body);
  // Native configuration/start can involve slow subprocess probes. Serialize
  // it independently of the snapshot queue, and never hold up a workspace read.
  function queueRunner(work:()=>Promise<void>) {
    const next=runnerQueue.then(work);
    const settled=next.catch(()=>{});
    runnerQueue=settled;
    return settled;
  }
  function currentRunner() {
    return runnerAttempt && accountGeneration===authGeneration() && runnerAttempt.identity===authIdentity() &&
      runnerAttempt.userId===userId ? runnerAttempt : undefined;
  }
  const notifyRunner=()=>runnerListeners.forEach(notify=>notify());
  // An unanswered IPC must not block retries or a subsequent account's queue.
  async function runnerIPC(call:()=>Promise<RunnerState>,ms=8000) {
    let timeout:ReturnType<typeof setTimeout>|undefined;
    try {
      return await Promise.race([
        call(),new Promise<never>((_,reject)=>{timeout=setTimeout(()=>reject(Error("Local device timeout")),ms);}),
      ]);
    } finally {clearTimeout(timeout);}
  }
  async function readRunnerStatus() {
    const bridge=desktop;
    if(!bridge)return null;
    // Only a probe begun after startup can report a subsequent process exit.
    const attempt=currentRunner();
    const started=attempt?.status==="ready";
    const local=await runnerIPC(()=>bridge.runnerStatus(),5000).catch(()=>null);
    if(started && !attempt.removed && currentRunner()===attempt && local?.running===false && local.node_id===attempt.nodeId){
      attempt.status="failed";
      notifyRunner();
    }
    return local;
  }
  function initializeRunner(identity:string,uid:string,status?:Promise<RunnerState|null>,retry=false) {
    const bridge=desktop;
    if(!bridge||!identity||!uid)return Promise.resolve();
    const previous=currentRunner();
    if(previous && (!retry||previous.status!=="failed"))return runnerQueue;
    const attempt:RunnerAttempt={identity,userId:uid,status:"pending"};
    runnerAttempt=attempt;
    const current=()=>currentRunner()===attempt;
    const work=queueRunner(async()=>{
      try {
        if(!current())return;
        const local=await (status??readRunnerStatus());
        if(!current())return;
        if(!local?.node_id)throw Error("Local device unavailable");
        attempt.nodeId=local.node_id;
        await request("/api/v1/nodes/register-device", "POST", {
          node_id: local.node_id,
          name: local.name || bridge.hostname,
          device_type: "desktop",
          os_version: local.os_version,
          supports_agents: true,
          supports_file_transfer: local.supports_file_transfer ?? true,
          supports_terminal: local.supports_terminal ?? true,
          supports_remote_desktop: local.supports_remote_desktop ?? false,
          mcp_capabilities: [],
        },AbortSignal.timeout(8000));
        if(!current())return;
        const agents=await request<Row[]>(path("/nodes/"+encodeURIComponent(local.node_id)+"/agents"),"GET",undefined,AbortSignal.timeout(8000));
        if(!current())return;
        const session=getAuth();
        if(!session)throw Error("Login changed");
        const configured=await runnerIPC(()=>bridge.configureRunner({
          server:gateway,user_id:uid,token:session.token,agents:agents.filter(a=>Object.hasOwn(deviceEngineNames,a.engine)).map(a=>({kind:a.engine,enabled:a.enabled})),
        }));
        if(!current())return;
        if(!configured?.configured)throw Error("Local device unavailable");
        const started=await runnerIPC(()=>bridge.startRunner());
        if(!current())return;
        if(!started?.running)throw Error("Local device unavailable");
        attempt.status="ready";
        // Manual retries have their own awaited workspace read.
        if(!retry)globalThis.window?.dispatchEvent?.(new Event("paico:local-host-ready"));
      } catch {
        if(!current())return;
        attempt.status="failed";
      }
      notifyRunner();
    });
    notifyRunner();
    return work;
  }
  function stopLocalRunner() {
    const bridge=desktop;
    if(!bridge)return;
    void queueRunner(async()=>{try{await runnerIPC(()=>bridge.stopRunner());}catch{/* Local stop must not block sign-out or workspace rendering. */}});
  }
  function resetLocalRunner() {
    if(runnerAttempt)stopLocalRunner();
    runnerAttempt=undefined;
    notifyRunner();
  }
  let loading: Promise<unknown> = Promise.resolve();
  function queueLoad(signal?: AbortSignal, options?: WorkspaceSyncOptions, authenticated?:(shell:Workspace)=>void): Promise<Workspace> {
    const history = options?.history;
    const next = loading.then(()=>history ? loadHistory(history, signal) : loadSnapshot(signal, options, authenticated));
    loading = next.catch(() => {});
    return next;
  }
  function load(signal?:AbortSignal, authenticated?:(shell:Workspace)=>void): Promise<Workspace> { return queueLoad(signal,undefined,authenticated); }
  function sync(options: WorkspaceSyncOptions = {}): Promise<Workspace> { return queueLoad(options.signal, options); }
  async function loadHistory({id,before,after,through,latest}:NonNullable<WorkspaceSyncOptions["history"]>, signal?:AbortSignal) {
    const identity=authIdentity(), generation=authGeneration();
    const original=unfilteredCache.sessions.find(s=>s.session_id===id);
    if(!original || identity!==cacheIdentity) return cache;
    const focus=original.historyFocus;
    if(before && before!==(focus ? focus.before : original.next_before_cursor))return cache;
    if(after && after!==focus?.after)return cache;
    if(!through && !before && !after && !latest && !original.history_pending)return cache;

    let page:Row|undefined;
    if(!latest || original.history_pending){
      const params=new URLSearchParams({message_limit:"48"});
      if(through)params.set("message_id",through);
      else if(before)params.set("before_cursor",before);
      else if(after)params.set("after_cursor",after);
      page=await request<Row>(path("/sessions/"+encodeURIComponent(id)+"/messages?"+params),"GET",undefined,signal);
      if(authIdentity()!==identity || cacheIdentity!==identity || generation!==authGeneration())
        throw new DOMException("Account changed","AbortError");
      signal?.throwIfAborted();
    }
    const received=mapMessages(page?.items.filter((m:Row)=>m.session_id===id || (!through && !m.session_id))??[],id);
    if(through && !received.some(m=>m.message_id===through))throw new RemoteRequestError(copy("找不到这条消息","Message unavailable"),404);
    const sessions=unfilteredCache.sessions.map(s=>{
      if(s.session_id!==id || s.bot_id!==original.bot_id || s.history_cleared_through!==original.history_cleared_through || s.created_at!==original.created_at)return s;
      if(!page)return {...s,historyFocus:undefined};
      const rows=s.is_main ? keepDecisions(received,key=>knownSplit(s,key)) : received;
      if(through)return {...s,historyFocus:{messages:rows,before:page.next_before_cursor,after:page.next_after_cursor}};
      const browsing=focus && (before || after);
      const keep=browsing ? focus.messages : before || s!==original ? s.messages : [];
      const ids=new Set(keep.map(m=>m.message_id));
      const extra=rows.filter(m=>!ids.has(m.message_id));
      const messages=after ? [...keep,...extra] : [...extra,...keep];
      if(browsing)return {...s,historyFocus:{messages,
        before:before ? page.next_before_cursor : focus.before,
        after:after ? page.next_after_cursor : focus.after}};
      return {...s,messages,history_pending:undefined,next_before_cursor:page.next_before_cursor,historyFocus:undefined};
    });
    unfilteredCache={...unfilteredCache,sessions:reconcileResources(unfilteredCache.sessions,sessions)};
    cache=publicWorkspace(unfilteredCache);
    return cache;
  }
  async function offlineWorkspace():Promise<Workspace> {
    hosts.connection(false);
    offlineSinceLastLoad=true;
    const identity=authIdentity()||desktopAuthIdentity(),authState=getDesktopAuthState(),session=getAuth();
    const email=authState.email||session?.email||"";
    const account=identity&&cacheIdentity===identity?cache.account:null;
    // A local-only shell deliberately does not persist or synthesize any
    // cloud business data. Never reuse a snapshot from another login.
    const previous=account?cache:blank();
    let timeout:ReturnType<typeof setTimeout>|undefined;
    const local=await Promise.race([readRunnerStatus(),new Promise<null>(resolve=>{timeout=setTimeout(()=>resolve(null),150);})]);
    clearTimeout(timeout);
    if(getDesktopAuthState().status==="signed_out"&&!getAuth())return blank();
    if(identity!==(authIdentity()||desktopAuthIdentity()))throw new DOMException("登录身份已切换","AbortError");
    const localNode:Node|undefined=local?.node_id?{
      node_id:local.node_id,name:local.name||desktop?.hostname||"本机",
      type:"device",device_type:"desktop",local:true,owned:true,online:local.running,
      os_version:local.os_version,supports_agents:true,
      supports_file_transfer:local.supports_file_transfer,
      supports_terminal:local.supports_terminal,
      supports_remote_desktop:local.supports_remote_desktop,
      agents:(local.agents||[]).map(agent=>({agent_id:agentId(local.node_id!,agent.kind),kind:agent.kind,enabled:agent.enabled})),
    }:undefined;
    const nodes=previous.nodes.filter(node=>node.node_id!==localNode?.node_id).map(node=>({...node,online:false}));
    if(localNode)nodes.unshift({...previous.nodes.find(node=>node.node_id===localNode.node_id),...localNode});
    return {
      ...previous,offline:true,
      account:account??{user_id:"local:"+(authState.loginId||session?.loginId||email),name:authState.name||session?.name||email.split("@")[0]||(currentLanguage()==="zh"?"派派协作":"PaiCo"),email},
      nodes,
    };
  }
  async function findAdmission({session,key,quote,onCanvasReceipt}:NonNullable<WorkspaceSyncOptions["admission"]>, signal?:AbortSignal) {
    const identity=authIdentity(), id=session.session_id;
    let params=new URLSearchParams({client_message_id:key});
    const seen=new Set<string>();
    // Legacy servers may ignore the filter. Only follow cursors, never trust item order.
    for(let i=0;i<3;i++){
      const page=await request<Row>(path("/sessions/"+encodeURIComponent(id)+"/messages?"+params),"GET",undefined,signal);
      if(identity!==authIdentity()||identity!==cacheIdentity)return;
      if(onCanvasReceipt && (page.items?.length!==1 || page.items[0].session_id!==id ||
          typeof page.items[0].id!=="string" || page.next_before_cursor))return;
      const hit=page.items.find((m:Row)=>(m.session_id??id)===id&&m.id&&m.role==="user"&&m.client_message_id===key&&m.quote?.message_id===quote);
      if(hit){
        const current=unfilteredCache.sessions.find(s=>s.session_id===id)??session;
        if(current.bot_id!==session.bot_id)return;
        const row=mapMessage(hit);
        unfilteredCache=mergeChatReceipt(unfilteredCache,current,row);
        if(!signal?.aborted)onCanvasReceipt?.(row);
        cache=publicWorkspace(unfilteredCache);
        return cache;
      }
      if(onCanvasReceipt)return;
      const cursor=page.next_before_cursor;
      if(!cursor||seen.has(cursor))break;
      seen.add(cursor);
      params=new URLSearchParams({message_limit:"30",before_cursor:cursor});
    }
  }

  async function loadSnapshot(signal?:AbortSignal, options?: WorkspaceSyncOptions, authenticated?:(shell:Workspace)=>void): Promise<Workspace> {
    signal?.throwIfAborted();
    if(seats.view)return blank();
    if(desktop&&!seats.blocked&&(isDesktopAuthRestoring()||(getAuth()&&globalThis.navigator?.onLine===false))){
      if(options?.canCommit && hosts.deviceDisplay)throw new TypeError("Offline");
      return offlineWorkspace();
    }
    const identity=authIdentity(), generation=authGeneration();
    try{
      if(options?.admission){
        const confirmed=await findAdmission(options.admission,signal).catch(()=>undefined);
        if(confirmed){
          // Exact lookup proves admission but doesn't refresh needs_you or the task.
          if(!options.admission.quote || !options.domains?.includes("tasks"))return confirmed;
          try { return await loadOnlineSnapshot(signal,options,authenticated); }
          catch(error){
            if(identity!==authIdentity() || generation!==authGeneration() || error instanceof RemoteRequestError && error.status<500)throw error;
            return confirmed;
          }
        }
        signal?.throwIfAborted();
        if(identity!==authIdentity())throw new DOMException("Account changed","AbortError");
      }
      const timeout=desktop || authenticated ? AbortSignal.timeout(8000):undefined;
      return await loadOnlineSnapshot(signal&&timeout?AbortSignal.any([signal,timeout]):signal||timeout, options, authenticated);
    }catch(error){
      signal?.throwIfAborted();
      if(staleHost(error) || authIdentity()!==identity&&!isDesktopAuthRestoring())throw error;
      if(error instanceof RemoteRequestError && [401,403].includes(error.status) && generation===authGeneration() && identity===authIdentity()){
        void mediaCache?.forget();
        hosts.revoke();
      }
      if(desktop&&!seats.blocked&&!(options?.canCommit && hosts.deviceDisplay)&&(isDesktopAuthRestoring()||getAuth())&&
          !(error instanceof RemoteRequestError&&error.status>=400&&error.status<500&&![408,429].includes(error.status)))return offlineWorkspace();
      throw error;
    }
  }
  async function loadOnlineSnapshot(signal?:AbortSignal, options?: WorkspaceSyncOptions, authenticated?:(shell:Workspace)=>void): Promise<Workspace> {
    signal?.throwIfAborted();
    const identity=authIdentity();
    const generation = authGeneration();
    if(cacheIdentity!==identity || generation!==accountGeneration){
      hosts.reset();
      hosts=new HostSync(device);
      accountGeneration=generation;
      resetCanvases();resetLocalRunner();void clearUserAvatarCache();cache=blank();unfilteredCache=blank();cursor="";cacheIdentity=identity;
    }
    const user = await validAuth();
    if (!user) {
      resetCanvases();
      if(desktop&&isDesktopAuthRestoring())return offlineWorkspace();
      void mediaCache?.forget();
      hosts.reset();
      void clearUserAvatarCache();
      userId = "";
      subject = "";
      cache = blank(); unfilteredCache=blank(); cursor="";
      return cache;
    }
    let snapshot:WorkspaceSnapshot|undefined, partial=false;
    let hostState:HostSnapshot|undefined;
    const readyAttempt=currentRunner()?.status==="ready"?runnerAttempt:undefined;
    let batch=hosts.begin(options?.domains,options?.receiptBot);
    // Node refreshes can read local runner state alongside the network. On
    // unrelated deltas no native IPC is needed.
    let localStatus=options&&cursor&&(options.domains?.includes("nodes")||offlineSinceLastLoad)?readRunnerStatus():undefined;
    // The cursor is private to this in-memory account cache. A gap or an old
    // server can request a fresh snapshot without discarding the visible cache.
    if (options && cursor && cache.account && userId && subject && !hosts.requiresFull) {
      const params=new URLSearchParams({since:cursor,message_limit:"30"});
      const domains=hosts.snapshot ? batch.domains : options.domains;
      if(domains?.length)params.set("domains",[...new Set(domains)].join(","));
      if(options.historyId)params.set("history_id",options.historyId);
      if(options.sessionIds?.length)params.set("session_ids",[...new Set(options.sessionIds)].join(","));
      try {
        const delta=await request<WorkspaceSnapshot>(workspacePath+"/delta?"+params,"GET",undefined,signal);
        if(!delta.resync_required && typeof delta.cursor==="string" && delta.cursor){
          if (hosts.snapshot || delta.host_schema_version !== undefined) hostState=batch.decode(delta,true);
          snapshot=delta;partial=true;
        }
      }catch(e){
        // Older deployments don't expose the delta route. Other transient
        // failures must retry the same cursor instead of fetching repeatedly.
        if(!(e instanceof InvalidHostSnapshot || e instanceof RemoteRequestError&&[404,405].includes(e.status)))throw e;
      }
      if (!partial && hosts.snapshot) {hosts.invalidate(true);batch=hosts.begin();}
    }
    if(authIdentity()!==identity)throw new DOMException("登录身份已切换","AbortError");
    if(!snapshot&&!(userId&&subject&&seats.takeActivation())){
      let me: { subject: string; user_id: string; seat?: Partial<Seat> };
      try {me=await request("/api/me","GET",undefined,signal);}
      catch(e){if(!getAuth())return blank();throw e;}
      if(authIdentity()!==identity)throw new DOMException("登录身份已切换","AbortError");
      if(!me||typeof me.user_id!=="string"||!me.user_id.trim()||typeof me.subject!=="string"||!me.subject.trim())
        throw new RemoteRequestError(copy("无法确认登录身份","Invalid identity"),403);
      if(generation!==authGeneration())throw new DOMException("Account changed","AbortError");
      if((partial || hosts.snapshot) && (userId!==me.user_id||subject!==me.subject)){
        hosts.reset();
        throw new DOMException("Account changed","AbortError");
      }
      userId=me.user_id;subject=me.subject;
      if(!await seats.admit(me.seat)){
        void mediaCache?.forget();
        hosts.reset();
        cursor="";
        cache=unfilteredCache=blank();
        return cache;
      }
    }
    if(authIdentity()!==identity||generation!==authGeneration()||seats.blocked)throw new DOMException("Login changed","AbortError");
    if(!partial||snapshot?.nodes)localStatus??=readRunnerStatus();
    const account = {user_id:userId,name:user.name||user.email.split("@")[0],email:user.email};
    if(!snapshot){
      if(userId && subject && generation===authGeneration())authenticated?.({...blank(),account,loading:true});
      const params=new URLSearchParams({message_limit:"30"});
      if(options?.historyId)params.set("history_id",options.historyId);
      snapshot=await request<WorkspaceSnapshot>(workspacePath+"?"+params,"GET",undefined,signal);
      if (hosts.snapshot || snapshot.host_schema_version !== undefined) {
        try { hostState=batch.decode(snapshot,false); }
        catch (error) {
          hosts.invalidate(true);
          if (hosts.snapshot || snapshot.host_schema_version === 1) throw error;
          // Unsupported schema on first load: history only, no host baseline.
        }
      }
    }
    const previous=partial?unfilteredCache:blank();
    const {bots,skills,nodes,workers}=snapshot;
    const profile = snapshot.profile !== undefined
      ? normalizeUserProfile(snapshot.profile, userId)
      : previous.profile ?? { user_id: userId, avatar_url: null, avatar_sha256: null, avatar_updated_at: null };
    const avatar_pool=partial||cache.account?.user_id===userId&&cache.avatar_pool.length?cache.avatar_pool:await request<AvatarAsset[]>("/api/v1/bot-avatars","GET",undefined,signal);
    const local=await Promise.race([localStatus??Promise.resolve(null),Promise.resolve(null)]);
    const localNodeId=readyAttempt?.identity===identity && readyAttempt.userId===userId ? readyAttempt.nodeId : undefined;
    const mappedNodes: Node[] = nodes ? nodes.map((n) => ({
      node_id: n.node_id as string,
      created_at: n.created_at,
      name: String(n.name ?? ""),
      alias: typeof n.alias === "string" ? n.alias : "",
      ephemeral:Boolean(n.ephemeral),
      type: (n.device_type==="cloud" ? "cloud" : "device") as "cloud" | "device",
      online: Boolean(n.online),
      accepting_work: n.accepting_work !== false,
      local: n.node_id===localNodeId && n.owned===true && n.device_type==="desktop",
      device_type: n.device_type as DeviceType,
      node_update: n.node_update,
      update_status: n.update_status,
      os_version: typeof n.os_version === "string" && n.os_version.trim() ? n.os_version.trim() : undefined,
      supports_agents: n.supports_agents===true,
      supports_file_transfer: n.supports_file_transfer===true,
      supports_terminal: n.supports_terminal===true,
      supports_remote_desktop: n.supports_remote_desktop===true,
      mcp_capabilities: n.mcp_capabilities || [],
      owned: n.owned===true,
      metrics: n.metrics ?? undefined,
      default_worker_engine: n.default_worker_engine || null,
      tools:Array.isArray(n.tools) ? n.tools : undefined,
      agent_probes:desktop?.isDesktop && n.device_type==="desktop" && !Array.isArray(n.agent_probes) ? undefined : publicAgentProbes(n.agent_probes),
      agents: (n.agents || []).map((a: Row) => ({
        agent_id:agentId(n.node_id,a.engine),record_id:a.id,kind:a.engine,name:a.name,enabled:a.enabled,auth_status:a.auth_status,ready:a.ready,runnable:a.runnable??n.agent_probes?.find((p:Row)=>p.engine===a.engine)?.runnable,reason:a.reason||n.agent_probes?.find((p:Row)=>p.engine===a.engine)?.reason,quota:a.quota??undefined,model:a.model??null,thinking:a.thinking??null,
      })),
    })) : previous.nodes;
    if (nodes) {
      const byId=new Map(previous.nodes.map(n=>[n.node_id,n]));
      for(const node of mappedNodes){
        const old=byId.get(node.node_id);
        if(old && old.created_at===node.created_at) {
          if(sameSnapshot(node.tools,old.tools))node.tools=old.tools;
          if(sameSnapshot(node.agents,old.agents))node.agents=old.agents;
        }
      }
    }
    if (nodes && localNodeId) {
      const existing = mappedNodes.find((n) => n.node_id === localNodeId);
      if (existing) {
        existing.os_version ??= local?.os_version;
      }
      // A device removed on another client stays removed until its next
      // explicit login. Never invent a remote node from local runner status.
      else if(local?.running!==false&&readyAttempt&&runnerAttempt===readyAttempt&&!readyAttempt.removed){
        readyAttempt.removed=true;
        stopLocalRunner();
      }
    }
    const mappedBots:Bot[]=bots?bots.map(b=>({
      connectors: Array.isArray(b.connectors) ? b.connectors as MemberConnector[] : [],
      bot_id:b.id,host_node_id:b.host_node_id,chat_engine:b.chat_engine,chat_model:typeof b.chat_model==="string" ? b.chat_model : null,chat_thinking:b.chat_thinking,kind:b.kind,last_node_id:b.last_node_id,last_engine:b.last_engine||null,role_type:b.role_type,deleting_at:b.deleting_at??null,
      ...(b.setup_status===undefined ? {} : {setup_status:setupStatus(b.setup_status)}),
      ...(b.setup_status==="failed" && typeof b.setup_error==="string" && {setup_error:b.setup_error}),
      name:b.name,summary:b.summary||b.purpose||"",avatar:b.avatar,avatar_file_id:b.avatar_file_id,avatar_filename:b.avatar_filename,color:"teal",soul:b.persona,skill_ids:b.skill_ids||[],
    })):previous.bots;
    const mappedSkills=Array.isArray(skills)?skills.filter(s=>s && s.builtin!==true).map(mapSkill):previous.skills;
    const known=new Map((unfilteredCache.account?.user_id===userId ? unfilteredCache.sessions : []).map(s=>[s.session_id,s]));
    const ordinary=reconcileResources(unfilteredCache.account?.user_id===userId?unfilteredCache.sessions:[],
      (snapshot.sessions||[]).map(row=>mergeMessageChanges(known.get(row.id),mapSession(row),row.changed_message_ids)));
    const sessions=snapshot.sessions||snapshot.session_ids?recentSessions(mergeSessionDelta(previous.sessions,snapshot.sessions?ordinary:undefined,snapshot.session_ids))
      : !partial && unfilteredCache.account?.user_id===userId
        ? unfilteredCache.sessions.filter(s=>mappedBots.some(b=>b.bot_id===s.bot_id)) : previous.sessions;
    if(authIdentity()!==identity || authGeneration()!==generation)throw new DOMException("登录身份已切换","AbortError");
    signal?.throwIfAborted();
    const next:Workspace = {
      account,
      show_onboarding_guide:cache.show_onboarding_guide===false ? false :
        typeof snapshot.show_onboarding_guide==="boolean" ? snapshot.show_onboarding_guide : previous.show_onboarding_guide,
      profile,
      avatar_pool,
      bots: shareRows(previous.bots,mappedBots,b=>b.bot_id),
      collaborations: snapshot.collaborations ?? previous.collaborations,
      sessions:bots ? sessions.filter(s=>mappedBots.some(b=>b.bot_id===s.bot_id)) : sessions,
      tasks:snapshot.tasks ?? previous.tasks,
      skills: mappedSkills,
      nodes: shareRows(previous.nodes,mappedNodes,n=>n.node_id),
      schedules: snapshot.schedules?.map(task => task.timezone ? task : {
        ...task, timezone: systemZone() || profile?.preferred_timezone || profile?.default_timezone || ""
      }) ?? previous.schedules,
      schedule_limits: snapshot.schedule_limits ?? previous.schedule_limits,
      notifications: snapshot.notifications?.filter(n => n.status === "pending") ?? previous.notifications,
      workers: workers ? workers.filter(w => !w.user_id || w.user_id === userId).map((w) => ({
        worker_id: w.id, updated_at:w.updated_at, started_at:w.started_at, stop_id:w.stop_id,
        session_id: w.session_id,
        task_id: w.task_id,
        node_id: w.node_id,
        bot_id: w.bot_id,
        title: w.task,
        agent_id: agentId(w.node_id, w.engine),
        status:
          w.status === "succeeded"
            ? "completed"
            : ["cancelled","canceled"].includes(w.status)
              ? "canceled"
              : w.status,
        progress: w.status === "succeeded" ? 100 : 0,
        detail: w.status === "failed" && typeof w.log_summary === "string" && w.log_summary.startsWith("runtime unavailable: "+quotaExceededCode)
          ? quotaErrorMessage(quotaExceededCode) || w.log_summary
          : w.log_summary || (w.status === "waiting_user" ? "" : w.status),
        progress_known: w.status === "succeeded",
        model: w.model??null,
        thinking: w.thinking??null,
      })) : previous.workers,
    };
    if(options?.canCommit && !options.canCommit())throw new DOMException("Stale host response","AbortError");
    const commit=()=>{
      unfilteredCache=next;
      cache=publicWorkspace(unfilteredCache);
      cursor=typeof snapshot.cursor==="string"?snapshot.cursor:"";
    };
    if (hostState) batch.publish(hostState,commit);
    else commit();
    if(snapshot.capabilities?.canvas!==1)resetCanvases();
    else {
      capable=true;
      for(const [id,client] of canvases)if(!client.state.active(userId,id)){
        client.dispose?.();canvases.delete(id);
      }
    }
    const recovering=offlineSinceLastLoad;
    offlineSinceLastLoad=false;
    if(!partial||recovering)void initializeRunner(identity,userId,localStatus??readRunnerStatus());
    return cache;
  }
  async function reopenTask(taskId:string,summary?:string,version?:number):Promise<Workspace> {
    const identity=authIdentity(),generation=authGeneration();
    const changed=()=>identity!==authIdentity()||generation!==authGeneration();
    // Serialize the write with snapshot reads so an in-flight older snapshot
    // cannot overwrite the authoritative task response. Later deltas still win.
    const operation=loading.then(async()=>{
      if(changed())throw new DOMException("登录身份已切换","AbortError");
      const {has_active_workers,...task}=await request<Task & {has_active_workers:boolean}>(
        path("/tasks/"+encodeURIComponent(taskId)+"/reopen"),"POST",{summary,expected_version:version});
      if(changed())throw new DOMException("登录身份已切换","AbortError");
      if(cacheIdentity===identity && accountGeneration===generation){
        const insert=(rows:Task[])=>
          [task,...rows.filter(t=>t.id!==task.id)].sort((a,b)=>Date.parse(b.updated_at)-Date.parse(a.updated_at)||a.id.localeCompare(b.id));
        unfilteredCache={...unfilteredCache,
          tasks:insert(unfilteredCache.tasks)};
        cache=publicWorkspace(unfilteredCache);
      }
      return has_active_workers;
    });
    loading=operation.catch(()=>{});
    const has_active_workers=await operation;
    let state:Workspace;
    try{state=await sync({domains:["tasks"]});}
    catch(e){
      if(changed()||!cache.account)throw e;
      // The write succeeded; the next SSE/foreground sync will reconcile any
      // newer changes. Do not tell the user the committed operation failed.
      state=cache;
    }
    if(changed())throw new DOMException("登录身份已切换","AbortError");
    return {...state,has_active_workers};
  }
  function decisionFields({task_id, activity_id}: DecisionRef) {
    if (!task_id?.trim() || !activity_id?.trim()) throw new RemoteRequestError("Invalid decision reference", 409);
    return {task_id, activity_id};
  }
  function requirePhysical(id:string) {
    if(cache.nodes.some(n=>n.node_id===id && n.type==="cloud"))
      throw Error(copy("此设备不支持该操作","This device does not support that action"));
  }
  function requireHostCapability(id:string,capability:"configure_agents"|"manage_cli"|"probe_agents") {
    const node=hosts.confirmed?.nodes.find(n=>n.node_id===id);
    if(!node?.online || !node.capabilities[capability] || accountGeneration!==authGeneration())
      throw Error(copy("设备状态已变化，请刷新","Device changed. Refresh and try again."));
  }
  async function mutate(a: Action, onQueueDeleted?: () => void): Promise<Workspace> {
    let created_id: string | undefined, has_active_workers: boolean | undefined;
    if ("node_id" in a && a.type.startsWith("node.") && a.type!=="node.rename" && a.node_id) requirePhysical(a.node_id);
    if ("node_id" in a && a.node_id && (a.type.startsWith("node.agent.") || a.type==="node.default-worker"))
      requireHostCapability(a.node_id,"configure_agents");
    if ((a.type==="bot.profile" || a.type==="session.state") && "chat" in a.patch)
      throw Error(copy("请重新选择对话模型","Select the chat model again"));
    switch (a.type) {
      case "account.login":
        return load();
      case "account.logout":
        await seats.logout();
        await clearUserAvatarCache();
        return load();
      case "bot.create": throw Error(copy("请先选择设备","Choose a device first"));
      case "bot.profile":
      case "bot.save": {
        const identity=authIdentity(), generation=authGeneration();
        const current=()=>{
          if(!identity || cacheIdentity!==identity || authIdentity()!==identity ||
            accountGeneration!==generation || authGeneration()!==generation) throw new DOMException("Account changed","AbortError");
          const bot=cache.bots.find(b=>b.bot_id===a.bot_id);
          if(!bot || bot.deleting_at) throw Error(copy("派派不存在","Pai not found"));
          return bot;
        };
        const bot=current(), url="/bots/"+encodeURIComponent(a.bot_id), patch=a.patch;
        if ("add" in patch) {
          let changed=false;
          const additions=new Set(patch.add);
          for (const id of new Set([...additions,...patch.remove])) {
            const add=additions.has(id);
            if (current().skill_ids.includes(id)===add) continue;
            if (!cache.skills.some(s=>s.skill_id===id)) throw Error(copy("技能不存在","Skill not found"));
            if (add) await write(url+"/skills","POST",{skill_id:id});
            else await write(url+"/skills/"+encodeURIComponent(id),"DELETE");
            changed=true;
          }
          if (!changed) return cache;
        } else {
          const [field,value]="name" in patch ? ["name",patch.name] as const
            : "summary" in patch ? ["summary",patch.summary] as const : ["avatar",patch.avatar] as const;
          if (value===(bot[field]??"")) return cache;
          await write(url,"PATCH",{[field]:value});
        }
        const read=()=>{ current(); return sync({domains:["bots","skills","tasks"],receiptBot:bot.bot_id}); };
        const refreshed=await read().catch(error=>{
          if ("avatar" in patch && staleHost(error)) return read();
          throw error;
        });
        const saved=current();
        if (refreshed.offline) throw Error(copy("请重新连接","Reconnect and try again"));
        if ("avatar" in patch && saved.avatar!==patch.avatar) throw Error(copy("头像已变更","Avatar changed"));
        return refreshed;
      }
      case "bot.delete": {
        const generation=authGeneration();
        if(!currentHosts()?.bots.some(bot=>bot.id===a.bot_id))throw Error(copy("派派暂不可用","Pai unavailable"));
        await write("/bots/" + encodeURIComponent(a.bot_id), "DELETE");
        if(generation!==authGeneration())throw new DOMException("Account changed","AbortError");
        const read=()=>sync({domains:["bots","tasks","sessions"]});
        const refreshed=await read().catch(error=>{
          if(generation===authGeneration() && staleHost(error))return read();
          throw error;
        });
        if(refreshed.offline || refreshed.bots.some(bot=>bot.bot_id===a.bot_id))
          throw Error(copy("尚未确认删除结果","Deletion not confirmed"));
        return refreshed;
      }
      case "session.create": {
        const saved = await request<Row>(
          `/api/v1/bots/${a.session.bot_id}/sessions`,
          "POST",
          { session_id: a.session.session_id },
        );
        created_id = saved.session?.id??saved.id;
        break;
      }
      case "session.close":
        await write("/sessions/"+encodeURIComponent(a.session_id)+"/close","POST");
        break;
      case "session.read": {
        const generation=authGeneration();
        const acknowledged=await write("/sessions/"+encodeURIComponent(a.session_id)+"/read"+
          (a.through_revision===undefined ? "" : "?through_revision="+a.through_revision), "POST");
        if(generation!==authGeneration() || authIdentity()!==cacheIdentity)
          throw new DOMException("Account changed","AbortError");
        if(a.through_revision===undefined)break;
        if(acknowledged.id!==a.session_id || acknowledged.unread_count!==0 ||
          !Number.isSafeInteger(acknowledged.revision) || acknowledged.revision<a.through_revision ||
          acknowledged.revision>a.through_revision+1)return sync({sessionIds:[a.session_id]});
        // A read receipt owns two fields. Never replace the transcript (or
        // another session) with what happened to be loaded before the POST.
        const sessions=unfilteredCache.sessions.map(s=>s.session_id===a.session_id && s.bot_id===acknowledged.bot_id &&
          s.revision===a.through_revision ? {...s,revision:acknowledged.revision,unread_count:0,last_read_at:acknowledged.last_read_at} : s);
        unfilteredCache={...unfilteredCache,sessions};
        cache=publicWorkspace(unfilteredCache);
        return cache;
      }
      case "session.state":
        await request(
          `/api/v1/sessions/${a.session_id}/state`,
          "PATCH",
          a.patch,
        );
        break;
      case "session.delete":
        await request(`/api/v1/sessions/${a.session_id}`, "DELETE");
        break;
      case "task.answer":
        await write("/tasks/"+encodeURIComponent(a.task_id),"PATCH",{...decisionFields(a),expected_version:a.expected_version,status:a.cancel?"canceled":"done",decision:a.decision});break;
      case "pai.decide":
        await write("/sessions/"+encodeURIComponent(a.session_id)+(a.kind==="pai-delete"?"/pai-delete":"/pai-create"),"POST",
          {...decisionFields(a),expected_revision:a.expected_revision,decision:a.decision});break;
      case "approval.answer":
        await write("/sessions/"+encodeURIComponent(a.session_id)+"/approvals/"+encodeURIComponent(a.approval_id),"POST",{...decisionFields(a),decision:a.decision});break;
      case "workspace.action.answer": {
        const generation=accountGeneration;
        const session=cache.sessions.find(s=>s.session_id===a.session_id);
        const message=session?.messages.find(m=>matchesWorkspaceAction(m,a));
        const card=message?.question_card;
        const current=()=>generation===accountGeneration && generation===authGeneration() && cacheIdentity===authIdentity();
        if (!current() || !card || !validWorkspaceAction(card) || message?.role!=="assistant" || message.execution_route ||
            !["confirm","cancel"].includes(a.choice))
          throw new RemoteRequestError("Invalid workspace action",409);
        await write("/sessions/"+encodeURIComponent(a.session_id)+"/workspace-action","POST",
          {...decisionFields(a),proposal_id:a.proposal_id,choice:a.choice});
        if (!current()) throw new DOMException("Account changed","AbortError");
        break;
      }
      case "task.create":
        await write("/tasks","POST",{title:a.title,description:a.description,status:a.status??"planned",client_request_id:a.client_request_id??crypto.randomUUID()});break;
      case "task.reopen": return reopenTask(a.task_id,a.summary,a.expected_version);
      case "task.start":
      case "task.complete":
      case "task.cancel": {
        const path="/tasks/"+encodeURIComponent(a.task_id);
        const result=a.type==="task.start" ? await write(path+"/start","POST",{expected_version:a.expected_version})
          : await write(path,"PATCH",{status:a.type==="task.complete"?"done":"canceled",expected_version:a.expected_version});
        has_active_workers=result.has_active_workers===true;break;
      }
      case "task.edit":
        await write("/tasks/"+encodeURIComponent(a.task_id),"PATCH",{...a.patch,expected_version:a.expected_version});break;
      case "worker.decision":
        await write("/sessions/"+a.session_id+"/worker-decision","POST",{...decisionFields(a),worker_id:a.worker_id,question_id:a.question_id,option_id:a.option_id,...(a.custom_input?{custom_input:a.custom_input}:{})});break;
      case "execution.confirm":
        await write("/sessions/"+a.session_id+"/execution","POST",{...decisionFields(a),confirm:a.confirm!==false,node_id:a.node_id,local_path:a.local_path});break;
      case "session.stop":
        await write("/sessions/"+encodeURIComponent(a.session_id)+"/stop","POST",a.scope==="all"?{scope:"all"}:{turn_id:a.turn_id});break;
      case "session.queue.cancel":
      case "session.queue.interrupt": {
        const queuePath="/sessions/"+encodeURIComponent(a.session_id)+"/queue/"+encodeURIComponent(a.message_id);
        if(a.type==="session.queue.cancel"){
          await request(path(queuePath),"DELETE",undefined,undefined,204);
          onQueueDeleted?.();
        }
        else await write(queuePath+"/interrupt","POST",a.turn_id?{turn_id:a.turn_id}:undefined);
        break;
      }
      case "session.retry":
        await write("/sessions/"+a.session_id+"/retry","POST",{message_id:a.message_id});break;
      case "skill.save": {
        const s = a.skill,
          old = cache.skills.find((x) => x.skill_id === s.skill_id);
        const payload: Record<string, string | string[]> = {
          name: s.name,
          description: s.description,
          recommended_roles:s.recommended_roles||[],tags:s.tags||[],
        };
        if (!old || (s.scope && s.scope !== old.scope))
          payload.scope = s.scope === "pai" ? "bot" : s.scope === "device" ? "worker" : "both";
        if (s.source_type === "link" && (!old || old.source_type !== "link" || old.source_ref !== s.source_ref))
          payload.source_ref = s.source_ref;
        else if (s.source_type === "manual" && (!old || old.source_type !== "manual" || s.content !== old.content))
          payload.content = s.content;
        const saved = await write(
          "/skills" + (old ? "/" + s.skill_id : ""),
          old ? "PATCH" : "POST",
          payload,
        );
        if (!old) created_id = saved.skill_id || saved.id;
        break;
      }
      case "skill.delete":
        await write("/skills/" + a.skill_id + "?confirm=true", "DELETE");
        break;
      case "node.save": {
        requirePhysical(a.node.node_id);
        if (!desktop || !a.node.local) throw Error(copy("只能在桌面端配置本机设备", "Use the desktop app to configure this device."));
        await desktop.configureRunner({
          server: gateway,
          user_id: userId,
          token: getAuth()!.token,
          agents: a.node.agents.filter(x=>Object.hasOwn(deviceEngineNames,x.kind)).map((x) => ({
            kind: x.kind,
            enabled: x.enabled,
          })),
        });
        break;
      }
      case "node.agent.enable": {
        const node=cache.nodes.find(n=>n.node_id===a.node_id);
        const existing=node?.agents.find(agent=>agent.kind===a.engine);
        const path="/nodes/"+encodeURIComponent(a.node_id)+"/agents";
        if(a.enabled)await write(path,"POST",{engine:a.engine,enabled:true});
        else if(existing?.record_id)await write(path+"/"+encodeURIComponent(existing.record_id),"PATCH",{enabled:false});
        await syncLocalAgents(a.node_id);
        break;
      }
      case "node.agent.save": {
        const agent=a.agent;
        if (!agent.record_id) throw Error(copy("Agent 不存在", "Agent not found."));
        await write("/nodes/"+encodeURIComponent(a.node_id)+"/agents/"+encodeURIComponent(agent.record_id),"PATCH",{model:agent.model||"",thinking:agent.thinking||""});
        break;
      }
      case "node.work":
        await write("/nodes/"+encodeURIComponent(a.node_id)+"/accepting-work","PUT",{accepting_work:a.accepting_work});
        break;
      case "node.rename":
        await write("/nodes/"+encodeURIComponent(a.node_id),"PATCH",{alias:a.alias});
        break;
      case "node.default-worker":
        await write("/nodes/"+encodeURIComponent(a.node_id),"PATCH",{default_worker_engine:a.engine ?? ""});
        break;
      case "node.delete":await write("/nodes/"+encodeURIComponent(a.node_id),"DELETE");break;
      case "node.agent.delete": {
        const agent=cache.nodes.find(n=>n.node_id===a.node_id)?.agents.find(x=>x.agent_id===a.agent_id);
        if (!agent?.record_id) throw Error(copy("Agent 不存在", "Agent not found."));
        await write("/nodes/"+encodeURIComponent(a.node_id)+"/agents/"+agent.record_id,"DELETE");await syncLocalAgents(a.node_id);break;
      }
      case "schedule.toggle":
        await write("/schedules/"+encodeURIComponent(a.schedule_id),"PATCH",{enabled:a.enabled});break;
      case "schedule.run":
        await write("/schedules/"+encodeURIComponent(a.schedule_id)+"/run","POST");break;
      case "schedule.delete":
        await write("/schedules/"+encodeURIComponent(a.schedule_id),"DELETE");break;
    }
    const state = await sync({domains:a.type.startsWith("node.")?["nodes"]:a.type.startsWith("task.")?["tasks"]:undefined, sessionIds:"session_id" in a && a.session_id && ["session.close","session.stop","session.queue.cancel","session.queue.interrupt","workspace.action.answer","pai.decide"].includes(a.type)?[a.session_id]:undefined});
    return { ...state, created_id, has_active_workers };
  }
  async function syncLocalAgents(nodeId: string) {
    if (!desktop || !cache.nodes.find(n=>n.node_id===nodeId)?.local) return;
    const generation=authGeneration();
    const agents=await get("/nodes/"+encodeURIComponent(nodeId)+"/agents");
    if(generation!==authGeneration() || cacheIdentity!==authIdentity() || !cache.nodes.some(n=>n.node_id===nodeId && n.local))
      throw new DOMException("Device changed","AbortError");
    await desktop.configureRunner({server:gateway,user_id:userId,token:getAuth()!.token,agents:agents.filter(a=>Object.hasOwn(deviceEngineNames,a.engine)).map(a=>({kind:a.engine,enabled:a.enabled}))});
  }
  const currentHosts = ()=>accountGeneration===authGeneration() && cacheIdentity===authIdentity() ? hosts.confirmed : undefined;
  return {
    mode: "remote", canvas, topics, seats,
    async messageFullText(session,id){
      const row=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/messages/"+encodeURIComponent(id)+"/full-text");
      if(typeof row?.content!=="string")throw Error("Invalid message");
      return row.content;
    },
    sessionHistory:{
      async get(session){
        const row=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/history");
        if(typeof row?.version!=="string" || !row.version)throw Error("Invalid history version");
        return row.version;
      },
      async clear(session,version){
        const row=await topicRequest(session.bot_id,"/sessions/"+encodeURIComponent(session.session_id)+"/history?version="+encodeURIComponent(version),"DELETE");
        if(typeof row?.pending!=="boolean" || !Number.isSafeInteger(row.history_cleared_through))throw Error("Missing history receipt");
        const clear=(s:Session)=>s.session_id===session.session_id && s.bot_id===session.bot_id &&
          (s.revision??0)<=row.history_cleared_through ? clearedHistory(s,row.history_cleared_through) : s;
        unfilteredCache={...unfilteredCache,sessions:unfilteredCache.sessions.map(clear)};
        cache=publicWorkspace(unfilteredCache);
        return {pending:row.pending,history_cleared_through:row.history_cleared_through};
      },
    },
    get hosts() { return hosts; },
    hostCommands:hostCommands(base,currentHosts),
    mcp: mcpClient(async <T>(path:string,method:string,body?:unknown,signal?:AbortSignal)=>{
      const identity=authIdentity();
      if (!identity || (cacheIdentity && identity!==cacheIdentity)) throw new RemoteRequestError("Account changed",401);
      const result=await request<T>(path,method,body,signal);
      if (identity!==authIdentity()) throw new RemoteRequestError("Account changed",401);
      return result;
    }),
    nodeSecrets: nodeSecrets(base,currentHosts),
    auth,
    load,
    sync,
    async search(options, signal) {
      signal?.throwIfAborted();
      const identity = authIdentity(), generation = authGeneration();
      const result = await request<SearchResult>(path("/search?" + searchParams(options)), "GET", undefined, signal);
      signal?.throwIfAborted();
      if (identity !== authIdentity() || generation !== authGeneration()) throw new DOMException("登录身份已切换", "AbortError");
      return result;
    },
    async paiPreview(session,ref,revision) {
      const identity=authIdentity(),generation=authGeneration();
      const row=await write("/sessions/"+encodeURIComponent(session)+"/pai-create","POST",
        {...decisionFields(ref),expected_revision:revision,decision:"preview"});
      if(identity!==authIdentity() || generation!==authGeneration() || typeof row.persona!=="string" || !row.persona.trim())
        throw new RemoteRequestError("Invalid proposal",409);
      return row.persona;
    },
    async taskCards(id,before,signal,cardId) {
      const query:Record<string,string> = cardId ? {task_id:id,card_id:cardId} : {task_id:id,before_card:String(before)};
      return request(path("/tasks?"+new URLSearchParams(query)),"GET",undefined,signal);
    },
    async taskReport(task_id,report_id,offset) {
      return request(path("/tasks?"+new URLSearchParams({task_id,report_id,offset:String(offset)})),"GET");
    },
    async listWorkspaceTasks(signal, taskId, taskCode) {
      const query = new URLSearchParams({status:"all"});
      if (taskId) query.set("task_id", taskId);
      if (taskCode) query.set("task_code", taskCode);
      const identity = authIdentity(), generation = authGeneration();
      const result = await request<TaskList>(path("/tasks?"+query),"GET",undefined,signal);
      signal?.throwIfAborted();
      if (identity !== authIdentity() || generation !== authGeneration()) throw new DOMException("Account changed","AbortError");
      return result;
    },
    async activeStreams(signal) {
      const identity=authIdentity();
      const result=await request<{streams:ActiveChatStream[]}>(path("/workspace/streams"),"GET",undefined,signal);
      if(identity!==authIdentity())throw new DOMException("登录身份已切换","AbortError");
      return result.streams||[];
    },
    localRunnerStatus:()=>runnerAttempt?.removed ? undefined : currentRunner()?.status,
    observeLocalRunner(notify) {
      runnerListeners.add(notify);
      return ()=>runnerListeners.delete(notify);
    },
    async retryLocalRunner(){
      const previous=currentRunner();
      if(!previous)return false;
      const work=initializeRunner(previous.identity,previous.userId,undefined,true);
      const attempt=runnerAttempt;
      await work;
      return currentRunner()===attempt && attempt?.status==="ready";
    },
    resourceClient(owner) {
      const identity = cacheIdentity;
      return createResourceClient(base, () => !!identity && identity === authIdentity() &&
        identity === cacheIdentity && owner === cache.account?.user_id,canvasDigests);
    },
    listBotConnectors: async botId => await request<MemberConnector[] | null>(connectorPath(botId)) ?? [],
    createBotConnector: (botId, input) => request<MemberConnectorResult>(connectorPath(botId), "POST", input),
    updateBotConnector: (botId, id, patch) => request<MemberConnectorResult>(connectorPath(botId, id), "PATCH", patch),
    deleteBotConnector: (botId, id) => request<void>(connectorPath(botId, id), "DELETE"),
    getBotConnectorStatus: (botId, id) => request<MemberConnectorStatus>(connectorPath(botId, id) + "/status"),
    testBotConnector: (botId, id) => request<ConnectorTestResult>(connectorPath(botId, id) + "/test", "POST"),
    rotateBotConnectorSecret: (botId, id, secret) => request<MemberConnectorResult>(
      connectorPath(botId, id) + "/rotate-secret", "POST", secret === undefined ? undefined : {inbound_secret: secret}
    ),
    async listRecommendedSkills() {
      const rows = await request<(RecommendedSkill & {builtin?: boolean})[]>(path("/recommended-skills"));
      return rows.filter(row => typeof row?.id === "string" && row.id.trim() && row.builtin !== true).map(normalizeSkillMetadata);
    },
    async getRecommendedSkill(id) {
      const row = await request<RecommendedSkill & {builtin?: boolean}>(path("/recommended-skills/" + encodeURIComponent(id)));
      if (row.builtin===true) throw Error("Recommended skill not found");
      return normalizeSkillMetadata(row);
    },
    async skillReferenceContent(skillId, filePath, signal) {
      const response = await authorizedFetch(base.replace(/\/$/, "") + path("/skills/" + encodeURIComponent(skillId) + "/references?") + new URLSearchParams({path:filePath}), {method:"GET",headers:{Accept:"application/json"},signal});
      if (!response.ok) throw Error("Could not read reference file");
      const contentType = response.headers.get("Content-Type") || "";
      if (contentType.includes("application/json")) {
        const data = await response.json() as { content?: string; binary?: boolean };
        if (data.binary) return null;
        return typeof data.content === "string" ? data.content : null;
      }
      const bytes = await response.arrayBuffer();
      let content: string;
      try { content = new TextDecoder("utf-8", {fatal:true}).decode(bytes); }
      catch { return null; }
      // A reference may contain arbitrary bytes, including valid UTF-8 control characters.
      return /[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/.test(content) ? null : content;
    },
    async installRecommendedSkill(id) {
      const identity = authIdentity();
      const row = await write("/recommended-skills/" + encodeURIComponent(id) + "/install", "POST");
      // Drain an older workspace snapshot before updating the edit/delete cache.
      await loading;
      if (authIdentity() !== identity) throw new DOMException("登录身份已切换", "AbortError");
      const skillId = row.skill_id || row.id;
      const skill = typeof row.content==="string" && row.version!=null && row.name
        ? mapSkill(row) : (await sync()).skills.find(s=>s.skill_id===skillId);
      if (authIdentity() !== identity) throw new DOMException("登录身份已切换", "AbortError");
      if (!skill || skill.builtin || typeof skill.skill_id !== "string" || !skill.skill_id.trim()) throw Error("Invalid installed skill");
      unfilteredCache={...unfilteredCache,skills:[...unfilteredCache.skills.filter(s=>s.skill_id!==skill.skill_id),skill]};
      cache=publicWorkspace(unfilteredCache);
      return skill;
    },
    listDeviceTools: (node,signal) => request(toolPath(node),"GET",undefined,signal),
    startDeviceToolLogin: (node,tool) => request(toolPath(node)+"/"+encodeURIComponent(tool)+"/login/start","POST"),
    getDeviceToolLogin: (node,id,signal) => request(toolPath(node)+"/login/"+encodeURIComponent(id),"GET",undefined,signal),
    cancelDeviceToolLogin: (node,id) => request(toolPath(node)+"/login/"+encodeURIComponent(id)+"/cancel","POST"),
    manageDeviceTool: (node,tool,action) => request(toolPath(node)+"/"+encodeURIComponent(tool)+"/"+action,"POST"),
    logoutDeviceTool: (node,tool) => request(toolPath(node)+"/"+encodeURIComponent(tool),"DELETE"),
    async triggerNodeUpdate(nodeId) {
      requirePhysical(nodeId);
      const result=await request<{node_id:string;status:"checking"}>(path("/nodes/"+encodeURIComponent(nodeId)+"/update"),"POST",{});
      if(result?.node_id!==nodeId || result.status!=="checking")throw Error("Invalid update response");
      return result;
    },
    async manageNodeCLI(nodeId,engine,action) {
      requirePhysical(nodeId);
      requireHostCapability(nodeId,"manage_cli");
      await request(path("/nodes/"+encodeURIComponent(nodeId)+"/cli/"+encodeURIComponent(engine)),"POST",{action});
    },
    async probeNodeAgents(nodeId) {
      requirePhysical(nodeId);
      const identity=authIdentity();
      requireHostCapability(nodeId,"probe_agents");
      const lease=hosts.lease(nodeId);
      const result=await request<ProbeNodeAgentsResult>(path("/nodes/"+encodeURIComponent(nodeId)+"/probe-agents"),"POST",{});
      if(!Array.isArray(result?.agent_probes))throw Error("Invalid agent scan result");
      const probes=publicAgentProbes(result.agent_probes);
      // Drain any older snapshot before caching the scan result. The node's
      // SSE event will reconcile the rest of the workspace with the server.
      await loading;
      if(identity!==authIdentity())throw new DOMException("登录身份已切换","AbortError");
      if(lease!==hosts.lease(nodeId))throw new DOMException("Host changed","AbortError");
      if(cacheIdentity===identity){
        unfilteredCache={...unfilteredCache,nodes:unfilteredCache.nodes.map(node=>node.node_id===nodeId?{...node,agent_probes:probes}:node)};
        cache=publicWorkspace(unfilteredCache);
      }
      return probes;
    },
    resetCredits:async(node,agent,signal)=>{
      requirePhysical(node);
      return request<ResetCredits>(path("/nodes/"+encodeURIComponent(node)+"/agents/"+encodeURIComponent(agent)+"/reset-credits"),"GET",undefined,signal);
    },
    consumeResetCredit:async(node,agent,creditId,idempotencyKey)=>{
      requirePhysical(node);
      return request<ResetCreditResult>(path("/nodes/"+encodeURIComponent(node)+"/agents/"+encodeURIComponent(agent)+"/reset-credits/consume"),"POST",{credit_id:creditId,idempotency_key:idempotencyKey});
    },
    subscribe: (user, signal, onChange, onDisconnect, onReady) => {
      const session = hosts;
      const disconnected = () => session.connection(false,!signal.aborted && !document.hidden);
      session.watchLifecycle(signal);
      return subscribeWorkspace(base,user,signal,event => {
        if (event?.type==="canvas.updated" && event.user_id===user){
          const {session_id,message_id,version}=event.payload??{};
          if(typeof session_id==="string" && typeof message_id==="string" && typeof version==="number")
            canvases.get(session_id)?.refresh?.(message_id,version);
          return;
        }
        if (event && event.user_id!==user) return;
        if (event) session.event(event);
        onChange(event);
      }, () => { disconnected(); onDisconnect?.(); }, ready => {
        if(ready && !signal.aborted) for(const client of canvases.values()) client.refresh?.();
        session.connection(ready && !signal.aborted && accountGeneration === authGeneration());
        onReady?.();
      }, () => session.invalidate(true)).finally(() => signal.removeEventListener("abort",disconnected));
    },
    mutate,
    async cancelCollaboration(id) {
      await write("/collaborations/" + encodeURIComponent(id) + "/cancel", "POST");
    },
    async cancelWorkers(session,activities) {
      const result=await write("/sessions/" + encodeURIComponent(session) + "/workers/cancel","POST",{activities});
      return result.canceled_workers;
    },
    retryNotification: id => request(path("/notifications/" + encodeURIComponent(id) + "/retry"), "POST"),
    dismissNotification: id => request(path("/notifications/" + encodeURIComponent(id) + "/dismiss"), "POST"),
    async uploadAttachment(file: File, context: AttachmentContext = {}) {
      const form = new FormData();
      if(!context.session_id)throw Error(copy("请先创建会话", "Start a chat first."));
      form.append("file", file, file.name);
      if(context.target_node_id)form.append("target_node_id",context.target_node_id);
      if(context.client_upload_id)form.append("client_upload_id",context.client_upload_id);
      if (context.bot_id) form.append("bot_id", context.bot_id);
      if (context.session_id) form.append("session_id", context.session_id);
      const response = await authorizedFetch(base.replace(/\/$/, "") + path("/attachments"), {method: "POST", body: form});
      const data = await response.json().catch(() => ({}));
      if (!response.ok) throw Error(quotaErrorMessage(data.code) || data.message || data.error || (response.status === 413 ? copy("文件太大，单个文件最多 20 MB。", "Files must be 20 MB or smaller.") : copy("附件上传失败", "Attachment upload failed.")));
      return data as Attachment;
    },
    async deleteAttachment(id) {
      await request(path("/attachments/" + encodeURIComponent(id)), "DELETE");
    },
    async attachmentContent(id,signal,request) {
      const range=request==="inline"?undefined:request;
      const identity=authIdentity(),generation=authGeneration();
      const response=await authorizedFetch(base.replace(/\/$/,"")+path("/attachments/"+encodeURIComponent(id)+"/content"),{
        signal,redirect:"error",cache:"no-store",referrerPolicy:"no-referrer",
        ...(range&&{headers:{Range:"bytes="+range.start+"-"+range.end}}),
      });
      if(response.status===409 || response.status===503){
        const code=(await response.json().catch(()=>null))?.code;
        if(code==="NODE_OFFLINE" || code==="SOURCE_OFFLINE")throw Error("NODE_OFFLINE");
      }
      if(response.status!==(range?206:200) || range && (response.headers.get("Accept-Ranges")!=="bytes" ||
        response.headers.get("Content-Range")!=="bytes "+range.start+"-"+range.end+"/"+range.size ||
        Number(response.headers.get("Content-Length"))!==range.end-range.start+1)){
        if(!response.bodyUsed)await response.body?.cancel();
        if(response.status===401 || response.status===403)throw Error("ACCESS_REVOKED");
        if(response.status===404 || response.status===410)throw Error("NOT_FOUND");
        throw Error(copy("无法读取附件","Could not read the attachment."));
      }
      // Markdown can refer to a picture whose message is outside this page.
      // Consult its authenticated headers before accepting any inline body.
      if(request==="inline"){
        const size=Number(response.headers.get("Content-Length"));
        const image=imageMimeTypes.has(response.headers.get("Content-Type")?.split(";")[0]??"");
        if(!image || !Number.isSafeInteger(size) || size<=0 || size>inlineImageLimit){
          await response.body?.cancel();
          if(image && size>inlineImageLimit)throw Object.assign(Error("TOO_LARGE"),{size});
          throw Error("UNSUPPORTED");
        }
      }
      const blob=await response.blob();
      signal?.throwIfAborted();
      if(identity!==authIdentity() || generation!==authGeneration())throw new DOMException("Account changed","AbortError");
      if(range && blob.size!==range.end-range.start+1)throw Error("INTERRUPTED");
      return blob;
    },
    async updateRegion(patch) {
      const identity = authIdentity();
      if(!identity || identity!==cacheIdentity || !cache.account)throw new DOMException("Account changed","AbortError");
      const raw = await request<UserProfile>(path("/me/profile"), "PATCH", patch);
      if (identity !== authIdentity()) throw new DOMException("Account changed", "AbortError");
      const profile = normalizeUserProfile(raw);
      if (!profile || profile.user_id !== userId) throw Error("Invalid profile");
      if (cacheIdentity === identity && unfilteredCache.account) {
        const current = unfilteredCache.profile;
        const change = "preferred_timezone" in patch ? {preferred_timezone:profile.preferred_timezone} : {preferred_locale:profile.preferred_locale};
        unfilteredCache = { ...unfilteredCache, profile:current ? {...current,...change} : profile };
        cache = publicWorkspace(unfilteredCache);
      }
      return profile;
    },
    async getProfile(signal) {
      const identity = authIdentity();
      const raw = await request<UserProfile>(path("/me/profile"), "GET", undefined, signal);
      if (identity !== authIdentity()) throw new DOMException("登录身份已切换", "AbortError");
      const profile = normalizeUserProfile(raw, userId) || {
        user_id: userId,
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      };
      if (cacheIdentity === identity && unfilteredCache.account) {
        unfilteredCache = { ...unfilteredCache, profile };
        cache = publicWorkspace(unfilteredCache);
      }
      return profile;
    },
    async uploadUserAvatar(file: Blob, contentType?: string) {
      const identity = authIdentity();
      const mime = contentType || file.type || "image/png";
      const response = await authorizedFetch(base.replace(/\/$/, "") + path("/me/avatar"), {
        method: "PUT",
        headers: { Accept: "application/json", "Content-Type": mime },
        body: file,
      });
      if (identity !== authIdentity()) throw new DOMException("登录身份已切换", "AbortError");
      if (response.status === 401) {
        throw new RemoteRequestError(copy("登录已过期，请重新登录", "Your session expired. Sign in again."), 401);
      }
      if (!response.ok) {
        const data = await response.json().catch(() => ({}));
        throw new RemoteRequestError(data.message || data.error || copy("头像上传失败 (", "Avatar upload failed (") + response.status + ")", response.status, undefined, data.code);
      }
      const raw = await response.json() as UserProfile;
      const profile = normalizeUserProfile(raw, userId) || {
        user_id: userId,
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      };
      if (cacheIdentity === identity && unfilteredCache.account) {
        unfilteredCache = { ...unfilteredCache, profile };
        cache = publicWorkspace(unfilteredCache);
      }
      void reconcileUserAvatarCache(profile.user_id, profile.avatar_sha256);
      return profile;
    },
    async deleteUserAvatar() {
      const identity = authIdentity();
      const raw = await request<UserProfile>(path("/me/avatar"), "DELETE");
      if (identity !== authIdentity()) throw new DOMException("登录身份已切换", "AbortError");
      const profile = normalizeUserProfile(raw, userId) || {
        user_id: userId,
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      };
      if (cacheIdentity === identity && unfilteredCache.account) {
        unfilteredCache = { ...unfilteredCache, profile };
        cache = publicWorkspace(unfilteredCache);
      }
      await reconcileUserAvatarCache(profile.user_id, null);
      return profile;
    },
    async readUserAvatar(targetUserId, sha256, signal) {
      if (!validUserAvatarId(targetUserId) || !validUserAvatarSha256(sha256)) {
        throw new RemoteRequestError(copy("头像不存在", "Avatar not found."), 404);
      }
      const identity = authIdentity();
      const response = await authorizedFetch(
        base.replace(/\/$/, "") + path("/users/" + encodeURIComponent(targetUserId) + "/avatar/" + sha256),
        { method: "GET", signal },
      );
      if (identity !== authIdentity()) throw new DOMException("登录身份已切换", "AbortError");
      if (!response.ok) {
        throw new RemoteRequestError(copy("无法加载头像", "Could not load the avatar."), response.status);
      }
      const lengthHeader = Number(response.headers.get("content-length"));
      if (Number.isFinite(lengthHeader) && lengthHeader > USER_AVATAR_MAX_REMOTE_BYTES) {
        throw new RemoteRequestError(copy("头像体积异常", "Invalid avatar size."), 413);
      }
      const contentType = response.headers.get("content-type")?.split(";")[0].trim().toLowerCase() || "";
      if (contentType && contentType !== "image/png") {
        throw new RemoteRequestError(copy("头像格式无效", "Invalid avatar format."), 415);
      }
      const blob = await response.blob();
      const bytes = await readBlobBytes(blob);
      if (bytes.byteLength === 0 || bytes.byteLength > USER_AVATAR_MAX_REMOTE_BYTES || !isPngBytes(bytes)) {
        throw new RemoteRequestError(copy("头像内容无效", "Invalid avatar content."), 502);
      }
      if (bytesToHex(hashSha256(bytes)) !== sha256) {
        throw new RemoteRequestError(copy("头像校验失败", "Avatar verification failed."), 502);
      }
      return new Blob([bytes], { type: "image/png" });
    },
    async generateChatSessionTitle(session,signal) {
      const current=titleTarget(session,signal);
      current();
      const result=await request(path("/sessions/"+encodeURIComponent(session.session_id)+"/title/generate"),"POST",{},signal);
      current();
      if(typeof result?.title!=="string" || !result.title.trim())throw Error("Missing title");
      return result.title;
    },
    async updateChatSession(session,title,signal) {
      const current=titleTarget(session,signal);
      if(current().title!==session.title)throw Error("Title changed");
      const row=await request(path("/sessions/"+encodeURIComponent(session.session_id)+"/state"),"PATCH",{title},signal);
      if(row?.id!==session.session_id || row.bot_id!==session.bot_id || (row.user_id && row.user_id!==userId) ||
        row.title!==title || !Number.isFinite(Date.parse(row.updated_at)))throw Error("Unconfirmed title");
      // Apply just the title after outstanding reads. A newer delta owns the row.
      const merge=loading.then(()=>{
        const latest=current();
        if(latest.title===title)return latest;
        if(latest.title!==session.title || Date.parse(latest.updated_at)>Date.parse(row.updated_at))throw Error("Title changed");
        const updated={...latest,title,updated_at:row.updated_at};
        unfilteredCache={...unfilteredCache,sessions:unfilteredCache.sessions.map(s=>s.session_id===row.id?updated:s)};
        cache=publicWorkspace(unfilteredCache);
        return updated;
      });
      loading=merge.catch(()=>{});
      return merge;
    },
    async prepareSession(botId,sessionId) {
      const row=await request<Row>(path("/bots/"+encodeURIComponent(botId)+"/sessions"),"POST",{session_id:sessionId});
      return mapSession(row.session??row);
    },
    async send(req: SendMessage, onDelta) {
      const id=req.new_session_id??req.session_id;
      const botId=req.bot_id??cache.sessions.find(s=>s.session_id===id)?.bot_id;
      if(!botId)throw Error(copy("会话不存在", "Chat not found."));
      const reply=req.reply, answering=reply?.kind==="question";
      if(reply && (req.dispatch || req.new_session_id || !replySource(cache.sessions.find(s=>s.session_id===req.session_id && s.bot_id===botId),reply) ||
        answering && (!req.content.trim() || req.attachment_ids?.length || req.local_files?.length)))
        throw new RemoteRequestError(copy("引用不可用","Reply unavailable"),409);
      const identity=authIdentity();
      const owner=cache.account?.user_id;
      let states;
      if (req.canvas) {
        if (!owner || !id || !req.client_message_id || req.dispatch || req.agent_id || !req.content.trim() || reply || req.new_session_id ||
            !identity || cacheIdentity!==identity || !canvas?.(owner,id)?.state.active(owner,id))
          throw new RemoteRequestError(copy("作品已失效","Artifact unavailable"),409);
        try { states=req.canvas.payload(owner,id,req.client_message_id); }
        catch { throw new RemoteRequestError(copy("作品已失效","Artifact unavailable"),409); }
      }
      const result=await request<{text?:string;queued?:boolean;session?:Row;message?:Row;session_id?:string;message_id?:string}>(path("/bots/"+encodeURIComponent(botId)+"/chat"),"POST",{
        message:req.content,
        ...(states?{canvas_states:states}:{}),
        client_message_id:req.client_message_id??=chatID(),
        ...(req.new_session_id?{new_session_id:req.new_session_id}:{session_id:id,execute:reply?undefined:req.dispatch||false}),
        ...(reply?{quoted_message_id:reply.id,expected_version:reply.version}:{}),
        ...(answering?{delivery:"queue"}:req.delivery==="interrupt"?{delivery:"interrupt",turn_id:req.new_session_id?undefined:req.turn_id||undefined}:req.delivery==="enqueue"?{explicit_queue:true}:{}),...(req.attachment_ids?.length?{attachment_ids:req.attachment_ids}:{}),
        ...(req.local_files?.length?{local_files:req.local_files}:{})},req.signal?AbortSignal.any([req.signal,AbortSignal.timeout(15000)]):AbortSignal.timeout(15000));
      if(identity!==authIdentity())throw new DOMException("登录身份已切换","AbortError");
      if(result.session_id && result.session_id!==id)throw new Error("Invalid chat session");
      if(typeof result.queued==="boolean") {
        if(!result.message || !result.session)throw new Error("Missing chat receipt");
        const message=mapMessage(result.message),session=mapSession(result.session);
        if(req.canvas && (result.session_id!==id || result.message.session_id!==id || typeof result.message_id!=="string" || result.message_id!==message.message_id))
          throw Error("Invalid canvas receipt");
        if(session.session_id!==id || session.bot_id!==botId || message.role!=="user" || !message.message_id ||
          (result.message_id && result.message_id!==message.message_id) ||
          ((req.canvas || message.client_message_id!=null) && message.client_message_id!==req.client_message_id) ||
          message.quote?.message_id!==reply?.id)throw new Error("Invalid chat receipt");
        // Accept before the next snapshot. The caller can immediately send a
        // follow-up with the real ID even if the refresh has not finished.
        req.onAccepted?.(message,session);
        const merge=loading.then(()=>{
          if(identity!==authIdentity()||cacheIdentity!==identity)return;
          unfilteredCache=mergeChatReceipt(unfilteredCache,session,message);
          cache=publicWorkspace(unfilteredCache);
        });
        loading=merge.catch(()=>{});
      }
      if(typeof result.text==="string")onDelta(result.text);
      else if(typeof result.queued!=="boolean" && !result.message_id)throw new Error("Missing chat receipt");
      return sync({sessionIds:[id!],domains:reply?["tasks"]:undefined});
    },
  };
}
