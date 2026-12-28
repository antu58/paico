import { afterEach, describe, expect, it, vi } from "vitest";
afterEach(()=>{vi.unstubAllGlobals();vi.unstubAllEnvs();vi.resetModules();});
async function fixture(base = "/skiff/") {
 const origin=new URL(process.env.SKIFF_GATEWAY_URL || "https://paico.example.com").origin;
 vi.stubEnv("VITE_GATEWAY_URL",origin);
 vi.stubEnv("VITE_OIDC_CLIENT_ID","skiff-client");
 vi.stubEnv("BASE_URL",base);
 const mem=new Map<string,string>();
 vi.stubGlobal("sessionStorage",{setItem:(k:string,v:string)=>mem.set(k,v),getItem:(k:string)=>mem.get(k)||null,removeItem:(k:string)=>mem.delete(k)});
 const assign=vi.fn();const replaceState=vi.fn();
 vi.stubGlobal("location",{href:origin+base,origin,assign});vi.stubGlobal("history",{replaceState});
 const {RemoteAuth,getAuth,signOut,wasSignedOut}=await import("./auth");
 const auth=new RemoteAuth("/");
 await auth.beginLogin();
 const target=new URL(assign.mock.calls[0][0]);
 const pending=JSON.parse(mem.get("skiff.auth.pending")!);
 return {auth,origin,target,pending,mem,getAuth,replaceState,signOut,wasSignedOut};
}
describe("OIDC browser authorization",()=>{
 it.each(["/", "/skiff/", "/teams/pai/"])("exchanges a matching PKCE callback under %s once",async base=>{
  const {auth,origin,target,pending,mem,getAuth,replaceState}=await fixture(base);
  expect(target.origin).toBe(origin);expect(target.pathname).toBe("/oauth2/authorize");
  expect(target.searchParams.get("redirect_uri")).toBe(origin+base+"callback");
  expect(target.searchParams.get("scope")).toBe("openid profile skiff.access");expect(target.searchParams.get("state")).toBe(pending.state);expect(target.searchParams.get("nonce")).toBe(pending.nonce);
  const digest=await crypto.subtle.digest("SHA-256",new TextEncoder().encode(pending.verifier));
  expect(target.searchParams.get("code_challenge")).toBe(Buffer.from(digest).toString("base64url"));
  vi.stubGlobal("location",{href:origin+base+"callback?code=fixture&state="+pending.state});
  const fetcher=vi.fn(async (_path: string,_init:RequestInit)=>Response.json({access_token:"test-token",expires_in:900}));vi.stubGlobal("fetch",fetcher);
  await auth.completeLogin();
  expect(fetcher).toHaveBeenCalledTimes(1);expect(fetcher.mock.calls[0][0]).toBe("/oauth2/token");
  expect((fetcher.mock.calls[0][1].body as URLSearchParams).get("code_verifier")).toBe(pending.verifier);
  expect((fetcher.mock.calls[0][1].body as URLSearchParams).get("redirect_uri")).toBe(origin+base+"callback");
  expect(mem.has("skiff.auth.pending")).toBe(false);expect(getAuth()?.token).toBe("test-token");expect(replaceState).toHaveBeenCalledWith({},"",base);
 });
 it("rejects a mismatched callback before any token request",async()=>{
  const {auth,origin,mem}=await fixture();
  vi.stubGlobal("location",{href:origin+"/skiff/callback?code=fixture&state=wrong"});
  const fetcher=vi.fn();vi.stubGlobal("fetch",fetcher);
  await expect(auth.completeLogin()).rejects.toMatchObject({code:"login_context_expired",path:"/oauth2/callback"});
  expect(fetcher).not.toHaveBeenCalled();expect(mem.has("skiff.auth.pending")).toBe(false);
 });
 it("cleans up an error callback without exchanging a token",async()=>{
  const {auth,origin,pending,mem,replaceState}=await fixture();
  vi.stubGlobal("location",{href:origin+"/skiff/callback?error=access_denied&state="+pending.state});
  const fetcher=vi.fn();vi.stubGlobal("fetch",fetcher);
  await expect(auth.completeLogin()).rejects.toMatchObject({code:"access_denied",path:"/oauth2/callback"});
  expect(fetcher).not.toHaveBeenCalled();expect(mem.has("skiff.auth.pending")).toBe(false);
  expect(replaceState).toHaveBeenCalledWith({},"","/skiff/");
 });
 it("cleans up a bare callback and reports an error instead of restarting SSO",async()=>{
  const {auth,origin,mem,replaceState}=await fixture();
  vi.stubGlobal("location",{href:origin+"/skiff/callback"});
  await expect(auth.completeLogin()).rejects.toMatchObject({code:"login_context_expired",path:"/oauth2/callback"});
  expect(mem.has("skiff.auth.pending")).toBe(false);
  expect(replaceState).toHaveBeenCalledWith({},"","/skiff/");
 });
 it("keeps deliberate sign-out distinct from session expiry until successful sign-in",async()=>{
  const {auth,origin,mem,getAuth,wasSignedOut}=await fixture();
  const {createRemoteApi}=await import("./remote");
  expect(wasSignedOut()).toBe(false);
  mem.set("skiff.auth.session",JSON.stringify({token:"test",email:"",expiresAt:Date.now()+60_000}));
  expect((await createRemoteApi("/").mutate({type:"account.logout"})).account).toBeNull();
  expect(wasSignedOut()).toBe(true);
  expect(getAuth()).toBeNull();
  expect(wasSignedOut()).toBe(true);
  await auth.beginLogin();
  const pending=JSON.parse(mem.get("skiff.auth.pending")!);
  vi.stubGlobal("location",{href:origin+"/skiff/callback?code=fixture&state="+pending.state});
  vi.stubGlobal("fetch",vi.fn(async()=>Response.json({access_token:"test-token"})));
  await auth.completeLogin();
  expect(getAuth()?.token).toBe("test-token");
  expect(wasSignedOut()).toBe(false);
 });
});

