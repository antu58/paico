import {report} from "./health";
import type { UserNotification, NotificationToast, Workspace } from "./models";
import { authorizedFetch, getAuth, validAuth } from "./auth";
import {viewStream} from "./visibility";
import {desktop} from "../desktop";
import type { Lang } from "../preferences";

// Older persisted deletion notifications still carry the former system copy.
// Normalize only that known message family; never rewrite user-provided names.
export function notificationCopy(n: NotificationToast, lang: Lang) {
  let title = lang === "zh" ? n.title : n.title_en || n.title;
  let message = lang === "zh" ? n.message : n.message_en || n.message;
  if (n.kind === "transfer.failed") {
    if (message === "connection_failed" || message?.startsWith("Direct connection failed.") ||
        message === "点对点直连失败，请检查双方网络环境后重试" || message === "点对点连接失败，请检查双方网络后重试。") {
      message = lang === "zh" ? "点对点连接失败，请检查双方网络后重试。" : "Direct connection failed. Check both networks and retry.";
    } else if (lang === "zh" && !/[一-鿿]/.test(message || "")) {
      message = message?.startsWith("Direct connection timed out.") ? "建立连接超时，请检查双方网络后重试。" : "文件传输失败，请检查目标设备和网络后重试。";
    } else if (lang === "en" && /[一-鿿]/.test(message || "")) {
      message = "File transfer failed. Check the target device and network and try again.";
    }
  }
  if (n.kind === "bot.delete") {
    title = title.replace(/^删除成员(?=「.*」失败$|失败$)/, "删除派派").replace(/^Could not delete member(?= |$)/, "Could not delete Pai");
    if (message === "成员及其附件已清理。") message = "派派及其附件已清理。";
    if (message === "The member and its attachments have been removed.") message = "The Pai and its attachments have been removed.";
  }
  return {title, message};
}
const browserId=()=>crypto.randomUUID().replace(/-/g,"");
let browserSessionId:string|undefined;
export function browserName(ua:string, touch=0){const browser=/Edg\//.test(ua)?"Edge":/Firefox\//.test(ua)?"Firefox":/Chrome\//.test(ua)||/CriOS\//.test(ua)?"Chrome":/Safari\//.test(ua)?"Safari":"Browser";const platform=/iPad/.test(ua)||(/Macintosh/.test(ua)&&touch>1)?"iPad":/iPhone/.test(ua)?"iPhone":/Android/.test(ua)?"Android":/Macintosh/.test(ua)?"macOS":/Windows/.test(ua)?"Windows":/Linux/.test(ua)?"Linux":"Web";return browser+" · "+platform;}

/** Best available system version in the browser UA (desktop-mode iPad included). */
export function browserOSVersion(ua: string, touch = 0): string {
  const version = (pattern: RegExp) => ua.match(pattern)?.[1]?.replace(/_/g, ".") || "";
  const label = (name: string, value: string) => value ? name + " " + value : name;
  if (/iPad/i.test(ua)) return label("iPadOS", version(/(?:CPU (?:iPhone )?OS|OS) ([\d_]+)/i));
  if (/Macintosh/i.test(ua) && touch > 1) {
    const safari = version(/Version\/([\d.]+)/i);
    return safari && /Safari\//i.test(ua) ? "iPadOS / Safari " + safari : "iPadOS";
  }
  if (/iPhone|iPod/i.test(ua)) return label("iOS", version(/(?:iPhone OS|CPU OS) ([\d_]+)/i));
  if (/Android/i.test(ua)) return label("Android", version(/Android ([\d.]+)/i));
  if (/Macintosh|Mac OS X/i.test(ua)) return label("macOS", version(/Mac OS X ([\d_.]+)/i));
  if (/Windows/i.test(ua)) {
    const nt = version(/Windows NT ([\d.]+)/i);
    return ({"10.0":"Windows 10/11","6.3":"Windows 8.1","6.2":"Windows 8","6.1":"Windows 7"} as Record<string,string>)[nt] || label("Windows", nt ? "NT " + nt : "");
  }
  if (/Linux/i.test(ua)) return "Linux";
  return "Web";
}


export type WorkspaceEvent = {
  event_id: string;
  type: string;
  user_id: string;
  resource_type: string;
  resource_id: string;
  occurred_at: string;
  payload: Record<string, unknown>;
};

/** Apply the complete SSE notification row, or remove a terminal one. */
export function updatePendingNotifications(previous: readonly UserNotification[], next: UserNotification): UserNotification[] {
  const known = previous.find(n => n.id === next.id);
  if (known && Date.parse(known.updated_at) > Date.parse(next.updated_at)) return [...previous];
  return [...previous.filter(n => n.id !== next.id), ...(next.status === "pending" ? [next] : [])]
    .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at) || a.id.localeCompare(b.id));
}

export function applyNotificationEvent(workspace: Workspace, event: WorkspaceEvent): Workspace {
  const pending = workspace.notifications || [];
  if (event.type === "notification.created" || event.type === "notification.updated") {
    const next = event.payload as UserNotification;
    if (next.id !== event.resource_id || !["pending", "resolved", "dismissed"].includes(next.status)) return workspace;
    return {...workspace, notifications: updatePendingNotifications(pending, next),
      // A failure has finished and cleared the server's deletion marker.
      bots: next.status === "pending" && next.kind === "bot.delete"
        ? workspace.bots.map(b => b.bot_id === next.resource_id ? {...b, deleting_at: null} : b)
        : workspace.bots};
  }
  if (event.type === "toast") {
    const toast = event.payload as NotificationToast;
    return {...workspace, notifications: pending.filter(n => n.id !== toast.resolved_notification_id)};
  }
  return workspace;
}

