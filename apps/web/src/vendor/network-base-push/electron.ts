import { PresenceReporter } from "./presence.js";
import type {
  LocalNotificationPayload,
  NavigateCallback,
  NotifyOutcome,
  PushClientOptions
} from "./types.js";

export interface ElectronNativeNotification {
  show(): void;
  close?(): void;
  on(event: "click", listener: () => void): void;
}

export interface ElectronNotificationHost {
  isSupported(): boolean;
  isWindowFocused(): boolean;
  focusWindow(): void;
  createNotification(payload: LocalNotificationPayload): ElectronNativeNotification;
}

export interface ElectronPushClientOptions extends PushClientOptions {
  host: ElectronNotificationHost;
}

/**
 * Electron desktop push client (works in Electron main or renderer process).
 * Registers `platform="desktop"`, `channel="web_local"` and reports throttled
 * active heartbeats so mobile devices are suppressed while the desktop app is active.
 */
export class ElectronPushClient {
  private readonly presence: PresenceReporter;
  private readonly host: ElectronNotificationHost;
  private readonly heartbeatIntervalMs: number;
  private readonly suppressWhenFocused: boolean;
  private onNavigate?: NavigateCallback;
  private timer: ReturnType<typeof setInterval> | null = null;

  constructor(options: ElectronPushClientOptions) {
    this.presence = new PresenceReporter("desktop", options);
    this.host = options.host;
    this.heartbeatIntervalMs = options.heartbeatIntervalMs ?? 20_000;
    this.suppressWhenFocused = options.suppressWhenFocused ?? true;
    this.onNavigate = options.onNavigate;
  }

  setOnNavigate(handler?: NavigateCallback): void {
    this.onNavigate = handler;
  }

  async startPresence(): Promise<void> {
    await this.presence.register();
    if (this.timer) return;
    this.timer = setInterval(() => {
      if (this.host.isWindowFocused()) {
        void this.presence.heartbeat().catch(() => undefined);
      }
    }, this.heartbeatIntervalMs);
  }

  stopPresence(): void {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = null;
    }
  }

  async notifyWindowFocused(): Promise<boolean> {
    return this.presence.heartbeat(false);
  }

  async unregister(): Promise<void> {
    this.stopPresence();
    await this.presence.unregister();
  }

  /**
   * Displays an OS native notification via Electron's Notification API unless
   * the desktop window is currently focused (anti-disturb suppression).
   */
  notify(payload: LocalNotificationPayload): NotifyOutcome {
    if (this.suppressWhenFocused && this.host.isWindowFocused()) {
      return { shown: false, reason: "suppressed_focused" };
    }
    if (!this.host.isSupported()) {
      return { shown: false, reason: "unsupported" };
    }
    const nativeNotif = this.host.createNotification(payload);
    nativeNotif.on("click", () => {
      this.host.focusWindow();
      this.onNavigate?.(payload.deepLink, payload);
    });
    nativeNotif.show();
    return { shown: true };
  }
}
