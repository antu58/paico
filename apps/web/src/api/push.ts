import { PresenceReporter, WebPushClient, ElectronPushClient, type LocalNotificationPayload, type PushClientOptions } from "#network-base/push-client";
import type { Workspace } from "./models";
import type { WorkspaceEvent } from "./notifications";
import type { DesktopBridge } from "../desktop";

export type PushTarget = { bot: string; session: string };
export function parsePushLink(raw: string | undefined): PushTarget | null {
  const match = /^skiff:\/\/bot\/([A-Za-z0-9_-]+)\/session\/([A-Za-z0-9_-]+)$/.exec(raw || "");
  return match ? {bot:match[1], session:match[2]} : null;
}
export function pushLink(bot?: string, session?: string) {
  const raw = `skiff://bot/${bot}/session/${session}`;
  return bot && session && parsePushLink(raw) ? raw : "skiff://home";
}

/** Always resolve a clicked session from the authoritative REST projection, never
 * from an old sidebar row. Null means the target must fall back to home. */
export async function resolvePushTarget(raw:string, account:string,
  load:(target:PushTarget)=>Promise<Workspace>):Promise<{target:PushTarget;workspace:Workspace}|null> {
  const target=parsePushLink(raw);
  if(!target)return null;
  const workspace=await load(target);
  if(workspace.offline || workspace.account?.user_id!==account ||
    !workspace.bots.some(b=>b.bot_id===target.bot&&!b.deleting_at) ||
    !workspace.sessions.some(s=>s.session_id===target.session&&s.bot_id===target.bot&&!s.deleting_at)) return null;
  return {target,workspace};
}

export function stablePushDeviceId(storage: Pick<Storage,"getItem"|"setItem">, platform: "web"|"desktop") {
  const key = "skiff.push.device." + platform;
  let value = storage.getItem(key);
  if (!value) { value = crypto.randomUUID(); storage.setItem(key,value); }
  return value;
}

// This is presence only, not workspace polling. There is no scheduled request
// while hidden/unfocused; the visible/focus transition restarts the SDK reporter.
export class SkiffPushPresence {
  readonly reporter: PresenceReporter;
  private registered = false;
  private running = false;
  private stopped = false;
  private unbinding = false;
  private flight?: Promise<unknown>;
  private timer?: ReturnType<typeof setTimeout>;
  constructor(platform: "web"|"desktop", options: PushClientOptions, private readonly active: () => boolean) {
    this.reporter = new PresenceReporter(platform, options);
  }
  start() {
    if(this.unbinding)return;
    this.stopped = false; this.running = true;
    void this.update();
  }
  async update() {
    clearTimeout(this.timer);
    if (!this.running || this.stopped || this.flight) return;
    if (this.registered && !this.active()) return;
    const request = this.registered ? this.reporter.heartbeat() : this.reporter.register().then(() => {this.registered = true;});
    this.flight = request;
    try { await request; } catch { /* Temporary failure; retry only while active. */ }
    finally {
      this.flight = undefined;
      if (this.running && !this.stopped && this.active())
        this.timer = setTimeout(() => void this.update(), 20_000);
    }
  }
  stop() { this.running = false; this.stopped = true; clearTimeout(this.timer); }
  async unregister() {
    this.unbinding=true;
    this.stop();
    await this.flight?.catch(() => {});
    await this.reporter.unregister();
  }
}

