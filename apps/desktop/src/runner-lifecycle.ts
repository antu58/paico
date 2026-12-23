import type { ChildProcess } from "node:child_process";

// Wait for the child to actually exit before reconfiguring or quitting.
// Escalate only the process started by this application.
export function terminateChild(
  child: ChildProcess,
  graceMs = 3000,
  killMs = 1500,
): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null)
    return Promise.resolve();
  return new Promise((resolve, reject) => {
    let grace: ReturnType<typeof setTimeout> | undefined;
    let deadline: ReturnType<typeof setTimeout> | undefined;
    const finish = (error?: Error) => {
      clearTimeout(grace);
      clearTimeout(deadline);
      child.removeListener("exit", exited);
      child.removeListener("error", failed);
      if (error) reject(error);
      else resolve();
    };
    const exited = () => finish();
    const failed = (error: Error) => finish(error);
    child.once("exit", exited);
    child.once("error", failed);
    grace = setTimeout(() => {
      try {
        child.kill("SIGKILL");
      } catch (error) {
        finish(error instanceof Error ? error : new Error(String(error)));
        return;
      }
      deadline = setTimeout(
        () => finish(new Error("node-runner 未在停止期限内退出")),
        killMs,
      );
    }, graceMs);
    try {
      // Windows SIGTERM bypasses Go cleanup; EOF cancels the runner context.
      if (process.platform === "win32" && child.stdin?.writable) child.stdin.end();
      else child.kill("SIGTERM");
    } catch (error) {
      finish(error instanceof Error ? error : new Error(String(error)));
    }
  });
}
