// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { UpdateGate } from "./AppUpdate";
import type { UpdateState } from "../update-state";
import { LoginScreen, LoginPage } from "./WorkspaceDialogs";
import { AuthRequestError, type PendingInvite } from "../api/auth";
import { takeLoginInvite } from "../api/loginInvite";
import { useLanguagePreference } from "../preferences";
import { basePath } from "../routes";

const mock = vi.hoisted(() => ({
  desktop: undefined as unknown,
  beginLogin: vi.fn<() => Promise<void>>(),
  requestCode: vi.fn<(email: string) => Promise<void>>(),
  verifyCode: vi.fn<(email: string, code: string) => Promise<void | PendingInvite>>(),
  login: vi.fn<() => Promise<void>>(),
}));
vi.mock("../desktop", () => ({ get desktop() { return mock.desktop; } }));
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  const storage = new Map<string, string>();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
  });
  vi.spyOn(navigator, "language", "get").mockReturnValue("zh-CN");
  mock.desktop = undefined;
  [mock.beginLogin, mock.requestCode, mock.verifyCode, mock.login].forEach(fn => fn.mockReset().mockResolvedValue(undefined));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});
const render = (callbackError: unknown = "") => act(async () => {
  function Screen() { const [language, setLanguage, lang] = useLanguagePreference(); return <LoginScreen auth={mock} login={mock.login} callbackError={callbackError} lang={lang} language={language} setLanguage={setLanguage} />; }
  root.render(<StrictMode><Screen /></StrictMode>);
});
const button = (label: string, area: ParentNode = host) => Array.from(area.querySelectorAll("button")).find(b => b.textContent?.trim() === label)!;
const click = (label: string, area: ParentNode = host) => act(async () => button(label, area).click());
const input = (select: string, value: string) => act(async () => {
  const el = host.querySelector<HTMLInputElement>(select)!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});

it("updates before login and replaces sign-in on forced releases or HTTP 426", async () => {
  const origin = "https://gateway.example.org:8443";
  const release = {channel:"stable" as const, id:"r12", label:"1.0.2 (12)", forced:false, notes:""};
  const available: UpdateState = {origin, beta:false, status:"available", release};
  let publish!: (state: UpdateState) => void;
  const installUpdate = vi.fn(async () => {}), dismissUpdate = vi.fn(async () => {});
  const minimizeWindow = vi.fn(async () => {}), closeWindow = vi.fn(async () => {});
  mock.desktop = {installUpdate, dismissUpdate, minimizeWindow, closeWindow, updateState: async () => available,
    windowChrome: {platform:"win32", immersive:true, customWindowControls:true, titleBarHeight:42, insetLeft:0, insetRight:0},
    onUpdate: (listener: typeof publish) => { publish = listener; return () => {}; }};
  const open = vi.spyOn(window, "open").mockReturnValue(null);
  await act(async () => root.render(<UpdateGate zh>
    <LoginScreen auth={mock} login={mock.login} callbackError={null} lang="zh" language="zh" setLanguage={vi.fn()}/>
  </UpdateGate>));
  expect(host.querySelector("form")).not.toBeNull();
  await click("更新并重启");
  await click("忽略");
  expect(installUpdate).toHaveBeenCalledWith("r12");
  expect(dismissUpdate).toHaveBeenCalledWith("r12");
  for (const error of ["readonly", "identity", "download", "install"] as const) {
    act(() => publish({...available, status:"error", error}));
    await click("打开官网下载页");
    expect(open).toHaveBeenCalledWith(origin + "/download", "_blank", "noopener,noreferrer");
  }
  act(() => publish({...available, release:{...release, forced:true}}));
  expect(host.querySelector("form")).toBeNull();
  expect(button("忽略")).toBeUndefined();
  expect(button("更新并重启")).toBeDefined();
  expect(button("打开官网下载页")).toBeDefined();
  const blocked: UpdateState = {origin, beta:false, status:"idle", required:true};
  act(() => publish(blocked));
  expect(host.querySelectorAll(".login-card button")).toHaveLength(1);
  expect(host.querySelector(".window-bar")?.childElementCount).toBe(2);
  for (const label of ["最小化", "关闭窗口"]) host.querySelector<HTMLButtonElement>(`.window-controls [aria-label="${label}"]`)!.click();
  expect(minimizeWindow).toHaveBeenCalledOnce();
  expect(closeWindow).toHaveBeenCalledOnce();
  expect(host.querySelector("form")).toBeNull();
  await click("打开官网下载页");
  for (const bad of ["http://host", "https://user@host", "https://host/path", "https://", "javascript:alert(1)"]) {
    act(() => publish({...blocked, origin:bad}));
    expect(button("打开官网下载页")).toBeUndefined();
  }
});

