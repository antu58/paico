import { describe, expect, it, vi } from "vitest";
import { WebPushClient, type BrowserNotificationConstructor } from "../src/web.js";
import { ElectronPushClient, type ElectronNotificationHost } from "../src/electron.js";

function createFakeFetch() {
  const calls: Array<{ url: string; method: string; headers: Record<string, string>; body?: string }> = [];
  const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({
      url: String(input),
      method: (init?.method || "GET").toUpperCase(),
      headers: (init?.headers as Record<string, string>) || {},
      body: init?.body ? String(init.body) : undefined
    });
    return new Response(JSON.stringify({ ok: true }), { status: 200 });
  }) as unknown as typeof fetch;
  return { calls, fetchImpl };
}

describe("@network-base/push-client WebPushClient", () => {
  it("suppresses popup when focused, shows & navigates on click when backgrounded, and throttles heartbeats", async () => {
    let now = 1_000_000;
    let visible = true;
    let focused = true;
    let focusCalls = 0;
    const instanceHolder: { current: { onclick: ((ev: Event) => unknown) | null; close: ReturnType<typeof vi.fn>; title: string } | null } = { current: null };

    class FakeNotification {
      static permission: NotificationPermission = "granted";
      static requestPermission = vi.fn(async () => "granted" as NotificationPermission);
      onclick: ((ev: Event) => unknown) | null = null;
      close = vi.fn();
      title: string;
      constructor(title: string) {
        this.title = title;
        instanceHolder.current = this;
      }
    }

    const { calls, fetchImpl } = createFakeFetch();
    const navigated: Array<{ deepLink?: string; title: string }> = [];

    const client = new WebPushClient({
      baseUrl: "https://api.network-base.test/push",
      appId: "skiff",
      deviceId: "browser-tab-1",
      authTokenProvider: () => "web-jwt-1",
      minHeartbeatGapMs: 10_000,
      heartbeatIntervalMs: 60_000,
      notificationCtor: FakeNotification as unknown as BrowserNotificationConstructor,
      isPageVisible: () => visible,
      isWindowFocused: () => focused,
      focusWindow: () => { focusCalls++; },
      onNavigate: (deepLink, payload) => navigated.push({ deepLink, title: payload.title }),
      fetchImpl,
      nowMs: () => now
    });

    // Register presence + throttled heartbeat
    await client.startPresence();
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toContain("/v1/devices/register");
    expect(calls[0].body).toContain("\"channel\":\"web_local\"");
    expect(calls[0].body).toContain("\"platform\":\"web\"");

    // Within 10s throttle window -> skipped
    now += 3_000;
    expect(await client.heartbeat()).toBe(false);
    expect(calls).toHaveLength(1);

    // After throttle window -> heartbeat sent
    now += 10_000;
    expect(await client.heartbeat()).toBe(true);
    expect(calls).toHaveLength(2);
    expect(calls[1].url).toContain("/v1/devices/browser-tab-1/heartbeat?app_id=skiff");

    // Focused & visible -> suppressed
    const suppressed = client.notify({ title: "新消息", body: "你在当前窗口", deepLink: "skiff://chat/1" });
    expect(suppressed).toEqual({ shown: false, reason: "suppressed_focused" });

    // Backgrounded -> shown & click triggers focus + onNavigate
    focused = false;
    const shown = client.notify({ title: "新私信", body: "Alice 发来消息", deepLink: "skiff://chat/42" });
    expect(shown).toEqual({ shown: true });
    expect(instanceHolder.current?.title).toBe("新私信");

    instanceHolder.current?.onclick?.({} as Event);
    expect(focusCalls).toBe(1);
    expect(instanceHolder.current?.close).toHaveBeenCalledTimes(1);
    expect(navigated).toEqual([{ deepLink: "skiff://chat/42", title: "新私信" }]);

    // Logout -> unregister
    await client.unregister();
    expect(calls[2].method).toBe("DELETE");
    expect(calls[2].url).toContain("/v1/devices/browser-tab-1?app_id=skiff");
  });
});

describe("@network-base/push-client ElectronPushClient", () => {
  it("registers desktop web_local presence, suppresses when focused, and focuses window on click", async () => {
    let focused = false;
    let focusCalls = 0;
    const clickHolder: { current: (() => void) | null } = { current: null };
    const shownTitles: string[] = [];

    const host: ElectronNotificationHost = {
      isSupported: () => true,
      isWindowFocused: () => focused,
      focusWindow: () => { focusCalls++; },
      createNotification: (payload) => ({
        show: () => { shownTitles.push(payload.title); },
        on: (_event, listener) => { clickHolder.current = listener; }
      })
    };

    const { calls, fetchImpl } = createFakeFetch();
    const navigated: Array<string | undefined> = [];

    const client = new ElectronPushClient({
      baseUrl: "https://api.network-base.test/push",
      appId: "skiff",
      deviceId: "electron-mac-01",
      authTokenProvider: () => "desktop-jwt",
      host,
      onNavigate: (deepLink) => navigated.push(deepLink),
      fetchImpl
    });

    await client.startPresence();
    expect(calls[0].body).toContain("\"platform\":\"desktop\"");
    expect(calls[0].body).toContain("\"channel\":\"web_local\"");

    // Unfocused -> shows OS notification and wires click
    expect(client.notify({ title: "轻舟桌面提醒", body: "有新的审批待处理", deepLink: "skiff://approval/9" })).toEqual({ shown: true });
    expect(shownTitles).toEqual(["轻舟桌面提醒"]);
    clickHolder.current?.();
    expect(focusCalls).toBe(1);
    expect(navigated).toEqual(["skiff://approval/9"]);

    // Focused -> suppresses duplicate desktop popup
    focused = true;
    expect(client.notify({ title: "重复提醒", body: "应抑制" })).toEqual({ shown: false, reason: "suppressed_focused" });

    await client.unregister();
    expect(calls[1].method).toBe("DELETE");
  });
});