describe("silent browser SSO", () => {
  async function browserFixture(origin = "https://skiff.example.test", isDesktop = false) {
    vi.stubEnv("VITE_GATEWAY_URL", origin);
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "skiff-client");
    vi.stubEnv("BASE_URL", "/skiff/");
    const session = new Map<string, string>(), local = new Map<string, string>();
    const storage = (mem: Map<string, string>) => ({
      setItem: (k:string, v:string) => mem.set(k,v),
      getItem: (k:string) => mem.get(k) ?? null,
      removeItem: (k:string) => mem.delete(k),
    });
    vi.stubGlobal("sessionStorage", storage(session));
    vi.stubGlobal("localStorage", storage(local));
    const page = { href: origin + "/skiff/", origin, assign: vi.fn() };
    const replaceState = vi.fn((_state: object, _title: string, path: string) => { page.href = origin + path; });
    const events = Object.assign(new EventTarget(), isDesktop ? { skiffDesktop: { authorize: vi.fn() } } : {});
    vi.stubGlobal("window", events);
    vi.stubGlobal("location", page);
    vi.stubGlobal("history", { replaceState });
    const fetcher = vi.fn(async (_path:string, _init:RequestInit) => Response.json({
      access_token: "sso-access", refresh_token: "sso-refresh", expires_in: 900,
    }));
    vi.stubGlobal("fetch", fetcher);
    const newPage = async () => {
      vi.resetModules();
      const module = await import("./auth");
      return { ...module, auth: new module.RemoteAuth("/") };
    };
    const pending = () => JSON.parse(session.get("skiff.auth.pending")!);
    const callback = (params: string) => { page.href = origin + "/skiff/callback?" + params; };
    return { session, local, page, replaceState, fetcher, events, newPage, pending, callback, origin };
  }

  it("binds the desktop external provider callback to the original PKCE and invite hint", async () => {
    const {session, newPage, events, origin, pending, page, fetcher} = await browserFixture(undefined, true);
    const {auth} = await newPage();
    session.set("paico.invite",JSON.stringify({code:"ABC23456",until:Date.now()+60_000}));
    await auth.beginLogin({type:"google",provider_id:"company",authorize_url:"https://untrusted.invalid/"});
    const bridge = (events as {skiffDesktop:{authorize:ReturnType<typeof vi.fn>}}).skiffDesktop;
    const url = new URL(bridge.authorize.mock.calls[0][0]);
    expect(url.origin).toBe(origin);
    expect(url.searchParams.get("invite")).toBe("ABC23456");
    expect(url.searchParams.get("identity_provider")).toBe("company");
    expect(url.searchParams.get("redirect_uri")).toBe(origin+"/skiff/callback");
    const saved = pending();
    expect(saved.state).toMatch(/^paico-desktop\.[a-zA-Z0-9_-]{32}$/);
    page.href = "http://127.0.0.1:1234/?state="+saved.state+"&code=grant";
    await auth.completeLogin();
    expect((fetcher.mock.calls[0][1].body as URLSearchParams).get("code_verifier")).toBe(saved.verifier);
    expect(session.has("paico.invite")).toBe(false);
  });

  it("returns to the login flow after an expired browser SSO, without a deliberate sign-out latch",async()=>{
    vi.stubEnv("VITE_MODE","remote");
    const {local,newPage,fetcher}=await browserFixture();
    vi.stubGlobal("document",{visibilityState:"visible"});
    const mod=await newPage();
    local.set("skiff.auth.session",JSON.stringify({token:"test",refreshToken:"test-refresh",email:"a@test",expiresAt:Date.now()+60_000}));
    fetcher.mockResolvedValueOnce(new Response(null,{status:401}));
    await mod.renewBrowserSession();
    expect(mod.getAuth()).toBeNull();expect(mod.wasSignedOut()).toBe(false);
    expect(await mod.auth.trySilentLogin()).toBe(true);
  });

  it("uses a single prompt=none PKCE authorization and exchanges the callback on a fresh page", async () => {
    const { session, page, replaceState, fetcher, newPage, pending, callback, origin } = await browserFixture();
    const initial = await newPage();
    expect(await initial.auth.trySilentLogin()).toBe(true);
    const url = new URL(page.assign.mock.calls[0][0]);
    const context = pending();
    expect(url.origin + url.pathname).toBe(origin + "/oauth2/authorize");
    expect(Object.fromEntries(url.searchParams)).toMatchObject({
      client_id:"skiff-client", response_type:"code", redirect_uri:origin+"/skiff/callback",
      scope:"openid profile skiff.access", resource:origin+"/api/skiff", prompt:"none",
      code_challenge_method:"S256", state:context.state, nonce:context.nonce,
    });
    expect(context.silent).toBe(true);
    expect(url.searchParams.get("code_challenge")).toBe(Buffer.from(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(context.verifier))).toString("base64url"));
    expect(session.has("skiff.auth.sso-attempt")).toBe(true);
    expect(await initial.auth.trySilentLogin()).toBe(false);
    expect(page.assign).toHaveBeenCalledOnce();
    expect(fetcher).not.toHaveBeenCalled();
    callback("code=authorization&state=" + context.state);
    const returned = await newPage();
    expect(await returned.auth.trySilentLogin()).toBe(false);
    await returned.auth.completeLogin();
    expect(fetcher).toHaveBeenCalledOnce();
    expect(fetcher).toHaveBeenCalledWith("/oauth2/token", expect.objectContaining({method:"POST", credentials:"include"}));
    expect(Object.fromEntries(fetcher.mock.calls[0][1].body as URLSearchParams)).toMatchObject({
      grant_type:"authorization_code", code:"authorization", code_verifier:context.verifier,
      redirect_uri:origin+"/skiff/callback", resource:origin+"/api/skiff", client_id:"skiff-client",
    });
    expect(returned.getAuth()).toMatchObject({token:"sso-access", refreshToken:"sso-refresh"});
    expect(session.has("skiff.auth.pending")).toBe(false);
    expect(session.has("skiff.auth.sso-attempt")).toBe(false);
    expect(replaceState).toHaveBeenCalledWith({}, "", "/skiff/");
    expect(await returned.auth.trySilentLogin()).toBe(false);
    returned.startAuthRefresh()();
  });

  it.each(["login_required", "interaction_required", "consent_required"])("quietly settles %s and allows an immediate new probe after refresh", async error => {
    const { session, page, fetcher, newPage, pending, callback, origin } = await browserFixture();
    expect(await (await newPage()).auth.trySilentLogin()).toBe(true);
    const params = "error=" + error + "&state=" + pending().state;
    callback(params);
    const returned = await newPage();
    await expect(returned.auth.completeLogin()).resolves.toBeUndefined();
    expect(page.href).toBe(origin + "/skiff/");
    expect(returned.getAuth()).toBeNull();
    expect(session.has("skiff.auth.pending")).toBe(false);
    expect(session.has("skiff.auth.sso-attempt")).toBe(false);
    expect(await returned.auth.trySilentLogin()).toBe(false);
    // Back navigation to a callback whose pending context was consumed.
    callback(params);
    const revisited = await newPage();
    await expect(revisited.auth.completeLogin()).resolves.toBeUndefined();
    expect(page.href).toBe(origin + "/skiff/");
    expect(await revisited.auth.trySilentLogin()).toBe(false);
    expect(page.assign).toHaveBeenCalledOnce();
    expect(fetcher).not.toHaveBeenCalled();
    expect(await (await newPage()).auth.trySilentLogin()).toBe(true);
    expect(page.assign).toHaveBeenCalledTimes(2);
  });

  it.each(["access_denied", "wrong_state", "missing_code"])("settles real callback failures without hiding the error (%s)", async error => {
    const { session, page, fetcher, newPage, pending, callback, origin } = await browserFixture();
    expect(await (await newPage()).auth.trySilentLogin()).toBe(true);
    if (error === "missing_code") page.href = origin + "/skiff/callback";
    else callback(error === "wrong_state" ? "error=login_required&state=wrong" : "error=access_denied&state=" + pending().state);
    const returned = await newPage();
    await expect(returned.auth.completeLogin()).rejects.toMatchObject({
      code: error === "access_denied" ? error : "login_context_expired", path: "/oauth2/callback",
    });
    expect(page.href).toBe(origin + "/skiff/");
    expect(session.has("skiff.auth.pending")).toBe(false);
    expect(session.has("skiff.auth.sso-attempt")).toBe(false);
    expect(await returned.auth.trySilentLogin()).toBe(false);
    expect(page.assign).toHaveBeenCalledOnce();
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("blocks an unfinished redirect on the next page, even when the window expires while staying there", async () => {
    const { session, page, newPage } = await browserFixture();
    expect(await (await newPage()).auth.trySilentLogin()).toBe(true);
    const bounced = await newPage();
    expect(await bounced.auth.trySilentLogin()).toBe(false);
    session.set("skiff.auth.sso-attempt", String(Date.now() - 11_000));
    expect(await bounced.auth.trySilentLogin()).toBe(false);
    expect(page.assign).toHaveBeenCalledOnce();
    expect(await (await newPage()).auth.trySilentLogin()).toBe(true);
    expect(page.assign).toHaveBeenCalledTimes(2);
  });

  it("skips a valid or refreshable local session, but not an expired session", async () => {
    const { local, page, newPage } = await browserFixture();
    const { auth, clearAuth, wasSignedOut } = await newPage();
    local.set("skiff.auth.session", JSON.stringify({token:"old", email:"test", expiresAt:Date.now()+60_000}));
    expect(await auth.trySilentLogin()).toBe(false);
    local.set("skiff.auth.session", JSON.stringify({token:"old", email:"test", expiresAt:0, refreshToken:"refresh"}));
    expect(await auth.trySilentLogin()).toBe(false);
    clearAuth();
    expect(wasSignedOut()).toBe(false);
    local.set("skiff.auth.session", JSON.stringify({token:"old", email:"test", expiresAt:0}));
    expect(await auth.trySilentLogin()).toBe(true);
    expect(page.assign).toHaveBeenCalledOnce();
  });

  it("clears the gateway cookie on sign-out, suppresses the current page and ignores old markers after reload", async () => {
    const { session, local, page, fetcher, newPage, pending, callback } = await browserFixture();
    const initial = await newPage();
    local.set("skiff.auth.session", JSON.stringify({token:"old", email:"test", expiresAt:Date.now()+900_000}));
    local.set("skiff.auth.signed-out","1");
    session.set("skiff.auth.signed-out","1");
    session.set("skiff.auth.sso-attempt",String(Date.now()));
    expect(initial.wasSignedOut()).toBe(false);
    await initial.signOut();
    expect(fetcher).toHaveBeenCalledWith("/api/logout", expect.objectContaining({
      method:"POST", credentials:"include", headers:{Authorization:"Bearer old"},
    }));
    expect(initial.getAuth()).toBeNull();
    expect(initial.wasSignedOut()).toBe(true);
    expect(session.has("skiff.auth.signed-out")).toBe(false);
    expect(local.has("skiff.auth.signed-out")).toBe(false);
    expect(session.has("skiff.auth.sso-attempt")).toBe(false);
    expect(await initial.auth.trySilentLogin()).toBe(false);
    expect(page.assign).not.toHaveBeenCalled();
    // Old deployed clients may have left either of these markers behind.
    local.set("skiff.auth.signed-out","1");
    session.set("skiff.auth.signed-out","1");
    const refreshed = await newPage();
    expect(refreshed.wasSignedOut()).toBe(false);
    expect(await refreshed.auth.trySilentLogin()).toBe(true);
    callback("code=authorization&state=" + pending().state);
    const returned = await newPage();
    await returned.auth.completeLogin();
    expect(returned.getAuth()?.token).toBe("sso-access");
    expect(returned.wasSignedOut()).toBe(false);
    expect(session.has("skiff.auth.signed-out")).toBe(false);
    expect(local.has("skiff.auth.signed-out")).toBe(false);
    returned.startAuthRefresh()();
  });

  it("suppresses SSO after a cross-tab logout or account deletion on the current page", async () => {
    const { session, local, page, events, newPage } = await browserFixture();
    const { auth, wasSignedOut, startAuthRefresh, clearDeletedAccount } = await newPage();
    const token = JSON.stringify({token:"old", email:"test", expiresAt:Date.now()+900_000});
    const notify = (oldValue: string|null, newValue: string|null) => {
      events.dispatchEvent(Object.assign(new Event("storage"), {key:"skiff.auth.session", oldValue, newValue}));
    };
    const stop = startAuthRefresh();
    try {
      notify(token,null);
      expect(wasSignedOut()).toBe(true);
      expect(await auth.trySilentLogin()).toBe(false);
      local.set("skiff.auth.session",token);
      notify(null,token);
      expect(wasSignedOut()).toBe(false);
      local.set("skiff.auth.signed-out","1");
      session.set("skiff.auth.signed-out","1");
      await clearDeletedAccount();
      expect(wasSignedOut()).toBe(true);
      expect(local.has("skiff.auth.signed-out")).toBe(false);
      expect(session.has("skiff.auth.signed-out")).toBe(false);
      expect(await auth.trySilentLogin()).toBe(false);
      expect(page.assign).not.toHaveBeenCalled();
    } finally { stop(); }
  });

  it("still requests gateway logout after the local token has expired", async () => {
    const { local, page, fetcher, newPage } = await browserFixture();
    const { auth, signOut, wasSignedOut } = await newPage();
    local.set("skiff.auth.session", JSON.stringify({token:"expired", email:"test", expiresAt:0}));
    await signOut();
    expect(fetcher).toHaveBeenCalledWith("/api/logout", {method:"POST", credentials:"include"});
    expect(wasSignedOut()).toBe(true);
    expect(await auth.trySilentLogin()).toBe(false);
    expect(page.assign).not.toHaveBeenCalled();
  });

  it.each([
    ["desktop", "https://skiff.example.test", true],
    ["legacy", "http://127.0.0.1:28130", false],
  ] as const)("never probes in %s mode", async (_mode, origin, isDesktop) => {
    const { page, session, fetcher, newPage } = await browserFixture(origin, isDesktop);
    expect(await (await newPage()).auth.trySilentLogin()).toBe(false);
    expect(page.assign).not.toHaveBeenCalled();
    expect(fetcher).not.toHaveBeenCalled();
    expect(session.size).toBe(0);
  });
});

