import { PresenceReporter } from "./presence.js";
import type {
  LocalNotificationPayload,
  NavigateCallback,
  NotificationPermissionState,
  NotifyOutcome,
  PushClientOptions
} from "./types.js";

export interface BrowserNotificationInstance {
  onclick: ((ev: Event) => unknown) | null;
  close(): void;
}

export interface BrowserNotificationConstructor {
  readonly permission: NotificationPermission;
  requestPermission(): Promise<NotificationPermission>;
  new (title: string, options?: NotificationOptions): BrowserNotificationInstance;
}

export interface WebPushClientOptions extends PushClientOptions {
  notificationCtor?: BrowserNotificationConstructor;
  isPageVisible?: () => boolean;
  isWindowFocused?: () => boolean;
  focusWindow?: () => void;
}

export class WebPushClient {
  private readonly presence: PresenceReporter;
  private readonly heartbeatIntervalMs: number;
  private readonly suppressWhenFocused: boolean;
  private readonly notificationCtor?: BrowserNotificationConstructor;
  private readonly isPageVisible: () => boolean;
  private readonly isWindowFocused: () => boolean;
  private readonly focusWindow: () => void;
  private onNavigate?: NavigateCallback;

  private timer: ReturnType<typeof setInterval> | null = null;
  private cleanupListeners: (() => void) | null = null;

  constructor(options: WebPushClientOptions) {
    this.presence = new PresenceReporter("web", options);
    this.heartbeatIntervalMs = options.heartbeatIntervalMs ?? 20_000;
    this.suppressWhenFocused = options.suppressWhenFocused ?? true;
    this.onNavigate = options.onNavigate;
    this.notificationCtor = options.notificationCtor ?? (typeof Notification !== "undefined" ? (Notification as unknown as BrowserNotificationConstructor) : undefined);
    this.isPageVisible = options.isPageVisible ?? (() => typeof document !== "undefined" ? document.visibilityState === "visible" : false);
    this.isWindowFocused = options.isWindowFocused ?? (() => typeof document !== "undefined" ? document.hasFocus() : false);
    this.focusWindow = options.focusWindow ?? (() => { if (typeof window !== "undefined") window.focus(); });
  }

  setOnNavigate(handler?: NavigateCallback): void {
    this.onNavigate = handler;
  }

  getPermission(): NotificationPermissionState {
    if (!this.notificationCtor) return "unsupported";
    return this.notificationCtor.permission;
  }

  async requestPermission(): Promise<NotificationPermissionState> {
    if (!this.notificationCtor) return "unsupported";
    return this.notificationCtor.requestPermission();
  }

  async startPresence(): Promise<void> {
    await this.presence.register();
    if (this.cleanupListeners) return;

    const pingIfVisible = () => {
      if (this.isPageVisible()) {
        void this.presence.heartbeat().catch(() => undefined);
      }
    };

    if (typeof document !== "undefined" && typeof window !== "undefined") {
      document.addEventListener("visibilitychange", pingIfVisible);
      window.addEventListener("focus", pingIfVisible);
      this.cleanupListeners = () => {
        document.removeEventListener("visibilitychange", pingIfVisible);
        window.removeEventListener("focus", pingIfVisible);
      };
    }

    this.timer = setInterval(pingIfVisible, this.heartbeatIntervalMs);
  }

  stopPresence(): void {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = null;
    }
    this.cleanupListeners?.();
    this.cleanupListeners = null;
  }

  async heartbeat(force = false): Promise<boolean> {
    return this.presence.heartbeat(force);
  }

  async unregister(): Promise<void> {
    this.stopPresence();
    await this.presence.unregister();
  }

  /**
   * Displays a browser Notification unless the current tab is visible and focused
   * (anti-disturb suppression). Clicking focuses the browser tab and invokes onNavigate.
   */
  notify(payload: LocalNotificationPayload): NotifyOutcome {
    if (this.suppressWhenFocused && this.isPageVisible() && this.isWindowFocused()) {
      return { shown: false, reason: "suppressed_focused" };
    }
    if (!this.notificationCtor) {
      return { shown: false, reason: "unsupported" };
    }
    if (this.notificationCtor.permission !== "granted") {
      return { shown: false, reason: "permission_denied" };
    }

    const instance = new this.notificationCtor(payload.title, {
      body: payload.body,
      tag: payload.tag,
      icon: payload.icon,
      silent: payload.silent,
      data: { ...(payload.data || {}), deep_link: payload.deepLink }
    });
    instance.onclick = () => {
      this.focusWindow();
      instance.close();
      this.onNavigate?.(payload.deepLink, payload);
    };
    return { shown: true };
  }
}
