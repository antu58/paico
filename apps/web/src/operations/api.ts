import { b64, random } from "../api/auth";
import { currentLanguage } from "../preferences";
import { operationsPath as path } from "../routes";

export const t = (zh: string, en: string) => currentLanguage() === "zh" ? zh : en;
export const ADMIN_SKILLS = "/api/v1/admin/recommended-skills";
const clientID = "identity-account-frontend";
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
  const token = response.ok && (await response.json()).access_token;
  if (!token) throw new AccountError(t("无法完成登录，请重试", "Sign-in failed. Please retry."));
  const client = new AccountClient(token, reauthenticate, deny);
  const profile = await client.request<Profile>("/identity-api/api/me");
  if (profile.disabled || (profile.is_admin !== true && !profile.paico_roles?.some(role => ["release","model","sales"].includes(role)))) throw new AccountError("Not found", 403);
  return {client, profile};
}

export class AccountClient {
  constructor(private token: string, private reauthenticate: Reauthenticate, private deny?: () => void) {}

  sendVerificationCode() {
    return this.request<VerificationReceipt>("/api/reauth/verification-codes", {method: "POST", body: "{}"}, false);
  }

  async request<T = unknown>(url: string, init: RequestInit = {}, retry = true): Promise<T> {
    const target = new URL(url, location.origin);
    if (target.origin !== location.origin) throw new Error("Invalid API origin");
    const headers = new Headers({Authorization: `Bearer ${this.token}`, Accept: "application/json"});
    if (typeof init.body === "string") headers.set("Content-Type", "application/json");
    const response = await fetch(target, {...init, headers, redirect: "error", cache: "no-store"});
    const body = response.status === 204 ? null : await response.json().catch(() => null);
    if (response.ok) return body as T;
    if (response.status === 401 && body?.error === "reauthentication_failed") {
      throw new AccountError(t("验证码无效，请重试", "Invalid verification code"), 401);
    }
    if (response.status === 403 || response.status === 401) {
      this.deny?.();
      throw new AccountError("Not found", response.status);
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
