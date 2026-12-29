import { b64, random } from "../api/auth";
import { clientID, requestTime, rotate } from "./grant";
import { currentLanguage } from "../preferences";
import { operationsPath as path } from "../routes";

export const t = (zh: string, en: string) => currentLanguage() === "zh" ? zh : en;
export const ADMIN_SKILLS = "/api/v1/admin/recommended-skills";
const me = "/identity-api/api/me";
const pendingKey = "paico.operations.pending";

export type VerificationReceipt = {identifier?: string};
type Reauthenticate = (receipt: VerificationReceipt) => Promise<void>;

export type OperationsRole = "sales" | "model" | "release";
export interface Profile {
  paico_roles?: OperationsRole[];
  id: string; sub?: string; name: string; email?: string; phone?: string; is_admin: boolean; disabled: boolean;
}
export interface PanelProps {
  client: AccountClient;
  notify: (message: string, intent?: "warning") => void;
  onError: (error: unknown) => void;
}
export class AccountError extends Error {
  get code() { return this.payload?.code; }
  constructor(message: string, readonly status = 0, readonly payload?: Record<string, unknown>) { super(message); }
}

// Separate PKCE transaction from the workspace. Only the pending verifier lives
// in sessionStorage. An admin token is never persisted or sent to a different origin.
export async function authorizeOperations(reauthenticate: Reauthenticate, deny?: () => void) {
  const redirect = location.origin + path;
  const params = new URLSearchParams(location.search);
  if (!params.has("code") && !params.has("error")) {
    const verifier = random(64), state = random(32);
    const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier));
    const query = new URLSearchParams({client_id: clientID, redirect_uri: redirect, response_type: "code", prompt: "none",
      scope: "openid profile account:read account:write admin:read admin:write", state, nonce: random(32),
      code_challenge: b64(new Uint8Array(hash)), code_challenge_method: "S256"});
    sessionStorage.setItem(pendingKey, JSON.stringify({verifier, state, created: Date.now(), panel: location.hash}));
    location.replace("/oauth2/authorize?" + query);
    return;
  }
  const raw = sessionStorage.getItem(pendingKey);
  sessionStorage.removeItem(pendingKey);
  history.replaceState(null, "", path);
  const pending = JSON.parse(raw || "null");
  const code = params.get("code");
  if (!code || params.has("error") || !pending?.state || params.get("state") !== pending.state ||
      !pending.verifier || Date.now() - pending.created > 15 * 60_000) {
    throw new AccountError(t("登录已过期，请重新登录", "Sign in again to continue"));
  }
  if (pending.panel?.startsWith("#")) history.replaceState(null, "", path + pending.panel);
  const response = await fetch("/oauth2/token", {method: "POST", redirect: "error", cache: "no-store",
    body: new URLSearchParams({grant_type: "authorization_code", client_id: clientID, redirect_uri: redirect,
      code, code_verifier: pending.verifier})});
  const grant = response.ok && await response.json();
  if (!grant.access_token) throw new AccountError(t("无法完成登录，请重试", "Sign-in failed. Please retry."));
  const client = new AccountClient(grant.access_token, reauthenticate, deny, grant.expires_in);
  return {client, profile:await client.identify()};
}

export class AccountClient {
  private worker?: SharedWorker;

  private refreshGrant(started: number): ReturnType<typeof rotate> {
    if (typeof SharedWorker === "undefined") {
      return globalThis.navigator?.locks?.request("paico.operations.refresh", rotate) ?? rotate();
    }
    return new Promise((resolve, reject) => {
      const worker = this.worker ??= new SharedWorker(new URL("./refresh.worker.ts", import.meta.url), {type:"module"});
      const fail = () => {
        worker.port.close();
        this.worker = undefined;
        reject(new TypeError("Refresh unavailable"));
      };
      worker.onerror = worker.port.onmessageerror = fail;
      worker.port.onmessage = ({data}) => data ? resolve(data) : fail();
      worker.port.postMessage(started);
    });
  }

  private operator?: Profile;
  private flight?: Promise<void>;
  private activeAt = Date.now();
  private expiresAt: number;
  constructor(private token: string, private reauthenticate: Reauthenticate, private deny?: () => void, ttl = 900) {
    this.expiresAt = Date.now() + ttl * 1000;
  }

  private denied(status: number): never {
    if (this.token) {
      this.token = "";
      if (!this.flight) this.worker?.port.close();
      this.deny?.();
    }
    throw new AccountError("Not found", status);
  }

  private send(target: URL, init: RequestInit, token: string) {
    const headers = new Headers({Authorization: `Bearer ${token}`, Accept:"application/json"});
    if (typeof init.body === "string") headers.set("Content-Type", "application/json");
    return fetch(target, {...init, headers, redirect:"error", cache:"no-store"});
  }

  async identify(token = this.token) {
    return await this.probe(token) ?? this.denied(401);
  }