it("sends the current app language on the first Core request, independently of browser defaults", async () => {
  const {mem}=await fixture();
  mem.set("skiff.auth.session", JSON.stringify({token:"test",email:"test",expiresAt:Date.now()+900_000}));
  vi.stubGlobal("navigator", {language:"zh-TW"});
  const {authorizedFetch}=await import("./auth");
  for (const [preference, expected] of [["en","en-US"], ["system","zh-TW"], ["zh","zh-CN"]]) {
    vi.stubGlobal("localStorage", {getItem:(key:string)=>key==="skiff.language"?preference:null});
    const fetcher=vi.fn(async (_url:string, _init:RequestInit)=>Response.json({}));
    vi.stubGlobal("fetch", fetcher);
    await authorizedFetch("/api/me");
    expect(new Headers(fetcher.mock.calls[0][1].headers).get("Accept-Language")).toBe(expected);
    expect(new Headers(fetcher.mock.calls[0][1].headers).get("X-Skiff-Client")).toBe("web");
  }
});

describe("rolling access token",()=>{
 it("refreshes ahead of expiry once and never navigates",async()=>{
  const {mem,origin,getAuth}=await fixture();const {refreshAccessToken,authorizedFetch,startAuthRefresh}=await import("./auth");
  const navigate=vi.fn();const reload=vi.fn();vi.stubGlobal("location",{origin,href:origin+"/skiff/",assign:navigate,reload});
  mem.set("skiff.auth.session",JSON.stringify({token:"old",refreshToken:"refresh-0",email:"test",expiresAt:Date.now()+100_000}));
  const fetcher=vi.fn(async(path:string,init:RequestInit)=>{if(path.endsWith("/oauth2/token")){expect((init.body as URLSearchParams).get("refresh_token")).toBe("refresh-0");return Response.json({access_token:"rotated",refresh_token:"refresh-1",expires_in:900});}expect((init.headers as Record<string,string>).Authorization).toBe("Bearer rotated");return Response.json({ok:true});});vi.stubGlobal("fetch",fetcher);
  const results=await Promise.all([refreshAccessToken(),refreshAccessToken(),authorizedFetch("/api/me")]);expect(results[0]).toEqual(results[1]);expect(getAuth()?.refreshToken).toBe("refresh-1");expect(fetcher.mock.calls.filter(([p])=>p.endsWith("/oauth2/token"))).toHaveLength(1);expect(navigate).not.toHaveBeenCalled();expect(reload).not.toHaveBeenCalled();startAuthRefresh()();
 });
 it("401 retries with the same single flight; transient refresh keeps session",async()=>{
  const {mem,origin,getAuth}=await fixture();const {authorizedFetch,startAuthRefresh}=await import("./auth");
  mem.set("skiff.auth.session",JSON.stringify({token:"old",refreshToken:"refresh-0",email:"test",expiresAt:Date.now()+900_000}));
  const navigate=vi.fn();vi.stubGlobal("location",{origin,href:origin+"/skiff/",assign:navigate,reload:navigate});
  let refresh=0;const fetcher=vi.fn(async(path:string,init:RequestInit)=>{if(path.endsWith("/oauth2/token")){refresh++;return Response.json({access_token:"new",refresh_token:"refresh-1",expires_in:900});}return new Response(null,{status:(init.headers as Record<string,string>).Authorization==="Bearer old"?401:200});});vi.stubGlobal("fetch",fetcher);
  expect((await Promise.all([authorizedFetch("/api/me"),authorizedFetch("/api/v1/workspace")])).map(x=>x.status)).toEqual([200,200]);expect(refresh).toBe(1);expect(getAuth()?.token).toBe("new");expect(navigate).not.toHaveBeenCalled();startAuthRefresh()();
 });
});

