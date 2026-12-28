// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountClient, t } from "./api";
import { RegistrationPanel } from "./RegistrationPanel";

const host = document.createElement("main");
const error = vi.fn(), verify = vi.fn(), copy = vi.fn();
const request = vi.fn();
let root: ReturnType<typeof createRoot>;
const policyURL = "/admin/registration-policy", codesURL = "/admin/invite-codes";
const personal = {id:"member", code_hint:"••••5678", creator_type:"user", creator_user_id:"owner",
  max_uses:19, effective_max_uses:2, used_count:3, remaining_uses:0, active:false, status:"exhausted"};
const own = {...personal, id:"staff", creator_type:"admin", code:"DEMOAA5678", active:true, status:"active",
  effective_max_uses:6, remaining_uses:3, creator_user_id:"me"};
const element = (s: string) => document.querySelector<HTMLInputElement>(s)!;
const click = (s: string) => act(async () => element(s).click());
const fill = (s: string, value: string) => act(async () => {
  const input = element(s);
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")!.set!.call(input, value);
  input.dispatchEvent(new Event(input.tagName === "SELECT" ? "change" : "input", {bubbles:true}));
});
const writes = () => request.mock.calls.filter(([,init]) => init.method && init.method !== "GET" && init.body !== "{}")
  .map(([url, init]) => [url.pathname, init.method, init.body && JSON.parse(init.body)]);

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("navigator", {clipboard:{writeText:copy}, language:"zh-CN"});
  vi.stubGlobal("fetch", request);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  document.body.append(host);
  root = createRoot(host);
  let policy = {registration_mode:"open",user_invite_quota:0};
  let admin = own;
  request.mockImplementation(async (url: URL, init: RequestInit) => {
    const offset = Number(url.searchParams.get("offset"));
    if (url.pathname === policyURL) {
      if (init.method === "PUT") policy = JSON.parse(String(init.body));
      return Response.json(policy);
    }
    if (url.pathname === codesURL) {
      if (init.method === "POST") return Response.json(own,{status:201});
      return Response.json({invite_codes:offset ? [admin] : [personal,admin],total:21,offset});
    }
    if (url.pathname === codesURL + "/staff/revoke") {
      admin = {...own,code:"",active:false,remaining_uses:0,status:"revoked"};
      return Response.json({id:"staff",status:"revoked"});
    }
    if (url.pathname === codesURL + "/member/uses") {
      return Response.json({uses:[{invited_user_id:offset ? "" : "invited-member",used_at:"2026-05-01T00:00:00Z"}],offset,total:21});
    }
    return Response.json({},{status:404});
  });
  await act(async () => root.render(<RegistrationPanel client={new AccountClient("sample",verify)} notify={vi.fn()} onError={error}/>));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

it("keeps the policy draft on errors and retries only the original PUT after recent verification",async () => {
  const quota = '[name="user_invite_quota"]', save = 'main button[type="submit"]';
  expect(element(quota)).toBeNull();
  await click('[value="invite_only"]');
  expect(element(quota).value).toBe("0");
  await fill(quota,"4");
  await act(async () => { window.dispatchEvent(new Event("focus")); });
  request.mockResolvedValueOnce(Response.json({}, {status:400}));
  await click(save);
  expect(error).toHaveBeenCalledOnce();
  expect(element(quota).value).toBe("4");
  request.mockResolvedValueOnce(Response.json({error:"reauthentication_required"},{status:428}))
    .mockResolvedValueOnce(Response.json({identifier:"a***@example.test"}));
  await click(save);
  expect(verify).toHaveBeenCalledOnce();
  expect(writes()).toEqual(Array(3).fill([policyURL,"PUT",{registration_mode:"invite_only",user_invite_quota:4}]));
  await fill(quota,"0");
  await click(save);
  expect(writes().at(-1)?.[2]).toEqual({registration_mode:"invite_only",user_invite_quota:0});
  await click('[value="admin_only"]');
  expect(element(quota)).toBeNull();
  await click(save);
  expect(writes().at(-1)?.[2]).toEqual({registration_mode:"admin_only",user_invite_quota:0});
});