describe("standalone sign-in link", () => {
  const openLink = async () => {
    const replace = vi.fn();
    vi.stubGlobal("location", {search: "?login_challenge=fixture&restart_url=https://other.example.test", replace});
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    await act(async () => root.render(<LoginPage />));
    return {fetcher, replace};
  };

  it.each(["email", "phone"])("replaces the %s form when the link expires during send or verification", async method => {
    const {fetcher, replace} = await openLink();
    const phone = method === "phone";
    if (phone) await click("手机号登录");
    await input(phone ? "input[type=tel]" : "input[type=email]", phone ? "13800138000" : "user@example.test");
    if (phone) fetcher.mockResolvedValueOnce(Response.json({status: "accepted"}));
    fetcher.mockResolvedValueOnce(Response.json(phone
      ? {error: "invalid_request", error_description: "invalid login challenge"}
      : {error: "invalid login challenge"}, {status: 400}));
    await click("发送验证码");
    if (phone) {
      await input("#login-verification-code", "0".repeat(6));
      await click("登录");
    }
    expect(host.querySelector("form")).toBeNull();
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("登录链接已失效，请返回工作台重新登录。");
    expect(document.activeElement).toBe(button("返回工作台"));
    await click("语言");
    await click("English");
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("This sign-in link has expired. Return to the workspace to sign in again.");
    expect(host.querySelector("input")).toBeNull();
    await click("Back to workspace");
    expect(replace).toHaveBeenCalledWith(basePath);
    expect(fetcher.mock.calls.map(([path]) => path)).toEqual(phone ? ["/login/codes", "/login"] : ["/login/codes"]);
  });

  it("keeps verification available after a wrong code on a valid link", async () => {
    const {fetcher, replace} = await openLink();
    fetcher.mockResolvedValueOnce(Response.json({status: "accepted"}))
      .mockResolvedValueOnce(Response.json({error: "invalid_grant", error_description: "invalid verification code"}, {status: 400}));
    await input("input[type=email]", "user@example.test");
    await click("发送验证码");
    await input("#login-verification-code", "0".repeat(6));
    await click("登录");
    expect(button("登录").disabled).toBe(false);
    expect(button("返回工作台")).toBeUndefined();
    expect(replace).not.toHaveBeenCalled();
  });
});

