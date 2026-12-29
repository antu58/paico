const { spawn } = require("node:child_process");
const { resolve } = require("node:path");
const electron = require("electron");
const cwd = resolve(__dirname, "..");
const dev = process.argv.includes("dev");
let vite, child;
const host = "http://127.0.0.1:5175";
function cleanup() {
  vite?.kill();
  child?.kill();
}
process.on("SIGINT", () => {
  cleanup();
  process.exit(130);
});
process.on("SIGTERM", () => {
  cleanup();
  process.exit(143);
});
async function main() {
  if (dev) {
    const { loadServerSettings } = require("../dist/server-settings");
    const { baseUrl, clientId } = loadServerSettings(false);
    const cli = process.env.npm_execpath;
    vite = spawn(
      cli ? process.execPath : "npm",
      [
        ...(cli ? [cli] : []),
        "--prefix",
        resolve(cwd, "../web"),
        "run",
        "dev",
        "--",
        "--port",
        "5175",
        "--strictPort",
      ],
      { stdio: "inherit", windowsHide: true, env: { ...process.env, VITE_GATEWAY_URL: baseUrl, VITE_OIDC_CLIENT_ID: clientId } },
    );
    for (let i = 0; i < 100; i++) {
      try {
        const r = await fetch(host);
        if (r.ok) break;
      } catch {}
      if (i === 99) throw Error("Web dev server unavailable");
      await new Promise((r) => setTimeout(r, 150));
    }
  }
  child = spawn(electron, [cwd], {
    stdio: "inherit", windowsHide: true,
    env: { ...process.env, ...(dev ? { SKIFF_WEB_URL: host } : {}) },
  });
  child.on("exit", (code) => {
    vite?.kill();
    process.exitCode = code || 0;
  });
}
main().catch((error) => {
  console.error(error);
  cleanup();
  process.exitCode = 1;
});