it("renews two minutes before expiry from the background timer",async()=>{
 const {mem,origin,getAuth}=await fixture();const {startAuthRefresh}=await import("./auth");vi.useFakeTimers();const navigate=vi.fn();vi.stubGlobal("location",{origin,href:origin+"/skiff/",assign:navigate,reload:navigate});
 mem.set("skiff.auth.session",JSON.stringify({token:"old",refreshToken:"r0",email:"test",expiresAt:Date.now()+121000}));
 const fetcher=vi.fn(async()=>Response.json({access_token:"new",refresh_token:"r1",expires_in:900}));vi.stubGlobal("fetch",fetcher);const stop=startAuthRefresh();try{await vi.advanceTimersByTimeAsync(999);expect(fetcher).not.toHaveBeenCalled();await vi.advanceTimersByTimeAsync(1);expect(fetcher).toHaveBeenCalledTimes(1);expect(getAuth()?.token).toBe("new");expect(navigate).not.toHaveBeenCalled();}finally{stop();vi.useRealTimers();}
});

it("distinguishes cross-tab sign-in and identity changes from token renewal",async()=>{
  const {mem}=await fixture();const {startAuthRefresh}=await import("./auth");
  const window=new EventTarget();vi.stubGlobal("window",window);
  const restored=vi.fn(),cleared=vi.fn();window.addEventListener("skiff:auth-restored",restored);window.addEventListener("skiff:auth-cleared",cleared);
  const save=(next:object|null)=>{const oldValue=mem.get("skiff.auth.session")||null,newValue=next?JSON.stringify(next):null;if(newValue)mem.set("skiff.auth.session",newValue);else mem.delete("skiff.auth.session");const e=new Event("storage");Object.assign(e,{key:"skiff.auth.session",oldValue,newValue});window.dispatchEvent(e);};
  const stop=startAuthRefresh();try{
    const first={token:"first",email:"a@test",expiresAt:Date.now()+900_000,loginId:"login-a"};
    save(first);expect(restored).toHaveBeenCalledTimes(1);
    save({...first,token:"renewed"});expect(restored).toHaveBeenCalledTimes(1);
    save({...first,token:"second",email:"b@test",loginId:"login-b"});expect(restored).toHaveBeenCalledTimes(2);
    save(null);expect(cleared).toHaveBeenCalledOnce();
  }finally{stop();}
});


