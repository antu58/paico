import { readFileSync } from "node:fs";
import { patchDesktopSettings } from "./desktop-settings";

export type PowerSaveState = { preventSleep: boolean };
type Blocker = {
  start(type: "prevent-app-suspension"): number;
  stop(id: number): void;
  isStarted(id: number): boolean;
};

// Local-only preference. The blocker itself is always scoped to this process.
export class PowerSaveManager {
  private blockerId: number | undefined;
  private disposed = false;
  private readonly listeners = new Set<(state: PowerSaveState) => void>();

  constructor(private readonly path: string, private readonly blocker: Blocker) {
    let enabled = false;
    try {
      enabled = JSON.parse(readFileSync(path, "utf8"))?.preventSleep === true;
    } catch {
      // First launch or invalid settings: default to off.
    }
    if (enabled) this.acquire();
  }

  state(): PowerSaveState {
    return {
      preventSleep: this.blockerId !== undefined && this.blocker.isStarted(this.blockerId),
    };
  }

  private acquire() {
    if (!this.state().preventSleep)
      this.blockerId = this.blocker.start("prevent-app-suspension");
  }

  private release() {
    if (this.blockerId !== undefined) {
      if (this.blocker.isStarted(this.blockerId)) this.blocker.stop(this.blockerId);
      this.blockerId = undefined;
    }
  }

  private persist(preventSleep: boolean) {
    patchDesktopSettings(this.path, {preventSleep});
  }

  setPreventSleep(value: unknown): PowerSaveState {
    if (typeof value !== "boolean") throw Error("Invalid preventSleep setting");
    if (this.disposed) throw Error("Power settings are closed");
    if (this.state().preventSleep === value) return this.state();

    if (value) {
      this.acquire();
      try {
        this.persist(true);
      } catch (error) {
        this.release();
        throw error;
      }
    } else {
      this.persist(false);
      this.release();
    }
    const state = this.state();
    for (const listener of this.listeners) listener(state);
    return state;
  }

  subscribe(listener: (state: PowerSaveState) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  dispose() {
    this.release();
    this.disposed = true;
    this.listeners.clear();
  }
}

// A fresh template always reflects the same effective state exposed by IPC.
export function preventSleepMenuItem(
  manager: PowerSaveManager,
  locale: string,
  onError: (error: unknown) => void,
) {
  return {
    label: locale.toLowerCase().startsWith("zh") ? "防止电脑休眠" : "Prevent Computer Sleep",
    type: "checkbox" as const,
    checked: manager.state().preventSleep,
    click: () => {
      try {
        manager.setPreventSleep(!manager.state().preventSleep);
      } catch (error) {
        onError(error);
      }
    },
  };
}
