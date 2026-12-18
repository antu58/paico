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

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", fetcher);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  document.body.append(host);
  root = createRoot(host);
  const users = [admin, {...admin, id: "member", is_admin: false}, {...admin, id: "off", disabled: true}];
  fetcher.mockResolvedValueOnce(Response.json({users, total: users.length, offset: 0}))
    .mockResolvedValueOnce(Response.json({personal_access_tokens: [existing]}));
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
  await click("tbody tr:first-child .text-button");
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
  expect(host.querySelector("tbody tr:last-child .text-button")).toBeNull();
  await click("tbody tr:nth-child(2) .text-button");
  await submit();
  expect(checkbox()).toBeNull();
  enter("CLI");
  fetcher.mockResolvedValueOnce(Response.json({...existing, id: "cli", token: "fixture"}));
  await submit();
  const [target, request] = fetcher.mock.calls[2];
  expect(target.pathname).toBe("/admin/users/member/personal-access-tokens");
  expect(JSON.parse(request.body)).toEqual({name: "CLI", expires_in_days: 90, admin_enabled: false});
});

it("lists masked metadata and removes a token only after confirmation", async () => {
  await click("tbody tr:first-child .text-button");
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
