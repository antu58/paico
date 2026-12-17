const { execFileSync } = require("node:child_process");
const { existsSync } = require("node:fs");
const { join, resolve } = require("node:path");

const desktop = resolve(__dirname, "..");
const root = resolve(desktop, "../..");
const web = join(root, "apps/web");

// Invoke npm's JS entry point directly: npm.cmd needs a shell on Windows.
function npm(args, cwd, env = process.env) {
  const cli = process.env.npm_execpath;
  execFileSync(cli ? process.execPath : "npm", cli ? [cli, ...args] : args, {
    cwd, env, stdio: "inherit",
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

module.exports = { desktop, root, web, npm, buildDesktop };
