import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RemoteAuth } from "../api/auth";
import { AccountClient, authorizeOperations } from "./api";

const origin = "https://paico.example.com";
const redirect = origin + "/operations/";
const replace = vi.fn();
const fetcher = vi.fn();
const storage = new Map<string, string>();
beforeEach(() => {
  vi.stubGlobal("location", {origin, search: "", hash: "#push-panel", replace});
  vi.stubGlobal("history", {replaceState: vi.fn()});
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => storage.get(key), setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  });
  vi.stubGlobal("fetch", fetcher);
});
afterEach(() => {storage.clear(); vi.resetAllMocks(); vi.unstubAllGlobals();});

async function begin() {
  await authorizeOperations(vi.fn());
  const url = new URL(replace.mock.calls[0][0], origin);
  expect(url.pathname).toBe("/oauth2/authorize");
  expect(url.searchParams.get("redirect_uri")).toBe(redirect);
  expect(url.searchParams.get("prompt")).toBe("none");
  expect(url.searchParams.get("code_challenge_method")).toBe("S256");
  location.search = "?code=fixture&state=" + url.searchParams.get("state");
}

describe("Operations authorization", () => {
  it("keeps a shared-domain callback and panel under the configured base", async () => {
    vi.resetModules();
    vi.stubEnv("BASE_URL", "/teams/pai/");
    try {
      const api = await import("./api");
      await api.authorizeOperations(vi.fn());
      const url = new URL(replace.mock.calls[0][0], origin);
      expect(url.searchParams.get("redirect_uri")).toBe(origin + "/teams/pai/operations/");
      expect(url.searchParams.get("prompt")).toBe("none");
    } finally { vi.unstubAllEnvs(); vi.resetModules(); }
  });
  async function login(deny = vi.fn()) {
    await begin();
    fetcher.mockResolvedValueOnce(Response.json({access_token:"old",expires_in:900,browser_session:true}))
      .mockResolvedValueOnce(Response.json({id:"me",is_admin:true}));
    return (await authorizeOperations(vi.fn(), deny))!.client;
  }
  const rotated = () => Response.json({access_token:"new",expires_in:900,browser_session:true});
  const rejected = () => new Response(null,{status:401});
  it.each([true,false])("checks the same operator's grants before replay, revoked=%s", async revoked => {
    await begin();
    const profile = {id:"operator",is_admin:false,paico_roles:["model","sales"]};
    const deny = vi.fn();
    fetcher.mockResolvedValueOnce(rotated()).mockResolvedValueOnce(Response.json(profile))
      .mockResolvedValueOnce(rejected()).mockResolvedValueOnce(rotated())
      .mockResolvedValueOnce(Response.json({...profile,paico_roles:revoked ? ["model"] : ["sales","model"]}))
      .mockResolvedValueOnce(Response.json({ok:true}));
    const {client} = (await authorizeOperations(vi.fn(),deny))!;
    const write = client.request("/write",{method:"POST"});
    if (revoked) await expect(write).rejects.toMatchObject({status:403});
    else await expect(write).resolves.toEqual({ok:true});
    expect(deny).toHaveBeenCalledTimes(revoked ? 1 : 0);
    expect(fetcher.mock.calls.filter(([url])=>url.pathname==="/write")).toHaveLength(revoked ? 1 : 2);
  });
  it("joins parallel 401s and retries even a late rejection with the rotated cookie grant", async () => {
    const client = await login();
    let late!: (response:Response) => void;
    fetcher.mockImplementation(async (url, init) => {
      if (url === "/oauth2/token") return rotated();
      if (url.pathname === "/identity-api/api/me") return Response.json({id:"me",is_admin:true});
      if (init.headers.get("Authorization") === "Bearer new") return Response.json(url.pathname);
      return url.pathname === "/late" ? new Promise(resolve => {late=resolve;}) : rejected();
    });
    const read = client.request("/late");
    await expect(Promise.all(["/users","/codes"].map(path=>client.request(path)))).resolves.toEqual(["/users","/codes"]);
    late(rejected());
    await expect(read).resolves.toBe("/late");
    const tokens = fetcher.mock.calls.filter(([url])=>url==="/oauth2/token");
    expect(tokens).toHaveLength(2);
    expect(Object.fromEntries(tokens[1][1].body)).toEqual({grant_type:"refresh_token",client_id:"identity-account-frontend"});
    expect(storage.size).toBe(0);
  });
  it("shares a completed rotation with a second tab whose concealed 404 probe finishes late", async () => {
    const scope = new EventTarget();
    vi.stubGlobal("self", scope);
    await import("./refresh.worker");
    const ports: MessagePort[] = [];
    vi.stubGlobal("SharedWorker", class {
      port: MessagePort;
      constructor() {
        const {port1,port2} = new MessageChannel();
        this.port = port1;
        ports.push(port1,port2);
        scope.dispatchEvent(new MessageEvent("connect",{ports:[port2]}));
      }
    });
    const a = new AccountClient("first",vi.fn()), b = new AccountClient("second",vi.fn());
    let finish!: (response:Response) => void, started!: () => void;
    const probing = new Promise<void>(resolve=>{started=resolve;});
    let rotations=0;
    fetcher.mockImplementation(async (url, init) => {
      if (url === "/oauth2/token") return Response.json({access_token:"grant"+(++rotations),expires_in:900});
      const token = init.headers.get("Authorization");
      if (url.pathname === "/identity-api/api/me") {
        if (token === "Bearer second") return new Promise(resolve=>{finish=resolve; started();});
        return Response.json({id:"me",is_admin:true});
      }
      if (token.startsWith("Bearer grant")) return Response.json(url.pathname);
      return new Response(null,{status:url.pathname==="/orders"?404:401});
    });
    try {
      const orders=b.request("/orders");
      await probing;
      await expect(a.request("/skills")).resolves.toBe("/skills");
      finish(rejected());
      await expect(orders).resolves.toBe("/orders");
      expect(rotations).toBe(1);
      // A separate rejection of the new bearer is a new round.
      fetcher.mockResolvedValueOnce(rejected());
      await expect(b.request("/users")).resolves.toBe("/users");
      expect(rotations).toBe(2);
    } finally { for (const port of ports) port.close(); }
  });
  it("renews before sending after sleep and does not cancel another reader's rotation", async () => {
    const client = await login();
    const clock = vi.spyOn(Date,"now").mockReturnValue(Date.now()+901000);
    try {
      const controller = new AbortController();
      fetcher.mockResolvedValueOnce(rotated()).mockResolvedValueOnce(Response.json({id:"me",is_admin:true}))
        .mockResolvedValueOnce(Response.json({ok:true}));
      const read = client.request("/old",{signal:controller.signal});
      controller.abort();
      await Promise.all([expect(read).rejects.toMatchObject({name:"AbortError"}), expect(client.request("/new")).resolves.toEqual({ok:true})]);
      expect(fetcher.mock.calls[2][0]).toBe("/oauth2/token");
      expect(fetcher.mock.calls.at(-1)![0].pathname).toBe("/new");
    } finally { clock.mockRestore(); }
  });
  it.each(["invalid_grant","invalid_request","switched","second-401"])("stops after %s, without crossing accounts", async reason => {
    const deny = vi.fn(), client = await login(deny);
    fetcher.mockResolvedValueOnce(rejected())
      .mockResolvedValueOnce(reason.startsWith("invalid") ? Response.json({error:reason},{status:400}) : rotated())
      .mockResolvedValueOnce(Response.json({id:reason==="switched"?"other":"me",is_admin:true}))
      .mockResolvedValueOnce(rejected());
    await expect(client.request("/write",{method:"POST", body:"{}"})).rejects.toBeInstanceOf(Error);
    expect(deny).toHaveBeenCalledOnce();
    expect(fetcher.mock.calls.filter(([url])=>url==="/oauth2/token")).toHaveLength(2);
    expect(fetcher.mock.calls.filter(([url])=>url.pathname==="/write")).toHaveLength(reason==="second-401"?2:1);
  });
  it("does not log out on a transient refresh failure or rotate for a bad verification code", async () => {
    const deny = vi.fn(), client = await login(deny);
    fetcher.mockResolvedValueOnce(Response.json({error:"reauthentication_failed"},{status:401}))
      .mockResolvedValueOnce(rejected()).mockResolvedValueOnce(new Response(null,{status:503}));
    await expect(client.request("/api/reauth",{method:"POST",body:"{}"},false)).rejects.toMatchObject({status:401});
    await expect(client.request("/users")).rejects.toMatchObject({status:503});
    expect(deny).not.toHaveBeenCalled();
    expect(fetcher).toHaveBeenCalledTimes(5);
  });
  it("denies a running panel on 403 instead of starting interactive login", async () => {
    const deny = vi.fn();
    const client = new AccountClient("fixture", vi.fn(), deny);
    fetcher.mockResolvedValueOnce(Response.json({}, {status:403}));
    await expect(client.request("/admin/users")).rejects.toMatchObject({status:403});
    expect(deny).toHaveBeenCalledOnce();
    expect(replace).not.toHaveBeenCalled();
  });
  it("rejects changed or reused state before token exchange", async () => {
    await begin();
    const original = location.search;
    location.search += "changed";
    await expect(authorizeOperations(vi.fn())).rejects.toThrow();
    location.search = original;
    await expect(authorizeOperations(vi.fn())).rejects.toThrow();
    expect(fetcher).not.toHaveBeenCalled();
  });
  it.each([false, true])("checks the Identity profile before mounting panels (admin=%s)", async is_admin => {
    await begin();
    fetcher.mockResolvedValueOnce(Response.json({access_token: "fixture"})).mockResolvedValueOnce(Response.json({id:"demo",is_admin}));
    const result = authorizeOperations(vi.fn());
    if (is_admin) await expect(result).resolves.toMatchObject({profile: {is_admin}});
    else await expect(result).rejects.toMatchObject({status: 403});
    expect(fetcher.mock.calls[0][0]).toBe("/oauth2/token");
    expect(fetcher.mock.calls[1][0].pathname).toBe("/identity-api/api/me");
    expect(history.replaceState).toHaveBeenLastCalledWith(null, "", "/operations/#push-panel");
    expect(storage.size).toBe(0);
  });
  it("never forwards credentials off-origin and retries a protected write only after verification", async () => {
    const verify = vi.fn().mockResolvedValue(undefined);
    const client = new AccountClient("fixture", verify);
    await expect(client.request("//other.example.com/")).rejects.toThrow();
    expect(fetcher).not.toHaveBeenCalled();
    fetcher.mockResolvedValueOnce(Response.json({error: "reauthentication_required"}, {status: 428}))
      .mockResolvedValueOnce(Response.json({identifier:"a***@example.test"})).mockResolvedValueOnce(Response.json({disabled: true}));
    await expect(client.request("/admin/users/fixture", {method: "PATCH", body: JSON.stringify({disabled: true})})).resolves.toEqual({disabled: true});
    expect(verify).toHaveBeenCalledOnce();
    expect(verify).toHaveBeenCalledWith({identifier:"a***@example.test"});
    expect(fetcher.mock.calls.map(([url]) => url.pathname)).toEqual(["/admin/users/fixture", "/api/reauth/verification-codes", "/admin/users/fixture"]);
  });
});

