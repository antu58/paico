const { test } = require("node:test");
const { execFileSync } = require("node:child_process");
const { join } = require("node:path");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");

test("real Electron loads through normalized HTTP/SOCKS proxies and direct mode", () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  try {
    const env = { ...process.env };
    delete env.ELECTRON_RUN_AS_NODE;
    execFileSync(require("electron"), [
      join(__dirname, "proxy-electron.fixture.cjs"),
      "--user-data-dir=" + profile,
      "--disable-gpu",
    ], { env, timeout: 30000, stdio: "pipe" });
  } finally {
    cleanup();
  }
});