describe("direct email login", () => {
  it("shows both fields immediately and never starts a redirect", async () => {
    await render();
    expect(host.querySelector(".login-screen")?.getAttribute("data-auth-state")).toBe("signed-out");
    expect(host.querySelector("input[type=email]")).toBeTruthy();
    expect(host.querySelector("input[autocomplete=one-time-code]")).toBeTruthy();
    expect(button("登录").disabled).toBe(true);
    expect(button("发送验证码").disabled).toBe(false);
    expect(button("统一账号登录")).toBeUndefined();
    expect(host.textContent).not.toContain("仅限服务端");
    expect(mock.beginLogin).not.toHaveBeenCalled();
  });
  it.each(["dark", "light"] as const)("renders the %s brand icon for the effective login theme", async (theme) => {
    await act(async () => root.render(<LoginScreen auth={mock} login={mock.login} callbackError={null}
      lang="zh" language="zh" setLanguage={() => {}} theme={theme} />));
    expect(host.querySelector(".login-brand img")?.getAttribute("src")).toBe(`/icon-${theme}.svg`);
  });
  it("requests a code, counts down, and logs in with the challenged email", async () => {
    vi.useFakeTimers();
    await render();
    await input("input[type=email]", "Test@Example.test");
    await click("发送验证码");
    expect(mock.requestCode).toHaveBeenCalledWith("test@example.test");
    expect(button("60 秒后重发").disabled).toBe(true);
    expect(host.querySelector('[role="status"]')?.textContent).toBe("若该邮箱可用于登录，请查收验证码。");
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    expect(button("59 秒后重发").disabled).toBe(true);
    await input("#login-verification-code", "123456");
    await click("登录");
    expect(mock.verifyCode).toHaveBeenCalledWith("test@example.test", "123456");
    expect(mock.login).toHaveBeenCalledOnce();
  });
  it("blocks a changed email until a fresh code is requested and allows resend after cooldown", async () => {
    vi.useFakeTimers();
    await render();
    await input("input[type=email]", "first@example.test");
    await click("发送验证码");
    await input("input[type=email]", "second@example.test");
    await input("#login-verification-code", "123456");
    expect(button("登录").disabled).toBe(true);
    await act(async () => vi.advanceTimersByTimeAsync(60_000));
    await click("发送验证码");
    expect(mock.requestCode).toHaveBeenLastCalledWith("second@example.test");
    expect(button("登录").disabled).toBe(true);
  });
  it("shows a real error and honors the server retry-after", async () => {
    vi.useFakeTimers();
    mock.requestCode.mockRejectedValueOnce(new AuthRequestError("rate limited", 429, 90));
    await render("old callback failure");
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("登录失败，请检查邮箱或重新发送验证码后重试。");
    await input("input[type=email]", "test@example.test");
    await click("发送验证码");
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("发送过于频繁，请 90 秒后再试。");
    expect(button("90 秒后重发").disabled).toBe(true);
  });
  it("has only language in the header and persists all three language choices", async () => {
    await render();
    expect(host.textContent).not.toContain("https://");
    expect(host.querySelectorAll(".login-controls button")).toHaveLength(1);
    expect(localStorage.getItem("skiff.language")).toBe("system");
    await click("语言");
    expect(host.querySelector(".login-language-menu[role=group]")).not.toBeNull();
    expect(button("跟随系统").getAttribute("aria-pressed")).toBe("true");
    await click("English");
    expect(host.textContent).toContain("PaiCo");
    expect(button("Send code")).toBeTruthy();
    expect(localStorage.getItem("skiff.language")).toBe("en");
    await render();
    expect(button("Language")).toBeTruthy();
    await click("Language");
    await click("简体中文");
    expect(button("登录")).toBeTruthy();
    expect(localStorage.getItem("skiff.language")).toBe("zh");
    await click("语言");
    await click("跟随系统");
    expect(localStorage.getItem("skiff.language")).toBe("system");
  });
  it("follows the browser language, including changes, while a manual choice wins", async () => {
    vi.spyOn(navigator, "language", "get").mockReturnValue("fr-FR");
    await render();
    expect(button("Language")).toBeTruthy();
    expect(button("Sign in")).toBeTruthy();
    vi.spyOn(navigator, "language", "get").mockReturnValue("zh-TW");
    await act(async () => window.dispatchEvent(new Event("languagechange")));
    expect(button("语言")).toBeTruthy();
    await click("语言");
    await click("English");
    await act(async () => window.dispatchEvent(new Event("languagechange")));
    expect(button("Language")).toBeTruthy();
  });
  it("never exposes the desktop server and proxy settings at login", async () => {
    mock.desktop = { isDesktop: true, serverSettings: vi.fn(async () => ({ baseUrl: "https://other.example.test:8443", clientId: "other-client", proxyMode: "direct", proxyUrl: "" })) };
    await render();
    expect(host.querySelectorAll(".login-controls button")).toHaveLength(1);
    expect(button("服务器接入")).toBeUndefined();
    expect(host.textContent).not.toContain("服务器与代理");
    expect(document.querySelector("dialog[open]")).toBeNull();
    expect(mock.beginLogin).not.toHaveBeenCalled();
  });
  it("keeps the language control below immersive native window controls", async () => {
    mock.desktop = { isDesktop: true, windowChrome: { platform: "win32", immersive: true, controlsSide: "right", titleBarHeight: 42, insetLeft: 0, insetRight: 140 } };
    await render();
    expect(host.querySelector<HTMLElement>(".login-screen.immersive-login")?.style.getPropertyValue("--titlebar-height")).toBe("42px");
    await click("语言");
    expect(host.querySelector(".login-language-menu")).not.toBeNull();
  });
});


