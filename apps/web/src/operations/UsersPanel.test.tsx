// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountClient, t } from "./api";
import { UsersPanel } from "./UsersPanel";

const admin = {id: "me", name: "Admin", is_admin: true, disabled: false};
const existing = {id: "old", name: "CI", token_prefix: "example_prefix", status: "expired", admin_enabled: false};
const url = "/admin/users/me/personal-access-tokens";
const fetcher = vi.fn(), verify = vi.fn();
const host = document.createElement("div");
let root: ReturnType<typeof createRoot>;
const click = (selector: string) => act(async () => document.querySelector<HTMLButtonElement>(selector)!.click());
const submit = () => click(".modal-footer .primary");
const checkbox = () => document.querySelector<HTMLInputElement>('input[type="checkbox"]');
function enter(name: string) {
  const input = document.querySelector<HTMLInputElement>("dialog input")!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, name);
  act(() => { input.dispatchEvent(new Event("input", {bubbles: true})); });
}

const more = (row: number) => click(`tbody tr:nth-child(${row}) [aria-haspopup=menu]`);
const items = () => [...document.querySelectorAll<HTMLButtonElement>('[role=menuitem]')];
async function tokens(row: number) {
  fetcher.mockResolvedValueOnce(Response.json({personal_access_tokens: [existing]}));
  await more(row);
  await click('[role=menuitem]:nth-of-type(2)');
}

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", fetcher);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  document.body.append(host);
  root = createRoot(host);
  const users = [admin, {...admin, id: "member", name: "Rin", is_admin: false}, {...admin, id: "off", disabled: true}];
  fetcher.mockResolvedValueOnce(Response.json({users, total: users.length, offset: 0}));
  await act(async () => root.render(<UsersPanel profile={admin} client={new AccountClient("fixture", verify)} notify={vi.fn()} onError={vi.fn()} />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

it("replays the opted-in admin creation after 428 and reveals the result only once", async () => {
  const writeText = vi.fn();
  vi.stubGlobal("navigator", {clipboard: {writeText}});
  await tokens(1);
  await submit();
  expect(checkbox()?.checked).toBe(false);
  enter("界".repeat(34));
  expect(document.querySelector("button[type=submit]:disabled")).not.toBeNull();
  enter(" Release ");
  await click('input[type="checkbox"]');
  document.querySelector("select")!.value = "365";
  fetcher.mockResolvedValueOnce(Response.json({error: "reauthentication_required"}, {status: 428}))
    .mockResolvedValueOnce(Response.json({identifier: "a***@example.test"}))
    .mockResolvedValueOnce(Response.json({...existing, id: "new", name: "Release", status: "active", admin_enabled: true, token: "fixture-once"}, {status: 201}));
  await submit();
  expect(verify).toHaveBeenCalledOnce();
  expect(fetcher.mock.calls.slice(1).map(([target]) => target.pathname)).toEqual([url, url, "/api/reauth/verification-codes", url]);
  for (const index of [2, 4]) {
    const request = fetcher.mock.calls[index][1];
    expect(request.method).toBe("POST");
    expect(JSON.parse(request.body)).toEqual({name: "Release", expires_in_days: 365, admin_enabled: true});
  }
  expect(document.querySelector("dialog code")?.textContent).toBe("fixture-once");
  await click(".account-secret button");
  expect(writeText).toHaveBeenCalledWith("fixture-once");
  await submit();
  expect(document.body.textContent).not.toContain("fixture-once");
  expect(document.querySelector("article")?.textContent).toContain(t("管理员", "Admin"));
  await submit();
  expect(checkbox()?.checked).toBe(false);
});

it("offers no action for disabled users and no admin access for members", async () => {
  await more(3);
  expect(items().map(b => b.disabled)).toEqual([true, false]);
  expect(items()[1].textContent).toBe(t("启用账号", "Enable account"));
  await more(3);
  await tokens(2);
  await submit();
  expect(checkbox()).toBeNull();
  enter("CLI");
  fetcher.mockResolvedValueOnce(Response.json({...existing, id: "cli", token: "fixture"}));
  await submit();
  const [target, request] = fetcher.mock.calls[2];
  expect(target.pathname).toBe("/admin/users/member/personal-access-tokens");
  expect(JSON.parse(request.body)).toEqual({name: "CLI", expires_in_days: 90, admin_enabled: false});
});

it("reads, combines and clears application roles without granting administrator", async () => {
  for (const roles of [["release","model","sales"],[]]) {
    fetcher.mockResolvedValueOnce(Response.json({roles:roles.length ? [] : ["release","model","sales"]}));
    await more(2);
    await act(async () => items().find(b=>/运维权限|Operations roles/.test(b.textContent!))!.click());
    const boxes = document.querySelectorAll<HTMLInputElement>('dialog input[type="checkbox"]');
    expect(boxes).toHaveLength(3);
    for (const box of boxes) act(() => box.click());
    fetcher.mockResolvedValueOnce(Response.json({roles}));
    await submit();
    const [target,init] = fetcher.mock.calls.at(-1)!;
    expect([target.pathname,init.method,JSON.parse(init.body)]).toEqual(["/admin/users/member/roles","PUT",{roles}]);
  }
});

it("lists masked metadata and removes a token only after confirmation", async () => {
  await tokens(1);
  const row = document.querySelector("article")!.textContent;
  for (const value of [existing.name, existing.token_prefix, t("已过期", "Expired"), t("个人访问", "Personal access")]) expect(row).toContain(value);
  await click("article button");
  expect(fetcher).toHaveBeenCalledTimes(2);
  fetcher.mockResolvedValueOnce(Response.json({status: "revoked"}));
  await click("dialog .danger");
  expect(fetcher.mock.calls[2][0].pathname).toBe(`${url}/old`);
  expect(fetcher.mock.calls[2][1].method).toBe("DELETE");
  expect(document.querySelector("article")).toBeNull();
});

it("blocks self changes and protects a sole enabled admin only on a complete roster", async () => {
  await more(1);
  expect(items().map(b => b.disabled)).toEqual([true, false, true]);
  await more(1);
  const users = [{...admin, id:"other"}, {...admin, disabled:true}];
  for (const total of [2, 24]) {
    fetcher.mockResolvedValueOnce(Response.json({users, total, offset:0}));
    expect(host.querySelector(".ops-refresh")).toBeNull();
    await act(async () => window.dispatchEvent(new Event("focus")));
    await more(1);
    expect(items().map(b => b.disabled)).toEqual([total === 2, false, total === 2]);
    await more(1);
  }
  expect(fetcher.mock.calls.every(([,init]) => !init.method)).toBe(true);
});

it("confirms only the requested role, keeps it on failure, and explains immediate sign-out", async () => {
  const role = () => host.querySelector("tbody tr:nth-child(2) td:nth-child(3)")?.textContent;
  async function change() {
    await more(2);
    await click('[role=menuitem]');
    expect(document.querySelector("dialog")?.textContent).toContain("Rin");
    expect(items()).toHaveLength(0);
  }
  await change();
  await click(".modal-footer .secondary");
  expect(fetcher).toHaveBeenCalledTimes(1);
  const member = {id:"member",name:"Rin",disabled:false,is_admin:false};
  for (const [grant, success] of [[true,false],[true,true],[false,true]]) {
    await change();
    if (!grant) expect(document.querySelector("dialog")?.textContent).toMatch(/立即下线|signed out immediately/);
    const updated = {...member,is_admin:grant && success};
    fetcher.mockResolvedValueOnce(Response.json(success ? updated : {}, {status:success ? 200 : 409}))
      .mockResolvedValueOnce(Response.json({users:[admin,updated],offset:0,total:2}));
    await click(".modal-footer button:last-child");
    const [url,init] = fetcher.mock.calls.at(-2)!;
    expect([url.pathname,init.method,JSON.parse(init.body)]).toEqual(["/admin/users/member","PATCH",{is_admin:grant}]);
    expect(role()).toBe(updated.is_admin ? t("管理员","Administrator") : t("用户","User"));
    expect(document.querySelector("dialog")).toBeNull();
  }
});

it("enables only the disabled user and clears page-local search on next page", async () => {
  const enabled = {...admin, id:"off"};
  fetcher.mockResolvedValueOnce(Response.json(enabled))
    .mockResolvedValueOnce(Response.json({users:[enabled],offset:0,total:21}))
    .mockResolvedValueOnce(Response.json({users:[admin],offset:20,total:21}));
  await more(3);
  await click('[role=menuitem]:last-child');
  const [path, init] = fetcher.mock.calls[1];
  expect([path.pathname, init.method, JSON.parse(init.body)]).toEqual(["/admin/users/off","PATCH",{disabled:false}]);
  const input = host.querySelector<HTMLInputElement>('input[type=search]')!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "unmatched");
  act(() => { input.dispatchEvent(new Event("input", {bubbles:true})); });
  expect(host.querySelector("tbody")).toBeNull();
  await click(".ops-pages button:last-child");
  expect(input.value).toBe("");
  expect(host.querySelector("tbody")).not.toBeNull();
  expect(fetcher.mock.calls.at(-1)![0].searchParams.get("offset")).toBe("20");
});

it("keeps the confirmed role if the following refresh fails", async () => {
  fetcher.mockResolvedValueOnce(Response.json({...admin, id:"member", name:"Rin"}))
    .mockResolvedValueOnce(Response.json({}, {status:503}));
  await more(2);
  await click('[role=menuitem]');
  await submit();
  expect(fetcher).toHaveBeenCalledTimes(3);
  expect(host.querySelector("tbody tr:nth-child(2) td:nth-child(3)")?.textContent).toBe(t("管理员","Administrator"));
});
