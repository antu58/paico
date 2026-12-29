import { existsSync, readFileSync } from "node:fs";
import path, { join } from "node:path";
import { createServer, request as httpRequest, type Server } from "node:http";
import { request as httpsRequest } from "node:https";
import type { Socket } from "node:net";
import { requestAgent } from "./server-settings";

const mime: Record<string, string> = {
  html: "text/html; charset=utf-8",
  js: "text/javascript; charset=utf-8",
  css: "text/css; charset=utf-8",
  svg: "image/svg+xml",
  png: "image/png",
  webp: "image/webp",
  json: "application/json; charset=utf-8",
  glsl: "text/plain; charset=utf-8",
  ico: "image/x-icon",
  webmanifest: "application/manifest+json",
};

interface PageServerOptions {
  webRoot: string;
  packaged: boolean;
  gateway: () => string;
  proxyFor: (url: string) => Promise<string | undefined>;
}

// URL paths use '/', but the resolved file and its directory boundary are native.
export function resolveWebFile(webRoot: string, pathname: string, paths = path) {
  const file = paths.resolve(webRoot, "." + (pathname === "/" ? "/index.html" : pathname));
  return file.startsWith(webRoot + paths.sep) ? file : undefined;
}

// The relay belongs to the app, not an individual BrowserWindow. Resolve
// gateway and proxy settings on each request, including WebSocket upgrades.
export function createPageServer({ webRoot, packaged, gateway, proxyFor }: PageServerOptions) {
  let server: Server | null = null;
  let trustedOrigin = "";
  const relaySockets = new Set<Socket>();
  async function pageURL(): Promise<string> {
    let devURL: URL | undefined;
    if (!packaged && process.env.SKIFF_WEB_URL) {
      const url = new URL(process.env.SKIFF_WEB_URL);
      if (
        url.protocol !== "http:" ||
        !["localhost", "127.0.0.1"].includes(url.hostname)
      )
        throw Error("Dev URL must be loopback HTTP");
      devURL = url;
    } else if (!existsSync(join(webRoot, "index.html"))) {
      throw Error("未找到 Web 构建产物；先在 apps/web 执行 npm run build。");
    }
    if (server && trustedOrigin) return trustedOrigin + "/";
    // Serve exactly the shared Vite dist and relay the configured gateway. No UI copy.
    server = createServer(async (req, res) => {
      const target = new URL(gateway());
      const raw = req.url || "/";
      const parsed = new URL(raw, "http://127.0.0.1");
      const pathname = parsed.pathname;
      if (trustedOrigin && req.headers.host !== new URL(trustedOrigin).host) {
        res.writeHead(403).end();
        return;
      }
      if (/^\/(api|identity-api|oauth2|login|notifications|push)(\/|$)/.test(pathname)) {
        if (req.headers.origin && req.headers.origin !== trustedOrigin) {
          res.writeHead(403).end();
          return;
        }
        const agent = requestAgent(
          target,
          await proxyFor(target.origin + pathname + parsed.search),
        );
        if (res.destroyed) return;
        const upstream = (
          target.protocol === "https:" ? httpsRequest : httpRequest
        )(
          new URL(target.origin + pathname + parsed.search),
          {
            method: req.method,
            agent,
            headers: { ...req.headers, host: target.host, origin: target.origin },
          },
          (response) => {
            res.writeHead(response.statusCode || 502, response.headers);
            // A truncated gateway stream has no end event for pipe to relay.
            response.on("error", () => res.destroy());
            response.pipe(res);
          },
        );
        upstream.on("error", () => {
          if (res.headersSent) res.destroy();
          else res.writeHead(502).end();
        });
        // Closing a renderer SSE request must close its upstream connection.
        res.on("close", () => upstream.destroy());
        req.pipe(upstream);
        return;
      }
      if (devURL) {
        const upstream = httpRequest(
          new URL(pathname + parsed.search, devURL),
          { method: req.method, headers: { ...req.headers, host: devURL.host } },
          (response) => {
            res.writeHead(response.statusCode || 502, response.headers);
            response.pipe(res);
          },
        );
        upstream.on("error", () => {
          if (!res.headersSent) res.writeHead(502);
          res.end();
        });
        res.on("close", () => upstream.destroy());
        req.pipe(upstream);
        return;
      }
      const file = resolveWebFile(webRoot, pathname);
      if (!file || !existsSync(file)) {
        res.writeHead(404).end();
        return;
      }
      try {
        const body = readFileSync(file);
        res
          .writeHead(200, {
            "Content-Type":
              mime[file.split(".").at(-1) || ""] || "application/octet-stream",
            "Cache-Control": "no-cache",
            "Content-Security-Policy":
              pathname === "/assets/artifact.html" || pathname === "/jelly-avatar/editor.html"
                ? "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"
                : "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'",
          })
          .end(body);
      } catch {
        res.writeHead(404).end();
      }
    });
    server.on("connection", (socket) => {
      relaySockets.add(socket);
      socket.once("close", () => relaySockets.delete(socket));
    });
    // Keep the renderer's WebSocket origin local, just like its API origin.
    // Only the two authenticated device-session paths may be upgraded.
    server.on("upgrade", async (req, socket, head) => {
      const parsed = new URL(req.url || "/", "http://127.0.0.1");
      const devUpgrade =
        !!devURL && req.headers["sec-websocket-protocol"] === "vite-hmr";
      const target = devUpgrade ? devURL! : new URL(gateway());
      if (
        !trustedOrigin ||
        req.headers.host !== new URL(trustedOrigin).host ||
        req.headers.origin !== trustedOrigin ||
        (!devUpgrade &&
          !/^\/ws\/(terminal|desktop)\/[A-Za-z0-9_-]{1,64}$/.test(
            parsed.pathname,
          ))
      ) {
        socket.end("HTTP/1.1 403 Forbidden\r\n\r\n");
        return;
      }
      const agent = requestAgent(
        target,
        await proxyFor(target.origin + parsed.pathname + parsed.search),
      );
      if (socket.destroyed) return;
      const upstream = (
        target.protocol === "https:" ? httpsRequest : httpRequest
      )(new URL(target.origin + parsed.pathname + parsed.search), {
        headers: { ...req.headers, host: target.host, origin: target.origin },
        method: "GET",
        agent,
      });
      socket.on("error", () => upstream.destroy());
      socket.on("close", () => upstream.destroy());
      upstream.on("upgrade", (response, upstreamSocket, upstreamHead) => {
        const pairs = response.rawHeaders;
        let header = "HTTP/1.1 101 Switching Protocols\r\n";
        for (let i = 0; i < pairs.length; i += 2)
          header += pairs[i] + ": " + pairs[i + 1] + "\r\n";
        socket.write(header + "\r\n");
        if (upstreamHead.length) socket.write(upstreamHead);
        if (head.length) upstreamSocket.write(head);
        socket.on("error", () => upstreamSocket.destroy());
        upstreamSocket.on("error", () => socket.destroy());
        socket.on("close", () => upstreamSocket.destroy());
        upstreamSocket.on("close", () => socket.destroy());
        socket.pipe(upstreamSocket).pipe(socket);
      });
      upstream.on("response", (response) => {
        socket.end(
          "HTTP/1.1 " + response.statusCode + " Upgrade Rejected\r\n\r\n",
        );
        response.resume();
      });
      upstream.on("error", () => socket.destroy());
      upstream.end();
    });
    await new Promise<void>((done, reject) => {
      server!.once("error", reject);
      server!.listen(0, "127.0.0.1", done);
    });
    const address = server.address();
    if (!address || typeof address === "string")
      throw Error("Local server unavailable");
    trustedOrigin = "http://127.0.0.1:" + address.port;
    return trustedOrigin + "/";
  }

  function close() {
    for (const socket of relaySockets) socket.destroy();
    server?.close();
  }
  return { pageURL, close };
}
