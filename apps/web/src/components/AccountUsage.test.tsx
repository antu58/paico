// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountUsage, createUsageSession, type ModelUsage, type UsageSource } from "./AccountUsage";
import { AccountCenter } from "./AccountCenter";
import { ToastProvider } from "./Toast";
import { ProfileHero } from "./SettingsDialog";
import { HostSync } from "../api/hostSync";
import { decodeHosts } from "../api/hostSnapshot";
import vectors from "../../../../packages/protocol/testdata/host-v1/http.json";

let host: HTMLDivElement, root: ReturnType<typeof createRoot>;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

const source = () => ({
  canRead: vi.fn(() => true),
  summary: vi.fn<UsageSource["summary"]>(async () => ({used: 0, limit: 1000000})),
  breakdown: vi.fn<UsageSource["breakdown"]>(async () => []),
});
const draw = (session: ReturnType<typeof createUsageSession>) =>
  act(async () => root.render(<StrictMode><AccountUsage session={session} lang="zh"/></StrictMode>));
const click = (selector: string) => act(async () => document.querySelector<HTMLButtonElement>(selector)!.click());
const dialog = () => document.querySelector(".usage-dialog");

it.each([
  [0, "0"], [547, "547"], [999, "999"],
  [1000, "1.0K"], [1050, "1.1K"], [12935, "12.9K"],
  [999949, "999.9K"], [999950, "1.0M"], [999999, "1.0M"],
  [1000000, "1.0M"], [1049999, "1.0M"], [1050000, "1.1M"],
  [1200000, "1.2M"], [1000000000, "1000.0M"], [9007199254740991, "9007199254.7M"],
])("shows %i tokens as %s in both languages", async (used, expected) => {
  const input = source();
  input.summary.mockResolvedValue({used, limit: null});
  const session = createUsageSession(input);
  for (const lang of ["zh", "en"] as const) {
    await act(async () => root.render(<AccountUsage session={session} lang={lang}/>));
    expect(host.querySelector("small")?.textContent).toBe((lang === "zh" ? "累计已用 " : "All-time used ") + expected);
  }
});

it("rounds only after sorting and totaling, and rejects unsafe totals", async () => {
  const input = source(), session = createUsageSession(input);
  input.breakdown.mockResolvedValueOnce([{model:"A", chat:1048, execution:0}, {model:"B", chat:0, execution:1049}])
    .mockResolvedValueOnce([{model:"X", chat:Number.MAX_SAFE_INTEGER, execution:1}]);
  await draw(session);
  await click(".usage-card button");
  expect(dialog()?.textContent).toContain("周期总量2.1K对话1.0K执行1.0K按模型B1.0KA1.0K");
  expect(dialog()?.querySelector("strong [title]")?.getAttribute("title")).toBe("2,097");
  await click(".usage-periods button:nth-child(2)");
  expect(dialog()?.textContent).toContain("暂时无法加载");
});

it("groups only a granted usage row with the phone identity and moves totals to its detail", async () => {
  const sync = new HostSync(), input = source(), session = createUsageSession(input);
  const registered = {"account.extensions": () => <AccountUsage session={session} lang="en"/>};
  const render = async (grant: boolean, enabled: boolean) => act(async () => {
    const snapshot = decodeHosts(vectors.complete.body);
    snapshot.onboarding.extensions.account_extensions = grant;
    sync.begin().publish(snapshot);
    root.render(<ProfileHero phoneHome preview={false} lang="en" language="en" theme="system" close={vi.fn()}
      setTheme={vi.fn()} setLanguage={vi.fn()} hostSlots={{sync, registered: enabled ? registered : undefined}}/>);
  });
  sync.connection(true);
  await render(true, false);
  expect(host.childElementCount).toBe(1);
  await render(false, true);
  expect(host.childElementCount).toBe(1);
  expect(input.summary).not.toHaveBeenCalled();
  await render(true, true);
  expect(host.querySelector(".profile-card > .profile-identity + .profile-item")?.textContent).toBe("Token usage");
  expect(host.textContent).not.toContain("All-time used");
  await click(".profile-item");
  expect(dialog()?.textContent).toContain("All-time used 0 / Limit 1,000,000");
  await render(false, true);
  expect(dialog()).toBeNull();
  expect(host.childElementCount).toBe(1);
});

it("keeps the granted extension inside the desktop account dialog and unmounts it on revocation",async()=>{
  const sync=new HostSync(), session=createUsageSession(source());
  const registered={"account.extensions":()=> <AccountUsage session={session} lang="en"/>};
  const publish=(grant:boolean)=>act(async()=>{
    const snapshot=decodeHosts(vectors.complete.body);
    snapshot.onboarding.extensions.account_extensions=grant;
    sync.begin().publish(snapshot);
  });
  sync.connection(true);
  await publish(true);
  await act(async()=>root.render(<ToastProvider lang="en"><AccountCenter account={{user_id:"fixture",name:"Demo",email:"demo@example.invalid"}}
    preview lang="en" hostSlots={{sync,registered}} close={()=>{}} signOut={async()=>true} deleted={async()=>{}}/></ToastProvider>));
  expect(document.querySelectorAll(".profile-dialog .usage-card")).toHaveLength(1);
  await publish(false);
  expect(document.querySelector(".usage-card")).toBeNull();
  expect(document.querySelector(".profile-dialog .profile-signout")).toBeTruthy();
});