it("validates counts and local expiration, then reveals and copies only the returned code",async () => {
  await click(".ops-heading .primary");
  await fill('[name="max_uses"]',"0");
  await click("dialog [type=submit]");
  expect(writes()).toEqual([]);
  await fill('[name="max_uses"]',"3");
  await fill('[name="expires_at"]',"2000-01-01T12:00");
  await click("dialog [type=submit]");
  expect(writes()).toEqual([]);
  const expires = "2099-02-02T12:00";
  await fill('[name="expires_at"]',expires);
  await fill('[name="note"]',"  Sample  ");
  await click("dialog [type=submit]");
  expect(writes()).toEqual([[codesURL,"POST",{max_uses:3,expires_at:new Date(expires).toISOString(),note:"Sample"}]]);
  expect(element("dialog code").textContent).toBe(own.code);
  await click("dialog .account-secret button");
  expect(copy).toHaveBeenCalledWith(own.code);
  for (const [url, init] of request.mock.calls) {
    expect(url.origin).toBe(location.origin);
    expect(url.href).not.toContain(own.code);
    expect(init.headers.get("Authorization")).toBe("Bearer sample");
    expect(init.cache).toBe("no-store");
  }
});

it("shows the effective quota, paginates filters and opens the correct user's records",async () => {
  const row = element("tbody tr").textContent!;
  expect(row).toContain(personal.code_hint);
  expect(row).toContain("3 / 2");
  expect(row).not.toContain("19");
  expect(row).toContain(t("已用完","Exhausted"));
  await click("tbody tr button");
  expect(element("dialog").textContent).toContain("invited-member");
  await click("dialog .ops-pages button:last-child");
  expect(request.mock.calls.at(-1)![0].searchParams.get("offset")).toBe("20");
  expect(element("dialog").textContent).toContain(t("已注销用户","Deleted user"));
  await click("dialog .modal-title button");
  await click("main .ops-pages button:last-child");
  expect(element("tbody tr").textContent).toContain(own.code);
  await fill('[name="creator_type"]',"user");
  await fill('[name="status"]',"exhausted");
  expect(Object.fromEntries(request.mock.calls.at(-1)![0].searchParams)).toEqual({limit:"20",offset:"0",creator_type:"user",status:"exhausted"});
});

it("cancels without writing and revokes only by ID, removing copy and revoke actions",async () => {
  const revoke = "tbody tr:last-child button.danger-text";
  await click(revoke);
  await click("dialog .modal-title button");
  expect(writes()).toEqual([]);
  await click(revoke);
  await click("dialog button.danger");
  expect(writes()).toEqual([[codesURL + "/staff/revoke","POST",undefined]]);
  expect(host.textContent).not.toContain(own.code);
  expect(element(revoke)).toBeNull();
  expect(host.textContent).toContain(t("已作废","Revoked"));
});

it("discards an earlier code page after the filter switches and keeps the edited policy on focus", async () => {
  let resolve!: (response: Response) => void;
  request.mockReturnValueOnce(new Promise<Response>(done => {resolve = done;}));
  await fill('[name="creator_type"]',"admin");
  await fill('[name="creator_type"]',"user");
  await act(async () => {
    resolve(Response.json({invite_codes:[{...own,code:"stale-value"}],total:1,offset:0}));
  });
  expect(host.textContent).not.toContain("stale-value");
  expect(host.textContent).toContain(personal.code_hint);
  await click('[value="invite_only"]');
  await fill('[name="user_invite_quota"]',"7");
  await act(async () => { window.dispatchEvent(new Event("focus")); });
  expect(element('[name="user_invite_quota"]').value).toBe("7");
});

it("rejects invalid quota fields and leaves another user's code alone when revocation fails", async () => {
  await click('[value="invite_only"]');
  for (const value of ["", "-1", "1.5", "2147483648"]) {
    await fill('[name="user_invite_quota"]',value);
    await click('main button[type="submit"]');
  }
  expect(writes()).toEqual([]);
  await click("tbody tr:first-child button.danger-text");
  request.mockResolvedValueOnce(Response.json({}, {status:429,headers:{"Retry-After":"17"}}));
  await click("dialog button.danger");
  expect(error).toHaveBeenCalledWith(expect.objectContaining({status:429,message:expect.stringContaining("17")}));
  expect(element("dialog").textContent).toContain(personal.code_hint);
  expect(element("tbody tr:first-child").textContent).toContain(t("已用完","Exhausted"));
  expect(writes()).toEqual([[codesURL + "/member/revoke","POST",undefined]]);
});