const copy = {
  account: ["该邮箱尚未开通账号或已被停用，请检查是否输错或联系管理员。", "This email does not have an active account. Check for typos or contact your administrator."],
  email: ["请输入正确的邮箱地址。", "Please enter a valid email address."],
  code: ["验证码错误或已过期，请核对后重试或重新获取。", "Verification code is invalid or expired. Check it or request a new code."],
  challenge: ["登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code."],
  delivery: ["验证码发送失败，请检查邮箱地址或稍后重试。", "Failed to send verification code. Check your email address or try again later."],
  network: ["网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again."],
  failed: ["登录失败，请检查邮箱或重新发送验证码后重试。", "Sign-in failed. Check your email or request a new code and try again."],
  rate: ["发送过于频繁，请稍后再试。", "Too many requests. Please try again later."],
};
const scenarios: [keyof typeof copy, number, string, string, boolean?][] = [
  ["email", 400, "identifier must be a valid email address or phone number", ""],
  ["email", 400, "identifier is required", ""],
  ["account", 400, "invalid_grant", "user not found or disabled", true],
  ["account", 401, "access_denied", "account disabled", true],
  ["account", 403, "registration_disabled", ""],
  ["account", 400, "auto_registration", ""],
  ["account", 400, "account not", ""],
  ["account", 400, "not registered", ""],
  ["account", 403, "not enabled", ""],
  ["account", 401, "registration disabled", ""],
  ["account", 403, "access_denied", ""],
  ["code", 400, "invalid_grant", "invalid verification code", true],
  ["code", 400, "", "verification code does not match", true],
  ["code", 400, "", "verification code expired", true],
  ["code", 400, "invalid_verification_code", "", true],
  ["challenge", 400, "invalid login challenge", "", true],
  ["challenge", 409, "login_context_expired", "", true],
  ["delivery", 500, "", "delivery failed"],
  ["network", 503, "", ""],
  ["network", 400, "server_error", ""],
  ["network", 400, "temporarily unavailable", ""],
  ["network", 400, "", "persist verification code"],
  ["rate", 429, "", ""],
  ["rate", 400, "too soon", ""],
  ["rate", 400, "rate limit", ""],
  ["rate", 400, "too many requests", ""],
  ["failed", 400, "invalid_request", "Bad request"],
];

