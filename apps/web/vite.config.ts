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
const jellyAvatarRoot = fileURLToPath(new URL("../../packages/jelly-avatar/", import.meta.url));
const flatAvatarRoot = fileURLToPath(new URL("../../packages/flat-avatars/", import.meta.url));
// Only the editor owns the packed Blender geometry. Share it with the chat
// shader without executing the editor or shipping a second maintained asset.
const jellyMesh:Plugin={
  name:"paico-jelly-mesh",
  enforce:"pre",
  resolveId(id) { if(id==="virtual:jelly-mesh") return "\0"+id; },
  load(id) {
    if(id!=="\0virtual:jelly-mesh") return;
    const editor=resolve(jellyAvatarRoot,"editor.html");
    this.addWatchFile(editor);
    const data=readFileSync(editor,"utf8").match(/atob\('([A-Za-z0-9+/=]+)'\)/)?.[1];
    if(!data?.startsWith("H4sI")) throw Error("Missing packed jelly mesh");
    return "export default "+JSON.stringify(data);
  },
};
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
        res.setHeader("Content-Type", name.endsWith(".png") ? "image/png" : name.endsWith(".svg") ? "image/svg+xml" : name.endsWith(".json") ? "application/json" : name.endsWith(".html") ? "text/html; charset=utf-8" : "text/plain");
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
    ["/identity-api", "/api", "/admin", "/oauth2", "/login", "/ws", "/notifications", "/push"].map((path) => [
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
  // Node 25 exposes a process-wide localStorage that shadows jsdom's per-page storage.
  const pool = "localStorage" in globalThis && process.allowedNodeEnvironmentFlags.has("--no-experimental-webstorage")
    ? { execArgv: ["--no-experimental-webstorage"] } : {};
  return {
    define: { "import.meta.env.WEB_BUILD": JSON.stringify(process.env.BUILD_NUMBER || Math.floor(Date.now()/1000)) },
    test: { poolOptions: { forks: pool, threads: pool } },
    base: env.VITE_BASE_PATH || "/",
    // noVNC uses top-level await to probe WebCodecs support.
    build: {
      target: "es2022",
    },
    optimizeDeps: { esbuildOptions: { target: "es2022" } },
    plugins: [react(), tailwindcss(), jellyMesh, avatarAssets("flat-avatars", flatAvatarRoot, ["manifest.json"], ["png-256", "png-512"]),
      avatarAssets("jelly-avatar", jellyAvatarRoot, ["editor.html", "first-pai.png"], []),
      avatarAssets("soft-avatars", avatarRoot, ["manifest.json", "legacy-mapping.json"], ["avatars", "avatars-512"])],
    server: { host: "127.0.0.1", proxy, fs: {allow: [searchForWorkspaceRoot(process.cwd()), avatarRoot, flatAvatarRoot, jellyAvatarRoot]} },
    preview: { host: "127.0.0.1", proxy },
  };
});
