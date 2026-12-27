// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { UpdateState } from "../update-state";
import { NotificationCenter } from "./NotificationCenter";
import { ToastProvider } from "./Toast";

const bridge = vi.hoisted(() => ({
  installUpdate: vi.fn(async () => {}), dismissUpdate: vi.fn(async () => {}),
  updateState: async () => ({beta:false,status:"idle"}),
  onUpdate: vi.fn((_listener: (state: UpdateState, open?: boolean) => void) => () => {}),
}));
vi.mock("../desktop", () => ({ desktop: bridge }));

it("opens from a native notification, counts the release and shows progress, retry and forced updates", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  function Center() {
    const [open,setOpen] = useState(false);
    return <NotificationCenter open={open} setOpen={setOpen} lang="en" notifications={[]} deletingBots={new Set()} action={vi.fn()}/>;
  }
  try {
    await act(async () => root.render(<ToastProvider lang="en"><Center/></ToastProvider>));
    const publish = bridge.onUpdate.mock.calls[0][0];
    const release = {channel:"beta" as const, id:"r12", label:"1.0.2 (12)", forced:false, notes:"Faster startup"};
    const available: UpdateState = {beta:true, status:"available", release};
    const card = () => document.querySelector<HTMLElement>(".app-update")!;
    const click = (label: string) => act(() => [...card().querySelectorAll("button")].find(b => b.textContent === label)!.click());
    act(() => publish(available, true));
    expect(host.querySelector(".notification-trigger")?.getAttribute("aria-description")).toBe("1 pending notifications");
    expect(card().textContent).toContain("Version 1.0.2 (12) available · Beta");
    expect(card().textContent).toContain("Faster startup");
    click("Dismiss");
    expect(bridge.dismissUpdate).toHaveBeenCalledWith("r12");
    click("Update and restart");
    expect(bridge.installUpdate).toHaveBeenCalledWith("r12");
    act(() => publish({...available, status:"downloading", progress:63}));
    expect(card().querySelector("progress")?.value).toBe(63);
    expect(card().querySelector("button")).toBeNull();
    act(() => publish({...available, status:"verifying"}));
    expect(card().textContent).toContain("Verifying");
    act(() => publish({...available, status:"error", error:"readonly", release:{...release, forced:true}}));
    expect(card().textContent).toContain("Show download");
    expect(card().textContent).not.toContain("Dismiss");
    click("Retry");
    expect(bridge.installUpdate).toHaveBeenCalledTimes(2);
    act(() => publish({...available, status:"installing"}));
    expect(card().textContent).toContain("restarting");
    act(() => publish({beta:true,status:"available",manual:{...release,channel:"stable"},origin:"https://updates.invalid"}));
    expect(card().textContent).toContain(" · Stable");
    expect(card().textContent).toContain("Open download page");
    expect(card().textContent).not.toContain("Update and restart");
    act(() => publish({beta:true, status:"idle"}));
    expect(host.querySelector(".notification-dot")).toBeNull();
  } finally {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  }
});
