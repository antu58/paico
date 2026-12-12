import { execFile, type ChildProcess } from "node:child_process";
import { randomUUID } from "node:crypto";
import { join } from "node:path";

export type SkillCacheStats = {
  bytes: number;
  versions: number;
  protectedVersions: number;
  skippedVersions: number;
  skippedNodes: number;
};
export type SkillCacheResult = SkillCacheStats & {
  releasedBytes: number;
  clearedVersions: number;
};

const fields = ["bytes", "versions", "protectedVersions", "skippedVersions", "skippedNodes", "releasedBytes", "clearedVersions"] as const;
function decodeResult(value: unknown): SkillCacheResult {
  if (!value || typeof value !== "object") throw Error("Invalid skill cache result");
  const result = value as SkillCacheResult;
  if (!fields.every(key => Number.isSafeInteger(result[key]) && result[key] >= 0) ||
      result.protectedVersions + result.skippedVersions > result.versions) throw Error("Invalid skill cache result");
  return Object.fromEntries(fields.map(key => [key, result[key]])) as SkillCacheResult;
}

// The runner owns the cache contract and its live reference locks. Never
// fall back to filesystem cleanup if a running (possibly older) runner fails
// to respond. The offline CLI has no credentials and uses OS-level node locks.
export class SkillCacheControl {
  private pending = new WeakMap<ChildProcess, { id: string; receive: (value: unknown, failed: boolean) => void }>();

  receiveLine(child: ChildProcess, line: string): boolean {
    const prefix = "SKIFF_CACHE_RESULT ";
    if (!line.startsWith(prefix)) return false;
    const request = this.pending.get(child);
    if (!request) return true;
    try {
      const response = JSON.parse(line.slice(prefix.length));
      if (response.id === request.id) request.receive(response.result, response.failed !== false);
    } catch { /* Ignore non-protocol process output. */ }
    return true;
  }

  run(binary: string, userData: string, runner: ChildProcess | null, clear: boolean): Promise<SkillCacheResult> {
    if (!runner) {
      const args = ["-skill-cache-root", join(userData, "node-state")];
      if (clear) args.push("-skill-cache-clear");
      return new Promise((resolve, reject) => {
        execFile(binary, args, { env: { SystemRoot: process.env.SystemRoot }, timeout: 60000, maxBuffer: 65536, windowsHide: true }, (error, stdout) => {
          try {
            if (error) throw error;
            resolve(decodeResult(JSON.parse(stdout)));
          } catch { reject(Error("Could not inspect local skill cache")); }
        });
      });
    }
    return new Promise((resolve, reject) => {
      if (!runner.stdin?.writable || runner.exitCode !== null || runner.signalCode !== null || this.pending.has(runner)) {
        reject(Error("Local skill cache is unavailable"));
        return;
      }
      const id = randomUUID().replaceAll("-", "");
      const finish = (value?: unknown, failed = true) => {
        if (this.pending.get(runner)?.id !== id) return;
        this.pending.delete(runner);
        clearTimeout(timer);
        runner.off("exit", stopped);
        runner.off("error", stopped);
        try {
          if (failed) throw Error();
          resolve(decodeResult(value));
        } catch { reject(Error("Could not inspect local skill cache")); }
      };
      const stopped = () => finish();
      const timer = setTimeout(stopped, clear ? 60000 : 15000);
      this.pending.set(runner, { id, receive: finish });
      runner.once("exit", stopped);
      runner.once("error", stopped);
      try {
        runner.stdin.write(JSON.stringify({ cache_id: id, cache_action: clear ? "clear" : "stats" }) + "\n", error => { if (error) stopped(); });
      } catch { stopped(); }
    });
  }
}
