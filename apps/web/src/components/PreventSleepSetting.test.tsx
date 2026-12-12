// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PreventSleepSetting } from "./PreventSleepSetting";
import type { PowerSaveState } from "../desktop";

const mock = vi.hoisted(() => ({ desktop: undefined as unknown }));
vi.mock("../desktop", () => ({ get desktop() { return mock.desktop; } }));

let host: HTMLDivElement;
let root: Root;
let listeners: Set<(state: PowerSaveState) => void>;
let state: PowerSaveState;
const push = (enabled: boolean) => {
  state = { preventSleep: enabled };
  for (const listener of listeners) listener(state);
};
function bridge() {
  return {
    isDesktop: true,
    powerSettings: vi.fn(async () => state),
    setPreventSleep: vi.fn(async (value: boolean) => {
      push(value);
      return state;
    }),
    onPowerSettingsChanged: vi.fn((listener: (state: PowerSaveState) => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    }),
  };
}
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  listeners = new Set();
  state = { preventSleep: false };
  mock.desktop = undefined;
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  expect(listeners.size).toBe(0);
});
const switches = () => Array.from(host.querySelectorAll<HTMLButtonElement>('[role="switch"]'));

describe("desktop-only power setting", () => {
  it("renders nothing in a pure browser or an older shell without power IPC", async () => {
    await act(async () => root.render(<><PreventSleepSetting lang="zh" /><PreventSleepSetting lang="en" compact /></>));
    expect(host.childElementCount).toBe(0);
    mock.desktop = { isDesktop: true };
    await act(async () => root.render(<PreventSleepSetting lang="zh" />));
    expect(host.childElementCount).toBe(0);
  });

  it("synchronizes renderer, tray events and both UI entry points; localizes labels and status", async () => {
    const desktop = bridge();
    mock.desktop = desktop;
    await act(async () => root.render(<><PreventSleepSetting lang="zh" /><PreventSleepSetting lang="en" compact /></>));
    expect(switches()).toHaveLength(2);
    expect(host.textContent).toContain("保持设备在线，允许息屏");
    expect(host.textContent).toContain("已关闭");
    expect(switches()[1].title).toContain("display may still sleep");
    expect(switches().map((node) => node.getAttribute("aria-checked"))).toEqual(["false", "false"]);
    expect(host.querySelector("[style]")).toBeNull();

    await act(async () => switches()[0].click());
    expect(desktop.setPreventSleep).toHaveBeenCalledWith(true);
    expect(switches().map((node) => node.getAttribute("aria-checked"))).toEqual(["true", "true"]);
    expect(host.textContent).toContain("开启中");
    expect(host.textContent).toContain("On");

    act(() => push(false)); // Tray side changes effective state without a reload.
    expect(switches().map((node) => node.getAttribute("aria-checked"))).toEqual(["false", "false"]);
    await act(async () => switches()[1].click());
    expect(desktop.setPreventSleep).toHaveBeenLastCalledWith(true);
    expect(switches().map((node) => node.getAttribute("aria-checked"))).toEqual(["true", "true"]);
  });

  it("keeps newer pushed state when initial read completes late", async () => {
    const desktop = bridge();
    let finish!: (value: PowerSaveState) => void;
    desktop.powerSettings.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    mock.desktop = desktop;
    await act(async () => root.render(<PreventSleepSetting lang="zh" />));
    expect(switches()[0].disabled).toBe(true);
    act(() => push(true));
    await act(async () => finish({ preventSleep: false }));
    expect(switches()[0].getAttribute("aria-checked")).toBe("true");
  });
});