describe("direct email login on public gateway", () => {
  it("uses the mobile-compatible JSON challenge and saves the rolling session without navigating", async () => {
    const { auth, origin, getAuth } = await fixture();
    const navigate = vi.fn();
    vi.stubGlobal("location", { href: origin+"/skiff/", origin, assign: navigate });
    let state = "", challenge = "";
    const fetcher = vi.fn(async (path: string, init: RequestInit) => {
      expect((init.headers as Record<string,string>).Accept).toBe("application/json");
      if (path.startsWith("/oauth2/authorize?")) {
        const params = new URL(path, origin).searchParams;
        expect(params.get("redirect_uri")).toBe(origin+"/skiff/callback");
        expect(params.get("client_id")).toBe("skiff-client");
        expect(params.get("resource")).toBe(origin+"/api/skiff");
        expect(params.get("prompt")).toBe("login");
        state = params.get("state")!; challenge = params.get("code_challenge")!;
        return Response.json({login_challenge:"challenge"});
      }
      if (path === "/login/codes") {
        expect(JSON.parse(init.body as string)).toEqual({identifier:"test@example.test", login_challenge:"challenge"});
        return Response.json({status:"accepted"});
      }
      if (path === "/login") {
        expect(JSON.parse(init.body as string)).toEqual({identifier:"test@example.test", login_challenge:"challenge", verification_code:"123456"});
        return Response.json({redirect_uri:origin+"/skiff/callback", response_parameters:{state,code:"authorization"}});
      }
      const form=init.body as URLSearchParams;
      expect(form.get("code")).toBe("authorization");
      expect(form.get("resource")).toBe(origin+"/api/skiff");
      expect(form.get("redirect_uri")).toBe(origin+"/skiff/callback");
      expect(Buffer.from(await crypto.subtle.digest("SHA-256",new TextEncoder().encode(form.get("code_verifier")!))).toString("base64url")).toBe(challenge);
      return Response.json({access_token:"access",refresh_token:"refresh",expires_in:900});
    });
    vi.stubGlobal("fetch",fetcher);
    await auth.requestCode(" Test@Example.test ");
    await expect(auth.verifyCode("second@example.test", "123456")).rejects.toMatchObject({code:"login_context_expired",path:"/login",status:400});
    expect(fetcher).toHaveBeenCalledTimes(2);
    await auth.verifyCode("test@example.test", "123456");
    expect(getAuth()).toMatchObject({token:"access",refreshToken:"refresh",email:"test@example.test",gateway:origin,clientId:"skiff-client"});
    await expect(auth.verifyCode("test@example.test","123456")).rejects.toMatchObject({code:"login_context_expired",path:"/login",status:400});
    expect(navigate).not.toHaveBeenCalled();
    const { startAuthRefresh } = await import("./auth"); startAuthRefresh()();
  });
  it("rejects a verification callback with wrong state before exchanging tokens", async () => {
    const { auth, origin, getAuth } = await fixture();
    const fetcher=vi.fn(async (path:string) => {
      if(path.startsWith("/oauth2/authorize?"))return Response.json({login_challenge:"challenge"});
      if(path==="/login/codes")return Response.json({});
      return Response.json({redirect_uri:origin+"/skiff/callback",response_parameters:{state:"wrong",code:"authorization"}});
    });
    vi.stubGlobal("fetch",fetcher);
    await auth.requestCode("test@example.test");
    await expect(auth.verifyCode("test@example.test","123456")).rejects.toMatchObject({code:"login_context_expired",path:"/login"});
    expect(fetcher).toHaveBeenCalledTimes(3); expect(getAuth()).toBeNull();
  });
});


