import { defineConfig, loadEnv, searchForWorkspaceRoot, type Plugin } from "vite";
import { readFileSync, readdirSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
// Serve and package the authoritative assets directly, without maintaining a
// second copy inside public/. The same paths work below /skiff/ and at the
// Electron loopback origin.
const avatarRoot = fileURLToPath(new URL("../../packages/soft-avatars/", import.meta.url));
const flatAvatarRoot = fileURLToPath(new URL("../../packages/flat-avatars/", import.meta.url));
// Keep the two public URL spellings equivalent during local dev/preview too.
function downloadEntry(): Plugin {
  return {
    name: "paico-download-entry",
    configureServer(server) { server.middlewares.use(rewrite(server.config.base)); },
    configurePreviewServer(server) { server.middlewares.use(rewrite(server.config.base)); },
  };
  function rewrite(base: string) {
    return (req: import("node:http").IncomingMessage, _res: import("node:http").ServerResponse, next: () => void) => {
      const [path, query] = (req.url ?? "").split("?", 2);
      if (path === base + "download" || path === base + "download/") {
        req.url = base + "download/index.html" + (query ? "?" + query : "");
      }
      next();
    };
  }
}
function avatarAssets(prefixName: string, root: string, metadata: string[], directories: string[]): Plugin {
  const names = [...metadata, ...directories.flatMap(dir =>
    readdirSync(resolve(root, dir)).filter(name => /\.(png|svg)$/.test(name)).map(name => dir + "/" + name))];
  const files = new Set(names);
  return {
    name: "skiff-" + prefixName,
    configureServer(server) {
      const prefix = server.config.base + prefixName + "/";
      server.middlewares.use((req, res, next) => {
        const path = req.url?.split("?")[0];
        if (!path?.startsWith(prefix)) return next();
        const name = path.slice(prefix.length);
        if (!files.has(name)) { res.statusCode = 404; res.end(); return; }
        res.setHeader("Content-Type", name.endsWith(".png") ? "image/png" : name.endsWith(".svg") ? "image/svg+xml" : name.endsWith(".json") ? "application/json" : "text/plain");
        res.end(readFileSync(resolve(root, name)));
      });
    },
    generateBundle() {
      for (const name of names) this.emitFile({type: "asset", fileName: prefixName + "/" + name, source: readFileSync(resolve(root, name))});
    },
  };
}
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "VITE_");
  const target = env.VITE_GATEWAY_URL || "http://127.0.0.1:28130";
  const proxy = Object.fromEntries(
    ["/identity-api", "/api", "/oauth2", "/login", "/ws", "/notifications", "/push", "/release"].map((path) => [
      path,
      {
        target,
        changeOrigin: true,
        ws: path === "/ws",
        configure(proxy: import("vite").HttpProxy.Server) {
          proxy.on("proxyReq", (req) =>
            req.setHeader("Origin", new URL(target).origin),
          );
          proxy.on("proxyReqWs", (req) =>
            req.setHeader("Origin", new URL(target).origin),
          );
        },
      },
    ]),
  );
  return {
    base: env.VITE_BASE_PATH || "/",
    // noVNC uses top-level await to probe WebCodecs support.
    build: {
      target: "es2022",
      rollupOptions: {
        input: {
          workbench: fileURLToPath(new URL("./index.html", import.meta.url)),
          download: fileURLToPath(new URL("./download/index.html", import.meta.url)),
        },
      },
    },
    optimizeDeps: { esbuildOptions: { target: "es2022" } },
    plugins: [downloadEntry(), react(), tailwindcss(), avatarAssets("flat-avatars", flatAvatarRoot, ["manifest.json"], ["svg", "png-256", "png-512"]),
      avatarAssets("soft-avatars", avatarRoot, ["manifest.json", "legacy-mapping.json", "avatar.frag.glsl"], ["avatars", "avatars-512"])],
    server: { host: "127.0.0.1", proxy, fs: {allow: [searchForWorkspaceRoot(process.cwd()), avatarRoot, flatAvatarRoot]} },
    preview: { host: "127.0.0.1", proxy },
  };
});