describe("Identity browser challenge", () => {
  it("submits the challenge and returns to the registered client, without storing its code", async () => {
    const auth = new RemoteAuth("").browserLogin("challenge");
    fetcher.mockResolvedValueOnce(Response.json({})).mockResolvedValueOnce(Response.json({redirect_uri: redirect, response_parameters: {code: "fixture", state: "original"}}));
    await auth.requestCode("user@example.com");
    await auth.verifyCode("user@example.com", "000000");
    expect(fetcher.mock.calls.map(([path]) => path)).toEqual(["/login/codes", "/login"]);
    expect(JSON.parse(fetcher.mock.calls[1][1].body)).toMatchObject({login_challenge: "challenge", identifier: "user@example.com"});
    expect(replace).toHaveBeenCalledWith(redirect + "?code=fixture&state=original");
    expect(storage.size).toBe(0);
  });
  it.each(["https://other.example.com/skiff/callback", origin + "/unregistered"])('blocks %s', async redirect_uri => {
    fetcher.mockResolvedValueOnce(Response.json({redirect_uri, response_parameters: {code: "fixture"}}));
    await expect(new RemoteAuth("").browserLogin("challenge").verifyCode("user@example.com", "000000")).rejects.toMatchObject({code: "login_context_expired"});
    expect(replace).not.toHaveBeenCalled();
  });
});