describe("structured login errors", () => {
  it.each([
    [400, {error:"identifier must be a valid email address or phone number"}, "identifier must be a valid email address or phone number", "identifier must be a valid email address or phone number", 0],
    [403, {code:"registration_disabled", error:"access_denied", error_description:"user not found or disabled"}, "registration_disabled", "user not found or disabled", 0],
    [429, {error:"too soon"}, "too soon", "too soon", 90],
    [503, {error:"server_error", error_description:"temporarily unavailable"}, "server_error", "temporarily unavailable", 0],
  ] as const)("preserves the code, detail, status, retry delay and sending endpoint (%s)", async (status, body, code, detail, retryAfter) => {
    const {auth} = await fixture();
    vi.stubGlobal("fetch", vi.fn(async (path:string) => path.startsWith("/oauth2/authorize?")
      ? Response.json({login_challenge:"challenge"})
      : Response.json(body, {status, headers: retryAfter ? {"Retry-After":String(retryAfter)} : {}})));
    await expect(auth.requestCode("test@example.test")).rejects.toMatchObject({name:"AuthRequestError",status,retryAfter,code,detail,path:"/login/codes"});
  });
  it("retains OAuth error and description from verification independently", async () => {
    const {auth} = await fixture();
    vi.stubGlobal("fetch", vi.fn(async (path:string) => path.startsWith("/oauth2/authorize?")
      ? Response.json({login_challenge:"challenge"})
      : path === "/login/codes" ? Response.json({status:"accepted"})
      : Response.json({error:"invalid_grant",error_description:"invalid verification code"}, {status:400})));
    await auth.requestCode("test@example.test");
    await expect(auth.verifyCode("test@example.test", "123456")).rejects.toMatchObject({status:400,code:"invalid_grant",detail:"invalid verification code",path:"/login"});
  });
  it("keeps endpoint context for network failures and missing challenges", async () => {
    const {auth} = await fixture();
    vi.stubGlobal("fetch", vi.fn(async () => {throw new TypeError("Failed to fetch");}));
    await expect(auth.requestCode("test@example.test")).rejects.toMatchObject({status:0,code:"network_error",path:"/oauth2/authorize"});
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({})));
    await expect(auth.requestCode("test@example.test")).rejects.toMatchObject({code:"login_context_expired",path:"/oauth2/authorize"});
  });
});

describe("isolated account token renewal",()=>{
  it("serializes account and business rotation with the same cross-tab lock and retains the business token",async()=>{
    const {mem,getAuth,origin}=await fixture();
    const {accountAuthToken,refreshAccessToken,accountFetch,startAuthRefresh}=await import("./auth");
    mem.set("skiff.auth.session",JSON.stringify({token:"business-0",refreshToken:"r0",email:"test",loginId:"test",expiresAt:Date.now()+10_000}));
    let active=0;
    const locks={request:vi.fn(async (_key:string,work:()=>Promise<unknown>)=>{expect(++active).toBe(1);try{return await work();}finally{active--;}})};
    vi.stubGlobal("navigator",{locks});
    const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
      if(path.endsWith("/oauth2/token")){
        const body=init.body as URLSearchParams;
        if(path.includes("identity-api")){
          expect(body.get("refresh_token")).toBe("r0");
          expect(body.get("resource")).toBe(origin+"/api/me");
          expect(body.get("scope")).toBe("account:read account:write");
          expect(init.credentials).toBe("omit");
          return Response.json({access_token:"account-only",refresh_token:"r1",expires_in:900});
        }
        expect(body.get("refresh_token")).toBe("r1");return Response.json({access_token:"business-1",refresh_token:"r2",expires_in:900});
      }
      expect(path).toBe("/identity-api/api/me");
      expect(init.credentials).toBe("omit");
      expect((init.headers as Record<string,string>).Authorization).toBe("Bearer account-only");
      return Response.json({});
    });
    vi.stubGlobal("fetch",fetcher);
    const account=await accountAuthToken();
    expect(account?.token).toBe("account-only");
    expect(getAuth()).toMatchObject({token:"business-0",refreshToken:"r1"});
    expect(mem.get("skiff.auth.session")).not.toContain("account-only");
    await Promise.all([refreshAccessToken(),accountFetch("/api/me")]);
    expect(getAuth()).toMatchObject({token:"business-1",refreshToken:"r2"});
    expect(new Set(locks.request.mock.calls.map(c=>c[0])).size).toBe(1);
    startAuthRefresh()();
  });
  it.each([403,400])("preserves business login when account access is denied (%s)",async status=>{
    const {mem,getAuth}=await fixture();const {accountAuthToken}=await import("./auth");
    mem.set("skiff.auth.session",JSON.stringify({token:"business",refreshToken:"r0",email:"test",expiresAt:Date.now()+900000}));
    vi.stubGlobal("fetch",vi.fn(async()=>Response.json({error:"invalid_scope"},{status})));
    await expect(accountAuthToken()).rejects.toMatchObject({status});
    expect(getAuth()?.token).toBe("business");
  });
  it("clears all local session credentials only on confirmed invalid grant",async()=>{
    const {mem,getAuth}=await fixture();const {accountAuthToken}=await import("./auth");
    mem.set("skiff.auth.session",JSON.stringify({token:"business",refreshToken:"r0",email:"test",expiresAt:Date.now()+900000}));
    vi.stubGlobal("fetch",vi.fn(async()=>Response.json({error:"invalid_grant"},{status:400})));
    expect(await accountAuthToken()).toBeNull();expect(getAuth()).toBeNull();
  });
});

it("uses the desktop account IPC and the renderer's same-origin Identity proxy",async()=>{
  const events=new EventTarget() as EventTarget & {skiffDesktop:unknown};
  const accountAuthToken=vi.fn(async()=>({token:"account-only",expiresAt:Date.now()+900000}));
  events.skiffDesktop={serverSettings:async()=>({baseUrl:"https://gateway.example.test",clientId:"desktop"}),authSession:async()=>({token:"business",email:"test",expiresAt:Date.now()+900000,loginId:"desktop-login"}),accountAuthToken};
  vi.stubGlobal("window",events);
  const {initializeDesktopAuth,accountFetch,getAuth}=await import("./auth");
  await initializeDesktopAuth();
  const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
    expect(path).toBe("/identity-api/api/me");
    expect(init.credentials).toBe("omit");
    expect((init.headers as Record<string,string>).Authorization).toBe("Bearer account-only");
    return Response.json({name:"Test"});
  });
  vi.stubGlobal("fetch",fetcher);
  expect((await accountFetch("/api/me")).ok).toBe(true);
  expect(accountAuthToken).toHaveBeenCalledOnce();
  expect(fetcher).toHaveBeenCalledOnce();
  expect(getAuth()?.token).toBe("business");
});