describe.each(["zh", "en"] as const)("localized feedback in %s", lang => {
  const zh = lang === "zh", index = zh ? 0 : 1;
  const send = zh ? "发送验证码" : "Send code", signIn = zh ? "登录" : "Sign in";
  beforeEach(() => { localStorage.setItem("skiff.language", lang); });
  it.each(scenarios)("maps %s (%s, %s, %s) instead of exposing raw server text", async (kind, status, code, detail, verify) => {
    await render();
    const error = new AuthRequestError(detail || code || "raw", status, 0, code, detail, verify ? "/login" : "/login/codes");
    await input("input[type=email]", "test@example.test");
    if (verify) {
      mock.verifyCode.mockRejectedValueOnce(error);
      await click(send);
      await input("#login-verification-code", "123456");
      await click(signIn);
      expect(mock.login).not.toHaveBeenCalled();
      if (kind === "challenge") expect(button(signIn).disabled).toBe(true);
    } else {
      mock.requestCode.mockRejectedValueOnce(error);
      await click(send);
    }
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(copy[kind][index]);
    if (kind === "rate") expect(button(zh ? "60 秒后重发" : "Resend in 60s").disabled).toBe(true);
  });
  it("validates empty and malformed emails locally with localized copy", async () => {
    await render();
    await click(send);
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(copy.email[index]);
    await input("input[type=email]", "invalid");
    await click(send);
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(copy.email[index]);
    expect(mock.requestCode).not.toHaveBeenCalled();
  });
  it("does not disclose account existence on accepted response", async () => {
    await render();
    await input("input[type=email]", "test@example.test");
    await click(send);
    expect(host.querySelector('[role="status"]')?.textContent).toBe(zh ? "若该邮箱可用于登录，请查收验证码。" : "If this email can be used to sign in, check your inbox for a code.");
  });
  it.each([90, 15])("shows retry-after %s and uses at least the standard resend cooldown", async retry => {
    vi.useFakeTimers();
    mock.requestCode.mockRejectedValueOnce(new AuthRequestError("rate limited", 429, retry));
    await render();
    await input("input[type=email]", "test@example.test");
    await click(send);
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(zh ? `发送过于频繁，请 ${retry} 秒后再试。` : `Too many requests. Try again in ${retry}s.`);
    const cooldown = Math.max(60, retry);
    expect(button(zh ? `${cooldown} 秒后重发` : `Resend in ${cooldown}s`).disabled).toBe(true);
    await act(async () => vi.advanceTimersByTimeAsync(cooldown * 1000));
    expect(button(send).disabled).toBe(false);
  });
  it("blocks repeated verification while its rate limit is active", async () => {
    vi.useFakeTimers();
    await render();
    await input("input[type=email]", "test@example.test");
    await click(send);
    await input("#login-verification-code", "123456");
    mock.verifyCode.mockRejectedValueOnce(new AuthRequestError("rate limit", 429, 80));
    await click(signIn);
    expect(button(signIn).disabled).toBe(true);
    expect(button(zh ? "80 秒后重发" : "Resend in 80s").disabled).toBe(true);
    await act(async () => vi.advanceTimersByTimeAsync(80_000));
    expect(button(signIn).disabled).toBe(false);
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });
  it("localizes transport failures and callback errors", async () => {
    await render(new AuthRequestError("raw", 403, 0, "access_denied", "", "/oauth2/callback"));
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(copy.account[index]);
    mock.requestCode.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await input("input[type=email]", "test@example.test");
    await click(send);
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(copy.network[index]);
  });
});

