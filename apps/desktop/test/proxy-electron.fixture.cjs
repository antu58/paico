// Run under Electron, not Node. No system proxy or external server required.
const { app, BrowserWindow, session } = require("electron");
const assert = require("node:assert/strict");
const { createServer: httpServer } = require("node:http");
const { createServer: tcpServer, connect } = require("node:net");
const { realpathSync } = require("node:fs");
const { toElectronProxyRules } = require("../dist/server-settings");
const { assertIsolatedDesktopUserData } = require("./auth-session-harness.cjs");

const profile = process.argv.find(arg => arg.startsWith("--user-data-dir="))?.split("=").slice(1).join("=");
if (!profile) throw Error("An isolated --user-data-dir is required");
assertIsolatedDesktopUserData(profile);
app.setPath("userData", profile);
app.setPath("sessionData", profile);

const host = "proxy-test.invalid";
const listen = server => new Promise((resolve, reject) => {
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => resolve(server.address().port));
});
const page = (text, res) => res.writeHead(200, { "Content-Type": "text/html" }).end(`<body>${text}</body>`);

async function main() {
  assert.equal(realpathSync(app.getPath("userData")), realpathSync(profile));
  const origin = httpServer((_req, res) => page("local origin", res));
  const originPort = await listen(origin);
  const target = `http://${host}:${originPort}/authorize`;
  let httpHits = 0, socksHits = 0;
  const httpProxy = httpServer((req, res) => {
    if (req.url === target) httpHits++;
    page("HTTP proxy", res);
  });
  const httpPort = await listen(httpProxy);

  // Minimal SOCKS5 fixture accepting only the local test origin. Chromium must
  // negotiate a SOCKS5 connection and pass the target hostname to it.
  const socksProxy = tcpServer(socket => {
    let greeting = true, buffer = Buffer.alloc(0);
    socket.on("error", () => socket.destroy());
    function handshake(chunk) {
      buffer = Buffer.concat([buffer, chunk]);
      if (greeting) {
        if (buffer.length < 2 || buffer.length < 2 + buffer[1]) return;
        assert.equal(buffer[0], 5);
        socket.write(Buffer.from([5, 0])); // no authentication
        buffer = buffer.subarray(2 + buffer[1]);
        greeting = false;
      }
      if (buffer.length < 5 || buffer.length < 7 + buffer[4]) return;
      assert.deepEqual([...buffer.subarray(0, 4)], [5, 1, 0, 3]);
      const end = 5 + buffer[4];
      assert.equal(buffer.subarray(5, end).toString(), host);
      assert.equal(buffer.readUInt16BE(end), originPort);
      socksHits++;
      socket.removeListener("data", handshake);
      const upstream = connect(originPort, "127.0.0.1", () => {
        socket.write(Buffer.from([5, 0, 0, 1, 127, 0, 0, 1, 0, 0]));
        socket.pipe(upstream).pipe(socket);
      });
      upstream.on("error", () => socket.destroy());
      socket.once("close", () => upstream.destroy());
    }
    socket.on("data", handshake);
  });
  const socksPort = await listen(socksProxy);

  async function load(partition, config, url, expectedProxy, expectedBody) {
    const ses = session.fromPartition(partition);
    await ses.setProxy(config);
    await ses.forceReloadProxyConfig();
    assert.equal(await ses.resolveProxy(url), expectedProxy);
    const win = new BrowserWindow({ show: false, webPreferences: { session: ses } });
    try {
      // loadURL rejects on ERR_NO_SUPPORTED_PROXIES (-336) or any other load failure.
      await win.loadURL(url);
      assert.equal(await win.webContents.executeJavaScript("document.body.textContent"), expectedBody);
    } finally {
      win.destroy();
    }
  }

  await load("persist:http-proxy-test", {
    mode: "fixed_servers",
    proxyRules: toElectronProxyRules(`http://127.0.0.1:${httpPort}/`),
  }, target, `PROXY 127.0.0.1:${httpPort}`, "HTTP proxy");
  assert.equal(httpHits, 1);
  await load("persist:socks-proxy-test", {
    mode: "fixed_servers",
    proxyRules: toElectronProxyRules(`socks5h://127.0.0.1:${socksPort}/`),
  }, target, `SOCKS5 127.0.0.1:${socksPort}`, "local origin");
  assert.ok(socksHits > 0);
  await load("persist:direct-proxy-test", { mode: "direct" },
    `http://127.0.0.1:${originPort}/authorize`, "DIRECT", "local origin");
}

app.on("window-all-closed", () => {});
app.whenReady().then(main).then(() => app.exit(0), error => {
  console.error(error);
  app.exit(1);
});
