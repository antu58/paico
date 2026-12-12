const { test } = require("node:test");
const assert = require("node:assert/strict");
const { EventEmitter } = require("node:events");
const { terminateChild } = require("../dist/runner-lifecycle.js");
function child(onKill) {
  const c = new EventEmitter();
  c.exitCode = null;
  c.signalCode = null;
  c.signals = [];
  c.kill = (signal) => {
    c.signals.push(signal);
    onKill(c, signal);
    return true;
  };
  return c;
}
test("waits until graceful shutdown exits and clears listeners", async () => {
  const c = child((c, signal) =>
    queueMicrotask(() => c.emit("exit", null, signal)),
  );
  await terminateChild(c, 10, 10);
  assert.deepEqual(c.signals, ["SIGTERM"]);
  assert.equal(c.listenerCount("exit"), 0);
  assert.equal(c.listenerCount("error"), 0);
});
test("escalates only after grace period and waits for actual exit", async () => {
  const c = child((c, signal) => {
    if (signal === "SIGKILL")
      queueMicrotask(() => c.emit("exit", null, signal));
  });
  await terminateChild(c, 10, 10);
  assert.deepEqual(c.signals, ["SIGTERM", "SIGKILL"]);
  assert.equal(c.listenerCount("exit"), 0);
});
test("rejects a child that does not exit even after forced stop", async () => {
  const c = child(() => {});
  await assert.rejects(terminateChild(c, 5, 5), /停止期限/);
  assert.equal(c.listenerCount("exit"), 0);
  assert.equal(c.listenerCount("error"), 0);
});
test("does not signal an already exited process", async () => {
  const c = child(() => {});
  c.exitCode = 0;
  await terminateChild(c);
  assert.deepEqual(c.signals, []);
});

test(
  "reaps a real uncooperative child without an orphan",
  { skip: process.platform === "win32" },
  async () => {
    const { spawn } = require("node:child_process");
    const { once } = require("node:events");
    const processUnderTest = spawn(
      process.execPath,
      [
        "-e",
        "process.on('SIGTERM',()=>{});console.log('ready');setInterval(()=>{},1000)",
      ],
      { stdio: ["ignore", "pipe", "ignore"] },
    );
    try {
      await once(processUnderTest.stdout, "data");
      await terminateChild(processUnderTest, 30, 1500);
      assert.equal(processUnderTest.signalCode, "SIGKILL");
      assert.throws(() => process.kill(processUnderTest.pid, 0), {
        code: "ESRCH",
      });
    } finally {
      if (
        processUnderTest.exitCode === null &&
        processUnderTest.signalCode === null
      )
        processUnderTest.kill("SIGKILL");
    }
  },
);
