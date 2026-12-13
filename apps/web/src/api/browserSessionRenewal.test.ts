import { afterEach, describe, expect, it, vi } from "vitest";

const origin = "https://skiff.example.test:8443";
const key = "skiff.auth.session";
let cleanup: (() => void) | undefined;

afterEach(() => {
  cleanup?.();
  cleanup = undefined;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.resetModules();
});

async function fixture(mode: string | undefined = "remote", electron = false, visible = true) {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-09T12:00:00Z"));
  vi.stubEnv("VITE_MODE", mode);
  vi.stubEnv("VITE_API_BASE", "");
  vi.stubEnv("VITE_GATEWAY_URL", origin);
  vi.stubEnv("VITE_OIDC_CLIENT_ID", "skiff-client");
  const mem = new Map<string, string>();
  const storage = {
    getItem: (k: string) => mem.get(k) ?? null,
    setItem: (k: string, value: string) => mem.set(k, value),
    removeItem: (k: string) => mem.delete(k),
  };
  const doc = Object.assign(new EventTarget(), { visibilityState: visible ? "visible" : "hidden" });
  const win = Object.assign(new EventTarget(), electron ? { skiffDesktop: {} } : {});
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("location", { origin, href: origin + "/skiff/" });
  vi.stubGlobal("sessionStorage", storage);
  vi.stubGlobal("localStorage", storage);
  const session = {token: "old-access", refreshToken: "old-refresh", email: "test@example.test", expiresAt: Date.now() + 1_000};
  mem.set(key, JSON.stringify(session));
  const auth = await import("./auth");
  const account = await import("./account");
  const stop = () => auth.startAuthRefresh()();
  cleanup = () => { auth.clearAuth(); stop(); };
  const fetcher = vi.fn(async (path: string, _init: RequestInit) =>
    path === "/oauth2/token"
      ? Response.json({access_token: "new-access", refresh_token: "new-refresh", expires_in: 900})
      : Response.json({protocol_version: 1, active: true}));
  vi.stubGlobal("fetch", fetcher);
  const renewalCalls = () => fetcher.mock.calls.filter(([path]) => path === "/oauth2/browser-session");
  const visibility = (value: string) => {
    doc.visibilityState = value;
    doc.dispatchEvent(new Event("visibilitychange"));
  };
  return { ...auth, ...account, mem, session, fetcher, renewalCalls, visibility, win };
}

