const { test } = require("node:test");
const assert = require("node:assert/strict");
const { once } = require("node:events");
const { mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { createServer } = require("node:http");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { createPageServer } = require("../dist/page-server");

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
