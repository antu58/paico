import { createRoot } from "react-dom/client";
import { basePath, isOperations } from "./routes";
import "./styles.css";
import { getAuth, initializeDesktopAuth } from "./api/auth";
import { clearInviteHint, nativeSignInLink, takeLoginInvite } from "./api/loginInvite";
import { desktop } from "./desktop";
import { currentLanguage } from "./preferences";
document.title = currentLanguage() === "zh" ? "派派协作" : "PaiCo";
const root = createRoot(document.getElementById("root")!);

const chunkFailure = /^(?:Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed|Failed to load module script|Unable to preload CSS for |Loading (?:CSS )?chunk \S+ failed)/i;
let reloading = false;
let interacted = false;
for (const type of ["click", "keydown"]) {
  window.addEventListener(type, () => { interacted = true; }, { capture: true, once: true });
}

function recoverChunk(error: unknown) {
  if (!(error instanceof Error) || (error.name !== "ChunkLoadError" && !chunkFailure.test(error.message))) return false;
  if (reloading) return true;
  try {
    const key = "paico.chunkReload:" + location.pathname;
    const now = Date.now();
    const last = sessionStorage.getItem(key);
    // Until user input, even a slow lazy login belongs to this navigation.
    const attempt = interacted ? now : performance.timeOrigin;
    if (navigator.onLine && (!last || attempt - Number(last) >= 15_000)) {
      sessionStorage.setItem(key, String(now));
      reloading = true;
      location.reload();
      return true;
    }
  } catch { /* Without a persistent guard only a manual reload is safe. */ }
  const zh = currentLanguage() === "zh";
  root.render(<main className="loading-screen">
    <p role="alert">{zh ? "页面加载失败，请检查网络后刷新。" : "Couldn’t load the page. Check your connection and try again."}</p>
    <button className="primary" onClick={() => location.reload()}>{zh ? "刷新页面" : "Reload page"}</button>
  </main>);
  return true;
}

// Let Vite reject the import: preventing it would pass undefined to React.lazy.
window.addEventListener("vite:preloadError", event => recoverChunk(event.payload));
window.addEventListener("error", event => { if (recoverChunk(event.error)) event.preventDefault(); });
window.addEventListener("unhandledrejection", event => { if (recoverChunk(event.reason)) event.preventDefault(); });

const operations = isOperations(location.pathname);
const login = location.pathname === "/login/";
if (desktop) window.addEventListener("hashchange", () => {
  if (location.hash.startsWith("#invite=")) takeLoginInvite();
});
if (!operations && !login && location.hash === "#account") sessionStorage.setItem("paico.openAccount", "1");
async function start() {
  const ticket = takeLoginInvite();
  const link = nativeSignInLink(new URL(location.href));
  if (link) {
    history.replaceState({}, "", location.pathname);
    clearInviteHint();
    const label = currentLanguage() === "zh" ? "返回派派协作" : "Return to PaiCo";
    root.render(<main className="login-screen"><div className="login-main"><a className="primary" href={link}>{label}</a></div></main>);
    location.replace(link);
    return;
  }
  if (login) {
    const { LoginPage } = await import("./components/WorkspaceDialogs");
    root.render(<LoginPage ticket={ticket} />);
    return;
  }
  if (operations) {
    const { IdentityPage } = await import("#identity-page");
    root.render(<IdentityPage />);
    return;
  }
  const [{default: App}] = await Promise.all([import("./App"), initializeDesktopAuth()]);
  if (getAuth()) clearInviteHint();
  root.render(<App />);
}
void start()
  .catch(error => {
    if (recoverChunk(error)) return;
    document.getElementById("root")!.textContent =
      currentLanguage() === "zh" ? "无法启动派派协作，请重启后重试。" : "Could not start PaiCo. Restart and try again.";
  });
if (
  !operations && !login && import.meta.env.PROD &&
  "serviceWorker" in navigator &&
  location.protocol !== "file:"
) {
  window.addEventListener(
    "load",
    () => {
      void navigator.serviceWorker
        .register(basePath + "sw.js")
        .catch(() => {
          /* PWA remains usable without offline cache */
        });
    },
    { once: true },
  );
}
