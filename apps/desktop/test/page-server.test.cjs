const { test } = require("node:test");
const assert = require("node:assert/strict");
const { once } = require("node:events");
const { mkdirSync, mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { createServer } = require("node:http");
const { tmpdir } = require("node:os");
const { join, win32 } = require("node:path");
const { createPageServer, resolveWebFile } = require("../dist/page-server");

test("packaged Windows pages resolve URL paths within resources\\web", () => {
  const root = "C:\\PaiCo\\resources\\web";
  assert.equal(resolveWebFile(root, "/", win32), root + "\\index.html");
  assert.equal(resolveWebFile(root, "/assets/app.js", win32), root + "\\assets\\app.js");
  assert.equal(resolveWebFile(root, "/../web-old/app.js", win32), undefined);
  assert.equal(resolveWebFile(root, "/..\\skiff-build-config.json", win32), undefined);
});

test("page server reuses its loopback origin and relays only same-origin requests to the current gateway", async (t) => {
  const webRoot = mkdtempSync(join(tmpdir(), "paico-page-"));
  t.after(() => rmSync(webRoot, { recursive: true, force: true }));
  writeFileSync(join(webRoot, "index.html"), "<title>PaiCo</title>");

  const requests = [];
  async function gateway(label) {
    const server = createServer((req, res) => {
      requests.push([label, req.url, req.headers.origin]);
      res.end(label);
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    t.after(() => server.close());
    return `http://127.0.0.1:${server.address().port}`;
  }
  const first = await gateway("first");
  const second = await gateway("second");
  let current = first;
  const page = createPageServer({ webRoot, packaged: true, gateway: () => current, proxyFor: async () => undefined });
  t.after(() => page.close());
  const url = await page.pageURL();
  assert.equal(await page.pageURL(), url);
  assert.equal(new URL(url).hostname, "127.0.0.1");
  const index = await fetch(url);
  assert.match(index.headers.get("content-security-policy"), /frame-ancestors 'none'/);
  assert.equal(await index.text(), "<title>PaiCo</title>");

  assert.match(index.headers.get("content-security-policy"), /script-src 'self';/);
  mkdirSync(join(webRoot, "jelly-avatar"));
  writeFileSync(join(webRoot, "jelly-avatar", "editor.html"), "<title>Editor</title>");
  const editor = await fetch(url + "jelly-avatar/editor.html");
  const policy = editor.headers.get("content-security-policy");
  assert.match(policy, /default-src 'none';/);
  assert.match(policy, /frame-ancestors 'self'; sandbox allow-scripts$/);
  assert.match(policy, /script-src 'unsafe-inline';/);

  mkdirSync(join(webRoot, "assets"));
  writeFileSync(join(webRoot, "assets", "artifact.html"), "<title>Canvas</title>");
  const canvas = await fetch(url + "assets/artifact.html");
  const sandbox = canvas.headers.get("content-security-policy");
  assert.match(sandbox, /default-src 'none';/);
  assert.match(sandbox, /sandbox allow-scripts$/);
  assert.doesNotMatch(sandbox, /allow-same-origin|allow-forms|allow-popups/);

  const api = url + "api/v1/workspace?cursor=1";
  const headers = { origin: new URL(url).origin };
  assert.equal((await fetch(api, { headers: { origin: "https://other.example" } })).status, 403);
  assert.equal(await (await fetch(api, { headers })).text(), "first");
  current = second;
  assert.equal(await (await fetch(api, { headers })).text(), "second");
  assert.deepEqual(requests, [
    ["first", "/api/v1/workspace?cursor=1", first],
    ["second", "/api/v1/workspace?cursor=1", second],
  ]);
});

test("invite activation and account routes preserve credentials, response and retry delay", async t => {
  const server = createServer((req, res) => {
    assert.equal(req.headers.authorization, "Bearer fixture");
    assert.equal(req.headers.cookie, "session=fixture");
    res.writeHead(429, { "Retry-After": "17" });
    res.end(req.method + " " + req.url);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => server.close());
  const webRoot = mkdtempSync(join(tmpdir(), "paico-invite-"));
  t.after(() => rmSync(webRoot, {recursive:true, force:true}));
  writeFileSync(join(webRoot, "index.html"), "");
  const page = createPageServer({ webRoot, packaged: true,
    gateway: () => "http://127.0.0.1:" + server.address().port, proxyFor: async () => undefined });
  t.after(() => page.close());
  const url = await page.pageURL();
  const headers = { origin: new URL(url).origin, authorization: "Bearer fixture", cookie: "session=fixture" };
  for (const path of ["login/activate", "identity-api/api/me/invite-code", "api/me/invite-code"]) {
    const response = await fetch(url + path, { method: "POST", headers });
    assert.equal(response.status, 429);
    assert.equal(response.headers.get("Retry-After"), "17");
    assert.equal(await response.text(), "POST /" + path);
  }
});

test("the desktop notification relay propagates a truncated stream after ready", async t => {
  let upstream;
  const server = createServer((req, res) => {
    upstream = res;
    res.writeHead(200, {"Content-Type": "text/event-stream"});
    res.write("event: ready\ndata: {}\n\n");
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => server.close());
  const page = createPageServer({ webRoot: join(__dirname, "../../web"), packaged: true,
    gateway: () => "http://127.0.0.1:" + server.address().port, proxyFor: async () => undefined });
  t.after(() => page.close());
  const signal = AbortSignal.timeout(3000);
  const response = await fetch(await page.pageURL() + "notifications/stream", {signal});
  const reader = response.body.getReader();
  assert.match(new TextDecoder().decode((await reader.read()).value), /event: ready/);
  upstream.destroy();
  await assert.rejects(reader.read(), TypeError);
  assert.equal(signal.aborted, false);
});