it("identifies the desktop renderer on Core requests",async()=>{
  vi.stubGlobal("window", Object.assign(new EventTarget(),{skiffDesktop:{
    serverSettings:async()=>({baseUrl:"https://gateway.example.test",clientId:"desktop"}),
    authSession:async()=>({token:"business",email:"test",expiresAt:Date.now()+900000}),
  }}));
  const {initializeDesktopAuth,authorizedFetch}=await import("./auth");
  await initializeDesktopAuth();
  const fetcher=vi.fn(async(_path:string,_init:RequestInit)=>Response.json({}));
  vi.stubGlobal("fetch",fetcher);
  await authorizedFetch("/api/me",{headers:{"x-skiff-client":"web"}});
  expect(new Headers(fetcher.mock.calls[0][1].headers).get("X-Skiff-Client")).toBe("desktop");
});

describe("desktop authentication recovery",()=>{
  it("uses the state channel without waiting for a legacy restore, and emits transitions once",async()=>{
    const session={token:"test-token",email:"test@example.test",expiresAt:Date.now()+900000,loginId:"test-login"};
    const restoring={status:"restoring",session:null,email:session.email} as const;
    const authenticated={status:"authenticated",session,email:session.email} as const;
    let updateState:(value:import("../desktop").DesktopAuthState)=>void=()=>{};
    let updateSession:(value:typeof session|null)=>void=()=>{};
    const events=Object.assign(new EventTarget(),{skiffDesktop:{
      serverSettings:async()=>({baseUrl:"https://gateway.example.test",clientId:"desktop"}),
      authSession:vi.fn(()=>new Promise(()=>{})),authState:async()=>restoring,
      onAuthState:(listener:typeof updateState)=>{updateState=listener;return()=>{};},
      onAuthSession:(listener:typeof updateSession)=>{updateSession=listener;return()=>{};},
      retryAuthRestore:vi.fn(async()=>authenticated),
    }});
    vi.stubGlobal("window",events);
    const changed=vi.fn(),restored=vi.fn(),cleared=vi.fn();
    events.addEventListener("skiff:auth-state-changed",changed);
    events.addEventListener("skiff:auth-restored",restored);
    events.addEventListener("skiff:auth-cleared",cleared);
    const {getAuth,initializeDesktopAuth,isDesktopAuthRestoring,retryDesktopAuthRestore,getDesktopAuthState}=await import("./auth");
    await initializeDesktopAuth();
    expect(events.skiffDesktop.authSession).toHaveBeenCalledOnce();
    expect(isDesktopAuthRestoring()).toBe(true);
    updateSession(null);
    expect(getDesktopAuthState()).toEqual(restoring);
    await retryDesktopAuthRestore();
    expect(getAuth()).toEqual(session);
    updateState(authenticated);
    updateSession(session);
    expect(restored).toHaveBeenCalledOnce();
    updateState(restoring);
    updateState({status:"signed_out",session:null});
    expect(getAuth()).toBeNull();
    expect(getDesktopAuthState()).toEqual({status:"signed_out",session:null});
    expect(cleared).toHaveBeenCalledTimes(2);
    expect(changed).toHaveBeenCalledTimes(4);
  });
  it("still accepts session-only desktop bridges",async()=>{
    const session={token:"test-token",email:"test@example.test",expiresAt:Date.now()+900000};
    let publish:(value:typeof session|null)=>void=()=>{};
    const events=Object.assign(new EventTarget(),{skiffDesktop:{
      serverSettings:async()=>({baseUrl:"https://gateway.example.test",clientId:"desktop"}),
      authSession:async()=>session,
      onAuthSession:(listener:typeof publish)=>{publish=listener;return()=>{};},
    }});
    vi.stubGlobal("window",events);
    const {getAuth,initializeDesktopAuth,getDesktopAuthState}=await import("./auth");
    await initializeDesktopAuth();
    expect(getAuth()).toEqual(session);
    expect(getDesktopAuthState().status).toBe("authenticated");
    publish(null);
    expect(getDesktopAuthState()).toEqual({status:"signed_out",session:null});
  });
});

it("reads the latest refresh credential after a queued business exchange",async()=>{
 const {mem,getAuth}=await fixture();
 const {refreshAccessToken,accountAuthToken,startAuthRefresh}=await import("./auth");
 mem.set("skiff.auth.session",JSON.stringify({token:"business-0",refreshToken:"r0",email:"test",expiresAt:Date.now()+1000}));
 let release!:()=>void;
 const pending=new Promise<void>(resolve=>{release=resolve;});
 let started!:()=>void;
 const requestStarted=new Promise<void>(resolve=>{started=resolve;});
 const fetcher=vi.fn(async(path:string,init:RequestInit)=>{
   if(path.includes("identity-api")){
     expect((init.body as URLSearchParams).get("refresh_token")).toBe("r1");
     return Response.json({access_token:"account",refresh_token:"r2",expires_in:900});
   }
   expect((init.body as URLSearchParams).get("refresh_token")).toBe("r0");
   started();await pending;return Response.json({access_token:"business-1",refresh_token:"r1",expires_in:900});
 });
 vi.stubGlobal("fetch",fetcher);
 const business=refreshAccessToken();await requestStarted;
 const account=accountAuthToken();await Promise.resolve();
 expect(fetcher).toHaveBeenCalledOnce();
 release();await Promise.all([business,account]);
 expect(getAuth()).toMatchObject({token:"business-1",refreshToken:"r2"});
 expect(fetcher).toHaveBeenCalledTimes(2);
 startAuthRefresh()();
});

