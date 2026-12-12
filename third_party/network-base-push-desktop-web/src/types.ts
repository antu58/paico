export type DesktopWebPlatform = "web" | "desktop";

export type NotificationPermissionState = "granted" | "denied" | "default" | "unsupported";

export interface LocalNotificationPayload {
  title: string;
  body: string;
  deepLink?: string;
  tag?: string;
  icon?: string;
  silent?: boolean;
  data?: Record<string, unknown>;
}

export type NavigateCallback = (deepLink: string | undefined, payload: LocalNotificationPayload) => void;

export interface PushClientOptions {
  baseUrl: string;
  appId: string;
  deviceId: string;
  authTokenProvider: () => Promise<string> | string;
  appVersion?: string;
  locale?: string;
  /** Periodic active heartbeat interval while focused/visible (default 20_000ms). */
  heartbeatIntervalMs?: number;
  /** Minimum gap between two heartbeat HTTP calls to avoid bursts (default 8_000ms). */
  minHeartbeatGapMs?: number;
  /** Suppress native popup when app window is currently visible & focused (default true). */
  suppressWhenFocused?: boolean;
  /** Unified click handler called after focusing the window. */
  onNavigate?: NavigateCallback;
  /** Injectable fetch implementation for testing or Electron main process. */
  fetchImpl?: typeof fetch;
  /** Injectable clock in ms for deterministic testing. */
  nowMs?: () => number;
}

export interface NotifyOutcome {
  shown: boolean;
  reason?: "suppressed_focused" | "permission_denied" | "unsupported";
}