it("retains a stable mounted view, pauses new reads, merges flights and isolates late periods", async () => {
  const input = source(), session = createUsageSession(input);
  let finish!: (rows: ModelUsage[]) => void;
  input.breakdown.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }))
    .mockResolvedValueOnce([{model:"A",chat:2000,execution:4},{model:"A",chat:30,execution:1}]);
  await draw(session);
  const entry = host.querySelector(".usage-card");
  expect(entry?.textContent).toContain("累计已用 0 / 额度 1,000,000");
  expect(input.breakdown).not.toHaveBeenCalled();
  input.canRead.mockReturnValue(false);
  await click(".usage-card button");
  expect(input.breakdown).not.toHaveBeenCalled();
  input.canRead.mockReturnValue(true);
  act(() => { for (let i = 0; i < 5; i++) session.resume(); });
  const choose = (index: number) => click(`.usage-periods button:nth-child(${index})`);
  await choose(2);
  await choose(1);
  await choose(2);
  await act(async () => finish([{model:"Late",chat:1,execution:2}]));
  expect(dialog()?.textContent).not.toContain("Late");
  expect(dialog()?.textContent).toContain("周期总量2.0K对话2.0K执行5按模型A2.0K");
  await choose(3);
  expect(dialog()?.textContent).toContain("本周期暂无用量");
  expect(input.breakdown.mock.calls.map(([days]) => days)).toEqual([1, 7, 30]);
  expect(input.summary).toHaveBeenCalledTimes(1);
  expect(host.querySelector(".usage-card")).toBe(entry);
});

it("retains a successful reading across a 502 and wakes on reconnect", async () => {
  const input = source(), session = createUsageSession(input);
  await draw(session);
  input.summary.mockRejectedValueOnce({status:502}).mockResolvedValueOnce({used:7,limit:null});
  await act(async () => session.invalidate());
  expect(host.textContent).toContain("累计已用 0");
  await act(async () => window.dispatchEvent(new Event("online")));
  expect(host.textContent).toContain("累计已用 7");
  expect(input.summary).toHaveBeenCalledTimes(3);
});

it("never reuses data or a dialog after revoke, late completion or a new login", async () => {
  const input = source(), session = createUsageSession(input);
  let finish!: (rows: ModelUsage[]) => void;
  input.breakdown.mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  await draw(session);
  await click(".usage-card button");
  act(() => session.revoke());
  expect(input.breakdown.mock.calls[0][1].aborted).toBe(true);
  expect(host.innerHTML).toBe("");
  expect(dialog()).toBeNull();
  const next = createUsageSession(input);
  await draw(next);
  await click(".usage-card button");
  await draw(createUsageSession(source()));
  await act(async () => finish([{model:"Late", chat:2, execution:1}]));
  expect(dialog()).toBeNull();
  expect(input.summary).toHaveBeenCalledTimes(2);
});

it("distinguishes invalid counts, absent data and zero, and only reloads on invalidation", async () => {
  const input = source(), session = createUsageSession(input);
  input.summary.mockResolvedValueOnce({used:-1,limit:0}).mockResolvedValueOnce(null);
  await draw(session);
  expect(host.textContent).toContain("暂时无法加载");
  session.resume();
  expect(input.summary).toHaveBeenCalledTimes(1);
  await act(async () => session.invalidate());
  expect(host.textContent).toContain("暂无用量数据");
  await act(async () => session.invalidate());
  expect(host.textContent).toContain("累计已用 0");
});

it("keeps cached reads across navigation and defers invalidation until visible and authorized", async () => {
  const input = source(), session = createUsageSession(input);
  await draw(session);
  await click(".usage-card button");
  act(() => root.render(null));
  await draw(session);
  expect(dialog()).toBeNull();
  expect(input.summary).toHaveBeenCalledTimes(1);
  act(() => root.render(null));
  await act(async () => session.invalidate());
  input.canRead.mockReturnValue(false);
  await draw(session);
  expect(input.summary).toHaveBeenCalledTimes(1);
  input.canRead.mockReturnValue(true);
  await act(async () => { session.resume(); session.resume(); });
  expect(input.summary).toHaveBeenCalledTimes(2);
  expect(input.breakdown).toHaveBeenCalledTimes(1);
  await act(async () => { session.invalidate(); session.invalidate(); });
  expect(input.summary).toHaveBeenCalledTimes(3);
  act(() => session.revoke());
  await draw(session);
  expect(host.childElementCount).toBe(0);
  expect(input.summary).toHaveBeenCalledTimes(3);
});