describe("invitation sign-in", () => {
  it("keeps the verified identity and original PKCE across retries, never persists the ticket", async () => {
    const {auth, origin, mem, getAuth} = await fixture("/");
    let state = "", challenge = "", attempts = 0;
    const fetcher = vi.fn(async (path: string, init: RequestInit) => {
      if (path.startsWith("/oauth2/authorize?")) {
        const params = new URL(path, origin).searchParams;
        expect(params.get("identity_provider")).toBe("self");
        state = params.get("state")!;
        challenge = params.get("code_challenge")!;
        return Response.json({login_challenge:"challenge"});
      }
      if (path === "/login/codes") return Response.json({});
      if (path === "/login") return Response.json({status:"invite_required",pending_invite_ticket:"ticket-in-memory",expires_in:600}, {status:202});
      if (path === "/login/activate") {
        expect(init.credentials).toBe("include");
        expect(init.redirect).toBe("error");
        expect(JSON.parse(String(init.body))).toEqual({pending_invite_ticket:"ticket-in-memory",invite_code:"ABC23456"});
        attempts++;
        if (attempts === 1) return Response.json({error:"invalid_invite_code"}, {status:400});
        if (attempts === 2) return Response.json({error:"rate_limit"}, {status:429, headers:{"Retry-After":"9"}});
        return Response.json({redirect_uri:origin+"/callback",response_parameters:{state,code:"grant"}});
      }
      expect(path).toBe("/oauth2/token");
      const form = init.body as URLSearchParams;
      expect(form.get("code")).toBe("grant");
      expect(Buffer.from(await crypto.subtle.digest("SHA-256",new TextEncoder().encode(form.get("code_verifier")!))).toString("base64url")).toBe(challenge);
      return Response.json({access_token:"access"});
    });
    vi.stubGlobal("fetch", fetcher);
    await auth.requestCode("test@example.test");
    const invite = await auth.verifyCode("test@example.test","123456");
    if (!invite) throw new Error("Expected pending invitation");
    expect(getAuth()).toBeNull();
    expect([...mem.values()].join("")).not.toContain("ticket-in-memory");
    await expect(invite.activate("  aBc 23456 ")).rejects.toMatchObject({code:"invalid_invite_code"});
    await expect(invite.activate("abc23456")).rejects.toMatchObject({status:429,retryAfter:9});
    await invite.activate("abc23456");
    expect(getAuth()?.email).toBe("test@example.test");
    expect(fetcher.mock.calls.map(([path])=>path.split("?")[0])).toEqual([
      "/oauth2/authorize","/login/codes","/login","/login/activate","/login/activate","/login/activate","/oauth2/token",
    ]);
  });

  it.each([
    [202,{status:"invite_required",pending_invite_ticket:"",expires_in:600}],
    [202,{status:"invite_required",pending_invite_ticket:"x",expires_in:-1}],
    [202,{redirect_uri:"/callback",response_parameters:{code:"never"}}],
    [200,{status:"invite_required",pending_invite_ticket:"unexpected",expires_in:600}],
  ])("rejects malformed or misplaced invitation response %s",async (status,body)=>{
    const {auth}=await fixture("/");
    vi.stubGlobal("fetch",vi.fn().mockResolvedValueOnce(Response.json(body,{status})));
    await expect(auth.browserLogin("challenge").verifyCode("test@example.test","123456")).rejects.toMatchObject({code:"login_context_expired"});
  });

  it("forwards only the original authorization parameters to login options",async ()=>{
    const {auth}=await fixture("/");
    const request=vi.fn().mockResolvedValueOnce(Response.json({login_options:[]}));
    vi.stubGlobal("fetch",request);
    const query=new URLSearchParams({client_id:"client",state:"original",restart_url:"private",login_challenge:"private",extra:"private"});
    await auth.browserLogin("challenge",query).loginOptions!();
    expect(request.mock.calls[0][0]).toBe("/oauth2/login-options?client_id=client&state=original");
  });

  it("resumes a browser callback from the fragment without passing the ticket to the app",async ()=>{
    const {auth,origin,mem,pending,getAuth}=await fixture("/");
    const replace=vi.fn();
    vi.stubGlobal("location",{origin, replace});
    vi.stubGlobal("fetch",vi.fn().mockResolvedValueOnce(Response.json({
      redirect_uri:origin+"/callback",response_parameters:{code:"grant",state:pending.state},
    })).mockResolvedValueOnce(Response.json({access_token:"resumed"})));
    await auth.invite("in-memory-ticket").activate("invite");
    expect(replace).toHaveBeenCalledWith(origin+"/callback?code=grant&state="+pending.state);
    expect([...mem.values()].join("")).not.toContain("in-memory-ticket");
    vi.stubGlobal("location",{origin,href:replace.mock.calls[0][0]});
    await auth.completeLogin();
    expect(getAuth()?.token).toBe("resumed");
  });

  it("keeps browser grant redirects on the registered callbacks", async () => {
    const {auth, origin} = await fixture("/");
    const replace = vi.fn();
    vi.stubGlobal("location",{origin, replace});
    const request = vi.fn().mockResolvedValueOnce(Response.json({status:"invite_required",pending_invite_ticket:"one",expires_in:600},{status:202}))
      .mockResolvedValueOnce(Response.json({redirect_uri:"https://other.example/callback",response_parameters:{code:"x"}}));
    vi.stubGlobal("fetch",request);
    const invite = await auth.browserLogin("challenge").verifyCode("test@example.test","123456");
    if (!invite) throw new Error("Expected pending invitation");
    await expect(invite.activate("ABC23456")).rejects.toMatchObject({code:"login_context_expired"});
    expect(replace).not.toHaveBeenCalled();
  });
});

describe("mobile and desktop sign-in return",()=>{
  it.each(["ios","android","desktop"])("only hands the final %s grant to PaiCo",async platform=>{
    const {nativeSignInLink}=await import("./loginInvite");
    const state="paico-"+platform+"."+"k".repeat(32);
    const url=new URL("https://example.test/skiff/callback?code=grant&state="+state+"&invite=hidden#pending_invite_ticket=hidden");
    expect(nativeSignInLink(url)).toBe("skiff://callback?state="+state+"&code=grant");
    url.pathname="/callback";
    expect(nativeSignInLink(url)).toBeUndefined();
    url.pathname="/skiff/callback";
    url.searchParams.set("state","ordinary-browser-state");
    expect(nativeSignInLink(url)).toBeUndefined();
  });
});