  private async probe(token: string) {
    const response = await this.send(new URL(me, location.origin), {signal:AbortSignal.timeout(10_000)}, token);
    if (response.status === 401) return;
    if (response.status === 403) this.denied(403);
    if (!response.ok) throw new AccountError("Identity unavailable", 503);
    const profile: Profile = await response.json();
    const roles = profile.paico_roles ?? [];
    const previous = this.operator;
    if (!this.token || !profile.id || profile.disabled ||
        (profile.is_admin !== true && !roles.some(role => ["release","model","sales"].includes(role))) ||
        (previous && (profile.id !== previous.id || previous.is_admin !== profile.is_admin ||
          previous.paico_roles?.some(role => !roles.includes(role))))) this.denied(403);
    this.operator = profile;
    return profile;
  }

  private async renew(started: number) {
    const {status, error, token, ttl} = await this.refreshGrant(started);
    if (!this.token) this.denied(401);
    if (status === 401 || status === 403 || (status === 400 && ["invalid_grant","invalid_request"].includes(error))) this.denied(401);
    if (status !== 200 || !token) throw new AccountError(t("登录续期暂不可用", "Sign-in renewal unavailable"), status >= 500 ? status : 503);
    // The browser cookie may now belong to another operator. Check before
    // replaying anything, especially a write or an interrupted verification.
    await this.identify(token);
    this.token = token;
    this.expiresAt = Date.now() + (ttl ?? 900) * 1000;
  }

  private refresh(started = requestTime()) {
    return this.flight ??= this.renew(started).finally(() => {
      this.flight = undefined;
      if (!this.token) this.worker?.port.close();
    });
  }

  private async touch() {
    // Bearer rotation alone cannot extend the browser SSO idle deadline.
    if (typeof document !== "undefined" && !document.hidden && Date.now() - this.activeAt >= 300_000) {
      this.activeAt = Date.now();
      const response = await fetch("/oauth2/browser-session", {method:"POST", credentials:"same-origin",
        redirect:"error", cache:"no-store", signal:AbortSignal.timeout(10_000)}).catch(() => null);
      if (response?.status === 401) this.denied(401);
      if (!response?.ok) this.activeAt = 0;
    }
  }

  resume() {
    if (!this.token) return;
    void this.touch().catch(() => {});
    if (this.flight || Date.now() + 30_000 >= this.expiresAt) return this.refresh();
  }

  sendVerificationCode() {
    return this.request<VerificationReceipt>("/api/reauth/verification-codes", {method: "POST", body: "{}"}, false);
  }

  async request<T = unknown>(url: string, init: RequestInit = {}, retry = true): Promise<T> {
    const target = new URL(url, location.origin);
    if (target.origin !== location.origin) throw new Error("Invalid API origin");
    init.signal?.throwIfAborted();
    const ready = this.resume();
    if (ready) await ready;
    let response: Response, body;
    for (let attempt = 0; ; attempt++) {
      init.signal?.throwIfAborted();
      const token = this.token;
      if (!token) this.denied(401);
      const started = requestTime();
      response = await this.send(target, init, token);
      body = response.status === 204 ? null : await response.json().catch(() => null);
      init.signal?.throwIfAborted();
      if (!this.token) this.denied(401);
      if (response.ok) return body as T;
      if (response.status === 401 && body?.error === "reauthentication_failed") {
        throw new AccountError(t("验证码无效，请重试", "Invalid verification code"), 401);
      }
      if (response.status === 403) this.denied(403);
      // Some privileged reads hide authorization failures behind a 404.
      // Distinguish a missing resource without weakening the server boundary.
      if (response.status === 404 && (init.method ?? "GET") === "GET") {
        if (token === this.token && await this.probe(token)) break;
      } else if (response.status !== 401) break;
      if (attempt) this.denied(401);
      if (token === this.token) await this.refresh(started);
    }
    if (retry && response.status === 428 && body?.error === "reauthentication_required") {
      const receipt = await this.sendVerificationCode();
      await this.reauthenticate(receipt);
      return this.request<T>(url, init, false);
    }
    if (response.status === 429) {
      const seconds = Number(response.headers.get("Retry-After"));
      const message = Number.isSafeInteger(seconds) && seconds > 0
        ? t(`请求频繁，请 ${seconds} 秒后重试`, `Too many requests. Try again in ${seconds} seconds.`)
        : t("请求频繁，请稍后重试", "Too many requests. Try again later.");
      throw new AccountError(message, response.status, body);
    }
    const message = response.status === 409 ? t("记录已存在或已变更，请刷新后重试", "Record exists or has changed. Refresh and retry.") :
      response.status === 400 ? t("请检查填写的内容", "Check your input") : t("操作失败，请稍后重试", "Operation failed. Try again later.");
    throw new AccountError(message, response.status, body);
  }
}

export const resourcePath = (base: string, id: string) => `${base}/${encodeURIComponent(id)}`;
export function writeJSON<T = unknown>(client: AccountClient, base: string, id: string, payload: object) {
  return client.request<T>(id ? resourcePath(base, id) : base, {
    method: id ? "PATCH" : "POST", body: JSON.stringify(payload)
  });
}
export function commaList(value: string) {
  return [...new Set(value.split(/[,，]/).map(item => item.trim()).filter(Boolean))];
}
