const { test } = require("node:test");
const assert = require("node:assert/strict");
const { execFile } = require("node:child_process");
const { createServer } = require("node:http");
const { join } = require("node:path");
const { promisify } = require("node:util");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");

test("real Electron bridges account token renewal and private toolbox status only to the trusted renderer", async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const exchanges = [], profileRequests = [];
  const gateway = createServer(async (request, response) => {
    if (request.url === "/api/obsolete") return response.writeHead(426).end();
    if (request.url === "/oauth2/token" && request.method === "POST") {
      let form = "";
      for await (const chunk of request) form += chunk;
      exchanges.push(Object.fromEntries(new URLSearchParams(form)));
      const index = exchanges.length;
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify({
        access_token: "account-" + index, refresh_token: "refresh-" + index,
        token_type: "Bearer", scope: "account:read account:write", expires_in: 900,
      }));
    } else if (request.url === "/identity-api/api/me" && request.method === "GET") {
      profileRequests.push({ authorization: request.headers.authorization, origin: request.headers.origin });
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end('{"name":"Fixture User"}');
    } else if (request.url === "/api/logout" && request.method === "POST") {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end('{"status":"revoked"}');
    } else {
      response.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      response.end("<!doctype html><title>Account and agent IPC fixture</title>");
    }
  });
  try {
    await new Promise((resolve, reject) => {
      gateway.once("error", reject);
      gateway.listen(0, "127.0.0.1", resolve);
    });
    const origin = "http://127.0.0.1:" + gateway.address().port;
    const env = {
      ...process.env,
      SKIFF_WEB_URL: origin,
      SKIFF_GATEWAY_URL: origin,
      SKIFF_OIDC_CLIENT_ID: "skiff-local-cli",
      SKIFF_RUNNER_BINARY: join(profile, "fixture-runner"),
    };
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require("electron"), [
      join(__dirname, "account-agent-ipc.fixture.cjs"),
      "--user-data-dir=" + profile,
      "--use-mock-keychain","--disable-gpu",
    ], { env, timeout: 30000, killSignal: "SIGKILL" });
    assert.deepEqual(exchanges, [0, 1].map(index => ({
      grant_type: "refresh_token",
      client_id: "skiff-local-cli",
      refresh_token: "refresh-" + index,
      resource: origin + "/api/me",
      scope: "account:read account:write",
    })));
    assert.deepEqual(profileRequests, [{ authorization: "Bearer account-2", origin }]);
  } finally {
    await new Promise(resolve => gateway.close(resolve));
    cleanup();
  }
});
