import type { BrowserWindow, IpcMainEvent, PowerMonitor, SystemPreferences } from "electron";

// Attach before the first show. On macOS show/hide reflect AppKit occlusion:
// a window opened behind the lock screen can report isVisible() and a visible
// document without ever having been exposed. Neither focus nor restore proves it.
export function watchPortraitVisibility(
  win: BrowserWindow, origin: string, power: PowerMonitor, mac?: SystemPreferences,
) {
  const page = win.webContents, ipc = page.ipc;
  const channel = "skiff:portrait-visibility";
  let exposed = false, minimized = false, suspended = false, screensAsleep = false;
  // A positive lock snapshot blocks startup (Windows); Mac can report "idle"
  // even at the lock screen, so it must still wait for actual exposure.
  let locked = power.getSystemIdleState(60) === "locked";
  function publish() {
    if (page.isDestroyed() || new URL(page.getURL() || "about:blank").origin !== origin) return;
    // Mac isVisible() is not a reliable proxy for NSWindowOcclusionStateVisible.
    const visible = exposed && !minimized && !win.isMinimized() && (mac !== undefined || win.isVisible());
    page.send(channel, visible && !locked && !suspended && !screensAsleep);
  }
  const hide = () => { exposed = false; publish(); };
  win.on("hide", hide);
  win.on("close", hide); // close to tray may not generate another hide
  win.on("show", () => { exposed = true; publish(); });
  win.on("minimize", () => {
    minimized = true;
    if (mac) exposed = false;
    publish();
  });
  win.on("restore", () => {
    minimized = false;
    if (!mac) exposed = win.isVisible();
    publish();
  });
  // A mount can follow the last window event by any amount of time. Return
  // the snapshot and subsequent changes on one ordered channel.
  const snapshot = (event: IpcMainEvent) => {
    if (!page.isDestroyed() && event.senderFrame === page.mainFrame) publish();
  };
  ipc.on(channel, snapshot);

  const lock = () => { locked = true; publish(); };
  const unlock = () => { locked = false; publish(); };
  const sleep = () => { suspended = true; publish(); };
  const wake = () => { suspended = false; publish(); };
  power.on("lock-screen", lock);
  power.on("unlock-screen", unlock);
  power.on("suspend", sleep);
  power.on("resume", wake);
  const sleepId = mac?.subscribeWorkspaceNotification("NSWorkspaceScreensDidSleepNotification", () => {
    screensAsleep = true;
    publish();
  });
  const wakeId = mac?.subscribeWorkspaceNotification("NSWorkspaceScreensDidWakeNotification", () => {
    screensAsleep = false;
    publish();
  });
  win.once("closed", () => {
    ipc.off(channel, snapshot);
    power.off("lock-screen", lock);
    power.off("unlock-screen", unlock);
    power.off("suspend", sleep);
    power.off("resume", wake);
    if (sleepId !== undefined) mac?.unsubscribeWorkspaceNotification(sleepId);
    if (wakeId !== undefined) mac?.unsubscribeWorkspaceNotification(wakeId);
  });
}