// Streaming fetch permits the same Bearer authorization as REST, without
// putting credentials in URLs or creating a separate browser-only ticket.
export class SSEFrames {
  private pending = "";
  private event = "message";
  private data: string[] = [];
  push(chunk: string, emit: (event: string, data: string) => void) {
    this.pending += chunk;
    if (this.pending.length > 1024 * 1024) throw Error("notification frame too large");
    let at: number;
    while ((at = this.pending.indexOf("\n")) >= 0) {
      const line = this.pending.slice(0, at).replace(/\r$/, "");
      this.pending = this.pending.slice(at + 1);
      if (!line) {
        if (this.data.length) emit(this.event, this.data.join("\n"));
        this.event = "message";
        this.data = [];
      } else if (line.startsWith("event:")) {
        this.event = line.slice(6).replace(/^ /, "");
      } else if (line.startsWith("data:")) {
        this.data.push(line.slice(5).replace(/^ /, ""));
      }
    }
  }
}

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise(resolve => {
    const done = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal.addEventListener("abort", done, { once: true });
    if (signal.aborted) done();
  });
}

export async function subscribeWorkspace(
  base: string,
  userId: string,
  signal: AbortSignal,
  onChange: (event?: WorkspaceEvent) => void,
  onDisconnect?: () => void,
  onReady?: (hostReady: boolean) => void,
  onResync?: () => void,
) {
  let delay = 250;
  const seen = new Set<string>();
  while (!signal.aborted) {
    const auth = await validAuth().catch(()=>undefined);
    if(auth===undefined){await pause(delay,signal);delay=Math.min(delay*2,15000);continue;}
    if (!auth) {
      onChange();
      return;
    }
    let readySample=false;
    const view=viewStream(base);
    const attempt = new AbortController();
    const stop = () => attempt.abort();
    signal.addEventListener("abort", stop, {once: true});
    if (signal.aborted) stop();
    let watchdog: ReturnType<typeof setTimeout>;
    const touched = () => {
      clearTimeout(watchdog);
      watchdog = setTimeout(stop, 40_000);
    };
    touched();
    try {
      const response = await authorizedFetch(base.replace(/\/$/, "") + "/notifications/stream", {
        headers: { "X-Skiff-View":view.header, Accept: "text/event-stream", "X-Skiff-Notification-Features":"chat-stream-v1,notice-v1", ...(!desktop&&typeof navigator!=="undefined"?{"X-Skiff-Browser-Id":browserSessionId??=browserId(),"X-Skiff-Browser-Name":browserName(navigator.userAgent,navigator.maxTouchPoints).replace(" · "," / "),"X-Skiff-Browser-OS":browserOSVersion(navigator.userAgent,navigator.maxTouchPoints)}:{}) },
        signal: attempt.signal,
        cache: "no-store",
      });
      if (response.status === 400) return;
      if (response.status === 401) {
        if (!signal.aborted && !getAuth()) {onChange();return;}
        throw Error("notification authorization unavailable");
      }
      if (!response.ok || !response.body || !response.headers.get("content-type")?.includes("text/event-stream"))
        throw Error("notification unavailable");
      const parser = new SSEFrames();
      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      const cancelRead=()=>{void reader.cancel().catch(()=>{});};
      attempt.signal.addEventListener("abort",cancelRead,{once:true});
      if(attempt.signal.aborted)cancelRead();
      try {
        while (!attempt.signal.aborted) {
          const { done, value } = await reader.read();
          if (done||attempt.signal.aborted) break;
          touched();
          parser.push(decoder.decode(value, {stream: true}), (type, data) => {
            if (signal.aborted || attempt.signal.aborted || !getAuth()) return;
            if (type === "ready") {
              delay = 250;
              view.ready();
              if(!readySample){report("connected");readySample=true;}
              let hostReady = false;
              try {
                const ready = JSON.parse(data);
                hostReady = ready.protocol_version === 1 && ready.requires_snapshot === true;
              } catch { /* Legacy connections cannot authorize host reads. */ }
              onReady?.(hostReady);
              onChange(); // reconcile the durable cursor and active streams after subscribing
              return;
            }
            if (type === "resync-required") {
              onResync?.();
              onChange();
              stop();
              return;
            }
            let event: WorkspaceEvent;
            try { event = JSON.parse(data); } catch { return; }
            if (!event || event.type !== type || event.user_id !== userId || !event.event_id || seen.has(event.event_id)) return;
            seen.add(event.event_id);
            if (seen.size > 2048) seen.delete(seen.values().next().value!);
            if (type === "memory.save.status") return;
            if (type === "bot.memory.changed") event.payload = {};
            if (type === "message.created" && event.payload?.role === "system")
              event.payload = {session_id:event.payload.session_id};
            onChange(event);
          });
        }
      } finally {
        attempt.signal.removeEventListener("abort",cancelRead);
        await reader.cancel().catch(() => {});
        reader.releaseLock();
      }
    } catch {
      // Brief disconnects are routine (service restarts, offline, token
      // revalidation). Reconnect with backoff, then synchronize from the cursor.
    } finally {
      view.close();
      clearTimeout(watchdog!);
      signal.removeEventListener("abort", stop);
      attempt.abort();
      if (!signal.aborted){if(readySample)report("disconnect");onDisconnect?.();}
    }
    if(signal.aborted)return;
    await pause(delay + Math.random() * delay * .2, signal);
    delay = Math.min(delay * 2, 15_000);
  }
}