describe("Identity browser-session renewal", () => {
  it("refreshes the Skiff token and independently POSTs a cookie-only same-origin renewal", async () => {
    const { refreshAccessToken, getAuth, fetcher, renewalCalls } = await fixture();
    let complete!: (response: Response) => void;
    fetcher.mockImplementation((path: string) => path === "/oauth2/browser-session"
      ? new Promise<Response>(resolve => { complete = resolve; })
      : Promise.resolve(Response.json({access_token: "new-access", refresh_token: "new-refresh", expires_in: 900})));
    expect(await refreshAccessToken()).toMatchObject({token: "new-access", refreshToken: "new-refresh"});
    expect(getAuth()?.token).toBe("new-access");
    expect(renewalCalls()).toEqual([["/oauth2/browser-session", {
      method: "POST", credentials: "include", cache: "no-store", redirect: "error",
      headers: {Accept: "application/json"}, signal: expect.any(AbortSignal),
    }]]);
    complete(Response.json({protocol_version: 1, active: true}));
  });

  it("does not renew the Identity cookie while refreshing a hidden Web tab", async () => {
    const { refreshAccessToken, getAuth, renewalCalls } = await fixture("remote", false, false);
    await refreshAccessToken();
    expect(getAuth()?.token).toBe("new-access");
    expect(renewalCalls()).toHaveLength(0);
  });

  it("also renews after a successful account-scoped token exchange", async () => {
    const { accountAuthToken, fetcher, getAuth, renewalCalls } = await fixture();
    fetcher.mockImplementation(async path => path === "/identity-api/oauth2/token"
      ? Response.json({access_token:"account-access", refresh_token:"account-refresh", expires_in:300})
      : Response.json({protocol_version:1, active:true}));
    expect(await accountAuthToken()).toMatchObject({token:"account-access"});
    expect(getAuth()).toMatchObject({token:"old-access", refreshToken:"account-refresh"});
    expect(renewalCalls()).toHaveLength(1);
  });

  it("merges concurrent calls and throttles five minutes after success", async () => {
    const { renewBrowserSession, fetcher, renewalCalls } = await fixture();
    let complete!: (response: Response) => void;
    fetcher.mockImplementationOnce(() => new Promise<Response>(resolve => { complete = resolve; }));
    const first = renewBrowserSession();
    expect(renewBrowserSession()).toBe(first);
    expect(renewalCalls()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1_000);
    complete(Response.json({protocol_version: 1, active: true}));
    await first;
    vi.setSystemTime(Date.now() + 5 * 60_000 - 1);
    await renewBrowserSession();
    expect(renewalCalls()).toHaveLength(1);
    vi.setSystemTime(Date.now() + 1);
    await renewBrowserSession();
    expect(renewalCalls()).toHaveLength(2);
  });

  it("renews restored auth and visible foreground only, detaching the listener at teardown", async () => {
    const { startAuthRefresh, renewBrowserSession, renewalCalls, visibility, mem } = await fixture("remote", false, false);
    // Avoid scheduling an access refresh during this foreground test.
    const session = JSON.parse(mem.get(key)!);
    delete session.refreshToken;
    session.expiresAt = Date.now() + 3_600_000;
    mem.set(key, JSON.stringify(session));
    const stop = startAuthRefresh();
    try {
      expect(renewalCalls()).toHaveLength(0);
      visibility("visible");
      await renewBrowserSession();
      expect(renewalCalls()).toHaveLength(1);
      visibility("hidden");
      vi.setSystemTime(Date.now() + 300_000);
      await renewBrowserSession();
      expect(renewalCalls()).toHaveLength(1);
      visibility("visible");
      await renewBrowserSession();
      expect(renewalCalls()).toHaveLength(2);
    } finally { stop(); }
    visibility("hidden");
    vi.setSystemTime(Date.now() + 300_000);
    visibility("visible");
    expect(renewalCalls()).toHaveLength(2);
  });

  it("attempts initialization with restored logged-in state, but not signed-out state", async () => {
    const { startAuthRefresh, clearAuth, renewalCalls, renewBrowserSession } = await fixture();
    const stop = startAuthRefresh();
    await renewBrowserSession();
    expect(renewalCalls()).toHaveLength(1);
    clearAuth();
    await renewBrowserSession();
    expect(renewalCalls()).toHaveLength(1);
    stop();
  });

  it("expires only the current login on a cookie 401", async()=>{
    const {renewBrowserSession,fetcher,mem,win,getAuth}=await fixture();
    const cleared=vi.fn();win.addEventListener("skiff:auth-cleared",cleared);
    let respond!:(r:Response)=>void;
    fetcher.mockImplementationOnce(()=>new Promise(resolve=>{respond=resolve;}));
    const stale=renewBrowserSession();
    mem.set(key,JSON.stringify({...getAuth(),loginId:"new-login"}));
    respond(new Response(null,{status:401}));await stale;
    expect(getAuth()?.loginId).toBe("new-login");expect(cleared).not.toHaveBeenCalled();
    fetcher.mockResolvedValueOnce(new Response(null,{status:401}));
    await renewBrowserSession();expect(mem.has(key)).toBe(false);expect(cleared).toHaveBeenCalledOnce();
  });

  it.each(["403", "429", "503", "network", "timeout", "inactive", "wrong-protocol"])("ignores %s without affecting the OAuth session and retries on next activity", async failure => {
    const { fetcher, refreshAccessToken, renewBrowserSession, getAuth, renewalCalls } = await fixture();
    fetcher.mockImplementation(async (path, init) => {
      if (path === "/oauth2/token") return Response.json({access_token: "new-access", refresh_token: "new-refresh", expires_in: 900});
      if (/^\d+$/.test(failure)) return new Response(null, {status:Number(failure)});
      if (failure === "inactive") return Response.json({protocol_version:1, active:false});
      if (failure === "wrong-protocol") return Response.json({protocol_version:2, active:true});
      if (failure === "timeout") return new Promise<Response>((_resolve, reject) => {
        init.signal!.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
      });
      throw new TypeError("offline");
    });
    await refreshAccessToken();
    const pending = renewBrowserSession();
    if (failure === "timeout") await vi.advanceTimersByTimeAsync(10_000);
    await pending;
    expect(getAuth()).toMatchObject({token:"new-access", refreshToken:"new-refresh"});
    fetcher.mockResolvedValue(Response.json({protocol_version:1, active:true}));
    const n = renewalCalls().length;
    await renewBrowserSession();
    expect(renewalCalls()).toHaveLength(n + 1);
    expect(getAuth()?.token).toBe("new-access");
  });

  it.each([
    ["remote", true],
    ["preview", false],
    [undefined, false],
  ] as const)("never renews in %s mode (desktop=%s)", async (mode, electron) => {
    // Explicit undefined uses the default app selection (Preview without an API base).
    const f = await fixture(mode ?? "", electron);
    const stop = f.startAuthRefresh();
    try {
      await f.refreshAccessToken();
      f.visibility("visible");
      await f.renewBrowserSession();
      expect(f.renewalCalls()).toHaveLength(0);
    } finally { stop(); }
  });
});

describe("Web operations entry", () => {
  it("hides the link for disabled administrators", async () => {
    const {operationsUrl} = await fixture("remote", false);
    expect(operationsUrl({id:"user",name:"User",email_verified:true,phone_verified:false,is_admin:true,disabled:true}, false)).toBeUndefined();
  });
  it.each([
    [true, false, false, origin + "/operations/"],
    [false, false, false, undefined],
    [true, true, false, undefined],
    [true, false, true, undefined],
  ] as const)("uses the canonical public URL only for Web admins", async (admin, desktop, preview, expected) => {
    const { operationsUrl } = await fixture("remote", desktop);
    expect(operationsUrl({id:"user", name:"User", email_verified:true, phone_verified:false, is_admin:admin}, preview)).toBe(expected);
  });
});
