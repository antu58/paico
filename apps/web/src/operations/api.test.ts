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
    fetcher.mockResolvedValueOnce(Response.json({access_token: "fixture"})).mockResolvedValueOnce(Response.json({is_admin}));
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
