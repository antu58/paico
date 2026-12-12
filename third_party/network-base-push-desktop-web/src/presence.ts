import type { DesktopWebPlatform, PushClientOptions } from "./types.js";

export class PresenceReporter {
  private readonly baseUrl: string;
  private readonly appId: string;
  private readonly deviceId: string;
  private readonly platform: DesktopWebPlatform;
  private readonly authTokenProvider: () => Promise<string> | string;
  private readonly appVersion: string;
  private readonly locale: string;
  private readonly minHeartbeatGapMs: number;
  private readonly fetchImpl: typeof fetch;
  private readonly nowMs: () => number;

  private registered = false;
  private lastHeartbeatAt = 0;

  constructor(platform: DesktopWebPlatform, options: PushClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.appId = options.appId;
    this.deviceId = options.deviceId;
    this.platform = platform;
    this.authTokenProvider = options.authTokenProvider;
    this.appVersion = options.appVersion || "";
    this.locale = options.locale || (typeof navigator !== "undefined" ? navigator.language : "zh-CN");
    this.minHeartbeatGapMs = options.minHeartbeatGapMs ?? 8_000;
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.nowMs = options.nowMs ?? (() => Date.now());
  }

  async register(): Promise<void> {
    const token = await this.authTokenProvider();
    const res = await this.fetchImpl(`${this.baseUrl}/v1/devices/register`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json",
        Authorization: `Bearer ${token}`
      },
      body: JSON.stringify({
        app_id: this.appId,
        device_id: this.deviceId,
        platform: this.platform,
        vendor: "other",
        channel: "web_local",
        push_token: "",
        sandbox: false,
        app_version: this.appVersion,
        locale: this.locale
      })
    });
    if (!res.ok) {
      throw new Error(`push device register failed (${res.status})`);
    }
    this.registered = true;
    this.lastHeartbeatAt = this.nowMs();
  }

  /**
   * Sends a throttled active presence heartbeat to `/v1/devices/{deviceId}/heartbeat`.
   * Returns true if a network call was made, false if skipped by throttling.
   */
  async heartbeat(force = false): Promise<boolean> {
    const now = this.nowMs();
    if (!this.registered) {
      await this.register();
      return true;
    }
    if (!force && now - this.lastHeartbeatAt < this.minHeartbeatGapMs) {
      return false;
    }
    const token = await this.authTokenProvider();
    const encodedDevice = encodeURIComponent(this.deviceId);
    const encodedApp = encodeURIComponent(this.appId);
    const res = await this.fetchImpl(`${this.baseUrl}/v1/devices/${encodedDevice}/heartbeat?app_id=${encodedApp}`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json",
        Authorization: `Bearer ${token}`
      },
      body: "{}"
    });
    if (!res.ok) {
      throw new Error(`push heartbeat failed (${res.status})`);
    }
    this.lastHeartbeatAt = now;
    return true;
  }

  async unregister(): Promise<void> {
    const token = await this.authTokenProvider();
    const encodedDevice = encodeURIComponent(this.deviceId);
    const encodedApp = encodeURIComponent(this.appId);
    const res = await this.fetchImpl(`${this.baseUrl}/v1/devices/${encodedDevice}?app_id=${encodedApp}`, {
      method: "DELETE",
      headers: {
        Accept: "application/json",
        Authorization: `Bearer ${token}`
      }
    });
    if (!res.ok) {
      throw new Error(`push unregister failed (${res.status})`);
    }
    this.registered = false;
    this.lastHeartbeatAt = 0;
  }
}
