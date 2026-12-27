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

/** Only the committed REST projection can authorize opening a clicked session. */
export function validPushTarget(target:PushTarget, account:string, workspace:Workspace) {
  return !workspace.offline && workspace.account?.user_id===account &&
    workspace.bots.some(b=>b.bot_id===target.bot&&!b.deleting_at) &&
    workspace.sessions.some(s=>s.session_id===target.session&&s.bot_id===target.bot&&!s.deleting_at);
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

// Only a server verdict is a local notification. No transcript lookup.
export function eventPush(event: WorkspaceEvent, _workspace: Workspace, _english: boolean): LocalNotificationPayload | undefined {
  const {notice_id,bot_id,session_id,title,body}=event.payload;
  if(event.type!=="notice.ready"||event.resource_type!=="session"||event.resource_id!==session_id||
    typeof notice_id!=="string"||!/^[a-f0-9]{32}$/.test(notice_id)||typeof bot_id!=="string"||
    typeof title!=="string"||typeof body!=="string"||!body)return;
  const deepLink=pushLink(bot_id,session_id);
  if(deepLink==="skiff://home")return;
  return {title,body,deepLink,tag:notice_id};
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
      createNotification:payload=>({on:()=>{},show:()=>{void bridge.notifyPush!({title:payload.title,body:payload.body,deepLink:payload.deepLink||"skiff://home",...(payload.tag?{noticeId:payload.tag}:{})}).catch(()=>{});}})
    }});
    const dispose=bridge.onPushNavigate?.(navigate);
    return {notify:(payload:LocalNotificationPayload)=>sdk.notify(payload),close:(tag:string)=>void bridge.clearPushNotices?.(tag).catch(()=>{}),dispose:()=>{dispose?.();void bridge.clearPushNotices?.().catch(()=>{});}};
  }
  const active=new Map<string,Notification>();
  const close=(tag:string)=>{active.get(tag)?.close();active.delete(tag);};
  const notificationCtor=typeof Notification==="undefined" ? undefined : class extends Notification {
    constructor(title:string,options?:NotificationOptions) {
      super(title,options);
      const tag=options?.tag;
      if(!tag)return;
      active.set(tag,this);
      this.onclose=()=>{if(active.get(tag)===this)active.delete(tag);};
    }
  };
  const sdk=new WebPushClient({...options,notificationCtor,suppressWhenFocused:false,onNavigate:link=>navigate(link||"skiff://home")});
  const permission=()=>{
    if (sdk.getPermission()==="default") void sdk.requestPermission().catch(()=>{});
  };
  // Browser permission requests are only reliable on a user gesture.
  document.addEventListener("click",permission,{once:true});
  return {notify:(payload:LocalNotificationPayload)=>sdk.notify(payload),close,dispose:()=>{document.removeEventListener("click",permission);active.forEach((_,tag)=>close(tag));}};
}
