import { createRoot } from "react-dom/client";
import { basePath, isOperations } from "./routes";
import "./styles.css";
import { getAuth, initializeDesktopAuth } from "./api/auth";
import { clearInviteHint, nativeSignInLink, takeLoginInvite } from "./api/loginInvite";
import { desktop } from "./desktop";
import { currentLanguage } from "./preferences";
document.title = currentLanguage() === "zh" ? "派派协作" : "PaiCo";
const root = createRoot(document.getElementById("root")!);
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
  .catch(() => {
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