// The business event stream remains the sole source of online reminders.
export function eventPush(event: WorkspaceEvent, workspace: Workspace, english: boolean): LocalNotificationPayload | undefined {
  const p = event.payload;
  if (p.operation === "delete") return;
  let text: [string,string] | undefined;
  let session = typeof p.session_id === "string" ? p.session_id : event.resource_type === "session" ? event.resource_id : undefined;
  let tag = event.event_id;
  if (event.type === "message.created" && p.operation === "insert" && p.role === "assistant") {
    const message=workspace.sessions.find(s=>s.session_id===session)?.messages.find(m=>m.message_id===event.resource_id);
    if (!message || message.interrupted || (message.status && message.status!=="sent")) return;
    if(message.question_card?.kind==="agent-approval"){
      if(message.card_status)return;
      text=["有一项权限申请需要你确认。","A permission request needs your decision."];
      tag="approval:"+message.message_id;
    }else text = ["收到一条新回复。","You have a new reply."];
  } else if (event.type === "question.updated" && (p.needs_you === true || (event.resource_type === "item" && workspace.items.some(item=>item.item_id===event.resource_id && item.status==="needs-you")))) {
    if(workspace.sessions.find(s=>s.session_id===session)?.messages.some(m=>m.question_card?.kind==="agent-approval"&&!m.card_status))return;
    text = ["有一项操作需要你确认。","An action needs your confirmation."];
  } else if (event.type === "notification.created" && p.status === "pending") {
    text = ["有一项操作需要你处理。","An action needs your attention."];
  } else if (event.type === "toast" && p.kind === "schedule.failed" && event.resource_type === "schedule") {
    text = ["定时任务状态已更新。","A scheduled task has updated."];
  } else if (event.type === "connector.updated" && p.status === "error") {
    text = ["连接器需要检查。","A connector needs attention."];
  } else if (event.type === "worker.updated" || event.type === "collaboration.updated") {
    const record = event.type === "worker.updated" ? workspace.workers?.find(w=>w.worker_id===event.resource_id) : workspace.collaborations?.find(c=>c.id===event.resource_id);
    const status = typeof p.status === "string" ? p.status : record?.status;
    if (!status || !["waiting_user","succeeded","completed","failed"].includes(status)) return;
    text = status === "waiting_user" ? ["任务需要你确认。","A task needs confirmation."] : status === "failed" ? ["任务执行失败。","A task failed."] : ["任务已完成。","A task completed."];
    tag = event.type + ":" + event.resource_id + ":" + status;
    if (!session && record) session = "origin_session_id" in record ? record.origin_session_id : workspace.sessions.find(s=>s.worker_ids?.includes(event.resource_id) || s.workers?.some(w=>w.id===event.resource_id))?.session_id;
  }
  if (!text) return;
  const row = workspace.sessions.find(s=>s.session_id===session);
  const bot = row?.bot_id || (typeof p.bot_id === "string" ? p.bot_id : undefined);
  return {title:english?"PaiCo":"派派协作",body:text[english?1:0],deepLink:pushLink(bot,session),tag};
}

export const pageActive = () => document.visibilityState === "visible" && document.hasFocus();
export function shouldSuppress(payload: LocalNotificationPayload, focused: boolean, active: string | null) {
  const target = parsePushLink(payload.deepLink);
  return focused && !!target && target.session === active;
}

export function createPushNotifications(options: PushClientOptions, bridge: DesktopBridge | undefined, navigate: (link:string)=>void) {
  if (bridge?.notifyPush) {
    // Native click event comes back via the narrow preload IPC.
    const sdk = new ElectronPushClient({...options,suppressWhenFocused:false,host:{
      isSupported:()=>true,isWindowFocused:pageActive,focusWindow:()=>{},
      createNotification:payload=>({on:()=>{},show:()=>{void bridge.notifyPush!({title:payload.title,body:payload.body,deepLink:payload.deepLink||"skiff://home",...(payload.tag?.startsWith("approval:")?{activityId:payload.tag.slice(9)}:{})}).catch(()=>{});}})
    }});
    const dispose=bridge.onPushNavigate?.(navigate);
    return {notify:(payload:LocalNotificationPayload)=>sdk.notify(payload),dispose:()=>{dispose?.();void bridge.clearPushNotices?.().catch(()=>{});}};
  }
  const sdk=new WebPushClient({...options,suppressWhenFocused:false,onNavigate:link=>navigate(link||"skiff://home")});
  const permission=()=>{
    if (sdk.getPermission()==="default") void sdk.requestPermission().catch(()=>{});
  };
  // Browser permission requests are only reliable on a user gesture.
  document.addEventListener("click",permission,{once:true});
  return {notify:(payload:LocalNotificationPayload)=>sdk.notify(payload),dispose:()=>document.removeEventListener("click",permission)};
}