describe("invitation wall", () => {
  afterEach(() => {
    history.replaceState({}, "", "/");
    sessionStorage.clear();
  });

  it("offers only configured providers without displaying any invite field", async () => {
    const providers = [
      {type:"google" as const, provider_id:"workspace", authorize_url:"/oauth2/authorize"},
      {type:"apple" as const, provider_id:"apple", authorize_url:"/oauth2/authorize"},
    ];
    const auth = {...mock, loginOptions:async()=>providers};
    await act(async () => root.render(<LoginScreen auth={auth} login={mock.login} callbackError={null} lang="zh" language="zh" setLanguage={vi.fn()} />));
    expect(host.querySelector("input")).toBeNull();
    await click("使用 Google 登录");
    await click("使用 Apple 登录");
    expect(mock.beginLogin.mock.calls).toEqual([[providers[0]],[providers[1]]]);
  });

  it.each(["callback","redirect"])("keeps a safe %s error visible with only third-party sign-in",async source=>{
    const auth={...mock,loginOptions:async()=>[{type:"google" as const,provider_id:"workspace",authorize_url:"/oauth2/authorize"}]};
    const error=new Error("provider detail");
    await act(async()=>root.render(<LoginScreen auth={auth} login={mock.login} callbackError={source==="callback"?error:null}
      lang="zh" language="zh" setLanguage={vi.fn()}/>));
    if(source==="redirect") {
      mock.beginLogin.mockRejectedValueOnce(error);
      await click("使用 Google 登录");
    }
    expect(host.querySelector("input")).toBeNull();
    expect(host.querySelector('[role="alert"]')?.textContent).toBe("登录失败，请重试。");
  });

  it("only shows the hint after identity verification and keeps wrong codes editable", async () => {
    history.replaceState({}, "", "/?invite=aBc%2023456");
    takeLoginInvite();
    const activate = vi.fn().mockRejectedValueOnce(new AuthRequestError("bad", 400, 0, "invalid_invite_code")).mockResolvedValueOnce(undefined);
    mock.verifyCode.mockResolvedValueOnce({activate, expiresAt:Date.now()+600000});
    await render();
    expect(host.querySelector("#login-invite-code")).toBeNull();
    expect(location.search).toBe("");
    await input("input[type=email]", "test@example.test");
    await click("发送验证码");
    await input("#login-verification-code","123456");
    await click("登录");
    expect(mock.login).not.toHaveBeenCalled();
    expect(host.querySelector<HTMLInputElement>("#login-invite-code")?.value).toBe("ABC23456");
    expect(host.querySelector("#login-verification-code")).toBeNull();
    await click("完成注册");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("邀请码");
    await input("#login-invite-code","DD234567");
    await click("完成注册");
    expect(mock.verifyCode).toHaveBeenCalledOnce();
    expect(mock.login).toHaveBeenCalledOnce();
  });

  it("uses a fragment ticket only in memory and honors Retry-After, expiry and restart", async () => {
    vi.useFakeTimers();
    history.replaceState({}, "", "/login/?mode=invite&restart_url=https://other.example/#pending_invite_ticket=fixture-ticket&invite=XYZ23456");
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json({error:"rate_limit"},{status:429,headers:{"Retry-After":"7"}}))
      .mockResolvedValueOnce(Response.json({error:"invalid_invite_ticket"},{status:400}));
    vi.stubGlobal("fetch",fetcher);
    await act(async () => root.render(<LoginPage ticket={takeLoginInvite()} />));
    expect(location.hash).toBe("");
    expect(JSON.stringify(sessionStorage)).not.toContain("fixture-ticket");
    await click("完成注册");
    expect(fetcher.mock.calls[0][0]).toBe("/login/activate");
    expect(button("完成注册").disabled).toBe(true);
    expect(host.textContent).toContain("7 秒");
    await act(async () => vi.advanceTimersByTimeAsync(7000));
    await click("完成注册");
    expect(button("重新登录")).toBeTruthy();
    expect(host.querySelector("input")).toBeNull();
  });

  it("treats a refreshed invitation page without a ticket as expired", async () => {
    history.replaceState({}, "", "/login/?mode=invite");
    await act(async () => root.render(<LoginPage />));
    expect(button("重新登录")).toBeTruthy();
    expect(host.querySelector("input")).toBeNull();
  });

  it("cancels without activating or reusing the consumed verification code", async () => {
    const activate = vi.fn();
    mock.verifyCode.mockResolvedValueOnce({activate, expiresAt:Date.now()+600000});
    await render();
    await input("input[type=email]", "test@example.test");
    await click("发送验证码");
    await input("#login-verification-code","123456");
    await click("登录");
    await click("取消");
    expect(host.querySelector<HTMLInputElement>("#login-verification-code")?.value).toBe("");
    expect(button("登录").disabled).toBe(true);
    expect(activate).not.toHaveBeenCalled();
    expect(mock.login).not.toHaveBeenCalled();
  });
});
