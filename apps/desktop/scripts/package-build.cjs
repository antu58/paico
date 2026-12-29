const { execFileSync } = require("node:child_process");
const { existsSync, mkdirSync, copyFileSync } = require("node:fs");
const { join, resolve } = require("node:path");

const desktop = resolve(__dirname, "..");
const root = resolve(desktop, "../..");
const web = join(root, "apps/web");

// Invoke npm's JS entry point directly: npm.cmd needs a shell on Windows.
function npm(args, cwd, env = process.env) {
  const cli = process.env.npm_execpath;
  execFileSync(cli ? process.execPath : "npm", cli ? [cli, ...args] : args, {
    cwd, env, stdio: "inherit", windowsHide: true,
  });
}

function buildDesktop() {
  npm(["run", "build"], desktop);
  const { loadBuildConfig } = require("../dist/server-settings");
  const config = loadBuildConfig(false);
  const { gateway_origin: baseUrl, oidc_client_id: clientId } = config;
  if (!existsSync(join(web, "node_modules/.bin/vite"))) npm(["ci"], web);
  // The loopback relay serves a fresh remote build with the same gateway as main.
  npm(["run", "build"], web, {
    ...process.env,
    VITE_MODE: "remote",
    VITE_API_BASE: "/",
    VITE_BASE_PATH: "/",
    VITE_GATEWAY_URL: baseUrl,
    VITE_OIDC_CLIENT_ID: clientId,
    VITE_OIDC_REDIRECT_URI: baseUrl + "/skiff/callback",
    VITE_OIDC_RESOURCE: baseUrl + "/api/skiff",
  });
  return config;
}

// Run the staged entrypoint with its public tool contracts.
function bundleHost(resources, windows = false, nodeSource = process.execPath) {
  const dir = join(resources, "runtime/bot-runtime");
  mkdirSync(join(dir, "actions"), { recursive: true });
  copyFileSync(join(root, "runtime/bot-runtime/actions/catalog.json"), join(dir, "actions/catalog.json"));
  const entry = join(dir, "host.mjs");
  copyFileSync(join(root, "runtime/bot-runtime/host.mjs"), entry);
  for (const file of ["public.mjs", "host-context.mjs"]) copyFileSync(join(root, "runtime/bot-runtime", file), join(dir, file));
  const runtime = join(root, "runtime/bot-runtime");
  npm(["ci", "--include=dev", "--ignore-scripts", "--no-audit", "--no-fund"], runtime);
  execFileSync(process.execPath, ["bundle-web.mjs", join(dir, "web")], { cwd: runtime, windowsHide: true });
  const node = join(resources, windows ? "node.exe" : "node");
  if (windows) {
    // Windows x64 packages can also be assembled on macOS.
    execFileSync(process.platform === "win32" ? "python" : "python3", ["-I", "-c", `
import hashlib, pathlib, sys, urllib.request
with urllib.request.urlopen("https://nodejs.org/dist/v24.24.0/win-x64/node.exe", timeout=120) as response:
    data = response.read()
if hashlib.sha256(data).hexdigest() != "48d1892809ac34d21aed7b21b3fbf6d6a4273b34a6637215e02f2d8fcefcb38e":
    raise ValueError("Windows Node 24 checksum mismatch")
pathlib.Path(sys.argv[1]).write_bytes(data)
`, node], { windowsHide: true });
  } else {
    copyFileSync(nodeSource, node);
  }
  const runner = nodeSource !== process.execPath || (windows && process.platform !== "win32") ? process.execPath : node;
  execFileSync(runner, [entry, "--check"], { windowsHide: true });
  if (!JSON.parse(execFileSync(runner, [join(dir, "web/managed.mjs")], { input: "{}", env: {}, windowsHide: true })).ok)
    throw Error("Pi 联网扩展加载失败");
  return node;
}

module.exports = { desktop, root, web, npm, buildDesktop, bundleHost };
